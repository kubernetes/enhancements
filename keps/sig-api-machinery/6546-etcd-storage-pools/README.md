# KEP-6546: Etcd Storage Pools

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Structured Config](#structured-config)
  - [Runtime Pool Binding for CRDs](#runtime-pool-binding-for-crds)
  - [Storage Pool Binding Lifecycle](#storage-pool-binding-lifecycle)
  - [Status and Conditions](#status-and-conditions)
  - [Encryption and Compression](#encryption-and-compression)
  - [Migrations between storage pools](#migrations-between-storage-pools)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1](#story-1)
    - [Story 2](#story-2)
    - [Story 3](#story-3)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Health Checks](#health-checks)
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

We propose the introduction of named etcd cluster endpoints, defined in structured config, called "storage pools".

CRDs can then be bound to storage pools at runtime when CRDs are registered, allowing
CRDs to be stored outside the main etcd cluster.

## Motivation

`kube-apiserver` supports storing built-in resources into separate etcd clusters
via `--etcd-servers-overrides`, but only for built-in types. It is not possible
to move CRDs off the main etcd cluster. This makes it difficult for cluster
administrators to configure their clusters to effectively operate high scale or
high churn CRDs, or to isolate CRD related load issues from the main etcd cluster.

### Goals

- Offer a structured config alternative to `--etcd-servers` and
  `--etcd-servers-overrides` that also allows for storage pool definitions.
- Binding of CRDs at runtime via a separate resource
  (`CustomResourceStorageBinding`).
- Migrations between storage pools.

### Non-Goals

- Mixing `--etcd-servers` / `--etcd-servers-overrides` with
  `--etcd-storage-config`. Use of the new capabilities requires switching
  entirely to structured config.

## Proposal

### Structured Config

Introduce a `--etcd-storage-config` flag that accepts an
`EtcdStorageConfiguration` structured config file.

When used none of the etcd flags may be set (`--etcd-servers`,
`--etcd-servers-overrides`, `--etcd-prefix`, `--etcd-keyfile`,
`--etcd-certfile`, `--etcd-cafile`, `--etcd-compaction-interval`,
`--etcd-healthcheck-timeout`, `--etcd-readycheck-timeout`,
`--etcd-db-metric-poll-interval`, `--storage-backend`,
`--lease-reuse-duration-seconds`).


Global flags like `--storage-media-type` and `--etcd-count-metric-poll-period`
remain valid.

The structured config will provide full parity with the etcd flags, but will be organized
around "pools":

```yaml
apiVersion: apiserver.config.k8s.io/v1alpha1
kind: EtcdStorageConfiguration
defaultPool: default
pools:
  - name: default # required
    etcd:
      servers: ["https://etcd-main-0:2379"]
      prefix: /registry
      tls:
        caFile: /etc/kubernetes/pki/etcd/ca.crt
        certFile: /etc/kubernetes/pki/etcd/apiserver.crt
        keyFile: /etc/kubernetes/pki/etcd/apiserver.key
  - name: ephemeral
    etcd:
      servers: ["https://etcd-ephemeral:2379"]
      prefix: /ephemeral
      tls:
        caFile: /etc/kubernetes/pki/etcd/ca.crt
        certFile: /etc/kubernetes/pki/etcd/apiserver.crt
        keyFile: /etc/kubernetes/pki/etcd/apiserver.key
allocations:
  - pool: ephemeral
    resources: ["/events", "events.k8s.io/events"]
```

Resources that share storage (such as the two events resources above) must be
allocated to the same pool.

When migrating `--etcd-servers-overrides` to structured config, the definitions
must keep the global `--etcd-prefix` it used before.

### Runtime Pool Binding for CRDs

To allow administrators to configure where CRDs are stored without having to
modify CRDs directly, the binding is decoupled from CRD definitions.

A new cluster-scoped resource is introduced to define bindings:

```yaml
apiVersion: apiextensions.k8s.io/v1alpha1
kind: CustomResourceStorageBinding
metadata:
  name: myresource-high-churn
spec:
  match:
    group: myresource.example.com
    resource: widgets # optional, if unset, the entire group is bound
  poolName: ephemeral
  # optional: dynamically configure encryption and compression for matched CRDs
  # (see "Encryption and Compression")
  encryption: ...
  compression: ...
```

All fields will be immutable.

### Storage Pool Binding Lifecycle

A CRD can be bound to a pool any time until its first custom resource is stored.
This lets the `CustomResourceStorageBinding` and the CRD be created in either
order, for example in the same `kubectl apply` request.

The challenge is that there might be multiple kube-apiservers that must all
agree on where to store a CRD. So the CRD tracks its storage pool in its status:

```yaml
kind: CustomResourceDefinition
spec:
  # New optional field.
  # If set, CR creates require a matching CustomResourceStorageBinding.
  storagePool:
    strategy: RequireBinding
...
status:
  storage:
    pool: ephemeral  # "" for the default pool
    phase: Pending   # Pending == pool may still change. Bound == pool is final.
```

`status.storage` is owned by the apiserver.

The idea of `spec.storagePool.strategy: RequireBinding` is to provide an optional way of declaring
that a CRD must have a binding. This can be used to prevent accidental binding
to the default pool.

The binding flow will be:

- **CRD create:** when the feature is enabled, a new CRD starts with `storage:
  {pool: "", phase: Pending}`, or with the pool of a matching binding if one
  exists, and `PoolAvailable: True`. For backward compatibility, a CRD without
  `status.storage` (created with this feature disabled) is treated as `Bound` to
  the default pool.
- **While `Pending`:** a controller watches bindings and updates `storage.pool`
  whenever the matching binding changes. It only moves a CRD to a pool whose
  binding has `PoolAvailable: True` (see "Status and Conditions"). If
  `PoolAvailable` later becomes `False`, a `Pending` CRD stays as-is. Since no
  custom resources exist yet, the CRD is served as an empty collection without
  reaching out to storage. An apiserver that sees a CRD as `Pending` in its
  informer confirms it with a consistent read of the CRD before responding to
  requests to ensure it serves the request correctly.
- **First create:** right before a custom resource is first written to etcd, if
  `spec.storagePool.strategy: RequireBinding` and `status.storage.pool` is
  empty, the apiserver rejects the request (`503`) and leaves the CRD `Pending`.
  Otherwise, `phase: Bound` is set.
- **After `Bound`:** the pool never changes. The controller will add a finalizer
  to the `CustomResourceStorageBinding` to prevent it from being deleted while
  the CRD exists.

Failure modes considered:

- The pool is not in an apiserver's config: the binding reports
  `PoolAvailable=False`, so `Pending` CRDs are not moved to the pool. If an
  apiserver still gets a request that would bind a CRD to a pool it does not
  have, it returns `503` and the CRD stays `Pending`.
- The pool is configured but unreachable: requests behave as they do today for a
  built-in resource whose etcd is unavailable.

### Status and Conditions

A CRD's conditions describe the CRD across the whole cluster, but a missing or
unreachable pool is per-apiserver information, so the CRD will only store
cluster-wide status like `status.storage.pool` and `status.storage.phase`.

Each apiserver publishes its configured pools on its identity Lease:

```yaml
apiVersion: coordination.k8s.io/v1
kind: Lease
metadata:
  name: apiserver-1a2b3c
  namespace: kube-system
  labels:
    apiserver.kubernetes.io/identity: kube-apiserver
  annotations:
    apiserver.kubernetes.io/storage-pools: |
      {
        "default": {"prefix": "/registry", "clusterID": "14841639068965178418", "default": true},
        "ephemeral": {"prefix": "/ephemeral", "clusterID": "8271934501928374651"}
      }
```

CustomResourceStorageBinding status will include:

```yaml
type: CustomResourceStorageBinding
...
status:
  conditions:
    - type: PoolAvailable
      status: "False"
      reason: PoolNotConfigured  # or PoolConfigMismatch
      message: 'pool "ephemeral" is not configured on kube-apiserver-1a2b3c'
    - type: Applied
      status: "False"
      reason: AlreadyBound       # or PoolNotAvailable
      message: 'widgets.myresource.example.com is already bound to pool "default"'
```

- `PoolAvailable`: `True` when every live apiserver publishes the pool with the
  same prefix and etcd cluster ID. This is a best-effort check since it depends
  on the apiservers with active leases.
- `Applied`: `True` when every CRD the binding matches has `status.storage.pool`
  equal to the binding's pool (`Pending` or `Bound`).

### Encryption and Compression

`--encryption-provider-config` and `--storage-compression-config` (alpha) flags
continue to be respected. Both are keyed by resource, independent of pools, and
a resource is encrypted and compressed the same way whichever pool it is stored
in.

However, requiring static per-resource entries in `--encryption-provider-config`
and `--storage-compression-config` for CRDs works against the goal of dynamic
runtime configuration for CRDs. To preserve dynamic configuration,
`CustomResourceStorageBinding` will also allow configuring encryption and
compression for matched CRDs at runtime (exact API TBD).

### Migrations between storage pools

The rough plan is to support offline migrations for Beta and online migrations for GA.

A problem with etcd data migrations is that resourceVersions WILL change, and
might be *lower* than before the migration. I am not aware of any way around
this and plan to document the risk.  All controllers will need to be restarted.

Rough proposal for offline migrations:

- Shut down the entire control plane and all controllers.
- Run scripts to migrate a range of data (using the storage prefix) from one etcd cluster
  to another.
- Verify that the data in the range is byte identical.
- Start up the control plane, configured to load the data from the new etcd cluster pools.

Rough proposal for online migrations:

- The migration follows Storage Version Migrator's (SVM) approach but with a few
  key differences. The controller runs as a goroutine in the kube-apiserver, but
  is leader elected (graceful shutdown is required!). It follows the same flow
  as SVM where it migrates by listing at a specific revision, and if that
  revision is compacted, it backfills and catches up in the same ways SVM does
  until ready for cutover.
- Once the drift is within an acceptable bound, cutover starts when a `Migrating`
  status is set on the CRD. The next steps are for apiservers to stop serving the CRD,
  fence off writes to etcd, drain all writes, do a final consistent read, then flip
  the CRD's `Bound` status to Pool B.

Due to the complexity and risk of online migration, it will likely be put behind
its own feature gate and graduated independently.

### User Stories (Optional)

#### Story 1

A cluster administrator runs a CNI whose CRDs see heavy churn. They define an
`ephemeral` pool backed by a separate etcd cluster and create a
`CustomResourceStorageBinding` for the CNI's API group, so that load and
storage growth from those CRDs no longer affects the main etcd cluster.

#### Story 2

A cluster administrator already uses `--etcd-servers-overrides` to store events
in a separate etcd cluster. They switch to `--etcd-storage-config`, defining the
same backends as pools, and can then also bind CRDs to those pools.

#### Story 3

A cluster administrator has an existing CRD they wish to move to dedicated storage.
They switch to structured config, set up a new etcd cluster and storage pool and then
migrate the existing CRs to the new storage pool.

### Risks and Mitigations

- **A pool outage takes down the control plane.** Pools can be left out of
  `/livez` and `/readyz` so an outage only affects the resources stored in the
  pool (see "Health Checks").
- **Apiservers disagree about pools.** The `PoolAvailable` condition reports
  pools that are missing or mismatched, and `Pending` CRDs are not moved to such
  pools.
- **Data ends up split across pools.** A CRD's pool is fixed once its first
  custom resource is stored. See "Version Skew Strategy" for upgrades and
  downgrades.

## Design Details

The design is described in the Proposal. In addition, storage metrics get a
`pool` label, and CRD table output shows the storage pool.

### Health Checks

Today each `--etcd-servers-overrides` backend is checked on `/healthz`, `/livez`
and `/readyz`. Doing the same for every pool would mean an outage of a pool
holding a high-churn CRD fails liveness on every kube-apiserver, which defeats
the purpose of isolating it. Pools will have an option to leave them out of
these checks, so that an outage only affects requests for the resources stored
in the pool. (Built-in resources in such a pool still delay startup readiness,
so control-plane-critical resources wouldn't be allowed to be put in these
"non-critical" pools.)

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None.

##### Unit tests

- `k8s.io/apiserver/pkg/server/options`: structured config loading, validation,
  and flag conflicts.
- `k8s.io/apiextensions-apiserver/pkg/apiserver`: CRD serving while `Pending`
  and after `Bound`.
- `k8s.io/apiextensions-apiserver/pkg/registry/...`: binding validation and
  `status.storage` ownership.

##### Integration tests

Integration tests run with multiple etcd clusters and cover:

- Binding a CRD before and after it is created, and after its first custom
  resource is created.
- `spec.storagePool.strategy: RequireBinding` rejecting custom resource creation while a
  CRD has no applied binding, rather than binding to the default pool.
- Finalizer preventing deletion of a `CustomResourceStorageBinding` while
  matching `Bound` CRDs still exist.
- Concurrent binding and first create across multiple apiservers.
- A pool missing from an apiserver's config.
- Storage pools with encryption and compression enabled.
- A pool left out of `/livez` and `/readyz`.
- Enabling and disabling the feature gate.

##### e2e tests

None for alpha, since e2e clusters have a single etcd cluster. To be revisited
for beta.

### Graduation Criteria

#### Alpha

- Feature implemented behind the `CustomResourceStoragePools` feature gate.
- `EtcdStorageConfiguration` and `CustomResourceStorageBinding` (v1alpha1).
- Apiservers publish their pools so `PoolAvailable` can be computed.
- Unit and integration tests completed.

#### Beta

- Revisit how apiservers publish their pools, based on alpha feedback.
- Monitoring and troubleshooting sections of the PRR completed.
- Feedback from administrators running CRDs in separate pools.

#### GA

- TBD

### Upgrade / Downgrade Strategy

Upgrading does not change where anything is stored until
`--etcd-storage-config` is used.
Existing CRDs have no `status.storage` and stay on the default pool.

Before downgrading, delete all CRDs bound to a non-default pool and all
bindings, then switch back to `--etcd-*` flags. If those CRDs are still needed,
back up their custom resources first, then recreate the CRDs and restore their
custom resources onto the default pool once the bindings are removed (either
before or after downgrading; unset `spec.storagePool.strategy: RequireBinding`
if recreating before downgrading).

### Version Skew Strategy

Every apiserver must map a pool name to the same etcd cluster. An apiserver that
does not know `status.storage` would serve a CRD from its main etcd, so in alpha,
bindings must not be created until every apiserver has the feature enabled and
the same config.

In alpha, an apiserver with the feature disabled still keeps `status.storage`,
binds `Pending` CRDs to the default pool (ignoring any pending pool), and returns
`503` for CRDs bound to a non-default pool. This makes the beta upgrade and disabling the feature safe.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `CustomResourceStoragePools`
  - Components depending on the feature gate: kube-apiserver
- [x] Other
  - Describe the mechanism: `--etcd-storage-config`, plus enabling
    `apiextensions.k8s.io/v1alpha1` with `--runtime-config`.
  - Will enabling / disabling the feature require downtime of the control
    plane? A rolling restart of kube-apiservers.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No.

###### Does enabling the feature change any default behavior?

No, apart from new CRDs recording `status.storage` (the default pool) when the
feature gate is enabled. Where data is stored only changes when
`--etcd-storage-config` is used and bindings are created.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Before disabling, delete all CRDs bound to a non-default pool and all
bindings (backing up custom resources first if they need to be preserved), and
switch back to `--etcd-*` flags. Recreate any needed CRDs and restore their
custom resources onto the default pool once the bindings are removed. A CRD
still bound to a non-default pool while the feature is disabled returns `503`.

###### What happens if we reenable the feature if it was previously rolled back?

CRDs that were bound to a pool are served from that pool again, if it is still
configured. Nothing is rebound.

###### Are there any tests for feature enablement/disablement?

Integration tests will cover enabling and disabling the feature gate, including
with CRDs bound to a non-default pool.

### Rollout, Upgrade and Rollback Planning

<!--
This section must be completed when targeting beta to a release.
-->

###### How can a rollout or rollback fail? Can it impact already running workloads?

<!--
Try to be as paranoid as possible - e.g., what if some components will restart
mid-rollout?

Be sure to consider highly-available clusters, where, for example,
feature flags will be enabled on some API servers and not others during the
rollout. Similarly, consider large clusters and how enablement/disablement
will rollout across nodes.
-->

###### What specific metrics should inform a rollback?

<!--
What signals should users be paying attention to when the feature is young
that might indicate a serious problem?
-->

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

<!--
Describe manual testing that was done and the outcomes.
Longer term, we may want to require automated upgrade/rollback tests, but we
are missing a bunch of machinery and tooling and can't do that now.
-->

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

<!--
Even if applying deprecation policies, they may still surprise some users.
-->

### Monitoring Requirements

<!--
This section must be completed when targeting beta to a release.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.
-->

###### How can an operator determine if the feature is in use by workloads?

<!--
Ideally, this should be a metric. Operations against the Kubernetes API (e.g.,
checking if there are objects with field X set) may be a last resort. Avoid
logs or events for this purpose.
-->

###### How can someone using this feature know that it is working for their instance?

<!--
For instance, if this is a pod-related feature, it should be possible to determine if the feature is functioning properly
for each individual pod.
Pick one more of these and delete the rest.
Please describe all items visible to end users below with sufficient detail so that they can verify correct enablement
and operation of this feature.
Recall that end users cannot usually observe component logs or access metrics.
-->

- [ ] Events
  - Event Reason: 
- [ ] API .status
  - Condition name: 
  - Other field: 
- [ ] Other (treat as last resort)
  - Details:

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

<!--
This is your opportunity to define what "normal" quality of service looks like
for a feature.

It's impossible to provide comprehensive guidance, but at the very
high level (needs more precise definitions) those may be things like:
  - per-day percentage of API calls finishing with 5XX errors <= 1%
  - 99% percentile over day of absolute value from (job creation time minus expected
    job creation time) for cron job <= 10%
  - 99.9% of /health requests per day finish with 200 code

These goals will help you determine what you need to measure (SLIs) in the next
question.
-->

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

<!--
Pick one more of these and delete the rest.
-->

- [ ] Metrics
  - Metric name:
  - [Optional] Aggregation method:
  - Components exposing the metric:
- [ ] Other (treat as last resort)
  - Details:

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

<!--
Describe the metrics themselves and the reasons why they weren't added (e.g., cost,
implementation difficulties, etc.).
-->

### Dependencies

<!--
This section must be completed when targeting beta to a release.
-->

###### Does this feature depend on any specific services running in the cluster?

<!--
Think about both cluster-level services (e.g. metrics-server) as well
as node-level agents (e.g. specific version of CRI). Focus on external or
optional services that are needed. For example, if this feature depends on
a cloud provider API, or upon an external software-defined storage or network
control plane.

For each of these, fill in the following—thinking about running existing user workloads
and creating new ones, as well as about cluster-level services (e.g. DNS):
  - [Dependency name]
    - Usage description:
      - Impact of its outage on the feature:
      - Impact of its degraded performance or high-error rates on the feature:
-->

### Scalability

###### Will enabling / using this feature result in any new API calls?

kube-apiserver watches `CustomResourceStorageBinding`s. Each CRD gets one status
update when its first custom resource is created, and `Pending` CRDs are read
before being served.

###### Will enabling / using this feature result in introducing new API types?

`CustomResourceStorageBinding` (cluster-scoped, a few per cluster).

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

CRDs get a small `status.storage` field.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Only the first custom resource create of each CRD.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

kube-apiserver keeps one etcd client per pool.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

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

###### What are other known failure modes?

<!--
For each of them, fill in the following information by copying the below template:
  - [Failure mode brief description]
    - Detection: How can it be detected via metrics? Stated another way:
      how can an operator troubleshoot without logging into a master or worker node?
    - Mitigations: What can be done to stop the bleeding, especially for already
      running user workloads?
    - Diagnostics: What are the useful log messages and their required logging
      levels that could help debug the issue?
      Not required until feature graduated to beta.
    - Testing: Are there any tests for failure mode? If not, describe why.
-->

###### What steps should be taken if SLOs are not being met to determine the problem?

## Implementation History

- 2026-12-04: Provisional KEP.

## Drawbacks

Administrators who use pools operate more than one etcd cluster, each with its
own backup, restore and monitoring.

## Alternatives

- **Putting all binding configuration on the CRD instead of a separate binding
  resource.** This would require editing CRD manifests with cluster-specific
  pool names, which are usually owned by the project that ships the CRD, and
  would let CRD authors rather than cluster administrators choose storage. By
  contrast, the proposed optional `spec.storagePool.strategy: RequireBinding`
  signal only opts into waiting for a binding without encoding cluster-specific
  pool names in the CRD (though it still requires modifying or mutating the CRD
  to opt in).
- **Preventing accidental default-pool binding with a
  `ValidatingAdmissionPolicy`.** A VAP with `paramKind` can check binding or CRD
  status, but it shifts the ordering problem rather than eliminating it, since
  the VAP and its binding must themselves be registered before custom resources
  are created.
- **Configuring encryption and compression on storage pools instead of
  `CustomResourceStorageBinding`.** Making pools own encryption and compression
  settings directly (replacing static per-resource structured config for pooled
  resources) is simpler per pool, but couples encryption and compression policy
  to pool topology instead of allowing per-binding configuration.
- **Binding only at CRD creation.** Simpler, but
  the binding must always be created first.
- **Separate KEPs for the structured config and for CRD binding.** The structured
  config could graduate on its own; it is proposed together here because CRD
  binding needs named pools.

## Infrastructure Needed (Optional)

None.
