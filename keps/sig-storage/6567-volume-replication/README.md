# KEP-6567: Volume Replication

<!--
DRAFT STATUS (2026-12-10)
- Working draft for Data Protection WG / SIG Storage socialization.
- Tracking issue: https://github.com/kubernetes/enhancements/issues/6567
- Split out of the combined Volume Replication and Volume Group Replication
  draft. This KEP covers replication of a single volume only. Replication of
  consistent groups of volumes will be proposed at a later time.
- Informed by an existing out-of-tree prototype (see Summary); this KEP proposes
  a Kubernetes-shaped redesign, not a verbatim upstream of its CRDs.
- Design model: follows VolumeSnapshot (KEP-177). A Class, a namespaced request
  object and a cluster-scoped Content object, dynamic and pre-provisioned
  `source`, `disablePolicy`, and a controller plus sidecar split.
- The replication RPCs are proposed for the CSI specification (see Summary).
- Out of scope (Non-Goal): migration from the existing prototype. It is the
  responsibility of its project and the CSI driver vendors.
- Status: storage-generated status (observed state, destination IDs, sync
  times, message) is on the Content objects only. Namespaced objects carry the
  binding, observedGeneration and a copy of the conditions.
- Open items are marked UNRESOLVED in the text.
-->

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Storage API requirements (from multi-vendor experience)](#storage-api-requirements-from-multi-vendor-experience)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1 - Protect a single volume](#story-1---protect-a-single-volume)
    - [Story 2 - Fail over after site loss](#story-2---fail-over-after-site-loss)
    - [Story 3 - Fail back / reprotect](#story-3---fail-back--reprotect)
    - [Story 4 - Adopt existing replicated volumes](#story-4---adopt-existing-replicated-volumes)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Volume Replication lifecycle](#volume-replication-lifecycle)
  - [Replication state transitions](#replication-state-transitions)
  - [Destination info](#destination-info)
  - [Status conditions](#status-conditions)
  - [Secrets](#secrets)
  - [API Definitions](#api-definitions)
    - [VolumeReplicationClass](#volumereplicationclass)
    - [VolumeReplication](#volumereplication)
    - [VolumeReplicationContent](#volumereplicationcontent)
    - [Shared types](#shared-types)
  - [Example YAML (provisional)](#example-yaml-provisional)
  - [Controller and sidecar split](#controller-and-sidecar-split)
  - [CSI replication RPCs (proposed)](#csi-replication-rpcs-proposed)
    - [<code>EnableVolumeReplication</code>, <code>DisableVolumeReplication</code>, <code>GetVolumeReplicationInfo</code>, <code>GetReplicationDestinationInfo</code>](#enablevolumereplication-disablevolumereplication-getvolumereplicationinfo-getreplicationdestinationinfo)
    - [<code>PromoteVolume</code>, <code>DemoteVolume</code>, <code>ResyncVolume</code>](#promotevolume-demotevolume-resyncvolume)
  - [Driver contract and known gaps](#driver-contract-and-known-gaps)
  - [Test Plan](#test-plan)
  - [Graduation Criteria](#graduation-criteria)
  - [Upgrade / Downgrade Strategy](#upgrade--downgrade-strategy)
  - [Version Skew Strategy](#version-skew-strategy)
- [Production Readiness Review Questionnaire](#production-readiness-review-questionnaire)
- [Implementation History](#implementation-history)
- [Drawbacks](#drawbacks)
- [Alternatives](#alternatives)
  - [1. Do nothing / keep the out-of-tree prototype](#1-do-nothing--keep-the-out-of-tree-prototype)
  - [2. Relationship-first API (mappings + actions)](#2-relationship-first-api-mappings--actions)
  - [3. Snapshot-only DR](#3-snapshot-only-dr)
  - [4. Per-vendor CRDs forever](#4-per-vendor-crds-forever)
  - [5. Volume Replication without a Content object](#5-volume-replication-without-a-content-object)
- [Infrastructure Needed (Optional)](#infrastructure-needed-optional)
<!-- /toc -->

## Release Signoff Checklist

Items marked with (R) are required *prior to targeting to a milestone / release*.

- [ ] (R) Enhancement issue in release milestone, which links to KEP dir in [kubernetes/enhancements](https://git.k8s.io/enhancements) (not the initial KEP PR)
- [ ] (R) KEP approvers have approved the KEP status as `implementable`
- [ ] (R) Design details are appropriately documented
- [ ] (R) Test plan is in place
- [ ] (R) Graduation criteria is in place
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website](https://git.k8s.io/website)
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

## Summary

This KEP proposes a Kubernetes API for **storage-level volume replication** so
Disaster Recovery (DR) and data-protection tooling can declare and manage
replication of a persistent volume across storage peers in a vendor-neutral way.

**Volume Replication** replicates a single volume: `VolumeReplicationClass`
(cluster-scoped), `VolumeReplication` (namespaced) and `VolumeReplicationContent`
(cluster-scoped). It follows the same Class + namespaced request + Content
design as [KEP-177 Volume Snapshot](../177-volume-snapshot/README.md).

Replication of several volumes consistently is a separate, equally important
proposal: [Volume Group Replication](../00000-volume-group-replication/README.md).
The two KEPs are designed together and share the same design pattern, controller
and sidecar, but each can be read and reviewed on its own.

The design is **informed by** the existing
[CSI-Addons](https://github.com/csi-addons/kubernetes-csi-addons) prototype and
[CSI-Addons replication specification](https://github.com/csi-addons/spec/tree/main/replication),
but is **not** a lift-and-shift of today's
`replication.storage.openshift.io` CRDs. The Kubernetes API group, field model,
and controller/sidecar packaging must meet SIG Storage norms.

The CSI-Addons volume replication RPCs (including
`GetReplicationDestinationInfo`) are **proposed for inclusion in the CSI
specification** in
[container-storage-interface/spec#616](https://github.com/container-storage-interface/spec/pull/616),
so that drivers implement replication through CSI itself. This KEP depends on
that proposal. CSI-Addons is a prototype and a source of design input only:
**the final solution does not depend on CSI-Addons**. It needs neither the CSI-Addons
sidecar, controller or CRDs nor the CSI-Addons gRPC service.

Migration from CSI-Addons to these APIs is out of scope. It is the responsibility
of the CSI-Addons project and the CSI driver vendors.

<<[UNRESOLVED owning-sig / reviewers]>>
Sponsoring SIG is intended to be SIG Storage, with review through the
Data Protection Working Group. Reviewers and approvers are TBD.
<<[/UNRESOLVED]>>

## Motivation

Day-1 storage (provision, attach, mount) is well supported in Kubernetes. Day-2
data protection for stateful workloads that need **near-real-time,
crash-consistent replication across sites** is not.

Operators today face fragmented options:

- Vendor-specific CRDs and workflows (for example NetApp Trident's
  `TridentMirrorRelationship`).
- Snapshot + restore pipelines that provide
  point-in-time copies but are not a substitute for continuous storage
  replication with promote/demote/resync semantics.
- Community prototypes, which work in production-adjacent deployments but
  use a non-vendor-neutral API group and underspecified driver contracts.

Without a SIG Storage-owned API:

- DR orchestrators must integrate per vendor.
- Storage vendors invent incompatible CRDs for the same concepts
  (primary/secondary role, resync).
- Cross-vendor behavior (failover when the peer storage backend is gone, resync
  direction, secondary-side status, destination volume cleanup) diverges in
  ways that are invisible at the Kubernetes API layer.

### Storage API requirements (from multi-vendor experience)

These are requirements on the **storage API and driver contract**, independent
of any one orchestrator:

1. **Explicit replication role.** Local volumes must be able to express desired
   role: source (`primary`), sink (`secondary`), or resynchronization
   (`resync`), with status that consumers can gate workload restore on.
2. **Secondary-side observability.** When the primary site is unavailable,
   operators must still obtain useful replication/destination information from
   the surviving side.
3. **Deterministic role transitions.** Promote, demote, and resync must have
   defined success/failure semantics across drivers.
4. **Failover without peer dependency for data readiness.** Completing local
   promotion / making data usable must not require the dead peer to acknowledge
   reprotect or reverse replication.
5. **Cleanup and lifecycle clarity.** Disabling replication must define whether
   secondary volumes are retained or deleted, and how Kubernetes objects relate
   to the replication relationship on the storage backend.
6. **Topology-safe restore.** Static provisioning / adoption of replicated
   volumes on the surviving cluster must not leave workloads unschedulable due
   to stale node affinity from the failed site.

### Goals

- Define a Kubernetes API for **Volume Replication**, owned by SIG Storage.
- Follow the established storage API pattern of VolumeSnapshot: Class +
  namespaced request + cluster-scoped Content, with a `source` that is either
  dynamic or pre-provisioned, a `disablePolicy`, and a controller + sidecar
  split.
- Support pre-provisioned (static) adoption of existing replicated volumes
  through `VolumeReplicationContent` objects.
- Keep a `replicationState`-style role model (`primary` / `secondary` /
  `resync`) unless SIG review requires a different control surface.
- Document a **driver contract** at the Kubernetes-API level. The replication
  RPCs it relies on are proposed for inclusion in the CSI specification as a
  parallel track in
  [CSI spec PR #616](https://github.com/container-storage-interface/spec/pull/616),
  derived from the prototype's replication RPCs (this KEP does not itself
  finalize RPC order-of-operations).
- Remove the need for out-of-tree replication components: once the replication
  RPCs are part of CSI, the Kubernetes replication API, controller and sidecar
  are all that is required.
- Enable multiple storage vendors and DR orchestrators to target one API.

### Non-Goals

- Replication of consistent groups of volumes. It is proposed in the separate
  [Volume Group Replication](../00000-volume-group-replication/README.md) KEP.
- Network fencing, space reclamation, encryption key rotation, or volume
  condition reporting (remain outside this KEP and are not part of the
  replication proposal).
- A multi-cluster control plane or peer-cluster discovery API (higher-level
  orchestrators own cross-cluster workflow; this KEP is per-cluster storage API).
- Application-consistent freeze/thaw hooks (SIG Node / Apps territory).
- Replacing VolumeSnapshot; replication complements it.
- Finalizing every CSI RPC semantic edge case inside this document (see
  [Driver contract and known gaps](#driver-contract-and-known-gaps)).
- Migration from existing out-of-tree replication APIs to this API. Migration
  is the responsibility of the projects providing them and of the CSI driver
  vendors.

## Proposal

Introduce out-of-tree (alpha) CRDs and a controller + CSI sidecar path that
vendors implement, patterned after the snapshot APIs.

| Resource | Scope | Role | Snapshot analogue |
| --- | --- | --- | --- |
| VolumeReplicationClass | Cluster | Driver + opaque parameters + disable policy | VolumeSnapshotClass |
| VolumeReplication | Namespaced | User intent: source PVC, desired `replicationState`, class ref | VolumeSnapshot |
| VolumeReplicationContent | Cluster | Binding to the namespaced object + CSI volume handle | VolumeSnapshotContent |

Desired `replicationState` (working vocabulary, inherited from prototype
experience):

- `primary` - enables replication and promotes the local volumes to be the
  replication source.
- `secondary` - demotes the local volumes to receive replicated data, and
  resyncs them if they are out of sync.
- `resync` - resyncs the local volumes so they are brought back into a
  consistent replicating relationship after a role change or interruption.

The observed role is reported separately in the `status.state` of the Content
object (`Primary`, `Secondary`, `Unknown`); `resync` is an operation and is
reported through conditions, not as an observed state.

<<[UNRESOLVED API redesign with SIG Storage]>>
Exact field names, status conditions, whether `resync` remains a
`replicationState` vs an action, API group (`storage.k8s.io` vs another
Kubernetes-owned group). The intent is a Kubernetes-native
redesign informed by the prototype, not a verbatim CRD move from the prototype.
<<[/UNRESOLVED]>>

### User Stories

#### Story 1 - Protect a single volume

As a cluster admin, I create a VolumeReplication that references a
VolumeReplicationClass for my CSI driver and a PVC, and set
`replicationState: primary` so the storage system replicates the volume to a
peered system consumed by another cluster.

#### Story 2 - Fail over after site loss

As a DR operator on the surviving cluster, I create or update VolumeReplication
objects to `primary` so the driver promotes local replicas. Workload restore can
proceed when the API reports data readiness **without** requiring the failed
site's storage backend to complete reverse protection.

#### Story 3 - Fail back / reprotect

As a DR operator, after the original site returns, I drive `resync` then role
flips so replication runs in the desired direction again, with status that
distinguishes "locally usable" from "protected to peer."

#### Story 4 - Adopt existing replicated volumes

As a DR operator on the surviving cluster, I create a VolumeReplicationContent
that references an existing replication on the storage system, identified by its
volume handle, then create a VolumeReplication that points to it, so existing
replicated volumes get a Kubernetes representation without being re-created.

### Notes/Constraints/Caveats

- Peer cluster identity and orchestration stay outside this API.
- Vendor-specific parameters belong in Class `parameters`. Keys with the
  reserved `csi.storage.k8s.io/` prefix are owned by the Kubernetes API and are
  not passed to the driver (see [Secrets](#secrets)).
- Alpha implementation is expected out-of-tree (CRDs + controller + sidecar),
  similar to external snapshotter history.
- Dependency: the CSI replication RPCs proposed in
  [CSI spec PR #616](https://github.com/container-storage-interface/spec/pull/616).
  The controller and sidecar can only call a driver once those RPCs are part of
  a CSI specification release, so this KEP follows the outcome of that review.
- The API group of the existing prototype (`replication.storage.openshift.io`)
  is not vendor-neutral and must not be the upstream group.

### Risks and Mitigations

| Risk | Mitigation |
| --- | --- |
| Driver semantic divergence (same RPC, different meaning) | Replication RPCs proposed to the CSI specification with normative sequences; KEP lists known gaps; alpha graduation requires at least two independent drivers behaving per documented sequences |
| Scope too large (VR + CSI + packaging) | VR follows the VolumeSnapshot pattern and reuses one controller and sidecar; RPC details not blocked on this KEP text |
| Conflict with vendor-native CRDs (e.g. Trident TMR) | Document as Alternative; allow Class parameters to wrap vendor features without forking the core API |
| Mistaken for multi-cluster API | Non-goal; document orchestrator boundary clearly |
| Security of replication secrets / sidecar auth | Secrets are referenced from the Class by name and namespace (see Secrets); sidecar RBAC requirements in Design Details (TBD) |

## Design Details

<<[UNRESOLVED design details]>>
The API definitions, lifecycle sections and controller/sidecar split below follow
the snapshot KEP and are provisional until aligned with SIG Storage. RBAC for
the controller and sidecar, and the packaging and repository home of the
components, are not yet specified.
<<[/UNRESOLVED]>>

### Volume Replication lifecycle

Modeled on the VolumeSnapshot lifecycle in
[KEP-177](../177-volume-snapshot/README.md).

**Dynamic provisioning**

- Admin creates a VolumeReplicationClass.
- User creates a VolumeReplication with `source.persistentVolumeClaimName`, the
  class name and the desired `replicationState`.
- The replication controller creates a VolumeReplicationContent bound to the
  VolumeReplication (`volumeReplicationRef`, `boundVolumeReplicationContentName`).
- The CSI sidecar sees the Content and calls the driver to enable replication
  and set the requested role, then records the observed state in the Content
  status. Storage-generated status lives on the Content only.
- The replication controller copies the Content conditions to the
  VolumeReplication status.

**Pre-provisioned**

- Admin creates a VolumeReplicationContent with `source.volumeHandle` set to a
  volume that is already replicated on the storage system, and
  `volumeReplicationRef` naming the VolumeReplication.
- User creates a VolumeReplication with `source.volumeReplicationContentName`.

**Role change**

- Changing `spec.replicationState` on the VolumeReplication is propagated to the
  Content, and the sidecar invokes the corresponding promote / demote / resync
  operation. Ordering and failure semantics are governed by the driver contract
  (see [Driver contract and known gaps](#driver-contract-and-known-gaps)).

**Deletion**

- Finalizers on VolumeReplication and VolumeReplicationContent mirror the
  snapshot design.
- With `disablePolicy: Disable`, the sidecar disables replication on the storage
  system according to the driver contract (including what happens to the
  secondary volume) before finalizers are removed.
- With `disablePolicy: Retain`, the Kubernetes objects are removed but the
  replication relationship / secondary volume on the storage system remain.

### Replication state transitions

The desired `spec.replicationState` (`primary`, `secondary`, `resync`) drives the
observed `status.state` (`Primary`, `Secondary`, `Unknown`) of a volume on one
cluster, reported on its VolumeReplicationContent. `resync` is an operation, so
it has no observed state of its own: it is reported through the `Resyncing`
condition and the volume returns to `Secondary` when it completes.

```mermaid
stateDiagram-v2
    [*] --> Unknown: volume replication created
    Unknown --> Primary: desired primary, enable and promote
    Unknown --> Secondary: desired secondary, enable and demote
    Primary --> Secondary: desired secondary, demote
    Secondary --> Primary: desired primary, promote
    Secondary --> Secondary: desired resync, Resyncing condition until complete
    Primary --> [*]: volume replication deleted, per disablePolicy
    Secondary --> [*]: volume replication deleted, per disablePolicy
```

The sequence below shows how an orchestrator, which stays outside this API, uses
those transitions for a failover to site B after the loss of site A, and for the
failback once site A is back. Each step is a change of `spec.replicationState`
for the volume in the named cluster.

```mermaid
sequenceDiagram
    participant A as Cluster A
    participant B as Cluster B

    Note over A,B: Steady state, A replicates to B
    A->>A: desired primary, state Primary
    B->>B: desired secondary, state Secondary

    Note over A: Site A is lost
    B->>B: desired primary, promote even though A is unreachable
    Note over B: state Primary, workload restored from B

    Note over A: Site A returns, still believes it is Primary
    A->>A: desired secondary, demote
    A->>A: desired resync, Resyncing until complete
    Note over A: state Secondary, replicated from B

    Note over A,B: Failback, planned move of the workload to A
    B->>B: desired secondary, demote
    A->>A: desired primary, promote
    B->>B: desired resync, Resyncing until complete
    Note over A,B: Steady state again, A replicates to B
```

The diagrams are illustrative. The order of operations, how the sidecar uses the
CSI `force` flag of `PromoteVolume` when the peer is unreachable, and the valid
state machine for promote, demote and resync are governed by the driver
contract and are still open (see
[Driver contract and known gaps](#driver-contract-and-known-gaps)).

### Destination info

Some storage providers use different volume IDs on the source and destination
sides of a replication relationship. Following the
`GetReplicationDestinationInfo` design:

- The driver advertises an optional capability
  (`GET_REPLICATION_DESTINATION_INFO`). Drivers whose source and destination IDs
  are always identical do not need it.
- VolumeReplicationContent reports `status.destinationVolumeID`. The
  namespaced VolumeReplication only signals readiness through the
  `DestinationInfoAvailable` condition.
- `DestinationInfoAvailable` is True when destination info is complete and
  current, and False while it is pending or stale. If the capability is not
  supported the condition is absent and consumers use the source ID as the
  destination ID.
- The storage provider MUST return symmetric mappings: after failover, the new
  primary reports the original primary's IDs as its destination.
- Consumers read the destination handles from the Content and use them to
  create PVs, PVCs and a pre-provisioned Content on the surviving cluster
  during failover (see Story 4).

<<[UNRESOLVED secondary-side destination info]>>
In the prototype, destination info is read on the primary and stored by the DR
orchestrator for use at failover. Requirement 2 asks for useful information from
the surviving side when the primary is gone. Define whether the secondary can
also report it (and how), or whether orchestrators must cache it.
<<[/UNRESOLVED]>>

### Status conditions

Status conditions follow the prototype and are provisional:

| Condition type | Meaning |
| --- | --- |
| `Completed` | The requested role operation (promote, demote) was fulfilled |
| `Degraded` | The volume is degraded |
| `Resyncing` | A resync is in progress |
| `Validated` | Prerequisites for the requested operation were met |
| `Replicating` | Data is being replicated to the peer |
| `DestinationInfoAvailable` | Destination info is complete and current (see [Destination info](#destination-info)) |

The sidecar sets the conditions on the Content. The replication controller
copies them to the namespaced request object, so that readiness can be read
without access to the cluster-scoped Content. Everything else generated by the
storage system is on the Content only.

Reasons used by the prototype include `Promoted`, `Demoted`, `FailedToPromote`,
`FailedToDemote`, `Healthy`, `VolumeDegraded`, `ResyncTriggered`,
`FailedToResync`, `NotResyncing`, `PrerequisiteMet`, `PrerequisiteNotMet`,
`Replicating`, `NotReplicating`, `DestinationInfoUpdated`,
`DestinationInfoPending` and `FailedToGetDestinationInfo`.

<<[UNRESOLVED condition types]>>
Final condition types and reasons, and how they distinguish "locally usable"
from "protected to peer", need SIG review.
<<[/UNRESOLVED]>>

### Secrets

Replication operations may need credentials for the storage backend. As with
`VolumeSnapshotClass` (`csi.storage.k8s.io/snapshotter-secret-name` and
`csi.storage.k8s.io/snapshotter-secret-namespace`), the Secret is referenced by
name and namespace in the Class `parameters`, using keys with the reserved
`csi.storage.k8s.io/` prefix:

| Class | Parameter keys |
| --- | --- |
| VolumeReplicationClass | `csi.storage.k8s.io/replication-secret-name`, `csi.storage.k8s.io/replication-secret-namespace` |

- The controller and sidecar resolve the Secret and pass its contents to the
  driver in the replication RPCs. The reserved keys themselves are not passed to
  the driver.
- Both keys of a pair must be set together; if neither is set no Secret is
  passed.
- The sidecar needs RBAC to read the referenced Secrets.

<<[UNRESOLVED secrets]>>
Whether templating (as for StorageClass secret parameters) is supported, and
whether separate keys are needed for different operations (for example reading
destination info), is open.
<<[/UNRESOLVED]>>

### API Definitions

All types below are provisional; API group is TBD.

#### VolumeReplicationClass

```go
type VolumeReplicationClass struct {
        metav1.TypeMeta
        // +optional
        metav1.ObjectMeta

        // Driver is the driver expected to handle this VolumeReplicationClass.
        // This value may not be empty.
        Driver string

        // Parameters hold parameters for the driver.
        // These values are opaque to the system and are passed directly
        // to the driver, except for keys with the reserved
        // csi.storage.k8s.io/ prefix, which are consumed by the controller and
        // sidecar (see Secrets). The keys
        // csi.storage.k8s.io/replication-secret-name and
        // csi.storage.k8s.io/replication-secret-namespace identify the Secret
        // holding the credentials for replication operations.
        // +optional
        Parameters map[string]string

        // DisablePolicy determines whether replication is disabled on the
        // storage system (the relationship and the secondary volume are
        // removed, per driver contract) or retained when the
        // VolumeReplicationContent is deleted. Required.
        DisablePolicy DisablePolicy
}

// DisablePolicy describes what happens to the volume on the storage system
// when a replication content is released.
type DisablePolicy string

const (
        // VolumeReplicationContentDisable means replication is disabled and the
        // replication relationship (and the secondary volume, per driver
        // contract) will be removed from the storage system on release from its
        // VolumeReplication.
        VolumeReplicationContentDisable DisablePolicy = "Disable"

        // VolumeReplicationContentRetain means the volume will be left in its
        // current state on release from its VolumeReplication.
        VolumeReplicationContentRetain DisablePolicy = "Retain"
)
```

#### VolumeReplication

```go
// VolumeReplication is a user's request for replicating a volume.
type VolumeReplication struct {
        metav1.TypeMeta
        // +optional
        metav1.ObjectMeta

        // Spec defines the desired characteristics of replication requested by
        // a user.
        Spec VolumeReplicationSpec

        // Status represents the latest observed state of the replication.
        // +optional
        Status *VolumeReplicationStatus
}

type VolumeReplicationSpec struct {
        // Source specifies where replication is configured from.
        // Required.
        Source VolumeReplicationSource

        // VolumeReplicationClassName may be left nil to indicate that
        // the default class will be used.
        // Empty string is not allowed for this field.
        // +optional
        VolumeReplicationClassName *string

        // ReplicationState is the desired role of the local volume:
        // primary, secondary or resync.
        // Required.
        ReplicationState ReplicationState
}

// Exactly one of its members MUST be specified.
type VolumeReplicationSource struct {
        // PersistentVolumeClaimName specifies the name of the PVC to replicate.
        // Used for dynamic provisioning.
        // This field is immutable.
        // +optional
        PersistentVolumeClaimName *string

        // VolumeReplicationContentName specifies the name of a pre-existing
        // VolumeReplicationContent representing an existing replication.
        // This field is immutable.
        // +optional
        VolumeReplicationContentName *string
}

type VolumeReplicationStatus struct {
        // +optional
        BoundVolumeReplicationContentName *string

        // Conditions are a copy of the conditions of the bound
        // VolumeReplicationContent, maintained by the replication controller, so
        // that readiness (for example "locally usable" versus "protected to
        // peer") can be seen without access to the cluster-scoped content.
        // See Status conditions.
        // +optional
        Conditions []metav1.Condition

        // ObservedGeneration is the last generation the controller acted on.
        // +optional
        ObservedGeneration int64
}
```

#### VolumeReplicationContent

```go
type VolumeReplicationContent struct {
        metav1.TypeMeta
        // +optional
        metav1.ObjectMeta

        Spec VolumeReplicationContentSpec
        // +optional
        Status *VolumeReplicationContentStatus
}

type VolumeReplicationContentSpec struct {
        // VolumeReplicationRef specifies the VolumeReplication object to which
        // this content is bound. Required.
        VolumeReplicationRef core_v1.ObjectReference

        // Required.
        DisablePolicy DisablePolicy

        // Required.
        Driver string

        // This field may be unset for pre-provisioned replications.
        // For dynamic provisioning, this field must be set.
        // +optional
        VolumeReplicationClassName *string

        // ReplicationState is the desired role, propagated from the
        // VolumeReplication. Required.
        ReplicationState ReplicationState

        // Required.
        Source VolumeReplicationContentSource
}

type VolumeReplicationContentSource struct {
        // VolumeHandle is the CSI volume handle of the volume to replicate.
        // For dynamic provisioning it is derived from the PVC. For
        // pre-provisioned content it is the handle of a volume that is already
        // replicated, as it exists on this storage side. This field is
        // immutable. Required.
        VolumeHandle string
}

type VolumeReplicationContentStatus struct {
        // State is the role observed on the storage system.
        // +optional
        State *State

        // Message carries a human-readable detail for the latest operation.
        // +optional
        Message *string

        // DestinationVolumeID is the volume ID on the destination/target side.
        // Set when the driver supports GET_REPLICATION_DESTINATION_INFO and
        // reports a destination ID different from the source ID.
        // +optional
        DestinationVolumeID *string

        // +optional
        LastStartTime *metav1.Time
        // +optional
        LastCompletionTime *metav1.Time
        // +optional
        LastSyncTime *metav1.Time
        // +optional
        LastSyncBytes *int64
        // +optional
        LastSyncDuration *metav1.Duration

        // Conditions report status, including DestinationInfoAvailable.
        // +optional
        Conditions []metav1.Condition
}
```

#### Shared types

```go
// ReplicationState is the desired role requested by the user.
// +enum=primary;secondary;resync
type ReplicationState string

const (
        // ReplicationStatePrimary enables replication and promotes the
        // volume to primary.
        ReplicationStatePrimary   ReplicationState = "primary"

        // ReplicationStateSecondary demotes the volume to secondary
        // and resyncs it if it is out of sync.
        ReplicationStateSecondary ReplicationState = "secondary"

        // ReplicationStateResync resyncs the volume.
        ReplicationStateResync    ReplicationState = "resync"
)

// State is the role currently observed on the storage system. It is a
// separate type from ReplicationState: "resync" is an operation, not an
// observable role, and State can be Unknown.
type State string

const (
        StatePrimary   State = "Primary"
        StateSecondary State = "Secondary"
        StateUnknown   State = "Unknown"
)
```

Storage-generated status (observed `State`, destination IDs, sync times and
`Message`) is reported on the Content objects only. The namespaced objects carry
the binding, `ObservedGeneration` and a copy of the Content `Conditions`.
Failures and progress are reported through `Message` and `Conditions` (see
[Status conditions](#status-conditions)); there is no snapshot-style
`Error` field.

### Example YAML (provisional)

```yaml
apiVersion: replication.storage.k8s.io/v1alpha1  # final group TBD
kind: VolumeReplicationClass
metadata:
  name: example-vrc
driver: example.csi.driver
disablePolicy: Retain
parameters:
  csi.storage.k8s.io/replication-secret-name: replication-secret
  csi.storage.k8s.io/replication-secret-namespace: replication-system
  # vendor-specific parameters are passed to the driver as-is
  schedulingInterval: 15m
---
apiVersion: replication.storage.k8s.io/v1alpha1
kind: VolumeReplication
metadata:
  name: app-vol-0
  namespace: app
spec:
  volumeReplicationClassName: example-vrc
  replicationState: primary          # primary | secondary | resync
  source:
    persistentVolumeClaimName: data-0
```

### Controller and sidecar split

As with external-snapshotter after [KEP-177](../177-volume-snapshot/README.md):

- A **replication controller** watches VolumeReplication, VolumeReplicationContent
  and VolumeReplicationClass. It creates Content objects from namespaced
  requests, binds them, and copies Content conditions back.
- A **CSI replication sidecar** watches Content and Class objects for its driver
  and calls the driver. It owns the observed state.
- The same controller and sidecar are intended to serve group replication, an
  enhancement planned for later addition.

The controller and sidecar are Kubernetes-CSI components. Their repository home
and release process are open (see Infrastructure Needed).

### CSI replication RPCs (proposed)

The RPCs below are taken from the prototype's replication specification and are
**proposed** for inclusion in the CSI specification in
[CSI spec PR #616](https://github.com/container-storage-interface/spec/pull/616)
(alpha RPCs for volume replication), which is a dependency of this KEP. **They
are not final.** Names, fields, capabilities and error semantics may change
during review of that proposal, and this section will be updated to follow it.

#### `EnableVolumeReplication`, `DisableVolumeReplication`, `GetVolumeReplicationInfo`, `GetReplicationDestinationInfo`

These RPCs are alpha and are advertised through separate controller
capabilities: `ENABLE_DISABLE_VOLUME_REPLICATION` for `EnableVolumeReplication`
and `DisableVolumeReplication`, `GET_VOLUME_REPLICATION_INFO` for
`GetVolumeReplicationInfo`, and `GET_REPLICATION_DESTINATION_INFO` for
`GetReplicationDestinationInfo`. The CO SHOULD check the
`ControllerGetCapabilities` response before calling any of them; a plugin is
not required to implement an RPC for which it does not advertise the
capability.

A typical sequence for a volume `volume_id` is:

1. The CO calls `EnableVolumeReplication` to start replicating the volume.
2. If the plugin supports `GET_REPLICATION_DESTINATION_INFO`, the CO calls
   `GetReplicationDestinationInfo` to learn the volume ID of the replica on the
   remote cluster.
   The destination details MAY not be available while replication is still
   being established; the plugin then returns `UNAVAILABLE` and the CO SHOULD
   retry with exponential back off.
3. While replication is enabled, the CO MAY call `GetVolumeReplicationInfo` on
   the primary volume to monitor the last sync and the replication status.
4. The CO calls `DisableVolumeReplication` to stop replicating the volume.

`EnableVolumeReplication` and `DisableVolumeReplication` MUST be idempotent.
If one of these calls times out or fails and the CO does not know whether the
operation succeeded, the CO MAY call it again with the same arguments.

The optional `destination_volume_id` field of `EnableVolumeReplication` and
`DisableVolumeReplication` identifies the destination volume the volume is
replicated to.
The CO sets it only when that destination volume was pre-created; otherwise the
CO leaves it empty.

`GetVolumeReplicationInfo` is only valid on a promoted (primary) volume;
otherwise the plugin returns `FAILED_PRECONDITION`. `GetVolumeReplicationInfo`
and `GetReplicationDestinationInfo` are read-only and do not change the
replication state.

#### `PromoteVolume`, `DemoteVolume`, `ResyncVolume`

These RPCs are alpha and are advertised through the
`PROMOTE_DEMOTE_RESYNC_VOLUME` controller capability. The CO SHOULD check the
`ControllerGetCapabilities` response before calling any of them. They operate
on a volume for which replication has been enabled; otherwise the plugin
returns `FAILED_PRECONDITION`.

These RPCs are for replication methods in which one storage system acts as the
replication source and another storage system acts as the replication
destination. `PromoteVolume` makes the volume on the storage system it is
called on the replication source (primary), so that it can be used by a
workload. `DemoteVolume` makes the volume on the storage system it is called
on a replication destination (secondary). `DemoteVolume` and `ResyncVolume`
interactions switch the roles of the two storage systems: after the former
destination has been promoted, the former source is demoted and resynchronized,
and from then on it acts as the replication destination.

A typical failover sequence for a replicated volume is:

1. To move the workload, the CO calls `DemoteVolume` on the volume on the
   current replication source (if it is reachable) and `PromoteVolume` on the
   volume on the current replication destination. The former destination
   becomes the replication source and the former source becomes the replication
   destination. The optional `force` flag is intended for the case where the
   peer cannot be reached and the plugin would otherwise fail the call with
   `FAILED_PRECONDITION`.
2. After a failover, the CO calls `ResyncVolume` on the demoted volume, which
   is now the replication destination. While `ready` in the response is
   `false` the CO SHOULD reissue `ResyncVolume` until it becomes `true`.

`PromoteVolume`, `DemoteVolume` and `ResyncVolume` MUST be idempotent. If one
of these calls times out or fails and the CO does not know whether the
operation succeeded, the CO MAY call it again with the same arguments.

The optional `destination_volume_id` field of `ResyncVolume` identifies the
destination volume the volume is replicated to. The CO sets it only when that
destination volume was pre-created; otherwise the CO leaves it empty.

`ResyncVolume` is only valid on a demoted volume; otherwise the plugin returns
`FAILED_PRECONDITION`.

### Driver contract and known gaps

**Split of responsibility (agreed direction for this draft):**

- **This KEP** defines Kubernetes APIs, status/readiness signals consumers need,
  and high-level expectations on drivers.
- **The CSI specification** will define the replication RPC request/response
  semantics and normative operation sequences. The volume replication RPCs of
  the prototype, including `GetReplicationDestinationInfo` and its
  `GET_REPLICATION_DESTINATION_INFO` capability, are proposed for inclusion
  there in
  [CSI spec PR #616](https://github.com/container-storage-interface/spec/pull/616) as a
  parallel track.

**Known gaps that alpha must not pretend are solved** (non-exhaustive):

- Order of operations for failover / relocate / enable / disable is
  underspecified today.
- `Resync` semantics differ across drivers (e.g. pull-like vs push-like
  behavior).
- Valid state machines for promote/demote/disable are not uniformly enforced.
- Replication info / destination details on the secondary side are incomplete
  or failing in some drivers precisely when the primary site is gone.
- Secondary volume cleanup when replication is disabled is asymmetric across
  storage backends.
- Topology / node affinity for statically provisioned failover volumes needs a
  defined story.

### Test Plan

TBD. Alpha will require unit tests for controllers, integration tests with a
mock CSI replication driver, and e2e covering protect → failover → resync
→ failback.

### Graduation Criteria

TBD (alpha → beta → GA). Expected alpha bar: two independent CSI drivers,
documented driver contract subset, and e2e in Kubernetes test infrastructure
or agreed SIG Storage CI.

### Upgrade / Downgrade Strategy

TBD. Covers upgrade and downgrade of the new APIs, controller and sidecar only.

### Version Skew Strategy

TBD (controller vs sidecar vs driver versions).

## Production Readiness Review Questionnaire

TBD. Note for PRR authors: enablement/rollback for out-of-tree CRDs differs from
in-tree feature gates; the KEP must describe the actual mechanism (CRD install /
controller deploy) rather than assuming a kube-apiserver feature gate.

## Implementation History

- 2026-12-09: Initial draft KEP boilerplate discussed with DP WG
- 2026-12-10: Split from the combined Volume Replication and Volume Group
  Replication draft. This KEP now covers single-volume replication only.

## Drawbacks

- Adds another storage CRD family that operators must learn.
- Risk of premature standardization if driver semantics remain divergent.
- Overlap with vendor-native relationship APIs may confuse users unless
  Alternatives and documentation are clear.

## Alternatives

### 1. Do nothing / keep the out-of-tree prototype

Leaves the most complete open prototype under an OpenShift-grouped API and a
single-org maintainer perception, and keeps replication outside the CSI
specification. Rejected for long-term portability: the intent is for the
replication RPCs to move into CSI so that no out-of-tree component is needed.

### 2. Relationship-first API (mappings + actions)

Sketches such as a vendor-neutral `ReplicationRelationship` with explicit
local/remote PVC mappings and actions (Pause / Reconfigure / Sync / Failover),
and NetApp Trident's shipping `TridentMirrorRelationship` (`volumeMappings`,
`promoted` / `established` / `reestablished`, plus action CRs for sync), put the
**relationship** at the center rather than `replicationState` on a volume
object.

This draft **does not propose** that model. It remains an important
Alternative: strong for SnapMirror-like workflows; less aligned with the
multi-orchestrator `replicationState` ecosystem that informs this KEP. Ideas
(explicit mappings, clearer sync actions) may still influence status and
destination-info fields.

### 3. Snapshot-only DR

Rely solely on VolumeSnapshot + backup/restore. Insufficient for
storage-assisted continuous replication and fast promote semantics many storage
backends already provide.

### 4. Per-vendor CRDs forever

Lowest coordination cost; highest ecosystem fragmentation. Rejected relative to
SIG Storage goals.

### 5. Volume Replication without a Content object

Drop VolumeReplicationContent and keep only Class + namespaced object. Rejected:
it diverges from the VolumeSnapshot pattern, and loses the cluster-scoped
binding needed for pre-provisioned adoption and a disable policy independent of
the namespaced object.

## Infrastructure Needed (Optional)

<<[UNRESOLVED infrastructure]>>
Decide the repository home for the alpha CRDs and controller/sidecar (within
kubernetes-csi), CI, and the process for getting the replication RPCs accepted
into the CSI specification
([CSI spec PR #616](https://github.com/container-storage-interface/spec/pull/616)).
The gRPC contract is intended to move into the CSI specification.
<<[/UNRESOLVED]>>
