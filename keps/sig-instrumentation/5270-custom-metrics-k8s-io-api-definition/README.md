# KEP-5270: custom.metrics.k8s.io API definition

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Paths](#paths)
  - [Types](#types)
  - [Registration](#registration)
  - [Client](#client)
  - [Guidance for adapters](#guidance-for-adapters)
  - [Compatibility matrix](#compatibility-matrix)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
    - [Alpha](#alpha)
    - [Beta](#beta)
    - [GA](#ga)
    - [Deprecation](#deprecation)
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
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [x] (R) Design details are appropriately documented
- [x] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [ ] e2e Tests for all Beta API Operations (endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md)
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [x] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) within one minor version of promotion to GA
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [x] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

See [Conformance](#conformance) for why the conformance items do not apply.

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

Promote the `custom.metrics.k8s.io` API to stable by publishing the existing
`v1beta2` API, unchanged, as `v1`. Adapters keep serving `v1beta1` and
`v1beta2` next to it. The in-tree custom metrics client, which the Horizontal
Pod Autoscaler (HPA) uses for `Pods` and `Object` metrics, learns to negotiate
`v1`, and uses it when discovery advertises `v1` as the preferred version.

This is the custom metrics counterpart of
[KEP-5207](/keps/sig-instrumentation/5207-metrics-k8s-io-api-definition),
which introduced the stable `metrics.k8s.io/v1` API in Kubernetes v1.37.

## Motivation

The `v1beta2` API was introduced in Kubernetes v1.12 and has not changed
since. Its history predates the KEP process:

| Release | Change |
| --- | --- |
| v1.7 | `custom-metrics.metrics.k8s.io/v1alpha1` types ship in `k8s.io/metrics`, which moved into the kubernetes/kubernetes staging tree in [kubernetes#45180](https://github.com/kubernetes/kubernetes/pull/45180) |
| v1.8 | Renamed to `custom.metrics.k8s.io` and moved to `v1beta1` ([kubernetes#50920](https://github.com/kubernetes/kubernetes/pull/50920)) |
| v1.12 | `v1beta2` adds metric label selectors ([kubernetes#64097](https://github.com/kubernetes/kubernetes/pull/64097)) |

Several adapters implement the API, including
[Prometheus Adapter](https://github.com/kubernetes-sigs/prometheus-adapter),
the [Stackdriver adapter](https://github.com/GoogleCloudPlatform/k8s-stackdriver/tree/master/custom-metrics-stackdriver-adapter)
and [kube-metrics-adapter](https://github.com/zalando-incubator/kube-metrics-adapter).
Most are built on the
[custom-metrics-apiserver](https://github.com/kubernetes-sigs/custom-metrics-apiserver)
library, so adding `v1` there reaches them through a dependency update. Every
HPA that uses a `Pods` or `Object` metric fetches that metric through this API.

The API is still beta, which carries a weaker compatibility commitment than
its long use suggests. [KEP-1635](https://kep.k8s.io/1635) asks that beta APIs
either graduate or be deprecated.

### Goals

- Serve the `v1beta2` API under `v1`, with the same fields, route shapes and
  semantics under the `v1` prefix.
- Teach the in-tree custom metrics client
  (`k8s.io/metrics/pkg/client/custom_metrics`) to negotiate `v1`, without
  changing its exported Go interface.
- Keep clients and adapters that share a supported version working through
  upgrades and rollbacks.
- Document how adapters should register `v1` and how operators roll it back.

### Non-Goals

- Changing the API in `v1` beyond the version name.
- Deprecating or removing `v1beta1` or `v1beta2`. That is a separate decision
  under the
  [deprecation policy](https://kubernetes.io/docs/reference/using-api/deprecation-policy/).
- Changing `autoscaling/v2` or the HPA algorithm.
- Requiring any particular adapter to ship `v1` within the v1.39 release
  window. See [Graduation Criteria](#graduation-criteria).

## Proposal

1. Add `custom.metrics.k8s.io/v1` to `k8s.io/metrics`, with versioned types
   matching `v1beta2`, and generate its conversions, deepcopy, protobuf and
   OpenAPI definitions.
2. Register `v1` in the `custom_metrics/install` package, so servers that
   install handlers from that scheme can serve it. A cluster exposes it only
   once a `v1.custom.metrics.k8s.io` APIService is registered.
3. Add `v1` to the versions the custom metrics client understands. Version
   selection stays the same, and the client keeps returning `v1beta2` Go
   types. This ships in the same release as the types: the client only
   selects `v1` once an adapter registers it as preferred, so splitting the
   two would delay HPA use of `v1` by a release without lowering risk.
   KEP-5207 published `metrics.k8s.io/v1` first; HPA support for it is still
   in review
   ([kubernetes#141366](https://github.com/kubernetes/kubernetes/pull/141366)).
4. Add a custom metrics mode to agnhost, modelled on its existing external
   metrics server, that records which version served each metric read.
5. Document `v1` and the rollback rule for its APIService in the API
   reference and the HPA docs.

### Risks and Mitigations

If an adapter stops serving `v1` during rollback but still answers aggregated
discovery, a leftover `v1` APIService can keep `v1` preferred. Discovery can
report `v1` as `Current` even when the APIService has `Available=False`.
Clients that select `v1` then receive `503` on metric reads even if a beta
version still works.

Before rolling back the adapter, verify that a beta version serves metric
reads and delete the `v1.custom.metrics.k8s.io` APIService. Clients can
select the beta once discovery reflects the removal and their cached
selection is invalidated.

## Design Details

An adapter serves the API through the aggregation layer:

```mermaid
graph LR
    A[HPA controller] -- "GET /apis/custom.metrics.k8s.io/{version}/..." --> B[kube-apiserver]
    B -- "{version}.custom.metrics.k8s.io APIService" --> C[adapter]
    C -- "query" --> D[metrics backend]
    D -- "series" --> C
    C -- "MetricValueList" --> B
    B -- "MetricValueList" --> A
```

kube-apiserver authenticates and authorizes the request before proxying it.
In the standard delegated setup, the adapter verifies the front-proxy client
certificate, then authorizes the original identity, typically with a
SubjectAccessReview.

### Paths

`v1` serves the same route shapes as `v1beta2`:

```
GET /apis/custom.metrics.k8s.io/v1/namespaces/{ns}/{resource}/{name}/{metric}
GET /apis/custom.metrics.k8s.io/v1/namespaces/{ns}/{resource}/*/{metric}?labelSelector=...
GET /apis/custom.metrics.k8s.io/v1/namespaces/{ns}/metrics/{metric}
GET /apis/custom.metrics.k8s.io/v1/{resource}/{name}/{metric}
GET /apis/custom.metrics.k8s.io/v1/{resource}/*/{metric}?labelSelector=...
```

`{resource}` may be group-qualified (`deployments.apps`), `*` selects every
object matching `labelSelector`, and `namespaces/{ns}/metrics/{metric}`
describes the Namespace itself. `metricLabelSelector` filters metric series
where the provider supports it. Every route returns a `MetricValueList`.

### Types

`staging/src/k8s.io/metrics/pkg/apis/custom_metrics/v1` has the same types,
fields, JSON and protobuf tags, comments and generator annotations as
[`v1beta2`](https://github.com/kubernetes/kubernetes/blob/ce9710e5109/staging/src/k8s.io/metrics/pkg/apis/custom_metrics/v1beta2/types.go):
`MetricValueList`, `MetricValue`, `MetricIdentifier`, `MetricListOptions`
and the `AllObjects` constant. Conversions to and from the internal version
are generated. The client registers both version identities in its scheme
and converts each through the internal type.

### Registration

`custom_metrics/install` registers `v1` and puts it first in priority,
keeping the existing relative order of the betas (`v1beta1` above
`v1beta2`):

```go
utilruntime.Must(scheme.SetVersionPriority(v1.SchemeGroupVersion, v1beta1.SchemeGroupVersion, v1beta2.SchemeGroupVersion))
```

custom-metrics-apiserver lists only the first version in its own group
discovery, so it should list every version before it serves `v1`. Clients that
go through kube-apiserver are not affected.

For cluster clients, the APIService registrations decide discovery order
([handler_apis.go#L99-L124](https://github.com/kubernetes/kubernetes/blob/ce9710e5109/staging/src/k8s.io/kube-aggregator/pkg/apiserver/handler_apis.go#L99-L124)),
so an adapter still controls when `v1` becomes preferred through its
`v1.custom.metrics.k8s.io` APIService. KEP-5207 put `v1` first in the
`metrics.k8s.io` scheme in the same way
([kubernetes#139223](https://github.com/kubernetes/kubernetes/pull/139223)).

### Client

In `k8s.io/metrics/pkg/client/custom_metrics`:

- `MetricVersions` becomes `v1`, `v1beta2`, `v1beta1`, internal. The
  converter's scheme registers `v1`.
- Version selection doesn't change.
- The exported interface (`CustomMetricsClient`, `MetricsInterface`) keeps
  returning `*v1beta2.MetricValue` and `*v1beta2.MetricValueList`. Responses
  read over `v1` are converted to `v1beta2`, as `v1beta1` responses are today.

**Why the return types stay `v1beta2`.** Changing the return types to `v1`
would break existing implementations and callers of the exported interface.
Since `v1` and `v1beta2` have identical fields and semantics, conversion loses
no information.

### Guidance for adapters

- Register `v1.custom.metrics.k8s.io` next to `v1beta1` and `v1beta2`. This
  KEP recommends keeping both beta registrations until the betas are formally
  removed. Kubernetes cannot enforce this for out-of-tree adapters.
- To keep `v1beta2` preferred for one release, give `v1` a lower
  `versionPriority` than `v1beta2`. Equal priorities make `v1` preferred.
- On rollback to a release without `v1`, delete the `v1` APIService.
- custom-metrics-apiserver needs a code change to serve `v1`, not only a newer
  `k8s.io/metrics`: a query parameter conversion for `v1`
  ([conversion.go](https://github.com/kubernetes-sigs/custom-metrics-apiserver/blob/master/pkg/apiserver/installer/conversion.go))
  and regenerated OpenAPI definitions. Adapters built on it should register
  the `v1` APIService only after moving to a release with that change.

**Deprecation-policy rule 4b.**
[Rule 4b](https://kubernetes.io/docs/reference/deprecation-policy/#deprecating-parts-of-the-api)
requires one release supporting both versions before advancing the preferred
version. Since adapters control version preference through APIService
registration, this KEP recommends keeping `v1beta2` preferred for the first
release that serves `v1`.

For example, the upstream test adapter registers `v1beta1` at
`versionPriority: 100` and `v1beta2` at `200`
([testing-adapter.yaml](https://github.com/kubernetes-sigs/custom-metrics-apiserver/blob/master/test-adapter-deploy/testing-adapter.yaml)).
The first release that serves `v1` adds it between them, so `v1beta2` stays
preferred:

```yaml
apiVersion: apiregistration.k8s.io/v1
kind: APIService
metadata:
  name: v1.custom.metrics.k8s.io
spec:
  group: custom.metrics.k8s.io
  version: v1
  service:
    name: custom-metrics-apiserver
    namespace: custom-metrics
  caBundle: <base64-encoded CA>
  groupPriorityMinimum: 100
  versionPriority: 150 # v1beta1=100 < v1=150 < v1beta2=200
```

A later release raises `v1` above `v1beta2`, for example to
`versionPriority: 300`, to make it preferred. A rollback to a release without
`v1` deletes this object.

### Compatibility matrix

The `v1`, `v1beta1` and `v1beta2` APIServices can be registered at the same
time. A request is served only if an APIService is registered and available
for the exact version requested. A request for a version that isn't registered
gets `404 NotFound`, while requests to other registered versions are
unaffected.

The client columns list the versions each client supports. The HPA
controller's client supports `v1` from v1.39. The table assumes the adapter
ranks `v1beta2` above `v1beta1`.

| Registered APIServices | `v1`, `v1beta2`, `v1beta1` client request | `v1beta2`, `v1beta1` client request |
| --- | --- | --- |
| `v1beta1` + `v1beta2` (before upgrade) | Served over `v1beta2` | Served over `v1beta2` |
| `v1` + `v1beta1` + `v1beta2` (during migration, `v1beta2` preferred) | Served over `v1beta2` | Served over `v1beta2` |
| `v1` + `v1beta1` + `v1beta2` (during migration, `v1` preferred) | Served over `v1` | Served over `v1beta2` |
| `v1beta1` + `v1beta2` (after `v1` removed on rollback) | `404 NotFound` until the client re-selects, then served over `v1beta2` | Served over `v1beta2` |
| `v1` only (after `v1beta1` and `v1beta2` removed) | Served over `v1` | Error: `no known available metric versions found` |

A `v1` APIService left behind on rollback is covered in
[Risks and Mitigations](#risks-and-mitigations).

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None.

##### Unit tests

Extend the existing tests in `k8s.io/metrics` to cover `custom.metrics.k8s.io/v1`:

- `pkg/apis/roundtrip_test.go` for API round trips and compatibility.
- `pkg/client/custom_metrics/util_test.go` for `MetricListOptions` conversion.

Add tests in `pkg/client/custom_metrics` for version selection across `v1`,
`v1beta2` and `v1beta1`. Cover an unrecognized preferred version, no
supported version, and re-selection after cache invalidation.

##### Integration tests

Run the custom metrics client against a real kube-apiserver and a test
adapter serving multiple versions of `custom.metrics.k8s.io`. Register
`v1beta2`, add `v1` at a higher priority, lower its priority below
`v1beta2`, then remove `v1`. After each change, wait for discovery to
reflect it and invalidate the client's cached selection. Verify that reads
succeed and that the adapter receives them over `v1beta2`, `v1`, `v1beta2`
and `v1beta2`, respectively.

Add a separate rollback test that deletes `v1` while it is still preferred:

1. Register `v1beta2`, and `v1` at a higher priority. Start the periodic cache
   invalidation that the HPA controller uses (`PeriodicallyInvalidate`), with a
   short interval, and verify that the client reads over `v1`.
2. Delete the `v1` APIService while the adapter keeps serving both versions.
3. Verify that the same client resumes successful reads over `v1beta2`, without
   the test invalidating the cache or recreating the client. Reads may fail
   until discovery drops `v1` and the next invalidation, so the test polls for
   recovery within a bounded time.

##### e2e tests

Add a custom metrics server to agnhost based on its external metrics server.
Verify that the HPA scales a Deployment using a `Pods` metric in one test and
an `Object` metric in another. In both tests, use the server's record of
metric reads to confirm that the HPA used `custom.metrics.k8s.io/v1`.

###### Conformance

The API is served by an optional add-on through the aggregation layer.
[Conformance tests can't depend on optional components](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md#conformance-test-requirements),
and the HPA conformance tests were
[marked ineligible](https://github.com/kubernetes/kubernetes/pull/107349) for
the same reason. KEP-5207 handled `metrics.k8s.io` the same way. The e2e tests
still run in community CI.

### Graduation Criteria

#### Alpha

`custom-metrics.metrics.k8s.io/v1alpha1` shipped in v1.7, before the KEP
process.

#### Beta

`custom.metrics.k8s.io/v1beta1` shipped in v1.8, and `v1beta2` in v1.12,
before the KEP process. `v1` reuses the current `v1beta2` contract.

#### GA

- `custom.metrics.k8s.io/v1` types, conversions and client negotiation are
  merged in kubernetes/kubernetes.
- The unit, integration and e2e tests described in the [Test Plan](#test-plan)
  are merged and passing in CI.
- The upgrade, rollback and re-upgrade run under
  [Rollout, Upgrade and Rollback Planning](#rollout-upgrade-and-rollback-planning)
  is recorded in this KEP.
- The API reference and the HPA docs describe `v1` and the APIService
  rollback rule.

GA does not depend on an out-of-tree adapter serving `v1`, as with KEP-5207:
`metrics.k8s.io/v1` shipped in v1.37 (2026-08-26), and the metrics-server PR
that serves it merged a month later
([metrics-server#1855](https://github.com/kubernetes-sigs/metrics-server/pull/1855)).
Here agnhost exercises the `v1` path end to end before GA.
custom-metrics-apiserver can serve `v1` once it makes the change described in
[Guidance for adapters](#guidance-for-adapters). Prometheus Adapter is out of
scope while its
[deprecation](https://github.com/kubernetes-sigs/prometheus-adapter/issues/701)
is under discussion.

#### Deprecation

Deprecation of `v1beta1` and `v1beta2` is outside this KEP's scope and
follows the
[deprecation policy](https://kubernetes.io/docs/reference/using-api/deprecation-policy/).

### Upgrade / Downgrade Strategy

No metric data is persisted, so nothing is migrated.

- **Upgrading the control plane** to v1.39 changes nothing until an adapter
  registers `v1`. The new client keeps using an available beta.
- **Upgrading the adapter** is two steps: deploy a release that serves `v1`,
  then register the `v1.custom.metrics.k8s.io` APIService. Old clients keep
  using a beta. New clients use `v1` once it is preferred.
- **Downgrading the adapter** must also delete the `v1` APIService. Then read
  a metric through the beta path to confirm recovery.
- **Downgrading the control plane** brings back an old client, which ignores
  `v1` and uses an available beta.

### Version Skew Strategy

kube-controller-manager can be up to one minor version older than
kube-apiserver, and must not be newer; mixed-version HA upgrades can narrow
this. The adapter is released independently. The
[compatibility matrix](#compatibility-matrix) covers the supported
combinations. Older clients need a beta they understand, and callers may pin
either beta, so adapters keep serving both while any supported client may
lack `v1`.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

This proposal adds no feature gate. `v1` is used once an adapter serves it
and a `v1.custom.metrics.k8s.io` APIService routes to that adapter.

###### How can this feature be enabled / disabled in a live cluster?

- [x] Other
  - Describe the mechanism: deploy an adapter release that serves `v1`, then
    create the `v1.custom.metrics.k8s.io` APIService. To disable, delete the
    APIService, usually as part of downgrading the adapter.
  - Will enabling / disabling the feature require downtime of the control
    plane? No.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No.

###### Does enabling the feature change any default behavior?

Once `v1` is registered and preferred, a `v1`-aware HPA client reads custom
metrics over `v1` instead of the selected beta. Both versions have the same
fields and semantics.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes, while a beta route still works. Delete the `v1.custom.metrics.k8s.io`
APIService. Once discovery drops `v1` and the client's cached choice is
invalidated, the client selects a beta.

###### What happens if we reenable the feature if it was previously rolled back?

Once the `v1` route works again and discovery advertises `v1` as preferred,
clients select `v1` at their next re-selection. Nothing is migrated.

###### Are there any tests for feature enablement/disablement?

The planned [integration tests](#integration-tests) will register and remove
the `v1` APIService and check which version the client reads. One of them
deletes `v1` while it is preferred and checks that the client recovers over
`v1beta2` through its periodic cache invalidation.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

- A rollback that leaves a `v1` APIService behind can keep `v1` preferred
  while its reads fail.
- An adapter that advertises only `v1` breaks reads for older
  kube-controller-manager versions.

In both cases, HPAs relying only on custom metrics stop scaling
(`ScalingActive=False`). Running Pods are not deleted.

###### What specific metrics should inform a rollback?

- kube-apiserver: `aggregator_unavailable_apiservice{name="v1.custom.metrics.k8s.io"}`
  equal to 1. It does not show failures of individual metrics on an
  available APIService.
- kube-controller-manager: the rate of
  `horizontal_pod_autoscaler_controller_metric_computation_total{metric_type=~"Pods|Object",error="internal"}`
  compared before and after the change. It has no API version label.
- HPA conditions such as `ScalingActive=False` with reason
  `FailedGetPodsMetric` or `FailedGetObjectMetric`. An HPA with another valid
  metric may still show `ScalingActive=True`.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

No, not yet. Before GA, this run with the agnhost custom metrics server will
be recorded here, checking at each step which version the HPA's reads use:

1. With the betas registered, the HPA reads over `v1beta2`.
2. Register `v1` above `v1beta2`. The `v1` APIService is `Available`,
   `kubectl get --raw "/apis/custom.metrics.k8s.io/v1/namespaces/default/pods/*/test-metric"`
   returns data, and the HPA reads over `v1`.
3. Stop serving `v1` and delete its APIService. The HPA reads over `v1beta2`
   and still scales.
4. Serve and register `v1` again. The HPA reads over `v1` again.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No. Both betas remain, as long as adapters keep serving them.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

- `kubectl get apiservice v1.custom.metrics.k8s.io` shows whether `v1` is
  registered and available, not whether workloads use it.
- Adapters that instrument their routes, including those built on
  custom-metrics-apiserver, expose
  `apiserver_request_total{group="custom.metrics.k8s.io",version="v1"}`.
  kube-apiserver's own counter doesn't help: on the proxy path it only counts
  requests the aggregator terminates locally
  ([handler_proxy.go#L94-L105](https://github.com/kubernetes/kubernetes/blob/ce9710e5109/staging/src/k8s.io/kube-aggregator/pkg/apiserver/handler_proxy.go#L94-L105)).

###### How can someone using this feature know that it is working for their instance?

- [x] API .status
  - Condition name: `Available` on `v1.custom.metrics.k8s.io`, which shows
    that the serving path works.
- [x] Other (treat as last resort)
  - Details: a successful read of the configured metric with the HPA's
    selectors, for example
    `kubectl get --raw "/apis/custom.metrics.k8s.io/v1/namespaces/default/pods/*/test-metric?labelSelector=app%3Dweb"`,
    and `v1` reads in the adapter's request metrics.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

This KEP adds no SLO of its own. Operators use the APIService's availability
and the HPA metric computation error rate staying at its pre-rollout level.
Latency and freshness of metric values are the adapter's responsibility, as
in KEP-5207.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `aggregator_unavailable_apiservice` (gauge),
    `aggregator_unavailable_apiservice_total` (counter)
  - Components exposing the metric: kube-apiserver
- [x] Metrics
  - Metric name: `horizontal_pod_autoscaler_controller_metric_computation_total`,
    `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds`
    (neither identifies the API version)
  - Components exposing the metric: kube-controller-manager

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

The HPA controller doesn't report which custom metrics API version it
selected. A version-selection log or metric would make the leftover-APIService
case faster to diagnose. Optional, not a GA requirement.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- An adapter serving `custom.metrics.k8s.io`
  - Usage description: it backs the API through the aggregation layer.
    - Impact of its outage on the feature: reads of the affected custom
      metrics fail, and HPAs relying only on custom metrics stop scaling.
    - Impact of its degraded performance or high-error rates on the feature:
      slow responses delay HPA reconciliations, and errors fail the metric
      computation.

This dependency exists today for the betas. `v1` doesn't add one.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No new request types. Metric reads use the `v1` path instead of a beta path.
One more APIService adds its availability probes and discovery refreshes.

###### Will enabling / using this feature result in introducing new API types?

Versioned `v1` types with the existing kind names, and one more APIService
object, `v1.custom.metrics.k8s.io`.

###### Will enabling / using this feature result in any new calls to the cloud provider?

None are required by this KEP.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

One additional APIService object per cluster that enables `v1`.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

No material change is expected. It will be measured in the recorded upgrade
run.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Not expected. Reads are already converted to `v1beta2` today. The extra
APIService adds a little probe and discovery work.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

Not expected. With no retry, there is no new request multiplier.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

If kube-apiserver is unavailable, custom metrics reads fail, as with the
betas today. If etcd is unavailable, existing proxy routes may keep serving
for a while, but APIService changes can't be stored. Only the APIService
object is stored; no metric data is.

###### What are other known failure modes?

- `v1` reads fail: a leftover `v1` APIService that is still preferred, or an
  adapter that fails reads on a healthy `v1`
  - Detection: HPA events and the metric computation error rate. A leftover
    APIService is also not `Available` (`aggregator_unavailable_apiservice`
    is 1); a failing healthy `v1` leaves the gauge at 0.
  - Mitigations: fix the adapter, or delete the `v1` APIService after
    confirming a beta path works.
  - Diagnostics: `kubectl get apiservice v1.custom.metrics.k8s.io -o yaml`
    and `kubectl describe hpa`.
  - Testing: No dedicated automated test is planned. The rollback
    integration test covers deleting the `v1` APIService. A leftover
    registration or a failing metric handler depends on the adapter
    deployment.
- Adapter advertises only `v1`, and the HPA runs an old kube-controller-manager
  - Detection: HPA events report `no known available metric versions found`.
  - Mitigations: restore an adapter release that serves the betas, and its
    beta APIServices.
  - Diagnostics: `kubectl get --raw /apis/custom.metrics.k8s.io`.
  - Testing: The planned [unit tests](#unit-tests) cover the selection
    error when the client recognizes none of the advertised versions.
- Adapter RBAC for delegated authentication or authorization is missing
  - Detection: without read access to the `extension-apiserver-authentication`
    ConfigMap, the adapter fails to start or returns `401`. Without permission
    to create SubjectAccessReviews, it returns `403` or a server error.
  - Mitigations: a ClusterRoleBinding to `system:auth-delegator`, and a
    RoleBinding in `kube-system` to `extension-apiserver-authentication-reader`,
    unchanged from the betas.
  - Diagnostics: adapter logs and the APIService condition.
  - Testing: out of scope; this is existing adapter setup.

###### What steps should be taken if SLOs are not being met to determine the problem?

1. `kubectl get apiservices | grep custom.metrics`: check each version is
   `Available`.
2. `kubectl describe hpa <name>`: read `ScalingActive` and the events.
3. `kubectl get --raw` the same object, metric and selectors over each
   registered version, to see which version fails. If reads succeed for you
   but fail for the HPA, compare the HPA controller's permissions with yours.
4. If only `v1` fails, fix the adapter, or delete the `v1` APIService after
   confirming a beta path works.

## Implementation History

- v1.7 (2017): `custom-metrics.metrics.k8s.io/v1alpha1` ships;
  `k8s.io/metrics` moved into staging in
  [kubernetes#45180](https://github.com/kubernetes/kubernetes/pull/45180)
  (merged 2017-05-02)
- v1.8 (2017): renamed to `custom.metrics.k8s.io/v1beta1`
  ([kubernetes#50920](https://github.com/kubernetes/kubernetes/pull/50920),
  merged 2017-09-03)
- v1.12 (2018): `v1beta2`
  ([kubernetes#64097](https://github.com/kubernetes/kubernetes/pull/64097),
  merged 2018-08-27)
- 2025-04-10: first graduation KEP draft by @rexagod
  ([#5236](https://github.com/kubernetes/enhancements/pull/5236))
- 2025-05-02: successor draft by @rexagod
  ([#5269](https://github.com/kubernetes/enhancements/pull/5269))
- 2026-11-27: @Easonliuuuuu joins @tico88612 on the KEP
- 2026-12-07: KEP rewritten against the current template, targeting v1.39

## Drawbacks

- Adapters that serve `v1` must register and manage one more APIService, and
  delete it correctly on rollback.

## Alternatives

N/A
