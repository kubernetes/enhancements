# KEP-6557: Volume Taints and Tolerations

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1: DR setup with dynamically provisioned secondaries](#story-1-dr-setup-with-dynamically-provisioned-secondaries)
    - [Story 2: DR setup with statically provisioned secondaries](#story-2-dr-setup-with-statically-provisioned-secondaries)
    - [Story 3: Failover](#story-3-failover)
    - [Story 4: The old primary after failover](#story-4-the-old-primary-after-failover)
    - [Story 5: Failback](#story-5-failback)
    - [Story 6: Quarantine and repair](#story-6-quarantine-and-repair)
    - [Story 7: Volume population and restore](#story-7-volume-population-and-restore)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
    - [What tolerating means](#what-tolerating-means)
    - [The PVC field describes provisioning, not current state](#the-pvc-field-describes-provisioning-not-current-state)
    - [Taints gate pods and nothing else](#taints-gate-pods-and-nothing-else)
    - [Shared volumes](#shared-volumes)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API](#api)
    - [PersistentVolume](#persistentvolume)
    - [PersistentVolumeClaim](#persistentvolumeclaim)
    - [Tolerations](#tolerations)
    - [Subresource](#subresource)
    - [Well-known taint keys](#well-known-taint-keys)
  - [Provisioning](#provisioning)
  - [Scheduler](#scheduler)
  - [Kubelet](#kubelet)
  - [A non-tolerating pod waits](#a-non-tolerating-pod-waits)
  - [Eviction controller](#eviction-controller)
    - [Eviction ordering and rate limiting](#eviction-ordering-and-rate-limiting)
  - [Visibility for namespace users](#visibility-for-namespace-users)
  - [A NoAttach effect](#a-noattach-effect)
  - [kubectl](#kubectl)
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
  - [Reuse pod.spec.tolerations](#reuse-podspectolerations)
  - [Per-volume tolerations](#per-volume-tolerations)
  - [Orchestrator discipline](#orchestrator-discipline)
  - [Admission webhook and a PVC annotation](#admission-webhook-and-a-pvc-annotation)
  - [Reject non-tolerating pods](#reject-non-tolerating-pods)
  - [ValidatingAdmissionPolicy](#validatingadmissionpolicy)
  - [The driver rejects in NodeStageVolume or NodePublishVolume](#the-driver-rejects-in-nodestagevolume-or-nodepublishvolume)
  - [PV readOnly or access modes](#pv-readonly-or-access-modes)
  - [Taints on the PVC only](#taints-on-the-pvc-only)
  - [Taints on the PV only, added by a controller after provisioning](#taints-on-the-pv-only-added-by-a-controller-after-provisioning)
  - [Enforce provisionWithTaints without relying on the provisioner](#enforce-provisionwithtaints-without-relying-on-the-provisioner)
  - [Taints to provision with, taken from the StorageClass](#taints-to-provision-with-taken-from-the-storageclass)
  - [PVC gates, like pod schedulingGates](#pvc-gates-like-pod-schedulinggates)
  - [A replication-role field on the PVC](#a-replication-role-field-on-the-pvc)
  - [A replica marker without tolerations](#a-replica-marker-without-tolerations)
  - [Pass taints to the CSI driver](#pass-taints-to-the-csi-driver)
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

This KEP adds taints to PersistentVolumes and lets pods tolerate them. A pod
that does not tolerate a taint on a volume it references cannot be scheduled
with that volume and cannot mount it. With the `NoExecute` effect, pods that
are already using the volume are evicted. Node taints work the same way for
nodes.

The taint lives on the PersistentVolume (PV). A PersistentVolumeClaim (PVC) can
list taints to provision with, which the provisioner copies to the PV when it
creates it, so that a dynamically provisioned volume is tainted from the moment
it exists.

The change is limited to Kubernetes and the external-provisioner sidecar. It
needs no change to the CSI specification or to CSI drivers.

## Motivation

Kubernetes has no way to say "this volume exists and is bound, but ordinary
pods must stay away from it for now". Several storage workflows need exactly
that.

**Disaster recovery (DR) secondary volumes.** With storage replication, the
secondary cluster has Bound PVCs whose volumes are replication targets. In the
dynamic model, those volumes are provisioned as normal volumes before
replication is enabled and are then overwritten by the initial sync. Today
nothing stops an application from using them, for example when GitOps
deploys the same manifests to both clusters. Before replication is enabled,
the application mounts the volume and writes data that the initial sync then
overwrites. After the volume is demoted, the storage system typically refuses
to attach it or to mount it read-write, so the pod is scheduled and then
stays in `ContainerCreating`.

**Failback and relocation.** A volume that was primary and in use becomes a
secondary again. Pods must be moved off it, and kept off it, before it is
demoted.

**Other volumes that are temporarily not for general use.** Volumes that are
being populated or restored, volumes that are quarantined because their data is
suspect, and volumes under maintenance or migration. In each case a data mover
or repair pod needs the volume while application pods must not use it.

Taints and tolerations are the existing Kubernetes answer to this problem for
nodes, and since [KEP-5055] for DRA devices. This KEP applies the same
mechanism to volumes.

The taint is on the PV and not on the PVC. A PV represents a storage
resource, as a Node represents a compute resource. A PVC is a request for
storage, as a Pod is a request for compute. Taints belong on the resource.
PVs are also cluster-scoped: a controller or cluster administrator sets the
taint, and a namespace user cannot remove it.

[KEP-5055]: /keps/sig-scheduling/5055-dra-device-taints-and-tolerations

### Goals

- Block pods that do not tolerate a volume's taint, whether or not they go
  through the scheduler.
- Allow taints to be added to and removed from a volume at any time during its
  life, including while pods are using it.
- Leave no window in which a newly provisioned volume exists without a taint
  that it was meant to have.
- Tell the pod's owner why the pod is blocked through pod status and events,
  because namespace users usually cannot read PVs.

### Non-Goals

- Access control or a security boundary. Whoever can create a pod can add a
  toleration to it. RBAC and admission policy still govern who can create
  which pods.
- Guaranteeing that a tolerating pod can mount the volume. Tolerating a taint
  lifts the Kubernetes block and nothing else. See
  [What tolerating means](#what-tolerating-means).
- Making a volume read-only or fenced in the storage system. For replication,
  that is the job of promote and demote in the replication API, and it belongs
  in the CSI replication proposal. A taint only keeps pods away.
- Defining the replication API or the DR orchestration that uses taints.
- Changing the CSI specification. Taints are never passed to a CSI driver.
- Taints on volumes that are not backed by a PV, such as `emptyDir`, CSI
  inline ephemeral volumes, or projected volumes.

## Proposal

The proposal has four parts.

1. **Taints on the PV.** A new mutable field,
   `PersistentVolume.spec.taints`, holds a list of taints. Each taint has a
   key, a value and an effect. The effects are `NoSchedule` and `NoExecute`.
2. **Taints to provision with, on the PVC.** A new field,
   `PersistentVolumeClaim.spec.provisionWithTaints`, set at creation and
   immutable, lists the taints that a dynamically provisioned PV is created
   with. It is the volume equivalent of the kubelet's
   `--register-with-taints` flag: the resource is created already tainted, so
   no pod can use it before a controller gets the chance to taint it.
3. **Tolerations on the pod.** A new field, `pod.spec.volumeTolerations`,
   lists the volume taints that the pod tolerates. It has the same type as
   `pod.spec.tolerations` and is separate from it, so that tolerations for
   node taints and for volume taints cannot be confused. See
   [Tolerations](#tolerations).
4. **Enforcement in three places.** The scheduler keeps a non-tolerating pod
   Pending. The kubelet refuses to mount the volume for a non-tolerating pod,
   which covers pods that bypass the scheduler. A new controller in
   kube-controller-manager, the volume taint eviction controller, evicts
   running pods that do not tolerate a `NoExecute` taint.

How a volume becomes tainted depends on where it comes from:

- **Dynamically provisioned volumes.** The PVC's creator sets
  `provisionWithTaints`. While the PVC is unbound, the scheduler honors the
  PVC's field, so a non-tolerating pod stays Pending and never triggers
  `WaitForFirstConsumer` provisioning. At provisioning, the
  external-provisioner copies the taints to the PV in the same API call that
  creates the PV. Once the PVC is bound, the PV's taints are the single source
  of truth and the PVC's field is not consulted again: it describes how the
  volume was provisioned, not its current state.
- **Statically provisioned volumes.** Whoever creates the PV sets
  `spec.taints` directly.
- **Existing volumes.** A controller or administrator adds a taint to the PV
  at any time. With `NoExecute`, pods that do not tolerate it are evicted.

### User Stories (Optional)

The DR stories use the taint
`volume.kubernetes.io/replication-target:NoExecute`. Its key is a well-known
taint key that this KEP defines, see
[Well-known taint keys](#well-known-taint-keys).

#### Story 1: DR setup with dynamically provisioned secondaries

A DR orchestrator protects an application that runs on cluster A by
replicating its volumes to cluster B. On B, it creates each PVC with the
replication-target taint in `provisionWithTaints`. A normal volume is
provisioned and its PV is created with the taint. The orchestrator then
enables replication, and the volume is demoted and overwritten by the initial
sync.

GitOps deploys the application's manifests to both clusters. On B, the
application's pods stay Pending with a message that names the PVC and the
taint. They never mount the replication target.

If the StorageClass uses `WaitForFirstConsumer`, the orchestrator runs a
placeholder pod that tolerates the taint to trigger provisioning.

#### Story 2: DR setup with statically provisioned secondaries

The storage system creates the replica volume itself. The orchestrator creates
a static PV for the replica on cluster B with the taint in `spec.taints`, and
a PVC that binds to it. Application pods on B stay Pending as in Story 1.

#### Story 3: Failover

Cluster A fails. The orchestrator promotes the volumes on B. When promotion
succeeds, the replication controller removes the taint from B's PVs. The
application's Pending pods are scheduled and start on B. Nobody has to edit
the application's manifests.

#### Story 4: The old primary after failover

Cluster A comes back. The orchestrator sets A's replication objects to
secondary. The replication controller adds the taint to A's PVs, which evicts
any application pod that still uses them, and then demotes and resyncs the
volumes. A's PVCs never listed the taint, because the volumes were provisioned
as ordinary primaries. This is why the taint must be mutable on the PV and
cannot be only a provisioning-time property of the PVC.

#### Story 5: Failback

The orchestrator moves the application back to A. On B, the replication
controller adds the taint to the PVs. Pods that do not tolerate it are
evicted and cannot come back. The controller then demotes the volumes.

#### Story 6: Quarantine and repair

An administrator suspects that a volume's data is corrupted. They add
`example.com/quarantine:NoExecute` to the PV. The application's pods are
evicted and their replacements stay Pending. The administrator runs a repair
pod that tolerates the taint, which mounts the volume and checks it. When the
volume is healthy, the administrator removes the taint and the application
starts again.

#### Story 7: Volume population and restore

A backup tool restores data into a volume while the PVC is already Bound. It
creates the PVC with a taint in `provisionWithTaints` and runs a restore pod
that tolerates it. The application's pods stay Pending until the tool removes
the taint from the PV.

### Notes/Constraints/Caveats (Optional)

#### What tolerating means

Tolerating a taint lifts the Kubernetes block and nothing else. The storage
system may still refuse the attach or the mount. A pod that tolerates the
replication-target taint on a demoted replica may still fail in
`ControllerPublishVolume` or `NodeStageVolume`, depending on the driver.

#### The PVC field describes provisioning, not current state

After the PVC is bound, `provisionWithTaints` is history. Removing the taint
from the PV unblocks pods even though the PVC still lists it, and a PV can
carry taints that its PVC never listed. Users who want the current state must
look at the PV, at the PVC's `status.volumeTaints`, or at the reason reported
on their pod.

For a PVC that binds to a pre-existing PV, `provisionWithTaints` blocks
non-tolerating pods while the PVC is unbound and has no effect afterwards. The
PV controller does not compare the PVC's field with the PV's taints when it
binds.

#### Taints gate pods and nothing else

A taint does not block binding, snapshots, clones, expansion, modification
through VolumeAttributesClass, or deletion of the volume. It also does not
block `ControllerPublishVolume` for a tolerating pod or detach for an evicted
one. See [A NoAttach effect](#a-noattach-effect).

#### Shared volumes

One PV can be used by many pods, through `ReadWriteMany` or through several
pods on one node. Each pod is checked on its own. A `NoExecute` taint on a
widely shared volume evicts every non-tolerating pod that uses it.

### Risks and Mitigations

**A wrong taint causes an outage.** A `NoExecute` taint that is added by
mistake, or by a buggy controller, evicts the application. This is the same
risk as with node taints, and the mitigation is the same: updating PVs is a
cluster-level permission that is granted only to administrators and trusted
controllers. The `persistentvolumes/taints` subresource allows a controller
to be granted the right to taint without the right to change the rest of the
PV spec, see [Subresource](#subresource).

**Users tolerate everything.** A namespace user can add tolerations to their
pods, so a taint is advisory with respect to a user who is determined to
bypass it. This is stated as a non-goal, and it is the same risk as with node
taints, which any user who can create a pod can tolerate. The reach is
smaller than for nodes: a user can only tolerate taints on volumes that are
bound to PVCs in their own namespace. Clusters that need more can restrict
`volumeTolerations` with ValidatingAdmissionPolicy, which can inspect the pod
spec. The `PodTolerationRestriction` admission plugin covers
`pod.spec.tolerations` only and does not apply. Existing pods are not affected: a wildcard toleration in
`pod.spec.tolerations` (`operator: Exists` and no key), which is common in
DaemonSets and system pods, does not tolerate volume taints.

**An older external-provisioner drops `provisionWithTaints`.** A provisioner
that does not know the field creates the PV without taints, which silently
opens the window that the field exists to close. Other features that depend
on a sidecar have the same property. The mitigation is documentation of the
required sidecar version, and a check of the PV's taints by the controller
that depends on them, see [Version Skew Strategy](#version-skew-strategy).

**Blocked pods are hard to diagnose.** Namespace users cannot read PVs. The
scheduler, the kubelet and the eviction controller therefore all report the
PVC name and the taint's key and effect in the pod's conditions and events.

**Scheduler performance.** The new plugin does one PVC and one PV lookup per
PVC-backed volume of the pod, from informer caches that the scheduler already
has. Pods without PVC-backed volumes skip the plugin.

**Mass eviction.** Tainting a volume shared by many pods, or many volumes at
once during a failback, deletes many pods in a short time. The eviction
controller deletes pods at a limited rate and in order of pod priority, see
[Eviction ordering and rate limiting](#eviction-ordering-and-rate-limiting).

## Design Details

### API

#### PersistentVolume

```go
type PersistentVolumeSpec struct {
    ...

    // taints are the volume's taints. A pod that uses this volume through a
    // PersistentVolumeClaim and does not tolerate all of them is affected
    // according to each taint's effect.
    //
    // This field is mutable.
    //
    // +featureGate=VolumeTaints
    // +optional
    // +listType=atomic
    Taints []VolumeTaint `json:"taints,omitempty"`
}

// VolumeTaint is a taint on a volume. Pods that do not tolerate it are kept
// away from the volume as its effect describes.
type VolumeTaint struct {
    // key is the taint key. It has the syntax of a label key.
    //
    // +required
    Key string `json:"key"`

    // value is the taint value. It has the syntax of a label value.
    //
    // +optional
    Value string `json:"value,omitempty"`

    // effect is what happens to pods that do not tolerate the taint.
    // Valid effects are NoSchedule and NoExecute.
    //
    // +required
    Effect VolumeTaintEffect `json:"effect"`

    // timeAdded is the time at which the taint was added. It is set by
    // the client that adds the taint and is informational, as it is for
    // node taints.
    //
    // +optional
    TimeAdded *metav1.Time `json:"timeAdded,omitempty"`
}

type VolumeTaintEffect string

const (
    // New pods that do not tolerate the taint are not scheduled with the
    // volume and cannot mount it. Pods that have already mounted the
    // volume are not affected.
    VolumeTaintEffectNoSchedule VolumeTaintEffect = "NoSchedule"

    // As NoSchedule, and in addition pods that are using the volume and
    // do not tolerate the taint are evicted.
    VolumeTaintEffectNoExecute VolumeTaintEffect = "NoExecute"
)
```

`PreferNoSchedule` is not a valid effect. For a node it means "try another
node". A pod that references a PVC has no other volume to try.

Validation:

- `key` and `value` follow the rules for node taints.
- `effect` must be one of the two values above.
- The combination of `key` and `effect` is unique within the list.
- A volume can have at most 16 taints. This matches DRA, which allows 16
  taints for a device (`DeviceTaintsMaxLength`, [KEP-5055]). Node taints have
  no limit, and new API lists are expected to have one.

A new type is used instead of `core/v1.Taint` because the set of effects
differs and may diverge further, as it did for DRA device taints.

#### PersistentVolumeClaim

```go
type PersistentVolumeClaimSpec struct {
    ...

    // provisionWithTaints are the taints that a volume which is dynamically
    // provisioned for this claim is created with. While the claim is
    // unbound, pods that use the claim must tolerate these taints. Once the
    // claim is bound, only the taints of the PersistentVolume apply and
    // this field is not consulted again.
    //
    // This field is immutable.
    //
    // +featureGate=VolumeTaints
    // +optional
    // +listType=atomic
    ProvisionWithTaints []VolumeTaint `json:"provisionWithTaints,omitempty"`
}
```

Validation is the same as for `PersistentVolume.spec.taints`, with one
difference: `timeAdded` must not be set. The entries in this field are not
yet taints on a volume, so there is no time at which they were added. The
provisioner sets `timeAdded` on the PV's taints to the time at which it
creates the PV.

The field is part of the PVC spec, so it can be used in a StatefulSet's
`volumeClaimTemplates` and in the `volumeClaimTemplate` of a generic ephemeral
volume without further API changes.

**Open issue:** Should `provisionWithTaints` be mutable while the PVC is
still unbound? It would let an orchestrator correct a mistake without
deleting the PVC, as `volumeAttributesClassName` allows. It also introduces a
race with the provisioner, which may read the field before or after the
change. The proposal is immutable for alpha.

#### Tolerations

```go
type PodSpec struct {
    ...

    // volumeTolerations are the pod's tolerations for the taints of the
    // PersistentVolumes that it uses. They apply to every volume of the pod
    // that is backed by a PersistentVolumeClaim. They do not apply to node
    // taints, and tolerations do not apply to volume taints.
    //
    // +featureGate=VolumeTaints
    // +optional
    // +listType=atomic
    VolumeTolerations []Toleration `json:"volumeTolerations,omitempty"`
}
```

The field reuses the `Toleration` type of `pod.spec.tolerations`, so that
users and tools that know node tolerations can write volume tolerations in
the same way. It is a separate field with its own name, so that a toleration
has one meaning: an entry in `tolerations` is about node taints only, and an
entry in `volumeTolerations` is about volume taints only. A node taint and a
volume taint that happen to have the same key are tolerated separately.

A toleration matches a volume taint by the rules that apply to node taints:

- The keys are equal, or the toleration has an empty key and the operator
  `Exists`.
- The effects are equal, or the toleration has no effect, which means that
  it matches taints of every effect.
- The operator is `Exists`, or it is `Equal` and the values are equal.

Validation is the same as for `tolerations`, with two differences. The effect
`PreferNoSchedule` is rejected, because volume taints do not have it. The
operators `Lt` and `Gt` are rejected, so the only operators are `Exists` and
`Equal`.

`Lt` and `Gt` compare a taint's value with the toleration's value as numbers.
They were added for node taints by [KEP-5471], for placement that depends on
a threshold such as a node's availability level, and are alpha behind the
`TaintTolerationComparisonOperators` feature gate. No use of volume taints in
this KEP needs a numeric comparison. They can be allowed later without an
incompatible change, if a use appears and once they are stable for nodes.

[KEP-5471]: /keps/sig-scheduling/5471-enable-sla-based-scheduling

A pod can have at most 16 entries in `volumeTolerations`. This matches DRA,
which allows 16 tolerations for a device request
(`DeviceTolerationsMaxLength`, [KEP-5055]). `pod.spec.tolerations` has no
limit.

As with `tolerations`, an update of an existing pod may add entries to
`volumeTolerations` and may not change or remove them.

`tolerationSeconds` is honored for `NoExecute` taints. As for node taints, it
is counted from the time at which the eviction controller observes the taint
and not from the taint's `timeAdded`.

`volumeTolerations` apply to all PVC-backed volumes of the pod. A pod is
blocked if at least one taint on at least one of its volumes is not matched
by an entry in `volumeTolerations`.

#### Subresource

Taints are updated through a new subresource of the PersistentVolume,
`persistentvolumes/taints`:

```
GET   /api/v1/persistentvolumes/{name}/taints
PUT   /api/v1/persistentvolumes/{name}/taints
PATCH /api/v1/persistentvolumes/{name}/taints
```

The subresource reads and writes the PersistentVolume object, as the `status`
subresource does. An update through it changes `spec.taints` only. Changes to
any other field of the object are ignored.

A replication controller needs to add and remove taints, and has no need to
change the rest of the PV spec, which includes the volume source and the
`claimRef`. The subresource lets RBAC express that:

```yaml
rules:
- apiGroups: [""]
  resources: ["persistentvolumes"]
  verbs: ["get", "list", "watch"]
- apiGroups: [""]
  resources: ["persistentvolumes/taints"]
  verbs: ["update", "patch"]
```

Nodes have no such subresource, and their taints are updated with the node
itself.

Taints can also be set through the PersistentVolume resource:

- On create. This is how the creator of a static PV and the provisioner set
  the initial taints, in the same call that creates the PV.
- On update. A client that may update a PV can already change every other
  field of its spec, so refusing taints there would not protect anything, and
  `kubectl edit` keeps working.

The subresource is served only when the `VolumeTaints` feature gate is
enabled in kube-apiserver.

#### Well-known taint keys

This KEP defines one well-known taint key:

| Key | Meaning |
|---|---|
| `volume.kubernetes.io/replication-target` | The volume is the target of storage replication. Its content is written by the storage system and it is not for use by applications. |

The key is defined so that replication controllers, DR orchestrators and data
movers from different vendors set and tolerate the same taint. Without it,
each vendor would choose its own key, and a tool that has to work with a
replication target would need to know all of them.

- The value is empty.
- The effect is chosen by whoever sets the taint. `NoExecute` is recommended,
  because a volume that becomes a replication target while pods are using it
  must lose those pods, as in the failback story.
- Kubernetes components do not set, remove or interpret this taint. It is set
  and removed by the replication controller or the DR orchestrator, and
  enforced like any other volume taint.
- The key is added as a constant to `k8s.io/api/core/v1` and to the list of
  [well-known labels, annotations and taints].

The prefix `volume.kubernetes.io/` is already used for well-known annotations
on PVCs, such as `volume.kubernetes.io/selected-node`.

Other uses, such as quarantine or restore, use keys of the user's or vendor's
choice in alpha. More well-known keys can be added later without an API
change.

[well-known labels, annotations and taints]: https://kubernetes.io/docs/reference/labels-annotations-taints/

### Provisioning

The external-provisioner sidecar copies `provisionWithTaints` from the PVC to
`spec.taints` of the PV object that it creates after `CreateVolume` succeeds.
The taints are part of the PV at creation, so there is no update that could be
lost or delayed. The provisioner sets `timeAdded` of each taint to the time
at which it creates the PV. Nothing is passed to the CSI driver.

The same applies to the in-tree provisioning path of the PV controller and to
other external provisioners that are built on
`sigs.k8s.io/sig-storage-lib-external-provisioner`, where the change is made.

The copy in the external-provisioner is controlled by a `VolumeTaints` feature
gate of the sidecar.

### Scheduler

A new in-tree scheduler plugin, `VolumeTaints`, implements `PreFilter` and
`EnqueueExtensions`. It is part of kube-scheduler, in
`pkg/scheduler/framework/plugins/volumetaints` of kubernetes/kubernetes, next
to the existing volume plugins such as `VolumeBinding` and
`VolumeRestrictions`. It is in the default set of plugins when the
`VolumeTaints` feature gate is enabled, so no scheduler configuration is
needed.

In `PreFilter`, for each volume of the pod that is backed by a PVC, including
generic ephemeral volumes:

- If the PVC is bound, the plugin looks up the PV and checks its taints
  against the pod's `volumeTolerations`.
- If the PVC is not bound, the plugin checks the PVC's
  `provisionWithTaints`.
- If the PVC does not exist yet, the plugin does nothing. The `VolumeBinding`
  plugin already rejects the pod.

Both effects block scheduling. If any taint is not tolerated, the plugin
returns `UnschedulableAndUnresolvable`. The decision does not depend on the
node, so the pod is rejected once per scheduling cycle and not once per node,
and the scheduler does not try preemption, which cannot help.

The status message names the PVC and the taint, for example:

```
0/5 nodes are available: persistentvolumeclaim "data" has a volume taint
{volume.kubernetes.io/replication-target: NoExecute} that the pod does not tolerate.
```

It appears in the pod's `PodScheduled` condition and in the
`FailedScheduling` event. The PV's name is not included.

Because the unbound case is checked before `VolumeBinding` runs its
`PreBind`, a non-tolerating pod never causes the `selected-node` annotation to
be set on the PVC, and so never triggers `WaitForFirstConsumer` provisioning.

For an unbound `WaitForFirstConsumer` PVC that can bind to pre-existing PVs,
the `VolumeBinding` plugin skips candidate PVs whose taints the pod does not
tolerate, so that the scheduler does not bind the PVC to a PV that the pod
then cannot use.

The plugin registers queueing hints so that a rejected pod is retried when a
PV's taints change, when a PVC that the pod references is added or updated,
and when the pod's `volumeTolerations` change.

### Kubelet

Pods that set `spec.nodeName` skip the scheduler, and an older scheduler does
not know the plugin. The kubelet therefore checks again.

The check is in the volume manager, at the point where it resolves a pod's
PVC to a PV before the volume is added to the desired state of the world. If
the PV has a taint, of either effect, that the pod does not tolerate, and the
volume is not already mounted for that pod, the kubelet does not mount it.
The pod stays in `ContainerCreating`. The kubelet emits a
`VolumeTaintNotTolerated` event on the pod that names the PVC and the taint,
and retries as it does for other volume setup failures. When the taint is
removed, the next retry succeeds and the pod starts.

Volumes that are already mounted for a pod are not affected by the kubelet
check, including after a kubelet restart. Removing running pods is the job of
the eviction controller, and only for `NoExecute`.

The kubelet gets the PV with the permissions that the node authorizer already
grants it. It needs no new API access.

### A non-tolerating pod waits

A pod that does not tolerate a volume taint is accepted and kept waiting. It
is not rejected. This follows node taints, where the API server accepts a pod
whatever its tolerations are and the scheduler keeps it Pending until a node
fits.

- The API server does not check volume taints when a pod is created.
- The scheduler keeps the pod Pending and schedules it when the taint is
  removed.
- The kubelet keeps the pod in `ContainerCreating` and mounts the volume when
  the taint is removed.

This is also what the DR stories need: the application's pods on the
secondary cluster wait, and start on their own when failover removes the
taint.

The kubelet differs from what it does for node taints, on purpose. For a pod
that bypasses the scheduler, the kubelet ignores a node's `NoSchedule` taints
and lets the pod start, and it rejects the pod if it does not tolerate a
`NoExecute` taint of the node, so that the pod becomes `Failed`. For volume
taints, the kubelet blocks the mount for both effects, because blocking pods
that bypass the scheduler is a goal of this KEP, and it waits and does not
fail the pod, so that the kubelet and the scheduler behave in the same way.

### Eviction controller

A new controller in kube-controller-manager, the volume taint eviction
controller, handles `NoExecute`. It is modeled on the node taint eviction
controller ([KEP-3902]) and the device taint eviction controller
([KEP-5055]).

The controller watches PVs, PVCs and pods, and indexes pods by the PVCs that
they reference. When a PV has a `NoExecute` taint, it finds the pods that use
the bound PVC and are assigned to a node. For each pod:

- If the pod does not tolerate the taint, the controller deletes it.
- If the pod tolerates the taint with `tolerationSeconds`, the controller
  deletes it when that time has passed since the controller observed the
  taint on the volume that the pod uses. As with node taints, the time is
  counted again from the start if the controller restarts.
- If the pod tolerates the taint without `tolerationSeconds`, the controller
  does nothing.

It also handles pods that are assigned to a node after the taint was added,
which happens when a pod bypasses the scheduler.

Before deleting a pod, the controller adds a `DisruptionTarget` condition to
it with a reason of its own, and emits an event that names the PVC and the
taint. As with node taints, the pod is deleted and not evicted through the
eviction API, so PodDisruptionBudgets are not consulted, see
[Eviction ordering and rate limiting](#eviction-ordering-and-rate-limiting).

If a taint is removed, or the pod is updated to tolerate it, before the
deletion is due, the pending deletion is cancelled.

[KEP-3902]: /keps/sig-scheduling/3902-decoupled-taint-manager

#### Eviction ordering and rate limiting

A `ReadWriteMany` volume can be shared by many pods, and a failback can
taint many volumes at once. The controller therefore limits and orders its
deletions.

**Rate limit.** The controller deletes pods at a limited rate. The limit is
global: it applies to all deletions by this controller, across all volumes.
The default is 10 pods per second, and an option of kube-controller-manager
changes it. The node taint eviction controller has no limit of its own,
because the node lifecycle controller limits the rate at which it taints
nodes. Volume taints are set by other controllers and by administrators, so
the limit has to be in the eviction controller. The default will be reviewed
with scalability data before beta.

**Order.** When several pods wait for deletion, the controller deletes the
pod with the lowest priority first. Among pods of the same priority, it
deletes the newest first. A pod that tolerates the taint with
`tolerationSeconds` starts to wait when that time has passed.

**PodDisruptionBudgets.** Deletion for `NoExecute` does not consult
PodDisruptionBudgets. An effect that does, in which the controller uses the
eviction API, is wanted and is a planned later addition. KEP-5055 names
`NoExecuteWithPodDisruptionBudget` as a possible future effect for devices
in the same way. It is not in alpha because of a problem that it has to
solve first. A pod that replaces an evicted pod uses the same PVC, so it is
blocked by the same taint and does not become ready. Once the budget is used
up, no further eviction is allowed, and the remaining pods keep running on
the tainted volume. For nodes and devices this does not happen, because the
replacement runs on another node or gets another device.

### Visibility for namespace users

Namespace users can read their pods and PVCs but usually not PVs. They get
the information in two places.

**On the pod.** The reason for a blocked or evicted pod is reported on the
pod:

| Situation | Where it is reported |
|---|---|
| Not scheduled | `PodScheduled` condition and `FailedScheduling` event |
| Not mounted | `VolumeTaintNotTolerated` event |
| Evicted | `DisruptionTarget` condition and event |

**On the PVC.** The current taints of the bound PV are mirrored into the
PVC's status, so that a user can see them before creating a pod:

```go
type PersistentVolumeClaimStatus struct {
    ...

    // volumeTaints are the taints of the PersistentVolume that this claim
    // is bound to, as last observed by the controller. They are
    // informational. Scheduling, mounting and eviction use the taints of
    // the PersistentVolume.
    //
    // +featureGate=VolumeTaints
    // +optional
    // +listType=atomic
    VolumeTaints []VolumeTaint `json:"volumeTaints,omitempty"`
}
```

The PV controller in kube-controller-manager writes the field through the
PVC's `status` subresource. It copies the PV's taints when it binds the PVC
and whenever the taints of a bound PV change, and it clears the field when
the PV has no taints. The field is empty while the PVC is unbound. In that
state, `spec.provisionWithTaints` is what applies to pods.

The field can lag behind the PV for a short time. No component uses it to
make a decision.

### A NoAttach effect

This KEP does not add an effect that blocks `ControllerPublishVolume`. Such
an effect would be checked by the attach/detach controller, and would keep a
volume from being attached to a node for a non-tolerating pod. It is not
needed for the user stories, because the scheduler and the kubelet keep the
pod from using the volume. It can be added later as a new effect if it is
needed.

### kubectl

`kubectl describe pv` and `kubectl describe pvc` show the new fields.
Extending `kubectl taint` to PersistentVolumes is desirable and is not
required for alpha, because `kubectl edit` works, and so does `kubectl patch`
with or without `--subresource=taints`.

### Test Plan

[ ] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None identified.

##### Unit tests

Coverage numbers are filled in when the KEP targets a release.

- `k8s.io/kubernetes/pkg/apis/core/validation`: validation of the new fields,
  including the rejected effect and operators in `volumeTolerations`,
  immutability of `provisionWithTaints`, and updates with the feature gate
  disabled.
- `k8s.io/kubernetes/pkg/registry/core/persistentvolume` and
  `k8s.io/kubernetes/pkg/registry/core/persistentvolumeclaim`: dropping of
  disabled fields, and the `taints` subresource changing `spec.taints` only.
- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/volumetaints` (new):
  bound and unbound PVCs, both effects, toleration matching, queueing hints.
- `k8s.io/kubernetes/pkg/scheduler/framework/plugins/volumebinding`:
  skipping of tainted candidate PVs.
- `k8s.io/kubernetes/pkg/kubelet/volumemanager/populator`: mount blocked and
  retried, and mounted volumes left alone.
- `k8s.io/kubernetes/pkg/controller/volumetainteviction` (new): eviction,
  `tolerationSeconds`, cancellation, the rate limit and the order of
  deletions.
- `k8s.io/kubernetes/pkg/controller/volume/persistentvolume`: mirroring of
  the PV's taints into the PVC's status.
- `sigs.k8s.io/sig-storage-lib-external-provisioner`: taints copied to the
  provisioned PV.

##### Integration tests

- Scheduler: a pod that references a tainted PV, or an unbound PVC with
  `provisionWithTaints`, stays Pending and is scheduled after the taint is
  removed or a toleration is added. A `WaitForFirstConsumer` PVC is not
  annotated with a selected node by a non-tolerating pod.
- Eviction controller: pods are deleted for `NoExecute`, kept for
  `NoSchedule`, and deleted after `tolerationSeconds`. Pods that share a
  volume are deleted at the configured rate, lowest priority first.
- PV controller: the PVC's `status.volumeTaints` follows the taints of the
  bound PV when they are added, changed and removed.
- API server: the fields are dropped on create when the feature gate is
  disabled and preserved on update when they are already set. A client with
  permission for `persistentvolumes/taints` only can change taints and
  cannot change other fields of the PV.

##### e2e tests

With the CSI hostpath driver and an external-provisioner that has the feature
enabled:

- A PVC with `provisionWithTaints` produces a PV with the same taints.
- A non-tolerating pod stays Pending. A tolerating pod runs.
- A pod with `spec.nodeName` set that does not tolerate the taint does not
  start, and starts after the taint is removed.
- Adding a `NoExecute` taint to the PV of a running pod evicts the pod.
  Adding a `NoSchedule` taint does not.
- A StatefulSet and a generic ephemeral volume with `provisionWithTaints` in
  the claim template.

### Graduation Criteria

#### Alpha

- The API fields, the `persistentvolumes/taints` subresource, the scheduler
  plugin, the kubelet check and the eviction controller are implemented behind the `VolumeTaints` feature gate.
- The external-provisioner copies `provisionWithTaints` behind its own
  feature gate.
- Unit and integration tests are in place.

#### Beta

- At least one DR or data protection project uses the feature and has given
  feedback.
- The required version of the external-provisioner is documented.
- Metrics from the monitoring section are implemented.
- e2e tests are stable in Testgrid and linked in this KEP.
- Upgrade, downgrade and feature gate toggling are tested.
- Scheduler performance tests show no regression for pods with and without
  PVCs.

#### GA

- At least two releases of feedback in beta.
- Conformance tests for the new API fields.
- Feedback from beta is addressed.

### Upgrade / Downgrade Strategy

**Upgrade.** Nothing changes for existing objects. No PV has taints and no
PVC has `provisionWithTaints` until someone sets them. To use the feature, the
feature gate must be enabled in kube-apiserver, kube-scheduler,
kube-controller-manager and kubelet, and in the external-provisioner if
`provisionWithTaints` is used.

**Downgrade or disabling the feature gate.** The fields stay in etcd on
objects that have them. The API server keeps them on update and drops them on
create. The scheduler, the kubelet and the eviction controller stop enforcing
them, so pods that were blocked can be scheduled and can mount the volumes.
Before a downgrade, an administrator who relies on taints must protect the
volumes in another way, for example by scaling down the workloads. Pods that
were already evicted are not restored by the downgrade itself, but their
replacements are no longer blocked. The PVC's `status.volumeTaints` is no
longer updated and can be stale.

### Version Skew Strategy

The feature involves the API server, the scheduler, the controller manager,
the kubelet and the external-provisioner. Each enforcement point works on its
own, and the others cover for the one that is missing.

| Component that is old or has the gate disabled | Behavior |
|---|---|
| kube-apiserver | The fields cannot be set. Nothing to enforce. |
| kube-scheduler | Non-tolerating pods are scheduled. The kubelet keeps them in `ContainerCreating`. `WaitForFirstConsumer` provisioning can be triggered by a non-tolerating pod, but the volume is created tainted and is not mounted. |
| kubelet | Pods that go through the scheduler are blocked. A non-tolerating pod that sets `spec.nodeName` can mount a volume with a `NoSchedule` taint. With `NoExecute` it is deleted by the eviction controller, possibly after it has started. |
| kube-controller-manager | No eviction for `NoExecute`. New pods are still blocked. The PVC's `status.volumeTaints` is not updated and can be stale. |
| external-provisioner | See below. |

**Open issue:** Kubelets may be up to three minor versions older than the
control plane. Is the scheduler check, with the eviction controller as a
backstop for `NoExecute`, enough during alpha, or is the `NoAttach` effect
needed to cover old kubelets?

**An older external-provisioner.** A provisioner that does not know
`provisionWithTaints` creates the PV without taints. The PVC then binds to an
untainted PV, and because the PV is the source of truth after binding, pods
are no longer blocked. The feature fails open and silently.

This is handled by documentation. Other features in which a sidecar acts on
a new PVC field have the same property: a sidecar that does not know the
field ignores it. The documentation of `provisionWithTaints` will say that:

- The feature requires a version of the external-provisioner that supports
  it, with the sidecar's `VolumeTaints` feature gate enabled. The release
  notes of the sidecar name the first such version.
- Whoever sets `provisionWithTaints` is responsible for knowing that the
  provisioner supports it. A controller that depends on the taint, such as a
  DR orchestrator, checks after provisioning that the PV has the taints, and
  can see this in the PVC's `status.volumeTaints` without access to the PV.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `VolumeTaints`
  - Components depending on the feature gate: kube-apiserver, kube-scheduler,
    kube-controller-manager, kubelet
- [x] Other
  - Describe the mechanism: the external-provisioner sidecar has its own
    `VolumeTaints` feature gate, which controls whether it copies
    `provisionWithTaints` to the PV.
  - Will enabling / disabling the feature require downtime of the control
    plane? No. The components are restarted to change the feature gate.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No. The kubelet is restarted to change the feature gate.

###### Does enabling the feature change any default behavior?

No. Nothing changes until a taint is set on a PV or `provisionWithTaints` is
set on a PVC.

Existing tolerations in `pod.spec.tolerations` keep their meaning. They do
not apply to volume taints.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. When the feature gate is disabled, the fields remain on objects that
have them and are ignored. Pods that were blocked by a taint can be scheduled
and can mount the volume. This is the intended meaning of "disabled", and it
is also a hazard for users who rely on taints to keep applications off
replication targets. The documentation will say so.

###### What happens if we reenable the feature if it was previously rolled back?

Taints that are stored on PVs are enforced again. Pods that were scheduled
while the feature was disabled and that do not tolerate a `NoExecute` taint
are evicted. Pods that use a volume with a `NoSchedule` taint keep running.

###### Are there any tests for feature enablement/disablement?

Unit tests will cover dropping the fields on create with the gate disabled,
keeping them on update when they are in use, and the scheduler plugin, the
kubelet check and the eviction controller with the gate enabled and disabled.

### Rollout, Upgrade and Rollback Planning

This section is completed when targeting beta.

###### How can a rollout or rollback fail? Can it impact already running workloads?

###### What specific metrics should inform a rollback?

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

### Monitoring Requirements

This section is completed when targeting beta.

###### How can an operator determine if the feature is in use by workloads?

###### How can someone using this feature know that it is working for their instance?

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

### Dependencies

This section is completed when targeting beta.

###### Does this feature depend on any specific services running in the cluster?

### Scalability

###### Will enabling / using this feature result in any new API calls?

- The eviction controller in kube-controller-manager adds list and watch
  calls for PVs, PVCs and pods, which are served by informers that
  kube-controller-manager already has. It issues one pod status patch and
  one pod delete for each evicted pod.
- The scheduler and the kubelet read PVs and PVCs that they already read.
- Controllers and administrators that set taints issue one PV update or
  patch for each change.
- The PV controller issues one PVC status update for each change of the
  taints of a bound PV, and includes the taints in the status update that it
  already makes when it binds a PVC.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

- PersistentVolume: each taint adds about 100 bytes, with at most 16 taints.
- PersistentVolumeClaim: the same for `provisionWithTaints`, and again for
  `status.volumeTaints`.
- Pod: each entry in `volumeTolerations` adds about 100 bytes, with at most 16
  entries.

No new objects are created.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Pod startup latency: the scheduler does one more cache lookup for each
PVC-backed volume of a pod, and the kubelet does a comparison on a PV that it
has already fetched. Both are expected to be negligible. Pods without
PVC-backed volumes are not affected.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No. The eviction controller keeps an index from PVCs to pods, which is in
proportion to the number of pods that use PVCs.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

This section is completed when targeting beta.

###### How does this feature react if the API server and/or etcd is unavailable?

###### What are other known failure modes?

###### What steps should be taken if SLOs are not being met to determine the problem?

## Implementation History

- 2026-12-11: Initial draft.

## Drawbacks

- The pod API, the scheduler, the kubelet and the controller manager all
  gain a new concept, for a need that today comes mostly from replication
  and data protection.
- It is a third taint mechanism, after node taints and DRA device taints,
  with its own types and its own eviction controller.
- A taint looks like protection but is not a security boundary, and it does
  not protect the data in the storage system. Users may expect more from it
  than it gives.

## Alternatives

### Reuse pod.spec.tolerations

The pod's existing `tolerations` would apply to node taints and to the taints
of every volume of the pod. No new pod API is needed, and controllers and
policies that already copy or restrict pod tolerations keep working.

It was not chosen because one field would have two meanings:

- Existing wildcard tolerations, which are common in DaemonSets and system
  pods, would tolerate every volume taint without their authors intending it.
- A node taint and a volume taint with the same key and effect could not be
  tolerated separately.
- Features of node tolerations that do not apply to volume taints, such as
  the `PreferNoSchedule` effect, could not be rejected by validation.

`pod.spec.volumeTolerations` keeps the type and the pod-level placement of
this alternative and avoids the confusion.

### Per-volume tolerations

A `tolerations` field next to the claim reference, in
`pod.spec.volumes[].persistentVolumeClaim` and in
`pod.spec.volumes[].ephemeral`. A pod that tolerates a taint on one of its
volumes would not tolerate it on the others, and DRA does the same by making
tolerations part of the device request.

It was not chosen because it is more API in more places, it differs from the
pod-level model that users know from node taints, and none of the user
stories needs a pod to tolerate a taint on one of its volumes and not on
another. It can be added later, in addition to the pod-level field, if such a
need appears.

### Orchestrator discipline

Do not deploy the application on the secondary cluster. Nothing enforces
this. GitOps tools that deploy the same manifests everywhere, and manual
mistakes, break it.

### Admission webhook and a PVC annotation

A webhook rejects pods that reference an annotated PVC. It is out of tree,
so each vendor ships its own with its own annotation, and the webhook's
availability becomes a risk for pod creation. It cannot evict pods and it
cannot act on a marker that is added after the pod was admitted.

### Reject non-tolerating pods

Fail fast: the API server rejects a pod that does not tolerate a taint of a
volume that it references, or the kubelet rejects it at pod admission so that
it becomes `Failed`. The signal is clearer than a waiting pod.

It was not chosen because it differs from node taints, where a
non-tolerating pod is accepted and waits. A check at API admission cannot act
on taints that are added after the pod was created. A pod that is rejected
or failed is replaced by its controller, which then creates pods in a loop
for as long as the taint is there, and the DR stories rely on pods that wait
and start when the taint is removed.

### ValidatingAdmissionPolicy

A CEL expression in a ValidatingAdmissionPolicy cannot look up the PVC that a
pod references, or its PV.

### The driver rejects in NodeStageVolume or NodePublishVolume

The failure comes late: the pod is scheduled and is stuck in
`ContainerCreating`, and the volume may already be attached. The behavior
differs for each driver, and there is no way to exempt a data mover.

### PV readOnly or access modes

They do not stop scheduling. Read-only mounts of a replication target can
still fail or return inconsistent data.

### Taints on the PVC only

The PVC is the request and not the resource. A namespace user could remove
the taint. A static PV could not be tainted before a PVC binds to it.

### Taints on the PV only, added by a controller after provisioning

This leaves a window. An application pod can trigger
`WaitForFirstConsumer` provisioning and mount the volume before the
controller's taint lands. `provisionWithTaints` exists to close this window.

### Enforce provisionWithTaints without relying on the provisioner

A provisioner that does not know `provisionWithTaints` creates an untainted
PV. Two ways to enforce the field in Kubernetes itself were considered:

- An admission plugin in the API server adds the missing taints when a PV is
  created with a `claimRef` to a PVC that has `provisionWithTaints`.
- The PV controller refuses to bind a dynamically provisioned PV whose taints
  do not include the PVC's `provisionWithTaints`.

They were not chosen because this problem is not specific to volume taints.
Other features that need a new version of a sidecar handle it with
documentation, and that is sufficient here. The first option also adds a PVC
lookup to every PV creation.

### Taints to provision with, taken from the StorageClass

Every volume of the class would be tainted. Volumes that are provisioned
after a failover, when the cluster is the primary, would still be born
tainted.

### PVC gates, like pod schedulingGates

The PVC stays unbound until replication is established. A gate is one-way,
so it cannot block a Bound volume again on failback. In the dynamic model the
volume must exist before replication can be set up, so the gate would have
to be lifted too early.

### A replication-role field on the PVC

If the field is immutable, it goes stale: it still says "target" after
promotion, and it cannot mark an existing volume. If it is mutable, it is a
second place to set the role besides the replication object, and the two can
disagree.

### A replica marker without tolerations

This is not a taint. It drops the generic uses, and it leaves no way for
placeholder pods and DR tooling to use the volume.

### Pass taints to the CSI driver

Taint keys are opaque to a driver. Protection of replicas in the storage
system comes from promote and demote in the replication API.

## Infrastructure Needed (Optional)

None.
