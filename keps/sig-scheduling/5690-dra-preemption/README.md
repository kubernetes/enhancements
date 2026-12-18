<!--
**Note:** When your KEP is complete, all of these comment blocks should be removed.

Follow the guidelines of the [documentation style guide].
In particular, wrap lines to a reasonable length, to make it
easier for reviewers to cite specific portions, and to minimize diff churn on
updates.

[documentation style guide]: https://github.com/kubernetes/community/blob/master/contributors/guide/style-guide.md

To get started with this template:

- [ ] **Pick a hosting SIG.**
  Make sure that the problem space is something the SIG is interested in taking
  up. KEPs should not be checked in without a sponsoring SIG.
- [ ] **Create an issue in kubernetes/enhancements**
  When filing an enhancement tracking issue, please make sure to complete all
  fields in that template. One of the fields asks for a link to the KEP. You
  can leave that blank until this KEP is filed, and then go back to the
  enhancement and add the link.
- [ ] **Make a copy of this template directory.**
  Copy this template into the owning SIG's directory and name it
  `NNNN-short-descriptive-title`, where `NNNN` is the issue number (with no
  leading-zero padding) assigned to your enhancement above.
- [ ] **Fill out as much of the kep.yaml file as you can.**
  At minimum, you should fill in the "Title", "Authors", "Owning-sig",
  "Status", and date-related fields.
- [ ] **Fill out this file as best you can.**
  At minimum, you should fill in the "Summary" and "Motivation" sections.
  These should be easy if you've preflighted the idea of the KEP with the
  appropriate SIG(s).
- [ ] **Create a PR for this KEP.**
  Assign it to people in the SIG who are sponsoring this process.
- [ ] **Merge early and iterate.**
  Avoid getting hung up on specific details and instead aim to get the goals of
  the KEP clarified and merged quickly. The best way to do this is to just
  start with the high-level sections and fill out details incrementally in
  subsequent PRs.

Just because a KEP is merged does not mean it is complete or approved. Any KEP
marked as `provisional` is a working document and subject to change. You can
denote sections that are under active debate as follows:

```
<<[UNRESOLVED optional short context or usernames ]>>
Stuff that is being argued.
<<[/UNRESOLVED]>>
```

When editing KEPS, aim for tightly-scoped, single-topic PRs to keep discussions
focused. If you disagree with what is already in a document, open a new PR
with suggested changes.

One KEP corresponds to one "feature" or "enhancement" for its whole lifecycle.
You do not need a new KEP to move from beta to GA, for example. If
new details emerge that belong in the KEP, edit the KEP. Once a feature has become
"implemented", major changes should get new KEPs.

The canonical place for the latest set of instructions (and the likely source
of this file) is [here](/keps/NNNN-kep-template/README.md).

**Note:** Any PRs to move a KEP to `implementable`, or significant changes once
it is marked `implementable`, must be approved by each of the KEP approvers.
If none of those approvers are still appropriate, then changes to that list
should be approved by the remaining approvers and/or the owning SIG (or
SIG Architecture for cross-cutting KEPs).
-->
# KEP-5690: DRA Preemption

<!--
This is the title of your KEP. Keep it short, simple, and descriptive. A good
title can help communicate what the KEP is and should be considered as part of
any review.
-->

<!--
A table of contents is helpful for quickly jumping to sections of a KEP and for
highlighting any additional information provided beyond the standard KEP
template.

Ensure the TOC is wrapped with
  <code>&lt;!-- toc --&rt;&lt;!-- /toc --&rt;</code>
