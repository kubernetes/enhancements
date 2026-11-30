!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1: Updating ML Model Weights or Configuration Bundles](#story-1-updating-ml-model-weights-or-configuration-bundles)
    - [Story 2: Controlled Rollback of Mounted OCI Artifacts](#story-2-controlled-rollback-of-mounted-oci-artifacts)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API Changes](#api-changes)
  - [Kubelet Behavior and Container Lifecycle](#kubelet-behavior-and-container-lifecycle)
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
  - [Rollout, Upgrade and Reliability](#rollout-upgrade-and-reliability)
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

- [ ] (R) Enhancement issue in release milestone, which meets links requirements
- [ ] (R) KEP approvers have approved the KEP status
- [ ] (R) Design details are appropriately documented
- [ ] (R) Test plan is in place, giving consideration to SIG Architecture and SIG Testing input
- [ ] (R) Graduation criteria is in place
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User documentation has been updated

## Summary

This enhancement allows updating `ImageVolume` references (`spec.volumes[*].image.reference`) on existing Pods. Rather than mutating mounts in-place inside live containers, the updated image reference is resolved and mounted when a container is next recreated (for example, via explicit container restart, crash recovery, or in-place container restart triggers), preserving strict mount immutability for all currently running containers.

## Motivation

Updating an `ImageVolume` reference on an existing Pod currently requires deleting and recreating the entire Pod. While users can point an `ImageVolume` to a mutable tag (such as `:latest`) and rely on pull policies, mutable shared tags lack declarative auditability, reproducible rollbacks, and fine-grained rollout control.

By decoupling the desired image reference declared in the Pod specification from the mounted artifact currently active in running containers, operators and controllers can update artifact versions or digests explicitly in the Pod spec. Those updates take effect cleanly upon container recreation without altering active mounts in running containers or forcing unrelated containers or the entire Pod to be deleted and recreated.

### Goals

- Allow mutating `spec.volumes[*].image.reference` on existing Pods via standard Pod update/patch operations.
- Apply the newly specified `ImageVolume` reference when containers mounting that volume are recreated.
- Preserve mount immutability and filesystem consistency inside already-running containers.
- Maintain clear observability between the desired image reference in `spec.volumes` and the resolved/mounted image artifact in container/Pod status.

### Non-Goals

- Writable image volumes.
- In-place or transparent replacement of mounts inside running containers without container recreation.
- Automatic refresh or re-pulling when an upstream registry tag changes without a Pod spec update.
- Automatic propagation of a recreated container's updated mount into other already-running containers in the same Pod.

## Proposal

Allow `spec.volumes[*].image.reference` to be mutable after Pod creation when the `MutableImageVolumeReference` feature gate is enabled. When an existing Pod's `ImageVolume` reference is updated:

1. `kube-apiserver` validates the new image reference format and allows the update to `spec.volumes[*].image.reference` while keeping other immutable Pod volume fields unchanged.
2. `kubelet` detects the updated `ImageVolume` reference in the Pod spec, pulls/prepares the new OCI artifact if needed, and stages the new volume mount path for subsequent container starts.
3. Already-running containers continue operating against their existing, immutable mount paths without disruption or mount propagation.
4. When a container mounting the `ImageVolume` is recreated (due to container exit/restart, explicit container restart mechanisms, etc.), `kubelet` binds the newly staged `ImageVolume` path into the newly created container.

### User Stories (Optional)

#### Story 1: Updating ML Model Weights or Configuration Bundles

As an AI/ML platform operator running long-lived inference Pods, I want to update an `ImageVolume` reference from `registry.example.com/models/llama:v1` to `registry.example.com/models/llama@sha256:...` on an existing Pod and trigger a restart of only the worker container, so that I can roll out new model weights with full declarative auditability without tearing down the Pod's network identity, sidecars, or local ephemeral state.

#### Story 2: Controlled Rollback of Mounted OCI Artifacts

As a cluster administrator, I want to revert `spec.volumes[*].image.reference` to a previous immutable digest after observing regressions in a newly recreated container, so that subsequent container recreations deterministically mount the known-good artifact.

### Notes/Constraints/Caveats (Optional)

- **Shared Volumes Across Multiple Containers**: If two containers (`A` and `B`) in the same Pod mount the same `ImageVolume`, updating `spec.volumes[*].image.reference` and recreating only container `A` will result in container `A` mounting the new image reference while container `B` retains the previous image mount until container `B` is also recreated.
- **Image Pull Failures**: If the updated `image.reference` cannot be pulled, already-running containers remain unaffected. However, any subsequent recreation of a container mounting that volume will enter `ImagePullBackOff` / `ErrImagePull` until a valid image reference is supplied or the pull succeeds.

### Risks and Mitigations

- **Risk**: Confusion when containers in the same Pod observe different versions of the same `ImageVolume` due to staggered container recreations.
  - **Mitigation**: Expose clear status reporting (e.g., via container/volume status or events) indicating which resolved image digest/reference is actively mounted per container versus desired in `spec.volumes`.
- **Risk**: Premature garbage collection or unmounting of an older `ImageVolume` revision while an existing container is still running against it.
  - **Mitigation**: Kubelet's volume manager and image/CRI manager must reference-count or track active mounts per running container instance, only cleaning up previous `ImageVolume` mounts once all containers referencing that specific revision have terminated.

## Design Details

### API Changes

In `pkg/apis/core/validation/validation.go`, relax the Pod update validation check (`ValidatePodUpdate`) for `spec.volumes[*].image.reference` when `MutableImageVolumeReference` is enabled:

- `spec.volumes[*].image.reference` may be updated to any valid OCI image reference (meeting the same validation rules enforced during Pod creation).
- Adding or removing volume entries in `spec.volumes`, changing volume types, or modifying `spec.volumes[*].image.pullPolicy` (unless otherwise permitted) remains disallowed on existing Pods.
- If a Pod is updated with a modified `spec.volumes[*].image.reference` while the feature gate is disabled, standard immutability validation rejects the update.

### Kubelet Behavior and Container Lifecycle

1. **Pod Sync & Volume Manager**:
   - Kubelet's `desiredStateOfWorld` tracks the `ImageVolume` spec including its current `reference`.
   - When `spec.volumes[*].image.reference` changes, `desiredStateOfWorld` records the updated volume specification. Rather than tearing down the active mount used by running containers, the volume manager prepares/mounts the new image revision alongside existing active revisions (keyed by volume name and resolved reference/generation).
2. **Container Creation / Recreation**:
   - Updating `spec.volumes[*].image.reference` alone does **not** automatically kill or restart running containers (preserving separation between desired spec update and container lifecycle).
   - When a container is recreated (via crash/exit according to `restartPolicy`, container restart API/action, etc.), `kubelet` constructs the container's `VolumeMounts` using the latest staged `ImageVolume` mount path corresponding to the current `spec.volumes[*].image.reference`.
3. **Cleanup**:
   - Once all containers referencing an older mounted `ImageVolume` revision have stopped and been removed, `actualStateOfWorld` unmounts and cleans up the orphaned revision path.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to existing tests to make this code implement the design described here.

#### Prerequisite testing updates

None.

#### Unit tests

- `pkg/apis/core/validation`: Verify `ValidatePodUpdate` allows updating `spec.volumes[*].image.reference` when `MutableImageVolumeReference` is enabled, rejects invalid image references, and rejects updates when the feature gate is disabled.
- `pkg/kubelet/volumemanager`: Verify `desiredStateOfWorld` and `actualStateOfWorld` handle multiple revisions of an `ImageVolume` concurrently without unmounting revisions still used by running containers, and clean up old revisions after container termination.

#### Integration tests

- Verify API server admission and update behavior for Pods with `ImageVolume` references across feature gate enablement states.

#### e2e tests

- Create a Pod with an `ImageVolume` (`v1`) mounted into two containers.
- Update `spec.volumes[*].image.reference` to `v2`.
- Verify both running containers still observe `v1` contents and are not restarted automatically.
- Recreate one container and verify it observes `v2` contents while the untouched container still observes `v1`.
- Recreate the second container and verify it observes `v2` contents and the `v1` mount is cleaned up on the node.

### Graduation Criteria

#### Alpha

- Feature implemented behind `MutableImageVolumeReference` feature gate (disabled by default).
- API validation updates and kubelet volume manager lifecycle support implemented.
- Unit, integration, and e2e tests covering single-container and multi-container Pods passing.

#### Beta

- Feature gate enabled by default.
- Status observability for mounted `ImageVolume` references finalized based on Alpha feedback.
- Upgrade/downgrade and skew tests validated.

#### GA

- No major bugs reported across two releases in Beta.
- Full conformance/e2e test stability and PRR metrics/troubleshooting documentation verified.

### Upgrade / Downgrade Strategy

- **Upgrade**: When upgrading to a version with `MutableImageVolumeReference` enabled, existing Pods with `ImageVolume` continue running without interruption; subsequent updates to `spec.volumes[*].image.reference` are accepted by `kube-apiserver`.
- **Downgrade**: If downgrading or disabling the feature gate after Pods have had their `ImageVolume` references updated, existing running containers continue operating with their mounted volumes. Further updates to `spec.volumes[*].image.reference` will be rejected by `kube-apiserver`, and container recreations fall back to standard Pod spec volume handling.

### Version Skew Strategy

- **`kube-apiserver` newer than `kubelet`**: If `kube-apiserver` accepts an update to `spec.volumes[*].image.reference` on a Pod scheduled to an older `kubelet` that does not support `MutableImageVolumeReference`, the older `kubelet` may either ignore the volume spec change or fail to remount on container recreation. Operators should ensure `kubelet` nodes are upgraded to a version supporting `MutableImageVolumeReference` before relying on mutable `ImageVolume` updates in production.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `MutableImageVolumeReference`
  - Components depending on the feature gate:
    - `kube-apiserver`
    - `kubelet`

###### Does enabling the feature change any default behavior?

No. Existing Pods behave identically unless a user or controller explicitly patches or updates `spec.volumes[*].image.reference` on an existing Pod.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Disabling `MutableImageVolumeReference` prevents any further updates to `spec.volumes[*].image.reference` on existing Pods. Already-running containers remain unaffected.

###### What happens if we reenable the feature if it was previously rolled back?

Updates to `spec.volumes[*].image.reference` on existing Pods are permitted again, and kubelet resumes staging updated `ImageVolume` references for subsequent container recreations.

###### Are there any tests for feature enablement/disablement?

Yes, unit and integration tests cover enabling, disabling, and re-enabling the `MutableImageVolumeReference` feature gate.

### Rollout, Upgrade and Reliability

###### How can a rollout or rollback fail? What impact can that have on the cluster?

If an invalid or non-existent `image.reference` is patched onto an existing Pod, already-running containers continue unaffected, but subsequent recreations of containers mounting that volume will fail to start (`ErrImagePull` / `ImagePullBackOff`) until a valid reference is restored.

###### What specific metrics should inform a rollback?

Increased rate of pod/container startup failures (`kube_pod_container_status_waiting_reason{reason="ImagePullBackOff"}`) or volume mount errors in `kubelet_volume_manager_total_volumes` following Pod spec updates.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade tested?

To be completed prior to Beta graduation.

###### Is the feature dependent on any deprecations or removals?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

Audit logs for Pod `UPDATE`/`PATCH` requests modifying `spec.volumes[*].image.reference`, or observing Pods whose `resourceVersion` increments alongside `spec.volumes[*].image.reference` changes after initial creation.

###### How can someone using this feature know that it is working for their instance?

- [x] Events
  - Event Reason: `Pulled` / `Created` upon container recreation reflecting the updated image reference.
- [x] API .status
  - Container status / volume status reflects the resolved image reference mounted when the container starts.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

Container recreation latency should remain within existing `ImageVolume` pull and mount SLOs (KEP-4639), with zero disruption to already-running containers in the same Pod.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `kubelet_volume_manager_total_volumes`
  - Components exposing the metric: `kubelet`

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

Tracking per-container mounted `ImageVolume` revision/digest metrics or volume remount durations in kubelet may be evaluated for Beta.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

Requires a CRI runtime supporting OCI image volumes (as established in KEP-4639).

### Scalability

###### Will enabling / using this feature result in any new API calls?

No new API calls are introduced; it uses existing Pod `UPDATE`/`PATCH` operations and CRI `PullImage` / `Mount` calls upon volume update and container recreation.

###### Will enabling / using this feature result in introducing new API types, or changing any existing API types?

No new API types are introduced. It relaxes immutability validation on `Pod.Spec.Volumes[*].Image.Reference`.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature increase load on the control plane?

Negligible; only standard Pod update validation when users explicitly update `spec.volumes[*].image.reference`.

###### Will enabling / using this feature increase the size or number of objects stored in etcd?

No increase in object count; object size changes only by the byte length difference of the updated image reference string.

###### Will enabling / using this feature result in increased disk usage on nodes?

Temporarily, if multiple revisions of an `ImageVolume` are mounted concurrently by different containers in the same Pod until older containers are recreated and obsolete image layers are garbage-collected by the CRI runtime.

###### Can enabling / using this feature result in high CPU or memory usage on nodes?

No significant impact beyond standard image pull/mount operations when a new image reference is pulled.

###### Can enabling / using this feature result in high bandwidth usage on nodes?

Only proportional to pulling newly referenced OCI image layers when `spec.volumes[*].image.reference` is updated.

### Troubleshooting

###### How does this feature react if the API server and/or kubelet is restarted?

Both `kube-apiserver` and `kubelet` reconstruct desired and actual volume state from etcd and CRI state upon restart. Running containers retain their active mounts, and subsequent container recreations use the latest `spec.volumes[*].image.reference`.

###### What are other known failure modes?

- **Stale mount expectation**: Users updating `spec.volumes[*].image.reference` and expecting already-running containers to see the new files without recreating those containers.
- **Pull failure on recreation**: Specifying an unpullable image reference leaves running containers healthy, but blocks new container starts until fixed.

###### What steps should be taken if SLOs are not being met to determine the cause of the problem?

1. Inspect Pod events (`kubectl describe pod <pod>`) for `Failed` / `ErrImagePull` events on the updated image reference.
2. Verify kubelet logs for volume manager staging/unmount errors for the target Pod UID.
3. Confirm the CRI runtime version supports KEP-4639 OCI image volumes and has sufficient disk space.

## Implementation History

- `2026-11-30`: Enhancement issue kubernetes/enhancements#6535 opened and provisional KEP drafted.

## Drawbacks

- Introduces potential transient skew within a single Pod if multiple containers mount the same `ImageVolume` and only a subset of those containers are recreated.
- Requires kubelet's volume manager to track multiple concurrent mount revisions for the same logical Pod volume name until old containers terminate.

## Alternatives

- **Recreating the entire Pod**: Current behavior; disrupts Pod IP/network identity, sidecars, and ephemeral storage for workloads that only need an artifact update on container restart.
- **Mutable image tags (`:latest`) with `PullAlways`**: Lacks declarative auditability in the Pod spec, makes rollbacks error-prone, and couples updates to external registry state rather than explicit Kubernetes API mutations.
- **In-place mount propagation into running containers**: Violates container filesystem immutability expectations and risks application crashes or torn reads while processes actively read files from the mounted volume.

