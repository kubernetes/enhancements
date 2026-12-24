# KEP-6592: Deprecate kubelet cgroupDriver config and remove CRI fallback

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Timeline](#timeline)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Feature Gate](#feature-gate)
  - [KubeletConfiguration and CLI Flag](#kubeletconfiguration-and-cli-flag)
  - [Kubelet Defaulting, Validation, and Startup](#kubelet-defaulting-validation-and-startup)
  - [OS and Edge Cases](#os-and-edge-cases)
  - [Kubeadm](#kubeadm)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
    - [Deprecated](#deprecated)
    - [Disabled](#disabled)
    - [Removed](#removed)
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

Deprecate `KubeletConfiguration.cgroupDriver` (keeping the field in `v1beta1`),
remove kubelet's `--cgroup-driver` CLI flag, and remove the legacy CRI
`RuntimeConfig` fallback path. Controlled by a `Deprecated` feature gate,
`LegacyCgroupDriverFallback`, this KEP transitions kubelet and `kubeadm` through
`deprecated` (v1.39) → `disabled` (v1.42) → `removed` (v1.45 lock / v1.48 gate
removal).

[KEP-4033]: /keps/sig-node/4033-group-driver-detection-over-cri

## Motivation

[KEP-4033] graduated to GA in v1.34, making CRI `RuntimeConfig` the source of
truth for the cgroup driver. Containerd 1.x is no longer maintained (1.7 reached
EOL in September 2026), and all supported runtimes (containerd 2.x, CRI-O 1.28+)
implement `RuntimeConfig`. The legacy fallback to
`KubeletConfiguration.cgroupDriver` and `--cgroup-driver` is no longer needed
and should be deprecated and removed.

[kubernetes/kubernetes#144188]: https://github.com/kubernetes/kubernetes/issues/144188

### Goals

- Deprecate `KubeletConfiguration.cgroupDriver` in `v1beta1` and update
  `--cgroup-driver`'s deprecation warning to point to CRI `RuntimeConfig`.
- Emit warnings and `kubelet_cri_losing_support` when CRI fallback occurs.
- Gate enforcement behind `LegacyCgroupDriverFallback` across kubelet and
  `kubeadm`.
- Remove the already-locked `KubeletCgroupDriverFromCRI` feature gate.
- Remove `--cgroup-driver`, the CRI fallback path, `kubelet_cri_losing_support`,
  and `LegacyCgroupDriverFallback`.

### Non-Goals

- Removing `cgroupDriver` from `kubelet.config.k8s.io/v1beta1` (deferred to
  `v1`, [kubernetes/kubernetes#144188]).

## Proposal

Use a `Deprecated` feature gate (`LegacyCgroupDriverFallback`, anchored at `1.0`
with `Default: true`) to separate warnings, default enforcement, and removal.

### Timeline

| Release | Stage | `LegacyCgroupDriverFallback` | Kubelet | Kubeadm |
|---|---|---|---|---|
| **v1.39** | `deprecated` | `1.0: GA (true)`<br>`1.39: Deprecated (true)` | Remove locked `KubeletCgroupDriverFromCRI` gate; mark `cgroupDriver` deprecated; update `--cgroup-driver` warning; stop API defaulting & `s.CgroupDriver` mutation; warn & emit `kubelet_cri_losing_support{version="1.42.0"}` on CRI fallback; enforce when gate=`false`. | Honor explicit `LegacyCgroupDriverFallback: false` in `Default()`; keep `ContainerRuntimeVersion` warning. |
| **v1.42** | `disabled` | `Deprecated (false)` | Reject non-empty `cgroupDriver`/`--cgroup-driver` and fail on `Unimplemented` `RuntimeConfig` by default; set `kubelet_cri_losing_support` version to `1.45.0` when gate=`true`. | Stop defaulting `cgroupDriver`; clear stale values unless `LegacyCgroupDriverFallback: true`; preflight error for kubelet >= v1.42. |
| **v1.45** | `removed` | `Deprecated (false, LockToDefault: true)` | Remove `--cgroup-driver`, fallback path, and `kubelet_cri_losing_support`; unconditionally reject non-empty `cgroupDriver`. | Remove `LegacyCgroupDriverFallback` branch in `Default()`. |
| **v1.48** | `removed` | Gate deleted | Delete `LegacyCgroupDriverFallback`. | Unconditional `ContainerRuntimeVersion` preflight error. |

### Risks and Mitigations

- **Modern clusters still setting `cgroupDriver` fail in v1.42:** 1-year
  deprecation period (v1.39–v1.41) with docs/release notes and `--cgroup-driver`
  flag warnings, automatic `kubeadm upgrade` clearing, and
  `LegacyCgroupDriverFallback=true` rollback.
- **Runtimes without `RuntimeConfig` fail in v1.42:** `kubelet_cri_losing_support`,
  `kubeadm` preflight errors, actionable startup errors, and
  `LegacyCgroupDriverFallback=true` until v1.45.
- **CRI unavailable at kubelet startup:** Kubelet exits after retries;
  `LegacyCgroupDriverFallback=true` only handles `codes.Unimplemented`. Call out
  CRI startup ordering in release notes.
- **`/configz` shows empty `cgroupDriver` from v1.39:** Release-note directing
  consumers to `crictl info` or kubelet startup logs; switch node E2E to CRI.

## Design Details

### Feature Gate

In `pkg/features/kube_features.go`, remove the locked `KubeletCgroupDriverFromCRI`
gate (GA and locked in v1.34) in v1.39, and add `LegacyCgroupDriverFallback`:

```go
LegacyCgroupDriverFallback featuregate.Feature = "LegacyCgroupDriverFallback"
```

```go
LegacyCgroupDriverFallback: {
	{Version: version.MustParse("1.0"), Default: true, PreRelease: featuregate.GA},
	{Version: version.MustParse("1.39"), Default: true, PreRelease: featuregate.Deprecated},
	// v1.42: {Version: version.MustParse("1.42"), Default: false, PreRelease: featuregate.Deprecated},
	// v1.45: {Version: version.MustParse("1.45"), Default: false, LockToDefault: true, PreRelease: featuregate.Deprecated}, // remove in 1.48
},
```

### KubeletConfiguration and CLI Flag

- **`staging/src/k8s.io/kubelet/config/v1beta1/types.go` (and OpenAPI):** Mark
  `CgroupDriver` as `Deprecated:` in v1.39 (default `""`, `"cgroupfs"` only on
  fallback, rejected by default in v1.42 unless `LegacyCgroupDriverFallback=true`);
  update comments in v1.42 and v1.45. Keep the field in `v1beta1`.
- **`cmd/kubelet/app/options/options.go` (`AddKubeletConfigFlags`):** In v1.39,
  skip flags with non-empty `f.Deprecated` in the `defer` loop and set on
  `--cgroup-driver` (keeping `Hidden = false`):
  ```go
  if f := fs.Lookup("cgroup-driver"); f != nil {
      f.Deprecated = "The kubelet obtains the cgroup driver from the container runtime via CRI RuntimeConfig. Non-empty values will be rejected by default in v1.42 unless LegacyCgroupDriverFallback=true; this flag will be removed in v1.45."
  }
  ```
  Update the message in v1.42; remove `--cgroup-driver` in v1.45.

### Kubelet Defaulting, Validation, and Startup

1. **Defaulting (`pkg/kubelet/apis/config/v1beta1/defaults.go`):** Stop
   defaulting `obj.CgroupDriver` to `"cgroupfs"` in v1.39. This avoids
   feature-gate ordering hazards between `NewKubeletConfiguration()`,
   `SetDefaults_KubeletConfiguration`, and `kubeletConfigFlagPrecedence`, avoids
   exposing a misleading default in `/configz`, and lets drop-in configs clear
   `cgroupDriver: ""`.
2. **Validation (`pkg/kubelet/apis/config/validation/validation.go`):**
   ```go
   if !localFeatureGate.Enabled(features.LegacyCgroupDriverFallback) && kc.CgroupDriver != "" {
       allErrors = append(allErrors, fmt.Errorf("invalid configuration: cgroupDriver (--cgroup-driver) must be empty unless the LegacyCgroupDriverFallback feature gate is enabled"))
   }
   ```
3. **Startup (`cmd/kubelet/app/server.go`):**
   - Change `getCgroupDriverFromCRI` to return `(string, error)` without
     mutating `s.CgroupDriver`; pass the returned driver to
     `cm.NodeAllocatableRoot` and `cm.ContainerManagerConfig`; `break` the retry
     loop on `err == nil`.
   - With `LegacyCgroupDriverFallback=true`, when CRI fallback occurs
     (`codes.Unimplemented`), log the fallback deprecation warning, increment
     `kubelet_cri_losing_support` (`version="1.42.0"` in v1.39–v1.41;
     `"1.45.0"` in v1.42–v1.44), and return `s.CgroupDriver` (`"cgroupfs"` if
     empty). No startup warning is emitted when `RuntimeConfig` succeeds.
   - With `LegacyCgroupDriverFallback=false`, return an actionable error on
     `codes.Unimplemented` referencing runtime upgrade and
     `LegacyCgroupDriverFallback=true` (`KubeletConfiguration.featureGates` or
     `--feature-gates`).
   - In v1.45, remove the fallback branch and alpha metric `CRILosingSupport`.

### OS and Edge Cases

- **Non-Linux (`runtime.GOOS != "linux"`):** Skip `getCgroupDriverFromCRI` so
  Windows nodes do not fail on `Unimplemented` or missing Linux config. Keep
  `ValidateKubeletConfiguration` uniform across OSes.
- **Linux `linuxConfig == nil`:** Fall back (with warning, returning
  `s.CgroupDriver` or `"cgroupfs"`) when `LegacyCgroupDriverFallback=true`;
  return an error when `LegacyCgroupDriverFallback=false`.
- **`--cgroup-driver=""`:** Accepted in v1.42 (with `pflag` warning); rejected
  as unknown flag in v1.45.

### Kubeadm

Tracked in [kubernetes/kubeadm#3229]:

- **v1.39:** `kubeletConfig.Default()` (pure, no CRI access) skips defaulting
  and clears `cgroupDriver` when `LegacyCgroupDriverFallback: false` is
  explicitly set in `KubeletConfiguration.FeatureGates`. Keep
  `ContainerRuntimeVersionCheck` as a warning.
- **v1.42:** Stop defaulting `cgroupDriver: systemd`; clear non-empty
  `cgroupDriver` on `init`/`join`/`upgrade` unless
  `LegacyCgroupDriverFallback: true` is set in
  `KubeletConfiguration.FeatureGates` (not `kubeletExtraArgs`). Return a
  preflight error in `ContainerRuntimeVersionCheck` for kubelet >= v1.42 (and
  upgrades targeting v1.42+).
- **v1.45+:** Drop `LegacyCgroupDriverFallback` handling in `Default()`; make
  `ContainerRuntimeVersionCheck` unconditionally error once supported skewed
  kubelets drop fallback.

[kubernetes/kubeadm#3229]: https://github.com/kubernetes/kubeadm/issues/3229

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

- Remove hardcoded `--cgroup-driver` flags in GCE/CI configs prior to v1.42.
- Update `test/e2e_node` CRI lookup, `defaults_test.go`, `fuzzer.go`, and
  `KubeletConfiguration` scheme testdata in v1.39 for the empty default.

##### Unit tests

- `cmd/kubelet/app`: `getCgroupDriverFromCRI` across gate states, drivers,
  `Unimplemented`, `linuxConfig == nil`, `Unavailable`, unknown driver,
  non-mutation, single RPC on success, and `kubelet_cri_losing_support`.
- `pkg/kubelet/apis/config/{v1beta1,validation}`: empty default and gate-driven
  validation.
- `cmd/kubeadm/app/{componentconfigs,preflight}`: `Default()` and
  `ContainerRuntimeVersionCheck` across gate states, versions, and upgrades.

##### Integration tests

N/A (node-local between kubelet and CRI).

##### e2e tests

- Update `test/e2e_node` to read the cgroup driver from CRI `RuntimeConfig`.
- Cover `LegacyCgroupDriverFallback=true` and `false` in
  `test/e2e_node/cgroup_driver_from_cri_test.go`, plus `kubeadm` E2E tests.

### Graduation Criteria

#### Deprecated

- `KubeletCgroupDriverFromCRI` gate removed; `LegacyCgroupDriverFallback`
  (`Default: true`, `Deprecated`) added; `cgroupDriver` deprecated;
  `--cgroup-driver` warning updated.
- API defaulting and `s.CgroupDriver` mutation removed; CRI fallback warning,
  OS edge cases, and `kubelet_cri_losing_support{version="1.42.0"}` implemented.
- `kubeadm` `Default()` honors explicit `LegacyCgroupDriverFallback: false`.
- Stage 1 tests, docs, and release notes merged.

#### Disabled

- 3 releases since v1.39 with ecosystem blockers resolved.
- `LegacyCgroupDriverFallback` flipped to `Default: false`;
  `kubelet_cri_losing_support` label bumped to `1.45.0`.
- `kubeadm` defaulting, upgrade clearing, and preflight errors enabled.
- `ACTION REQUIRED` release note and docs published.

#### Removed

- 3 releases at `Default: false` with no unresolved rollback needs.
- v1.45: Lock gate; remove `--cgroup-driver`, fallback code,
  `kubelet_cri_losing_support`, and temporary `kubeadm` handling.
- v1.48: Delete `LegacyCgroupDriverFallback`.

### Upgrade / Downgrade Strategy

- **v1.39–v1.41:** Existing nodes keep starting; `/configz` omits defaulted
  `cgroupDriver`. Operators can opt into `LegacyCgroupDriverFallback=false`
  early.
- **v1.42–v1.44:** Use containerd 2.0+ / CRI-O 1.28+ and remove `cgroupDriver`
  (`kubeadm upgrade` auto-clears it). Rollback: set
  `LegacyCgroupDriverFallback: true` in `KubeletConfiguration.featureGates`
  (plus `--ignore-preflight-errors=ContainerRuntimeVersion` for `kubeadm`).
- **Downgrade (v1.42 → v1.41):** Safe; v1.41 supports empty `cgroupDriver` and
  recognizes `LegacyCgroupDriverFallback`.

### Version Skew Strategy

Node-local; no control-plane/node API skew impact. `kubeadm` checks the target
kubelet minor version in `ContainerRuntimeVersionCheck` to preserve `n-1` skew.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `LegacyCgroupDriverFallback`
  - Components depending on the feature gate: `kubelet`

###### Does enabling the feature change any default behavior?

`LegacyCgroupDriverFallback` gates legacy fallback/config acceptance: `Default: true`
in v1.39 (API defaulting and `/configz` mutation removed); `Default: false` in
v1.42 (non-empty `cgroupDriver` rejected and `Unimplemented` CRI fails startup).

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes during v1.39–v1.44 via `LegacyCgroupDriverFallback` + kubelet restart; no
after locking in v1.45.

###### What happens if we reenable the feature if it was previously rolled back?

Stateless; restarting kubelet with `LegacyCgroupDriverFallback=false` re-enforces
CRI detection and empty `cgroupDriver`.

###### Are there any tests for feature enablement/disablement?

Yes: unit tests in `cmd/kubelet/app` and `pkg/kubelet/apis/config/validation`,
and `test/e2e_node/cgroup_driver_from_cri_test.go`.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

In v1.42+, kubelet fails startup if `cgroupDriver` is set or CRI lacks
`RuntimeConfig`. Existing containers stay running, but the node goes `NotReady`
until fixed or mitigated with `LegacyCgroupDriverFallback=true`.

###### What specific metrics should inform a rollback?

`kubelet_cri_losing_support` and node `Ready` / kubelet startup failure alerts.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

To be verified before v1.42 via `kubeadm` upgrade tests and manual
`LegacyCgroupDriverFallback=true` rollback testing.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

Yes: `KubeletCgroupDriverFromCRI` gate (removed v1.39),
`KubeletConfiguration.cgroupDriver` (deprecated v1.39, kept in `v1beta1`),
`--cgroup-driver` (removed v1.45), CRI fallback and alpha
`kubelet_cri_losing_support` (removed v1.45).

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

`kubelet_cri_losing_support` (legacy CRI fallback), `/configz` (explicit
`cgroupDriver`), and `kubernetes_feature_enabled{name="LegacyCgroupDriverFallback"}`.

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: Kubelet logs `"Using cgroup driver setting received from the CRI runtime"`
    with no CRI fallback warning and no `kubelet_cri_losing_support` metric.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

N/A.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `kubelet_cri_losing_support`
  - Components exposing the metric: `kubelet`

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- **Container Runtime (CRI):** Queried once at kubelet startup via
  `RuntimeConfig` (containerd 2.0+, CRI-O 1.28+). Outage causes kubelet to exit
  after retries before node registration.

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

No.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

N/A (node-local).

###### What are other known failure modes?

- **Non-empty `cgroupDriver` rejected:** Remove `cgroupDriver` / `--cgroup-driver`,
  or set `LegacyCgroupDriverFallback=true` (`KubeletConfiguration.featureGates`
  for `kubeadm`) until v1.45.
- **CRI returns `codes.Unimplemented`:** Upgrade runtime (containerd 2.0+ /
  CRI-O 1.28+), or set `LegacyCgroupDriverFallback=true` with matching
  `cgroupDriver`.
- **CRI unavailable at startup:** Ensure the runtime is started and healthy
  before kubelet (`LegacyCgroupDriverFallback=true` does not bypass this).

###### What steps should be taken if SLOs are not being met to determine the problem?

N/A.

## Implementation History

- 2026-12-18: Initial draft KEP.

## Drawbacks

Retains the CRI fallback path through v1.44 and `LegacyCgroupDriverFallback`
through v1.47.

## Alternatives

- **Disable fallback and reject `cgroupDriver` in one release:** Risks unwarned
  breakage on clusters with modern runtimes that still set `cgroupDriver`.
- **Keep accepting `cgroupDriver` (ignore or fail on mismatch):** Causes
  `/configz` drift or preserves dual configuration.
- **Keep `"cgroupfs"` API defaulting while gate is enabled:** Clashes with CLI
  `--feature-gates` precedence and exposes a misleading default in `/configz`.

## Infrastructure Needed (Optional)

Remove `--cgroup-driver` from CI jobs before v1.42.
