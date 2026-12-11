# KEP-6545: Child Topology Placement for CompositePodGroups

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
  - [DRA topology driver](#dra-topology-driver)
  - [Per-group exclusive flag](#per-group-exclusive-flag)
  - [A separate childTopology field](#a-separate-childtopology-field)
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

This KEP adds a topology constraint on a `CompositePodGroup` that limits how
many of its direct children (`PodGroup`s or child `CompositePodGroup`s) can be
placed in the same domain of a node label. A constraint with `scope: Children`
and `maxGroupsPerDomain: 1` gives every child a domain of its own. That is the
exclusive placement LeaderWorkerSet and JobSet implement today by injecting
inter-pod affinity and anti-affinity.

kube-scheduler enforces the constraint while it generates placements for each
child, so a whole child group is checked against a domain before the domain is
chosen. It works together with gang scheduling and with the existing
co-location constraint from [KEP-5732], which becomes `scope: Self`.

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
- Work with gang scheduling on the parent and with `scope: Self` constraints at
  any level of the tree.
- Give LeaderWorkerSet and JobSet a native target for exclusive placement
  between the groups of one workload.

### Non-Goals

- Exclusion across workloads, meaning across separate `CompositePodGroup`
  trees, namespaces or priorities. The controller annotations stay for that
  in alpha, which is the split the JobSet side asked for in
  [kubernetes/kubernetes#142690] and [kubernetes-sigs/jobset#1363]. A selector
  on the constraint can be added later.
- Keeping pods that are not part of the workload out of a domain. Taints
  remain the tool for that.
- Spreading semantics such as `maxSkew`, `minDomains` or `whenUnsatisfiable`.
  The API leaves room to add them.
- Preferred (soft) constraints. KEP-5732 lists them as a separate future
  extension.
- Enforcement after pods are bound. Like
  `requiredDuringSchedulingIgnoredDuringExecution`, the constraint is checked
  at scheduling time only.
- Changes to the `scheduling/v1` building block types that controllers embed
  in their CRDs.

## Proposal

Add two optional fields to `TopologyConstraint`: `scope` and
`maxGroupsPerDomain`. `scope: Self`, the default, is the current behavior.
`scope: Children` is only valid on a `CompositePodGroup`. It keeps each direct
child within a single domain of `key` and caps the number of children per
domain at `maxGroupsPerDomain`.

A child's topology preference applies only within domains allowed by its parent.
For example, with `maxGroupsPerDomain: 1` per rack, a rack already occupied by a
sibling is ineligible even if the incoming child would fit on a single host
there. Under the [proposed preferred topology level for PodGroups](https://github.com/kubernetes/kubernetes/issues/143860),
the child could instead span hosts in another eligible rack if that rack has
enough capacity to satisfy `minCount`.

A `CompositePodGroup` can then hold one `Self` and one `Children` constraint,
for example "the whole workload in one zone, each replica in its own rack".

### User Stories

#### Story 1: LeaderWorkerSet replicas, one per rack

An LWS has 4 replicas of 8 pods each. Each replica must run inside one rack
and no two replicas may share a rack, so every replica gets a full NVLink
domain. With gang scheduling on the root, the LWS starts only when 4 racks
can each hold a whole replica.

#### Story 2: Multi-slice JobSet

A JobSet runs N child Jobs, each on its own accelerator slice. The slice is a
node label. JobSet builds a root `CompositePodGroup` with one child per Job
and sets `scope: Children` on the slice label.

#### Story 3: A bounded number of groups per block

A workload with 8 child PodGroups must use 2 network blocks with at most 4
children per block. It sets `maxGroupsPerDomain: 4`.

### Notes/Constraints/Caveats

- A domain is a value of the node label `key`, as in KEP-5732. The limit
  assumes that a node has one value per key and that finer levels nest inside
  coarser ones. Topologies that are not a tree, and domains that belong to
  devices instead of nodes, are out of scope.
- The constraint covers siblings under one parent. Two LeaderWorkerSets or two
  JobSets can still share a domain. The annotations exclude across workloads
  today, so moving to this constraint is not a drop-in replacement for every
  user. [kubernetes-sigs/lws#1377] proposes separating the two cases in LWS
  with `scope: Own` and `scope: All`. `Own` would map to this constraint.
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

- **Older kube-scheduler reads the constraint as co-location.** A v1.38
  scheduler does not know `scope` and reads `{key: rack, scope: Children}` as
  `{key: rack}`, so it places all children in one rack. Mitigated by the
  enablement order and the kube-apiserver warning described in
  [Version Skew Strategy](#version-skew-strategy). From v1.39 on, every
  scheduler skips `Children` entries when it computes co-location, so the
  problem is limited to schedulers older than the release that adds the field.
- **Scheduling latency.** A child is evaluated as a whole group against
  several domains, which costs more than per-pod affinity on small clusters.
  Counting sibling occupancy takes under 1 ms per child in the prototype. The
  larger cost is the number of placements evaluated, which the placement limit
  in [Scheduler Behavior](#scheduler-behavior) bounds. Alpha requires that the
  constraint adds no cost over the same workload with a `Self` constraint per
  child.
- **Divergence from controller semantics.** Controllers keep their annotation
  path for cross-workload exclusion until there is an answer for it.

## Design Details

### API

`TopologyConstraint` in `k8s.io/api/scheduling` is shared by
`PodGroupSchedulingConstraints` and `CompositePodGroupSchedulingConstraints`.

```go
// TopologyConstraint defines a topology constraint for a PodGroup or CompositePodGroup.
type TopologyConstraint struct {
	// key specifies the key of the node label representing the topology domain.
	// +required
	Key string `json:"key"`

	// scope selects what the constraint applies to.
	// Self: all pods of this group are placed in a single domain of key.
	// Children: each direct child of this CompositePodGroup is placed in a single
	// domain of key, and at most maxGroupsPerDomain children share a domain.
	// Children is only valid on a CompositePodGroup.
	// kube-scheduler versions older than v1.39 read a Children entry as Self.
	// Defaults to Self.
	// +optional
	// +featureGate=TopologyChildPlacement
	Scope *TopologyConstraintScope `json:"scope,omitempty"`

	// maxGroupsPerDomain is the maximum number of direct children of this
	// CompositePodGroup that may have pods in the same domain of key.
	// 1 gives each child a domain of its own.
	// Required when scope is Children, forbidden otherwise.
	// +optional
	// +k8s:minimum=1
	// +featureGate=TopologyChildPlacement
	MaxGroupsPerDomain *int32 `json:"maxGroupsPerDomain,omitempty"`
}

// +enum
type TopologyConstraintScope string

const (
	TopologyConstraintScopeSelf     TopologyConstraintScope = "Self"
	TopologyConstraintScopeChildren TopologyConstraintScope = "Children"
)
```

The feature gate name is provisional.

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
    - key: example.com/rack
      scope: Children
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

- On `PodGroupSchedulingConstraints`, `scope: Children` and
  `maxGroupsPerDomain` are rejected.
- On `CompositePodGroupSchedulingConstraints`, the `topology` list allows up to
  two entries, at most one with `scope: Self` and at most one with
  `scope: Children`. Today the list has `maxItems=1`.
- If both are set, the `Children` key must differ from the `Self` key. Keeping
  every child in the same single domain and in different domains at once
  cannot be satisfied with `maxGroupsPerDomain: 1`, and is redundant otherwise.
- `maxGroupsPerDomain` is required with `Children` and forbidden with `Self`.
- `schedulingConstraints` on a `CompositePodGroup` is immutable, and the new
  fields follow that.
- The same rules apply to the `PodGroupTemplate` and `CompositePodGroupTemplate`
  of a `Workload`.
- The element type is shared, so the rules that differ between `PodGroup` and
  `CompositePodGroup` are hand-written. The enum, `minimum` and `maxItems` rules
  are declarative.
- When the feature gate is disabled, a new object with a `Children` entry has
  that whole entry dropped. Clearing only `scope` would turn the entry into a
  `Self` constraint. Objects that already use the fields keep them on update.
- When a `CompositePodGroup` or `Workload` with a `Children` entry is created,
  kube-apiserver returns a warning that kube-scheduler versions older than
  v1.39 read the entry as co-location of all children. The field
  documentation says the same.

### Scheduler Behavior

KEP-5732 implements topology placement as the `TopologyPlacementGenerator`
plugin at the `PlacementGenerate` extension point. KEP-6012 runs the parent's
placement first and then schedules each child inside it, with assignments of
earlier children assumed in the snapshot.

This KEP extends `TopologyPlacementGenerator`. When it generates placements
for a child whose parent has a `Children` constraint on key K with limit M:

1. It reads the parent from the snapshot's `CompositePodGroup` lister and its
   siblings from the parent's `CompositePodGroupState`.
2. For each domain of K, it counts the siblings with at least one scheduled or
   assumed pod there. A sibling `CompositePodGroup` counts once for its whole
   subtree. Pods assumed earlier in the same cycle are visible, because
   assuming a pod updates the snapshot's pod group state.
3. It drops the domains where the count has reached M.
4. It keeps the child inside a single domain of K. If the child also has its
   own `Self` constraint on a finer key, placements are generated per
   pair of (K domain, own domain).
5. If the child already has scheduled pods, it stays pinned to their domain,
   as today, even if siblings filled that domain while the feature was off.

The plugin ignores `Children` entries when it computes a group's own
co-location domain, with the gate on or off, so a `Children` entry is never
read as `Self` by a scheduler that knows the field.

The scheduler evaluates only a share of the generated placements. When
`PercentageOfPlacementsToScore` is 0, KEP-5732 derives that share from the
summed node count of the generated placements, from 100% for small sets down
to 10% at 5,000 nodes. Filtering out full domains shrinks that sum, so the
share grows as siblings fill the cluster: with 500 racks and 250 children,
the last child evaluated about 55% of the remaining racks instead of 10%. This
KEP computes the share from the larger of the summed count and the number of
nodes in scope (the parent's placement, or the whole cluster). The two are
equal when the generated placements cover the scope, as they do for a `Self`
constraint, and overlapping placements keep today's behavior. Generators that
remove placements no longer raise the share.

With this change, median scheduling time for one gang root in the alpha
implementation on base `1713caffe1c`, three runs per workload:

| Nodes, racks, children x pods | `Children` constraint | `Self` rack per child, racks shared | Affinity and anti-affinity on every pod |
|---|---|---|---|
| 1,000, 100, 100 x 20 | 7.2 s | 12.2 s | 3.2 s |
| 5,000, 500, 250 x 20 | 16.5 s | 21.5 s | 24.5 s |

The affinity workload has no topology constraint, so each child is evaluated
against a single placement and the filters pick the rack pod by pod. On small
clusters it stays faster. These runs had opportunistic batching disabled,
under a scheduler configuration in which pods without affinity terms can be
signed. With batching enabled the `Children` workload took 6.2 s and 13.5 s.
The affinity workload did not change, because its pods cannot be signed.
Durations are sampled once per second.

[kubernetes/kubernetes#142726] also has to settle how
`PercentageOfPlacementsToScore` applies to children served from its placement
cache, and one option raised there is to evaluate all placements for them.
The limit described here applies to children evaluated without the cache,
which in alpha includes every child under a `Children` constraint.

No new scoring is added in alpha. Existing placement scorers choose among the
domains that remain.

A child rejected because every domain is at the limit is reported as
unschedulable by `TopologyPlacementGenerator`. The plugin registers for node
add and node label updates, and for assigned pod deletion when the gate is on,
so the child is retried when a domain frees up. Today placement generation
plugins are not consulted for queueing events, and a rejection at placement
generation is not reported as a fit error. Both need a small fix, which also
helps the existing topology-aware scheduling.

Counting rules:

- Pods on nodes without the label hold no domain.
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
  domain too. This can delay a child and cannot break the limit.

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
`Children` constraint, as it is for pods that cannot be signed.

Enabling it needs one rule in the cache. Under a `Children` constraint,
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
| Proposed alpha, batching on and placement cache bypassed under `Children` | 14.5 s |
| Batching and placement cache on, with the rule | 3.5 s |

On an earlier base, the same workload took 13.5 s with the cache and without
the rule, and 2.5 s with it.

A test compares what the cache reuses with a fresh evaluation from the same
snapshot. When the rack with the highest raw score leaves the candidate set,
renormalizing over the remaining racks gives the same score as a fresh
calculation (200), and without renormalization the cached score is 166 and
the test fails.

Enabling the cache under a `Children` constraint is planned for beta.

[kubernetes/kubernetes#142726]: https://github.com/kubernetes/kubernetes/issues/142726

### Mapping from LeaderWorkerSet and JobSet

This section describes how the consumers would use the constraint. Their
changes happen in their own repositories.

**LeaderWorkerSet.** In WAS mode, LWS builds a root `CompositePodGroup` with one
child per replica. `spec.placementPolicy` with `type: ExclusiveTopology` and
`topology: K` excludes every exclusive LWS in the namespace today, which this
constraint does not cover. [kubernetes-sigs/lws#1377] proposes a `scope` field
for it. With `scope: Own`, the policy would map to a `Children` constraint on
K with `maxGroupsPerDomain: 1` on the root, and LWS would stop injecting
affinity for that level. `scope: All` would keep the anti-affinity path, and
the proposed `enforcement: Preferred` has no equivalent here.

**JobSet.** In JobSet's gang-of-gangs design
([kubernetes-sigs/jobset#1367]), per-Job leaf `PodGroup`s sit under one
`CompositePodGroup` per replicated job. A `Children` constraint there keeps the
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

Existing tests that assume `maxItems=1` on `CompositePodGroup` topology
constraints, in the strategy and declarative validation tests, are updated.

##### Unit tests

- `k8s.io/kubernetes/pkg/apis/scheduling/validation`: `2026-12-08` - `97.4`
- `k8s.io/kubernetes/pkg/registry/scheduling/compositepodgroup`: `2026-12-08` - `84.6`
- `k8s.io/kubernetes/pkg/registry/scheduling/podgroup`: `2026-12-08` - `88.4`
- `k8s.io/kubernetes/pkg/registry/scheduling/workload`: `2026-12-08` - `97.7`
- `k8s.io/kubernetes/pkg/scheduler`: `2026-12-08` - `87.0`
- `k8s.io/kubernetes/pkg/scheduler/backend/cache`: `2026-12-08` - `87.8`
- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/topologyaware`: `2026-12-08` - `91.1`

Cases: `Children` rejected on `PodGroup`, the entry count and key rules,
required and forbidden combinations, gate on and off, the warning on create.
Detached children and unobserved pod groups in the cache, with concurrent
readers under the race detector. Domain filtering with
scheduled, assumed and forgotten sibling pods, composite siblings, a child
pinned to a full domain, and a stored `Children` entry with the gate off. The
placement limit computed from the nodes in scope when the generator removes
placements.

##### Integration tests

In `test/integration/scheduler/podgroup/topology_aware_scheduling`:

- Gang parent with `maxGroupsPerDomain: 1` and fewer free racks than
  `minGroupCount`: nothing binds, and the workload schedules once a rack frees.
- Basic parent with children in separate cycles.
- One rack that a sibling holds and that has room for the whole second child:
  the second child stays pending, and all its pods land in a second rack once
  that rack is added. With `scope: Children` as the API, this case passes in
  the alpha prototype on base `1713caffe1c` and fails when the feature gate
  is off.
- `Self` and `Children` on one parent.
- Preemption in a free domain while the rack of a sibling has room.
- Replacement of a deleted child, with the same name, while the old pods
  terminate.
- A child deleted without its finalizer while no scheduler runs: after a
  scheduler starts, its sibling stays out of the rack the old pod is in.
- Once a preferred topology level exists: one child per rack, rack A held by
  a sibling with a free host that fits the whole child, rack B fitting
  `minCount` only across hosts. The child lands in rack B, and stays pending
  when rack B cannot fit `minCount`.

scheduler_perf: exclusive placement with this constraint against injected
pod affinity and anti-affinity, and against children packed by their own
`Self` constraint, at 1,000 and 5,000 nodes.

##### e2e tests

None for alpha. The integration tests cover the scenario below.

For beta, an e2e test is planned next to the topology-aware scheduling tests
in `test/e2e/scheduling`, following the pattern KEP-5732 uses there. Two nodes
are labelled as two topology domains. A `CompositePodGroup` has a `Children`
constraint with `maxGroupsPerDomain: 1` and two child `PodGroup`s. Only the
first domain has capacity, enough for both children. The first child is
scheduled there. The second child stays pending and reports `Unschedulable`.
After the second domain gets capacity, all pods of the second child are
scheduled in it.

### Graduation Criteria

#### Alpha

- Feature gate `TopologyChildPlacement`, disabled by default.
- API fields, validation and scheduler support for `maxGroupsPerDomain >= 1`.
- Unit and integration tests. scheduler_perf numbers published, showing no
  measurable cost over the same workload with a `Self` constraint per child.
- Placement caching disabled under a `Children` constraint.
- Pods of a deleted child hold their domain until they are gone.

#### Beta

- At least one workload controller uses the constraint and gives feedback.
- Every kube-scheduler version within the supported skew of the beta
  kube-apiserver skips `Children` entries when it computes co-location (true
  once the oldest supported scheduler is v1.39), so enabling the gate by
  default cannot invert the constraint.
- Decision on cross-workload exclusion.
- Cluster autoscaling components are aware of the constraint, together with
  the topology constraints of KEP-5732.
- Placement caching enabled under a `Children` constraint, if
  [kubernetes/kubernetes#142726] has merged.
- Metrics and an unschedulable message that names the key and the full
  domains.
- e2e tests.

#### GA

- Feedback from at least two workload controllers.
- No open bugs on the counting rules.

### Upgrade / Downgrade Strategy

Upgrade: upgrade every kube-scheduler to v1.39 or later first, then enable
the gate on kube-apiserver and kube-scheduler. A v1.39 scheduler with the gate
disabled ignores `Children` entries, so the order of enabling the gate between
the two components does not matter once all schedulers run v1.39.

Downgrade within versions that know the field (v1.39 and later): disabling the
gate keeps stored values, and the scheduler stops enforcing them, so new
children may share domains. New `Children` entries are dropped on create.

Downgrade of kube-scheduler to a version without the field (v1.38): stored
`Children` entries would be read as co-location. Before such a downgrade,
delete the `CompositePodGroup` objects that have a `Children` entry, or make
sure the controllers that own them have switched back to their own exclusive
mechanism.

Controllers keep their own exclusive mechanism until the whole control plane
enforces the constraint.

### Version Skew Strategy

kube-scheduler may be one minor version older than kube-apiserver. A v1.38
scheduler does not know `scope`, decodes a `Children` entry as a plain `{key}`
constraint and co-locates all children in one domain, the opposite of the
request. From v1.39, the scheduler skips `Children` entries when it computes a
group's own co-location domain, with the gate on or off.

Mitigations for alpha:

- The gate is enabled on kube-apiserver only after every kube-scheduler runs
  v1.39 or later. This is part of the feature documentation.
- kube-apiserver warns on create of an object with a `Children` entry that
  older schedulers read it as co-location (see [Validation](#validation)).
- A kube-apiserver with the gate disabled drops `Children` entries on create,
  so in an HA control plane with mixed gate settings, new entries only appear
  through an API server that has the gate enabled.

By beta, the oldest kube-scheduler within the supported skew is v1.39, so the
inversion can no longer happen with the gate enabled by default.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `TopologyChildPlacement`
  - Components depending on the feature gate: kube-apiserver, kube-scheduler

Also requires the `CompositePodGroup` and `TopologyAwareWorkloadScheduling`
gates.

###### Does enabling the feature change any default behavior?

No. Only objects that set `scope: Children` are affected.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Stored objects keep the fields. The scheduler stops enforcing them, so
new children may share domains. Running pods are not moved.

###### What happens if we reenable the feature if it was previously rolled back?

Enforcement resumes for new scheduling cycles. Children placed while the
feature was off keep their domains, even if that exceeds the limit.

###### Are there any tests for feature enablement/disablement?

Unit tests for dropping disabled fields in the `CompositePodGroup`, `PodGroup`
and `Workload` strategies, and for the scheduler ignoring a stored `Children`
entry with the gate off.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

A bug that drops every domain leaves new children Pending. Running workloads
are not affected.

If the gate is enabled on kube-apiserver while a v1.38 kube-scheduler is still
running, that scheduler co-locates the children of new workloads with a
`Children` entry instead of separating them. Already running pods are not
moved. Enable the gate only after every scheduler runs v1.39 or later, and
remove such objects before downgrading a scheduler to v1.38 (see
[Upgrade / Downgrade Strategy](#upgrade--downgrade-strategy)).

###### What specific metrics should inform a rollback?

`scheduler_pending_pods` and unschedulable attempts attributed to
`TopologyPlacementGenerator` for workloads that use the constraint.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Will be tested before beta, including a v1.39 kube-scheduler with the gate
disabled reading stored `Children` entries, which must leave children
unconstrained rather than co-located.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

By listing `CompositePodGroup` objects with a `Children` topology constraint.

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: pods of different children are on nodes with different values
    of the constraint's label. Children that cannot be placed report an
    unschedulable condition from `TopologyPlacementGenerator`.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

The existing pod scheduling SLOs. A workload using the constraint should not
take longer to schedule than the same workload with a `Self` topology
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

`CompositePodGroup` and `Workload` grow by one optional topology entry of a few
dozen bytes when the feature is used.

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

[kubernetes/kubernetes#142690]: https://github.com/kubernetes/kubernetes/issues/142690

## Drawbacks

- Sibling-only scope covers less than today's annotations, so controllers keep
  two paths for a while.
- `CompositePodGroup` topology constraints go from one entry to two on an API
  that reached beta in v1.38.

## Alternatives

### Injected pod anti-affinity

The status quo. It is per pod, the leader commits the domain, it does not
compose with gang scheduling, the scope is fixed by each controller, and
other placers cannot see it. See
[Motivation](#motivation).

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

### Per-group exclusive flag

An `exclusive` field on each leaf group's constraint, keeping out other
exclusive groups in the same namespace on the same key. It covers exclusion
across workloads, which this KEP does not. Not chosen because it needs
matching across objects, is limited to one group per domain, and could not be
extended to spreading without a second overlapping field.

### A separate childTopology field

A second list on `CompositePodGroupSchedulingConstraints` only:

```go
type CompositePodGroupSchedulingConstraints struct {
	Topology []TopologyConstraint // unchanged, co-location
	// +featureGate=TopologyChildPlacement
	// +k8s:maxItems=1
	ChildTopology []ChildTopologyConstraint `json:"childTopology,omitempty"`
}

type ChildTopologyConstraint struct {
	Key string `json:"key"`
	// +k8s:minimum=1
	MaxGroupsPerDomain int32 `json:"maxGroupsPerDomain"`
}
```

An older scheduler ignores an unknown field, so in the worst case children
share domains instead of being co-located. The beta `topology` list would keep
`maxItems=1`, and `PodGroup` validation would need no change.

This is an open design decision for API review. `scope: Children` is the
current proposal and the shape the implementation and tests use. The case for
the separate field: a v1.38 scheduler would ignore it, while it can misread
`scope: Children` as co-location.

The case for a single `TopologyConstraint`: the separate field adds a second
list type next to `topology` for what is one concept, a topology constraint at
a level of the tree, and moves away from the one type that both co-location
and placement across children can extend, including spreading fields later.
The skew problem it avoids is limited to v1.38 schedulers and is handled by
the enablement order in [Version Skew Strategy](#version-skew-strategy).
