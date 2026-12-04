# KEP-XXXX: Named Etcd Storage Pools and CRD Storage Binding

## Summary

This KEP proposes both a way to configure etcd storage via structured config
and a way to configure etcd storage for CRDs at runtime.

The key idea is to introduce "storage pools" which are named etcd endpoints that
resources can be bound to for storage.

Built-in resources are bound to storage pools at apiserver startup, and CRDs are bound
at CRD registration time.

## Motivation

`kube-apiserver` supports isolating built-in resources into separate etcd clusters via `--etcd-servers-overrides`, but only for built-in types. It is not possible to offload high-churn or high-volume CRDs off the main etcd cluster.

### Goals

- Offer a structured config alternative to `--etcd-servers`,
  `--etcd-servers-overrides` that also allows for storage pool definitions.
- Binding of CRDs at runtime via separate resource (`CustomResourceStorageBinding`).
- A CRD bound to a pool is only ever served from that pool. If the pool is not
  available, requests fail; they never fall back to another pool.
- An outage of a pool only affects the resources stored in it, if the
  administrator chooses that.

### Non-Goals

- Live migration of existing resources (built-in or custom resources) between etcd clusters.
  Moving a CRD that is already in use to a different pool requires deleting and
  recreating it, which deletes its custom resources.
- Mixing `--etcd-servers` / `--etcd-servers-overrides` with
  `--etcd-storage-config`. Use of the new capabilities require switching
  entirely to structured config.
- Hot-reloading `EtcdStorageConfiguration`.

## Proposal

### Structured Config

Introduce a `--etcd-storage-config` flag that accepts a
`EtcdStorageConfiguration` structured config file.

When used, none of the flags that configure an etcd connection may be set
(`--etcd-servers`, `--etcd-servers-overrides`, `--etcd-prefix`,
`--etcd-keyfile`, `--etcd-certfile`, `--etcd-cafile`,
`--etcd-compaction-interval`, `--etcd-healthcheck-timeout`,
`--etcd-readycheck-timeout`, `--etcd-db-metric-poll-interval`,
`--storage-backend`, `--lease-reuse-duration-seconds`). "Set" means set
explicitly on the command line, so installers that pass default values do not
fail validation.

All other storage flags remain valid and apply to every pool:
`--storage-media-type`, `--etcd-count-metric-poll-period`,
`--encryption-provider-config`, `--encryption-provider-config-automatic-reload`,
`--storage-compression-config`, `--watch-cache`, `--watch-cache-sizes`,
`--default-watch-cache-size`, `--delete-collection-workers` and
`--enable-garbage-collector`.

The structured config will provide full parity with the etcd flags, but will be organized
around "pools". Each per-connection setting that today has a flag
(compaction interval, health and readiness check timeouts, DB metric poll
interval, lease reuse duration) gets a top-level default and an optional
per-pool override:

```yaml
apiVersion: apiserver.config.k8s.io/v1alpha1
kind: EtcdStorageConfiguration
defaultPool: default
defaults:
  compactionInterval: 5m
  healthcheckTimeout: 2s
  readycheckTimeout: 2s
  leaseReuseDurationSeconds: 60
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
    healthChecks: Isolated # see "Health Checks"
    etcd:
      servers: ["https://etcd-ephemeral:2379"]
      prefix: /registry
      compactionInterval: 0 # e.g. compacted by etcd itself
      tls:
        caFile: /etc/kubernetes/pki/etcd/ca.crt
        certFile: /etc/kubernetes/pki/etcd/apiserver.crt
        keyFile: /etc/kubernetes/pki/etcd/apiserver.key
overrides:
  - pool: ephemeral
    resources: ["/events", "events.k8s.io/events"]
```

Overrides name resources as `group/resource`, the same format as
`--etcd-servers-overrides` (core group is empty, as in `/events`).

Startup validation:

- `defaultPool` must name a pool in `pools`.
- Resources that share storage (for example `/events` and
  `events.k8s.io/events`) must be overridden to the same pool.
