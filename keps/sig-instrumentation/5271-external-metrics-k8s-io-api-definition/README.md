# KEP-5271: external.metrics.k8s.io API definition

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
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
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [X] (R) Design details are appropriately documented
- [X] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [X] e2e Tests for all Beta API Operations (endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md)
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [X] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) within one minor version of promotion to GA
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [X] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [X] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

Promote the `external.metrics.k8s.io` API to stable. Add `v1` with the same
types as `v1beta1`, and make the HPA controller select the version through
discovery.

## Motivation

The HPA controller reads `External` metrics through
`external.metrics.k8s.io/v1beta1`. Adapters such as Prometheus Adapter and
KEDA serve this API. The API fields have not changed since `v1beta1` was
added in v1.10
([kubernetes/kubernetes#60079](https://github.com/kubernetes/kubernetes/pull/60079)),
but there is no stable version for adapters and clients to move to.

[KEP-5207](https://kep.k8s.io/5207) graduated `metrics.k8s.io` to `v1` in
v1.37. This KEP does the same for `external.metrics.k8s.io`.

### Goals

- Graduate `external.metrics.k8s.io` to stable, by introducing the same API under
  `v1` as exists currently under `v1beta1`.
- Make the HPA controller select the API version through discovery, so that it
  keeps working with adapters that serve only `v1beta1` and uses `v1` when
  discovery prefers it.
- The graduation (and thus the migration to the newer version) should be
  non-breaking.

### Non-Goals

- Introduce `v1` version of the API that differs from `v1beta1` in any way,
  except naming.
- Deprecate or remove `v1beta1`. It stays in `k8s.io/metrics`. Deprecating it
  is a separate decision under the
  [deprecation policy](https://kubernetes.io/docs/reference/using-api/deprecation-policy/).
- Add `v1` to Prometheus Adapter. Its deprecation is discussed in
  [kubernetes-sigs/prometheus-adapter#701](https://github.com/kubernetes-sigs/prometheus-adapter/issues/701).

## Proposal

Introduce `external.metrics.k8s.io/v1` with the same fields and selector
semantics as `v1beta1`, and keep `v1beta1` for existing clients.

The external metrics client in `k8s.io/metrics` gets a new constructor that
picks the version from discovery, as the custom metrics client already does,
and kube-controller-manager uses it for the HPA controller. The HPA controller
is the only in-tree consumer of that client. The existing constructors keep
their behavior: `NewForConfig` and `NewForConfigOrDie` use `v1beta1`, and
`New` uses the REST client it is given. The `v1beta1` Go interface stays, and
a value read through `v1` is returned as the `v1beta1` types, so existing
callers keep compiling.

Adapters can add `v1` on their own schedule. With an adapter that serves only
`v1beta1`, HPA keeps using `v1beta1`, as long as aggregated discovery lists it
as current (see [Risks and Mitigations](#risks-and-mitigations)). Adapters
built on
[`sigs.k8s.io/custom-metrics-apiserver`](https://github.com/kubernetes-sigs/custom-metrics-apiserver)
need that library to serve both versions. Today its `InstallExternalMetricsAPI`
installs only the version that `k8s.io/metrics` puts first in
`SetVersionPriority`. If `v1` came first there, an adapter that only updates
its dependencies would serve `v1` and stop serving `v1beta1`. So `v1beta1`
stays first in `k8s.io/metrics` until the library installs both versions. This
order does not affect which version HPA selects.

<<[UNRESOLVED @dgrisonnet]>>
`v1` keeps the `v1beta1` selector semantics. The `labelSelector` parameter
stays a Kubernetes label selector, so a selector value that is not a valid
label value, such as one with `/` or `#`, still fails
([kubernetes/kubernetes#102056](https://github.com/kubernetes/kubernetes/issues/102056)).
The HPA API accepts such a value, but the HPA controller cannot convert it,
and `custom-metrics-apiserver` rejects it in the query.

The earlier GA issue
([kubernetes/enhancements#3135](https://github.com/kubernetes/enhancements/issues/3135#issuecomment-1065232831))
said that #102056 will need to be addressed as part of the GA. Two fixes are
suggested in #102056:

- Accept more selector values. This is not a compatible change under the
  [API change rules](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api_changes.md#on-compatibility),
  because invalid values would become valid, so it has to be decided before GA.
- Add an optional filter field to the HPA API, and a query parameter for it.
  This can come after GA. The HPA controller would first have to know whether
  an adapter supports the parameter. `custom-metrics-apiserver` ignores a
  parameter that it does not know and returns all series, and the controller
  adds them up.

SIG Instrumentation should confirm that GA can keep these semantics and track
#102056 separately.
<<[/UNRESOLVED]>>

Access control does not change. An RBAC rule names the API group, and the
metric as the resource, but not the version, so existing roles, including the
role of the HPA controller, also cover `v1`. The review of the original API
proposal asked for [a clear idea on access
control](https://github.com/kubernetes/community/pull/1802#discussion_r170535704)
before GA, possibly with a policy for label level access. That policy would be
a new object, so it can be added after GA.

### Risks and Mitigations

Each APIService registers one group/version and forwards requests for that
version to its backing service. The adapter must implement the corresponding
version discovery and metric data routes and encode the requested version in
the response. An additional APIService does not convert requests to a version
the adapter already serves.

| HPA client | Registered and served versions | Expected request |
| --- | --- | --- |
| Existing beta client | `v1beta1`, with or without `v1` | `v1beta1` |
| Existing beta client | `v1` only | `v1beta1`, and the read fails |
| Version-aware client | `v1beta1` only | `v1beta1` |
| Version-aware client | `v1` only | `v1` |
| Version-aware client | Both versions, stable preferred | `v1` |
| Version-aware client | Both versions, beta preferred | `v1beta1` |
| Version-aware client | Both registered, adapter serves only `v1beta1`, aggregated discovery marks `v1` as stale | `v1beta1` |
| Version-aware client | Both registered, adapter serves only `v1beta1`, aggregated discovery lists `v1` as current with no resources | `v1` if it comes first, and the metric read fails |

HPA does not use a version that the aggregator marks as stale. A version is
stale when its discovery request fails, which happens when:

- the adapter cannot be reached
- the adapter does not serve aggregated discovery, and returns an error for
  `/apis/external.metrics.k8s.io/<version>`
- the adapter returns 503 for `/apis`, even if its version paths still work.
  For other errors, such as 403, 404 and 500, the aggregator falls back to
  unaggregated discovery. For 503 it does not.

In the 503 case the existing beta client can still read metrics, and the
version-aware client cannot. The custom metrics client already has this limit.

If the adapter serves aggregated discovery but leaves a version out of its
document, the aggregator lists that version as current with no resources.
Adapters built on `k8s.io/apiserver` serve aggregated discovery, so this is the
normal result for a `v1` APIService in front of such an adapter that serves
only `v1beta1`. Adapters built on `custom-metrics-apiserver` also leave out
`v1beta1`
([kubernetes-sigs/custom-metrics-apiserver#259](https://github.com/kubernetes-sigs/custom-metrics-apiserver/issues/259)).
So the version-aware client has to keep a current version that has no
resources. If it skipped such versions, it could not read from these adapters.

A client that only knows `v1beta1` stops working if the `v1beta1` APIService
is removed. Register each version only after the adapter serves it. The client
does not retry a failed metric read with another version. A missing metric, a
forbidden request or an unavailable backend is returned as a read error.

## Design Details

The `external.metrics.k8s.io` API enables operations based on global metric(s)
that are not associated with any objects within the cluster, in a manner that is
adapter-agnostic. As a part of the aggregation layer, adapters instrumenting the
API benefit from APIServer's authentication and authorization measures
out-of-the-box (on top of their own), while the API itself serves as a
standardized interface for such operations within the ecosystem.

The diagram below gives a general idea on the flow:

```mermaid
graph TD
A[Requester] -- GET external.metrics.k8s.io/v1beta1/... --> B[API Server]
B -- v1beta1.external.metrics.k8s.io APIService --> C[Adapter]
C -- v1beta1.ExternalMetricValueList --> B
C -- metric resolution --> D[Metrics backend]
```

- The requester, through the `external.metrics.k8s.io` client, sends out a verb
  request. The format of the request is implicitly dictated by
  `k8s.io/metrics/pkg/apis/external_metrics` as this conformance ensures that the
  adapter understands it. It takes the shape of:
  ```
  GET /apis/external.metrics.k8s.io/v1beta1/namespaces/{ns}/{metricName}?{params}
  ```
  For example, to fetch an external metric like `foo-qps` from a cloud-based load balancer:
  ```
  GET /apis/external.metrics.k8s.io/v1beta1/namespaces/{ns}/foo-qps?labelSelector=app=frontend
  ```
- The responsible addon APIServer is identified based on the registered
  APIService object that matches the request's API. For Prometheus Adapter,
  the APIService can look like this:
  ```yaml
  apiVersion: apiregistration.k8s.io/v1
  kind: APIService
  metadata:
    name: v1beta1.external.metrics.k8s.io
  spec:
    group: external.metrics.k8s.io
    groupPriorityMinimum: 100
    caBundle: <base64-encoded-serving-CA-bundle>
    service:
      name: prometheus-adapter
      namespace: monitoring
    version: v1beta1
    versionPriority: 100
  ```
- The aggregator identifies itself to the adapter with its proxy client
  certificate, and passes the identity of the original requester in headers
  such as `X-Remote-User` and `X-Remote-Group`. When the APIService sets
  `caBundle`, the aggregator verifies the serving certificate of the adapter
  with it.
- The adapter queries the metrics backend for the metrics requested, while
  resolving them first on its own end when needed. For example, the following
  `externalRules` entry defines how Prometheus Adapter resolves `foo-qps`:
  ```
  externalRules:
    - seriesQuery: 'foo_requests_total{namespace!=""}'
      resources:
        overrides:
          namespace:
            resource: "namespace"
      name:
        matches: "foo_requests_total"
        as: "foo-qps"
      metricsQuery: 'sum(rate(<<.Series>>{<<.LabelMatchers>>}[1m])) by (app)'
  ```
- The requested metric resolves to one or more metrics in the matching metric
  family, and the returned response from the adapter takes the form of a
  versioned `ExternalMetricValueList`:
  ```
  {
    "apiVersion": "external.metrics.k8s.io/v1beta1",
    "kind": "ExternalMetricValueList",
    "items":
      [
        {
          "metricName": "foo-qps",
          "metricLabels": {"app": "frontend"},
          "timestamp": "2026-01-01T00:00:00Z",
          "value": "30"
        }
      ]
  }
  ```
  The optional JSON field `window` is measured in seconds.
  The HPA controller uses the metric values. It does not use `window`.

### Test Plan

[X] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

`external.metrics.k8s.io` is served through the aggregation layer by an
optional add-on, so it is not eligible for conformance tests, for the same
reason that the HPA endpoints were
[marked ineligible](https://github.com/kubernetes/kubernetes/pull/107349).
The conformance items in the checklist above stay unchecked.

##### Prerequisite testing updates

The agnhost `external-metrics` server
([`test/images/agnhost/external-metrics`](https://github.com/kubernetes/kubernetes/tree/master/test/images/agnhost/external-metrics))
advertises only `v1beta1`, but it answers a metric request for any version
with a `v1beta1` body, so a test that checks only the status code passes for
any version. Before it can test version selection, it needs to return 404 for
a metric read through a version it does not serve, and to serve either only
`v1beta1` or both versions from the same data. It logs the path of each
request when the request arrives, so it also needs to log the status code of
each metric response, to tell a successful read from a failed one. The e2e
tests use the agnhost image set in `test/utils/image/manifest.go` (2.68.0
today), so these changes reach the e2e test only after a new agnhost image is
built, promoted and set there. The server was added the same way, in
[kubernetes/kubernetes#136721](https://github.com/kubernetes/kubernetes/pull/136721),
[kubernetes/k8s.io#9065](https://github.com/kubernetes/k8s.io/pull/9065) and
[kubernetes/kubernetes#136777](https://github.com/kubernetes/kubernetes/pull/136777).

##### Unit tests

- [`k8s.io/metrics/pkg/apis/roundtrip_test.go`](https://github.com/kubernetes/kubernetes/blob/master/staging/src/k8s.io/metrics/pkg/apis/roundtrip_test.go):
  add the `v1` types to the round trip and compatibility tests.
- [`k8s.io/metrics/pkg/client/external_metrics`](https://github.com/kubernetes/kubernetes/tree/master/staging/src/k8s.io/metrics/pkg/client/external_metrics):
  there are no tests today. Add tests against an HTTP test server for version
  selection with only `v1beta1`, only `v1`, both versions with each preference,
  an unknown preferred version and no supported version. Check the path,
  namespace and label selector of each request. Check that a value read through
  `v1` reaches the caller through the `v1beta1` Go types, and that a 403, 404
  or 503 is returned without a request to the other version.
- [`k8s.io/kubernetes/pkg/controller/podautoscaler/metrics`](https://github.com/kubernetes/kubernetes/blob/master/pkg/controller/podautoscaler/metrics/client_test.go):
  `TestRESTClientExternalMetrics` uses a fake client that returns decoded
  objects, so it does not see the API version. It keeps checking the values,
  a zero value, the error for an empty list and the timestamp.

##### Integration tests

- [`test/integration/podautoscaler`](https://github.com/kubernetes/kubernetes/tree/master/test/integration/podautoscaler):
  these HPA tests use a fake external metrics client, so they do not cover
  discovery.
- Add a test that registers an adapter through the aggregation layer, as
  [`test/integration/examples/apiserver_test.go`](https://github.com/kubernetes/kubernetes/blob/master/test/integration/examples/apiserver_test.go)
  does for the sample API server. The test keeps one client while it moves from
  `v1beta1` only to both versions, changes the priorities, removes `v1` and
  adds it back. After each change it clears the version cache of the client, as
  `PeriodicallyInvalidate` does, and checks the request path, the values, and
  the `apiVersion` and `kind` in the response body (client-go clears these two
  in the decoded object).
- In the same test, cover a `v1` APIService whose backend serves only
  `v1beta1`, with the same priority for both APIServices:
  - If the backend has no aggregated discovery, `v1` is stale and the client
    uses `v1beta1`.
  - If the backend has aggregated discovery without `v1`, `v1` is current with
    no resources. The client selects `v1` and the read fails. The aggregator
    answers it with 503 and does not call the backend, because the `v1`
    APIService is not `Available`, so the test checks the failure on the client
    side. It waits for `Available=False` before it reads, because the
    aggregator updates this condition and aggregated discovery separately.

##### e2e tests

- [`test/e2e/autoscaling/horizontal_pod_autoscaling_external_metrics.go`](https://github.com/kubernetes/kubernetes/blob/master/test/e2e/autoscaling/horizontal_pod_autoscaling_external_metrics.go)
  scales a deployment on an external metric served by agnhost. It runs in
  `ci-kubernetes-e2e-autoscaling-hpa-cpu`
  ([sig-autoscaling-hpa-periodics](https://testgrid.k8s.io/sig-autoscaling-hpa-periodics)).
  Today it registers only the `v1beta1` APIService and checks only the replica
  count, so it would also pass if kube-controller-manager still used the
  `v1beta1` client.

  The test will register `v1beta1` first and wait until the agnhost log shows a
  successful read through it. Then it registers `v1` with the same priority and
  waits for a successful read of
  `/apis/external.metrics.k8s.io/v1/namespaces/<test-namespace>/queue_messages_ready`.
  HPA moves to `v1` only after kube-controller-manager clears the version
  cache, so this step covers that too. After that, the test changes the metric
  value, checks that the deployment scales to the expected replica count, and
  checks that the log has no more reads through `v1beta1`.

  The test is `[Serial]`, and it creates and deletes both APIServices itself, as
  it already does for `v1beta1`. The scale-to-zero test in the same file uses
  the same helpers. Other version changes are tested in integration, as
  suggested for resource metrics in
  [kubernetes/kubernetes#141366](https://github.com/kubernetes/kubernetes/pull/141366#issuecomment-6289656236).

### Graduation Criteria

#### GA

- `k8s.io/metrics` has the `v1` types and the version-aware client, and keeps
  the `v1beta1` types.
- The HPA controller selects the version through discovery. The tests in the
  Test Plan and the manual upgrade, downgrade and upgrade test pass.
- The agnhost test adapter serves both versions, and the HPA e2e test checks
  that HPA moves from `v1beta1` to `v1` and scales on values read through
  `v1`.
- The external metrics e2e test, which runs daily in
  `ci-kubernetes-e2e-autoscaling-hpa-cpu`, has no non-infra related flakes in
  the last month before the promotion.
- User documentation covers the adapter rollout order, how to check that a
  version works, and rollback.

Please note that the ALPHA and BETA sections were left out here as those
pre-date the KEP process in k/k. For more information, please see the KEP issue.

### Upgrade / Downgrade Strategy

Upgrading the control plane needs no change to the adapter. With an adapter
that serves only `v1beta1`, HPA keeps reading through `v1beta1`, as long as
aggregated discovery lists `v1beta1` as current. An adapter that returns 503
for `/apis` has to fix that before the upgrade (see
[Risks and Mitigations](#risks-and-mitigations)).

To start using `v1`, update the adapter so that it serves `v1`, then create
the `v1` APIService. Check that the APIService is `Available` and that a
metric read through `v1` returns data. If the adapter runs more than one
replica, create the `v1` APIService only after every replica that receives
traffic serves `v1`. Each availability check sends five discovery requests,
and one success makes the APIService `Available`, so it can be `Available`
while an old replica still serves only `v1beta1`. Keep the `v1beta1`
APIService while clients that only know `v1beta1` use it, or while the
control plane may be rolled back.

Before rolling the control plane back, make sure that `v1beta1` works, as
described in [Feature Enablement and Rollback](#feature-enablement-and-rollback).
To stop serving `v1` while the controller is version-aware, give `v1beta1` the
higher `versionPriority`, wait until HPA reads through `v1beta1`, delete the
`v1` APIService, and then remove `v1` from the adapter. The same section
describes these steps.

### Version Skew Strategy

The version-aware client uses the rule of the custom metrics client
(`chooseVersion` in `k8s.io/metrics/pkg/client/custom_metrics`). It takes the
preferred version of the group if the client supports it, and otherwise the
first supported version in the order that discovery lists. The HPA controller
reads aggregated discovery, and client-go leaves out the versions that the
aggregator marks as stale. A version that the aggregator lists as current is
kept, even when it has no resources (see
[Risks and Mitigations](#risks-and-mitigations)). The selected version is
cached. `PeriodicallyInvalidate` clears the cache every HPA sync period, as it
already does for custom metrics, and the next metric read selects the version
again from discovery.

Discovery lists versions by `versionPriority`. With equal priorities, `v1`
comes before `v1beta1`. So an operator who gives `v1beta1` the higher priority
keeps HPA on `v1beta1`, even when `v1` works. The resource metrics client
proposed in
[kubernetes/kubernetes#141366](https://github.com/kubernetes/kubernetes/pull/141366)
also follows the order of discovery, after
[this review discussion](https://github.com/kubernetes/kubernetes/pull/141366#discussion_r4436785085).
Always using `v1` is listed under [Alternatives](#alternatives).

Adapters that serve both versions should register both APIServices with the
same `versionPriority`, as the metrics-server chart does for
`v1.metrics.k8s.io` and `v1beta1.metrics.k8s.io` (100 for both). HPA then
uses `v1`, and an operator can still give `v1beta1` a higher priority. KEDA
sets 100 for `v1beta1.external.metrics.k8s.io` today.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [X] Other
  - Describe the mechanism: An operator enables `v1` by updating the adapter
    to serve it and creating the `v1` APIService. Deleting that APIService
    withdraws `v1`. The HPA controller always selects the version through
    discovery, and with only the `v1beta1` APIService it selects `v1beta1`.
  - Will enabling / disabling the feature require downtime of the control
    plane? No.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No.

###### Does enabling the feature change any default behavior?

Yes. The HPA controller reads external metrics only if discovery lists a
version as current. With an adapter that serves only `v1beta1`, it keeps using
`v1beta1`. With an adapter that serves both versions, it switches to the
version that discovery prefers, which is `v1` unless an operator gives
`v1beta1` a higher priority. Both versions return the same fields and values.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

The `v1` endpoint can be withdrawn if `v1beta1` works. The version selection
in the HPA controller cannot be turned off, so `disable-supported` is `false`
in `kep.yaml`.

Before you withdraw `v1`, read a metric through `v1beta1` with the HPA's
namespace and selector, and check that it returns data. If the adapter serves
only `v1`, first make it serve `v1beta1` and create the `v1beta1` APIService.
Without them, HPA has no version to move to, and waiting does not help.

While both versions work, give the `v1beta1` APIService a higher
`versionPriority` than the `v1` one. HPA moves to `v1beta1` when its version
cache is cleared, which happens every HPA sync period. Check in the request
metrics or logs of the adapter that HPA reads through `v1beta1`, and then
delete the `v1` APIService.

If you delete the `v1` APIService while HPA still reads through `v1`, external
metric reads fail until the version cache is cleared and the HPA reads the
metric again. This usually takes at most two HPA sync periods, and longer if
discovery fails or the HPA workers fall behind. In that time
`kubectl describe hpa` shows `<unknown>` for the metric. Wait until each
external metric has a value in `status.currentMetrics` again, and check that
the adapter receives reads through `v1beta1`, because the old values stay if a
status update fails.

Other clients that read only `v1` stop working until the `v1` APIService is
created again. Check `v1beta1` in the same way before you roll the control
plane back to a version that only knows `v1beta1`.

###### What happens if we reenable the feature if it was previously rolled back?

Create the `v1` APIService again after the adapter serves `v1`, and give both
APIServices the same `versionPriority`. The controller selects `v1` again
after its version cache is cleared.

###### Are there any tests for feature enablement/disablement?

See the version transition and HPA cases in the [Test Plan](#test-plan).

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

A registered but unavailable version or a versioned data route missing from
the adapter can prevent HPA from reading the metric. If the control plane is
rolled back while the adapter serves only `v1`, HPA cannot read external
metrics at all. Existing pods keep running, but the HPA may be unable to scale
on that metric. Inspect APIService availability, perform a metric read with
the same selector and check the HPA conditions and current metrics.

###### What specific metrics should inform a rollback?

- `horizontal_pod_autoscaler_controller_metric_computation_total{metric_type="External",error="internal"}`
- `aggregator_unavailable_apiservice{name="v1.external.metrics.k8s.io"}`

The first counts external metric computations that failed, which include
failed metric reads. See
[pkg/controller/podautoscaler/horizontal.go](https://github.com/kubernetes/kubernetes/blob/master/pkg/controller/podautoscaler/horizontal.go)
for more information. The second is 1 while the `v1` APIService is
unavailable. The histogram
`horizontal_pod_autoscaler_controller_metric_computation_duration_seconds{metric_type="External"}`
shows how long these computations take.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Not yet. It will be tested manually before graduation with the agnhost test
adapter, once it can serve only `v1beta1` or both versions (see
[Prerequisite testing updates](#prerequisite-testing-updates)). The agnhost
log shows the path of each request, so each step checks which version HPA
reads. The integration test in the Test Plan keeps one version-aware client
and checks that it follows changes to the APIServices. It does not run an
older controller.

The API is read-only and has no stored objects, so no step migrates data. Only
the registered APIServices and the version that HPA selects change.

1. Upgrade the control plane, kube-apiserver and then kube-controller-manager,
   while the adapter serves only `v1beta1` and only the `v1beta1` APIService
   exists. Check that HPA requests use the `v1beta1` path and that HPAs with
   an external metric keep `ScalingActive=True`.
2. Update the adapter to serve both versions and create the
   `v1.external.metrics.k8s.io` APIService with the same `versionPriority` as
   the `v1beta1` one. Check that both APIServices report `Available=True` and
   that HPA requests move to the `v1` path.
3. Downgrade: give `v1beta1` the higher `versionPriority` and check that HPA
   requests move back to the `v1beta1` path. Then delete the `v1` APIService,
   roll back the adapter to serve only `v1beta1`, and roll back
   kube-controller-manager and then kube-apiserver. Check that HPA requests
   keep the `v1beta1` path and that HPAs keep `ScalingActive=True`.
4. Upgrade again: repeat steps 1 and 2 and their checks.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No. This rollout adds `v1`, and `v1beta1` stays (see [Non-Goals](#non-goals)).

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

Adapters built on `custom-metrics-apiserver` count the requests they serve in
their own `apiserver_request_total`, with the `group` and `version` of each
request. HPAs that have an `External` metric source use this API. They read
through `v1` when the `v1.external.metrics.k8s.io` APIService exists and
discovery prefers `v1` (see [Version Skew Strategy](#version-skew-strategy)).

###### How can someone using this feature know that it is working for their instance?

- [X] API .status
  - Condition name: `Available` on the `v1.external.metrics.k8s.io` APIService:
  ```
  kubectl get apiservice v1.external.metrics.k8s.io
  ```
- [X] Other
  - Details: the registered versions can be listed, and a metric can be read
    through `v1` directly. Use the namespace and the URL-encoded selector of
    the HPA. KEDA returns an error for a read without the selector.
  ```
  kubectl get --raw /apis/external.metrics.k8s.io/ | jq .
  kubectl get --raw "/apis/external.metrics.k8s.io/v1/namespaces/<namespace>/<metric>?labelSelector=<selector>"
  ```

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

The `v1.external.metrics.k8s.io` APIService stays `Available`
(`aggregator_unavailable_apiservice{name="v1.external.metrics.k8s.io"}` is 0),
except while the adapter is upgraded. Request success, latency and data
freshness depend on the adapter and its metrics backend, and are out of scope
for this KEP, which defines the API.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [X] Metrics
  - Metric names:
    - `aggregator_unavailable_apiservice{name="v1.external.metrics.k8s.io"}`
      (gauge) and `aggregator_unavailable_apiservice_total{name="v1.external.metrics.k8s.io"}`
      (counter): availability of the APIService as seen by the aggregation
      layer.
    - `apiserver_request_terminations_total{component="aggregator",group="external.metrics.k8s.io"}`:
      requests that the aggregation proxy ended before sending them to the
      adapter, for example while the APIService is unavailable. Errors on the
      connection to the adapter also return 503, but are not counted here.
      When discovery lists every version as stale, the HPA controller sends
      no metric request, so this counter does not change.
    - `horizontal_pod_autoscaler_controller_metric_computation_total{metric_type="External"}`:
      external metric computations of the HPA controller, by error.
  - Components exposing the metrics: kube-apiserver and kube-controller-manager.

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

Yes. Serving `external.metrics.k8s.io` requires an adapter running in the
cluster, for example [KEDA](https://keda.sh) or
[Prometheus Adapter](https://github.com/kubernetes-sigs/prometheus-adapter),
that registers and backs the APIService. Currently, `controller-manager` relies
on this API, and in order to establish an overall workflow, needs the
aggregation layer to route the requests accordingly.

### Scalability

###### Will enabling / using this feature result in any new API calls?

Yes. To select the version, the HPA controller reads the API group list with
`ServerGroups()`, as it already does for custom metrics. Each query sends
`GET /api` and, if that succeeds, `GET /apis`. While a version is selected,
there is at most one query per HPA sync period (15 seconds by default). If
discovery fails or lists no supported version, nothing is cached, and each
external metric read runs a new query, so the controller sends up to two
discovery requests per external metric in each sync period.

###### Will enabling / using this feature result in introducing new API types?

Yes, `external.metrics.k8s.io/v1`.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Yes, while the version cache is empty. The first external metric read after
the cache is cleared waits for the discovery query, and other external
metric reads wait until that query ends. If it fails, each of them runs its
own query.
`horizontal_pod_autoscaler_controller_metric_computation_duration_seconds`
includes this time. A read with a cached version sends only the metric
request, as today. The custom metrics client already works this way. The
added time has not been measured.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Not in steady state. While no version can be selected, for example when the
adapter is not reachable, the discovery requests described above add load on
kube-apiserver. The custom metrics client already behaves this way.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

HPA reads external metrics through kube-apiserver, which proxies the requests
to the adapter, and it changes replica counts through the `scale` subresource
of the target. While kube-apiserver is unavailable, existing pods keep
running, but HPAs get no new metric values and do not change replica counts.
While etcd is unavailable, HPAs cannot change replica counts.

###### What are other known failure modes?

- kube-apiserver cannot reach the adapter, for example because
  authentication or the network between them is broken. The APIService
  reports `Available=False`, `aggregator_unavailable_apiservice` is 1, and
  external metric reads fail. An HPA reports `ScalingActive=False` when all of
  its metrics fail, or when some fail and the others would scale it down. The
  reason comes from the first metric that fails, and is
  `FailedGetExternalMetric` for an external metric.
- The adapter cannot read its metrics backend. The APIService stays
  `Available`, but metric reads return errors. This part is specific to each
  adapter.
- The `v1` APIService exists, but the adapter does not serve `v1`, because
  the APIService was created too early or `v1` was removed from the adapter
  first. If the adapter answers `/apis/external.metrics.k8s.io/v1` with an
  error, the `v1` APIService has `Available=False` with reason
  `FailedDiscoveryCheck`. If the adapter answers that path but its `v1`
  metric route is broken, the APIService stays `Available`, and only metric
  reads through `v1` show the problem. Aggregated discovery can still list
  `v1` as current with no resources (see
  [Risks and Mitigations](#risks-and-mitigations)).
  If `v1` comes first, the controller keeps selecting it, its external metric
  reads fail, and HPAs report the condition above. Delete the `v1` APIService
  or update the adapter to serve `v1`. The integration test in the Test Plan
  covers both discovery results.

###### What steps should be taken if SLOs are not being met to determine the problem?

Inspect the condition of each registered APIService and the group and version
discovery responses. Read the metric with the HPA's namespace and selector
through each registered version, and check the `apiVersion`, the values and
the timestamps in the response. HPA status does not show the metric timestamp
or the API version, so compare only the values. For an `AverageValue` target,
HPA status shows the total divided by the replica count in the scale status,
rounded up in milli-units, for example 45 for a total of 90 on two replicas.

## Implementation History

- v1.10: `external.metrics.k8s.io/v1beta1` added in [kubernetes/kubernetes#60079](https://github.com/kubernetes/kubernetes/pull/60079).
- 2025-05-02: Initial KEP draft in [#5268](https://github.com/kubernetes/enhancements/pull/5268).
- v1.39: KEP updated for the stable graduation.

## Drawbacks

External metric reads of the HPA controller start to depend on discovery. A
read after each cache clear waits for a discovery query, and a failed query
fails the read. To serve `v1`, the adapter, its image and its APIService
manifests have to be updated in the right order.

## Alternatives

Always use `v1` when the adapter serves it, and use `v1beta1` otherwise. This
ignores a `versionPriority` that an operator set on purpose, and it differs
from how the custom metrics client and the resource metrics client proposed
in kubernetes/kubernetes#141366 select a version.

Fix kubernetes/kubernetes#102056 before GA. Both fixes also change how
the HPA controller and the adapters handle a selector. This KEP only promotes
the API as it is.
