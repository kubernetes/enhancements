# KEP-6545: Topology Spread Constraints for CompositePodGroups

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1: LeaderWorkerSet replicas, one per rack](#story-1-leaderworkerset-replicas-one-per-rack)
    - [Story 2: Multi-slice JobSet](#story-2-multi-slice-jobset)
    - [Story 3: A bounded number of groups per block](#story-3-a-bounded-number-of-groups-per-block)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API](#api)
  - [Validation](#validation)
  - [Scheduler Behavior](#scheduler-behavior)
  - [Interaction with Gang Scheduling](#interaction-with-gang-scheduling)
  - [Interaction with Workload-Aware Preemption](#interaction-with-workload-aware-preemption)
  - [Interaction with CompositePodGroup Placement Caching](#interaction-with-compositepodgroup-placement-caching)
  - [Mapping from LeaderWorkerSet and JobSet](#mapping-from-leaderworkerset-and-jobset)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
    - [Alpha](#alpha)
    - [Beta](#beta)
    - [GA](#ga)
  - [Upgrade / Downgrade Strategy](#upgrade--downgrade-strategy)
  - [Version Skew Strategy](#version-skew-strategy)
- [Production Readiness Review Questionnaire](#production-readiness-review-questionnaire)
  - [Feature Enablement and Rollback](#feature-enablement-and-rollback)
  - [Rollout, Upgrade and Rollback Planning](#rollout-upgrade-and-rollback-planning)
  - [Monitoring Requirements](#monitoring-requirements)
  - [Dependencies](#dependencies)
  - [Scalability](#scalability)
  - [Troubleshooting](#troubleshooting)
- [Implementation History](#implementation-history)
- [Drawbacks](#drawbacks)
- [Alternatives](#alternatives)
  - [Injected pod anti-affinity](#injected-pod-anti-affinity)
  - [Topology spreading in Kueue](#topology-spreading-in-kueue)
  - [DRA topology driver](#dra-topology-driver)
  - [Pod and peer limits](#pod-and-peer-limits)
  - [Per-group exclusive flag](#per-group-exclusive-flag)
  - [Deriving the type of an entry from its fields](#deriving-the-type-of-an-entry-from-its-fields)
  - [A list map keyed by type](#a-list-map-keyed-by-type)
  - [A scope field on TopologyConstraint](#a-scope-field-on-topologyconstraint)
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [ ] (R) Design details are appropriately documented
- [ ] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [ ] e2e Tests for all Beta API Operations (endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md)
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [ ] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) within one minor version of promotion to GA
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

This KEP adds a limit per topology domain to workload-aware scheduling, in a
new `topologySpread` list next to the `topology` list of [KEP-5732].

On a `CompositePodGroup`, a `topologySpread` constraint limits how many of its
direct children (`PodGroup`s or child `CompositePodGroup`s) can be placed in
the same domain of a node label. With `maxGroupsPerDomain: 1` every child gets
a domain of its own. That is the exclusive placement LeaderWorkerSet and JobSet
implement today by injecting inter-pod affinity and anti-affinity.

A child limit also keeps each child inside a single domain of that label, so
it acts as a co-location constraint on every child.

kube-scheduler enforces the limit while it generates placements for each
child, so a whole child group is checked against a domain before the domain is
chosen. It works together with gang scheduling and with the co-location
constraint in `topology`, which does not change.

Limits on the pods of one `PodGroup`, and between groups that have no common
parent, were part of earlier revisions. They are left to a follow-up, see
[Pod and peer limits](#pod-and-peer-limits).

[KEP-5732]: /keps/sig-scheduling/5732-topology-aware-workload-scheduling
[KEP-6012]: /keps/sig-scheduling/6012-composite-podgroup-api

## Motivation

`TopologyConstraint` keeps all pods of one group in a single domain of a label.
Nothing keeps two groups out of the same domain. Its API documentation only
says that different PodGroups can land on different domain instances, even if
they come from the same template.

Multi-node inference and training workloads often need the opposite as well.
A model replica that spans several nodes should get an NVLink or rack domain
to itself, so that two replicas never compete for the same interconnect.

Availability is the other reason. With a limit per rack or zone, the loss of
one domain takes down at most that many replicas of the workload.

Workload controllers do this themselves today:

- LeaderWorkerSet has the `leaderworkerset.sigs.k8s.io/exclusive-topology` and
  `subgroup-exclusive-topology` annotations, and since LWS KEP-1064 a
  `spec.placementPolicy` field with `type: ExclusiveTopology`.
- JobSet has `alpha.jobset.sigs.k8s.io/exclusive-topology`, which puts each
  child Job in its own domain.
- DisaggregatedSet has a `placementPolicy` that places one slice per domain.

All three rely on inter-pod affinity and anti-affinity. JobSet and LWS inject
the terms into the leader pod of each group and pin the other pods to the
leader's domain with a node selector. LWS subgroups and DisaggregatedSet inject
them into every pod. That has known problems:

1. Affinity is evaluated one pod at a time. The leader or first pod picks the
   domain, and the rest of the group stays Pending if they do not fit there.
   KEP-5732 rejects inter-pod affinity for topology placement for the same
   reason.
2. It does not compose with gang scheduling. LWS rejects exclusive placement
   combined with gang or WAS topology constraints. In JobSet, followers wait
   behind the leader's placement, which can deadlock under gang scheduling
   ([kubernetes-sigs/jobset#1357]).
3. Each controller fixes its own scope. JobSet's anti-affinity has an empty
   `namespaceSelector` and excludes across the cluster. LWS excludes across
   every LWS in the namespace, and [kubernetes-sigs/lws#1377] proposes an
   `Own` scope for workloads that only need their own replicas apart.
4. The leader-only shape is itself a workaround. JobSet first put the terms
   on every pod and measured 58 pods/s against 266 pods/s without them on
   5,000 nodes ([kubernetes-sigs/jobset#174]). It moved them to the leader pod
   only ([kubernetes-sigs/jobset#310]), which is why followers wait for the
   leader and why the combination with gang scheduling can deadlock.
5. Other placers cannot see the intent. Kueue TAS can put exclusive LWS pods
   into a domain their anti-affinity forbids ([kubernetes-sigs/kueue#15057]).
6. Pods that carry the terms cannot be batched. `InterPodAffinity` does not
   sign a pod that has affinity or anti-affinity terms of its own, and the
   update of opportunistic batching for the default scheduler configuration
   ([kubernetes/enhancements#6536]) keeps it that way. A group with such a pod
   is also not eligible for the placement caching proposed in
   [kubernetes/kubernetes#142726].

With [KEP-6012], a workload controller can describe its whole tree to the
scheduler: a root `CompositePodGroup` with one child per replica, slice or
Job. Exclusivity between those children is a property of the parent, and the
scheduler already evaluates children one after another inside the parent's
placement. This KEP adds the constraint at that point.

[kubernetes-sigs/jobset#1357]: https://github.com/kubernetes-sigs/jobset/issues/1357
[kubernetes-sigs/jobset#174]: https://github.com/kubernetes-sigs/jobset/issues/174
[kubernetes-sigs/jobset#310]: https://github.com/kubernetes-sigs/jobset/issues/310
[kubernetes-sigs/lws#1377]: https://github.com/kubernetes-sigs/lws/pull/1377
[kubernetes-sigs/kueue#15057]: https://github.com/kubernetes-sigs/kueue/issues/15057
[kubernetes/enhancements#6536]: https://github.com/kubernetes/enhancements/pull/6536

### Goals

- Let a `CompositePodGroup` limit how many of its direct children have pods in
  one domain of a label key, where 1 means exclusive.
- Check the limit per child group during placement generation, not per pod.
- Work with gang scheduling on the parent and with co-location constraints at
  any level of the tree.
- Give LeaderWorkerSet and JobSet a native target for exclusive placement
  between the groups of one workload.

### Non-Goals

- Limits between groups that have no common parent, and exclusion across
  namespaces or priorities. The JobSet side asked in
  [kubernetes/kubernetes#142690] and [kubernetes-sigs/jobset#1363] to keep
  cluster-wide exclusion in the controller annotations for alpha, and that
  does not change. A limit between groups selected by label is a possible
  follow-up, see [Pod and peer limits](#pod-and-peer-limits).
- A limit on the pods of one `PodGroup` per domain. Pod topology spread
  constraints and inter-pod anti-affinity cover it today. The Job and
  Deployment integrations create a single `PodGroup`, so this KEP gives them
  nothing until they map to a `CompositePodGroup`.
- Keeping pods that are not part of the workload out of a domain. Taints
  remain the tool for that.
- Skew-based spreading such as `maxSkew`, `minDomains` or
  `whenUnsatisfiable`, and limits by share such as `maxShare`. The
  `topologySpread` list leaves room to add them as optional fields.
- Preferred (soft) constraints. A soft form of this limit, which prefers
  separate domains and still places a group when none is free, is a possible
  follow-up. The preferred constraints KEP-5732 lists as future work are for
  co-location.
- Enforcement after pods are bound. Like
  `requiredDuringSchedulingIgnoredDuringExecution`, the constraint is checked
  at scheduling time only.
- Changes to the `scheduling/v1` building block types that controllers embed
  in their CRDs.

## Proposal

Add a `topologySpread` list to `CompositePodGroupSchedulingConstraints`. The
`topology` list and `TopologyConstraint` do not change. An entry has a `type`,
a `key` and a limit. The only type in alpha is `ChildGroups`, a child limit.
It does two things:

- It keeps each direct child within a single domain of `key`, as a
  co-location constraint on `key` on the child would.
- It caps the number of children per domain with `maxGroupsPerDomain`.

The child limit is on the parent and the children need no constraint for
`key`. A child can have its own co-location constraint. Its key is expected to
be `key` itself or a level nested inside it, such as a host inside a rack. A
coarser key on the child adds nothing, because the single domain of `key`
already lies inside one domain of it.

A child's topology preference applies only within domains allowed by its parent.
For example, with `maxGroupsPerDomain: 1` per rack, a rack already occupied by a
sibling is ineligible even if the incoming child would fit on a single host
there. Under the [proposed preferred topology level for PodGroups](https://github.com/kubernetes/kubernetes/issues/143860),
the child could instead span hosts in another eligible rack if that rack has
enough capacity to satisfy `minCount`.

A `CompositePodGroup` can then hold one co-location constraint and one child
limit, for example "the whole workload in one zone, each replica in its own
rack".

### User Stories

#### Story 1: LeaderWorkerSet replicas, one per rack

An LWS has 4 replicas of 8 pods each. Each replica must run inside one rack
and no two replicas may share a rack, so every replica gets a full NVLink
domain. With gang scheduling on the root, the LWS starts only when 4 racks
can each hold a whole replica.

#### Story 2: Multi-slice JobSet

A JobSet runs N child Jobs, each on its own accelerator slice. The slice is a
node label. JobSet builds a root `CompositePodGroup` with one child per Job
and sets a child limit of 1 on the slice label.

#### Story 3: A bounded number of groups per block

A workload with 8 child PodGroups must use 2 network blocks with at most 4
children per block. It sets `maxGroupsPerDomain: 4`.

### Notes/Constraints/Caveats

- A domain is a value of the node label `key`, as in KEP-5732. The limit
  assumes that a node has one value per key and that finer levels nest inside
  coarser ones. Topologies that are not a tree, and domains that belong to
  devices instead of nodes, are out of scope.
- A child limit covers siblings under one parent. Two
  LeaderWorkerSets or two JobSets can still share a domain. The annotations
  exclude across namespaces today, so moving to this constraint is not a
  drop-in replacement for every user. [kubernetes-sigs/lws#1377] proposes
  separating the two cases in LWS with `scope: Own` and `scope: All`. `Own`
  would map to this constraint.
- KEP-6012 schedules siblings in a fixed order without backtracking. For
  identical children with `maxGroupsPerDomain: 1` this does not lose
  placements. For children of different sizes, an early child can take a
  domain that only a later child could have used.
- The constraint reserves nothing for children that are not scheduled yet. If
  `minGroupCount` is lower than the number of children, the children that
  arrive later are placed in later cycles and see only the domains left.
  Controllers that need every child placed at once set `minGroupCount` to the
  number of children.
- Cluster autoscaling components do not know the constraint in alpha.
  KEP-5732 makes autoscaler awareness of topology constraints a beta
  criterion, and this constraint follows it.
- Admission systems that assign topology domains themselves, such as Kueue
  TAS, can read the constraint from the `CompositePodGroup`. Changes to them
  are out of scope.

### Risks and Mitigations

- **Older kube-scheduler does not enforce the limit.** A v1.38 scheduler does
  not know `topologySpread` and ignores it, so children share domains as if
  no limit was set. It cannot read the limit as co-location, because the
  `topology` list is unchanged. See
  [Version Skew Strategy](#version-skew-strategy).
- **Scheduling latency.** A child is evaluated as a whole group against
  several domains, which costs more than per-pod affinity on small clusters.
  Counting sibling occupancy takes under 1 ms per child in the prototype. The
  larger cost is the number of placements evaluated, which the placement limit
  in [Scheduler Behavior](#scheduler-behavior) bounds. Alpha requires that the
  constraint adds no cost over the same workload with a co-location
  constraint per child.
- **Divergence from controller semantics.** Controllers keep their annotation
  path for cross-workload exclusion until there is an answer for it.

## Design Details

### API

`CompositePodGroupSchedulingConstraints` in `k8s.io/api/scheduling` gets a
`topologySpread` list. `topology`, `TopologyConstraint` and
`PodGroupSchedulingConstraints` are unchanged.

```go
type CompositePodGroupSchedulingConstraints struct {
	// topology is unchanged.
	Topology []TopologyConstraint `json:"topology,omitempty"`

	// topologySpread limits how many direct children are placed in the same
	// topology domain. At most one constraint can be specified.
	// +optional
	// +listType=atomic
	// +k8s:maxItems=1
	// +featureGate=PodGroupTopologySpread
	TopologySpread []PodGroupTopologySpreadConstraint `json:"topologySpread,omitempty"`
}

// PodGroupTopologySpreadConstraint limits how many groups are placed in the
// same domain of a node label. The type field selects what is counted.
type PodGroupTopologySpreadConstraint struct {
	// type selects what the constraint counts in a domain of key. The only
	// value is ChildGroups, the direct children of this CompositePodGroup.
	// kube-scheduler does not schedule a group while a CompositePodGroup
	// above it has a constraint of a type that kube-scheduler does not know.
	// +required
	Type PodGroupTopologySpreadType `json:"type"`

	// key specifies the key of the node label representing the topology domain.
	// +required
	Key string `json:"key"`

	// maxGroupsPerDomain is the maximum number of direct children that may
	// have pods in the same domain of key. Each child is placed in a single
	// domain of key, and 1 places each child in a domain of its own.
	// A PodGroup that was deleted while kube-scheduler was not running, and
	// still has pods, counts as a child of every CompositePodGroup in its
	// namespace until its pods are gone.
	// Required when type is ChildGroups.
	// +optional
	// +k8s:minimum=1
	MaxGroupsPerDomain *int32 `json:"maxGroupsPerDomain,omitempty"`
}

// +enum
type PodGroupTopologySpreadType string

const (
	PodGroupTopologySpreadChildGroups PodGroupTopologySpreadType = "ChildGroups"
)
```

`type` is required although it has one value. A later type that counts
something else, such as the pods of a group or groups selected by label, is
then a new enum value, and no existing object changes meaning.
`maxGroupsPerDomain` is a pointer so that a later limit by skew or by share
can be set without it.

The names of the field and of the feature gate are provisional.

Example, an LWS with 4 replicas in one zone, one replica per rack:

```yaml
apiVersion: scheduling.k8s.io/v1beta1
kind: CompositePodGroup
metadata:
  name: my-lws
spec:
  schedulingPolicy:
    gang:
      minGroupCount: 4
  schedulingConstraints:
    topology:
    - key: topology.kubernetes.io/zone
    topologySpread:
    - type: ChildGroups
      key: example.com/rack
      maxGroupsPerDomain: 1
---
apiVersion: scheduling.k8s.io/v1beta1
kind: PodGroup
metadata:
  name: my-lws-0
spec:
  parentCompositePodGroupName: my-lws
  schedulingPolicy:
    gang:
      minCount: 8
  # no topology constraint needed for the rack, the parent confines each child
```

### Validation

- `type` is required and must be `ChildGroups`.
- `ChildGroups` requires `maxGroupsPerDomain`.
- The list is atomic, like `topology`, and holds one entry in alpha.
  Server-side apply owns the list as a whole. A second field manager can
  apply the same list and share it. Applying a different list is a conflict,
  and forcing it is rejected because `schedulingConstraints` is immutable.
- Limits at more than one level, such as a zone and a rack, need several
  entries. Raising `maxItems` and requiring the entries to be unique by `type`
  and `key` then changes validation only, and not how server-side apply
  merges the list.
- The `topology` lists keep `maxItems=1`.
- The key of a child limit must differ from the key in `topology` of the same
  `CompositePodGroup`. Keeping every child in the same single domain and in
  different domains at once cannot be satisfied with `maxGroupsPerDomain: 1`,
  and is redundant otherwise.
- The keys in the `topology` of the children are not validated against the
  key of the child limit. They are separate objects, and the API server
  does not know how node labels nest.
- `schedulingConstraints` on a `CompositePodGroup` is immutable, and the new
  field follows that.
- The same rules apply to the `CompositePodGroupTemplate` of a `Workload`.
- The required `type`, its enum value, `minimum` and `maxItems` are
  declarative. Their tags have no lifecycle prefix, so they are enforced with
  `DeclarativeValidationBeta` on or off. The rule across `type` and
  `maxGroupsPerDomain` is hand-written.
- When the feature gate is disabled, `topologySpread` is dropped from a new object.
  Objects that already use the field keep it on update.

### Scheduler Behavior

KEP-5732 implements topology placement as the `TopologyPlacementGenerator`
plugin at the `PlacementGenerate` extension point. KEP-6012 runs the parent's
placement first and then schedules each child inside it, with assignments of
earlier children assumed in the snapshot.

This KEP extends `TopologyPlacementGenerator`. When it generates placements
for a child whose parent has a child limit M on key K:

1. It reads the parent from the snapshot's `CompositePodGroup` lister and its
   siblings from the parent's `CompositePodGroupState`.
2. For each domain of K, it counts the siblings with at least one scheduled or
   assumed pod there. A sibling `CompositePodGroup` counts once for its whole
   subtree. Pods assumed earlier in the same cycle are visible, because
   assuming a pod updates the snapshot's pod group state.
3. It drops the domains where the count has reached M.
4. It keeps the child inside a single domain of K. If the child also has its
   own co-location constraint on a finer key, placements are generated per
   pair of (K domain, own domain).
5. If the child already has scheduled pods, it stays pinned to their domain,
   as today, even if siblings filled that domain while the feature was off.
   If its pods are in more than one domain of K, which can happen for pods
   scheduled while the feature was off, the child is unschedulable until the
   pods outside one domain are gone.

With the gate off, the plugin does not read `topologySpread`.

The scheduler evaluates only a share of the generated placements. When
`PercentageOfPlacementsToScore` is 0, KEP-5732 derives that share from the
summed node count of the generated placements, from 100% for small sets down
to 10% at 5,000 nodes. Filtering out full domains shrinks that sum, so the
share grows as siblings fill the cluster: with 500 racks and 250 children,
the last child evaluated about 55% of the remaining racks instead of 10%. This
KEP computes the share from the larger of the summed count and the number of
nodes in scope (the parent's placement, or the whole cluster). The two are
equal when the generated placements cover the scope, as they do for a co-location
constraint, and overlapping placements keep today's behavior. Generators that
remove placements no longer raise the share.

With this change, median scheduling time for one gang root in the alpha
implementation on base `1713caffe1c`, six runs per workload:

| Nodes, racks, children x pods | Child limit | Rack co-location per child, racks shared | Affinity and anti-affinity on every pod |
|---|---|---|---|
| 1,000, 100, 100 x 20 | 8.2 s | 13.2 s | 3.2 s |
| 5,000, 500, 250 x 20 | 18.0 s | 23.0 s | 26.1 s |

The affinity workload has no topology constraint, so each child is evaluated
against a single placement and the filters pick the rack pod by pod. On small
clusters it stays faster. These runs had opportunistic batching disabled,
under a scheduler configuration in which pods without affinity terms can be
signed. With batching enabled the child limit workload took 6.2 s and 14.5 s.
The affinity workload did not change, because its pods cannot be signed.
Durations are sampled once per second.

[kubernetes/kubernetes#142726] also has to settle how
`PercentageOfPlacementsToScore` applies to children served from its placement
cache, and one option raised there is to evaluate all placements for them.
The limit described here applies to children evaluated without the cache,
which in alpha includes every child under a child limit.

No new scoring is added in alpha. Existing placement scorers choose among the
domains that remain.

A child rejected because every domain is at the limit is reported as
unschedulable by `TopologyPlacementGenerator`. The plugin registers for node
add and node label updates, and with the gate on for assigned pod deletion and
for creation and deletion of `PodGroup` and `CompositePodGroup` objects, so
the group is retried when a domain frees up. Creation matters for a group that
has pods and no object: it counts under every parent of its namespace until
its object is back. Today a rejected pod group is
retried after its backoff and placement generation plugins are not consulted
for queueing events, and a rejection at placement generation is not reported
as a fit error. Both need a small fix, which also
helps the existing topology-aware scheduling.

Counting rules:

- Pods on nodes without the label hold no domain.
- Succeeded and Failed pods hold no domain. kube-scheduler does not list
  them, so they leave its cache when they finish.
- A child is not counted against itself. Once it has pods in a domain, its
  remaining pods are kept in that domain.
- Domains are read from the node labels in the snapshot of the current cycle.
  If a node's label changes after a sibling was placed there, the sibling
  counts for the new domain.
- Pods of a deleted child hold their domain until they are gone. The
  `PodGroupProtection` finalizer keeps a `PodGroup` object until its pods
  have succeeded, failed or been removed, and a `CompositePodGroup` until its
  children are gone. The cache then still links the child to its parent, also
  after a scheduler restart.
- When that finalizer is missing or was removed by hand, the cache drops a
  child from its parent as soon as the object is deleted, and a replacement
  child could be placed into a domain the old pods still occupy. Inter-pod
  anti-affinity, which controllers use today, still sees those pods. With the
  gate on, the cache keeps such a child as a detached child of its parent
  until its last pod is removed, and exposes it to plugins through a new
  `GetDetachedChildren()` on `CompositePodGroupState`. `GetChildren()` does
  not change, so gang counting is not affected.
- The detached link is held in memory. A scheduler that starts after the
  object is gone sees the pods, which still name their group, and no parent
  for it. With the gate on, the cache tracks pod groups that have pods and
  whose object it has not seen since it started, and exposes them to plugins
  through a new `ListUnobserved()` on `PodGroupStateLister`. Each of them
  counts as a sibling for every parent in its namespace until its pods are
  gone. A deleted group that was not a child of that parent then holds its
  domain too. This can delay a child and cannot break the limit. The delay
  ends when the last pod of that group is gone, or when its object is created
  again, which tells the scheduler which parent it has. A gang parent that
  needs more free domains than are left stays pending until then. Recording
  the parent on the pod would remove the over-count and is a question for
  beta.
- The plugin does not place a group while a `CompositePodGroup` above it has
  a `topologySpread` entry the scheduler cannot enforce: a `type` it does not
  know, or an entry without the fields of its type. The group is rejected as
  `UnschedulableAndUnresolvable` and the scheduling condition of the group
  that has the entry names the type. API validation rejects both, so this
  only happens with a kube-apiserver of a later release. `schedulingConstraints` is immutable, so
  the group is scheduled once its object is replaced or the scheduler knows
  the type. An entry of an unknown type on a group that is not above this one
  does not hold this group back, because what it asks of other groups is not
  known.

### Interaction with Gang Scheduling

- With a gang policy on the parent, the parent is admitted only if
  `minGroupCount` children fit, each in an allowed domain. This is the
  combination LeaderWorkerSet and JobSet cannot offer today.
- With a basic policy, children are scheduled in separate cycles. Occupancy
  comes from scheduled and assumed pods, which also closes the race JobSet
  handles in its controller today. Multiple schedulers are not covered.
- A leaf `PodGroup` keeps its own gang policy. KEP-6012 requires the children
  of a gang `CompositePodGroup` to use gang scheduling too.

### Interaction with Workload-Aware Preemption

Workload-aware preemption works on the placements the generator returns.
Domains already full of siblings are not in that list, so preemption never
evicts a sibling to make room for another. Preempting lower-priority pods of
other workloads inside a free domain works as today.

A sibling that preempted in a domain and waits for its victims to exit has
nominated, not assumed, pods, so another sibling can take that domain in the
meantime. Exclusivity still holds, since the first sibling looks for a new
domain when it comes back. The cost is a wasted preemption.

### Interaction with CompositePodGroup Placement Caching

[kubernetes/kubernetes#142726] proposes reusing feasibility and raw scores of
candidate placements across identical consecutive children, and re-evaluating
only the placements that share nodes with the one the previous child took.

For alpha, placement caching is disabled for children whose parent has a
child limit, as it is for pods that cannot be signed.

Enabling it needs one rule in the cache. Under a child limit,
placements leave the candidate set without sharing nodes with the last chosen
one. The cache has to drop the entries for placements that were not generated
for the current child, before it normalizes scores and selects a placement.
Placements that are still generated keep their feasibility and raw score
under the node-local assumption that proposal already makes.

A prototype of both changes on base `1713caffe1c` was run with six workload
trees, including constraints at two levels of one tree and a basic parent.
Placements satisfied the constraint in every tree. For the children served
from the cache, a test evaluated each generated placement again from the same
snapshot, and feasibility and scores matched. That includes children that
mount one `WaitForFirstConsumer` claim with a volume in every zone.

In scheduler_perf with the prototype, for 5,000 nodes, 500 racks and 250
children of 20 pods under a gang root, median of three runs:

| Configuration | Median |
|---|---|
| Batching off | 16.6 s |
| Proposed alpha, batching on and placement cache bypassed under a child limit | 14.5 s |
| Batching and placement cache on, with the rule | 3.5 s |

On an earlier base, the same workload took 13.5 s with the cache and without
the rule, and 2.5 s with it.

A test compares what the cache reuses with a fresh evaluation from the same
snapshot. When the rack with the highest raw score leaves the candidate set,
renormalizing over the remaining racks gives the same score as a fresh
calculation (200), and without renormalization the cached score is 166 and
the test fails.

Enabling the cache under a child limit is planned for beta.

[kubernetes/kubernetes#142726]: https://github.com/kubernetes/kubernetes/issues/142726

### Mapping from LeaderWorkerSet and JobSet

This section describes how the consumers would use the constraint. Their
changes happen in their own repositories.

**LeaderWorkerSet.** In WAS mode, LWS builds a root `CompositePodGroup` with one
child per replica. `spec.placementPolicy` with `type: ExclusiveTopology` and
`topology: K` excludes every exclusive LWS in the namespace today, which this
constraint does not cover. [kubernetes-sigs/lws#1377] proposes a `scope` field
for it. With `scope: Own`, the policy would map to a child limit on
K with `maxGroupsPerDomain: 1` on the root, and LWS would stop injecting
affinity for that level. `scope: All` would keep the anti-affinity path, and
the proposed `enforcement: Preferred` has no equivalent here.

**JobSet.** In JobSet's gang-of-gangs design
([kubernetes-sigs/jobset#1367]), per-Job leaf `PodGroup`s sit under one
`CompositePodGroup` per replicated job. A child limit there keeps the
Jobs of one replicated job apart, but Jobs of different replicated jobs, which
the annotation also keeps apart, could share a domain. JobSet would put all
exclusive Jobs under one composite when exclusivity is requested.
Cluster-wide exclusion keeps the annotation. The decision on the annotation
itself is tracked in [kubernetes-sigs/jobset#1363].

**DisaggregatedSet.** A slice spans several LeaderWorkerSets and needs a
`CompositePodGroup` above them first.

[kubernetes-sigs/jobset#1367]: https://github.com/kubernetes-sigs/jobset/pull/1367
[kubernetes-sigs/jobset#1363]: https://github.com/kubernetes-sigs/jobset/issues/1363

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None. The `topology` lists keep `maxItems=1`.

##### Unit tests

- `k8s.io/kubernetes/pkg/apis/scheduling/validation`: `2026-12-08` - `97.4`
- `k8s.io/kubernetes/pkg/registry/scheduling/compositepodgroup`: `2026-12-08` - `84.6`
- `k8s.io/kubernetes/pkg/registry/scheduling/workload`: `2026-12-08` - `97.7`
- `k8s.io/kubernetes/pkg/scheduler`: `2026-12-08` - `87.0`
- `k8s.io/kubernetes/pkg/scheduler/backend/cache`: `2026-12-08` - `87.8`
- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/topologyaware`: `2026-12-08` - `91.1`

Cases: a missing and an unknown `type`, a second entry, the key rule, a
missing `maxGroupsPerDomain`, JSON and protobuf round trips in both versions,
gate on and off.
Detached children and unobserved pod groups in the cache, with concurrent
readers under the race detector. Domain filtering with scheduled, assumed and
forgotten sibling pods, composite siblings, a child pinned to a full domain,
and a stored child limit with the gate off. The placement limit computed from
the nodes in scope when the generator removes placements. An entry the
scheduler cannot enforce on the parent and two levels up, and on a group that
is not above the child. An unobserved pod group under two parents, and how it
stops counting. A `Workload` update that lists its templates in another order
with a gate disabled, for each gated template field.

##### Integration tests

In `test/integration/scheduler/podgroup/topology_aware_scheduling`:

- Gang parent with `maxGroupsPerDomain: 1` and fewer free racks than
  `minGroupCount`: nothing binds, and the workload schedules once a rack frees.
- Basic parent with children in separate cycles.
- One rack that a sibling holds and that has room for the whole second child:
  the second child stays pending, and all its pods land in a second rack once
  that rack is added. This case passes in
  the alpha prototype on base `1713caffe1c` and fails when the feature gate
  is off.
- A co-location constraint and a child limit on one parent.
- Preemption in a free domain while the rack of a sibling has room.
- Replacement of a deleted child, with the same name, while the old pods
  terminate.
- A child deleted without its finalizer while no scheduler runs: after a
  scheduler starts, its sibling stays out of the rack the old pod is in.
- Once a preferred topology level exists: one child per rack, rack A held by
  a sibling with a free host that fits the whole child, rack B fitting
  `minCount` only across hosts. The child lands in rack B, and stays pending
  when rack B cannot fit `minCount`.

- `topologySpread` dropped on create with the gate disabled.
- An entry of an unknown type written to etcd on a parent: the pods of its
  children stay pending with the type in the parent's condition, and are
  scheduled after the object is replaced.
- A `Workload` updated with its templates in another order while the gate is
  disabled keeps its `topologySpread`.
- Server-side apply ownership of the list, and a missing or unknown `type`
  with `DeclarativeValidationBeta` on and off.

scheduler_perf: exclusive placement with this constraint against injected
pod affinity and anti-affinity, and against children packed by their own
co-location constraint, at 1,000 and 5,000 nodes.

##### e2e tests

None for alpha. The integration tests cover the scenario below.

For beta, an e2e test is planned next to the topology-aware scheduling tests
in `test/e2e/scheduling`, following the pattern KEP-5732 uses there. Two nodes
are labelled as two topology domains. A `CompositePodGroup` has a child
limit with `maxGroupsPerDomain: 1` and two child `PodGroup`s. Only the
first domain has capacity, enough for both children. The first child is
scheduled there. The second child stays pending and reports `Unschedulable`.
After the second domain gets capacity, all pods of the second child are
scheduled in it.

### Graduation Criteria

#### Alpha

- Feature gate `PodGroupTopologySpread`, disabled by default.
- API field, validation and scheduler support for child limits of 1 or
  more.
- Unit and integration tests. scheduler_perf numbers published, showing no
  measurable cost over the same workload with a co-location constraint per
  child.
- Placement caching disabled under a child limit.
- Pods of a deleted child hold their domain until they are gone.

#### Beta

- At least one workload controller uses the constraint and gives feedback.
- Every kube-scheduler version within the supported skew of the beta
  kube-apiserver knows `topologySpread` (true once the oldest supported scheduler
  is v1.39), so a limit the API accepts is enforced.
- Decision on cross-workload exclusion.
- Cluster autoscaling components are aware of the constraint, together with
  the topology constraints of KEP-5732.
- Placement caching enabled under a child limit, if
  [kubernetes/kubernetes#142726] has merged.
- Metrics and an unschedulable message that names the key and the full
  domains.
- Decision on pod and peer limits, see
  [Pod and peer limits](#pod-and-peer-limits).
- Decision on keeping the number of siblings per domain in
  `CompositePodGroupState`, updated as pods are assumed and removed, in place
  of counting the sibling pods for every child.
- Decision on recording the parent of a `PodGroup` on its pods, so that a
  group deleted while no scheduler ran counts only under its own parent.
- e2e tests.

#### GA

- Feedback from at least two workload controllers.
- No open bugs on the counting rules.

### Upgrade / Downgrade Strategy

Upgrade: once every kube-scheduler runs v1.39 or later, enable the gate on
kube-scheduler first and on kube-apiserver after it. In the other order
kube-apiserver accepts limits that no scheduler enforces yet. A scheduler
with the gate off does not enforce stored limits.

Downgrade: disable the gate on kube-apiserver first. It keeps stored values
and drops `topologySpread` from new objects. Then disable it on
kube-scheduler, which stops enforcing the stored limits, so new children may
share domains. A v1.38 kube-scheduler ignores the field, so no objects have
to be removed before a scheduler downgrade to v1.38. After a downgrade to a
later version that does not know a stored `type`, groups with such an entry
stay pending, see [Version Skew Strategy](#version-skew-strategy).

Controllers keep their own exclusive mechanism until the whole control plane
enforces the constraint.

### Version Skew Strategy

kube-scheduler may be one minor version older than kube-apiserver. A v1.38
scheduler does not know `topologySpread` and ignores it. Children then share
domains as if no limit was set. Every version reads the co-location
constraints in `topology` the same way.

For alpha:

- The feature documentation says to enable the gate on kube-apiserver after
  every kube-scheduler runs v1.39 or later with the gate enabled, so that a
  limit the API accepts is enforced.
- A kube-apiserver with the gate disabled drops `topologySpread` on create, so in
  an HA control plane with mixed gate settings, new limits only appear through
  an API server that has the gate enabled.

By beta, the oldest kube-scheduler within the supported skew is v1.39.

The supported order for enabling the feature is:

1. Upgrade every kube-scheduler to v1.39 or later.
2. Enable the gate on every kube-scheduler.
3. Enable the gate on kube-apiserver.

Disabling goes in the reverse order. kube-apiserver only stores a `type` from
its own enum, so a scheduler can only meet a `type` it does not know if a
later release adds one. Such a type needs its own feature gate and the same
order. If the order is not kept, a scheduler with the gate enabled does not
schedule the groups below a `CompositePodGroup` that has an entry of a `type`
it does not know, and reports the type on that group. It does not place the group
without the limit. A scheduler with the gate disabled, and a v1.38 scheduler,
ignore the whole list.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `PodGroupTopologySpread`
  - Components depending on the feature gate: kube-apiserver, kube-scheduler

Also requires the `TopologyAwareWorkloadScheduling` and `CompositePodGroup`
gates.

Enable the gate on kube-scheduler before kube-apiserver, and disable it in the
reverse order, see [Version Skew Strategy](#version-skew-strategy).

###### Does enabling the feature change any default behavior?

No. Only objects that set `topologySpread` are affected.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Stored objects keep the fields. The scheduler stops enforcing them, so
new children may share domains. Running pods are not moved.

###### What happens if we reenable the feature if it was previously rolled back?

Enforcement resumes for new scheduling cycles. Children placed while the
feature was off keep their domains, even if that exceeds the limit.

###### Are there any tests for feature enablement/disablement?

Unit tests for dropping disabled fields in the `CompositePodGroup` and
`Workload` strategies, and for the scheduler ignoring a stored `topologySpread`
entry with the gate off.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

A bug that drops every domain leaves new children Pending. Running workloads
are not affected.

If the gate is enabled on kube-apiserver while a v1.38 kube-scheduler, or a
kube-scheduler with the gate disabled, is still running, that scheduler does
not enforce the limits of new workloads. Already running pods are not moved.
Enable the gate on kube-apiserver last (see
[Version Skew Strategy](#version-skew-strategy)).

###### What specific metrics should inform a rollback?

`scheduler_pending_pods` and unschedulable attempts attributed to
`TopologyPlacementGenerator` for workloads that use the constraint.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Will be tested before beta, including a v1.39 kube-scheduler with the gate
disabled reading stored `topologySpread` entries, which must leave children
unconstrained.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

By listing `CompositePodGroup` objects that set `topologySpread`.

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: pods of different children are on nodes with different values
    of the constraint's label. Children that cannot be placed report an
    unschedulable condition from `TopologyPlacementGenerator`.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

The existing pod scheduling SLOs. A workload using the constraint should not
take longer to schedule than the same workload with a co-location
constraint on each child.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `scheduler_generated_placements_total`,
    `scheduler_placement_evaluation_duration_seconds`
  - Components exposing the metric: kube-scheduler

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

A count of domains removed by the constraint during placement generation.
Planned for beta.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No. It depends on the `CompositePodGroup` and `TopologyAwareWorkloadScheduling`
features.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

`CompositePodGroup` and `Workload` grow by one optional `topologySpread`
entry of a few dozen bytes when the feature is used.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Placement generation for a child counts its siblings' pods per domain. The
cost is linear in the number of those pods and stayed under 1 ms per child in
the prototype with 100 children of 20 pods. On small clusters, workloads that
switch from injected affinity to this constraint take longer to schedule,
because each child is evaluated as a whole group against several domains. See
[Scheduler Behavior](#scheduler-behavior) for the numbers.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No. Occupancy is computed from state the scheduler cache already holds.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

Same as the rest of the scheduler. Scheduling decisions use the cache.

###### What are other known failure modes?

- All domains of the key are taken by siblings.
  - Detection: children stay Pending with an unschedulable status from
    `TopologyPlacementGenerator`.
  - Mitigations: add domains, lower the number of children, or raise
    `maxGroupsPerDomain`.
  - Diagnostics: scheduler logs at V(4) for the placement cycle.
  - Testing: integration tests cover it.

- A `CompositePodGroup` has a `topologySpread` entry of a type the scheduler
  does not know.
  - Detection: the groups below it stay Pending. The scheduling
    condition of the group that has the entry says that the constraint of
    that type cannot be enforced by this scheduler.
  - Mitigations: upgrade kube-scheduler, or replace the object with one that
    only has types the scheduler knows.
  - Diagnostics: the condition message.
  - Testing: unit tests, and an integration test that stores such an entry
    in etcd.
- A `PodGroup` was deleted while no scheduler ran and its pods still run.
  - Detection: children of a parent with a child limit stay Pending while a
    domain looks free of their siblings.
  - Mitigations: delete the remaining pods of the deleted group, or create
    its object again.
  - Diagnostics: pods in the namespace that name a `PodGroup` that does not
    exist.
  - Testing: unit and integration tests cover it.

###### What steps should be taken if SLOs are not being met to determine the problem?

Compare placement generation latency with and without the constraint, and
check the number of sibling pods per parent.

## Implementation History

- 2026-10-05: [kubernetes/kubernetes#142690] opened.
- 2026-10-16: per-group exclusive flag proposed in the issue.
- 2026-10-21: parent-level `scope: Children` with `maxGroupsPerDomain`
  proposed in the issue.
- 2026-12-04: enhancement issue opened.
- 2026-12-07: KEP opened.
- 2026-12-08: alpha implementation with integration tests and scheduler_perf
  workloads on a
  [fork branch](https://github.com/aliceco01/kubernetes/tree/kep-6545-child-topology-placement).
- 2026-12-08: pod and peer limits added for `PodGroup`s without a
  parent, after review feedback on Job, Deployment and StatefulSet.
- 2026-12-15: limits moved from a `scope` field on `TopologyConstraint` to a
  separate list, in the KEP and in the prototype, after review feedback.
  Feature gate renamed from `TopologyChildPlacement`, since two of the three
  limits then applied to a `PodGroup` without a parent.
- 2026-12-16: required `type` added to the entries, in the KEP and in the
  prototype. The scheduler no longer places a group that has an entry it
  cannot enforce.
- 2026-12-17: list renamed to `topologySpread` and made atomic with entries
  unique by `type`, after review feedback. Feature gate renamed to
  `PodGroupTopologySpread`. Pods of a group with a pod limit are no longer
  signed for opportunistic batching. Groups selected by peer limits above 1
  are counted once per selector.

- 2026-12-23: pod and peer limits moved out of this KEP to a possible
  follow-up, after review feedback. The list is on `CompositePodGroup` only
  and holds one `ChildGroups` entry. The prototype branch still has all three
  types.

[kubernetes/kubernetes#142690]: https://github.com/kubernetes/kubernetes/issues/142690

## Drawbacks

- Sibling-only scope covers less than today's annotations, so controllers keep
  two paths for a while.
- `CompositePodGroup` gets a second constraint list next to `topology`, on an
  API that reached beta in v1.38.
- Workloads that are a single `PodGroup`, such as a Job or a Deployment
  revision today, cannot use it.

## Alternatives

### Injected pod anti-affinity

The status quo. It is per pod, the leader commits the domain, it does not
compose with gang scheduling, the scope is fixed by each controller, and
other placers cannot see it. See
[Motivation](#motivation).

### Topology spreading in Kueue

Kueue TAS has an alpha annotation, [`podset-topology-spreading`], that limits
how many workloads selected by label share a topology domain. By default it
selects the replicas of one LeaderWorkerSet, which is the case a child limit
covers. Not chosen as the only answer:

- It needs Kueue in front of the workload. A LeaderWorkerSet or Job that
  kube-scheduler places alone still has only pod anti-affinity.
- It is evaluated when Kueue admits a workload, and counts workloads of one
  namespace, ClusterQueue and ResourceFlavor.
- The limit is a share of the groups already placed and not a count.

Kueue can read `topologySpread` and keep its own assignment within it. A
share-based limit fits here later as an optional field.

[`podset-topology-spreading`]: https://kueue.sigs.k8s.io/docs/concepts/topology_aware_scheduling/#topology-spreading

### DRA topology driver

Each topology domain is published as a device in a `ResourceSlice`, and each
group requests one through a `ResourceClaim`. Separate claims get separate
domains. Not chosen:

- Exclusivity depends on how the driver publishes a topology level, not on the
  request. A cluster where some workloads share racks and others need a rack
  each would need two device sets for the same level.
- There is no way to request all of a consumable capacity device.
- Every controller would create and own one claim per group, and every cluster
  would run a topology driver for what is a single annotation today.

The API proposed here describes the request, not how domains are found, so a
DRA-backed implementation stays possible later. Topology derived from device
attributes is a separate question from exclusivity. If KEP-5732 gains such
domains, the same limit per domain can apply to them.

### Pod and peer limits

Revisions of this KEP from 2026-12-08 to 2026-12-23 had two more types in the
same list, valid on a `PodGroup` too:

- `Pods` with `maxPodsPerDomain` capped the pods of one `PodGroup` per domain,
  enforced per pod in the filter phase.
- `PeerGroups` with `maxGroupsPerDomain` and a `groupSelector` kept a group in
  a single domain and capped the groups selected by label in that domain,
  without a common parent.

They were added for the Job ([KEP-5547]) and Deployment ([KEP-6276])
integrations, which create one `PodGroup` and no `CompositePodGroup`. Both are
left out of alpha:

- A cap on the pods of one group per domain can be written today with pod
  topology spread constraints or inter-pod anti-affinity. On a `PodGroup` it
  also leaves open whether the group is meant to be packed or spread, and
  what a gang policy applies to.
- The integrations can change. A Job whose pods are grouped into `PodGroup`s
  of a fixed size under a `CompositePodGroup` can use a child limit as it is.
- A limit between groups without a common parent makes the placement of a
  group depend on every other group of its namespace. Its cost with
  preemption is not known.
- `groupSelector` matches labels on `PodGroup` objects, and a user of a Job
  has no way to set them. The Job controller does not copy labels to the
  `PodGroup` it creates.

The prototype implements both, with integration tests and scheduler_perf
workloads. Either can come back as a new `type` value without changing an
existing object, and the list can be added to
`PodGroupSchedulingConstraints` then.

[KEP-5547]: /keps/sig-apps/5547-integrate-workload-with-job
[KEP-6276]: /keps/sig-apps/6276-integrate-workload-with-deployment

### Per-group exclusive flag

An `exclusive` field on each leaf group's constraint, keeping out other
exclusive groups in the same namespace on the same key. Not chosen because
it is limited to one group per domain, excludes every exclusive group of the
namespace without a way to choose which, and could not be extended to
spreading without a second overlapping field. A child limit on the parent
states both the scope and the limit.

### Deriving the type of an entry from its fields

Until 2026-12-16 an entry had no `type`. `maxGroupsPerDomain` alone was a
child limit, and with a `groupSelector` it was a peer limit. On a
`CompositePodGroup`, `maxGroupsPerDomain: 1` and
`maxGroupsPerDomain: 1, groupSelector: {}` then differed only by an absent or
empty object, and meant one child per domain or one group of the whole
namespace per domain. A client that drops empty objects would change one into
the other without a validation error. Rejecting an empty selector closes that
case but takes away the plain way to select every group. `type` only says what
is counted. Every type is a limit per domain, so it does not bring back the
mix of target and action that `scope` had.

### A list map keyed by type

The list could be `listType=map` with `type` as its key, which gives the one
entry per type rule and per-entry ownership in server-side apply. Not chosen:

- Limits at more than one level need several entries of one type. The key
  would then have to become `type` and `key`, and changing the key of a list
  map changes how existing field managers merge it.
- `schedulingConstraints` is immutable, so a second field manager can never
  add or change an entry. Per-entry ownership has no use here.
- The `topology` list next to it is atomic.

The prototype used this shape from 2026-12-16 to 2026-12-17.

### A scope field on TopologyConstraint

The first version of this KEP put the limit into the existing `topology`
list, with a `scope` field on `TopologyConstraint` (`Self`, `Children`, `Pods`
or `Peers`) next to the limit fields. Not chosen:

- `scope` selected both what an entry applies to and what it does,
  co-location or a limit per domain.
- A v1.38 scheduler does not know `scope` and reads
  `{key: rack, scope: Children}` as `{key: rack}`, so it would place all
  children in one rack, the opposite of the request. That needed an enablement
  order, a kube-apiserver warning on create, and removing such objects before
  a scheduler downgrade. An unknown `topologySpread` field is ignored.
- The beta `topology` lists would go from one entry to three.

The prototype used this shape until 2026-12-15. The scheduler logic did not
change with the move.
