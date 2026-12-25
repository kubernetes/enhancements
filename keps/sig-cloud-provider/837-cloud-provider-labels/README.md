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
  - [Removal plan](#removal-plan)
    - [v1.39: warn and measure](#v139-warn-and-measure)
    - [v1.40: both gates available, off by default](#v140-both-gates-available-off-by-default)
    - [v1.41: rejection on by default](#v141-rejection-on-by-default)
    - [v1.42: burn down](#v142-burn-down)
    - [v1.43: new nodes stop getting the beta labels](#v143-new-nodes-stop-getting-the-beta-labels)
    - [v1.44 or later: rejection locks on](#v144-or-later-rejection-locks-on)
    - [v1.45 or later: omission locks on](#v145-or-later-omission-locks-on)
    - [Changes outside kubernetes/kubernetes](#changes-outside-kuberneteskubernetes)
  - [User Stories](#user-stories)
    - [Story 1: a cluster admin finds use before anything is rejected](#story-1-a-cluster-admin-finds-use-before-anything-is-rejected)
    - [Story 2: a team depends on a chart it cannot change yet](#story-2-a-team-depends-on-a-chart-it-cannot-change-yet)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [What counts as use](#what-counts-as-use)
  - [Usage metric](#usage-metric)
  - [Read metric](#read-metric)
  - [Correction metric](#correction-metric)
  - [GA labels as the source of truth](#ga-labels-as-the-source-of-truth)
  - [<code>RejectDeprecatedTopologyLabels</code>: the admission plugin](#rejectdeprecatedtopologylabels-the-admission-plugin)
  - [<code>OmitDeprecatedTopologyLabels</code>: the cloud node controller](#omitdeprecatedtopologylabels-the-cloud-node-controller)
  - [Kubelet](#kubelet)
  - [Readers of the beta labels](#readers-of-the-beta-labels)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
    - [Promotion to GA (v1.17)](#promotion-to-ga-v117)
    - [Removal plan: v1.39, no gate](#removal-plan-v139-no-gate)
    - [Alpha (v1.40, both gates)](#alpha-v140-both-gates)
    - [Beta, <code>RejectDeprecatedTopologyLabels</code> (v1.41)](#beta-rejectdeprecatedtopologylabels-v141)
    - [Beta, <code>OmitDeprecatedTopologyLabels</code> (v1.43)](#beta-omitdeprecatedtopologylabels-v143)
    - [GA, <code>RejectDeprecatedTopologyLabels</code> (v1.44 or later)](#ga-rejectdeprecatedtopologylabels-v144-or-later)
    - [GA, <code>OmitDeprecatedTopologyLabels</code> (v1.45 or later)](#ga-omitdeprecatedtopologylabels-v145-or-later)
    - [Deprecation](#deprecation)
  - [Upgrade / Downgrade Strategy](#upgrade--downgrade-strategy)
    - [Promotion to GA (v1.17)](#promotion-to-ga-v117-1)
    - [Removal plan (v1.39 onward)](#removal-plan-v139-onward)
  - [Version Skew Strategy](#version-skew-strategy)
    - [Promotion to GA (v1.17)](#promotion-to-ga-v117-2)
    - [Removal plan (v1.39 onward)](#removal-plan-v139-onward-1)
- [Production Readiness Review Questionnaire](#production-readiness-review-questionnaire)
  - [Feature Enablement and Rollback](#feature-enablement-and-rollback)
  - [Rollout, Upgrade and Rollback Planning](#rollout-upgrade-and-rollback-planning)
  - [Monitoring Requirements](#monitoring-requirements)
  - [Dependencies](#dependencies)
  - [Scalability](#scalability)
  - [Troubleshooting](#troubleshooting)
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

* `kube-apiserver` counts use of the beta labels in two metrics: one for selectors stored in objects, one for label selectors in read requests.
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
* give cluster admins metrics that show where the beta labels are still used, in stored objects and in read requests, before anything is rejected.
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
| v1.39 | none | Usage, read and correction metrics ship. The GA labels become the source of truth. The cloud node controller still writes both sets. |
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
* The deprecation warning also covers `topologyKey` in pod affinity and anti-affinity terms, which it does not cover today.
* `kube-apiserver` increments `apiserver_deprecated_node_label_selector_requests_total` each time a list, watch or deletecollection request on nodes or `PersistentVolume` objects selects on a beta label, and returns a warning on that request.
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
* **A client that lists nodes with a beta label selector stops seeing new nodes** once `OmitDeprecatedTopologyLabels` is on. The request succeeds and returns fewer nodes, so nothing fails visibly. Mitigation: the read metric, the warning on the response and the audit annotation ship in v1.39, and the read metric is part of the criteria for turning the gate on by default.
* **Users of a managed control plane cannot set feature gates.** They depend on their provider to hold a gate off. Mitigation: the per-namespace opt-out needs only write access to the namespace, and providers get the v1.41 and v1.42 usage data before the node-side change in v1.43.
* **The rejection blocks a deploy.** A fresh `helm install`, or a GitOps tool that deletes and recreates a Deployment, is a CREATE. Mitigation: the error names the GA label, and the namespace opt-out restores the old behavior for that namespace. An update to an object that already carries the key is never rejected.
* **A fake controller `ownerReference` skips the rejection.** Accepted. The check is a deprecation ratchet, not a security control, and the usage metric still counts the Pod.
* **The reconcile change reverses which value wins.** Today, when the two labels on a node disagree, the cloud node controller overwrites the GA value with the beta value. From v1.39 it overwrites the beta value with the GA value. Mitigation: the controller sets both labels from the same instance metadata, so they disagree only when something else edited one. The correction metric counts every overwrite.
* **Components outside kubernetes/kubernetes read only the beta labels.** The inventory found beta-only code in the cluster-autoscaler `cherryservers` and `equinixmetal` providers. Mitigation: those fixes are dependencies of the v1.43 step, and nodes registered before v1.43 keep their beta labels.

## Design Details

The sections below define the pieces of the [Removal plan](#removal-plan).

### What counts as use

"Use" of a beta label means one of three things. The plan measures the first two.

| Kind of use | Example | How it is measured |
| --- | --- | --- |
| A selector stored in an object | A `Deployment` with `failure-domain.beta.kubernetes.io/zone` in `nodeSelector` | [Usage metric](#usage-metric), on create and update |
| A label selector in a read request | `kubectl get nodes -l failure-domain.beta.kubernetes.io/zone=us-east-1a` | [Read metric](#read-metric), on list, watch and deletecollection |
| A client that fetches objects and reads the label from them | A controller that lists every node and reads `node.Labels` in its own code | Not visible to `kube-apiserver`. Found by source inventory. |

The usage metric moves only when an object is written. An object stored before v1.39 and never updated is not counted. Pods are the case that covers most workloads: every Pod that a controller creates from an older template is a new write and is counted.

### Usage metric

`apiserver_deprecated_node_label_usage_total` is a counter in `kube-apiserver`, at `ALPHA` stability, from v1.39. It has no feature gate.

| Label | Values |
| --- | --- |
| `label` | The deprecated key, for example `failure-domain.beta.kubernetes.io/zone`. |
| `resource` | The resource in the request, for example `pods`, `deployments`, `storageclasses`. |
| `field` | `nodeSelector`, `nodeAffinity`, `topologySpreadConstraints`, `podAffinity`, `podAntiAffinity`, `allowedTopologies`, `nodeTopology` or `scheduling`. |
| `verb` | `create` or `update`. |

`kube-apiserver` increments the counter wherever it already emits the deprecation warning, which is every place that calls `GetNodeLabelDeprecatedMessage`:

* Pods and pod templates: `nodeSelector`, `nodeAffinity` and `topologySpreadConstraints[].topologyKey` (`pkg/api/pod/warnings.go`).
* `StorageClass` `allowedTopologies` and `CSIStorageCapacity` `nodeTopology` (`pkg/api/storage/util.go`).
* `PersistentVolume` `nodeAffinity` (`pkg/api/persistentvolume/util.go`).
* `RuntimeClass` `scheduling.nodeSelector` (`pkg/api/node/util.go`).

Pod affinity and anti-affinity terms do not get the warning today: `warningsForPodAffinityTerms` checks only for a null `labelSelector`. From v1.39 a beta key in `podAffinity` or `podAntiAffinity` `topologyKey` gets the same warning and is counted.

One request adds one to each `label`, `resource`, `field` series it touches, however many times the key appears in the object. The `verb` label separates new objects from controllers and users re-applying existing ones.

`GetNodeLabelDeprecatedMessage` also covers `beta.kubernetes.io/arch` and `beta.kubernetes.io/os`. The counter includes them under their own `label` values. The feature gates in this KEP act only on the three cloud provider labels.

### Read metric

`apiserver_deprecated_node_label_selector_requests_total` is a counter in `kube-apiserver`, at `ALPHA` stability, from v1.39. It has no feature gate.

| Label | Values |
| --- | --- |
| `label` | The deprecated key named in the label selector of the request. |
| `resource` | `nodes` or `persistentvolumes`, the two resources whose objects carry these labels. |
| `verb` | `list`, `watch` or `deletecollection`. |

`kube-apiserver` increments the counter when a request on one of those resources carries a label selector that names a deprecated key, with any operator. The same request also gets:

* A warning in the response, with the same text as the warning for stored selectors. `kubectl` and client libraries show it to the caller.
* An audit annotation, `k8s.io/deprecated-label-selector`, with the key as its value. The audit event already carries the user and the user agent, so an admin can find which client sent the request. The metric has no client label because user agents are unbounded.

Read requests are never rejected, with either gate on.

This metric matters most for `OmitDeprecatedTopologyLabels`. A client that lists nodes with a beta label selector does not see a node registered after that gate is on, and the request still succeeds. The read metric is the signal for that failure before it happens.

### Correction metric

`cloud_node_controller_topology_label_corrections_total` is a counter in the cloud node controller, at `ALPHA` stability, from v1.39. It has no feature gate.

| Label | Values |
| --- | --- |
| `label` | The key the controller wrote. |
| `reason` | `mismatch` when both labels were present with different values, `missing` when the controller added a label that was absent. |

A cloud node controller that manages every node in a cluster and never reports `mismatch` shows that nothing else writes these labels. A steady `mismatch` count shows that another writer exists and has to be found before `OmitDeprecatedTopologyLabels` is on by default.

### GA labels as the source of truth

From v1.39, with no feature gate:

* `labelReconcileInfo` in `k8s.io/cloud-provider/controllers/node` uses the GA label as `primaryKey` and the beta label as `secondaryKey` for all three pairs. When the two values disagree, the controller overwrites the beta value with the GA value. When the beta label is missing, the controller adds it (`ensureSecondaryExists` stays true).
* When the GA label is missing and the beta label is present, the controller copies the beta value to the GA label. Today the controller skips a node whose primary label is missing, so without this rule a node that carries only beta labels would stop being reconciled.
* `GetZoneKey` in `k8s.io/component-helpers/node/topology` reads the GA keys first and falls back to the beta keys.

Every node registered by a cloud node controller since v1.17 carries both sets with the same values, so these changes alter the result only on a node where something else edited one of the labels.

### `RejectDeprecatedTopologyLabels`: the admission plugin

A new validating admission plugin, `DeprecatedTopologyLabels`, is compiled into `kube-apiserver` and is in the default-enabled set. It does nothing unless the `RejectDeprecatedTopologyLabels` feature gate is on. Pod Security Admission is the precedent for a built-in plugin that decides per namespace from namespace labels.

The plugin checks these objects for the three beta keys:

| Object | Fields | When the gate is on |
| --- | --- | --- |
| Pod templates in `Deployment`, `ReplicaSet`, `StatefulSet`, `DaemonSet`, `Job`, `CronJob`, `ReplicationController`, `PodTemplate` | `nodeSelector`, `nodeAffinity`, `topologySpreadConstraints[].topologyKey`, `podAffinity` and `podAntiAffinity` `topologyKey` | Rejected |
| `Pod` with no controller `ownerReference` | same as above | Rejected |
| `Pod` with a controller `ownerReference` | same as above | Warning only |
| `StorageClass` | `allowedTopologies` | Rejected |
| `RuntimeClass` | `scheduling.nodeSelector` | Rejected |
| `PersistentVolume` | `nodeAffinity` | Warning only |
| `CSIStorageCapacity` | `nodeTopology` | Warning only |

The three warning-only rows are objects that a controller or a provisioner writes from something a person authored earlier. Rejecting them would break scale-up of existing workloads and volume provisioning, which is existing use.

The rule:

* On CREATE, the plugin rejects the object if a checked field uses a beta key.
* On UPDATE, the plugin collects the beta keys used in the checked fields of the old object and of the new object. It rejects the update only if the new object uses a beta key that the old object did not.
* The plugin ignores DELETE and subresource requests.

The error names the field, the GA label to use instead, and the opt-out label.

**Opt-out.** A namespace with the label `node.kubernetes.io/allow-deprecated-topology-labels: "true"` is exempt: the plugin admits objects in that namespace and the warning and the usage metric still apply. The plugin reads namespaces from an informer. An admin lists exempt namespaces with `kubectl get namespaces -l node.kubernetes.io/allow-deprecated-topology-labels=true`. `StorageClass` and `RuntimeClass` are cluster-scoped, so only the feature gate governs them. The plugin stops honoring the label in the release where the gate locks on.

The existing `apiserver_admission_controller_admission_duration_seconds` histogram, with `name="DeprecatedTopologyLabels"` and `rejected="true"`, counts rejections. No new metric is needed for them.

### `OmitDeprecatedTopologyLabels`: the cloud node controller

The gate is registered in `k8s.io/cloud-provider`, so every cloud controller manager built on it gets the same behavior. When the gate is on:

* At node registration the controller sets only the GA labels from the instance metadata. Today it sets both sets.
* During reconcile the controller no longer adds a missing beta label (`ensureSecondaryExists` is false for the three pairs). It still corrects a beta label that is present and disagrees with the GA label.
* The controller never deletes a beta label.

When the gate is turned off again, the controller adds the beta labels back to nodes that lack them the next time it reconciles each node.

cloud-provider-azure forks this controller as `nodemanager` and registers the same gate name with the same behavior.

### Kubelet

The kubelet does not change while the gates are alpha or beta. It keeps the three beta keys in `updateDefaultLabels` and in `kubeletLabels`, the list the `NodeRestriction` admission plugin uses to decide which labels a kubelet may set on its own node. Removing them is a follow-up, no earlier than the release in which `OmitDeprecatedTopologyLabels` locks on.

### Readers of the beta labels

* Readers of node labels read the GA key first from v1.39 and drop the beta fallback when `OmitDeprecatedTopologyLabels` locks on.
* Readers of `PersistentVolume` labels (the scheduler `VolumeZone` plugin, csi-translation-lib) keep the beta fallback.
* The constants in `k8s.io/api` stay, marked deprecated.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

The inventory for [kubernetes/kubernetes#142011](https://github.com/kubernetes/kubernetes/issues/142011) found five test files in kubernetes/kubernetes that use only the beta labels. They move to the GA labels before v1.40 so that turning the gates on does not change their results.

##### Unit tests

Coverage numbers are recorded here before the first implementation PR merges.

- `k8s.io/kubernetes/pkg/api/node`: metric increment per key and field.
- `k8s.io/kubernetes/pkg/api/pod`: metric increment for pods and pod templates, on create and on update, and the new warning for `topologyKey` in pod affinity and anti-affinity terms.
- `k8s.io/kubernetes/pkg/api/storage` and `k8s.io/kubernetes/pkg/api/persistentvolume`: metric increment.
- The `kube-apiserver` list, watch and deletecollection handling (package named in the implementation PR): the read metric, the warning and the audit annotation on `nodes` and `persistentvolumes`, and no count for other resources or other keys.
- `k8s.io/kubernetes/plugin/pkg/admission/deprecatedtopologylabels` (new): every row of the table above with the gate on and off, the CREATE and UPDATE rule, the namespace opt-out, and the opt-out being ignored once the gate is locked.
- `k8s.io/cloud-provider/controllers/node`: GA as primary key, the beta-only node case, both gate states at registration and at reconcile, and the correction metric.
- `k8s.io/component-helpers/node/topology`: `GetZoneKey` with GA only, beta only, both, and both with different values.

##### Integration tests

- `kube-apiserver` with `RejectDeprecatedTopologyLabels` on:
  - A `Deployment` with a beta `nodeSelector` is rejected on create.
  - An existing one is updated without error.
  - Adding a beta key to an existing one is rejected.
  - The same create is admitted in a namespace with the opt-out label.
  - A `Pod` with a controller `ownerReference` is admitted.
- `kube-apiserver` with the gate off: all of the above are admitted, with the warning and the metric.
- `kube-apiserver` in either gate state: a list of nodes with a beta label selector succeeds, returns the warning, increments the read metric and writes the audit annotation.
- Cloud node controller with `OmitDeprecatedTopologyLabels` on: a new node gets only the GA labels; an existing node keeps its beta labels. With the gate turned off again, the new node gets its beta labels on the next reconcile.

##### e2e tests

- An e2e test asserts that every node carries the GA labels, in both gate states.
- A cloud provider e2e job runs with both gates on from v1.40, so that a test or an addon that depends on the beta labels fails in CI before the gates are on by default.

### Graduation Criteria

#### Promotion to GA (v1.17)

Labels for zones, regions and instance-type have been beta since v1.3, they are widely adopted by Kubernetes users.

#### Removal plan: v1.39, no gate

- The three metrics are implemented and documented on the well-known labels page.
- The deprecation warning covers `topologyKey` in pod affinity and anti-affinity terms.
- The GA labels are the source of truth in `labelReconcileInfo` and `GetZoneKey`.

#### Alpha (v1.40, both gates)

- Both gates are implemented and off by default.
- Unit and integration tests from the Test Plan are in place.
- cloud-provider-azure has the same gate in `nodemanager`, or a tracking issue with an owner.

#### Beta, `RejectDeprecatedTopologyLabels` (v1.41)

- The usage and read metrics have shipped in two releases (v1.39 and v1.40).
- No open bug against the admission plugin from alpha.
- The opt-out label and the rejection error are documented.
- The change is announced on dev@kubernetes.io and to SIG Storage, SIG Autoscaling and SIG Cluster Lifecycle one release earlier.

#### Beta, `OmitDeprecatedTopologyLabels` (v1.43)

- Usage metric numbers from v1.41 and v1.42 are recorded in this KEP, from SIG members' clusters and cloud provider CI.
- The correction metric shows no steady `mismatch` count in those clusters.
- The read metric shows no steady count of requests that select `nodes` on a beta label in those clusters.
- cluster-autoscaler node templates no longer set the beta labels, and vsphere-csi-driver defaults to the GA topology keys.
- SIG Cloud Provider reviews the numbers and agrees to turn the gate on by default. If the numbers do not support it, this step moves out and the KEP records why.

#### GA, `RejectDeprecatedTopologyLabels` (v1.44 or later)

- The usage metric shows no growth in `verb="create"` use for two releases.
- No open upgrade-blocking report on [kubernetes/kubernetes#142011](https://github.com/kubernetes/kubernetes/issues/142011).
- The opt-out label is on few enough namespaces that SIG Cloud Provider agrees to stop honoring it.
- The end of the opt-out is announced one release earlier.

#### GA, `OmitDeprecatedTopologyLabels` (v1.45 or later)

- The gate has been on by default for at least two releases.
- The read metric shows no steady count of requests that select `nodes` on a beta label for two releases, in SIG members' clusters and cloud provider CI.
- No open report of a workload that stopped scheduling because a node lacks the beta labels.

#### Deprecation

- The beta labels have been deprecated since v1.17.
- Each feature gate is removed after it locks on, on the schedule the feature gate lifecycle policy sets.
- The constants in `k8s.io/api` are not removed.

### Upgrade / Downgrade Strategy

#### Promotion to GA (v1.17)

There is relatively low risk when it comes to upgrade / downgrade of clusters with respect to this enhancement.
Because we will apply both beta and GA labels to resources, a downgrade scenario would result in resources having a new label that may not necessarily be
consumed by anything else in the system yet. With the beta labels still in place, any features relying on these labels should continue to function as expected.
When we stop applying beta labels to resources in v1.18, newly created resources will have the GA label _only_, but any existing resources carried over will have both
the GA labels and the beta labels. In this scearnio, a downgrade would only cause issues if a new node/volume resource was created
in the newer version (v1.18 or greater) and other resources in the cluster still referenced the deprecated beta resource after a downgrade.
This edge case would only occur if users have not replaced usage of the beta labels with GA labels by v1.18.

#### Removal plan (v1.39 onward)

Upgrade:

* **To v1.39 and v1.40.** No action. The three metrics appear. An admin uses the usage and read metrics to find and fix use of the beta labels.
* **To v1.41.** `RejectDeprecatedTopologyLabels` is on by default. Stored objects are not touched, and controllers keep creating Pods from existing templates. A new object that uses a beta key is rejected. The admin fixes the manifest, sets the opt-out label on the namespace, or turns the gate off.
* **To v1.43.** `OmitDeprecatedTopologyLabels` is on by default. Nodes registered after the cloud controller manager upgrade have no beta labels. Before this upgrade the admin checks that the usage metric shows no remaining use, or turns the gate off.

Downgrade or gate off:

* `RejectDeprecatedTopologyLabels` stores nothing. With the gate off, or on an older `kube-apiserver`, the same requests are admitted with a warning.
* `OmitDeprecatedTopologyLabels` leaves nodes without beta labels. With the gate off, or on an older cloud controller manager, the controller adds the beta labels back on the next reconcile of each node.

### Version Skew Strategy

#### Promotion to GA (v1.17)

No issues should arise from version skew assuming users do not replace usage of beta and GA labels until after all Kubernetes components are upgraded.
In the event that users attempt to update a workload to consume the GA labels in the middle of a cluster upgrade, workloads should eventually run as
expected once the upgrade is complete.

#### Removal plan (v1.39 onward)

* **`kube-apiserver` replicas at different versions.** During an upgrade to v1.41 a request is rejected or admitted depending on which replica serves it. The result is the same once every replica is upgraded.
* **`kube-apiserver` and cloud controller manager.** The two gates are independent. Either binary can be upgraded or have its gate set first.
* **Older scheduler or controllers with a newer cloud controller manager.** A node registered with `OmitDeprecatedTopologyLabels` on has only GA labels. The `GetZoneKey` shipped before v1.39 reads the beta key first and falls back to the GA key, so it returns the same result.
* **Kubelet.** The kubelet and the `NodeRestriction` allow-list do not change, so a kubelet of any supported version that sets a beta label through `--node-labels` keeps working.

## Production Readiness Review Questionnaire

The answers below cover the removal plan. The promotion to GA in v1.17 predates this questionnaire.

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `RejectDeprecatedTopologyLabels`
  - Components depending on the feature gate: `kube-apiserver`
  - Feature gate name: `OmitDeprecatedTopologyLabels`
  - Components depending on the feature gate: cloud controller manager (the `k8s.io/cloud-provider` node controller and the cloud-provider-azure `nodemanager`)
- [x] Other
  - Describe the mechanism: a cluster admin can turn off the `DeprecatedTopologyLabels` admission plugin with `--disable-admission-plugins`, and can exempt one namespace with the label `node.kubernetes.io/allow-deprecated-topology-labels: "true"`.
  - Will enabling / disabling the feature require downtime of the control
    plane? No. Setting a gate needs a restart of that component, as for any flag. The namespace label needs no restart.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No.

The three metrics and the change of source of truth in v1.39 have no feature gate.

###### Does enabling the feature change any default behavior?

Yes.

* With `RejectDeprecatedTopologyLabels` on, `kube-apiserver` rejects requests that add new use of a beta label in the objects listed in [Design Details](#design-details). Today it admits them with a warning.
* With `OmitDeprecatedTopologyLabels` on, a newly registered node carries only the GA labels. Today it carries both sets.
* With no gate, from v1.39 the cloud node controller resolves a disagreement between the two labels in favor of the GA label, and `GetZoneKey` reads the GA keys first.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes, until each gate locks on.

* `RejectDeprecatedTopologyLabels` stores nothing. With the gate off, the same requests are admitted with a warning.
* `OmitDeprecatedTopologyLabels` leaves nodes without beta labels. With the gate off, the cloud node controller adds them back the next time it reconciles each node.

###### What happens if we reenable the feature if it was previously rolled back?

* `RejectDeprecatedTopologyLabels`: rejection resumes. Objects created while the gate was off count as existing use, so updates that keep the same beta keys are admitted.
* `OmitDeprecatedTopologyLabels`: nodes registered from then on get only the GA labels. Nodes that already carry beta labels keep them.

###### Are there any tests for feature enablement/disablement?

Not yet. The unit tests in the [Test Plan](#test-plan) run every case in both gate states, and the integration test for `OmitDeprecatedTopologyLabels` turns the gate on, off and on again against the same node. Both are added with the alpha implementation.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

Neither gate evicts a Pod or edits a stored object, so running Pods are not affected.

* `RejectDeprecatedTopologyLabels` can fail a deploy pipeline that creates objects with beta keys, for example a fresh `helm install`.
* `OmitDeprecatedTopologyLabels` can leave new Pods `Pending`. A Pod that selects on a beta label does not schedule onto a node registered after the gate is on. As nodes are replaced, the capacity available to that workload shrinks.
* A rollback of `OmitDeprecatedTopologyLabels` depends on the cloud node controller reconciling every node. Until it does, some nodes still lack the beta labels.

###### What specific metrics should inform a rollback?

* `apiserver_admission_controller_admission_duration_seconds_count{name="DeprecatedTopologyLabels",rejected="true"}` rising after an upgrade.
* `scheduler_pending_pods` rising after a cloud controller manager upgrade while `apiserver_deprecated_node_label_usage_total` is still increasing.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Not yet. Each gate is tested through upgrade, downgrade and upgrade before it moves to beta, and the result is recorded here.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

Yes. This is the removal plan for three node labels that have been deprecated since v1.17. No API type, field or flag is removed.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

* `apiserver_deprecated_node_label_usage_total` above zero shows that workloads still use the beta labels. Its `resource`, `field` and `verb` labels show where.
* `apiserver_deprecated_node_label_selector_requests_total` above zero shows that clients still select nodes or `PersistentVolume` objects on the beta labels. The `k8s.io/deprecated-label-selector` audit annotation shows which client.
* `kubectl get namespaces -l node.kubernetes.io/allow-deprecated-topology-labels=true` lists the namespaces that opted out.
* `kubectl get nodes -l '!failure-domain.beta.kubernetes.io/zone'` lists the nodes registered without beta labels.

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: with `RejectDeprecatedTopologyLabels` on, creating a `Deployment` with a beta `nodeSelector` returns an error from the `DeprecatedTopologyLabels` admission plugin. With `OmitDeprecatedTopologyLabels` on, `kubectl get node <name> --show-labels` on a new node shows the GA labels and no beta labels.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

No new SLO. The admission plugin runs inside the existing API request latency SLO.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `apiserver_admission_controller_admission_duration_seconds` with `name="DeprecatedTopologyLabels"`
  - Components exposing the metric: `kube-apiserver`
  - Metric name: `apiserver_deprecated_node_label_usage_total`
  - Components exposing the metric: `kube-apiserver`
  - Metric name: `apiserver_deprecated_node_label_selector_requests_total`
  - Components exposing the metric: `kube-apiserver`
  - Metric name: `cloud_node_controller_topology_label_corrections_total`
  - Components exposing the metric: cloud controller manager

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

Nothing measures a client that fetches objects with no label selector and reads the beta label from them. `kube-apiserver` cannot see that, so it stays with the source inventory.

A gauge in `kube-controller-manager` of nodes whose beta and GA labels disagree would cover nodes that no cloud controller manager reconciles. It is left out for now because `kubectl get nodes` with a label selector answers the same question. SIG Cloud Provider can add it if the correction metric proves too narrow.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

* `OmitDeprecatedTopologyLabels` takes effect only in a cloud controller manager built on a `k8s.io/cloud-provider` release that has the gate.
* `RejectDeprecatedTopologyLabels` has no dependency.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No. The admission plugin reads namespaces from the shared informer that `kube-apiserver` already runs. With `OmitDeprecatedTopologyLabels` on, the cloud node controller writes fewer labels.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No. A namespace that opts out gains one label. A node registered with `OmitDeprecatedTopologyLabels` on is smaller by three labels.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Not measurably. The plugin walks the same selector fields that the warning code already walks on every create and update. The read check looks at the label selector that `kube-apiserver` has already parsed, on list, watch and deletecollection requests for two resources.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No. The usage metric is bounded by five label keys, eight fields, two verbs and the resources in the table in [Design Details](#design-details). The read metric is bounded by five label keys, two resources and three verbs.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

The admission plugin runs inside `kube-apiserver` and adds no call to etcd. The cloud node controller cannot register or reconcile nodes while the API server is unavailable, as today.

###### What are other known failure modes?

  - A deploy is rejected because a manifest uses a beta label.
    - Detection: the API error names the `DeprecatedTopologyLabels` plugin and the field. The admission metric shows `rejected="true"`.
    - Mitigations: change the manifest to the GA label, set the opt-out label on the namespace, or turn `RejectDeprecatedTopologyLabels` off.
    - Diagnostics: the API error. The plugin does not log admitted requests.
    - Testing: covered by the integration tests in the Test Plan.
  - Pods stay `Pending` after nodes are replaced, because they select on a beta label that new nodes lack.
    - Detection: `FailedScheduling` events that report a node selector or node affinity mismatch, with `apiserver_deprecated_node_label_usage_total` above zero.
    - Mitigations: turn `OmitDeprecatedTopologyLabels` off. The cloud node controller adds the beta labels back on its next reconcile of each node.
    - Diagnostics: `kubectl get node <name> --show-labels` shows whether the beta labels are back on a node.
    - Testing: covered by the integration test that turns the gate on and off.
  - The namespace informer has not synced when a request arrives.
    - Detection: the request fails with an error from the plugin.
    - Mitigations: none needed. The plugin waits for the informer, as other namespace-aware plugins do, and the client retries.
    - Diagnostics: the API error.
    - Testing: unit test.

###### What steps should be taken if SLOs are not being met to determine the problem?

Check `apiserver_admission_controller_admission_duration_seconds` for `name="DeprecatedTopologyLabels"`. If the plugin is the cause, turn it off with `--disable-admission-plugins=DeprecatedTopologyLabels` or turn the gate off.

## Implementation History

- 2019-02-15: KEP created.
- v1.17: components apply the GA labels alongside the beta labels. The beta labels are deprecated.
- v1.21: the planned removal steps do not happen.
- 2026-09: inventory of remaining use of the beta labels, tracked in [kubernetes/kubernetes#142011](https://github.com/kubernetes/kubernetes/issues/142011).
- 2026-12: KEP updated with the removal plan, targeting v1.39.

## Drawbacks [optional]

There are valid reasons why we should not move forward with this KEP. Replacing labels requires a lot of work to ensure plenty of time for deprecating warnings
and that no existing behavior has changed. There is also a chance that users may choose (for whatever reason) to never replace beta labels with GA labels until something in the
Kubernetes cluster no longer works. This poses a risk to Kubernetes users that may indicate this effort is not worth the risk/time involved.

Drawbacks of the removal plan:

* It spans seven releases (v1.39 to v1.45) and adds two feature gates, an admission plugin and two metrics, for labels that already have working replacements. Writing both sets forever would cost less engineering.
* The admission plugin stays in `kube-apiserver` after the gate locks on, for as long as the rejection exists.
* The per-namespace opt-out is one more thing for a cluster admin to learn, and it stops working at lock-on.

## Alternatives [optional]

* continue to use beta labels until a V2 of Nodes / PersistentVolumes is developed and breaking changes are acceptable.
* continue to use existing beta labels forever

Alternatives considered for the removal plan:

* **One feature gate for both effects.** Simpler to announce. Each binary reads its own `--feature-gates` flag, so one name would not save an admin a step, and it would tie the node-side change to the same release as the rejection.
* **Both gates on by default in v1.41.** This is the sequence SIG Cloud Provider first discussed. Stopping the writes can break existing workloads as nodes are replaced, and users of a managed control plane cannot turn a gate off. The plan turns only the rejection on in v1.41 and waits for two releases of usage data before the node-side change.
* **Rejection in API validation.** Validation sits next to the existing warning and can compare against the old object. It cannot read a namespace, so the only opt-out would be the gate for the whole cluster.
* **A namespace annotation for the opt-out.** A label can be selected on, so an admin can list the exempt namespaces. Pod Security Admission uses namespace labels the same way.
* **No per-namespace opt-out.** One team that still depends on the beta labels would force the whole cluster to turn the gate off.
* **A `ValidatingAdmissionPolicy` that each admin installs.** This moves the work from the project onto every cluster admin and gives no shared default.
* **Reject every object that carries a beta key.** Rejecting Pod CREATE breaks scale-up of existing workloads, and rejecting `PersistentVolume` CREATE breaks provisioning with drivers that still default to the beta keys.
* **Fold the usage count into `apiserver_requested_deprecated_apis`.** That metric tracks deprecated API versions, not field values.
* **A client label on the read metric.** User agents are unbounded, so the client identity goes in the audit annotation.
* **A `kube-scheduler` counter for scheduling decisions that evaluate a beta key.** It would count objects stored before v1.39 that are never rewritten. It adds a component and a SIG to the plan for a case the Pod create count already covers for workloads. It is a follow-up if the usage metric proves too narrow.
* **A fixed lock-on release.** The number of clusters that still use the beta labels is unknown until the v1.39 metric ships, so the plan states the earliest release and the exit criteria.
