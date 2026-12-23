# KEP-5941: DRA Shared Consumable Capacities Across Related Devices

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1: Virtual network interface bandwidth as a shared parent resource](#story-1-virtual-network-interface-bandwidth-as-a-shared-parent-resource)
    - [Story 2: CPU/Memory resource alignment via PCIE root grouping](#story-2-cpumemory-resource-alignment-via-pcie-root-grouping)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API additions](#api-additions)
  - [Allocation behavior](#allocation-behavior)
  - [Allocation status snapshot](#allocation-status-snapshot)
  - [Feature gate](#feature-gate)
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
    - [Recommended Rollout](#recommended-rollout)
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

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [ ] (R) Design details are appropriately documented
- [ ] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [ ] e2e tests for all Beta API operations (endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests]
  - [ ] (R) Minimum two week window for GA e2e tests to prove flake free
- [ ] (R) Graduation criteria is in place
  - [ ] (R) all GA endpoints must be hit by [Conformance Tests] within one minor version of promotion to GA
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] Implementation history section is up to date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation, such as design docs, SIG meeting notes, relevant PRs/issues, release notes

## Summary

Dynamic Resource Allocation (DRA) currently supports:

- parent-scoped shared integer counters via partitionable devices, and
- per-device request-driven consumable capacity via `allowMultipleAllocations`.

However, there is no upstream mechanism that combines both capabilities so that:

- multiple related devices can consume from one shared parent-scoped capacity pool, and
- the consumed amount is determined by the request at allocation time.

This KEP proposes extending the existing DRA `sharedCounters` with `consumptionPolicy` support and adding a `valueFrom` mapping in `consumesCounters`, so that multiple related devices can consume request-driven amounts from shared counter sets during allocation, with scheduler accounting that prevents aggregate over-allocation.

The proposal is generic and applies to multiple hardware models. SR-IOV VF bandwidth accounting is one motivating use case, but not the only target.

## Motivation

Some resources are naturally parent-scoped and shared across multiple allocatable child devices. Examples include link bandwidth, shared memory channels, or scheduler-governed throughput budgets.

In these cases, publishing only child devices is desirable for user experience and hardware mapping, but scheduler-side accounting must still guard the aggregate shared parent budget.

Existing DRA capabilities leave a gap:

- Partitionable counters are shared across devices, but consumption is static in `ResourceSlice` data.
- Consumable capacity is request-driven, but accounting is device-local.

This causes either over-advertisement, rigid static partitioning, or custom out-of-band admission behavior, all of which reduce correctness and portability.

### Goals

- Introduce a generic DRA model for parent-scoped shared capacities consumed by related child devices.
- Keep request-driven consumption semantics aligned with consumable capacity (`capacity.requests` + request policy).
- Ensure scheduler allocator prevents aggregate over-allocation for each shared capacity set.
- Preserve compatibility with existing DRA features and patterns where possible.

### Non-Goals

- Defining device- or vendor-specific runtime enforcement mechanisms (for example, tc, firmware limits, NIC policy engines).
- Defining standard capacity names across vendors.
- Solving cross-node or cross-pool global capacity aggregation.
- Replacing existing partitionable counters or consumable capacity; this extends existing API types.

## Proposal

Extend the existing `sharedCounters` in `ResourceSlice` with `consumptionPolicy` support, and add a `valueFrom` mapping to `consumesCounters` so that devices can map inbound capacity requests to shared counters. Reuse existing `ResourceClaim` request syntax for capacity requests, with scheduler accounting performed against referenced shared counter sets.

At a high level:

1. A driver publishes `sharedCounters` with `Counter` entries that may include `consumptionPolicy` (default, valid range, `validValues`).
2. Each allocatable device references the shared counter set(s) it draws from via `consumesCounters`, using `valueFrom.capacityName` to map capacity request keys to counters.
3. A claim requests capacity using existing `capacity.requests` fields.
4. During allocation, the scheduler resolves the `valueFrom` mappings, checks and consumes the requested amount from all relevant counter sets (device-specific static `value` and/or shared `valueFrom`), rejecting candidates that would exceed any counter limit, and persists the resolved `valueFrom` amounts in `consumedCounters` on the claim allocation result.

### User Stories

#### Story 1: Virtual network interface bandwidth as a shared parent resource

As a cluster user, I request one or more virtual network interfaces (e.g. SR-IOV VFs) and a bandwidth amount per request.
As an operator, I want scheduler admission to ensure that total bandwidth promised across virtual interfaces on the same physical function does not exceed its capacity.

This allows:

- keeping the virtual interface as the allocatable unit, and
- preventing over-allocation of physical link bandwidth without static pre-partitioning.

#### Story 2: CPU/Memory resource alignment via PCIE root grouping

Co-locating compute resources (cores, devices, memory) is essential for low-latency workloads, and there is work to allocate CPU and memory resources using DRA drivers. There is a growing consensus that NUMA or Socket IDs do not correctly represent modern CPU hardware; the community is shifting towards using PCIE roots as the alignment attribute. This is demonstrated by the fact that `pcieRoot` was the first DRA standard attribute. In modern CPUs, more than one PCIE root can be attached to the same NUMA zone, which further reinforces the case for using PCIE roots as the alignment mechanism.

Therefore, a non-directly-accessible (parent) set of resources (a CPUSet and a NUMA node) is shared across accessible (child) devices, represented by PCIE roots.

Example from real hardware (dual XEON Gold 6320R):

```
"root"="pci0000:00" "localCPUs"="0,2,4,...,102" "NUMANode"=0
"root"="pci0000:17" "localCPUs"="0,2,4,...,102" "NUMANode"=0
"root"="pci0000:3a" "localCPUs"="0,2,4,...,102" "NUMANode"=0
"root"="pci0000:85" "localCPUs"="1,3,5,...,103" "NUMANode"=1
"root"="pci0000:ae" "localCPUs"="1,3,5,...,103" "NUMANode"=1
"root"="pci0000:d7" "localCPUs"="1,3,5,...,103" "NUMANode"=1
```

A CPU/memory DRA driver can publish one shared capacity set per physical CPU package (the parent budget of available CPUs and memory) and map each PCIE root device to the appropriate set. Scheduler accounting then prevents aggregate over-allocation of CPUs or memory across PCIE roots within the same physical package.

See also: [kubernetes/enhancements#5491](https://github.com/kubernetes/enhancements/issues/5491) for related work on PCIE-root-based resource alignment.

### Notes/Constraints/Caveats

- This proposal adds API and allocator behavior and therefore requires cross-SIG review (at minimum SIG Scheduling and SIG API Machinery).
- Request policy semantics should stay as close as possible to existing consumable-capacity behavior to reduce user surprise.
- Drivers must publish consistent relationships between devices and shared counter sets; invalid `valueFrom` references must be rejected or treated as unsatisfiable.

### Risks and Mitigations

- **Risk: scheduler overhead increases with extra accounting.**  
  Mitigation: follow existing allocator cache/aggregation patterns used by DRA allocation logic and add perf coverage.

- **Risk: API complexity for users and driver authors.**  
  Mitigation: keep user request syntax unchanged (`capacity.requests`) and keep shared-set definitions driver-facing.

- **Risk: invalid or inconsistent pool references.**  
  Mitigation: API validation plus allocator safeguards that reject incomplete or invalid candidate mappings.

## Design Details

### API additions

This KEP extends existing DRA types. `sharedCounters` and `consumesCounters` come from `DRAPartitionableDevices`, which is GA in 1.38. `consumesCounters` no longer uses the `Counter` type, so definition and consumption no longer share one struct:

1. **`Counter`** (used in `CounterSet.counters` / `sharedCounters`): keeps required `value` and gains an optional `consumptionPolicy`. `consumptionPolicy` reuses the existing `CapacityRequestPolicy` type from consumable capacity (default, `validRange`, `validValues`). If `consumptionPolicy` is unset, a `valueFrom` mapping consumes the requested amount as-is, or the full counter `value` when the claim omits that capacity key.

2. **`CounterRequirement`** (used in `DeviceCounterConsumption.counters` / `consumesCounters`): `value` becomes optional. Exactly one of `value` (static consumption, existing behavior) or `valueFrom` (request-driven consumption) must be set. Existing objects that set `value` continue to work unchanged.

3. **`CounterValueFrom`**: `valueFrom.capacityName` is the capacity name that users set in `capacity.requests`. It does not have to be in the device `capacity` map. If `capacityName` has no domain prefix, the ResourceSlice `driver` name is used as the domain when matching claim requests.

4. **`DeviceRequestAllocationResult.consumedCounters`**: a persisted snapshot of the resolved `valueFrom` consumption per counter set (`CounterSetConsumption`: `counterSet` plus `counters` quantity map). Maximum two counter sets, matching the existing per-device `consumesCounters` limit. Gated by `DRASharedConsumableCapacity`.

The JSON/YAML field names on ResourceSlice objects stay compatible: existing `value`-only `consumesCounters` entries remain valid. The new Go type `CounterRequirement` is an API-package change, not a wire-format break.

Example `ResourceSlice` with a shared counter consumption policy:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceSlice
metadata:
  name: counter-slice
spec:
  driver: "resource-driver.example.com"
  pool:
    generation: 1
    name: "my-pool"
    resourceSliceCount: 2
  nodeName: "my-node"
  sharedCounters:
  - name: pf-0-counter-set
    counters:
      bandwidth:
        value: "100G"
        consumptionPolicy:
          default: "1G"
          validRange:
            min: "1M"
            max: "100G"
            step: "1M"
```

Example `ResourceSlice` with device `valueFrom` mapping:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceSlice
metadata:
  name: device-slice
spec:
  driver: "resource-driver.example.com"
  pool:
    generation: 1
    name: "my-pool"
    resourceSliceCount: 2
  nodeName: "my-node"
  devices:
  - name: vf-0
    consumesCounters:
    - counterSet: pf-0-counter-set
      counters:
        bandwidth:
          valueFrom:
            capacityName: "resource-driver.example.com/bandwidth"
  - name: vf-1
    consumesCounters:
    - counterSet: pf-0-counter-set
      counters:
        bandwidth:
          valueFrom:
            capacityName: "resource-driver.example.com/bandwidth"
```

Example `ResourceClaim` requesting bandwidth from one of the VFs above:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaim
metadata:
  name: my-vf-claim
spec:
  devices:
    requests:
    - name: vf-request
      exactly:
        deviceClassName: sriov-vfs
        capacity:
          requests:
            resource-driver.example.com/bandwidth: "10G"
```

Example allocation result snapshot after that claim is bound:

```yaml
status:
  allocation:
    devices:
      results:
      - request: vf-request
        driver: resource-driver.example.com
        pool: my-pool
        device: vf-0
        consumedCounters:
        - counterSet: pf-0-counter-set
          counters:
            bandwidth: "10G"
```

The `capacity.requests` key `resource-driver.example.com/bandwidth` matches the `capacityName` declared in the device's `consumesCounters[].counters[].valueFrom`. When the scheduler allocates `vf-0` or `vf-1` for this claim, it resolves that mapping and subtracts 10G from the shared `pf-0-counter-set` bandwidth counter (100G total), subject to the `consumptionPolicy` defined on the counter. The resolved 10G is written to `status.allocation.devices.results[].consumedCounters`.

Key points:

- ResourceSlice objects that already use static `value` in `consumesCounters` remain valid.
- `consumptionPolicy` on a `Counter` defines how the consumed amount is rounded and validated, for both `value` and `valueFrom` consumption. Its default only applies to `valueFrom`. It is optional.
- `valueFrom.capacityName` on a `CounterRequirement` maps a `capacity.requests` key to the counter, making consumption request-driven rather than static.
- Making `valueFrom` a struct allows future extensions (e.g. multipliers or transformations) without further API changes.
- Claims continue to use existing `capacity.requests` fields.
- Mixed static and request-driven consumption is supported across devices that share a counter set (one device may use `value`, another `valueFrom` on the same counter). A single `CounterRequirement` entry cannot set both.

### Allocation behavior

For each candidate device allocation:

1. Resolve all `valueFrom` mappings on the candidate device's `consumesCounters` to determine which capacity request keys feed into which shared counters (`capacityName` matching, including driver-domain defaulting).
2. For each counter that the device consumes, apply the counter's `consumptionPolicy` (if set) to compute the consumed amount (defaulting/rounding/range/`validValues` rules). For a fixed `value`, only the rounding and the limits of the policy apply, and the default is not used. If the claim omits the capacity key of a `valueFrom` mapping, use `consumptionPolicy.default` when present, otherwise the full shared counter `value`.
3. Include static `value` consumption from the same device when checking remaining budget.
4. Reject the candidate if any counter set would exceed available capacity, or if `consumptionPolicy` is violated.
5. Tentatively account consumption during in-progress claim allocation to avoid internal over-commit.
6. Persist the resolved `valueFrom` amounts on `DeviceRequestAllocationResult.consumedCounters`. Fixed `value` amounts are not persisted.

This behavior allows one shared counter set to mix:

- device-specific static counter consumption (existing `value` path on some devices), and
- parent aggregate limits via request-driven `valueFrom` on other devices.

### Allocation status snapshot

When `DRASharedConsumableCapacity` is enabled, the scheduler subtracts `status.allocation.devices.results[].consumedCounters` for allocated claims in the same pool. These snapshots hold only the `valueFrom` amounts, after `consumptionPolicy` is applied. The scheduler does not resolve them again with the current `valueFrom` mapping or `consumptionPolicy`. Each amount stays tied to the pool, counter set and counter it was recorded for. A recorded amount still counts if the device is no longer published. Amounts for a counter set or counter that no longer exists are skipped.

That makes request-driven accounting independent of later driver updates to `valueFrom`, `consumptionPolicy`, or counter-set membership. Without the snapshot, a ResourceSlice republish could change how much an already-running allocation is charged for its request, causing false exhaustion or over-commit after a scheduler restart.

The DynamicResources plugin therefore includes allocated ResourceClaims (not only allocated device IDs) in the allocated-state gather path when the gate is on.

Fixed `value` consumption is not recorded. For each allocated device in the current ResourceSlices, the scheduler resolves it again with the current `consumptionPolicy` of the counter and counts it once per device, no matter how many allocations share the device, even if the result violates the policy limits. A device that is no longer published does not count.

Because of this, a driver must keep ResourceSlice changes compatible with live allocations. Before it renames a counter or a counter set that has recorded amounts, moves a device with recorded amounts to another counter set, or switches a counter between fixed `value` and `valueFrom`, the affected allocations must be released. Otherwise they are charged to the old counter, twice, or not at all.

An allocation result with admin access is not counted: its snapshot is skipped, and it does not make the device count as allocated.

### Feature gate

Feature gate name:

- `DRASharedConsumableCapacity`

Dependencies (must also be enabled):

- `DRAPartitionableDevices`
- `DRAConsumableCapacity`

Components:

- kube-apiserver (field enablement/validation for `consumptionPolicy`, `valueFrom`, and `consumedCounters`)
- kube-scheduler (allocator accounting and snapshot gather)

### Test Plan

[ ] I understand the owners of the involved components may require updates to existing tests to make this code solid enough prior to committing the changes necessary to implement this enhancement.

#### Prerequisite testing updates

- Extend or add allocator-focused test fixtures for DRA counter accounting with mixed static and `valueFrom`-driven consumption.

#### Unit tests

- API validation:
  - valid/invalid `consumptionPolicy` on `Counter` definitions
  - valid/invalid `valueFrom` references in `CounterRequirement` (exactly one of `value` or `valueFrom`; required `capacityName`)
  - feature-gate drop of `consumptionPolicy`, `valueFrom`, and `consumedCounters` when the gate is off
- Scheduler allocator:
  - aggregate accounting across multiple claims using `consumedCounters` snapshots
  - candidate rejection when a shared counter set would be exceeded
  - `consumptionPolicy` handling (default/range/step/`validValues`)
  - mixed accounting when some devices use static `value` and others use `valueFrom` on the same counter set

- `k8s.io/dynamic-resource-allocation/structured/internal/experimental`: 2026-07-21 - allocator tests for `valueFrom` resolution, snapshot accounting, mixed static/request-driven consumption
- `k8s.io/kubernetes/pkg/apis/resource/validation`: 2026-07-21 - ResourceSlice and ResourceClaim validation for `consumptionPolicy`, `valueFrom`, and `consumedCounters`
- `k8s.io/kubernetes/pkg/registry/resource/resourceslice`: 2026-07-21 - strategy tests for gated field drop
- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/dynamicresources`: 2026-07-21 - plugin tests with `DRASharedConsumableCapacity` enabled

#### Integration tests

- `test/integration/dra/shared_consumable_capacity.go`: scheduler allocation with `consumptionPolicy` and `valueFrom` under feature gate on/off.
- Gate off on kube-apiserver and kube-scheduler: the counter slice is created with `consumptionPolicy`, which the apiserver drops. The devices use a static `value` instead of `valueFrom`, and a claim without a capacity request gets scheduled.
- Gate on: two claims that fit a shared budget of 2 succeed; a third remains pending; releasing the first claim allows the third to schedule.
- Gate on, fixed `value` on a device with `allowMultipleAllocations`: the charge is resolved again from the current ResourceSlices and stays until the last allocation of the device is released.

#### e2e tests

- `test/e2e/dra/dra.go` (`sharedConsumableCapacityTests`), with `DRAConsumableCapacity`, `DRAPartitionableDevices`, and `DRASharedConsumableCapacity` enabled:
  - three child devices map `valueFrom` to one shared counter set; aggregate requests that exceed the set stay pending; release restores schedulability
  - mixed static `value` and request-driven `valueFrom` devices sharing one counter set
- `test/e2e/dra/dra.go` (`sharedStaticCounterTests`): a fixed `value` on a device with `allowMultipleAllocations` stays charged until the last share is released

### Graduation Criteria

#### Alpha

- Feature implemented behind `DRASharedConsumableCapacity`
- Core unit and integration tests in place
- Initial e2e signal for shared counter accounting correctness

#### Beta

- API shape and policy semantics settled
- Stable periodic tests and no unresolved critical correctness bugs
- Monitoring and troubleshooting guidance documented
- Rollout and rollback behavior validated
- scheduler_perf tests covering overhead of shared counter accounting

#### GA

- Sustained test stability across at least two releases after beta
- No unresolved major correctness regressions
- User docs complete and maintained

### Upgrade / Downgrade Strategy

#### Recommended Rollout

Three components are involved: the kube-apiserver, the kube-scheduler, and the DRA driver that publishes ResourceSlices.

The recommended enablement / upgrade sequence:

1. **Enable the gate (`DRASharedConsumableCapacity`)** on kube-apiserver and kube-scheduler.
   Until any driver publishes `consumptionPolicy` or `valueFrom` fields, this is a no-op for scheduling.

2. **Update the DRA driver** to publish `consumptionPolicy` on shared counters and `valueFrom` in `consumesCounters`.
   From this point on, the scheduler enforces shared counter accounting for devices using `valueFrom`.

**Why this order**: when the gate is OFF on the apiserver, `consumptionPolicy`, `valueFrom`, and `consumedCounters` are stripped from writes to objects that did not already store them (standard gated-field in-use preservation). A counter entry that sets only `valueFrom` then has neither `value` nor `valueFrom`, so the apiserver rejects that ResourceSlice. A `consumptionPolicy` is dropped silently; enabling the gate later does not restore it, and the driver must republish. Allocations created while the gate was off have no `consumedCounters` snapshot; after enablement those allocations do not charge any `valueFrom` amounts until they are recreated.

**Recommended downgrade / disablement order**: reverse of upgrade: update the DRA driver first (remove the new fields), then disable the gate on scheduler and apiserver. Release claims allocated through `valueFrom` before the driver switches those devices to a fixed `value`. Otherwise they are charged twice until the scheduler gate is off.

### Version Skew Strategy

- **kube-apiserver**: Must be upgraded first to accept `consumptionPolicy` on `Counter`, `valueFrom` on `CounterRequirement`, and `consumedCounters` on allocation results.
- **kube-scheduler**:
  - A scheduler that understands this feature resolves `valueFrom` mappings, enforces `consumptionPolicy`, writes `consumedCounters`, and uses those snapshots for later accounting.
  - An older scheduler ignores `consumptionPolicy`, `valueFrom`, and `consumedCounters`. Devices with `valueFrom` (no static `value`) are treated as consuming zero from the shared counter set, so the older scheduler can over-admit claims that otherwise match. It only matches `capacity.requests` against the device `capacity`, so a request for a capacity that only appears in `valueFrom` stays pending.
- **kubelet**: No changes required; kubelet does not interpret `consumptionPolicy`, `valueFrom`, or `consumedCounters`.
- **DRA driver**:
  - Drivers publish ResourceSlices with `consumptionPolicy` on shared counters and `valueFrom` in `consumesCounters`.
  - Before the apiserver gate is enabled, the apiserver drops `consumptionPolicy` and rejects ResourceSlices with counter entries that set only `valueFrom`.

During version skew, an older scheduler can over-admit claims or leave them pending, as described above. Operators should wait until both kube-apiserver and kube-scheduler are upgraded before drivers publish pools with the new fields and before workloads depend on them.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate
  - Feature gate name: `DRASharedConsumableCapacity`
  - Components depending on the feature gate: kube-apiserver, kube-scheduler
  - Also requires: `DRAPartitionableDevices`, `DRAConsumableCapacity`
- [ ] Other

###### Does enabling the feature change any default behavior?

Only for workloads and resources that use the new fields and request patterns. Existing DRA objects without the new fields behave as before.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes, by disabling `DRASharedConsumableCapacity` and restarting kube-apiserver and kube-scheduler. Gated fields (`consumptionPolicy`, `valueFrom`, `consumedCounters`) are dropped on writes to objects that did not already store them. If that leaves a counter entry with neither `value` nor `valueFrom`, the write is rejected. Objects that already had those fields keep them (standard API in-use preservation). Already running pods keep their devices.

New allocations do not write `consumedCounters`. The scheduler ignores ResourceSlices that use `consumptionPolicy` or `valueFrom`. Their pools are incomplete, so no devices from those pools are allocated until the driver republishes them without these fields.

###### What happens if we reenable the feature if it was previously rolled back?

Request-driven accounting resumes for **new** allocations after kube-apiserver and kube-scheduler restart with the gate on, and after the DRA driver is publishing `consumptionPolicy` / `valueFrom` again. Enabling the gate does not retroactively restore fields that were stripped from objects written while the gate was off; the driver must republish those ResourceSlices.

Yes, accounting can be wrong for the disable window. For `valueFrom` consumption, the scheduler only subtracts `status.allocation.devices.results[].consumedCounters`; it does not reconstruct it from live ResourceSlices.

- Claims allocated while the feature was on keep charging the shared counters if their snapshot is still present.
- Claims allocated while the feature was off have no snapshot, so after re-enablement they consume **zero** from request-driven shared counters until the claim is recreated. That under-counts usage and can over-allocate the parent shared capacity.

**Admin recovery:**

1. Confirm the driver has republished ResourceSlices with `consumptionPolicy` and `valueFrom`.
2. Find allocated claims whose devices use `valueFrom` but `consumedCounters` is empty.
3. Recreate those ResourceClaims (restart or replace the owning pods) so they are allocated again with a snapshot. There is no in-place backfill.
4. Until that churn finishes, treat the shared parent budget as potentially over-committed.

Already running pods keep their devices; only later scheduling is affected until those claims turn over.

###### Are there any tests for feature enablement/disablement?

Yes. Integration tests cover scheduler allocation with the gate on and off (`test/integration/dra/shared_consumable_capacity.go`). Unit tests cover validation and strategy drop of gated fields, plus allocator snapshot accounting.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

- Incorrect accounting logic could cause false negatives (pending claims) or false positives (over-allocation).  
- Already running workloads should remain running; primary impact is on new allocations.
- Re-enabling after allocations were made while the gate was off under-counts those claims until they are recreated (see Feature Enablement and Rollback).
- Disabling the gate before the driver removes the new fields leaves claims for those pools pending (see Feature Enablement and Rollback).

###### What specific metrics should inform a rollback?

- `scheduler_unschedulable_pods{plugin="DynamicResources"}` — increased allocation failure rate attributable to shared counter checks
- `scheduler_plugin_execution_duration_seconds{plugin="DynamicResources"}` — scheduler allocation latency regression
- Unexpected pending pods for claims that should fit (`scheduler_pending_pods{queue="unschedulable"}`)

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Planned for beta milestone via integration and e2e coverage.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

- API inspection of `ResourceSlice` objects containing `sharedCounters` with `consumptionPolicy` and devices with `valueFrom` in `consumesCounters`.
- API inspection of `ResourceClaim.status.allocation.devices.results[].consumedCounters` for resolved `valueFrom` consumption. Fixed `value` consumption is not recorded there.

###### How can someone using this feature know that it is working for their instance?

- [x] API .status
  - Other field: `ResourceClaim.status.allocation.devices.results[].consumedCounters` records the resolved `valueFrom` consumption used for later accounting
- [ ] Events
  - Event Reason:
- [ ] Other

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

- No material regression to scheduler allocation success latency at supported scale.
- No correctness regressions leading to persistent over-allocation or systematic false rejection under normal operation.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric names:
    - `scheduler_unschedulable_pods` with `plugin="DynamicResources"`
    - `scheduler_plugin_execution_duration_seconds` with `plugin="DynamicResources"`
    - `apiserver_request_total` with `resource="resourceclaims"`
  - Components exposing the metric: kube-apiserver, kube-scheduler
- [ ] Other
  - Details:

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No. Shared counter consumption visibility is not covered by existing metrics. Per-counter utilization metrics would be too granular and high-cardinality for the scheduler. Pool-level resource availability visibility is tracked by [KEP-5677](https://github.com/kubernetes/enhancements/issues/5677), which could be extended in the future to include shared counter consumption data.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No new mandatory external services. Behavior depends on DRA-capable control-plane components and compliant DRA drivers publishing valid resource data.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No fundamentally new call types are expected. It may increase processing per allocation decision due to additional accounting checks.

###### Will enabling / using this feature result in introducing new API types?

No new top-level API types are expected. This proposal adds `CounterRequirement` for `consumesCounters` entries, adds `CounterValueFrom`, and adds `CounterSetConsumption` on allocation results.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

Yes. `ResourceSlice` size may increase slightly due to `consumptionPolicy` on shared counters and `valueFrom` on device counter consumption entries. `ResourceClaim` status size increases by `consumedCounters` on each allocated device result (at most two counter sets per result).

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Possibly scheduler allocation path latency for DRA-using workloads; this must be measured with integration/perf tests.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Potentially increased scheduler CPU and memory in clusters with many `valueFrom`-driven shared counter allocations. Bounds and acceptable overhead to be validated before beta.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No direct node resource exhaustion risk is expected from this control-plane feature.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

Like other scheduler features, new allocations cannot be completed while required API state is unavailable.

###### What are other known failure modes?

- **Invalid driver-published `valueFrom` or counter references**
  - Detection: allocation failures with clear reason, validation errors where possible
  - Mitigations: fix driver publication; reject invalid objects early
  - Diagnostics: scheduler and apiserver logs/events
  - Testing: unit/integration coverage

- **`consumptionPolicy` mismatch causing unexpected rounding/default behavior**
  - Detection: discrepancy between requested amount and `consumedCounters` snapshot
  - Mitigations: adjust `consumptionPolicy` definitions and documentation
  - Diagnostics: allocation result inspection, scheduler logs/events
  - Testing: unit tests for policy resolution and arithmetic

- **Re-enable after rollback under-counts disable-window allocations**
  - Detection: allocated claims whose devices use `valueFrom` but `status.allocation.devices.results[].consumedCounters` is empty
  - Mitigations: republish ResourceSlices with the gated fields; recreate those ResourceClaims (restart or replace owning pods). There is no in-place backfill
  - Diagnostics: ResourceClaim allocation status inspection
  - Testing: integration coverage of gate on/off allocation; recreate-to-restore-snapshot path planned for beta rollback testing

###### What steps should be taken if SLOs are not being met to determine the problem?

- Compare allocation latency/error rates before and after enablement.
- Inspect pending claims and failure reasons tied to shared capacity checks.
- Disable feature gate as rollback if correctness or latency regression is severe.

## Implementation History

- 2026-03-03: Initial draft created in local design docs, generalized from SR-IOV-specific proposal.
- 2026-07-21: Alpha implementation: split `Counter` into `SharedCounter`/`ConsumeCounter`, persist `consumedCounters` on ResourceClaim allocation status, add unit/integration/e2e coverage.
- 2026-09-22: Retarget alpha to Kubernetes v1.38.
- 2026-09-28: Expand disable/re-enable accounting and admin recovery in the production readiness review.
- 2026-11-16: Alpha implementation merged in kubernetes/kubernetes#140084. During its review, `SharedCounter` went back to `Counter`, `ConsumeCounter` became `CounterRequirement`, and `requestPolicy` on counters became `consumptionPolicy`, which also applies to fixed `value` consumption. `consumedCounters` records only `valueFrom` amounts.

## Drawbacks

- Adds scheduler complexity for `valueFrom` resolution, `consumptionPolicy` enforcement, and snapshot-based accounting.
- Adds `CounterRequirement` next to `Counter` so `consumptionPolicy` and `valueFrom` are not mixed on one struct.
- Requires careful `consumptionPolicy` semantics when devices using static `value` and devices using `valueFrom` share one counter set.

## Alternatives

- **Introduce a new `sharedCapacities` top-level concept.** An earlier version of this KEP proposed a separate `sharedCapacities` field in `ResourceSlice` with its own capacity sets and device references. This was rejected in favor of extending the existing `sharedCounters` and `consumesCounters` API, which avoids introducing a new concept and keeps the API surface smaller.
- **Static parent capacity partitioning into child-specific fixed slices.** Simple but inflexible; cannot adapt to varying per-request consumption patterns.
- **Model parent capacity as a separate allocatable device and require multi-request claims tied by constraints.** Works today, but increases user complexity significantly.
- **Continue with device-local consumable capacity only.** Cannot model cross-device parent-scoped budgets correctly.
- **Promote shared counters to the scheduler framework level for cross-plugin use.** This would allow shared capacity accounting across different scheduler plugins (e.g. DRA and ResourceFit, see [#5517](https://github.com/kubernetes/enhancements/issues/5517)). Feasible but requires solving single-owner population semantics and is a larger scope change. This KEP focuses on the DRA-specific mechanism; framework-level promotion could be a future evolution built on top of this work.

## Infrastructure Needed (Optional)

None currently.

[Conformance Tests]: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md
[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/website]: https://git.k8s.io/website