- `https://` servers require `tls`.
- Two pools must not have the same server and overlapping prefixes. This check
  compares server URLs as strings. It cannot detect two different URLs (a
  hostname and an IP, or a load balancer address) that reach the same etcd, so
  this is documented as the administrator's responsibility.

#### Converting from flags

A flag configuration has a direct equivalent in the structured config, and
the KEP will document it. In particular, a backend configured with
`--etcd-servers-overrides` today uses the global `--etcd-prefix`. Its pool must
keep that prefix. Changing a pool's prefix hides the data already stored under
the old prefix, and the data cannot simply be copied to the new keys because
encrypted values are bound to their etcd key (see "Encryption and Compression").

#### Health Checks

Today every `--etcd-servers-overrides` backend is added to `/healthz`,
`/livez` and `/readyz`. If that were the only option, an outage of a pool
holding a high-churn CRD would fail liveness on every kube-apiserver and take
down the whole control plane, which defeats the purpose of isolating it.

Each pool has a `healthChecks` field:

- `Included` (default): the pool is checked on `/healthz`, `/livez` and
  `/readyz`, as overrides are today. The default pool must be `Included`.
- `Isolated`: the pool is not part of `/livez` or `/readyz`. Its health is
  reported by the `apiserver_storage_pool_healthy{pool}` metric, and an
  outage only affects requests for resources stored in it.

### Runtime Pool Binding for CRDs

To allow administrators to configure where CRDs are stored without having to
modify CRDs directly, the binding is decoupled from CRD definitions.

A new cluster-scoped resource is introduced to define bindings:

```yaml
apiVersion: apiextensions.k8s.io/v1alpha1
kind: CustomResourceStorageBinding
metadata:
  name: myresource.example.com # must equal spec.match.group
spec:
  match:
    group: myresource.example.com
  poolName: ephemeral
```

All fields will be immutable.

- `metadata.name` must equal `spec.match.group`, so there is at most one
  binding per group and conflicting bindings cannot be created. `spec.match`
  is kept as a struct so that other kinds of match can be added later.
- `spec.poolName` must name a pool in the configuration of the apiserver that
  handles the create request.
- Bindings for groups that hold Kubernetes-owned CRDs (`*.k8s.io`,
  `*.x-k8s.io`) are rejected. Built-in groups do not need to be rejected: a
  CRD group must contain a dot, so a binding for `""`, `apps` or `batch` could
  never match a CRD.

Creating a binding decides where future CRDs in a group store their data, so
permission to create bindings is a sensitive permission. No default role grants
it. Note that roles with `apiextensions.k8s.io/*` (common for CRD installers)
would include it.

### Storage Pool Binding Lifecycle

Bindings are resolved once, when a CRD is created:

1. The administrator creates the `CustomResourceStorageBinding`.
2. The CRD is created. The apiserver that handles the create request looks up
   the binding for the CRD's group and sets `status.storagePool` to its
   `poolName`. The lookup is a consistent read, not a possibly stale informer
   read, so a binding created just before the CRD (for example in the same
   `kubectl apply`) is always seen. If no binding matches, the field is left
   empty.
3. `status.storagePool` is set only by the server. Any value a client sends on
   create is replaced, and every update keeps the previous value. It never
   changes for the life of the CRD.
4. An empty `status.storagePool` means the default pool. This also covers CRDs
   created before the feature was enabled, so they need no backfill and keep
   being served as they are today.

Deleting a binding, or creating one after a CRD exists, does not affect
existing CRDs. It only affects CRDs created afterwards. To move a CRD to a
different pool, delete it (this deletes its custom resources) and recreate it.

Failures:

- If `status.storagePool` names a pool that is not in the serving apiserver's
  configuration, requests for that CRD's resources return `503`, and the
  apiserver records an event and a metric. The response names the pool, but
  not its endpoints or file paths. The apiserver never falls back to the
  default pool.
- If the pool is configured but unreachable, requests behave like requests for
  a built-in resource whose etcd is down: they time out, or the watch cache
  returns `429` while it reinitializes. Namespace deletion and garbage
  collection that involve resources in that pool stall until the pool
  recovers.
