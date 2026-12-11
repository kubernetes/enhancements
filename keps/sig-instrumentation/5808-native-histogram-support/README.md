# KEP-5808: Native Histogram Support for Kubernetes Metrics

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1: Platform Engineer Optimizing Monitoring Costs](#story-1-platform-engineer-optimizing-monitoring-costs)
    - [Story 2: SRE Detecting Performance Regressions](#story-2-sre-detecting-performance-regressions)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Dual Exposition Strategy](#dual-exposition-strategy)
  - [Implementation Phases](#implementation-phases)
  - [Native Histogram Options](#native-histogram-options)
  - [Prometheus Version Compatibility](#prometheus-version-compatibility)
    - [Special Concern: Prometheus 2.x Users](#special-concern-prometheus-2x-users)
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
  - [Increase Classic Histogram Bucket Count](#increase-classic-histogram-bucket-count)
- [Infrastructure Needed (Optional)](#infrastructure-needed-optional)
- [References](#references)
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [x] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements] (not the initial KEP PR)
- [x] (R) KEP approvers have approved the KEP status as `implementable`
- [x] (R) Design details are appropriately documented
- [x] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input (including test refactors)
  - [ ] e2e Tests for all Beta API Operations (endpoints)
  - [ ] (R) Ensure GA e2e tests meet requirements for [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) 
  - [ ] (R) Minimum Two Week Window for GA e2e tests to prove flake free
- [x] (R) Graduation criteria is in place
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md) 
- [x] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [x] "Implementation History" section is up-to-date for milestone
- [x] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [x] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

<!--
**Note:** This checklist is iterative and should be reviewed and updated every time this enhancement is being considered for a milestone.
-->

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website


## Summary

This KEP proposes adding support for [Prometheus Native Histograms](https://prometheus.io/docs/specs/native_histograms/) to Kubernetes component metrics. Starting with Prometheus v3.8.0, native histograms are supported as a stable feature. Native histograms use exponential bucket boundaries instead of fixed boundaries, providing significant storage efficiency (~10x reduction in time series count per histogram), improved query performance, and finer-grained visibility into distributions while maintaining full backward compatibility with existing monitoring infrastructure through a dual exposition strategy.

The implementation introduces a feature gate (`NativeHistograms`) to provide safe rollout and rollback capabilities. When enabled, Kubernetes components will expose histogram metrics in both classic and native formats simultaneously (when requesting a format that supports Native Histograms, such as PrometheusProto), ensuring existing dashboards and alerts continue to function while users can migrate to native histograms at their own pace. Rollback is handled primarily through Prometheus-side configuration (for Prometheus 3.8+ users) or via the K8s feature gate (v1.38 and earlier; the feature gate is locked to `true` from v1.39).

## Motivation

Kubernetes exposes hundreds of histogram metrics across its control plane components. These metrics are essential for monitoring cluster health, debugging performance issues, and ensuring service level objectives are met. However, classic Prometheus histograms have inherent limitations:

1. **Storage overhead**: Each classic histogram creates multiple time series (one per bucket plus `_count` and `_sum`), leading to high storage costs at scale
2. **Fixed bucket boundaries**: Predefined buckets may not align well with actual data distributions, causing accuracy issues and rendering bucket boundaries useless. For example, if a histogram uses default buckets like `[0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10]` seconds, a request completing in 1µs (0.000001s) falls into the same `le="0.005"` bucket as a request completing in 4ms—a 4000x difference in latency becomes indistinguishable. Similarly, all requests between 1s and 2.5s are grouped together, hiding important performance variations

Prometheus Native Histograms, introduced in Prometheus 2.40, address these limitations using exponential bucket boundaries with automatic adjustment. Kubernetes should support this modern, more efficient histogram format.

### Goals

1. Enable Kubernetes components to expose metrics in Prometheus Native Histogram format
2. Maintain full backward compatibility with existing monitoring infrastructure
3. Provide a safe, gradual rollout path with extended testing periods

### Non-Goals

1. Remove classic histogram exposition format
2. Remove existing histogram metrics

## Proposal

Add native histogram support to the `component-base/metrics` package with:

1. **Feature Gate**: A new `NativeHistograms` feature gate controlling whether K8s components expose metrics with native histogram format
2. **Global Defaults**: Use sensible global defaults for native histogram configuration
3. **Dual Exposition**: When enabled, expose both classic and native histogram formats

The control model is intentionally simple:
- K8s-side: Feature gate controls whether native histograms are exposed (v1.38 and earlier; locked to `true` from v1.39)
- Prometheus-side: Per-job `scrape_native_histograms` ([ref](https://prometheus.io/docs/specs/native_histograms/#scrape-configuration)) controls what Prometheus ingests (Prometheus 3.8+)

### User Stories

#### Story 1: Platform Engineer Optimizing Monitoring Costs

As a platform engineer managing a large Kubernetes fleet, I want to reduce the storage costs of my Prometheus infrastructure. With native histograms, I can achieve ~10x reduction in time series count for histogram metrics, significantly reducing storage and improving query performance.

#### Story 2: SRE Detecting Performance Regressions

As an SRE responsible for cluster reliability, I need to detect performance regressions accurately. With classic histograms, a latency regression from 1ms to 50ms might go unnoticed because both values fall into the same `le="0.1"` bucket. Native histograms' exponential buckets provide much finer resolution, enabling me to reliably detect even small performance regressions and set precise SLO thresholds.

### Notes/Constraints/Caveats

1. **External Dependency**: Native histogram support in Kubernetes depends on Prometheus server scrape settings. Users must configure the following in their Prometheus scrape config during transition to receive both formats
   1. `scrape_native_histograms: true`
   2. `always_scrape_classic_histograms: true`


### Risks and Mitigations
**Note:** Using native histograms is opt-in from users perspective: Prometheus only collects them if `scrape_native_histograms: true` is set in the scrape config. Enabling the Kubernetes feature gate by default will only affect users who have already opted in (i.e., configured `scrape_native_histograms: true`). Those using classic histograms will see no change until they update their Prometheus configuration.

1. **Silent Dashboard/Alert Failures on Upgrade**: When upgrading to a Kubernetes version where `NativeHistograms` feature gate becomes default ON, users with `scrape_native_histograms: true` in Prometheus who forget to also set `always_scrape_classic_histograms: true` can experience silent failures:
   - Classic `_bucket`, `_count`, `_sum` metrics will no longer be ingested
   - Existing dashboards using `histogram_quantile(..._bucket...)` queries will show no data or stale data
   - Alerts based on classic histogram queries will stop firing


The dashboard breakage risk depends on a combination of Prometheus settings:

| `scrape_native_histograms` | `always_scrape_classic_histograms` | Result                                                           |
| -------------------------- | ---------------------------------- | ---------------------------------------------------------------- |
| `false` (default)          | N/A                                | **SAFE**: Classic only                                           |
| `true`                     | `true`                             | **SAFE**: Both formats (recommended during migration)            |
| `true`                     | `false` (default)                  | **RISK**: Native only (safe only after full dashboard migration) |

**Migration workflow:**

The `always_scrape_classic_histograms` setting addresses a chicken-and-egg problem: users cannot migrate dashboards to native histogram queries without first enabling native histogram ingestion, but enabling ingestion without classic format would break existing dashboards.

Recommended approach:
1. **Enable both formats**: Set `scrape_native_histograms: true` AND `always_scrape_classic_histograms: true`
2. **Migrate dashboards/alerts**: Update queries from classic (`histogram_quantile(..._bucket...)`) to native histogram functions
3. **Verify in staging**: Ensure all dashboards and alerts work with native histogram queries
4. **Disable classic scraping**: Once migration is complete and verified, set `always_scrape_classic_histograms: false` to reduce storage overhead

**Mitigation:**
   - Verify Prometheus version (3.8+ recommended for per-job control)
   - Set `always_scrape_classic_histograms: true` for all K8s scrape jobs during migration
   - Test dashboard queries in staging before production upgrade
   - Docs and release notes must clearly state that users enabling `scrape_native_histograms` should **also** set `always_scrape_classic_histograms: true` until dashboard migration is complete

## Design Details

Kubernetes metrics use the `component-base/metrics` package which wraps `prometheus/client_golang`. Currently:

- `HistogramOpts` only supports classic `Buckets []float64`
- No configuration path for native histogram options
- Hundreds of histogram metrics across control plane components

### Dual Exposition Strategy

When native histograms are enabled, Kubernetes will expose **BOTH** formats. The format returned depends on the client's `Accept` header:

**Text format** (`text/plain`, OpenMetrics1.0):
- Remains backward compatible; contains only classic histogram buckets
```
# Classic histogram buckets (always present)
apiserver_request_duration_seconds_bucket{le="0.005"} 1000
apiserver_request_duration_seconds_bucket{le="0.01"} 2000
...
apiserver_request_duration_seconds_bucket{le="+Inf"} 10000
apiserver_request_duration_seconds_count 10000
apiserver_request_duration_seconds_sum 450.5
```

**Protobuf format** (`application/vnd.google.protobuf`):
- Contains both classic buckets AND native histogram data
- Native histograms use the [Prometheus protobuf schema](https://github.com/prometheus/prometheus/blob/main/prompb/io/prometheus/client/metrics.proto) with `Histogram` message containing exponential bucket spans
- Binary format, not human-readable

Prometheus negotiates the format via content negotiation. When `scrape_native_histograms: true`, Prometheus requests protobuf format to receive native histogram data.

This ensures:
- Existing dashboards continue to work
- Users can migrate queries at their own pace
- Prometheus stores whichever format it's configured for

### Implementation Phases

We will use sensible global defaults for all native histograms without exposing configuration options to developers. This keeps the implementation simple while we gather feedback. The `HistogramOpts` struct in `component-base/metrics` remains unchanged - no new fields have been added. The decision to keep the options fixed is recorded in [Native Histogram Options](#native-histogram-options).

We will update the conversion function to pass native histogram options to the underlying Prometheus library when the feature gate is enabled. The function runs once, when a histogram is created, and reads a process-wide setting that each component applies with `ApplyFeatureGates()` after it parses its feature gates:

```go
func (o *HistogramOpts) toPromHistogramOpts() prometheus.HistogramOpts {
    opts := prometheus.HistogramOpts{
        Namespace:   o.Namespace,
        Subsystem:   o.Subsystem,
        Name:        o.Name,
        Help:        o.Help,
        ConstLabels: o.ConstLabels,
        Buckets:     o.Buckets,  // Always keep classic buckets
    }
    
    if internalmetrics.NativeHistogramsEnabled() {
        // Use fixed global defaults
        opts.NativeHistogramBucketFactor = 1.1   // Default bucket growth factor
        opts.NativeHistogramMaxBucketNumber = 160 // Default max buckets (based on OTel SDK recommendation: https://opentelemetry.io/docs/specs/otel/metrics/sdk/#base2-exponential-bucket-histogram-aggregation)
        if len(opts.Buckets) == 0 {
            opts.Buckets = prometheus.DefBuckets // Keep the default classic buckets
        }
    }
    
    return opts
}
```

### Native Histogram Options

All histograms use the same fixed native histogram options. Kubernetes does not expose command-line flags, component configuration fields, or `HistogramOpts` fields to change them. This was reviewed before GA with the following result:

- **The bucket factor (`1.1`) and the maximum bucket number (`160`) stay fixed.** A factor of `1.1` selects native histogram schema 3, where each bucket is about 9% wider than the previous one. At that schema, 160 buckets cover a ratio of about 10^6 between the largest and the smallest value observed by a single series, for example 1ms to 15m. `client_golang` only allocates buckets that receive observations, so a series with a narrow range of values stays well below the limit. If a series exceeds 160 buckets, `client_golang` reduces the resolution of that series by doubling the bucket width instead of dropping observations. Operators who need a lower limit or a coarser resolution can set `native_histogram_bucket_limit` and `native_histogram_min_bucket_factor` in the Prometheus scrape configuration, which does not require restarting Kubernetes components.
- **`NativeHistogramMinResetDuration` stays unset.** When this option is set, `client_golang` resets the whole histogram once the bucket limit is exceeded and the duration has passed. Both formats share the same counters, so the reset also clears the classic buckets, `_count`, and `_sum`. That would introduce periodic counter resets into classic histogram series, including `STABLE` metrics, for users who have not migrated to native histograms. The trade-off is that a series that exceeds the bucket limit keeps its reduced resolution until the component restarts. This can only be revisited if classic exposition becomes optional, which is a non-goal of this KEP and would need a separate proposal. See [kubernetes/kubernetes#142377](https://github.com/kubernetes/kubernetes/issues/142377) for the discussion.

### Prometheus Version Compatibility

Native histogram support and configuration varies significantly across Prometheus versions:

**Prometheus < 2.40:**
- Cannot ingest native histograms at all
- K8s exposing native histograms has no effect—Prometheus ignores them
- Classic `_bucket`, `_count`, `_sum` metrics continue to work
- **Action needed:** None, but no benefit from native histograms

**Prometheus 2.40 - 2.x:**
```bash
# Enable native histogram support globally
prometheus --enable-feature=native-histograms

# This is all-or-nothing: ALL scrape jobs will attempt to ingest native histograms
# No per-job control available
```
- Higher risk: Cannot selectively enable for K8s while keeping classic for other targets
- From Prometheus 2.45, per-job `scrape_classic_histograms: true` keeps the classic format alongside the native format for selected jobs
- If enabled, dashboards for ALL targets using classic histogram queries may break

**Prometheus 3.0 - 3.7:**
```yaml
# Native histogram ingestion is still enabled globally
# prometheus --enable-feature=native-histograms

# Per-job configuration to keep classic histograms
scrape_configs:
  - job_name: 'kubernetes-apiservers'
    always_scrape_classic_histograms: true  # Keep classic during transition
```
- The Prometheus feature flag (`--enable-feature=native-histograms`) enables native histogram ingestion for all jobs. The per-job `scrape_native_histograms` setting does not exist before Prometheus 3.8
- Per-job `always_scrape_classic_histograms` (renamed from `scrape_classic_histograms` in Prometheus 3.0) keeps the classic format alongside the native format for selected jobs

**Prometheus 3.8:**
```yaml
# Per-job configuration (required for fine-grained control)
scrape_configs:
  - job_name: 'kubernetes-apiservers'
    scrape_native_histograms: true
    always_scrape_classic_histograms: true

# Feature flag now ONLY changes the global default value of scrape_native_histograms to true FOR ALL JOBS
# Individual jobs can still override with explicit scrape_native_histograms: false
# prometheus --enable-feature=native-histograms  # Changes default for all jobs, explicit per-job config preferred
```
- Prometheus feature flag (`--enable-feature=native-histograms`) only remaining effect: sets `scrape_native_histograms: true` as default for all jobs
- Per-job settings override the default
- Transition period: migrate from flag to explicit per-job config

**Prometheus 3.9+:**
```yaml
# Per-job configuration (only method)
scrape_configs:
  - job_name: 'kubernetes-apiservers'
    scrape_native_histograms: true
    always_scrape_classic_histograms: true
```
- Prometheus feature flag (`--enable-feature=native-histograms`) fully deprecated and removed
- Must use per-job `scrape_native_histograms` and `always_scrape_classic_histograms`
- Default for both settings is `false`

#### Special Concern: Prometheus 2.x Users

Prometheus 2.x users with `--enable-feature=native-histograms` enabled are in a **difficult position**:

**Scenario:**
- User has `prometheus --enable-feature=native-histograms` enabled for other workloads that benefit from native histograms
- K8s starts exposing native histograms when the feature gate is enabled

**Problem:**
- Prometheus 2.x global flag means ALL scrape jobs (including K8s) now ingest native format only
- Other workloads that were prepared for this change continue working
- But K8s dashboards that weren't updated for native histograms suddenly break
- Before Prometheus 2.45, no way to selectively keep classic format just for K8s while maintaining native for other apps

**Mitigation options:**

1. **Turn off Prometheus feature flag**
   - Loses native histograms for ALL workloads (not just K8s)

2. **Disable K8s feature gate:** `--feature-gates=NativeHistograms=false`
   - Requires K8s component restarts (may be slow/disruptive)
   - For managed K8s, may not be possible
   - Not available from v1.39, where the feature gate is locked to `true`

3. **Keep classic histograms for the K8s scrape jobs (Prometheus 2.45+)**
   - Set `scrape_classic_histograms: true` on the K8s scrape jobs to ingest the classic format alongside the native format
   - Does not require changes to K8s components or to other scrape jobs

4. **Upgrade to Prometheus 3.8+**
   - Major version upgrade, may not be quick/easy
   - Then can use per-job `scrape_native_histograms: false` to keep K8s on classic only
   - OR use `always_scrape_classic_histograms: true` to get both native and classic formats

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

Existing histogram metric tests have been extended to verify dual exposition behavior when the feature gate is enabled.

##### Unit tests

- Test coverage before Beta graduation
  - `k8s.io/component-base/metrics`: 2026-06-10 - 73.6%
  - `k8s.io/component-base/metrics/features`: 2026-06-10 - 0.0% (contains only feature gate definitions; exercised by other packages' tests)
  - `k8s.io/component-base/metrics/internal`: 2026-06-10 - 0.0% (holds internal enabling state; tested via the main metrics package tests)
- Tests added or extended during Beta
  - `k8s.io/component-base/metrics`: `TestToPromHistogramOptsWithNativeHistograms` and `TestNativeHistogramMetricCollection` were extended with cases for histograms that rely on the default classic buckets ([kubernetes/kubernetes#144105](https://github.com/kubernetes/kubernetes/pull/144105))
  - `k8s.io/cloud-provider/app`: `TestNativeHistogramsFeatureGateApplied` verifies that cloud-controller-manager applies the feature gate before it creates histograms

##### Integration tests


- TestAPIServerNativeHistogramMetrics: [integration master](https://testgrid.k8s.io/sig-release-master-blocking?include-filter-by-regex=NativeHistogram#integration-master), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=NativeHistograms)
- TestSchedulerNativeHistogramMetrics: [integration master](https://testgrid.k8s.io/sig-release-master-blocking?include-filter-by-regex=NativeHistogram#integration-master), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=NativeHistograms)
- TestControllerManagerNativeHistogramMetrics: [integration master](https://testgrid.k8s.io/sig-release-master-blocking?include-filter-by-regex=NativeHistogram#integration-master), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=NativeHistograms)

The integration tests above each check one histogram that the component creates late in startup. Before GA, they will also assert that a histogram created early in startup and shared between components, such as `rest_client_request_duration_seconds` or `workqueue_work_duration_seconds`, is exposed in native format by kube-apiserver, kube-controller-manager, and kube-scheduler.

##### e2e tests

- [\[sig-instrumentation\] NativeHistograms should export both classic and native histograms (in protobuf format) from apiserver /metrics](https://github.com/kubernetes/kubernetes/pull/139529): [SIG Instrumentation](https://testgrid.k8s.io/sig-instrumentation#gce&include-filter-by-regex=NativeHistograms), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=NativeHistograms)

### Graduation Criteria

#### Alpha

- Feature implemented behind `NativeHistograms` feature flag
- Initial unit tests completed and enabled
- Basic documentation available

#### Beta

- Gather feedback from early adopters
- Comprehensive integration tests in place
- E2E tests covering upgrade/downgrade scenarios
- Documentation updated with:
  - Migration guide
  - Troubleshooting procedures
  - Prometheus configuration examples
  - Clear Prometheus 2.x limitations
- Performance benchmarks completed showing no regression (Migrate select performance tests to use native histograms for early feedback)
- Refactor histograms created in `init()` functions to use lazy initialization (e.g., `sync.Once` with getter functions) so native histogram options are properly applied after feature gates are parsed

#### GA

- The feature has been in Beta for two releases (v1.37 and v1.38)
- Decide whether to make native histogram options configurable. Decision: the options stay fixed, see [Native Histogram Options](#native-histogram-options)
- cloud-controller-manager honors the `NativeHistograms` feature gate ([kubernetes/kubernetes#142908](https://github.com/kubernetes/kubernetes/pull/142908), v1.38)
- Issues reported during Beta:
  - Resolved: histograms that rely on the default classic buckets lost those buckets when the feature gate was enabled. Fixed in v1.38 and v1.37.3 ([kubernetes/kubernetes#144105](https://github.com/kubernetes/kubernetes/pull/144105)). The fix is not backported to v1.36, where the feature gate is off by default
  - Open, must be fixed before the feature gate is locked in v1.39: histograms that are created before the feature gate is applied stay classic-only in kube-apiserver ([kubernetes/kubernetes#142379](https://github.com/kubernetes/kubernetes/issues/142379)), kube-controller-manager ([kubernetes/kubernetes#143985](https://github.com/kubernetes/kubernetes/issues/143985)), and kube-scheduler ([kubernetes/kubernetes#143986](https://github.com/kubernetes/kubernetes/issues/143986))
  - Open, must be closed before the feature gate is locked in v1.39: document in `component-base/metrics` why `NativeHistogramMinResetDuration` stays unset ([kubernetes/kubernetes#142377](https://github.com/kubernetes/kubernetes/issues/142377))
- Community dashboards, alerts, and recording rules can use native histograms: `kubernetes-mixin` supports them as an opt-in ([kubernetes-sigs/kubernetes-mixin#1328](https://github.com/kubernetes-sigs/kubernetes-mixin/pull/1328))
- The `NativeHistograms` feature gate is locked to `true` in v1.39. The feature gate and its references are removed three releases later (v1.42), following the [feature gate lifecycle](https://git.k8s.io/community/contributors/devel/sig-architecture/feature-gates.md#ga-features)
- Conformance tests are not applicable: the feature adds no API endpoints, and metrics exposition is not covered by conformance

### Upgrade / Downgrade Strategy

**Upgrade:**
1. Kubernetes upgrade does not change monitoring behavior if feature gate is off
2. When feature gate is enabled:
   - Classic histogram format continues to be exposed
   - Native format is additionally exposed
3. From v1.39, the feature gate is locked to `true`. The components listed in `kep.yaml` always expose both formats, and the Prometheus scrape configuration controls whether native histograms are ingested

**Downgrade:**
When downgrading from a Kubernetes version with native histogram support to an older version:

1. Metrics automatically revert to classic histogram format only (`_bucket`, `_count`, `_sum`)
2. Prometheus behavior:
   - If `always_scrape_classic_histograms: true`: Prometheus continues to scrape classic histograms
   - If `always_scrape_classic_histograms: false`: Prometheus will NOT scrape histograms (data loss until config is updated)
3. Dashboard/Alert impact:
   - Classic histogram queries: work only if `always_scrape_classic_histograms: true`, otherwise break
   - Native histogram queries stop receiving new data and will break

**Enabling Native Histograms (Opt-in):**

```bash
# 1. Ensure Prometheus is ready (Prometheus 3.8+)
# prometheus.yml
scrape_configs:
  - job_name: 'kubernetes-apiservers'
    scrape_native_histograms: true           # Ingest native histograms
    always_scrape_classic_histograms: true   # CRITICAL: Keep classic during transition

# For older Prometheus (2.40-3.7), use global feature flag:
# --enable-feature=native-histograms

# 2. Enable feature gate in Kubernetes (only needed in v1.36, where the feature gate is off by default)
--feature-gates=NativeHistograms=true
```

### Version Skew Strategy

Native histogram support is independent per component. Each component's metrics are independent, no coordination required.
Some components may expose native histograms while others don't. Prometheus scrapes each target independently, so scraping keeps working.

During version skew, a metric name that several components share (for example `rest_client_request_duration_seconds`) can be native from newer components and classic-only from older ones. Native histogram queries then only cover the newer components. Keep `always_scrape_classic_histograms: true` and classic histogram queries for such metrics until all components expose native histograms. See the failure mode in [Troubleshooting](#troubleshooting).

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `NativeHistograms`
  - Components depending on the feature gate: kube-apiserver, kube-controller-manager, kube-scheduler, kubelet, kube-proxy, cloud-controller-manager
- [x] Other
  - Describe the mechanism: Prometheus 3.8+ per-job `scrape_native_histograms: false` stops ingestion without K8s changes
  - Will enabling / disabling the feature require downtime of the control plane? For feature gate changes (v1.38 and earlier), yes (component restart required). For Prometheus config changes, no.
  - Will enabling / disabling the feature require downtime or reprovisioning of a node? No

###### Does enabling the feature change any default behavior?

When enabled, the metrics endpoint will expose an additional native histogram encoding alongside the existing classic histogram format. The classic format (`_bucket`, `_count`, `_sum`) remains unchanged and always present.

Users with Prometheus configured to prefer native histograms will see the data stored in native format. Users without native histogram support enabled in Prometheus see no change.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Disabling can be done via:
1. Prometheus config: `scrape_native_histograms: false` per job (fastest, Prometheus 3.8+ only, no K8s restart)
2. Feature gate: `--feature-gates=NativeHistograms=false` (requires component restart)

From v1.39, the feature gate is locked to `true`, so option 2 is only available in v1.36 through v1.38, or on control plane components that run with an emulation version of v1.38 or earlier. Option 1 remains sufficient for Prometheus 3.8+, because classic histograms are always exposed: a scrape job that has native histogram scraping disabled ingests the same classic series as before this feature existed. Prometheus 2.x and 3.0 through 3.7 have no `scrape_native_histograms` setting, and `--enable-feature=native-histograms` applies to all scrape jobs. From v1.39, these users can keep classic histograms on the Kubernetes scrape jobs (`scrape_classic_histograms: true` in Prometheus 2.45+, renamed to `always_scrape_classic_histograms` in 3.0), give the Kubernetes scrape jobs a `scrape_protocols` list without `PrometheusProto` so that they ingest classic histograms only (Prometheus 2.49+), turn off the global flag, or upgrade to Prometheus 3.8+.

When K8s feature is disabled, only classic histogram format is exposed. When Prometheus stops ingesting native histograms, it resumes scraping classic format on next scrape interval. No data loss occurs; historical data in Prometheus remains queryable.

###### What happens if we reenable the feature if it was previously rolled back?

Native histogram exposition resumes. No special handling required. Prometheus will begin storing native histograms again if configured to do so.

###### Are there any tests for feature enablement/disablement?

Yes, unit tests verify:
- `toPromHistogramOpts()` returns correct configuration based on feature gate state
- Toggling feature gate changes histogram configuration appropriately
- Classic buckets are always present regardless of feature gate state

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

**Rollout failure scenarios:**
1. Prometheus too old to understand native histograms - Prometheus ignores native format, stores classic
2. Dashboard queries not updated - Dashboards continue to work with classic format
3. Memory pressure from additional histogram storage

**Impact on workloads:** None. This feature only affects metrics exposition, not workload behavior.

###### What specific metrics should inform a rollback?

- Prometheus scrape errors increasing for Kubernetes targets
- Significant increase in `process_resident_memory_bytes` for control plane components
- Increase in `/metrics` endpoint latency
- Dashboard queries failing 

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Because all metrics are stored strictly in memory, the upgrade/rollback path was verified at the API/Scrape layer by simulating the transition of the feature gate via [benchmarking](https://github.com/kubernetes/enhancements/issues/5808#issuecomment-4675197880). With the feature gate enabled, native histograms are exposed alongside classic histograms and ingested by Prometheus (if scrape settings are configured). With the feature gate disabled, only classic histograms are exposed, and Prometheus successfully falls back to classic scraping (or stops scraping native histograms without errors, continuing to scrape classic if `always_scrape_classic_histograms` is true).

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No. Classic histogram format is not deprecated.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

- Query `kubernetes_feature_enabled` metric with label `name=NativeHistograms` (value 1 = enabled)
- Scrape `/metrics` endpoint with protobuf format and verify native histogram encoding is present

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: Query the metrics endpoint with the `Accept: application/vnd.google.protobuf;proto=io.prometheus.client.MetricFamily;encoding=delimited` header and verify native histogram encoding is present for histogram metrics. Note: Native histograms are only supported in protobuf exposition format, not in text-based formats.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

- Metrics endpoint latency should not increase significantly when native histograms are enabled
- All existing classic histogram queries continue to function

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `process_resident_memory_bytes` (existing, monitor for unexpected increases)
  - Components exposing the metric: All control plane components

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No cluster services required. However, to utilize native histograms:

- **Prometheus 2.40+** (experimental) or **Prometheus 3.8+** (stable)
  - Usage description: Required to scrape and store native histogram format
  - Configuration:
    - Prometheus 2.40-2.x: `--enable-feature=native-histograms` (global)
    - Prometheus 3.0-3.7: `--enable-feature=native-histograms` (global)
    - Prometheus 3.8+: `scrape_native_histograms: true` per scrape job (recommended)

### Scalability

###### Will enabling / using this feature result in any new API calls?

No.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

The `/metrics` endpoint may take slightly longer to serialize when exposing both formats. [Benchmarks](https://github.com/kubernetes/enhancements/issues/5808#issuecomment-4627959515) show that under a high-cardinality load (~80,000 active series), serving both formats in Protobuf only increases the binary payload by 200 KB (+11.7%), representing a negligible, sub-millisecond serialization latency increase. For legacy text format scrapes, native histograms are skipped entirely, resulting in 0% serialization overhead.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

**Memory:** Small increase for native histogram bucket storage. Bounded by the fixed limit of 160 native buckets per series. [Heap profiling](https://github.com/kubernetes/enhancements/issues/5808#issuecomment-4627959515) shows a tiny overhead of ~142 bytes per active timeseries of memory allocated during observation operations (totaling +7.34 MB for 54,000 active timeseries). In a large production cluster with 500k active timeseries, this represents ~70 MB, which is <1% of typical APIServer memory.

**CPU:** Negligible increase for histogram operations. 

**Network:** Slight increase in `/metrics` response size when exposing both formats. According to [benchmarks](https://github.com/kubernetes/enhancements/issues/5808#issuecomment-4627959515) exposing native histograms in Protobuf format only adds 200 KB (+11.7%) to the binary payload compared to classic protobuf.

**Collector (Prometheus) Memory:** Under a live 80k active series load, ingesting both formats simultaneously only increased Prometheus heap memory usage by 13.38 MB (+9.9%) [benchmarks](https://github.com/kubernetes/enhancements/issues/5808#issuecomment-4627959515)

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No. This feature only affects in-memory histogram representation and metrics endpoint output.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

No impact. Metrics exposition is independent of API server and etcd availability (except for the API server's own metrics).

###### What are other known failure modes?

- **Failure mode: Prometheus too old**
  - Detection: Prometheus logs errors about unknown metric format
  - Mitigations: Upgrade Prometheus to 2.40+ or disable native histograms
  - Diagnostics: Check Prometheus version; verify `--enable-feature=native-histograms` is set

- **Failure mode: Memory pressure from histogram storage**
  - Detection: `process_resident_memory_bytes` increasing; OOMKilled events
  - Mitigations: Disable native histogram ingestion in Prometheus; disable K8s feature gate (v1.38 and earlier)
  - Diagnostics: Compare memory usage before/after enabling feature

- **Failure mode: A histogram is native from one component and classic from another**
  - Cause: Either the components run different versions (see [Version Skew Strategy](#version-skew-strategy)), or a component creates the histogram before it applies the feature gate ([kubernetes/kubernetes#142379](https://github.com/kubernetes/kubernetes/issues/142379), [kubernetes/kubernetes#143985](https://github.com/kubernetes/kubernetes/issues/143985), and [kubernetes/kubernetes#143986](https://github.com/kubernetes/kubernetes/issues/143986))
  - Detection: A query over the native histogram, such as `sum(rate(workqueue_work_duration_seconds[10m]))`, returns data for some components only, while the classic `_bucket` series of the same metric still exist for the other components
  - Mitigations: Keep `always_scrape_classic_histograms: true` and use classic histogram queries for the affected metrics. No release contains the fix for the three issues above as of v1.38. The fix is required for v1.39, see [Graduation Criteria](#graduation-criteria)
  - Diagnostics: Scrape the component's `/metrics` endpoint with the `Accept: application/vnd.google.protobuf;proto=io.prometheus.client.MetricFamily;encoding=delimited` header and check whether the metric carries native histogram data

- **Failure mode: Classic buckets missing for histograms that use the default buckets (v1.37.0 through v1.37.2, and v1.36 when the feature gate is enabled)**
  - Detection: The classic histogram only exposes the `le="+Inf"` bucket, for example `prober_probe_duration_seconds_bucket` on the kubelet
  - Mitigations: Upgrade to v1.37.3 or later. The fix is not backported to v1.36, where the mitigation is to disable the feature gate on the affected component
  - Diagnostics: Scrape the metrics endpoint that serves the metric in text format and check its `le` label values

###### What steps should be taken if SLOs are not being met to determine the problem?

1. Check if native histograms are enabled
2. Compare memory usage with baseline
3. Check `/metrics` endpoint latency
4. If issues detected, disable via Prometheus config (`scrape_native_histograms: false`) or, in v1.38 and earlier, the K8s feature gate
5. File issue with memory/latency profiles

## Implementation History

- v1.36: Initial KEP created (Alpha)
- v1.36: Enabled native-histograms in [apiserver](https://github.com/kubernetes/kubernetes/pull/136763), [scheduler](https://github.com/kubernetes/kubernetes/pull/137466), [kubelet](https://github.com/kubernetes/kubernetes/pull/137780), [kube-controller-manager](https://github.com/kubernetes/kubernetes/pull/137779) and [kube-proxy](https://github.com/kubernetes/kubernetes/pull/137781)
- v1.37: Graduated to Beta, enabled by default
- v1.38: Enabled native-histograms in [cloud-controller-manager](https://github.com/kubernetes/kubernetes/pull/142908)
- v1.38: [Restored the default classic buckets](https://github.com/kubernetes/kubernetes/pull/144105) for histograms that do not set explicit buckets, also released in v1.37.3
- v1.39: Targeted for GA

## Drawbacks

1. **Increased complexity**: Two histogram formats to maintain and test
2. **External dependency**: Full benefit requires Prometheus upgrade by users
3. **Memory overhead**: Small additional memory for native histogram storage

## Alternatives

### Increase Classic Histogram Bucket Count

Instead of adopting native histograms, we could increase the number of buckets in classic histograms to achieve finer granularity.

**Cons**:
- Each additional bucket creates a new time series, significantly increasing cardinality
- This directly increases Prometheus storage costs, memory usage, and query latency
- The cardinality explosion from more classic buckets negates any observability benefits

## Infrastructure Needed (Optional)

None.

## References

- [Prometheus Configuration - scrape_native_histograms](https://prometheus.io/docs/prometheus/latest/configuration/configuration/#scrape_config)
- [prometheus/client_golang Native Histogram Support](https://github.com/prometheus/client_golang)
- [Prometheus Feature Flags](https://prometheus.io/docs/prometheus/latest/feature_flags/)
