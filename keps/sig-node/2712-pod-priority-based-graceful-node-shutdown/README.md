# KEP-2712: Pod Priority Based Graceful Node Shutdown

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1](#story-1)
  - [Implementation](#implementation)
  - [Migration from the Node graceful shutdown feature](#migration-from-the-node-graceful-shutdown-feature)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
    - [Relationship with Graceful Node Shutdown (KEP-2000) at GA](#relationship-with-graceful-node-shutdown-kep-2000-at-ga)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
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

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [x] (R) KEP approvers have approved the KEP status as `implementable`
- [x] (R) Design details are appropriately documented
- [x] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [x] e2e Tests for all Beta API Operations (endpoints) (N/A: this feature adds no API endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) (N/A: see [e2e tests](#e2e-tests))
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [x] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) within one minor version of promotion to GA (N/A: no new endpoints)
- [x] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [x] "Implementation History" section is up-to-date for milestone
- [x] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

Kubelet graceful shutdown should take the pod priority values into account to
determine the order in which the pods are stopped.

## Motivation

The [node graceful shutdown KEP](https://github.com/kubernetes/enhancements/tree/master/keps/sig-node/2000-graceful-node-shutdown) added support to the kubelet to detect
that a node is shutting down and making sure that the pods are gracefully
stopped before allowing the shutdown to proceed.

The feature added flags to specify the total time for shutdown and the
time to reserve for shutting down critical pods.

However, there is a need to allow more fine grained control over the
pod shutdown order beyond _critical_ and _regular_ pods.

Also, in general, kubernetes API design discourages hard coding anything by instances
of name.

Instead of looking at the pod priority class names, we can instead
look at the pod priority class values to allow more control over pod
shutdown order.

### Goals

*   Make the kubelet use shutdown configuration based on pod priority values for
    graceful shutdown.

### Non-Goals

*   Non-Linux hosts are not covered by this KEP. Windows support for graceful
    node shutdown, which reuses the same `shutdownGracePeriodByPodPriority`
    configuration, is tracked separately in
    [KEP-4802](https://github.com/kubernetes/enhancements/tree/master/keps/sig-windows/4802-windows-node-shutdown).
*   Let users modify or change existing pod lifecycle or introduce new inner
    pod dependencies / shutdown ordering
*   Provide guarantee to handle all cases of graceful node shutdown, for
    example abrupt shutdown or sudden power cable pull can’t result in graceful
    shutdown

## Proposal

### User Stories (Optional)

#### Story 1

*   As a cluster administrator, I can configure the nodes in my cluster to
    allocate different graceful shutdown durations for different pod priority
    value ranges to terminate them gracefully during node shutdown

### Implementation

This implementation builds on top of the node graceful shutdown feature
by introducing additional configuration. A new feature flag called
`GracefulNodeShutdownBasedOnPodPriority` will be added to control the behavior
of the kubelet.

We will describe the configuration by using an example. Say, the
following custom pod priority classes are created in a cluster:

|Pod priority class name|Pod priority class value|
|-----------------------|------------------------|
|custom-class-a         | 100000                 |
|custom-class-b         | 10000                  |
|custom-class-c         | 1000                   |
|regular/unset          | 0                      |

We could set kubelet configuration to stop the pods as:

|Pod priority class value|Shutdown period|
|------------------------|---------------|
| 100000                 |10 seconds     |
| 10000                  |180 seconds    |
| 1000                   |120 seconds    |
| 0                      |60 seconds     |

The above table implies that any pod with priority value >= 100000 will get
just 10 seconds to stop, any pod with value >= 10000 and < 100000 will get 180
seconds to stop, any pod with value >= 1000 and < 10000 will get 120 seconds to stop.
Finally, all other pods will get 60 seconds to stop.

Note: We use priority values instead of names because k8s API design discourages
using names and the values are more portable as well.

One doesn't have to specify values corresponding to all of the classes. For
e.g. the config could also be

|Pod priority class value|Shutdown period|
|------------------------|---------------|
| 100000                 |300 seconds    |
| 1000                   |120 seconds    |
| 0                      |60 seconds     |


In the above case, the pods with custom-class-b will go into the same bucket
as custom-class-c for shutdown.

If there are no pods in a particular range, then the kubelet does not wait
for pods in that priority range. Instead, the kubelet immediately skips to the
next priority class value range.

If this feature is enabled and no configuration is provided, then no ordering
action will be taken. The rationale is to allow some users to opt out of this
if they are on a non-systemd distribution or have an older version of systemd
with which this feature won't work.

The feature relies on systemd inhibitor locks that were introduced in
systemd version [183](https://lwn.net/Articles/499480/).

### Migration from the Node graceful shutdown feature

If a user configures `ShutdownGracePeriod` to 300 seconds and `ShutdownGracePeriodCriticalPods`
to 120 seconds, then it could be migrated to (note that the non-critical pods will
get the difference of total time and critical pods time):

|Pod priority class value|Shutdown period|
|------------------------|---------------|
| 2000000000             |120 seconds    |
| 0                      |180 seconds    |

Kubelet will be modified to only work with the config proposed in this KEP or the
Node shutdown KEP. If both are specified, then it will be treated as a configuration
error. If neither are specified, then Graceful Node Shutdown feature is disabled.

The kubelet does this migration internally: when `shutdownGracePeriodByPodPriority`
is empty, it converts `shutdownGracePeriod` and `shutdownGracePeriodCriticalPods`
into the two priority groups shown above. So since v1.24, the priority-based code
path in the node shutdown manager runs for every node that has graceful node
shutdown configured, not only for nodes that set `shutdownGracePeriodByPodPriority`.

### Notes/Constraints/Caveats (Optional)

#### Relationship with Graceful Node Shutdown (KEP-2000) at GA

This feature extends [Graceful Node Shutdown (KEP-2000)](https://github.com/kubernetes/enhancements/tree/master/keps/sig-node/2000-graceful-node-shutdown),
whose feature gate `GracefulNodeShutdown` is still beta.

In [kubernetes/kubernetes], `GracefulNodeShutdownBasedOnPodPriority` is registered
as depending on `GracefulNodeShutdown`. The feature gate library
(`k8s.io/component-base/featuregate`) does not allow a GA feature to depend on a
beta feature, and does not allow a locked-to-default feature to depend on an
unlocked one. So GA of this KEP takes one of these two forms:

1. **KEP-2000 graduates to GA in the same release.** The dependency is kept and
   both gates are locked to `true`.
2. **KEP-2000 stays beta.** `GracefulNodeShutdownBasedOnPodPriority` graduates
   on its own, and its declared dependency on `GracefulNodeShutdown` is removed.
   The kubelet's behavior does not change:
   - `GracefulNodeShutdown` still decides whether the node shutdown manager runs
     at all. With `GracefulNodeShutdown=false`, the kubelet does not start the
     node shutdown manager and does not take the systemd inhibitor lock, as
     today.
   - Kubelet config validation rejects a non-empty `shutdownGracePeriodByPodPriority`
     when `GracefulNodeShutdown` is disabled. The existing check for
     `shutdownGracePeriod` and `shutdownGracePeriodCriticalPods` works the same way.
     So a configuration that cannot take effect is reported as an error and is
     not silently ignored.

Option 2 is the default plan: the priority-based configuration does not have to
wait for KEP-2000's open GA items. If SIG Node decides to graduate KEP-2000 in the
same release, option 1 is used instead.

### Risks and Mitigations

Same as the graceful shutdown KEP.

## Design Details

The configuration is controlled by the Kubelet Config setting
`shutdownGracePeriodByPodPriority`:

```go
// ShutdownGracePeriodByPodPriority specifies the shutdown grace period for Pods based on their associated priority class value
type ShutdownGracePeriodByPodPriority struct {
	// priority is the priority value associated with the shutdown grace period
	Priority int32 `json:"priority"`
	// shutdownGracePeriodSeconds is the shutdown grace period in seconds
	ShutdownGracePeriodSeconds int64 `json:"shutdownGracePeriodSeconds"`
}

type KubeletConfiguration struct {
	// ...
	// shutdownGracePeriodByPodPriority specifies the shutdown grace period for Pods based
	// on their associated priority class value.
	// This configuration must be empty if either ShutdownGracePeriod or ShutdownGracePeriodCriticalPods is set.
	// +featureGate=GracefulNodeShutdownBasedOnPodPriority
	// +optional
	ShutdownGracePeriodByPodPriority []ShutdownGracePeriodByPodPriority `json:"shutdownGracePeriodByPodPriority,omitempty"`
}
```

Example kubelet configuration:

```yaml
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
shutdownGracePeriodByPodPriority:
  - priority: 100000
    shutdownGracePeriodSeconds: 10
  - priority: 10000
    shutdownGracePeriodSeconds: 180
  - priority: 1000
    shutdownGracePeriodSeconds: 120
  - priority: 0
    shutdownGracePeriodSeconds: 60
```

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

The node e2e context `when gracefully shutting down with Pod priority` is
currently labeled `[Flaky]`. It was marked as flaky in
[kubernetes/kubernetes#123386](https://github.com/kubernetes/kubernetes/pull/123386),
which moved a group of flaky node e2e tests to a separate lane. Because of that
label, it runs only in the `ci-kubernetes-node-kubelet-containerd-flaky` job. It is
skipped in the release-blocking `node-kubelet-serial-containerd` lane and in
`ci-node-crio-kubelet-serial`.

The test has been stable in the flaky lane: it passed in all 91 daily runs of
`ci-kubernetes-node-kubelet-containerd-flaky` from 2026-09-22 to 2026-12-21,
with no failures.

Before GA:

- Remove the `framework.WithFlaky()` label from this context, so that the test
  runs in the release-blocking serial node e2e lanes.
- Keep the test flake-free in those lanes for at least two weeks before the
  feature gate is locked.

##### Unit tests

- `k8s.io/kubernetes/pkg/kubelet/nodeshutdown`: `2026-12-21` - `86.4%`
- `k8s.io/kubernetes/pkg/kubelet/nodeshutdown/systemd`: `2026-12-21` - `69.4%`
- `k8s.io/kubernetes/pkg/kubelet/apis/config/validation`: `2026-12-21` - `93.1%`

Coverage was measured with `go test -cover` on
[kubernetes/kubernetes@5a0d3e2](https://github.com/kubernetes/kubernetes/tree/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086).

Relevant tests:

- [`Test_migrateConfig`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/pkg/kubelet/nodeshutdown/nodeshutdown_manager_test.go#L44):
  conversion of `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods` into priority groups.
- [`Test_groupByPriority`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/pkg/kubelet/nodeshutdown/nodeshutdown_manager_test.go#L114):
  grouping of pods into priority ranges.
- [`TestManager`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/pkg/kubelet/nodeshutdown/nodeshutdown_manager_linux_test.go#L114)
  and [`Test_managerImpl_processShutdownEvent`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/pkg/kubelet/nodeshutdown/nodeshutdown_manager_linux_test.go#L629):
  shutdown handling with a mocked systemd/dbus, including per-priority grace periods.
- [`TestValidateKubeletConfiguration`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/pkg/kubelet/apis/config/validation/validation_test.go#L101):
  validation of `shutdownGracePeriodByPodPriority` against the feature gates and
  against `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods`.

##### Integration tests

None. The feature is local to the kubelet and depends on systemd inhibitor
locks and shutdown signals on the host. It is covered by unit tests, which mock
systemd/dbus, and by node e2e tests, which send a real shutdown signal through
dbus.

##### e2e tests

Node e2e tests in
[`test/e2e_node/node_shutdown_linux_test.go`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e_node/node_shutdown_linux_test.go),
all labeled `[Feature:GracefulNodeShutdown]` and `[Feature:GracefulNodeShutdownBasedOnPodPriority]`:

- [`when gracefully shutting down with Pod priority should be able to gracefully shutdown pods with various grace periods`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e_node/node_shutdown_linux_test.go#L477):
  sets `shutdownGracePeriodByPodPriority` with several custom priority classes and
  checks that the pods are stopped in priority order with the configured grace
  periods. Currently labeled `[Flaky]`, see [Prerequisite testing updates](#prerequisite-testing-updates).
  [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=when%20gracefully%20shutting%20down%20with%20Pod%20priority)
- [`when gracefully shutting down`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e_node/node_shutdown_linux_test.go#L188),
  [`graceful node shutdown; baseline scenario to verify DisruptionTarget is added`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e_node/node_shutdown_linux_test.go#L86)
  and [`when gracefully shutting down with an extended shutdown window`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e_node/node_shutdown_linux_test.go#L382):
  use `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods`, which the kubelet
  migrates to the priority-based form, so they also exercise the priority-based
  shutdown path. They run in
  [sig-node-release-blocking#node-kubelet-serial-containerd](https://testgrid.k8s.io/sig-node-release-blocking#node-kubelet-serial-containerd&include-filter-by-regex=GracefulNodeShutdown)
  and [sig-node-cri-o#ci-node-crio-kubelet-serial](https://testgrid.k8s.io/sig-node-cri-o#ci-node-crio-kubelet-serial&include-filter-by-regex=GracefulNodeShutdown).
  In `node-kubelet-serial-containerd`, all four tests passed in every run that
  executed tests from 2026-12-01 to 2026-12-21 (118 runs).
  [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=GracefulNodeShutdown)

Windows has its own e2e test for the same configuration in
[`test/e2e/windows/node_shutdown.go`](https://github.com/kubernetes/kubernetes/blob/5a0d3e2fd9a437f38c0243f8f8c0dc8c726d3086/test/e2e/windows/node_shutdown.go#L48),
tracked by KEP-4802.

These tests cannot be conformance tests: they need a systemd host, change the
kubelet configuration, and send a shutdown signal to the node.

### Graduation Criteria

#### Alpha

* Implemented the feature for Linux (systemd) only
* Unit tests
  * Unit tests will mock out system components (i.e. systemd, inhibitors) for
    alpha

#### Beta

* Addresses feedback from alpha testers
* Sufficient E2E and unit testing

#### GA

* Addresses feedback from beta
  * The feature has been beta and enabled by default since v1.24, without reports
    of incorrect priority-based ordering.
* Sufficient number of users using the feature
  * Every node that uses graceful node shutdown has run the priority-based code
    path since v1.24 (see [Migration](#migration-from-the-node-graceful-shutdown-feature)).
    `shutdownGracePeriodByPodPriority` itself is documented on kubernetes.io and
    has been available by default for more than ten releases.
* Confident that no further API / kubelet config configuration options changes are needed
  * The `shutdownGracePeriodByPodPriority` field and its type have not changed
    since beta, apart from fixes to the doc comments.
* Close on any remaining open issues & bugs
  * Most open graceful node shutdown issues are about graceful node shutdown in
    general and are tracked by KEP-2000, for example
    [kubernetes/kubernetes#122912](https://github.com/kubernetes/kubernetes/issues/122912),
    [#105780](https://github.com/kubernetes/kubernetes/issues/105780),
    [#116965](https://github.com/kubernetes/kubernetes/issues/116965) and
    [#112443](https://github.com/kubernetes/kubernetes/issues/112443).
  * Two open issues involve the priority-based groups, and SIG Node decides
    whether they block GA:
    - [kubernetes/kubernetes#142521](https://github.com/kubernetes/kubernetes/issues/142521):
      the kubelet rejects all new pods once shutdown starts, including
      high-priority pods whose group has not been stopped yet. This asks for a
      change in pod admission during shutdown. It does not change
      `shutdownGracePeriodByPodPriority` or the shutdown order, so it can be done
      after GA.
    - [kubernetes/kubernetes#124448](https://github.com/kubernetes/kubernetes/issues/124448):
      the status of system-critical pods is not updated in the API server when
      the node shuts down.
* The `[Flaky]` label is removed from the priority-based node e2e test, and the
  test is stable in the release-blocking serial node e2e lanes (see
  [Prerequisite testing updates](#prerequisite-testing-updates)).
* The feature gate dependency on `GracefulNodeShutdown` is handled as described in
  [Relationship with Graceful Node Shutdown (KEP-2000) at GA](#relationship-with-graceful-node-shutdown-kep-2000-at-ga).
* The `GracefulNodeShutdownBasedOnPodPriority` feature gate is GA and locked to
  `true` in v1.39. It will be removed in a later release, following the Kubernetes
  deprecation policy and the compatibility version window.

### Upgrade / Downgrade Strategy

Upgrade: the feature has been enabled by default since v1.24. Clusters that use
`shutdownGracePeriodByPodPriority`, or that use `shutdownGracePeriod` /
`shutdownGracePeriodCriticalPods`, keep the same behavior. A kubelet that sets
`GracefulNodeShutdownBasedOnPodPriority=false` explicitly will fail to start in
v1.39, because the gate is locked to `true`. Remove that setting from the kubelet
flags or configuration before upgrading.

Downgrade: a kubelet downgraded to v1.24 or later keeps the same behavior, because
the feature is enabled by default there too. The kubelet configuration does not
need to change.

### Version Skew Strategy

The feature is local to the kubelet. It does not depend on the version of the
control plane or of other nodes. The only other component involved is systemd
on the node.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `GracefulNodeShutdownBasedOnPodPriority`
  - Components depending on the feature gate: `kubelet`
- [x] Other
  - Describe the mechanism: the feature only changes the node shutdown
    behavior when graceful node shutdown is configured. Setting
    `shutdownGracePeriodByPodPriority` in the kubelet configuration enables
    priority-based shutdown, and leaving it empty (and not setting
    `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods`) disables graceful
    node shutdown on that node.
  - Will enabling / disabling the feature require downtime of the control
    plane? No.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? It requires a kubelet restart. Running pods are not affected.

At GA, the feature gate is locked to `true`. The kubelet configuration is the
only way to turn the behavior on or off.

###### Does enabling the feature change any default behavior?

No. Priority-based ordering only applies when `shutdownGracePeriodByPodPriority`
is set. When graceful node shutdown is configured with `shutdownGracePeriod` /
`shutdownGracePeriodCriticalPods`, the kubelet converts it to the equivalent
priority groups, and pods are stopped in the same order with the same grace
periods as before.

During a node shutdown, pods running on the node are terminated gracefully.
Pod authors cannot extend the graceful shutdown time on the node: it is bounded
by the grace period configured for the pod's priority range.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Until v1.38, yes, by disabling the feature gate and restarting the kubelet.
Running pods do not need to be evicted.

From v1.39, the feature gate is locked to `true` and cannot be disabled.
Administrators can still stop using priority-based shutdown by removing
`shutdownGracePeriodByPodPriority` from the kubelet configuration and
restarting the kubelet.

###### What happens if we reenable the feature if it was previously rolled back?

The kubelet again terminates pods in priority order, using the configured
`shutdownGracePeriodByPodPriority`, during the next node shutdown.

###### Are there any tests for feature enablement/disablement?

Yes. The kubelet config validation unit tests cover `shutdownGracePeriodByPodPriority`
with the feature gate enabled and disabled. The node shutdown manager unit tests
cover the migration of `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods`
to priority groups, which is the code path used when the gate is disabled or
`shutdownGracePeriodByPodPriority` is empty. The node e2e tests run the shutdown
flow with the feature gate both enabled and disabled.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

The feature does not change anything while the node is running. It only has an
effect during a node shutdown. A rollout can fail if the kubelet configuration
is invalid, for example if both `shutdownGracePeriodByPodPriority` and
`shutdownGracePeriod` are set. In that case the kubelet fails to start, and the
pods on that node are affected the same way as by any other kubelet startup
failure.

Upgrading to v1.39 fails for a kubelet that explicitly sets
`GracefulNodeShutdownBasedOnPodPriority=false`, because the gate is locked. Remove
that setting before upgrading.

###### What specific metrics should inform a rollback?

`kubelet_graceful_shutdown_start_time_seconds` and
`kubelet_graceful_shutdown_end_time_seconds`. If the end time is missing for a
start time, or the difference between them is longer than the sum of the
configured grace periods, graceful shutdown is not working as expected on that
node.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

The feature has been enabled by default since v1.24, and the kubelet
configuration field has not changed since then. The node e2e tests restart the
kubelet with the feature gate enabled and disabled, and with different
configurations, which is the same as an upgrade and downgrade of the kubelet
configuration. The kubelet stores no state for this feature that persists
across versions, apart from the shutdown start and end times used for the metrics.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

At GA, the `GracefulNodeShutdownBasedOnPodPriority` feature gate is locked to
`true`, and will be removed in a later release. No API fields or kubelet
configuration fields are deprecated or removed.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

Check whether `shutdownGracePeriodByPodPriority` is set in the kubelet
configuration of a node, for example with the kubelet `/configz` endpoint.

###### How can someone using this feature know that it is working for their instance?

- [x] API .status
  - Condition name: `DisruptionTarget`, set on pods that the kubelet terminates
    because of a node shutdown.
  - Other field: `status.phase` is `Failed`, `status.reason` is `Terminated` and
    `status.message` is `Pod was terminated in response to imminent node shutdown.`
- [x] Other (treat as last resort)
  - Details: at log level 1 and higher, the kubelet logs the shutdown event, the
    grace period it uses for each pod, and when each priority group is done or
    times out. The metrics below record the start and end time of the last
    graceful shutdown.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

Graceful shutdown should complete within the sum of the configured grace
periods, except when the node loses power or has a hardware failure.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `kubelet_graceful_shutdown_start_time_seconds`, `kubelet_graceful_shutdown_end_time_seconds`
  - Components exposing the metric: kubelet

The kubelet writes the start and end time of the graceful shutdown to local
storage and exposes them as metrics. The metrics may be missed by scraping
during the shutdown, but the kubelet serves them again after the node restarts.
Operators can use them to find nodes where graceful shutdown did not complete.

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No, this feature doesn't depend on any specific services running in the cluster.
It depends on systemd (version 183 or later) on the node, for inhibitor locks
and the `PrepareForShutdown` signal. The node e2e tests require systemd 245 or
later. It also depends on the `GracefulNodeShutdown` feature gate being enabled
(see [Relationship with Graceful Node Shutdown (KEP-2000) at GA](#relationship-with-graceful-node-shutdown-kep-2000-at-ga)).

### Scalability

###### Will enabling / using this feature result in any new API calls?

No. During a node shutdown, the kubelet updates the status of the pods it
terminates, which it would also do without this feature.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

No.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No. The kubelet uses the same dbus connection to systemd that graceful node
shutdown already uses.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

The feature does not depend on the API server / etcd. If the API server is not
reachable during the shutdown, the kubelet still terminates the pods in priority
order, but the pod status updates may not reach the API server.

###### What are other known failure modes?

- Kubelet does not detect the shutdown e.g. due to systemd inhibitor not registering.
  - Detection: Kubelet logs
  - Mitigations: Workloads will not be affected, graceful node shutdown will not be enabled
  - Diagnostics: At default (v2) logging verbosity, kubelet will log if inhibitor was registered
  - Testing: Existing OSS SIG-Node E2E tests check for graceful node shutdown including priority based shutdown

- Priority based graceful node shutdown setting is not respected
  - Detection: Kubelet logs contain time allocated to each pod shutdown
  - Mitigations: Change priority based graceful node shutdown config or revert to the `shutdownGracePeriod` / `shutdownGracePeriodCriticalPods` config
  - Diagnostics: Kubelet logging at v2 level
  - Testing: Existing OSS SIG-Node E2E tests check that pod shutdown time is respected depending on the config

- The total of the configured grace periods is longer than systemd's `InhibitDelayMaxSec`, and the kubelet cannot raise it
  - Detection: The kubelet writes a logind configuration drop-in to raise `InhibitDelayMaxSec` and reloads logind. If the value does not change, the node shutdown manager fails to start, and the kubelet logs an error that it timed out waiting for logind `InhibitDelayMaxSec` to update.
  - Mitigations: Set `InhibitDelayMaxSec` in the logind configuration to at least the total of the configured grace periods, or reduce the configured grace periods
  - Diagnostics: Kubelet logs at startup
  - Testing: Unit tests for the node shutdown manager

###### What steps should be taken if SLOs are not being met to determine the problem?

Check the kubelet logs for the shutdown start, the priority groups and the
grace period used for each pod. Check the systemd logind configuration
(`InhibitDelayMaxSec`) and the output of `systemd-inhibit --list` to confirm that
the kubelet holds a delay inhibitor lock.

## Implementation History

- 2021-05-11: KEP created ([#2713](https://github.com/kubernetes/enhancements/pull/2713)).
- v1.23: Alpha, behind the `GracefulNodeShutdownBasedOnPodPriority` feature gate
  ([kubernetes/kubernetes#102915](https://github.com/kubernetes/kubernetes/pull/102915),
  docs [kubernetes/website#30611](https://github.com/kubernetes/website/pull/30611)).
- v1.24: Beta, enabled by default
  ([kubernetes/enhancements#3194](https://github.com/kubernetes/enhancements/pull/3194),
  [kubernetes/kubernetes#107986](https://github.com/kubernetes/kubernetes/pull/107986),
  docs [kubernetes/website#32771](https://github.com/kubernetes/website/pull/32771)).
- v1.32: Windows graceful node shutdown (KEP-4802) reuses `shutdownGracePeriodByPodPriority`.
- 2026-12-21: KEP updated to the current template and targeted for GA in v1.39.

## Drawbacks

None identified. The feature only takes effect when graceful node shutdown is
configured, and the shutdown order and grace periods are the same as before for
users who do not set `shutdownGracePeriodByPodPriority`.

## Alternatives

- Use pod priority class names instead of values. Rejected because Kubernetes
  API design discourages referring to objects by name, and values are portable
  across clusters.
- Keep only the two groups from KEP-2000 (critical and regular pods). Rejected
  because it does not let administrators order the shutdown of their own
  workloads, for example stopping a database after the applications that use it.

## Infrastructure Needed (Optional)

None.