- If a pool is permanently lost, the administrator deletes its CRDs and
  removes the `customresourcecleanup.apiextensions.k8s.io` finalizer, because
  the custom resources cannot be deleted from an unreachable etcd. Before
  recreating a CRD in a replacement pool with the same name, the administrator
  must make sure no old keys for it remain under
  `<prefix>/<group>/<resource>/`; otherwise a pool restored from an old
  snapshot would make stale objects reappear.

### Encryption and Compression

`--encryption-provider-config` rules (`group/resource`, `*.group`, `*.*`) and storage compression (alpha) flags
are respected.

Both are keyed by resource and are independent of pools. A resource is
encrypted and compressed in the same way whichever pool it is stored in, and
moving a resource between pools does not change how it is encrypted. Pools do
not have their own encryption or compression settings.

Encryption binds each stored value to its etcd key, which includes the pool's
prefix. This is why a pool's prefix must not change once data has been
written to it (see "Converting from flags").

---

## Key Design & Implementation Details

- **Feature gate & `--runtime-config`:** Gated by `CustomResourceStoragePools`
  (Alpha, default `false`). Setting `--etcd-storage-config` with the gate off is
  a startup error. When `--etcd-storage-config` is set, startup also fails if
  `apiextensions.k8s.io/v1alpha1` is not enabled via `--runtime-config`.
  Legacy `--etcd-*` flags continue to work when `--etcd-storage-config` is
  unset.
- **`apiextensions-apiserver` wiring:** CRD storage is created from a
  pool-aware storage factory instead of the single-config
  `SimpleStorageFactory` used today. There is one etcd client per pool, shared
  by the built-in resources and CRDs in that pool. The storage metrics monitor
  is registered once, from the pool-aware factory; today
  `CreateAPIExtensionsConfig` registers it from a single-config factory, and
  that must change. Creating CRD storage, including dialing etcd for a pool,
  must not hold the lock that guards the CRD storage map.
- **Encryption transformers** are passed to the pool-aware factory the same
  way they are passed to CRD storage today, so encryption config, including
  automatic reload, works unchanged.
- **Observability:** Add a `pool` label to storage metrics, add
  `apiserver_storage_pool_healthy{pool}`, and add a `STORAGE POOL` column to
  the CRD table output (`Priority: 1`).

## Risks and Mitigations

- **A pool outage stalls cluster-wide operations.** Namespace deletion and
  garbage collection wait for resources in an unreachable pool. This is the
  same as for built-in resources on an override backend today, and is
  documented.
- **Restored or rebuilt pools serve stale or empty data.** Resource versions
  come from each pool's own etcd, so restoring a pool from a snapshot moves
  its resource versions backwards, which clients may not expect. Backup and
  restore must be done per pool, and the documentation will describe it.
- **Unencrypted or less protected pools.** Whoever can create bindings can
  send a group's future CRDs to any pool. Binding creation is a sensitive
  permission (see above).

## Version Skew and Upgrade/Downgrade

- **Alpha:** every kube-apiserver must run a version that knows
  `status.storagePool`, have the gate on, and have the same
  `--etcd-storage-config`, before any binding is created. An older
  apiserver, or one without the pool, would serve a pinned CRD from its main
  etcd, and an older apiserver would drop `status.storagePool` when it writes
  CRD status.
- **Beta:** the n-1 version knows `status.storagePool`. An apiserver with the
  gate off keeps the field on updates, and refuses (`503`) to serve a CRD whose
  `status.storagePool` names a non-default pool, instead of serving it from
  the default pool.
- **Disabling the feature:** before disabling the gate or switching back to
  `--etcd-*` flags, delete all CRDs bound to non-default pools. From beta on,
  an apiserver with the gate off fails closed for any that remain.
- All apiservers must map a pool name to the same etcd. Pool names are stored
  in CRD status, but their endpoints come from each apiserver's local config.

## Alternatives

- **A field on the CRD instead of a separate binding resource.** Rejected
  because it requires editing CRD manifests that are usually owned by an
  upstream project, and because CRD authors, not cluster administrators,
  would choose the storage.
- **Separate KEPs for the structured config and for CRD binding.** The
  structured config could graduate on its own. It is proposed together here
  because CRD binding needs named pools.
