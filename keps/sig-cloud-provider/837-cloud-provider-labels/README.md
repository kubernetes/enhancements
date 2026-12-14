# Promoting Cloud Provider Labels to GA

## Table of Contents

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Implementation Details/Notes/Constraints [optional]](#implementation-detailsnotesconstraints-optional)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Test Plan](#test-plan)
  - [Graduation Criteria](#graduation-criteria)
  - [Upgrade / Downgrade Strategy](#upgrade--downgrade-strategy)
  - [Version Skew Strategy](#version-skew-strategy)
- [Implementation History](#implementation-history)
- [Drawbacks [optional]](#drawbacks-optional)
- [Alternatives [optional]](#alternatives-optional)
<!-- /toc -->

## Release Signoff Checklist

- [X] kubernetes/enhancements issue in release milestone, which links to KEP (this should be a link to the KEP location in kubernetes/enhancements, not the initial KEP PR)
- [ ] KEP approvers have set the KEP status to `implementable`
- [ ] Design details are appropriately documented
- [ ] Test plan is in place, giving consideration to SIG Architecture and SIG Testing input
- [ ] Graduation criteria is in place
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

## Summary

When node and volume resources are created in Kubernetes, labels should be applied based on the underlying cloud provider of the Kubernetes cluster.
These labels contain cloud provider information that may be critical to some advanced features (mainly scheduling).
When these labels were first introduced, they were prefixed with "beta" as the maturity and usage of these labels were not known at the time.

Today, the cloud provider specific labels are:
* `beta.kubernetes.io/instance-type`
* `failure-domain.beta.kubernetes.io/zone`
* `failure-domain.beta.kubernetes.io/region`

This KEP proposes to remove the beta labels and replace them with their GA equivalents:
* `node.kubernetes.io/instance-type`
* `topology.kubernetes.io/zone`
* `topology.kubernetes.io/region`

The GA labels shipped in v1.17 and the beta labels were deprecated in the same release. The removal steps this KEP planned for v1.21 did not happen. As of v1.38 the `k8s.io/cloud-provider` node controller and the cloud-provider-azure `nodemanager` still write all three beta labels to every node, and `GetZoneKey` still reads the beta keys first.

This update replaces the v1.21 steps with a removal plan that starts in v1.39:

* `kube-apiserver` counts use of the beta labels in a metric.
* The `RejectDeprecatedTopologyLabels` feature gate rejects new use of the beta labels while existing use burns down.
* The `OmitDeprecatedTopologyLabels` feature gate stops the cloud controller manager from writing the beta labels to new nodes.
* Each gate locks on only once the metric shows the beta labels are no longer relied on: `RejectDeprecatedTopologyLabels` no earlier than v1.44, `OmitDeprecatedTopologyLabels` no earlier than v1.45.

No phase removes a label from an existing node or object.

## Motivation

The labels mentioned above are consumed by almost all Kubernetes clusters that have cloud providers enabled. Given their maturity and widespread use, we should
promote these labels from beta to GA.

The beta labels have been deprecated since v1.17 and are still written to every node in v1.38. A deprecation with no removal path has a cost:

* Every node carries two sets of labels with the same values, and docs keep teaching the old set. The inventory in [kubernetes/kubernetes#142011](https://github.com/kubernetes/kubernetes/issues/142011) found 12 translated pages on kubernetes.io that still present the beta keys as current.
* The node controller reconciles with the beta label as the source of truth (`labelReconcileInfo` carries a "switch the primary key to GA labels in v1.21" TODO). When the two values disagree, the deprecated label wins.
* The number of clusters that still select on the beta keys is unknown. Source scans cover repositories, not workload manifests. The API server warns on each use, but an admin cannot count or alert on a warning.

A release note is not enough to remove labels that have worked in node selectors since v1.3. Removal needs a metric admins can use to find use in their clusters, a gate that blocks new use with a per-namespace opt-out, and several releases of evidence before the gate locks on. That is the bar set on [kubernetes/enhancements#837](https://github.com/kubernetes/enhancements/issues/837), and this update is written to meet it.

### Goals

* promote cloud provider node/volume labels to GA with minimal visible changes to users.
* remove the usage of "beta" cloud provider node/volume labels without breaking compatibility guaranetees. This will span many Kubernetes versions as per the Kubernetes deprecation policy.
* give cluster admins a metric that shows where the beta labels are still used, before anything is rejected.
* make the GA labels the source of truth wherever a component reads or reconciles both sets (`labelReconcileInfo`, `GetZoneKey`).
* block new use of the beta labels in objects that people author, with a per-namespace opt-out, while existing use burns down.
* stop writing the beta labels to newly registered nodes.
* lock each feature gate on only after its exit criteria in [Graduation Criteria](#graduation-criteria) are met, no earlier than v1.44 for `RejectDeprecatedTopologyLabels` and v1.45 for `OmitDeprecatedTopologyLabels`.

### Non-Goals

* introducing more labels
* changing the behaviour of these labels within the Kubernetes system.
* removing the beta labels from existing nodes, volumes or any other object. No component deletes them at any phase.
* removing the `k8s.io/api` constants (`LabelFailureDomainBetaZone`, `LabelFailureDomainBetaRegion`, `LabelInstanceType` and the `LabelZoneFailureDomain` / `LabelZoneRegion` aliases). cloud-provider-azure, cluster-autoscaler, karpenter and vsphere-csi-driver import them.
* removing the beta fallback from components that read labels on `PersistentVolume` objects (the scheduler `VolumeZone` plugin, csi-translation-lib). Long-lived PVs can carry only the beta keys.
* rejecting `PersistentVolume` objects, or Pods created by a controller, that carry the beta keys. Both stay warn-only.

## Proposal

In order to promote these labels to GA safely, there will be a period in which both the "beta" and "GA" labels are applied to node and volume objects.
This is required in order to maintain backwards compatibility as many clusters rely on the beta labels today.

For the case of existing resources, keeping the beta labels is a requirement in order for existing workloads to behave as expected. A mechanism to populate existing resources
with the new GA versions of the labels will also be needed. For the case of new resources, both labels are still required as workloads may still consume the beta labels in some other resource
that was not updated yet to use the GA labels. One possible example is where a deployment may still use the beta zone label (`failure-domain.beta.kubernetes.io/zone`) as a
nodeSelector and not applying the beta labels to new nodes would mean new nodes in that zone would not be considered when pods are being scheduled.

### Implementation Details/Notes/Constraints [optional]

Here is a break down of the implementation steps:

1) [v1.17] update components to apply both the GA and beta labels to nodes & volumes.
2) [v1.17] deprecate the beta labels.
3) [v1.17] update the appropriate release notes & documentation to promote the use of GA labels over beta labels.
4) [v1.18] continue to promote usage of GA labels over beta labels.
5) [v1.19] continue to promote usage of GA labels over beta labels.
6) [v1.20] continue to promote usage of GA labels over beta labels.
7) [v1.21] components that consume the beta labels will be updated to only check for GA labels.
8) [v1.21] stop applying beta labels to new resources, existing resources will continue to have those labels unless manually removed.

Steps 1 to 3 shipped in v1.17. Steps 7 and 8 did not happen: as of v1.38 components still read the beta labels first and the cloud node controller still applies them to new nodes. The [Removal plan](#removal-plan) below replaces steps 7 and 8.

### Removal plan

The plan follows the bar set on [kubernetes/enhancements#837](https://github.com/kubernetes/enhancements/issues/837): measure first, block new use while existing use burns down, and lock on only with evidence. No phase removes a label from an existing node or object.

| Release | Feature gates | What changes |
| --- | --- | --- |
| v1.39 | none | Usage metric and correction metric ship. The GA labels become the source of truth. The cloud node controller still writes both sets. |
| v1.40 | both alpha, off by default | `RejectDeprecatedTopologyLabels` and `OmitDeprecatedTopologyLabels` are available. |
| v1.41 | `RejectDeprecatedTopologyLabels` beta, on by default | New use of the beta labels is rejected. A namespace can opt out. |
| v1.42 | no change | Burn down. Metric numbers are recorded in this KEP. |
| v1.43 | `OmitDeprecatedTopologyLabels` beta, on by default | Newly registered nodes no longer get the beta labels. |
| v1.44 or later | `RejectDeprecatedTopologyLabels` GA, locked on | The namespace opt-out stops being honored. |
| v1.45 or later | `OmitDeprecatedTopologyLabels` GA, locked on | The code that writes the beta labels is deleted. |

The two lock-on releases are the earliest possible. Each gate locks on only when its exit criteria in [Graduation Criteria](#graduation-criteria) are met.

#### v1.39: warn and measure

No feature gate. Nothing is rejected and no label is removed.

* `kube-apiserver` increments `apiserver_deprecated_node_label_usage_total` each time it emits the existing deprecation warning for a beta label.
* The cloud node controller increments `cloud_node_controller_topology_label_corrections_total` each time it corrects a label that disagrees with its counterpart.
* `labelReconcileInfo` in the cloud node controller switches its primary key to the GA label. It still adds the beta label when the beta label is missing.
* `GetZoneKey` reads the GA keys first and falls back to the beta keys.
* The deprecation warning text names this timeline.

#### v1.40: both gates available, off by default

* `RejectDeprecatedTopologyLabels` (`kube-apiserver`) enables a validating admission plugin. The plugin rejects the beta labels in objects that people author, on CREATE, and on UPDATE only when the key was not in the old object. A namespace label opts a namespace out. Pods created by a controller and `PersistentVolume` objects stay warn-only.
* `OmitDeprecatedTopologyLabels` (cloud controller manager) stops the cloud node controller from writing the beta labels to newly registered nodes. Nodes that already carry the beta labels keep them.

#### v1.41: rejection on by default

`RejectDeprecatedTopologyLabels` moves to beta and is on by default. A cluster admin who is not ready labels the affected namespaces, or turns the gate off for the whole cluster. The cloud node controller still writes the beta labels to new nodes, so workloads that already select on them keep scheduling.

#### v1.42: burn down

No gate changes. SIG Cloud Provider collects the usage metric from SIG members' clusters and cloud provider CI, fixes what it surfaces, and records the numbers in this KEP.

#### v1.43: new nodes stop getting the beta labels

`OmitDeprecatedTopologyLabels` moves to beta and is on by default. This is the first step that can affect existing workloads: a Pod that selects on a beta label does not schedule onto a node registered after the upgrade. The two releases of usage data from v1.41 and v1.42 decide whether this step holds or moves out. An admin can turn the gate off.

#### v1.44 or later: rejection locks on

`RejectDeprecatedTopologyLabels` moves to GA and is locked on. The namespace opt-out stops being honored, announced one release earlier.

#### v1.45 or later: omission locks on

`OmitDeprecatedTopologyLabels` moves to GA and is locked on. Readers of node labels drop the beta fallback. Readers of `PersistentVolume` labels keep it.

#### Changes outside kubernetes/kubernetes

* cloud-provider-azure forks the cloud node controller as `nodemanager`. It makes the same changes on the same releases, in its own repo.
* cluster-autoscaler sets the beta labels on scale-from-zero node templates for several providers. Those templates stop setting them before v1.43.
* vsphere-csi-driver uses the beta keys as its default topology keys when `TopologyCategory` is unset. That default moves to the GA keys before v1.43.

The last two are owned by SIG Autoscaling and the vSphere CSI maintainers. This KEP tracks them as dependencies of the v1.43 step.

### User Stories

#### Story 1: a cluster admin finds use before anything is rejected

A cluster admin upgrades to v1.39 and queries `apiserver_deprecated_node_label_usage_total`. The `resource` and `field` labels show that two Deployments use `failure-domain.beta.kubernetes.io/zone` in `nodeSelector`. The admin moves both to `topology.kubernetes.io/zone` and watches the counter stop increasing, two releases before the rejection is on by default.

#### Story 2: a team depends on a chart it cannot change yet

A team installs a third-party Helm chart that sets `beta.kubernetes.io/instance-type` in a pod template. On v1.41 the install is rejected, and the error names the GA label. The cluster admin sets the opt-out label on that team's namespace. The chart installs, the usage metric keeps counting it, and every other namespace stays protected.

### Risks and Mitigations

* duplicate labels that do the same thing can be confusing/annoying for users
* post v1.18 Kubernetes clusters may have danging labels that provide no function
* improper handling of labels can lead to critical bugs in scheduling / volume topology / node registration / etc.

Risks added by the removal plan, each with its mitigation:

* **A workload that selects on a beta label stops scheduling onto new nodes** once `OmitDeprecatedTopologyLabels` is on. Mitigation: the usage metric ships in v1.39, four releases before the gate is on by default. The gate turns on by default only after two releases of usage data, and an admin can turn it off until it locks.
* **Users of a managed control plane cannot set feature gates.** They depend on their provider to hold a gate off. Mitigation: the per-namespace opt-out needs only write access to the namespace, and providers get the v1.41 and v1.42 usage data before the node-side change in v1.43.
* **The rejection blocks a deploy.** A fresh `helm install`, or a GitOps tool that deletes and recreates a Deployment, is a CREATE. Mitigation: the error names the GA label, and the namespace opt-out restores the old behavior for that namespace. An update to an object that already carries the key is never rejected.
* **A fake controller `ownerReference` skips the rejection.** Accepted. The check is a deprecation ratchet, not a security control, and the usage metric still counts the Pod.
* **The reconcile change reverses which value wins.** Today, when the two labels on a node disagree, the cloud node controller overwrites the GA value with the beta value. From v1.39 it overwrites the beta value with the GA value. Mitigation: the controller sets both labels from the same instance metadata, so they disagree only when something else edited one. The correction metric counts every overwrite.
* **Components outside kubernetes/kubernetes read only the beta labels.** The inventory found beta-only code in the cluster-autoscaler `cherryservers` and `equinixmetal` providers. Mitigation: those fixes are dependencies of the v1.43 step, and nodes registered before v1.43 keep their beta labels.

## Design Details

### Test Plan

**Note:** *Section not required until targeted at a release.*

TBD

### Graduation Criteria

Labels for zones, regions and instance-type have been beta since v1.3, they are widely adopted by Kubernetes users.


### Upgrade / Downgrade Strategy

There is relatively low risk when it comes to upgrade / downgrade of clusters with respect to this enhancement.
Because we will apply both beta and GA labels to resources, a downgrade scenario would result in resources having a new label that may not necessarily be
consumed by anything else in the system yet. With the beta labels still in place, any features relying on these labels should continue to function as expected.
When we stop applying beta labels to resources in v1.18, newly created resources will have the GA label _only_, but any existing resources carried over will have both
the GA labels and the beta labels. In this scearnio, a downgrade would only cause issues if a new node/volume resource was created
in the newer version (v1.18 or greater) and other resources in the cluster still referenced the deprecated beta resource after a downgrade.
This edge case would only occur if users have not replaced usage of the beta labels with GA labels by v1.18.

### Version Skew Strategy

No issues should arise from version skew assuming users do not replace usage of beta and GA labels until after all Kubernetes components are upgraded.
In the event that users attempt to update a workload to consume the GA labels in the middle of a cluster upgrade, workloads should eventually run as
expected once the upgrade is complete.

## Implementation History

- the `Summary` and `Motivation` sections being merged signaling SIG acceptance
- the `Proposal` section being merged signaling agreement on a proposed design

## Drawbacks [optional]

There are valid reasons why we should not move forward with this KEP. Replacing labels requires a lot of work to ensure plenty of time for deprecating warnings
and that no existing behavior has changed. There is also a chance that users may choose (for whatever reason) to never replace beta labels with GA labels until something in the
Kubernetes cluster no longer works. This poses a risk to Kubernetes users that may indicate this effort is not worth the risk/time involved.

## Alternatives [optional]

* continue to use beta labels until a V2 of Nodes / PersistentVolumes is developed and breaking changes are acceptable.
* continue to use existing beta labels forever
