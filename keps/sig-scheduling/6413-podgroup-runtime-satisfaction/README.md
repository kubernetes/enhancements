# KEP-6413: PodGroup runtime satisfaction condition

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [What the scheduler reports today](#what-the-scheduler-reports-today)
  - [What controllers do today](#what-controllers-do-today)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1: a user asks whether a replica is healthy](#story-1-a-user-asks-whether-a-replica-is-healthy)
    - [Story 2: a workload controller explains a replica that lost a member](#story-2-a-workload-controller-explains-a-replica-that-lost-a-member)
    - [Story 3: a dashboard shows degraded gangs](#story-3-a-dashboard-shows-degraded-gangs)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API changes](#api-changes)
  - [Condition semantics](#condition-semantics)
  - [Where the condition is computed and written](#where-the-condition-is-computed-and-written)
  - [Interaction with other Workload-Aware Scheduling features](#interaction-with-other-workload-aware-scheduling-features)
  - [Consumers](#consumers)
    - [LeaderWorkerSet integration sketch](#leaderworkerset-integration-sketch)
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
- [Future work: a recovery policy for gangs](#future-work-a-recovery-policy-for-gangs)
  - [Use cases](#use-cases)
  - [Shape, if it is pursued](#shape-if-it-is-pursued)
- [Open Questions](#open-questions)
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [ ] (R) Design details are appropriately documented
- [ ] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [ ] e2e Tests for all Beta API Operations (endpoints)
  - [ ] (R) Ensure that all e2e tests have been promoted to conformance for GA
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [ ] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://git.k8s.io/community/contributors/devel/sig-architecture/conformance-tests.md)
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation (e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes)

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

`PodGroup` status declares two condition types. `DisruptionTarget` marks a
group that is about to be terminated by a disruption such as preemption.
`PodGroupInitiallyScheduled` reports initial placement and is
terminal by design: once it is `True` it never reverts, "even if pods are
subsequently evicted and group constraints are no longer met". Neither reports
how many members the group currently has. A workload controller, a disruption
controller or a user asking "is this gang currently intact" has no answer to
read, and each one re-derives it from the member pods instead.

This KEP adds one condition, `PodGroupSatisfied`, reporting whether the group
currently has at least `minCount` scheduled members. It transitions in both
directions for the life of the group. It is computed from per-group state the
scheduler cache already maintains, and it changes no scheduling behavior.

`PodGroup` already carries a `[]metav1.Condition`, so this adds no field and
no schema change. The whole feature is a new condition value written by
kube-scheduler behind a feature gate.

## Motivation

### What the scheduler reports today

`PodGroupInitiallyScheduled` is documented in
`staging/src/k8s.io/api/scheduling/v1beta1/types.go` as terminal: "Once this
condition transitions to True, it serves as a terminal state and will never
revert to False, even if pods are subsequently evicted and group constraints
are no longer met." The scheduler enforces that in
`updateInitiallyScheduledCondition` (`pkg/scheduler/schedule_one_podgroup.go`),
which skips the write once the cache reports the group as initially scheduled
(`IsGroupInitiallyScheduled`), including a `True` the scheduler has written but
the cache has not observed yet (`AssumeGroupInitiallyScheduled`,
[kubernetes/kubernetes#142777]). The other declared condition,
`DisruptionTarget`, describes an impending disruption, not the group's current
membership.

[KEP-4671] is explicit that this is a known gap rather than a decision against
live status. It records, as a possible future extension, "a more robust status
lifecycle mechanism capable of reflecting live post-scheduling state changes,
including current pod counts", and notes that "a new, separate component"
might own it. It also states that "scheduled pods may later be evicted or
impacted by node failures, but the `PodGroup` status will not track these
post-scheduling disruptions". No issue or KEP has picked that up, and
[kubernetes/kubernetes#136334] is where the need was most recently raised.

The information itself is not missing, only unexposed. The scheduler cache
keeps a `podGroupState` per known group
(`pkg/scheduler/backend/cache/podgroupstate.go`). Unscheduled members enter it
through `AddPodGroupMember`, `UpdatePodGroupMember` and
`RemovePodGroupMember`, assumed members through `AssumePod` and `ForgetPod`,
and assigned members through the cache's `AddPod`, `UpdatePod` and
`RemovePod`. `ScheduledPodsCount()` on that state is exactly the number the
gang plugin compares against `minCount` when admitting members. Nothing
publishes it.

### What controllers do today

Every consumer that needs to know whether a group still has `minCount`
members scheduled derives it from pods, and none of them can see the members
that kube-scheduler has assumed but not yet bound.

**LeaderWorkerSet** reads its members' `PodScheduled` conditions. Since
[kubernetes-sigs/lws#1129], `RecreateGroupAfterStart` tells a starting group
from one that the scheduler tried and failed to place (a member with
`PodScheduled=False` for a reason other than `SchedulingGated`,
`groupStartState` in `pkg/controllers/pod_controller.go`) and records a
`GroupUnschedulable` event for the second, and the `Progressing` condition
reports how many replicas have a leader that cannot be scheduled. Since
[kubernetes-sigs/lws#1132], a recreated group in the replica and role modes
gets new PodGroups, so `PodGroupInitiallyScheduled` describes each new group's
first placement. LWS KEP-666 ([kubernetes-sigs/lws#979]) states that this
condition "is not replica health", and LWS derives replica health from pods.
Two gaps remain:

- Members that kube-scheduler has assumed but not yet bound. The scheduler
  assumes the members of an admitted gang in one pod group cycle and then
  binds each in its own binding cycle. Until its Binding is written, a member
  has no `spec.nodeName` and keeps its previous `PodScheduled` condition, which
  is `False` if an earlier attempt failed. In that window LWS can report a
  group that the scheduler has admitted as unschedulable, and `PreBind` work
  such as volume provisioning or DRA allocation can make the window long.
- Whether a group that formed still has `minCount` members scheduled. Under
  `restartPolicy: None`, a worker that its StatefulSet recreates joins the
  existing PodGroup, as does a recreated replica when one gang spans the whole
  LeaderWorkerSet, and `PodGroupInitiallyScheduled` stays `True` in both
  cases. LWS counts unschedulable replicas by their leaders only. It could
  count a group's bound members by listing its pods, but that count would
  also miss assumed members.

**The multi-pod PodDisruptionBudget KEP** (KEP-5682,
[kubernetes/enhancements#5671]) defines a replica as healthy "if and only if
`healthy_pods` >= `minCount`", and has the disruption controller fetch the
`PodGroup`, read `minCount` out of its spec, and count healthy member pods
itself.

**JobSet** records "recover one failed component" as future work in its gang
KEP ([kubernetes-sigs/jobset#1253]): "partial eviction and rescheduling of an
individual ReplicatedJob remain future work".

**StatefulSet and Deployment** integrations ([KEP-6277], [KEP-6276]) bring
gang policies to in-tree controllers, which widens the set of consumers that
will ask this question. The KEP-6277 document was merged and then reverted
([kubernetes/enhancements#6451]), so it is cited here by its tracking issue.

None of them can read the group's current state from the group itself, so
each derives its own view from pods.

### Goals

- Report, in `PodGroup` status, whether the group currently has at least
  `minCount` scheduled members, in a form that transitions in both directions.
- Give that signal a single definition of "scheduled", the one the gang plugin
  itself uses, so consumers agree with the scheduler and with each other.
- Change no scheduling behavior and no API schema.

### Non-Goals

- **A recovery policy for gangs.** Whether a gang owner can choose how
  replacement members are admitted after initial placement is a separate
  question, deferred to
  [Future work](#future-work-a-recovery-policy-for-gangs) pending agreement on
  the use cases. This includes a `minAvailable` floor for a group that has
  already been admitted: the WG position recorded in
  [kubernetes/kubernetes#142330] is that such a floor is a disruption-policy
  concept that needs its own KEP.
- Rescheduling or replacing members. This KEP creates no pods, evicts no pods
  and moves no pods. Those remain controller responsibilities.
- Changing what `minCount` means, or how initial placement works.
- Changing the meaning or the terminal nature of
  `PodGroupInitiallyScheduled`.
- Workload-aware handling of planned disruption, owned by `disruptionMode`
  ([KEP-5710]) and EvictionRequest ([KEP-4563]).

## Proposal

Add a condition type `PodGroupSatisfied` to `PodGroup.status.conditions`.

It is `True` when the number of scheduled members is at least the effective
`minCount`, and `False` otherwise. A member counts as scheduled when
kube-scheduler has assumed it onto a node or when it is assigned to one
(`spec.nodeName` is set). An assumed member therefore counts before the bound
Pod, with `spec.nodeName` set, is visible through the API, so `True` does not
mean that every member has `spec.nodeName` set. It also does not mean that any
member is running or Ready: the condition reports scheduling, not workload
health, which stays with the controller that owns the group. This is the same
count that the gang plugin checks against `minCount`; see
[Condition semantics](#condition-semantics). Unlike
`PodGroupInitiallyScheduled` the condition transitions in both directions for
the life of the group.

The condition is observational. No scheduler decision reads it.

In alpha, kube-scheduler writes the condition only for leaf `PodGroup`s, the
objects whose members are pods. A `CompositePodGroup` ([KEP-6012]) does not
get the condition. What satisfaction means for a hierarchy, where
`minGroupCount` counts child groups rather than pods, is an
[open question](#open-questions), and resolving it is a
[beta graduation criterion](#beta).

### User Stories

#### Story 1: a user asks whether a replica is healthy

A user runs a tensor-parallel model as a four-pod gang. A node is
drained and one worker is evicted. Today `kubectl describe podgroup` shows
`PodGroupInitiallyScheduled=True` and nothing else, which is the same output
as a fully healthy group. With this KEP the group also shows
`PodGroupSatisfied=False`, reason `BelowMinCount`, message `3 of 4 members
scheduled`, and it flips back to `True` when the replacement lands.

#### Story 2: a workload controller explains a replica that lost a member

A LeaderWorkerSet with `restartPolicy: None` runs each replica as a gang. A
worker is evicted, its StatefulSet recreates it, and the scheduler cannot
place the replacement. The replica's PodGroup still shows
`PodGroupInitiallyScheduled=True`, and because LWS counts unschedulable
replicas by their leaders, its status does not say that this replica is
waiting for the scheduler. With this KEP, LWS can read
`PodGroupSatisfied=False`, reason `BelowMinCount`, from the PodGroup it
already caches and report that the replica is below its gang minimum, without
listing the replica's worker pods. `PodGroupInitiallyScheduled` still answers
whether the group ever formed, and `PodGroupSatisfied` whether it has
`minCount` members scheduled now.

#### Story 3: a dashboard shows degraded gangs

A platform team wants an alert for gangs that have been below `minCount` for
more than a few minutes, which today requires joining pod-level metrics
against `PodGroup` specs. A condition with a `LastTransitionTime`, plus the
transition metric this KEP adds, makes that a single query.

### Notes/Constraints/Caveats

- The scheduler writes `PodGroup` status only from inside a group scheduling
  cycle today. A group that loses members is not being scheduled, so the
  condition needs a write path outside the cycle. See
  [Where the condition is computed and written](#where-the-condition-is-computed-and-written).
- Members leave the cache on the pod delete event, not when a deletion
  timestamp is set. The scheduler's pod informer excludes `Succeeded` and
  `Failed` pods, so a member that reaches a terminal phase (for example after
  a kubelet eviction) leaves at that point, while a gracefully terminating
  member still counts as scheduled until it is gone. The condition inherits
  that definition. It is stated here
  because a controller that recreates groups will observe the window, and
  because any other choice would make the condition disagree with the
  admission behavior it describes.
- `minCount` is mutable, so the condition can flip without any pod changing.

### Risks and Mitigations

**Status write amplification.** A large group whose members churn could
generate frequent status writes.

*Mitigation:* write only on transitions across the `minCount` boundary, not on
every count change; coalesce same-status updates; route writes through the
asynchronous API-call machinery from [KEP-5229] when it is available so that
informer event handlers never block on the API. The scalability section
bounds the writes per group; measuring the actual write rate is a beta
criterion.

**Consumers treat an observational condition as authoritative for eviction
safety.** A controller could read `PodGroupSatisfied=True` and skip its own
checks in a window where the cache is briefly stale.

*Mitigation:* document the condition as eventually consistent with the same
staleness characteristics as pod status, and keep fail-closed behavior in
consumers such as the PDB path.

**An alpha condition on a GA API.** `PodGroup` is served from `v1beta1` and
`v1alpha3` in v1.38. [KEP-4671] now targets GA in v1.39, the release this KEP
targets for alpha, so this alpha may add a condition type to a GA API.

*Mitigation:* conditions are a `[]metav1.Condition` list with no enumeration
of valid types, so this adds no schema change and no validation change. The
field comment marks the new type as alpha and feature-gated, and the change
goes through API review like any other API change. The condition is only
written when the feature gate is on, and consumers that predate it ignore an
unknown condition type.

**Status writes compete with bindings for kube-scheduler's API budget.**
kube-scheduler's client defaults to 50 QPS with a burst of 100, and bindings
use the same client. Two situations produce many writes at once: enabling the
gate on a running cluster, which gives every existing gang `PodGroup` its
first condition, and a large disruption such as a zone outage, which moves
many groups below `minCount` together.

*Mitigation:* the status writer has its own rate limit, set well below the
client's QPS, so it cannot use up the budget that bindings need. Backfill
after enablement and bursts after a disruption are spread out by that limit
rather than issued at once. The beta criteria include confirming the write
rate on a large cluster.

## Design Details

### API changes

No schema change. `PodGroupStatus.Conditions` already exists. This KEP adds
one known condition type and two reasons as Go constants next to the existing
ones in each served version of the `PodGroup` API types
(`staging/src/k8s.io/api/scheduling/v1beta1/types.go` and `v1alpha3` today,
and `v1` if the GA planned for v1.39 lands first), and documents them in the
`Conditions` field comment, marked as alpha:

```go
const (
	// PodGroupSatisfied reports whether the PodGroup currently has at least
	// minCount scheduled members. Unlike PodGroupInitiallyScheduled, which is
	// terminal, this condition transitions in both directions for the life of
	// the PodGroup.
	PodGroupSatisfied string = "PodGroupSatisfied"

	// BelowMinCount reason in the PodGroupSatisfied condition indicates that
	// fewer than minCount members are currently scheduled.
	BelowMinCount string = "BelowMinCount"

	// MinCountSatisfied reason in the PodGroupSatisfied condition indicates
	// that at least minCount members are currently scheduled.
	MinCountSatisfied string = "MinCountSatisfied"
)
```

Because no field is added, kube-apiserver needs no change and the feature gate
is scheduler-only.

### Condition semantics

"Scheduled" means assumed plus assigned members: `ScheduledPodsCount()` on the
group's state in the scheduler cache, which the scheduler passes to the gang
plugin's `PlacementFeasible` as `PlacementProgress.Scheduled` to compare
against `minCount`. The effective `minCount` is the gang policy's value.

| Event | Result |
|---|---|
| Group created, no members scheduled | Condition absent until the first transition is computed. |
| Scheduled count reaches `minCount` | `True`, reason `MinCountSatisfied`, message `N of M members scheduled`. Written alongside `PodGroupInitiallyScheduled=True` on initial placement. |
| A member is deleted, evicted or preempted, dropping the count below `minCount` | `False`, reason `BelowMinCount`. |
| A member reaches the `Succeeded` or `Failed` phase | The member leaves the count when its phase changes, not when the Pod is deleted, because the scheduler's pod informer excludes terminal pods. `False`, reason `BelowMinCount`, if that drops the count below `minCount`. |
| The Node a member is bound to is deleted | No immediate change. The condition does not react to Node events: the member keeps its `spec.nodeName` and stays in the count until the pod garbage collector (PodGC) in kube-controller-manager finds the Pod bound to a Node that no longer exists, marks it `Failed` and deletes it. The condition is then recomputed. The transition is delayed by that cleanup, and the condition does not track Node health. |
| A replacement member is scheduled, restoring the count | `True`, reason `MinCountSatisfied`. |
| `minCount` raised above the current count | `False`, reason `BelowMinCount`, with no pod change. |
| `minCount` lowered to or below the current count | `True`. |
| Scheduler restarts | Recomputed once the informer cache syncs; no transition is recorded if the value is unchanged. |

**Members that finish.** Members that reach `Succeeded` leave the count by
design, just as they leave the gang plugin's view: the scheduler's pod
informer does not see terminal pods, so a finished member cannot be told apart
from a lost one. For workloads whose members complete, the controller that
owns `minCount` is expected to lower it as work finishes, which is what the
proposed Job controller change for [kubernetes/kubernetes#142330]
([kubernetes/kubernetes#142628], open) does for a defaulted `minCount`. The count and `minCount` then fall together, and the
condition stays `True` while the Job finishes. With a user-set `minCount`, or a
controller that does not lower it, the condition reports `BelowMinCount` as
members finish. That is accurate: a replacement for a lost member would not be
admitted either. A brief `False` can also appear between a member finishing
and `minCount` dropping.

`LastTransitionTime` changes only on `True`/`False` transitions. The message
may be refreshed on same-status writes, and implementations should coalesce
those.

The condition is written only for `PodGroup`s with a gang scheduling policy.
For a `basic` policy the effective `minCount` is 1, so the condition would
only say that at least one member is scheduled, and `basic` groups can far
outnumber gang ones: with the Job integration ([KEP-5547]), a Job that omits
`spec.scheduling` gets the `basic` policy. Writing the condition for them would
multiply status writes for little information.

### Where the condition is computed and written

The count already exists in the scheduler cache. The work is publishing it.

1. The cache records a pending transition for a group when a member operation
   moves `ScheduledPodsCount()` across the `minCount` boundary, or when a
   `PodGroup` update moves `minCount` across the current count.
2. A status writer in the scheduler consumes pending transitions and patches
   the condition on the `status` subresource with its own patch. It cannot
   go through `updateInitiallyScheduledCondition`, which writes only
   `PodGroupInitiallyScheduled` and skips every write once the group has been
   initially scheduled (the guard that keeps that condition terminal), and
   unlike `util.PatchPodGroupStatus` it sets a `resourceVersion`
   precondition; see below. With `SchedulerAsyncAPICalls` enabled the
   patch goes through the asynchronous API-call queue ([KEP-5229]), which
   needs a new `PodGroup` status patch call type next to today's
   `pod_status_patch` and `pod_binding`; otherwise it is issued from a
   dedicated goroutine, never from an informer event handler. Making the
   existing `PodGroup` status writes asynchronous is tracked in
   [kubernetes/kubernetes#142269], and this writer should build on that work.
   The writer has its own rate limit; see
   [Risks and Mitigations](#risks-and-mitigations).
3. The existing in-cycle writer sets `PodGroupSatisfied=True` alongside
   `PodGroupInitiallyScheduled=True` when a gang is first placed, so the two
   conditions appear together rather than one lagging the other.

The status writer computes the value from the cache when it runs, not when the
transition was recorded, and patches with the `PodGroup`'s `resourceVersion`
as a precondition, recomputing on a conflict. A stale transition therefore
cannot overwrite a newer value, including the one the in-cycle writer sets.
Only the active kube-scheduler leader runs the writer; a new leader behaves
like a restarted scheduler and recomputes once its caches sync.

The scheduler is the right writer because it is the only component that
already distinguishes assumed from assigned members. A separate controller
listing pods would disagree with the scheduler during the assume-to-bind
window and would duplicate the cache; see [Alternatives](#alternatives).

**Clusters with more than one scheduler.** Schedulers do not all see a group's
members the same way. An unscheduled member enters a scheduler's group state
only if that scheduler is responsible for it (its `spec.schedulerName` matches
one of the scheduler's profiles; `responsibleForPod` in
`pkg/scheduler/eventhandlers.go`), and only that scheduler assumes it. An
assigned member enters every scheduler's cache regardless of
`spec.schedulerName`. Each scheduler therefore counts all assigned members of
a group but only the assumed members it placed itself. Two schedulers with the
feature gate enabled can compute different values for the same group while
one of them has assumed members that are not yet bound, and kube-scheduler can
count assigned members of a group that another scheduler placed.

Only the scheduler responsible for a group's members writes
`PodGroupSatisfied` for that group. [KEP-4671] requires all members of a
group to share `spec.schedulerName`, so each group has exactly one such
scheduler. It is the only scheduler whose count includes the group's assumed
members, and it is the one that already writes `PodGroupInitiallyScheduled`
for the group. A scheduler can tell whether it is responsible from any member
it sees, because every member carries its `spec.schedulerName`. Other
schedulers, including kube-scheduler when another scheduler handles the
group, do not write the condition, so a group placed by a scheduler that does
not implement this KEP has no `PodGroupSatisfied` condition. A group whose
members name different schedulers violates [KEP-4671], and kube-scheduler
already fails the scheduling attempt of such a group when it can see the
mismatch; the condition is not defined for it.

### Interaction with other Workload-Aware Scheduling features

- **Gang scheduling ([KEP-4671]).** No behavior change. The condition
  describes the same relation the plugin enforces, without altering it, and
  does not touch `PodGroupInitiallyScheduled`.
- **Workload-aware preemption ([KEP-5710]).** The `PodGroup` API declares a
  `DisruptionTarget` condition for a group that is about to be terminated.
  `PodGroupSatisfied` is complementary: it turns `False` once the
  preempted members have actually terminated. Victim selection is unchanged.
- **Topology-aware workload scheduling ([KEP-5732]).** Unaffected; the
  condition counts members and says nothing about placement.
- **CompositePodGroup ([KEP-6012]).** Alpha writes the condition only for leaf
  `PodGroup`s; see [Proposal](#proposal). Users learn this from the
  kubernetes.io feature documentation, the API reference for `PodGroup`
  conditions and the release note, which will each state that a
  `CompositePodGroup` does not get the condition in alpha. `minGroupCount`
  raises the same runtime question one level up, which is an
  [open question](#open-questions) to resolve for beta. `CompositePodGroup`
  statuses ([kubernetes/kubernetes#140670]) and recursive failure statuses for
  hierarchies ([kubernetes/kubernetes#141860]) have merged, and the beta
  decision should build on them.
- **`disruptionMode` ([KEP-5710]) and EvictionRequest ([KEP-4563]).**
  Orthogonal. Those govern whether members may be disrupted; this reports
  what happened after they were.
- **Workload controller integration ([KEP-6089]).** Controllers that embed
  the gang policy own `minCount`. This KEP asks that the integration
  guidelines tell them to lower `minCount` as members finish, as the proposed
  Job controller change for [kubernetes/kubernetes#142330] does, so that the
  condition stays meaningful for batch controllers other than Job.
- **PodGroup binding phase ([KEP-6574], open).** That KEP proposes a
  `PodGroupPreBind` step that runs after a group's members are scheduled and
  before any of them starts binding. The members stay assumed during that step,
  so the count does not change, but the time between assume and bind can grow.

### Consumers

Each row says what the consumer would gain. No consumer has adopted a design
that reads the condition yet. The
[LeaderWorkerSet integration sketch](#leaderworkerset-integration-sketch)
below shows what one could look like.

| Consumer | What it gains |
|---|---|
| LeaderWorkerSet ([kubernetes-sigs/lws#979]) | Whether a group that formed still has `minCount` members scheduled, counting workers and members that are assumed but not yet bound, read from a PodGroup it already caches. Since [kubernetes-sigs/lws#1132] a recreated group gets new PodGroups, so `PodGroupInitiallyScheduled` already covers a new group's first placement |
| Job ([KEP-5547]) | Loss and restoration of gang satisfaction become observable for gang Jobs, without fixing [kubernetes/kubernetes#142330], where a replacement for one index stays unschedulable after another index completes; the mitigation there is in the Job controller, and lowering `minCount` as indexes succeed also keeps the condition `True` while a Job finishes normally |
| Kueue | The Kueue and WAS integration work plan in the [WG Workload-Aware Scheduling meeting notes] lists keying `waitForPodsReady.recoveryTimeout` on this condition as a proposed backlog item; no Kueue design reads it yet. For batch workloads, `False` can also mean that members finished and the controller has not lowered `minCount` |
| JobSet ([kubernetes-sigs/jobset#1253]) | A signal for the deferred "recover one failed component" work |
| StatefulSet ([KEP-6277]) and Deployment ([KEP-6276]) integrations | Group health in status for gang-enabled sets; KEP-6277 uses `PodGroupInitiallyScheduled` to answer whether a set's group was ever placed |
| Users and dashboards | A direct answer to "is this gang intact", with a transition timestamp |

#### LeaderWorkerSet integration sketch

This is a sketch to discuss with LWS maintainers, not an agreed design. LWS
caches the PodGroups it owns, and each member names its PodGroup in
`spec.schedulingGroup`, so LWS can read the condition without listing worker
pods.

- **Admitted groups that are still binding.** When a PodGroup's `minCount`
  equals its membership, which is the LWS default and required in role mode,
  `PodGroupSatisfied=True` means that every member is assumed or bound. A
  leader that still shows `PodScheduled=False` is then being bound, and LWS
  would not count it in the `Progressing` reason `GroupUnschedulable` or
  record the `GroupUnschedulable` event for it. Recreation decisions do not
  change, because `RecreateGroupAfterStart` holds a starting group and an
  unschedulable one alike.
- **Groups that formed and lost members.** A PodGroup with
  `PodGroupInitiallyScheduled=True` and `PodGroupSatisfied=False` belongs to a
  group that has fewer than `minCount` members scheduled. That alone does not
  mean the group is unschedulable: a replacement may not be created or tried
  yet. LWS could report such replicas as below their gang minimum, workers
  included, and list pods only for them to tell a replacement that is still
  starting from one that the scheduler failed to place.
- **No condition.** The condition is absent until the group first forms, and
  also when the feature gate is off or another scheduler placed the group. LWS
  then keeps its current pod-based checks.

For a new group's first placement, `PodGroupInitiallyScheduled` on its new
PodGroups already says whether the scheduler admitted the group (`True`,
written right after the members are assumed) or failed to place it (`False`,
reason `Unschedulable`), workers included, and LWS can use it without this
KEP. If the Bindings then fail, the scheduler forgets the members, but
`PodGroupInitiallyScheduled` stays `True`. `PodGroupSatisfied` turns `False`
once the count drops below `minCount`.

The gang that spans the whole LeaderWorkerSet keeps one PodGroup while its
replicas are recreated, so there `PodGroupInitiallyScheduled` stays `True`
after the first placement. `PodGroupSatisfied` then says whether the gang is at
`minCount` now, and a missing member's `PodScheduled` condition still says
whether the scheduler failed to place it.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes
necessary to implement this enhancement.

##### Prerequisite testing updates

None identified. The gang plugin and the `PodGroup` status path already have
unit and integration coverage that this KEP extends.

##### Unit tests

- `pkg/scheduler/backend/cache`: transition detection when members are added,
  updated to assigned, and removed, and when `minCount` changes in either
  direction.
- Status writer: coalescing of same-status updates, no write without a
  transition, no write when the gate is off, and no write for a group whose
  members name a scheduler that this one is not responsible for.
- Condition message formatting for counts and for `minCount` changes.

##### Integration tests

- A gang of four is placed; assert `PodGroupSatisfied=True` appears with
  `PodGroupInitiallyScheduled=True`. Delete one member; assert `False` with
  message `3 of 4 members scheduled`. Let the replacement be placed; assert
  `True` again.
- Raise `minCount` above the scheduled count; assert the condition flips with
  no pod change. Lower it again; assert it flips back.
- Restart the scheduler with a degraded group; assert the condition is
  unchanged and no spurious transition is recorded.
- Feature gate disabled: no condition is written, and an existing condition
  from a previous run is left untouched.

##### e2e tests

- One test in the scheduling e2e suite mirroring the first integration case
  against a real cluster, to be promoted with beta graduation.

### Graduation Criteria

#### Alpha

- Feature gate `PodGroupRuntimeSatisfaction` off by default, kube-scheduler
  only.
- Condition implemented, written on transitions, and documented in the API
  field comment.
- Unit and integration tests above.

#### Beta

- Gate on by default.
- Transition and status update metrics in place, and the write-rate
  measurement in the scalability section confirmed on a large cluster,
  including backfill after the gate is enabled.
- At least one true workload controller (for example LeaderWorkerSet) has
  designed the integration with the condition.
- Feedback from at least two consumers.
- Semantics for `CompositePodGroup` hierarchies resolved, including whether a
  `CompositePodGroup` gets an equivalent condition (see
  [Open Questions](#open-questions)), and documented for users.
- e2e test stable.

#### GA

- Two releases at beta with no semantic changes.
- Conformance test for the condition on a gang `PodGroup`.

### Upgrade / Downgrade Strategy

Enabling the gate starts writing the condition for existing gang groups at the
next transition, or on scheduler start once the informer cache syncs; that
backfill is spread out by the status writer's rate limit.
Disabling it stops the writes; a stale `PodGroupSatisfied` condition is left
on the object, is ignored by the scheduler, and disappears when the group is
deleted. A cluster administrator who does not want to wait for that may remove
the stale condition manually through the `status` subresource. No object needs
migration in either direction.

### Version Skew Strategy

kube-scheduler is the only component with a code or feature gate change.
kube-apiserver is still involved, because it stores and serves the condition,
but it needs no change for this feature: conditions are free-form
`metav1.Condition` entries, so a scheduler with the gate on can write the
condition against an older kube-apiserver. Consumers that predate the KEP
ignore an unknown condition type.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `PodGroupRuntimeSatisfaction`
  - Components depending on the feature gate: kube-scheduler

###### Does enabling the feature change any default behavior?

Yes. With the gate enabled, gang `PodGroup`s gain a new condition,
`PodGroupSatisfied`, in `status.conditions`, so clients that inspect
`PodGroup` conditions observe new API state. Scheduling decisions do not
change, because no scheduler decision reads the condition.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Writes stop; a stale condition is inert.

###### What happens if we reenable the feature if it was previously rolled back?

The scheduler resumes writing from current cache state.

###### Are there any tests for feature enablement/disablement?

Yes, planned as unit tests on the status writer and one integration test that
toggles the gate.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

A defect in the status writer could produce excessive writes or a wrong
condition value. Neither touches running pods, since nothing consumes the
condition inside the scheduler.

###### What specific metrics should inform a rollback?

`scheduler_podgroup_satisfaction_transitions_total` rising without bound on a
stable cluster, or apiserver write latency on `podgroups/status`.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

To be done before beta.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

With `scheduler_podgroup_satisfaction_transitions_total` on kube-scheduler, an
aggregate signal across all groups. The counter increases on every write that
changes the status of a `PodGroupSatisfied` condition, including the first
`True` written when a gang is placed, so a non-zero, increasing value shows
that gang `PodGroup`s are exercising the feature. Checking an individual
`PodGroup` is covered by the next question.

###### How can someone using this feature know that it is working for their instance?

Inspect the `PodGroup`. Once its scheduled members reach `minCount`, a gang
`PodGroup` carries `PodGroupSatisfied`, and the condition's status and message
follow the current count.

- [x] API .status
  - Condition name: `PodGroupSatisfied`
  - Other field: message of the form `N of M members scheduled`

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

The condition reflects cache state within the scheduler's normal event
processing latency, comparable to existing pod status updates.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `scheduler_podgroup_satisfaction_status_updates_total`, which
    counts every `podgroups/status` patch that kube-scheduler issues to write
    `PodGroupSatisfied`, with a `result` label of `success` or `error`
  - [Optional] Aggregation method: ratio of `error` results to all results
  - Components exposing the metric: kube-scheduler
- [x] Metrics
  - Metric name: `scheduler_podgroup_satisfaction_transitions_total`
  - Components exposing the metric: kube-scheduler

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

A histogram of time spent below `minCount` per group would help alerting and
is deferred to beta.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No. It builds on the `PodGroup` API and the `GenericWorkload` feature from
[KEP-4671].

### Scalability

###### Will enabling / using this feature result in any new API calls?

Yes: one `podgroups/status` patch per transition across the `minCount`
boundary, plus a one-time backfill when the gate is first enabled, which gives
each existing gang `PodGroup` its first condition. Both go through the status
writer's own rate limit. In a stable cluster transitions are rare, bounded by
member churn, and at most two per group per disruption event (one down, one
back up).

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

One additional condition entry per gang `PodGroup`.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Not expected. Transition detection is a comparison against a count the cache
already maintains, and the write is off the scheduling path. The writes share
kube-scheduler's API client with bindings, so the status writer's own rate
limit keeps them from using up the budget that bindings need. The beta
scalability measurement confirms this.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Negligible: one pending-transition set in the scheduler cache.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

Status writes fail and are retried. Scheduling is unaffected, since nothing in
the scheduling path reads the condition.

###### What are other known failure modes?

- The condition lags reality after a scheduler restart until the informer
  cache syncs.
- A terminating member counts as scheduled until the delete event arrives.

###### What steps should be taken if SLOs are not being met to determine the problem?

Inspect `PodGroup` conditions and scheduler logs at verbosity 4 for the
transition writer.

## Implementation History

- 2026-09-12: Initial draft.
- 2026-09-15: Scope narrowed to the condition after discussion on
  [kubernetes/kubernetes#136334]; the recovery policy moved to future work
  with its use cases.
- 2026-09-22: KEP PR opened, targeting alpha in v1.39.
- 2026-09-28 to 2026-10-02: first review round addressed.
- 2026-11-15: references updated against kubernetes/kubernetes master after
  the v1.38 changes to `PodGroup` status handling, and PRR approval file
  added for alpha in v1.39.
- 2026-12-02: `PodGroup` GA target updated to v1.39, and the alternative of a
  condition that stays `True` recorded.
- 2026-12-23: LeaderWorkerSet sections updated for
  [kubernetes-sigs/lws#1129] and [kubernetes-sigs/lws#1132], the consumer
  design criterion moved from alpha to beta, and a LeaderWorkerSet integration
  sketch added.

## Drawbacks

- A second condition sits next to one that already confuses readers. The names
  and the field documentation have to make the difference obvious, and the
  website documentation should present them together.
- The condition is eventually consistent, so a consumer that treats it as a
  hard interlock will eventually be wrong.

## Alternatives

**Let each consumer derive it from pods.** This is the status quo, and pods
answer part of the question: LeaderWorkerSet tells a starting group from an
unschedulable one by reading `PodScheduled` ([kubernetes-sigs/lws#1129]). But
no consumer can see assumed members, so each can disagree with the scheduler
during the assume-to-bind window, and each has to list a group's pods to
count what the scheduler already counts. `status.nominatedNodeName`, which
kube-scheduler sets when a member's binding will wait at `Permit` or do
`PreBind` work (`NominatedNodeNameForExpectation`, beta since v1.35), does not
close the gap: it is also set for preemption, is not set when binding has no
such work, and says nothing about the group.

**Give each new group its own PodGroup.** LeaderWorkerSet does this since
[kubernetes-sigs/lws#1132], so `PodGroupInitiallyScheduled` tells it whether
each recreated group was placed. That does not cover members replaced in
place, such as a worker that its StatefulSet recreates, or a PodGroup that
spans groups which are recreated separately, such as the gang over a whole
LeaderWorkerSet.

**A separate controller in kube-controller-manager.** [KEP-4671] floated "a
new, separate component" for live status, and scheduler-plugins maintains its
own `PodGroup` status counts that way ([scheduler-plugins PodGroup
controller]). Such a controller would see finished pods, so it could tell a
member that succeeded from one that was lost and report running, succeeded
and failed counts. But it would not see assumed members, so it would disagree
with the gang plugin during assume-to-bind and give "scheduled" a second
definition. This KEP handles finished members instead through the owning
controller lowering `minCount` as work completes; see
[Condition semantics](#condition-semantics).

**Watching finished pods in kube-scheduler.** Dropping the terminal-phase
filter from the scheduler's pod informer would let it tell a finished member
from a lost one, but it would cache every finished pod in the cluster, at a
memory and event-handling cost that the scheduling path should not carry.

**Make `PodGroupInitiallyScheduled` non-terminal.** This would answer the
question with no new condition, but it breaks the documented contract of a
field planned for GA in v1.39, changes the meaning of existing data, and loses
the "did this group ever form" signal that controllers separately need.

**Keep `PodGroupSatisfied` `True` after the first satisfaction.** A proposal in
[kubernetes/kubernetes#136334] writes `False` with reason `NeverSatisfied`
first, then keeps the condition `True` and reports the current state in the
reason, `Healthy` or `Degraded`. It shows explicitly that a group has not
formed yet, which this KEP reports by omitting the condition. But "has this
group ever formed" is already `PodGroupInitiallyScheduled`, a consumer would
have to read the reason to learn the current state, and `LastTransitionTime`
would not move when a group degrades. `Healthy` also claims more than the
scheduler observes. An explicit `False` before the group first forms could be
added to this KEP's semantics without making `True` terminal. This is still
under discussion there.

**Expose the count without a condition, as a status field.** A
`scheduledMembers` integer would be more precise than a boolean condition, but
it is a schema change to an API planned for GA in v1.39, it invites write
amplification on every count change rather than on transitions, and it does
not fit the conventional way Kubernetes reports state. A condition carrying
the count in its message was preferred; see [Open Questions](#open-questions).

## Future work: a recovery policy for gangs

This is recorded for the discussion on [kubernetes/kubernetes#136334] and is
explicitly out of scope above. No decision is asked for in this KEP.

The question is what happens to *replacement* members after a group has been
placed. kube-scheduler admits them only when scheduled plus newly feasible
members reach `minCount` again, at both enforcement points in the gang plugin
(`PreEnqueue` and `PlacementFeasible`). [Koordinator], a Kubernetes scheduling
and QoS project with its own gang scheduler, makes this a per-gang setting,
and its default, `once-satisfied`, does the opposite: once a gang has been
satisfied, later allocations for it are no longer held to the gang rule
([Koordinator gang scheduling proposal]). kube-scheduler has one fixed rule,
and a `PodGroup` owner cannot choose another.

### Use cases

**A documented per-pod restart contract that gang scheduling silently
overrides.** LeaderWorkerSet's `restartPolicy: None` is documented in its API
as "only the failed pod will be restarted on failure and other pods in the
group will not be impacted". Nothing in LWS or in its gang KEP
([kubernetes-sigs/lws#979]) prevents combining that restart policy with a
gang `PodGroup`. The only startup or restart policies in that KEP's non-goals
are `startupPolicy: LeaderReady`, which it excludes with a gang that contains
both the leader and the workers, and `RecreateGroupAfterStart`, which it
leaves unchanged. When one member is lost the
promise holds, because three scheduled plus one feasible replacement reaches
`minCount`. When a node carrying two members of the same group is drained and
capacity exists for only one replacement, that replacement is withheld. The
two remaining members keep running and nothing restarts them, but after the
gang has been admitted once, the same `minCount` constraint still requires the
group to get back to `minCount` at once, so it cannot recover one member at a
time. The user configured per-pod recovery, and recovery instead waits until
the whole shortfall can be placed.

**Serving workloads that tolerate reduced capacity.** A data-parallel
inference deployment gang-schedules to guarantee it starts with enough
replicas, but once running, a replica short is reduced throughput rather than
an outage. Under the current rule, a multi-member loss keeps every feasible
replacement Pending until the whole shortfall can be satisfied at once, which
is exactly when the cluster is most capacity-constrained.

**Training workloads that must not proceed degraded.** The counter-case, and
the reason the current behavior must remain the default. A synchronous
data-parallel training job makes no progress below `minCount`, and a
replacement that lands early only occupies an accelerator while waiting.

**Prior art for configurable gang satisfaction.** Koordinator's gang match
policy is set per gang with the `gang.scheduling.koordinator.sh/match-policy`
annotation (alias `pod-group.scheduling.sigs.k8s.io/match-policy`) on the
member Pods or on the gang's PodGroup custom resource, and takes one of three
values. `only-waiting` counts only members waiting at Permit.
`waiting-and-running` also counts bound members. `once-satisfied` stops
applying the gang rule once the gang has been satisfied, which Koordinator
tracks per gang and exposes as `onceResourceSatisfied` in its gang debug
endpoint. A scheduler-level `DefaultMatchPolicy`, itself defaulting to
`once-satisfied`, applies when the annotation is absent. kube-scheduler's
fixed rule is closest to `waiting-and-running`. A production gang scheduler
that makes the rule configurable, and defaults to the opposite of
kube-scheduler's, is evidence that users exist on both sides.

### Shape, if it is pursued

An optional `recoveryPolicy` on the gang scheduling policy with
`RequireMinCount` (today's behavior, the default when unset) and
`OnceSatisfied`. Under `OnceSatisfied`, once `PodGroupInitiallyScheduled` is
`True`, both enforcement points skip the count relation while every other
constraint, including topology, still applies. Switching on the durable
condition rather than in-memory state means a scheduler restart does not
forget that the group was satisfied once. Initial placement is all-or-nothing
under both values.

The third behavior named in #136334, `OnlyWaiting`, where replacements form a
new gang among themselves and surviving members are not counted, has no
identified consumer and is not proposed.

## Open Questions

1. *Resolved:* the condition is written only for gang policies, not for
   `basic` policy groups; see [Condition semantics](#condition-semantics).
   This can be revisited if a consumer needs it for `basic` groups.
2. Is the count in the condition message sufficient, or should a follow-up add
   a `scheduledMembers` status field? A message is not machine-readable, and a
   consumer that wants the number has to parse it or count pods anyway.
3. *Resolved:* a member with a deletion timestamp keeps counting as scheduled
   until it is gone or reaches a terminal phase, which matches the count the
   gang plugin uses. A consumer that wants an earlier signal can watch the
   members' `deletionTimestamp` or their `DisruptionTarget` conditions.
4. Does `CompositePodGroup` need an equivalent condition for `minGroupCount`,
   and should that be this KEP's beta scope or a separate one?
5. Naming: `PodGroupSatisfied` versus something that does not invite confusion
   with `PodGroupInitiallyScheduled`, such as `PodGroupMinCountSatisfied`, and
   reasons that say what the scheduler observes rather than implying health
   (a review suggestion was `NodeBindingsDecided`). [KEP-4671] has `PodGroup`
   status mirror Pod status semantics rather than define PodGroup-specific
   reasons, which also applies here. To be settled together with the
   discussion on [kubernetes/kubernetes#136334].

[KEP-4563]: /keps/sig-node/4563-eviction-request-api/README.md
[KEP-4671]: /keps/sig-scheduling/4671-gang-scheduling/README.md
[KEP-5229]: /keps/sig-scheduling/5229-asynchronous-api-calls-during-scheduling/README.md
[KEP-5547]: /keps/sig-apps/5547-integrate-workload-with-job/README.md
[KEP-5710]: /keps/sig-scheduling/5710-workload-aware-preemption/README.md
[KEP-5732]: /keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md
[KEP-6012]: /keps/sig-scheduling/6012-composite-podgroup-api/README.md
[KEP-6089]: /keps/sig-scheduling/6089-was-controller-apis/README.md
[KEP-6276]: /keps/sig-apps/6276-integrate-workload-with-deployment/README.md
[KEP-6277]: https://github.com/kubernetes/enhancements/issues/6277
[KEP-6574]: https://github.com/kubernetes/enhancements/issues/6574
[kubernetes/kubernetes#136334]: https://github.com/kubernetes/kubernetes/issues/136334
[kubernetes/kubernetes#140670]: https://github.com/kubernetes/kubernetes/pull/140670
[kubernetes/kubernetes#141860]: https://github.com/kubernetes/kubernetes/pull/141860
[kubernetes/kubernetes#142628]: https://github.com/kubernetes/kubernetes/pull/142628
[kubernetes/kubernetes#142777]: https://github.com/kubernetes/kubernetes/pull/142777
[kubernetes/kubernetes#142269]: https://github.com/kubernetes/kubernetes/issues/142269
[kubernetes/kubernetes#142330]: https://github.com/kubernetes/kubernetes/issues/142330
[kubernetes/enhancements#5671]: https://github.com/kubernetes/enhancements/pull/5671
[kubernetes/enhancements#6451]: https://github.com/kubernetes/enhancements/pull/6451
[kubernetes-sigs/lws#979]: https://github.com/kubernetes-sigs/lws/pull/979
[kubernetes-sigs/lws#1129]: https://github.com/kubernetes-sigs/lws/pull/1129
[kubernetes-sigs/lws#1132]: https://github.com/kubernetes-sigs/lws/pull/1132
[kubernetes-sigs/jobset#1253]: https://github.com/kubernetes-sigs/jobset/pull/1253
[WG Workload-Aware Scheduling meeting notes]: https://docs.google.com/document/d/1XSPdK4L3zkAFhAZ3hBQJr2k7JX9CpGD7NeQfujM1PT4
[scheduler-plugins PodGroup controller]: https://github.com/kubernetes-sigs/scheduler-plugins/blob/master/pkg/controllers/podgroup_controller.go
[Koordinator]: https://github.com/koordinator-sh/koordinator
[Koordinator gang scheduling proposal]: https://github.com/koordinator-sh/koordinator/blob/main/docs/proposals/scheduling/20220901-gang-scheduling.md