tags, and then generate with `hack/update-toc.sh`.
-->

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Preemption simulation](#preemption-simulation)
  - [Preemption settling for DRA](#preemption-settling-for-dra)
  - [Claim nomination](#claim-nomination)
    - [Holding capacity for the preemptor](#holding-capacity-for-the-preemptor)
    - [Interaction with the preemption simulation](#interaction-with-the-preemption-simulation)
    - [Deferring further preemption](#deferring-further-preemption)
  - [Deferred: workload-aware preemption](#deferred-workload-aware-preemption)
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
- [Infrastructure Needed (Optional)](#infrastructure-needed-optional)
<!-- /toc -->

## Release Signoff Checklist

<!--
**ACTION REQUIRED:** In order to merge code into a release, there must be an
issue in [kubernetes/enhancements] referencing this KEP and targeting a release
milestone **before the [Enhancement Freeze](https://git.k8s.io/sig-release/releases)
of the targeted release**.

For enhancements that make changes to code or processes/procedures in core
Kubernetes—i.e., [kubernetes/kubernetes], we require the following Release
Signoff checklist to be completed.

Check these off as they are completed for the Release Team to track. These
checklist items _must_ be updated for the enhancement to be released.
-->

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

<!--
**Note:** This checklist is iterative and should be reviewed and updated every time this enhancement is being considered for a milestone.
-->

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary
Dynamic Resource Allocation (DRA) was promoted to stable in v1.35, but one major capability—preemption of pods
utilizing DRA resources—is currently not supported. Under the current state, lower-priority workloads that
happen to be scheduled early can occupy scarce devices indefinitely, leaving higher-priority workloads
pending. By introducing native preemption support in DRA, we equip the scheduler with the necessary
capabilities to ensure that the most critical workloads gain access to scarce hardware resources.

Simulating the removal of victims is not sufficient on its own. The devices held by preempted pods
are reclaimed asynchronously by the resourceclaim controller, so there is a window during which a
preemptor has been promised capacity that it does not yet hold. This KEP therefore also specifies
how the scheduler records and holds that capacity, so that a preemptor is not made to preempt
repeatedly and its promised resources are not taken by other pods while being reclaimed.

Most of this is contained in the `dynamicresources` plugin. The exception is two optional, internal
scheduler framework extension points: `NominationExtensions`, which notifies plugins when a pod's
nomination is added, replaced, or removed, and `VictimExtensions`, which tracks preempted victims
whose resources are reclaimed asynchronously and lets a plugin report whether a pod is eligible to
preempt again.

## Motivation
Acquisition and allocation of specialized hardware (e.g., GPUs and TPUs) is a primary operational concern for
AI/ML users. Because accelerator resources are frequently constrained, it is essential that Kubernetes
provides robust tools to run high-priority workloads on the available hardware. Introducing preemption
support for DRA ensures that the scheduler can reclaim resources from lower-priority workloads to satisfy
scheduling requirements of higher-priority tasks.

### Goals
* Enable the scheduler to preempt pods consuming node-local DRA devices, in the pod-by-pod
  preemption path implemented by `DefaultPreemption`.
* Ensure that a preemptor is not made to preempt repeatedly because the devices it freed are
  reclaimed asynchronously, or are taken by another pod before it can be scheduled.

### Non-Goals
* Support preemption in the workload-aware preemption path. Pods belonging to a PodGroup are out of
  scope, whether their ResourceClaims are reserved for the PodGroup or for individual pods. What
  this would require is outlined in
  [Deferred: workload-aware preemption](#deferred-workload-aware-preemption).
* Support preemption of pods using multi-node or network-attached devices.
* Persist the scheduler's record of in-flight preemptions across a scheduler restart or expose it in
  the API for external components such as Cluster Autoscaler.
* Coordinate held capacity between multiple schedulers.

## Proposal
We will implement the `fwk.PreFilterExtensions` interface in the `dynamicresources` scheduler plugin, which
requires implementing the `AddPod` and `RemovePod` methods. These functions are invoked by the core
`DefaultPreemption` plugin to incrementally simulate the removal or recovery (reprieval) of candidate victim
pods during the preemption planning loop, as well as by the scheduling framework when accounting for
nominated pods on a node (`RunFilterPluginsWithNominatedPods`).
Implementing these functions keeps shared snapshot data in `stateData` and stores per-simulation
changes in a separate `CycleState` entry cloned for each candidate node throughout the preemption
simulation.
The scheduler must correctly handle several advanced DRA features during this simulation, or explicitly
bypass preemption if those features are in use.

Features that we will support but require careful implementation:
* **Partitionable Devices**: Freeing up the exact device partition requested by a higher-priority workload
  may require preempting multiple lower-priority pods that collectively occupy fractional partitions
  (represented as counters) on the same physical device, so that the raw capacity can be consolidated
  and re-partitioned.
* **Device Binding Conditions**: A lower-priority pod may be blocked in `PreBind` waiting for device
  binding conditions to be satisfied while already holding an in-flight or allocated ResourceClaim.
  Because the pod has already been assumed in `Reserve`, its allocation is tracked in `draManager`
  (and must be released by `RemovePod` during preemption simulation). When the scheduler's preemption
  executor cancels the `PreBind` context, `dynamicresources` also deallocates the claim in `Unreserve`
  (with a `PostFilter` fallback), because the resourceclaim controller does not deallocate a claim
  after `Unreserve` removes its last `ReservedFor` entry.

Features/scenarios that we will not support in Alpha:
* **Unowned and shared `ResourceClaim`s**: Both victims and preemptors must use pod-owned claims
  (such as claims generated from a `ResourceClaimTemplate`), and victim claims must have no
  other reserving consumer.
* **Consumable Capacity (`DRAConsumableCapacity`) and Shared Consumable Capacity
  (`DRASharedConsumableCapacity`)**: Not supported in Alpha. Higher-priority pods cannot preempt
  lower-priority pods to reclaim shared device allocations or consumed capacity/counters (they
  remain Pending), and shared allocations are not held for nominated pods.
* **ResourceClaims that span multiple nodes, and network-attached devices**: Every DRA device has an
  associated node selector (`nodeName`, `nodeSelector`, or `allNodes`), either set directly on the
  device or inherited from the `ResourceSlice` in which the device is defined. The `dynamicresources`
  plugin will only simulate the release of claims whose non-admin allocated devices all use an explicit
  `nodeName` selector (slice-level `spec.nodeName` or device-level `nodeName` under
  `PerDeviceNodeSelection`). Claims using `nodeSelector` or `allNodes` are ignored
  during preemption simulation. Separately, preemption enumerates candidate victims from the pods on
  the node being evaluated, so a device held by a pod on a different node is never offered as
  something that could be freed.
* **Pods belonging to a PodGroup**: Preemption for these goes through the workload-aware preemption
  path, which removes victims from the simulation differently. The plugin will not free devices for
  them, whether their ResourceClaims are reserved for the PodGroup or for individual pods. See
  [Deferred: workload-aware preemption](#deferred-workload-aware-preemption).
* **Extended resources backed by DRA (`DRAExtendedResource`)**: For pods requesting extended
  resources backed by DRA, the backing `ResourceClaim` is synthesized in memory during `Filter` and
  is only created in the API server during `PreBind` (and recorded in
  `pod.Status.ExtendedResourceClaimStatus` rather than `pod.Spec.ResourceClaims`). Preemption of or
  by pods using DRA-backed extended resources is not supported in Alpha.

Simulating the removal of victims is not the whole problem. The devices freed by a preemption do not
become allocatable when the victim pods are deleted, but later, when the resourceclaim controller
deallocates their ResourceClaims. During that interval the scheduler can preempt further pods
unnecessarily, and the freed devices can be taken by an unrelated pod. When a pod is nominated,
`dynamicresources` records in memory the simulated device allocations computed for the preemptor,
and separately tracks the `ResourceClaim`s of preempted victims. It uses the recorded allocations
in `AddPod` to hold the exclusively allocated devices the preemptor needs on the nominated node
(non-admin device entries not shared across allocations via `DRAConsumableCapacity`, including
individual partitionable devices), and uses the tracked victim `ResourceClaim`s to defer any
further preemption on that node until those claims have been deallocated. This is specified in
[Design Details](#design-details).

Supporting this requires two small, generic additions to the scheduling framework: optional
`NominationExtensions` and `VictimExtensions` interfaces. Because `DefaultPreemption` evaluates
candidate nodes concurrently using cloned `CycleState`s that are discarded when `DryRunPreemption`
ends, a plugin cannot tell from `RemovePod` and `Filter` alone which candidate won.
`NominationExtensions` is driven by `PodNominator` to notify plugins when a nomination is prepared
(while `CycleState` is still live), added or replaced, or removed, with in-memory nomination
tracking kept stable while pod objects lag behind the API server. Independently, `VictimExtensions`
notifies plugins when a victim's preemption is under way and lets a plugin report in
`PodEligibleToPreemptOthers` whether resources freed by an earlier preemption are still being
reclaimed. Today `DefaultPreemption` answers that eligibility question with a
hard-coded heuristic: if a pod already has `nominatedNodeName` set from an earlier preemption, it
refuses to let that same pod preempt again while any pod on its nominated node is still terminating
(other incoming pods without `nominatedNodeName` set are still free to preempt on that node). That
heuristic works for resources released with the pod, but not for resources that a controller
reclaims afterwards. Together, `NominationExtensions` and `VictimExtensions` make both the
nomination lifecycle and the settling check pluggable. For Alpha, both interfaces are kept internal
to the framework (gated by `DRAPreemption`) while SIG Scheduling evaluates whether DRA state and
nominations should move into the core scheduler framework for Beta.

### Risks and Mitigations

The risks below concern the claim nomination mechanism specified in
[Claim nomination](#claim-nomination), which holds the capacity promised to a preemptor until the
preemptor has been scheduled. The timeline referred to as t0 to t4 is defined in
[Preemption settling for DRA](#preemption-settling-for-dra).

* **Nominations are in-memory and not visible to external components or across scheduler restarts.**
  Nominations are held in memory in the `dynamicresources` plugin. A scheduler restart during the
  settling window returns the affected pods to the behavior they would have without this feature:
  the preemptor may have its freed devices taken by another pod, and may cascade once. Similarly,
  external components that run scheduling simulations—most notably Cluster Autoscaler and external
  queue controllers such as Kueue—can see `nominatedNodeName` on the preemptor pod in the API, but
  cannot see which specific DRA devices or capacities on that node have been nominated for it, and
  may therefore make conflicting scale-down or placement decisions during the settling window.
  Persisting nominations in the API server (for example in `ResourceClaim.Status`, or on the Pod for
  cases such as `DRAExtendedResource` where no `ResourceClaim` object exists before `PreBind`)
  requires an API change; we defer that design to Beta.
* **Claims that are never deallocated.** If the resourceclaim controller is unhealthy and fails to
  deallocate a victim claim, its capacity remains occupied in the API server (which is standard DRA
  behavior whenever a pod is deleted while the controller is down). The preemptor remains waiting
  for its nominated node—matching how `DefaultPreemption` behaves when a victim pod is stuck
  terminating—rather than timing out and evicting additional victims on other nodes while the
  controller is unhealthy. Once the controller recovers and deallocates the claim (or if the
  preemptor is deleted), the nomination resolves.
* **Multiple schedulers.** A nomination is only known to the scheduler that created it. Another
  scheduler may allocate the held capacity. This matches the existing limitation of nominated nodes.

## Design Details

### Preemption simulation

During `PreFilter`, `dynamicresources` snapshots `AllocatedState` and `ResourceSlice`s from
`draManager` into `stateData` (shared across `CycleState` clones), and records per-simulation
released claims and nominated-pod holds in a separate `CycleState` entry that `DefaultPreemption`
clones for each candidate node during `DryRunPreemption`. `RemovePod` and `AddPod` only read from
`draManager` and mutate the cloned simulation entry, so `draManager` itself never needs to be
mutated or cloned. When a node has released claims or holds, `Filter` builds a node-scoped
allocator that removes released exclusive device IDs and then applies held exclusive device IDs.

On allocation failure, `Filter` returns `Unschedulable` (rather than `UnschedulableAndUnresolvable`)
when preempting pods on the node could free node-local devices, or while victim claims are still
settling there (so `DefaultPreemption` still checks `PodEligibleToPreempt` after victim pods are
gone).

### Preemption settling for DRA

When the scheduler decides to preempt, it deletes the victim pods, sets `nominatedNodeName` on
the preemptor and returns the preemptor to the scheduling queue. There is then a window during
which the preemptor has been promised resources that it does not yet hold:

| Time | Event | Actor |
|------|-------|-------|
| t0 | Victim pods are deleted and graceful termination begins | kube-scheduler |
| t1 | The victim pod objects are gone | kubelet / API server |
| t2 | `ReservedFor` is cleared on the victims' ResourceClaims | resourceclaim controller |
| t3 | `Status.Allocation` is cleared; the devices become allocatable again | resourceclaim controller |
| t4 | The preemptor is retried and scheduled | kube-scheduler |

The scheduler already handles part of this window. When a pod that already has `nominatedNodeName`
set is retried, `PodEligibleToPreemptOthers` refuses to let that pod start a second preemption while
its nominated node still holds pods that are terminating because of preemption (while still allowing
other un-nominated pods to preempt on that node). That check assumes the settling window ends when
the victim pods are gone, that is at t1.

For DRA the assumption does not hold, because devices are reclaimed asynchronously by the
resourceclaim controller and only become allocatable at t3. Two problems follow:

* **Cascading preemption.** Between t1 and t3 the terminating-pod check no longer applies, but the
  devices are still allocated. If the preemptor is retried during this interval it fails again and
  preempts a second set of victims that were never needed. In the worst case, a slow or stuck
  resourceclaim controller turns a single preemption into a series of them.
* **Device stealing.** Between t3 and t4 the devices are free, and nothing in the API records that
  they were freed on behalf of the preemptor. An unrelated pod may be allocated them first, after
  which the preemptor has to preempt all over again. Under contention for scarce accelerators this
  can repeat indefinitely, which would defeat the purpose of this KEP.

These are two views of the same gap: the scheduler has no representation of capacity that a
preemptor has earned by preempting but has not yet received. Two independent mechanisms, described
below, address them.

DRA is not fundamentally special here. The same gap exists for any resource that is reclaimed by a
controller rather than by the removal of the pod itself; DRA is simply the first case where the
interval is long enough to matter in practice.

### Claim nomination

Because `CycleState` only exists for a single scheduling cycle, `dynamicresources` records two
independent pieces of cross-cycle state in `draManager` (shared across scheduler profiles, analogous
to `PodNominator` in the scheduling queue):

* **Per preemptor pod (claim nomination):** the nominated node and the simulated
  `DeviceAllocationResult` for each of the preemptor's unallocated user `ResourceClaim`s on that node;
* **Per node (`nodeName`):** the allocated, pod-owned victim `ResourceClaim`s on that node from
  preempted pods that are waiting for deallocation (`Status.Allocation != nil`), tracked
  independently of nominations and of which pod preempted them. Conceptually, deallocating claims
  are tracked at the scope of each claim's `Status.Allocation.NodeSelector`; in Alpha, where only
  node-local devices are supported, this is always a single `nodeName`.

`PodNominator` in the scheduling queue drives the nomination lifecycle. When a failed scheduling
cycle nominates a node, the scheduler calls `NominationExtensions.PrepareNomination` while
`CycleState` is still live so `dynamicresources` can extract the cached simulated allocation
without re-running the allocator, then invokes `AddNomination` or `RemoveNomination` when
`PodNominator` commits, replaces, or clears the nomination. When the preemptor itself is retried on
its nominated node, `Filter` simply runs the normal allocator (skipping the pod's own hold).

Because `PodNominator` is updated in memory before `pod.Status.NominatedNodeName` is patched,
the scheduler reads and preserves the in-memory nomination while pod informer objects lag behind
(for non-`PodGroup` pods), preventing holds from flapping or being missed before status updates
arrive.

A nomination's lifetime is bound 1-to-1 to the pod's in-memory nomination in the scheduler's
`PodNominator`. It is created or replaced by `NominationExtensions.AddNomination` and discarded by
`NominationExtensions.RemoveNomination` when:

* the preemptor is assumed (retained through `Reserve` and `Permit`, and cleared once both succeed
  so the plugin can compare the hold with what the pod reserved) or bound.
* the preemptor is deleted.
* the preemptor's nomination is cleared or replaced by a subsequent preemption.

Victim `ResourceClaim`s are recorded independently via `VictimExtensions.AssumeVictim` once a
victim's preemption is under way (delete succeeded, rejected in memory, or already terminating), so
victims whose preemption fails are never recorded and nothing needs to be undone. Recorded victim
claims remain tracked on `nodeName` in `draManager` until they are deallocated at t3, deleted, or
reallocated, even if the original preemptor's nomination is later removed or replaced. No separate
time-based expiry is needed. Once all victim claims on `nodeName` have settled, if the
preemptor is retried and still cannot be scheduled on the nominated node (for example because a
higher-priority pod took the freed device, or the node became unschedulable), `PodEligibleToPreempt`
returns `true` and `DefaultPreemption` immediately re-evaluates the pod—either replacing the
nomination with a new candidate node or clearing `nominatedNodeName`, which removes the nomination.
Before t3, while the victim claims are still allocated, waiting without a timeout matches how
`DefaultPreemption` behaves when a victim pod is stuck terminating: if the resourceclaim controller
is unhealthy, expiring the nomination would only cause the preemptor to evict additional victims on
other nodes while the controller is down.

Because a nomination is held only in memory, replacing or removing it when a preemptor is deleted,
scheduled onto different devices, or has its nomination cleared or changed does not produce a
`ResourceClaim` event in the API server. Just as the scheduling queue emits a synthetic
`EventAssignedPodDelete` when an in-memory pod nomination ends or moves (unless assumed on its
nominated node), `AddNomination` and `RemoveNomination` return a synthetic `ResourceClaim` update
event (`EventResourceClaimHoldReleased`, mimicking deallocation) whenever previously held devices
are not retained by a replacement hold or the claim's committed allocation (or pending allocation
for an assumed pod). The queue dispatches it to lower- or equal-priority pods so `dynamicresources`'s
existing `ResourceClaim` `QueueingHint` (`isSchedulableAfterClaimChange`) wakes pods blocked by the
held capacity, even if other victim claims on the node are still settling.

Nominations are held in memory in the `dynamicresources` plugin and are keyed by the preemptor's pod
UID. They are not persisted; see [Risks and Mitigations](#risks-and-mitigations).

A claim nomination is distinct from, but paired with, the pod's `nominatedNodeName`. The latter is an
API field recording which node the scheduler intends to place the pod on; the former is scheduler-local
state recording which DRA capacity on that node is being held for the preemptor (alongside the
per-node record of victim claims being deallocated on that node). A claim nomination never exists
without a corresponding in-memory nomination in `PodNominator` (persisted to
`nominatedNodeName`).

Together, the preemptor's claim nomination and the node's tracked victim claims serve two purposes:
they hold the promised capacity for the preemptor, and they defer any further preemption by a pod
nominated on that node while its victim claims are still being reclaimed. The subsections
below cover the first, then how it composes with the preemption simulation, then the second.

#### Holding capacity for the preemptor

When the scheduler evaluates a node for another pod `Q`—either during normal `Filter` or during a
preemption simulation—the framework's `RunFilterPluginsWithNominatedPods` evaluates `Filter` in up
to two passes whenever nominated pods `P` with priority >= `Q` exist on that node:

* **Pass 1 (with nominated pods):** `RunFilterPluginsWithNominatedPods` applies
  `PreFilterExtensions.AddPod` for each such nominated pod `P` and runs `Filter`.
* **Pass 2 (without nominated pods):** If Pass 1 succeeds,
  `RunFilterPluginsWithNominatedPods` runs `Filter` a second time without `AddPod(P)` applied.

When `AddPod` is called for a nominated preemptor `P` in Pass 1, `dynamicresources` records `P`'s
live hold in the cloned simulation state. When building the node-scoped allocator for `Filter`,
`dynamicresources` applies simulated victim removals first and then unions the exclusively
allocated non-admin device IDs of active held claims (skipping claims that were deleted,
recreated, or already have a committed or pending allocation) into `AllocatedDevices`.

Because Alpha holds only exclusively allocated device IDs, `AddPod` does not need to subtract
still-allocated victim claims:

* **No double-counting for whole devices:** Set union on device IDs is idempotent, so unioning a
  held device `GPU-0` while a victim's claim still holds `GPU-0` (t0 to t3) counts it once.
* **Surplus victim capacity is never exposed prematurely:** If a victim claim `Claim-V` holds two
  devices (`GPU-0` and `GPU-1`) when `P` only holds `GPU-0`, `Claim-V` remains allocated until
  `RemovePod(V)` removes `V` or `Claim-V` is deallocated at t3.
* **Once `Claim-V` is deallocated at t3:** `Claim-V` drops out of `AllocatedState`, `P` continues
  to hold `GPU-0` until t4, and `GPU-1` becomes immediately allocatable.
* **Pass 2 reuses Pass 1's cached allocation:** Because holds only restrict availability, any
  allocation valid in Pass 1 is valid in Pass 2. Pass 2 therefore reuses Pass 1's cached allocation
  directly rather than re-running the allocator, ensuring `Reserve` picks the hold-respecting choice.

The capacity is held only against pods whose priority is not higher than the preemptor's. When a pod
of higher priority evaluates the node, `RunFilterPluginsWithNominatedPods` does not call `AddPod`
for the lower-priority preemptor, so the higher-priority pod sees the capacity as free once t3
passes and may be allocated it, after which the preemptor must preempt again.

#### Interaction with the preemption simulation

Two cases illustrate how `AddPod` composes with subsequent preemption simulations on the same node
while an earlier preemption on behalf of `P1` is settling:

* **Sharing a terminating victim (t0 to t1):** Suppose victim `V` on Node `N` holds a claim
  `Claim-V` with two devices (`GPU-0` and `GPU-1`), and `P1` (needing one device) preempts `V` and
  records a nomination for `GPU-0` (with victim claim `Claim-V` tracked on Node `N`). While `V` is still terminating in
  `NodeInfo.Pods` (t0 to t1), an equal-priority pod `P2` (also needing one device) runs a preemption
  simulation on Node `N`:
  1. `DefaultPreemption` calls `RemovePod(V)`, removing `Claim-V` (`GPU-0` and `GPU-1`) from the
     simulated state.
  2. In Pass 1 of `RunFilterPluginsWithNominatedPods`, `AddPod(P1)` adds `P1`'s nominated allocation
     (`GPU-0`). `Filter(P2)` sees `GPU-0` occupied by `P1` and `GPU-1` free, and computes a
     simulated allocation of `GPU-1` for `P2`.
  3. Pass 2 (without nominated pods) reuses Pass 1's cached allocation (`GPU-1`).
  Both `P1` (`GPU-0`) and `P2` (`GPU-1`) therefore select `V` as a victim, with `Claim-V` tracked on
  Node `N`, and schedule once `Claim-V` is deallocated at t3. (If `P2` instead arrives between t1
  and t3 after `V` has already been deleted from `NodeInfo.Pods`, `DefaultPreemption` sees no victim
  pod `V` on Node `N` to evict; `P2` simply waits until `Claim-V` is deallocated at t3, when the
  `ResourceClaim` informer event wakes `P2` and schedules it onto `GPU-1` in normal `Filter`.)

* **Preempting a second victim on the same node after the first victim is deleted (t1 to t3):**
  Suppose Node `N` has two exclusive devices, `GPU-0` held by `V1` (`Claim-V1`) and `GPU-1` held by
  `V2` (`Claim-V2`). `P1` (needing one device) preempts `V1` and holds `GPU-0`, and by t1 `V1` has
  terminated and been deleted from `NodeInfo.Pods` while `Claim-V1` is still allocated in the API
  server. When an equal-priority pod `P2` (needing one device) runs a preemption simulation on Node
  `N` between t1 and t3, `DefaultPreemption` calls `RemovePod(V2)` (freeing `GPU-1`), but does not
  call `RemovePod(V1)` because `V1` is no longer in `NodeInfo.Pods`. In Pass 1, unioning `P1`'s hold
  (`GPU-0`) into `{GPU-0}` is idempotent, so `P2` sees `GPU-0` in use and `GPU-1` free, allowing
  `P2` to preempt `V2`. (For partitionable devices, if `P1` holds a different partition device name
  from the same counter set as a still-allocated victim claim, unioning both is temporarily more
  pessimistic until t3, never overcommitting.)

#### Deferring further preemption

While a nomination is live on a node and any tracked victim `ResourceClaim` on that node still
holds its recorded committed or pending allocation in `draManager` (and is not reserved by another
consumer), a preemptor needing claim allocation must not start a new preemption. Together with the
existing terminating-pod check, which covers t0 to t1, this covers the settling window up to t3.
Once all tracked victim claims on the nominated node have settled, the preemptor becomes eligible
to preempt again; if its placement no
longer works at that point (for example because a higher-priority pod took the freed device),
preempting again is the correct behavior.

`PodEligibleToPreemptOthers` and `prepareCandidate` belong to `DefaultPreemption` and the preemption
executor, and we do not want to make them aware of DRA. We therefore introduce two small, internal,
optional interfaces in `pkg/scheduler/framework` (gated by `DRAPreemption` while we evaluate moving
DRA state and nominations into the core framework for Beta): `NominationExtensions` for the
nomination lifecycle, and `VictimExtensions` for asynchronous victim reclamation and eligibility:

```go
type NominationExtensions interface {
    fwk.Plugin
    // PrepareNomination extracts opaque nomination data for pod on nodeName while CycleState is
    // still live (outside the scheduling queue lock), without mutating plugin state.
    PrepareNomination(ctx context.Context, state fwk.CycleState, pod *v1.Pod, nodeName string) any
    // AddNomination is called when PodNominator adds or replaces a nomination for pod on nodeName.
    AddNomination(ctx context.Context, pod *v1.Pod, nodeName string, nominationData any) NominationChangeResult
    // RemoveNomination is called when pod's nomination on nodeName ends.
    RemoveNomination(ctx context.Context, pod *v1.Pod, nodeName string) NominationChangeResult
}

type VictimExtensions interface {
    fwk.Plugin
    // AssumeVictim is called once preemption of victim is under way (deleted, rejected in memory,
    // or already terminating). Must be idempotent and safe to call concurrently.
    AssumeVictim(ctx context.Context, victim *v1.Pod)
    // PodEligibleToPreempt reports whether pod may start a new preemption, or whether resources
    // freed by an earlier preemption on nominatedNodeName are still being reclaimed.
    PodEligibleToPreempt(ctx context.Context, pod *v1.Pod, nominatedNodeName string) (bool, string)
}
```

The framework invokes registered plugins implementing these interfaces:

* `PrepareNomination` is called before `FailureHandler` nominates a pod. The framework temporarily
  retains the returned data to pass to `AddNomination` if `PodNominator` commits the nomination, and
  discards it otherwise.
* `AddNomination` and `RemoveNomination` are called by the scheduling queue whenever `PodNominator`
  adds, replaces (including re-nomination to the same node), or clears an in-memory nomination, and
  return any synthetic `NominationEvent`s needed to wake lower- or equal-priority pods.
* `AssumeVictim` is called by the preemption executor in both synchronous and asynchronous preemption
  paths once victim preemption is under way.
* `PodEligibleToPreempt` is called by `DefaultPreemption.PodEligibleToPreemptOthers` alongside its
  existing terminating-pod check (using the pod's in-memory nominated node), stopping at the first
  plugin that reports `false` and surfacing the returned reason in the pod's scheduling condition.

In Alpha, `PodEligibleToPreempt` returns `false` when the pod still needs claims allocated and any
tracked victim `ResourceClaim` on `nominatedNodeName` is still waiting to be deallocated. This
mirrors `DefaultPreemption`'s existing check for terminating pods; assumed victims are not treated
as removed in later scheduling cycles or simulations.

When the `resourceclaim` controller clears `Status.Allocation` on a victim claim at t3, the
scheduler's `ResourceClaim` informer event handler invokes `SchedulingQueue.MoveAllToActiveOrBackoffQueue`,
waking waiting pods via `dynamicresources`'s existing `QueueingHint` (`isSchedulableAfterClaimChange`).
Under `DRAPreemption`, `dynamicresources` also registers an `AssignedPod/Delete` `QueueingHint` to
wake preemptors gated by async preemption when a victim with claims is deleted on their nominated
node (since `ResourceClaim` events do not wake gated pods), and to wake pods waiting on devices from
a forgotten assumed pod whose pending allocations `Unreserve` dropped without a `ResourceClaim` event.

### Deferred: workload-aware preemption

Workload-aware preemption ([KEP-5710]) removes candidate victims by mutating the scheduler snapshot
and then reruns the pod group scheduling algorithm with fresh CycleStates, instead of calling
`PreFilterExtensions.RemovePod` for each victim. A plugin that learns about removals only through
`RemovePod`, as specified here, therefore goes on counting the victims' devices as allocated, and
the preemption frees nothing. The pod group stays pending, which is the behavior without this
feature. No state is corrupted and no device is allocated twice.

Supporting that path needs three additions that we prefer to design separately:

* The plugin has to rebuild its allocated state by reconciling the ResourceClaims it reads against
  the pods present in the `NodeInfos` that `PreFilter` receives. Doing so safely requires
  distinguishing a consumer that has been removed from the snapshot from one that the plugin has
  merely not observed yet, such as a pod that another scheduler has reserved a claim for but not
  yet bound.
* A nomination has to be owned by the preempting pod group rather than by a single pod. One
  workload-aware preemption produces a nominated placement for every member of the group, all at
  the same priority, so per-pod nominations would need to be coordinated across the group.
* Workload-aware preemption (as well as multi-node DRA claims) changes the scope of preemption and
  nomination from node-local to cluster-global. Currently, the scheduler applies nominations
  per-node during `Filter` (`RunFilterPluginsWithNominatedPods` only invokes `AddPod` for pods whose
  `nominatedNodeName` matches the node being evaluated). Supporting multi-node DRA claims and global
  workload-aware preemption requires applying nominations globally before filtering starts (for
  example during `PreFilter`).

[KEP-5710]: https://github.com/kubernetes/enhancements/issues/5710

### Test Plan

<!--
**Note:** *Not required until targeted at a release.*
The goal is to ensure that we don't accept enhancements with inadequate testing.

All code is expected to have adequate tests (eventually with coverage
expectations). Please adhere to the [Kubernetes testing guidelines][testing-guidelines]
when drafting this test plan.

[testing-guidelines]: https://git.k8s.io/community/contributors/devel/sig-testing/testing.md
-->

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

<!--
Based on reviewers feedback describe what additional tests need to be added prior
implementing this enhancement to ensure the enhancements have also solid foundations.
-->

##### Unit tests

<!--
In principle every added code should have complete unit test coverage, so providing
the exact set of tests will not bring additional value.
However, if complete unit test coverage is not possible, explain the reason of it
together with explanation why this is acceptable.
-->

<!--
Additionally, for Alpha try to enumerate the core package you will be touching
to implement this enhancement and provide the current unit coverage for those
in the form of:
- <package>: <date> - <current test coverage>
The data can be easily read from:
https://testgrid.k8s.io/sig-testing-canaries#ci-kubernetes-coverage-unit

This can inform certain test coverage improvements that we want to do before
extending the production code to implement this enhancement.
-->

<!--
Generated with:
go test -cover ./pkg/scheduler/framework/plugins/dynamicresources/... | sed -e 's/.*\(k8s.io[a-z/-]*\).*coverage: \(.*\) of statements/- `\1`: \2/' | sort
-->

- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/dynamicresources`: 82.4%


##### Integration tests

<!--
Integration tests are contained in https://git.k8s.io/kubernetes/test/integration.
Integration tests allow control of the configuration parameters used to start the binaries under test.
This is different from e2e tests which do not allow configuration of parameters.
Doing this allows testing non-default options and multiple different and potentially conflicting command line options.
For more details, see https://github.com/kubernetes/community/blob/master/contributors/devel/sig-testing/testing-strategy.md

If integration tests are not necessary or useful, explain why.
-->

<!--
This question should be filled when targeting a release.
For Alpha, describe what tests will be added to ensure proper quality of the enhancement.

For Beta and GA, document that tests have been written,
have been executed regularly, and have been stable.
This can be done with:
- permalinks to the GitHub source code
- links to the periodic job (typically https://testgrid.k8s.io/sig-release-master-blocking#integration-master), filtered by the test name
- a search in the Kubernetes bug triage tool (https://storage.googleapis.com/k8s-triage/index.html)
-->

Integration tests will be added that covers the normal functionality of preemption with DRA, with
specific tests covering all the special scenarios called out above. For the settling window in
particular:

* a preemptor does not preempt a second set of victims while the claims freed by its earlier
  preemption are still allocated;
* devices freed by a preemption are not allocated to another pod of equal or lower priority before
  the preemptor has been scheduled;
* a pod of higher priority can be allocated those devices, and the preemptor then preempts again;
* a nomination is removed and held capacity is released when the preemptor is deleted or its
  `nominatedNodeName` is cleared.

##### e2e tests

<!--
This question should be filled when targeting a release.
For Alpha, describe what tests will be added to ensure proper quality of the enhancement.

For Beta and GA, document that tests have been written,
have been executed regularly, and have been stable.
This can be done with:
- permalinks to the GitHub source code
- links to the periodic job (typically a job owned by the SIG responsible for the feature), filtered by the test name
- a search in the Kubernetes bug triage tool (https://storage.googleapis.com/k8s-triage/index.html)

We expect no non-infra related flakes in the last month as a GA graduation criteria.
If e2e tests are not necessary or useful, explain why.
-->

E2e tests will be added to cover the basic scenarios for preemption with DRA. The more complicated
scenarios will be handled by integration tests.

### Graduation Criteria

#### Alpha

- Feature implemented behind a feature flag
- Unit, integration and e2e tests completed and enabled
- The cost of the preemption simulation measured with scheduler_perf

#### Beta

- Tests are in Testgrid and linked in the KEP
- Alignment on whether DRA state and claim nominations should move from `dynamicresources` into the
  core scheduler framework (replacing `NominationExtensions` and `VictimExtensions`)
- An agreed-upon design for how claim nominations can be persisted in the API to survive a scheduler
  restart and be visible to external components such as Cluster Autoscaler.
- Metrics for claim nominations exposed and documented
- Support for (or explicit scope decision on) consumable capacity, DRA Shared Consumable Capacity
  (`DRASharedConsumableCapacity`), and shared `ResourceClaim`s
- Replace synthetic fabricated `ResourceClaim` nomination events (dispatched synchronously under the
  queue lock) with dedicated or plugin-scoped events and off-lock requeuing
- Consistent `PreFilter` snapshotting of claims and settling victim claims, and full
  read-your-writes in-memory nomination tracking (including with `SchedulerAsyncAPICalls`)


#### GA

- 2 examples of real-world usage
- Allowing time for feedback


### Upgrade / Downgrade Strategy

Standard upgrade/downgrade strategies may be used, no special configuration
changes are needed. The changes are local to the scheduler.

Claim nominations are held only in the scheduler's memory, so a downgrade discards them without
leaving anything behind. Preemptors that were waiting revert to the behavior they would have with
the feature disabled.

### Version Skew Strategy

This feature is implemented entirely in the scheduler and requires no new behavior from any other
component. It does rely on the resourceclaim controller deallocating the ResourceClaims of deleted
pods, but that behavior predates this KEP, so there is no version skew concern between the
scheduler and kube-controller-manager.

## Production Readiness Review Questionnaire

<!--

Production readiness reviews are intended to ensure that features merging into
Kubernetes are observable, scalable and supportable; can be safely operated in
production environments, and can be disabled or rolled back in the event they
cause increased failures in production. See more in the PRR KEP at
https://git.k8s.io/enhancements/keps/sig-architecture/1194-prod-readiness.

The production readiness review questionnaire must be completed and approved
for the KEP to move to `implementable` status and be included in the release.

In some cases, the questions below should also have answers in `kep.yaml`. This
is to enable automation to verify the presence of the review, and to reduce review
burden and latency.

The KEP must have a approver from the
[`prod-readiness-approvers`](http://git.k8s.io/enhancements/OWNERS_ALIASES)
team. Please reach out on the
[#prod-readiness](https://kubernetes.slack.com/archives/CPNHUMN74) channel if
you need any help or guidance.
-->

### Feature Enablement and Rollback

<!--
This section must be completed when targeting alpha to a release.
-->

###### How can this feature be enabled / disabled in a live cluster?

<!--
Pick one of these and delete the rest.

Documentation is available on [feature gate lifecycle] and expectations, as
well as the [existing list] of feature gates.

[feature gate lifecycle]: https://git.k8s.io/community/contributors/devel/sig-architecture/feature-gates.md
[existing list]: https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/
-->

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: DRAPreemption
  - Components depending on the feature gate:
    - kube-scheduler

The gate is disabled by default.


###### Does enabling the feature change any default behavior?

<!--
Any change of default behavior may be surprising to users or break existing
automations, so be extremely careful here.
-->

Yes, it will cause the scheduler to preempt pods referencing ResourceClaims to
make room for higher priority pods. There is no API change for this feature, so it
will potentially impact any Pod in the cluster when the feature is enabled.

Because the gate is disabled by default, upgrading to a release that contains this feature does not
by itself change any behavior. An operator has to enable the gate.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes, disabling the feature will prevent the scheduler from preempting pods that
reference ResourceClaims.

Disabling it also discards any claim nominations that are currently held by the scheduler in its memory, which releases the
capacity being held for preemptors that have not yet been scheduled. Nothing is persisted, so
there is no state to clean up and no reconciliation is required.

###### What happens if we reenable the feature if it was previously rolled back?

That it was previously rolled back have no impact. Reenabling it just means that
preemption of pods referencing ResourceClaims will again be considered.

###### Are there any tests for feature enablement/disablement?

Since this is a purely in-memory feature controlled by a feature gate (which requires a scheduler
restart to change), testing with the feature gate enabled and disabled in unit and integration tests
is sufficient; no separate enablement/disablement transition tests are needed.

### Rollout, Upgrade and Rollback Planning


###### How can a rollout or rollback fail? Can it impact already running workloads?

A rollout will immediately make pods referencing ResourceClaims eligible for
preemption. So if there are higher priority pods that can't be scheduled due
to pending ResourceClaims, the result will be that lower priority pods will
get preempted.

Similarly, a rollback means that pods referencing ResourceClaims will no longer
be eligible for preemption. But already preempted workload will remain in the
pending state until sufficient resources are freed up.

###### What specific metrics should inform a rollback?

The specific signal that would suggest this feature should be rolled back, would
be if pods are being preempted when they shouldn't be. This means there is a bug
somewhere in the implementation.

If `scheduler_preemption_victims` or `scheduler_preemption_attempts_total` increases significantly when the feature is enabled, but we don't
see a corresponding increase in pods being scheduled, we should investigate. It would suggest
that pods are being preempted incorrectly and the higher-priority pods are not actually
being scheduled. A significant increase in `scheduler_plugin_execution_duration_seconds` for
`DefaultPreemption` (`PostFilter`) or `DynamicResources` (`Filter`) would also indicate that DRA
preemption simulations are causing a scheduling latency regression.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

It will be tested by bringing up a KinD cluster and enabling the feature gate.
We will then run a simple workload with higher priority pods and then enable
the feature gate to verify that the lower priority pods are preempted. We will then
disable the feature gate and verify that another pod with an even higher priority
does not preempt the existing pod.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

It is enabled on a cluster-level, so if it is enabled, it is in use. It will only impact
pods that are referencing ResourceClaims.

###### How can someone using this feature know that it is working for their instance?

When a Pod is preempted, it can be observed in the following ways:

- [x] Events
  - Event Reason: Preempted
- [x] API .status
  - Condition name: DisruptionTarget

Seeing this on a Pod that references ResourceClaims shows that the feature is working.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

Kubernetes does not have SLOs for preemption, so neither will this enhancement.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

<!--
Pick one more of these and delete the rest.
-->

- [x] Metrics
  - Metric name: `scheduler_preemption_victims` and `scheduler_preemption_attempts_total`. These are
    not specific to DRA and carry no DRA-specific labels, so they can be compared across the cluster
    before and after the gate is enabled.
  - Metric name: `scheduler_plugin_execution_duration_seconds` (with `plugin="DefaultPreemption"`,
    `extension_point="PostFilter"` and `plugin="DynamicResources"`, `extension_point="Filter"`) to
    monitor the latency cost of DRA preemption simulations.
  - Components exposing the metric: kube-scheduler

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

Dedicated metrics for tracking active DRA claim nominations and how they resolve (e.g. scheduled vs.
cleared) will be added for Beta once we have finalized whether claim nominations remain in
`dynamicresources` or move into the core framework.

### Dependencies

<!--
This section must be completed when targeting beta to a release.
-->

###### Does this feature depend on any specific services running in the cluster?

Yes. The resourceclaim controller in kube-controller-manager deallocates the ResourceClaims of
preempted pods, and preemption for DRA cannot complete until it has done so. If the controller is
unavailable or lagging, preemptors remain unschedulable and wait for their nominated claims to be
deallocated; see [What are other known failure modes?](#what-are-other-known-failure-modes).

### Scalability

<!--
For alpha, this section is encouraged: reviewers should consider these questions
and attempt to answer them.

For beta, this section is required: reviewers must answer these questions.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.
-->

###### Will enabling / using this feature result in any new API calls?

The preemption simulation itself makes no new API calls and runs against state the plugin already
maintains. When `PreBind` fails for a pod (such as a victim canceled while waiting on device binding
conditions), `Unreserve` issues a `ResourceClaim` status update to deallocate a sole-consumer claim
allocated in that cycle instead of only patching `ReservedFor` (with `PostFilter` as a fallback for
leftover victim claims).

Enabling the feature does however make pods referencing ResourceClaims eligible for preemption, so
the scheduler will issue pod deletions and `DisruptionTarget` condition updates for those pods
where previously it issued none. The rate is proportional to the rate of preemption, and the cost
per preemption is the same as for pods that do not use DRA.

###### Will enabling / using this feature result in introducing new API types?

No

###### Will enabling / using this feature result in any new calls to the cloud provider?

No

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

No. It might lead to increase time taken to check if lower priority pods can
be preempted to make room for a higher priority pod, since we don't do that
today.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

It can lead to some additional work in the scheduler, since we are enabling
preemption simulation for a new scheduler plugin.

The scheduler additionally holds one device hold per nominated preemptor pod and tracks pending
victim claims per node in memory. Both are bounded by the number of in-flight preemptions: holds are
discarded when the preemptor is assumed (after `Reserve` and `Permit`), deleted, or has its
nomination cleared, and victim claims are removed once deallocated, deleted, or reallocated.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No

### Troubleshooting

<!--
This section must be completed when targeting beta to a release.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.

The Troubleshooting section currently serves the `Playbook` role. We may consider
splitting it into a dedicated `Playbook` document (potentially with some monitoring
details). For now, we leave it here.
-->

###### How does this feature react if the API server and/or etcd is unavailable?

The preemption simulation adds no API calls compared to normal operation; any `Unreserve` or
`PostFilter` deallocation calls for `PreBind`-canceled victims fail while the API server is
unavailable and remain tracked until it recovers.

Preemption as a whole cannot make progress while the API server is unavailable: victim pods cannot
be deleted and their ResourceClaims cannot be deallocated, so claim nominations remain active until
the API server recovers and the victim claims are deallocated.

###### What are other known failure modes?

- The resourceclaim controller does not deallocate a nominated claim, for example because it is
  unhealthy. The preemptor remains unschedulable and its nomination continues to hold the simulated
  capacity until the controller recovers and deallocates the claim (or the preemptor is deleted).
  This is visible in the API as the preemptor pod remaining Pending with `.status.nominatedNodeName`
  set while the victim ResourceClaims retain `status.allocation` after their pods have been deleted;
  operator attention is required to restore the controller.
- The scheduler restarts while preemptions are settling. Nominations are in memory and are lost, so
  the affected preemptors may have their devices taken by another pod or may preempt again. The
  effect is limited to preemptions that were in flight at the time of the restart.

###### What steps should be taken if SLOs are not being met to determine the problem?

There are no SLOs for this feature.

## Implementation History

* 1.37: first revision of the KEP and an initial implementation. Deferred to 1.38 over the handling
  of asynchronous device reclamation and the interaction with workload-aware preemption.
* 1.38: revised with the claim nomination and preemption settling designs, which address the
  asynchronous reclamation problem, and scoped to the pod-by-pod preemption path. Support for
  workload-aware preemption is deferred to a later revision. Targeted at Alpha.

## Drawbacks

It complicates the logic in the dynamicresources plugin and can lead
to slower preemption when pods are using DRA.

Holding capacity for a nominated preemptor can also leave devices idle for the duration of the
settling window if the preemptor is deleted or fails before being scheduled. See
[Risks and Mitigations](#risks-and-mitigations).

## Alternatives

Kubernetes has a well-established framework for preemption, and this KEP uses it rather than adding
a separate mechanism for DRA. The alternatives below all concern the settling window described in
[Preemption settling for DRA](#preemption-settling-for-dra).

**Tracking only held devices without victim claims.** A hold on the preemptor's selected devices
has no completion condition of its own in the API, and checking whether it still conflicts with
arbitrary deallocating claims would require counter and partition-overlap checks across
`ResourceSlice`s (since a preemptor's partition name may differ from the victims'). Tracking victim
`ResourceClaim`s separately gives a direct completion check (`Status.Allocation == nil`, deletion,
or reallocation) and also lets the plugin clean up leftover claims from `PreBind`-canceled victims.

**Holding the victims' claims rather than the preemptor's simulated allocation.** Rather than
recording the simulated `DeviceAllocationResult`s computed for the preemptor and holding them via
`AddPod`, the plugin could hold the allocations of the victim claims that were released. We rejected
this because a victim claim may hold more capacity than the preemptor needs—such as multiple devices
when the preemptor needs only one, or (once supported) a larger share of consumable capacity—which
would unnecessarily block other pods from claiming the surplus capacity during the settling window.

**Allocating the preemptor's claims eagerly.** Rather than recording an in-memory nomination, the
scheduler could write the allocation computed during preemption to the preemptor's ResourceClaims
immediately and mark it as not yet usable. We rejected this because the victims' claims still hold
the same devices until t3, so the two allocations would conflict; because the allocation was
computed against a simulated state and may no longer be valid once the cluster state converges; and
because it would need an unwind path for the case where the preemptor ultimately cannot be
scheduled.

**Deallocating the victims' claims from the scheduler.** For bound victims, the scheduler could clear
`Status.Allocation` itself once the victim pods are gone, instead of waiting for the resourceclaim
controller. (Unbound victims canceled in `PreBind` are already deallocated by the scheduler because
the controller does not deallocate a claim after `Unreserve` removes `ReservedFor`.) This shortens the interval from t1 to t3 but does not remove it, does nothing for the
grace period from t0 to t1, and does not prevent device stealing between t3 and t4. It would also
have to cope with the scheduler's informer cache not yet reflecting its own update. It is a
possible later optimization rather than a substitute.

**Waiting for the victims to terminate within the scheduling cycle.** This removes the settling
window altogether, but blocks the scheduler for the length of the victims' grace periods and is
therefore not acceptable.

**Deferring preemption from the plugin's PostFilter rather than through `VictimExtensions`.**
The `dynamicresources` plugin is registered immediately before `DefaultPreemption` at the PostFilter
extension point, and `RunPostFilterPlugins` returns as soon as a plugin reports
`UnschedulableAndUnresolvable`. The plugin could therefore return that status while the pod has an
unsettled victim claim on its nominated node, and `DefaultPreemption` would not run for that
scheduling attempt. We did not choose it because it still would not notify the plugin about
committed nominations or actuated victims, and because it depends on the relative ordering of the
two plugins at `PostFilter`.

**Accepting the behavior and relying on priority.** Preemption is best-effort, so the scheduler
could simply let the preemptor retry. We rejected this because the situation that motivates this
KEP, many pods contending for scarce accelerators, is precisely the one in which a preemptor can be
starved indefinitely while each of its attempts evicts a further set of victims.

## Infrastructure Needed (Optional)

No
