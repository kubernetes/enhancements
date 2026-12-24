# KEP-6527: Writable Image Volumes

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1: Ephemeral AI Agent Workspace](#story-1-ephemeral-ai-agent-workspace)
    - [Story 2: Init Container Setup with Read-Only Main Container](#story-2-init-container-setup-with-read-only-main-container)
    - [Story 3: <code>subPath</code> Mounts Shared Across Containers](#story-3-subpath-mounts-shared-across-containers)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Kubernetes API](#kubernetes-api)
    - [API Validation and Feature Gating](#api-validation-and-feature-gating)
    - [Pod <code>ephemeral-storage</code> Accounting in API and Scheduler](#pod-ephemeral-storage-accounting-in-api-and-scheduler)
  - [Capability Reporting and Skew Protection](#capability-reporting-and-skew-protection)
  - [Lifetime and Stable Lower Layers](#lifetime-and-stable-lower-layers)
  - [Sharing Semantics and <code>subPath</code> Behavior](#sharing-semantics-and-subpath-behavior)
  - [CRI Contract and Runtime Responsibilities](#cri-contract-and-runtime-responsibilities)
    - [CRI Proto Changes](#cri-proto-changes)
    - [Runtime Lifecycle Flow (CRI-O and containerd)](#runtime-lifecycle-flow-cri-o-and-containerd)
  - [Storage Accounting](#storage-accounting)
  - [Security](#security)
  - [Interaction with Container Checkpointing](#interaction-with-container-checkpointing)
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
  - [Honor <code>volumeMount.readOnly: false</code> Without an Explicit <code>ImageVolumeSource</code> Field](#honor-volumemountreadonly-false-without-an-explicit-imagevolumesource-field)
  - [Per-Mount Writable Layer Instead of Per-Pod-Volume Sharing](#per-mount-writable-layer-instead-of-per-pod-volume-sharing)
  - [Init Container Copying <code>image</code> Volume into <code>emptyDir</code>](#init-container-copying-image-volume-into-emptydir)
  - [Ephemeral <code>CSI</code> Driver or Volume Populator](#ephemeral-csi-driver-or-volume-populator)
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
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

This KEP extends [KEP-4639: OCI VolumeSource][kep-4639] to support writable
image volumes by layering a pod-scoped writable overlay on top of the
read-only OCI image or artifact content. Today, `ImageVolumeSource` mounts
are unconditionally read-only because Kubernetes forces `ReadOnly: true` in
the `kubernetes.io/image` volume plugin and the Container Runtime Interface
(CRI) `Mount.image` contract defines image mounts as read-only. Workloads that
need to mutate preloaded image content—such as AI agent sandboxes, CI/CD
tooling workspaces, or mutable model caches—must currently copy the entire
image volume into an `emptyDir` from an init container, paying copy latency
and doubling disk usage.

With writable image volumes, users explicitly opt in via
`spec.volumes[*].image.writable: true` (with an optional `sizeLimit`), while
still honoring per-container `volumeMounts[*].readOnly` restrictions. The
kubelet pins the resolved image digest for the lifetime of the pod, integrates
with [Node Declared Features (KEP-5328)][kep-5328] and CRI `RuntimeFeatures`
so pods are never silently mounted read-only on older kubelets or runtimes,
and delegates pod-scoped overlay `upper` and `work` directory management,
security labeling, `ephemeral-storage` accounting, and cleanup to the CRI
runtime.

[kep-4639]: /keps/sig-node/4639-oci-volume-source
[kep-5328]: /keps/sig-node/5328-node-declared-features

## Motivation

`ImageVolume` (KEP-4639) deliberately shipped read-only mounts first to limit
security and lifecycle complexity, noting that read-write (`rw`) support would
require a follow-up enhancement. Since then, adoption in AI agent sandboxes
(such as [kubernetes-sigs/agent-sandbox][agent-sandbox]), ML inference servers,
and ephemeral developer workspaces has exposed a clear gap: workloads often need
a large pre-populated filesystem (toolchains, repositories, caches, or model
weights) that containers can modify at runtime without mutating the shared
underlying OCI image layers.

Today's only workaround is to mount the `image` volume read-only into an init
container and copy its contents into an `emptyDir` volume. For multi-gigabyte
images or workspaces containing tens of thousands of files, that workaround
causes:

- **Startup latency:** Copying every file during pod initialization delays
  container startup linearly with image size.
- **Doubled storage consumption:** Both the unpacked read-only image layers in
  the container runtime's image store and the full writable copy in `emptyDir`
  consume node disk space simultaneously.
- **Extra I/O and page-cache pressure:** Bulk copying thrash I/O bandwidth and
  memory page cache on multi-tenant nodes.

An overlay-backed writable layer (matching prior art in Podman's
`--mount type=image,...,rw=true`) shares unmodified read-only lower layers
directly via copy-on-write and allocates disk space only for files created,
modified, or deleted by the pod.

[agent-sandbox]: https://github.com/kubernetes-sigs/agent-sandbox

### Goals

- Support opt-in writable `image` volumes backed by a pod-scoped copy-on-write
  writable layer on top of read-only OCI image or artifact content.
- Guarantee **pod-scoped lifetime**: the writable layer persists across
  container restarts, kubelet restarts, and container runtime restarts, and is
  discarded when the pod is deleted or its sandbox is removed.
- Guarantee **stable lower layers**: pin the resolved image digest for a pod's
  writable image volume so a moved tag and `pullPolicy: Always` never alter
  lower layers mid-pod across container restarts.
- Define clear **multi-container sharing and `subPath` semantics**: one shared
  writable layer per pod volume, honoring per-container `volumeMount.readOnly`.
- Prevent **silent read-only fallback** on skewed nodes or older runtimes via an
  explicit `ImageVolumeSource` API opt-in, `WritableImageVolume` feature gate,
  CRI `RuntimeFeatures` capability reporting, and `NodeDeclaredFeatures`.
- Account writable layer usage against pod `ephemeral-storage`, eviction
  thresholds, and optional per-volume `sizeLimit`.
- Define consistent security behavior for SELinux labeling, `fsGroup`
  ownership, user namespaces with idmapped mounts, and container checkpointing.

### Non-Goals

- **Persisting or committing writes:** Pushing, committing, or exporting the
  writable layer back to an OCI registry or local container image store is out
  of scope.
- **Changing the default behavior of existing `ImageVolume` pods:** Existing
  `image` volumes without `writable: true` remain unconditionally read-only,
  regardless of `volumeMount.readOnly` (which defaults to `false`).
- **Cross-pod sharing or `ReadWriteMany` semantics:** Writable image volumes are
  strictly pod-scoped ephemeral storage, like `emptyDir`.
- **In-place mutability of `image.reference` or `image.writable` on running
  pods:** Updating the image reference or toggling `writable` on an existing pod
  is not part of this KEP.

## Proposal

We propose adding explicit writable support to `ImageVolumeSource` gated by a
new `WritableImageVolume` feature gate:

1. **Opt-in API on `ImageVolumeSource`:** Add `writable *bool` (defaulting to
   read-only when unset or `false`) and `sizeLimit *resource.Quantity` on
   `ImageVolumeSource`. Container `volumeMounts[*].readOnly` continues to
   restrict individual container mounts to read-only even when the pod volume
   is writable.
2. **Pod-scoped writable overlay:** Each writable `image` volume has one
   pod-scoped writable layer (`upper` and `work` directories) managed by the
   CRI runtime under the pod sandbox's ephemeral storage, stacked over the
   resolved, immutable lower layers of the pulled OCI object.
3. **Fail-closed capability negotiation:** Extend CRI `RuntimeFeatures` with
   `writable_image_volume` and register a matching `NodeDeclaredFeatures`
   requirement (`WritableImageVolume`). The scheduler avoids nodes without the
   capability, and the kubelet admission handler rejects pods requesting
   `writable: true` if the CRI runtime does not advertise support—never
   silently falling back to read-only.
4. **CRI contract extension:** Extend CRI `Mount` so the kubelet passes a
   pod-scoped `volume_name` (and writable flag / size limit) alongside `image`
   and `image_sub_path`, enabling the runtime to distinguish multiple distinct
   volumes referencing the same image from multiple containers sharing the same
   pod volume.

### User Stories (Optional)

#### Story 1: Ephemeral AI Agent Workspace

A platform team runs sandboxed AI coding agents where each pod needs a
pre-populated toolchain, repository checkout, and language-server cache
packaged as a 4 GiB OCI image. Instead of copying 4 GiB into an `emptyDir`
during pod startup, the pod declares:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: agent-sandbox
spec:
  volumes:
  - name: workspace
    image:
      reference: registry.example.com/agents/rust-workspace:v1.4
      writable: true
      sizeLimit: 2Gi
  containers:
  - name: agent
    image: registry.example.com/agents/runtime:v1
    volumeMounts:
    - name: workspace
      mountPath: /workspace
```

The agent starts immediately, reads the 4 GiB lower layers directly, and writes
build artifacts and edits into the 2 GiB-capped writable overlay. If the
`agent` container crashes and restarts, its workspace edits remain intact.

#### Story 2: Init Container Setup with Read-Only Main Container

A pod uses an init container to patch configuration templates inside a writable
image volume, while the main application container mounts the resulting merged
view read-only:

```yaml
spec:
  volumes:
  - name: config-bundle
    image:
      reference: registry.example.com/apps/config-bundle:v2
      writable: true
  initContainers:
  - name: render-config
    image: registry.example.com/tools/envsubst:v1
    volumeMounts:
    - name: config-bundle
      mountPath: /cfg
  containers:
  - name: app
    image: registry.example.com/apps/server:v2
    volumeMounts:
    - name: config-bundle
      mountPath: /etc/app
      readOnly: true
```

Both containers reference the same pod volume `config-bundle`. `render-config`
writes rendered files into the pod-scoped upper layer, and `app` sees those
writes through a read-only bind mount.

#### Story 3: `subPath` Mounts Shared Across Containers

Two containers in the same pod mount different `subPath` directories (`src` and
`out`) of a single writable image volume `repo`. Writes under `/out` from a
build sidecar are immediately visible at `/workspace/out` in the main container
because both `subPath` mounts resolve against the same pod-scoped overlay
merged directory.

### Notes/Constraints/Caveats (Optional)

- **Linux-first runtime semantics:** Overlay filesystems (`overlayfs`) are
  Linux-specific. Windows containers or runtimes without overlay support do not
  advertise `RuntimeFeatures.writable_image_volume: true` and therefore do not
  accept pods with `image.writable: true`.
- **Copy-up overhead on large existing files:** Standard Linux `overlayfs`
  performs file-level copy-up on the first write (including metadata/permission
  changes such as `chown` or `chmod` across the lower layer). Workloads that
  recursively `chown` huge lower trees via `fsGroup` can trigger full copy-up;
  see [Security](#security) for mitigation via idmapped mounts and
  `fsGroupChangePolicy`.
- **Kernel overlayfs nesting limits:** When containers inside the pod use
  nested container builders or FUSE, `overlayfs` limitations on upper/lower
  stacking remain subject to host kernel constraints.

### Risks and Mitigations

- **Risk: Silent read-only fallback on older kubelets or runtimes.**
  *Mitigation:* Require explicit `image.writable: true` on `ImageVolumeSource`
  (rather than overloading `volumeMount.readOnly: false`), enforce
  `NodeDeclaredFeatures` scheduling, reject unsupported pods in kubelet
  admission based on CRI `RuntimeFeatures.writable_image_volume`, and ensure
  CRI `CreateContainer` fails if a runtime receives an unrecognized writable
  image mount flag.
- **Risk: Lower-layer drift across container restarts with `pullPolicy: Always`.**
  *Mitigation:* Pin the resolved immutable image digest (`PullImageResponse.image_ref`)
  per pod volume on initial setup and persist it in pod/actuated state so
  container restarts never switch lower layers under an active upper directory.
- **Risk: Unbounded disk exhaustion on the node from container writes.**
  *Mitigation:* Place writable `upper` and `work` directories on the ephemeral
  sandbox/container filesystem (separate from `imagefs`), include their usage
  in CRI pod ephemeral storage stats for kubelet `ephemeral-storage` eviction,
  and support an optional per-volume `sizeLimit`.
- **Risk: Cross-pod data leakage or SELinux relabeling corruption of shared image layers.**
  *Mitigation:* Never mutate shared lower image layers. Apply SELinux labels,
  `fsGroup` ownership, and idmap mounts strictly to the pod-scoped writable
  layer or per-pod overlay mount.
- **Risk: Orphaned upper/work directories on kubelet/runtime crashes.**
  *Mitigation:* Runtimes key writable image volume directories under the pod
  sandbox directory so `RemovePodSandbox` and runtime startup garbage
  collection reclaim all upper/work state reliably.

## Design Details

### Kubernetes API

Extend `ImageVolumeSource` in `k8s.io/api/core/v1` (and internal `pkg/apis/core`)
with `Writable` and `SizeLimit`, gated by `WritableImageVolume`:

```go
// ImageVolumeSource represents a image volume resource.
type ImageVolumeSource struct {
	// Required: Image or artifact reference to be used.
	// ...
	// +optional
	Reference string `json:"reference" protobuf:"bytes,1,opt,name=reference"`

	// Policy for pulling OCI objects. ...
	// +optional
	PullPolicy PullPolicy `json:"pullPolicy,omitempty" protobuf:"bytes,2,opt,name=pullPolicy,casttype=PullPolicy"`

	// writable indicates whether the image volume is mounted with a pod-scoped
	// writable layer on top of the read-only OCI image or artifact content.
	// Writes are ephemeral to the pod lifetime and discarded upon pod deletion.
	// Defaults to false (read-only).
	// +featureGate=WritableImageVolume
	// +optional
	Writable *bool `json:"writable,omitempty" protobuf:"bytes,3,opt,name=writable"`

	// sizeLimit specifies the maximum amount of local ephemeral storage
	// allowed for the writable layer of this image volume.
	// May only be set when writable is true.
	// More info: https://kubernetes.io/docs/concepts/storage/volumes#emptydir
	// +featureGate=WritableImageVolume
	// +optional
	SizeLimit *resource.Quantity `json:"sizeLimit,omitempty" protobuf:"bytes,4,opt,name=sizeLimit"`
}
```

#### API Validation and Feature Gating

- **Feature gate `WritableImageVolume`:** Registered in
  `pkg/features/kube_features.go` with dependencies on `ImageVolume` and
  `NodeDeclaredFeatures`.
- **When `WritableImageVolume` is disabled:** `DropDisabledPodFields` and
  `DropDisabledTemplateFields` strip `image.writable` and `image.sizeLimit` on
  newly created pods and pod templates, while preserving them on existing
  objects during updates if already set in `oldPodSpec`.
- **Validation rules in `pkg/apis/core/validation`:**
  - `image.sizeLimit` MUST NOT be set unless `ptr.Deref(image.writable, false)`
    is `true`.
  - When set, `image.sizeLimit` must be non-negative (`ValidateNonnegativeField`),
    matching `EmptyDirVolumeSource.SizeLimit`.
  - `image.writable` and `image.sizeLimit` are immutable after pod creation,
    matching existing `ImageVolumeSource` immutability.
  - `volumeMounts[*].readOnly` remains valid for both `true` and `false` when
    referencing a writable image volume; setting `volumeMount.readOnly: true`
    mounts the shared writable overlay read-only into that specific container.
  - `volumeMounts[*].recursiveReadOnly` rules remain unchanged: `recursiveReadOnly`
    requires `volumeMount.readOnly: true`.

#### Pod `ephemeral-storage` Accounting in API and Scheduler

Because a writable image volume consumes pod-local ephemeral storage (bounded
by `image.sizeLimit` when specified), `pkg/api/v1/resource` and pod ephemeral
storage helpers treat `image.sizeLimit` consistently with
`emptyDir.sizeLimit`:

- Pod-level `sizeLimit` validation and scheduler `NodeResourcesFit` calculations
  sum `image.sizeLimit` alongside `emptyDir.sizeLimit` when checking node
  allocatable `ephemeral-storage`.
- Kubelet's pod ephemeral storage monitoring counts writable image volume
  usage toward the pod's `ephemeral-storage` limit and per-volume `sizeLimit`
  eviction checks.

### Capability Reporting and Skew Protection

To prevent a pod with `image.writable: true` from ever landing on a node where
the kubelet or CRI runtime would silently mount the volume read-only:

1. **CRI `RuntimeFeatures` (`staging/src/k8s.io/cri-api/pkg/apis/runtime/v1/api.proto`):**
   Add `bool writable_image_volume = 8;` (next available field) to
   `RuntimeFeatures`, returned in `StatusResponse.features`. Runtimes MUST set
   this to `true` only when they fully support pod-scoped writable image overlays,
   `Mount.writable`, `Mount.volume_name`, storage stats reporting, and cleanup.
2. **Kubelet `NodeDeclaredFeatures`:**
   Register `WritableImageVolume` in `pkg/features` /
   `pkg/kubelet/kubelet_node_declared_features.go`. Kubelet declares the
   feature in `Node.status.declaredFeatures` if and only if:
   - The `WritableImageVolume` feature gate is enabled on the kubelet, AND
   - `runtimeState.runtimeFeatures().WritableImageVolume` is `true`.
   The scheduler's `NodeDeclaredFeatures` plugin automatically filters out nodes
   lacking the declared feature when scheduling pods that set `image.writable: true`.
3. **Kubelet Admission Check:**
   Add a pod admission handler in `pkg/kubelet/lifecycle/handlers.go` (following
   the pattern of `NewSecurityProfileOCIAdmitHandler`) that rejects any pod
   with `image.writable: true` (direct `nodeName` binding, static pod, or
   runtime downgrade) when the `WritableImageVolume` gate is off or
   `runtimeFeatures.WritableImageVolume` is `false`, emitting a clear admission
   rejection event rather than starting the pod read-only.

### Lifetime and Stable Lower Layers

A writable image volume MUST preserve both its upper writable state and its
lower read-only layers for the full lifetime of the pod:

1. **Initial pull and digest pinning:**
   When kubelet first prepares image volumes for a pod in `getImageVolumes`
   (`pkg/kubelet/kuberuntime/kuberuntime_manager.go`), it calls `PullImage` per
   `image` volume (honoring `pullPolicy` and pod `imagePullSecrets`) and obtains
   the resolved immutable image reference (`PullImageResponse.image_ref`).
2. **Pinning across container restarts:**
   For writable image volumes, once a volume's `image_ref` is resolved for a
   pod UID, kubelet records the pinned `image_ref` in pod-scoped runtime state
   (building on `actuatedState` / `PodStatus.VolumeStatuses[*].Image.ImageRef`
   from `ImageVolumeWithDigest`). On subsequent container starts or restarts in
   the same pod—even if `image.pullPolicy` is `Always` and the remote tag has
   moved to a new digest—kubelet MUST reuse the pinned `image_ref` for that
   writable volume rather than pulling and switching lower layers.
3. **Garbage collection protection:**
   `pkg/kubelet/images/image_gc_manager.go` continues to mark image volume
   references as in-use for the pod's lifetime. Because the pod sandbox's
   writable overlay references the pinned `image_ref` lower layers directly,
   image GC MUST NOT remove that `image_ref` while the pod exists (including
   between init container exit and regular container start, or during crash
   backoff).
4. **Pod deletion cleanup:**
   The writable layer survives container exits, container removals, kubelet
   restarts, and CRI runtime restarts. It is destroyed only when the pod
   sandbox is removed (`RemovePodSandbox`) or cleaned up on pod deletion.

### Sharing Semantics and `subPath` Behavior

Writable image volumes follow standard Kubernetes pod-scoped `Volume` sharing
semantics:

- **One writable layer per pod volume:**
  If containers `A` and `B` (including init, sidecar, or ephemeral containers)
  mount the same `spec.volumes[i]` (`name: workspace`), they share a single
  pod-scoped `upper` and `work` directory and overlay merged mount. Writes by
  `A` are immediately visible to `B` and persist if `A` exits.
- **Distinct volumes with the same `image.reference`:**
  If a pod defines two separate volumes `vol-1` and `vol-2` pointing to the
  same OCI image, each volume gets its own independent `upper` and `work`
  directory, keyed by `(pod_sandbox_id, volume_name)`.
- **Per-container `volumeMount.readOnly`:**
  - `pkg/volume/image/image.go` currently returns `ReadOnly: true` from
    `GetAttributes()`. For writable image volumes (`image.writable == true`),
    `makeMounts` in `pkg/kubelet/kubelet_pods.go` MUST NOT force `mustMountRO`
    to `true`; instead, `kubecontainer.Mount.ReadOnly` reflects
    `mount.ReadOnly` from the container's `VolumeMount`.
  - If `volumeMount.readOnly` is `true`, the runtime bind-mounts the pod
    volume's shared merged overlay with `ro` into that container. The
    container sees all writes made by other containers mounting the same
    volume read-write, but cannot write through its own mount.
- **`subPath` and `subPathExpr`:**
  - When a container specifies `subPath` or `subPathExpr`, kubelet passes the
    expanded relative path via `Mount.image_sub_path` (already present in CRI
    `Mount`).
  - The CRI runtime resolves `image_sub_path` against the **pod volume's
    merged overlay directory** (after verifying the path exists or applying
    standard secure path traversal checks via `SecureJoin`, preventing symlink
    escapes outside the volume root).
  - Writes through a `subPath` mount go into the shared pod-volume `upper`
    directory and are visible to other mounts of the same volume (whether
    full-volume or overlapping `subPath` mounts).

### CRI Contract and Runtime Responsibilities

#### CRI Proto Changes

Extend `Mount` in `staging/src/k8s.io/cri-api/pkg/apis/runtime/v1/api.proto`:

```protobuf
message Mount {
    // ... existing fields 1..11 ...

    // volume_name identifies the pod-level volume name when Mount.image is set
    // for a writable image volume. Runtimes use (pod_sandbox_id, volume_name)
    // to scope and share the writable overlay across containers in the same pod
    // while keeping distinct volumes with identical images isolated.
    string volume_name = 12;

    // writable_image requests a pod-scoped writable overlay on top of the
    // read-only image layers specified in Mount.image.
    // Must only be set when Mount.image is set and RuntimeFeatures.writable_image_volume is true.
    // Note that Mount.readonly may still be true if a specific container
    // mounts this writable pod volume in read-only mode; in that case the
    // runtime still mounts from the shared pod-volume overlay with MS_RDONLY.
    bool writable_image = 13;

    // image_size_limit_bytes specifies an optional byte limit for the writable
    // layer of this pod volume (0 means unlimited, subject to node ephemeral
    // storage eviction).
    uint64 image_size_limit_bytes = 14;
}
```

Why separate `writable_image` from `Mount.readonly`?
- `Mount.readonly` expresses the **container mount's** read-only vs. read-write
  access mode (Story 2: an init container writes while the app container mounts
  the same shared overlay with `Mount.readonly = true`).
- `Mount.writable_image` expresses whether the **pod volume** is backed by a
  pod-scoped writable overlay rather than an immutable direct lower-layer mount.
- `Mount.volume_name` identifies which pod volume the mount belongs to, so
  multiple containers sharing `vol-a` share one `upper`/`work` directory even
  when one container mounts it `readonly = true`, while two distinct volumes
  `vol-a` and `vol-b` using the same image stay completely isolated.

#### Runtime Lifecycle Flow (CRI-O and containerd)

```mermaid
sequenceDiagram
    participant K as kubelet
    participant C as CRI Runtime
    K->>+C: Status(verbose=false)
    C-->>-K: features.writable_image_volume = true
    Note over K: Pod sync (once per pod volume)
    K->>+C: PullImage(image_spec)
    C-->>-K: PullImageResponse.image_ref (pinned digest)
    Note over K,C: Container 1 (rw) & Container 2 (ro)
    K->>+C: CreateContainer(Mount{image, volume_name="workspace", writable_image=true, readonly=false})
    Note right of C: Prepare pod-scoped overlay<br/>upper + work on containerfs,<br/>lower = pinned image_ref layers
    C-->>-K: CreateContainerResponse
    K->>+C: CreateContainer(Mount{image, volume_name="workspace", writable_image=true, readonly=true})
    Note right of C: Reuse same pod-scoped overlay<br/>bind mount merged dir with ro
    C-->>-K: CreateContainerResponse
    Note over K,C: Pod deletion
    K->>+C: RemovePodSandbox(pod_sandbox_id)
    Note right of C: Unmount & delete upper + work<br/>for all writable image volumes
    C-->>-K: RemovePodSandboxResponse
```

Both CRI-O and containerd implement the following invariants:

1. **Pod-scoped directory layout:** Create `upper` and `work` directories under
   a pod-sandbox-scoped path on the runtime's writable container/ephemeral
   filesystem (for example, `<sandbox-run-or-state-dir>/image-volumes/<volume_name>/{upper,work,merged}`),
   separate from the immutable image store (`imagefs`).
2. **Persistence across container and daemon restarts:** Maintain overlay state
   for the pod sandbox lifetime in runtime metadata/disk state so container
   restarts, `RemoveContainer`, kubelet restarts, and runtime restarts do not
   discard `upper` content.
3. **Cleanup:** Unmount and remove all writable image volume directories during
   `RemovePodSandbox`, and sweep orphaned sandbox volume directories during
   runtime startup recovery.
4. **Error handling:** Return `ErrImageVolumeMountFailed` (or an explicit CRI
   error) if `writable_image` is requested without `volume_name`, if
   `writable_image` is unsupported, or if `image_sub_path` does not exist or
   escapes the volume root.

### Storage Accounting

1. **Filesystem placement (including split `imagefs`):**
   - Lower layers remain in the read-only image store (`imagefs` when split
     filesystems are configured).
   - Writable `upper` and `work` directories MUST be allocated on the
     ephemeral container/pod writable filesystem (the same filesystem backing
     container writable layers and/or `emptyDir`), so writable image volume
     writes are bounded by node/ephemeral storage policies rather than filling
     the read-only image filesystem.
2. **CRI stats reporting:**
   - Extend CRI `PodSandboxStats` (e.g., per-volume or aggregated
     `ephemeral_storage` / `writable_image_volumes` bytes and inode usage) so
     the runtime reports disk usage of each pod's writable image volume upper
     directories.
   - Kubelet's stats provider and `eviction` manager add writable image volume
     bytes to the pod's `ephemeral-storage` consumption (and `PodStatus` /
     cAdvisor summary stats).
3. **Per-volume `sizeLimit` enforcement:**
   - When `image.sizeLimit` is set, the kubelet monitors the volume's reported
     used bytes via CRI stats and evicts the pod if usage exceeds `sizeLimit`
     (matching `emptyDir.sizeLimit` eviction behavior with `EvictionReason`).
   - Runtimes MAY additionally enforce filesystem project quotas (such as XFS/ext4
     project quotas on the `upper` directory) when supported by the backing
     filesystem, returning `ENOSPC` / `EDQUOT` immediately on over-quota writes.

### Security

1. **SELinux labeling:**
   - Unlike read-only `ImageVolume` mounts (where shared image layers cannot be
     relabeled per pod without affecting other pods, or require overlay/mount
     context options), a writable image volume's `upper` and `work` directories
     are exclusive to a single pod sandbox.
   - When `Mount.selinux_relabel` is set and SELinux is enabled, the runtime
     applies the sandbox/container MCS label (from `LinuxSandboxSecurityContext`
     / `LinuxContainerSecurityContext.selinux_options`) to the pod-scoped
     overlay mount (using overlay `context=` mount option or labeling the
     pod-scoped `upper` directory), preventing cross-pod access while keeping
     shared lower image layers untouched.
   - If two containers in the same pod use incompatible SELinux MCS labels on
     the same shared writable image volume, the runtime follows the same rule as
     shared `emptyDir` mounts.
2. **`fsGroup` and `fsGroupChangePolicy`:**
   - Because `image` volumes are managed via CRI `Mount.image` rather than
     kubelet host-path volume plugins, the kubelet cannot `chown` files before
     `CreateContainer`.
   - When `pod.spec.securityContext.fsGroup` is set, kubelet passes the
     sandbox/container `fs_group` (or `supplemental_groups` / `fs_group` field
     on CRI `Mount` or `PodSandboxConfig.linux.security_context`) to the runtime.
   - On initial pod-volume overlay setup, the runtime applies group ownership
     to the `upper` root (and optionally recursively or via idmap/OnRootMismatch
     semantics matching `fsGroupChangePolicy`) without mutating shared lower
     layers. In particular, using `OnRootMismatch` (or idmapped mounts where
     supported) avoids copying up every lower-layer file into `upper` just to
     change GID bits.
3. **User namespaces (`hostUsers: false`) and idmapped mounts:**
   - When a pod runs in a user namespace, kubelet populates `Mount.uid_mappings`
     and `Mount.gid_mappings` (matching existing host volume mount behavior).
   - The CRI runtime mounts the overlay with kernel idmapping (`IDMAP` on lower
     and upper mounts, supported on Linux >= 5.19 for `overlayfs` when backing
     filesystems support idmapped mounts).
   - If the host kernel or backing filesystem does not support idmapped overlay
     mounts for a user-namespaced pod requesting `image.writable: true`, the
     runtime MUST fail container creation cleanly with an explicit error rather
     than falling back to unmapped or read-only mounts.
4. **Pod Security Standards (PSS):**
   - `ImageVolume` is already permitted in `baseline` and `restricted` PSS
     profiles. A pod-scoped writable overlay with `ephemeral-storage`
     accounting and no host path exposure preserves the same host-isolation
     properties as `emptyDir`, so no new privileged host capability is granted
     to the container.

### Interaction with Container Checkpointing

Container checkpointing ([KEP-2008][kep-2008] and [KEP-5823][kep-5823]) snapshots
a running container's (or pod's) rootfs writable layer, process state, and
selected local volumes into a checkpoint archive. When a container or pod
mounts a writable image volume:

- **Capturing writable layer state:** During `CheckpointContainer` (and
  pod-level checkpointing), the CRI runtime MUST include the writable image
  volume's `upper` directory (tarred relative to the volume identifier, preserving
  whiteout files and extended attributes/SELinux labels) in the checkpoint
  archive alongside the container's rootfs writable layer—or fail explicitly if
  the runtime's checkpoint format cannot yet capture writable image volume
  layers, rather than silently producing an incomplete checkpoint.
- **Restore semantics:** On restore, the runtime restores the `upper` directory
  for `(pod_sandbox_id, volume_name)` on top of the pinned lower image layers
  before resuming container processes, preserving exact pre-checkpoint
  filesystem state without modifying the lower OCI image.

[kep-2008]: /keps/sig-node/2008-forensic-container-checkpointing
[kep-5823]: /keps/sig-node/5823-pod-level-checkpoint-restore

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

- Update fake CRI runtime / image service test helpers in
  `staging/src/k8s.io/cri-api` and `pkg/kubelet/kuberuntime` to support
  `RuntimeFeatures.WritableImageVolume`, `Mount.VolumeName`,
  `Mount.WritableImage`, `Mount.ImageSizeLimitBytes`, and writable image volume
  storage stats.

##### Unit tests

Unit tests will be added across the touched packages (baseline coverage recorded
when targeting alpha implementation):

- `pkg/apis/core/validation`: `ImageVolumeSource.Writable` and `SizeLimit`
  validation, immutability, and `WritableImageVolume` feature-gate enablement /
  disablement drop-field round-trips.
- `pkg/api/pod`: `DropDisabledPodFields` and `DropDisabledTemplateFields` for
  `WritableImageVolume`.
- `pkg/api/v1/resource`: `ephemeral-storage` request/limit calculations
  accounting for `image.sizeLimit`.
- `pkg/kubelet`: `makeMounts` read-write vs. per-mount `readOnly: true`
  behavior, `subPath`/`subPathExpr` passing, `NodeDeclaredFeatures` discovery,
  and kubelet admission rejection when runtime capability is absent.
- `pkg/kubelet/kuberuntime`: `getImageVolumes` digest pinning across container
  restarts with `pullPolicy: Always`, CRI `Mount` generation, and stats
  aggregation.
- `pkg/kubelet/eviction`: pod eviction when writable image volume usage exceeds
  `sizeLimit` or pod `ephemeral-storage`.

##### Integration tests

- API server integration tests covering `WritableImageVolume` feature gate
  toggling (creation with gate on, update/read with gate off, and rejection
  of invalid `sizeLimit` when `writable` is false/unset).
- Scheduler integration tests verifying `NodeDeclaredFeatures` prevents
  scheduling `image.writable: true` pods onto nodes not advertising
  `WritableImageVolume`.

##### e2e tests

- `[sig-node]` and `[sig-storage]` node e2e tests (`test/e2e_node`) covering:
  - Mounting an `image` volume with `writable: true`, writing/modifying/deleting
    files, and verifying original image contents remain unchanged for other pods.
  - Persistence of writable layer across container restarts (`RestartPolicy: Always`)
    even with `pullPolicy: Always`.
  - Multi-container sharing (init container writing, main container reading with
    `volumeMount.readOnly: true`; two containers writing; `subPath` sharing).
  - Isolation of two separate writable `image` volumes referencing the same OCI
    image.
  - Admission rejection on runtimes not advertising `writable_image_volume`.
  - `ephemeral-storage` accounting and `sizeLimit` eviction.
  - User namespaces (`hostUsers: false`), `fsGroup`, and SELinux labeling
    scenarios on supported nodes.
  - CRI conformance (`critest`) tests for writable `Mount.image` and cleanup on
    `RemovePodSandbox`.

### Graduation Criteria

#### Alpha

- Feature implemented behind the `WritableImageVolume` feature gate (default
  `false`).
- CRI API updates (`RuntimeFeatures.writable_image_volume` and `Mount` fields)
  landed in `k8s.io/cri-api` and implemented in at least CRI-O and containerd
  (or one reference CRI runtime with `critest` coverage).
- Unit, integration, and `test/e2e_node` tests covering core writable mount,
  digest pinning, multi-container sharing, `subPath`, and capability gating.

#### Beta

- `WritableImageVolume` feature gate enabled by default (`true`).
- Both CRI-O and containerd ship full support including split `imagefs`
  accounting, `sizeLimit` eviction, SELinux, `fsGroup`, and user-namespace
  idmapped overlay mounts.
- Container checkpointing integration defined and tested with CRI runtimes.
- Node e2e tests running regularly and flake-free on TestGrid.
- All PRR Beta monitoring, scalability, and troubleshooting requirements met.

#### GA

- At least two releases in Beta with positive production feedback and no
  unresolved bugs or scalability regressions.
- All known issues from Beta feedback resolved.
- Conformance / node e2e stability verified over a minimum two-week window.
- `WritableImageVolume` feature gate locked to `true` and scheduled for removal
  per feature-gate lifecycle policy.

#### Deprecation

- Not applicable; this KEP introduces an opt-in extension to `ImageVolumeSource`
  without deprecating existing APIs or flags.

### Upgrade / Downgrade Strategy

- **Upgrade:** Cluster control plane (`kube-apiserver`, `kube-scheduler`) is
  upgraded before worker nodes (`kubelet` and CRI runtime). Pods requesting
  `image.writable: true` are only scheduled to upgraded nodes that advertise
  the `WritableImageVolume` declared feature (verified via CRI `RuntimeFeatures`).
  Existing pods using read-only `image` volumes are completely unaffected.
- **Downgrade:** Disable `WritableImageVolume` on `kube-apiserver`,
  `kube-scheduler`, and `kubelet`. New pods setting `image.writable: true` will
  have the fields dropped at API validation; existing pods already persisted in
  etcd remain valid for status/deletion, and nodes with the runtime feature
  disabled reject new pods requiring writable image volumes at admission.

### Version Skew Strategy

- **Control plane newer than kubelet (up to N-3 kubelet skew):**
  `NodeDeclaredFeatures` ensures the scheduler will not place pods with
  `image.writable: true` onto older kubelets that do not advertise
  `WritableImageVolume`. If a pod bypasses the scheduler (e.g., via `nodeName`
  or static pod), an older kubelet lacking the feature would not know about
  `image.writable`; therefore, during Alpha/Beta, `NodeDeclaredFeatures`
  enforcement and release-note guidance protect scheduled workloads, and
  admission webhooks or kubelet upgrade ordering prevent direct-node skew.
- **Kubelet newer than CRI runtime:**
  Kubelet queries CRI `StatusResponse.features.writable_image_volume`. If the
  runtime returns `false` (older CRI-O / containerd), kubelet neither declares
  `WritableImageVolume` in `Node.status.declaredFeatures` nor admits pods with
  `image.writable: true`.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `WritableImageVolume`
  - Components depending on the feature gate:
    - `kube-apiserver`
    - `kube-scheduler`
    - `kubelet`

###### Does enabling the feature change any default behavior?

No. Existing `ImageVolumeSource` pods without `writable: true` continue to
mount read-only regardless of `volumeMount.readOnly`. Writable layers are only
created when `spec.volumes[*].image.writable` is explicitly set to `true`.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Disabling the `WritableImageVolume` feature gate on `kube-apiserver`,
`kube-scheduler`, and `kubelet` prevents new pods from specifying
`image.writable: true` or `image.sizeLimit` and causes kubelet admission to
reject newly admitted pods that require writable image volumes. Already-running
pods can continue until deleted or evicted, or be recreated without `writable: true`.

###### What happens if we reenable the feature if it was previously rolled back?

Existing pods that were persisted while the gate was previously enabled retain
their `image.writable` and `image.sizeLimit` fields in etcd and can be scheduled
and executed normally once the feature gate and runtime support are re-enabled.

###### Are there any tests for feature enablement/disablement?

Yes. Unit tests in `pkg/apis/core/validation`, `pkg/api/pod`, and
`pkg/kubelet/kubelet_node_declared_features_test.go` verify feature-gate on/off
transitions, field dropping for new objects, preservation on updates of
existing objects, and `NodeDeclaredFeatures` emission.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

During a staggered rollout where some nodes have upgraded CRI runtimes and
others do not, `NodeDeclaredFeatures` restricts scheduling of writable image
volume pods to capable nodes. Already-running pods (including read-only
`ImageVolume` pods) are unaffected. On rollback of `WritableImageVolume`,
existing running pods keep their active mounts until pod termination; new
scheduled pods targeting nodes with the gate disabled fail kubelet admission
cleanly without corrupting node state.

###### What specific metrics should inform a rollback?

- Spikes in `kubelet_image_volume_mounted_errors_total`
- Spikes in `kubelet_evictions` related to `ephemeral-storage`
- Increases in `started_containers_errors_total` for pods using writable
  image volumes

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

To be verified before Beta graduation via unit, integration, and manual/e2e
upgrade/downgrade testing across mixed kubelet/CRI runtime versions.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

Operators can observe the `writable_image_volume_requested_total` kubelet
metric and inspect `pod.spec.volumes[*].image.writable` via the Kubernetes API.

###### How can someone using this feature know that it is working for their instance?

- [x] Events
  - Event Reason: `FailedCreatePodSandBox` / `Failed` / `Evicted` on errors; normal container `Started` event when mount succeeds.
- [x] Other (treat as last resort)
  - Details: `Node.status.declaredFeatures` advertises `WritableImageVolume` on capable nodes, and `Pod.status.volumeStatuses[*].image.imageRef` reports the pinned image digest when `ImageVolumeWithDigest` is enabled.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

Writable image volume mount latency and failure rates should remain comparable
to read-only `ImageVolume` and container rootfs overlay creation (99% of
mounts succeed without runtime mount errors when the image is present locally).

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `image_volume_requested_total`, `image_volume_mounted_succeed_total`, `image_volume_mounted_errors_total`, `writable_image_volume_requested_total`
  - Aggregation method: Rate and ratio of error vs. total requests per node/cluster
  - Components exposing the metric: `kubelet`

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

Per-volume writable overlay disk usage is surfaced through existing pod
`ephemeral-storage` stats and `kubelet_evictions`; dedicated per-volume
writable layer byte counters may be evaluated in Beta if needed.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- **Container Runtime (CRI-O / containerd):**
  - Usage description: Pulls OCI objects, creates/shares pod-scoped overlay
    `upper`/`work` directories, applies security labels/idmaps, reports storage
    stats, and removes writable layers on sandbox deletion.
  - Impact of its outage on the feature: Containers using writable image volumes
    cannot be created or started (same as any container runtime outage).
  - Impact of its degraded performance or high-error rates on the feature:
    Delayed container startup or `ErrImageVolumeMountFailed` errors.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No new periodic API calls. One-time node status update when
`NodeDeclaredFeatures` includes `WritableImageVolume`.

###### Will enabling / using this feature result in introducing new API types?

No new API types; adds two optional fields (`writable` and `sizeLimit`) to
`ImageVolumeSource`.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

Adds at most two small optional fields (`writable`, `sizeLimit`) per writable
image volume in `Pod.spec.volumes` (negligible per-pod size increase, < 50 bytes)
and one short string entry in `Node.status.declaredFeatures`.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Minimal impact on pod startup: mounting an overlay over already-pulled image
layers avoids copying files into `emptyDir`, significantly reducing startup
time compared to the init-container copy workaround.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Disk usage on the node's ephemeral container filesystem increases proportionally
to the bytes written into writable image volumes by pods, bounded by optional
`sizeLimit` and pod `ephemeral-storage` limits/eviction.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

Yes—excessive file creation inside a writable image volume can consume node
disk space or inodes on the ephemeral writable filesystem. This is mitigated by
including writable image volume usage in CRI pod ephemeral storage stats,
enforcing per-volume `sizeLimit` eviction, and isolating writable layers away
from `imagefs`.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

Already-running pods continue using their existing pod-scoped overlays. Static
pods or local container restarts on a node continue using the pinned `image_ref`
and existing `upper` directory without contacting the API server.

###### What are other known failure modes?

- **Unsupported runtime / kernel configuration (e.g., idmapped overlayfs unavailable):**
  - Detection: `Node.status.declaredFeatures` omits `WritableImageVolume`, or
    `kubelet_image_volume_mounted_errors_total` increments and pod events report
    admission or `ErrImageVolumeMountFailed` errors.
  - Mitigations: Ensure pods only target nodes advertising `WritableImageVolume`,
    or remove `writable: true` from affected workloads.
  - Diagnostics: Kubelet logs (`kubelet` / `kuberuntime`) and CRI runtime logs
    at default/V(4) verbosity showing `RuntimeFeatures.writable_image_volume` and
    overlay mount error details.
  - Testing: Covered by kubelet admission unit tests and `e2e_node` failure-mode
    tests.

###### What steps should be taken if SLOs are not being met to determine the problem?

Check `kubelet_image_volume_mounted_errors_total` and `kubelet_evictions`,
inspect pod events (`kubectl describe pod`), verify CRI runtime
`RuntimeFeatures.writable_image_volume` status on affected nodes, and inspect
ephemeral storage capacity on the node's container filesystem.

## Implementation History

- `2026-12-17`: Initial provisional KEP-6527 drafted for `kubernetes/enhancements#6527`.

## Drawbacks

- **Increased CRI and runtime complexity:** Unlike read-only image volumes,
  writable image volumes require container runtimes to manage pod-scoped
  overlay directories, persist them across container restarts, track storage
  usage, handle SELinux/`fsGroup`/idmapping, and include them in checkpointing.
- **Linux overlayfs behavioral edge cases:** Copy-up behavior on metadata updates
  and kernel version requirements for idmapped overlay mounts introduce
  host-kernel dependencies that do not exist for read-only image mounts.

## Alternatives

### Honor `volumeMount.readOnly: false` Without an Explicit `ImageVolumeSource` Field

Under this alternative, `ImageVolume` would become writable automatically
whenever a container omits `volumeMount.readOnly` (since `VolumeMount.ReadOnly`
defaults to `false` in Go/YAML).

- **Rejected because:** Existing `ImageVolume` pods in production omit
  `readOnly` while relying on kubelet forcing `ReadOnly: true`. Changing
  `volumeMount.readOnly: false` to mean "writable" would silently turn existing
  immutable mounts into mutable ones on cluster upgrade, violating backward
  compatibility and PRR default-behavior guarantees. Additionally, older
  kubelets and runtimes would silently mount the volume read-only instead of
  failing closed.

### Per-Mount Writable Layer Instead of Per-Pod-Volume Sharing

Creating an isolated `upper`/`work` directory per container `VolumeMount`
rather than per pod `Volume` would simplify some runtime sharing paths.

- **Rejected because:** It violates standard Kubernetes `Volume` semantics where
  multiple containers (init, sidecar, regular) referencing the same volume name
  share data (e.g., an init container preparing data for the main container).
  Users who want isolated writable copies can declare separate `volumes` entries.

### Init Container Copying `image` Volume into `emptyDir`

The status quo workaround uses a read-only `image` volume and copies its files
into an `emptyDir` in an init container.

- **Rejected because:** It duplicates storage on disk for unmodified files and
  adds high startup latency and I/O overhead for large images.

### Ephemeral `CSI` Driver or Volume Populator

Building a dedicated CSI driver for OCI image overlays.

- **Rejected because:** Container runtimes already pull, unpack, verify, cache,
  and overlay OCI image layers using kubelet's existing `imagePullSecrets` and
  image GC pipeline (KEP-4639). Duplicating image pulling and storage in a CSI
  driver fragments credential handling, image GC, and node disk management.
