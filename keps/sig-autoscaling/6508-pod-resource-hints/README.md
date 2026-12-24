# KEP-6508: Pod Resource Hints for Autoscalers

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [The churn loop](#the-churn-loop)
  - [Why not integrate each pod autoscaler](#why-not-integrate-each-pod-autoscaler)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [Story 1: Startup boost then in-place shrink](#story-1-startup-boost-then-in-place-shrink)
    - [Story 2: Recommendation applied only on recreate](#story-2-recommendation-applied-only-on-recreate)
    - [Story 3: A third-party pod autoscaler](#story-3-a-third-party-pod-autoscaler)
    - [Story 4: Capacity buffers and DaemonSet overhead](#story-4-capacity-buffers-and-daemonset-overhead)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [API](#api)
  - [The resourcehints subresource](#the-resourcehints-subresource)
  - [Validation](#validation)
  - [Writer contract](#writer-contract)
  - [Consumer contract](#consumer-contract)
  - [Notes from the prototypes](#notes-from-the-prototypes)
  - [How VPA would write hints](#how-vpa-would-write-hints)
  - [How Karpenter would read hints](#how-karpenter-would-read-hints)
  - [How Cluster Autoscaler would read hints](#how-cluster-autoscaler-would-read-hints)
  - [Workload-level hints](#workload-level-hints)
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
  - [Scalability](#scalability)
- [Implementation History](#implementation-history)
- [Drawbacks](#drawbacks)
- [Alternatives](#alternatives)
  - [Node autoscalers read each pod autoscaler's CRD](#node-autoscalers-read-each-pod-autoscalers-crd)
  - [Aggregated &quot;pod recommendation&quot; API](#aggregated-pod-recommendation-api)
  - [Pod annotation](#pod-annotation)
  - [Shared CRD](#shared-crd)
  - [Dry-run-only pod create](#dry-run-only-pod-create)
  - [Replacement PodTemplate owned by the workload controller](#replacement-podtemplate-owned-by-the-workload-controller)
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
  - [ ] (R) [all GA Endpoints](https://github.com/kubernetes/community/pull/1806) must be hit by [Conformance Tests](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/conformance-tests.md)
- [ ] (R) Production readiness review completed
- [ ] (R) Production readiness review approved
- [ ] "Implementation History" section is up-to-date for milestone
- [ ] User-facing documentation has been created in [kubernetes/website], for publication to [kubernetes.io]
- [ ] Supporting documentation (e.g. additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes)

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

Pod autoscalers, such as VPA, resize pods by changing their resource requests.
In this KEP, "pod autoscaler" means only this kind, not horizontal autoscalers
such as HPA.

Node autoscalers, such as Cluster Autoscaler and Karpenter, add and remove
nodes. To remove a node, they simulate moving its pods somewhere else. They
only see a pod's current requests, which are often the wrong size for the pod
that replaces it.

This KEP adds `status.resourceHints` to Pod, where a pod autoscaler publishes
the requests a replacement pod would get. Node autoscalers read it from the
Pods they already watch, so they no longer need to understand each pod
autoscaler's CRD.

## Motivation

### The churn loop

The motivating failure is a loop between a pod autoscaler and a node
autoscaler that each act correctly on the information they have.

1. A Deployment's template requests 3 CPU because the app is CPU hungry at
   start. A pod autoscaler boosts at start and shrinks the pod in place to
   500m once it is Ready.
2. The node autoscaler sees a 500m pod on a 4 CPU node and consolidates: it
   picks a 2 CPU node and evicts the pod.
3. The replacement is admitted at 3 CPU, does not fit, and goes Pending.
4. The node autoscaler launches a 4 CPU node. Go to 1.

![The churn loop](churn-loop.svg)

The same mismatch appears whenever a replacement pod would be admitted with
different requests than the running pod has, for example with recreate-only
recommendations (VPA `Initial` and `Recreate`).

### Why not integrate each pod autoscaler

Today a node autoscaler can only get this right by integrating each pod
autoscaler. Karpenter does this for VPA ([karpenter#3134], [karpenter#3235]):
it watches VPA objects, resolves pod owners, and copies VPA's admission logic.
That only works for VPA and breaks when VPA changes. Cluster Autoscaler has no
integration. [kubernetes/autoscaler#9898] asks for one common mechanism
instead.

### Goals

- One vendor-neutral place where any pod autoscaler publishes a pod's
  replacement size, which node autoscalers read without knowing which pod
  autoscaler wrote it.
- Stop the churn loop in both Cluster Autoscaler and Karpenter.
- No hints means today's behavior.

### Non-Goals

- Changing how kube-scheduler or kubelet admit, place, or size pods. Hints are
  advisory.
- Predicting every admission mutation, such as sidecar injection. See the
  [dry-run alternative](#dry-run-only-pod-create).
- Limits, horizontal scaling, and workload-level hints in alpha (see
  [Workload-level hints](#workload-level-hints)).

## Proposal

A node autoscaler deciding whether to move a pod needs two sizes: how much
room the pods already on the destination take, and how big the moved pod will
be when it comes back. The first is already on the Pod as
`max(spec, allocated)`. This KEP adds the second, the `replacement` hint,
written by the pod autoscaler that controls the pod's requests.

### User Stories

#### Story 1: Startup boost then in-place shrink

My Java service needs 3 CPU for about 90 seconds at start and 500m afterwards.
My pod autoscaler boosts it at admission, shrinks it in place, then publishes
`replacement: {app: {cpu: 3}}`. My node autoscaler simulates moving the pod at
3 CPU, sees it will not fit on the smaller node, and leaves it.

![The same pod with a replacement hint](churn-loop-with-hint.svg)

#### Story 2: Recommendation applied only on recreate

My VPA is in `Recreate` mode with a 2 CPU target, but the running pod still
requests 500m. VPA publishes `replacement: {app: {cpu: 2}}`, so the node
autoscaler does not consolidate onto a node that cannot hold the replacement.
If the target is smaller than the current request, the node autoscaler can
consolidate a node it would otherwise keep.

#### Story 3: A third-party pod autoscaler

I run an in-house right-sizer. I implement the writer contract and grant it
`pods/resourcehints`. Cluster Autoscaler and Karpenter honor it with no
changes.

#### Story 4: Capacity buffers and DaemonSet overhead

A `CapacityBuffer` with a `scalableRef` to a VPA-managed Deployment sizes its
placeholder pods from the workload's live pods. With hints, it uses
`replacement` and reserves room for what a new replica will actually request.
The same rule makes node autoscalers size DaemonSet overhead on new nodes from
a DaemonSet pod's `replacement` instead of the template ([karpenter#2346]).

### Notes/Constraints/Caveats

- `replacement` is per container and per resource, merged over the pod's spec.
  Containers and resources the writer does not manage, such as injected
  sidecars, keep their current values.
- Hints are per pod, so pods in a rolling update each reflect their own
  template.
- A new pod has no hint until the writer sets it, since status is reset on
  create. That is safe because a new pod's spec already reflects admission.

### Risks and Mitigations

| Risk | Mitigation |
|---|---|
| Write volume, one patch per pod per recommendation change ([kubernetes/autoscaler#9898]) | Writers write only when the hint changes beyond their threshold (W2, W3). Stable workloads write nothing, and in-place writers add at most one patch per resize. Recreate-only modes rewrite every pod's hint on each recommendation change; [workload-level hints](#workload-level-hints) address this at beta. Operators can give `pods/resourcehints` its own API Priority and Fairness level with a FlowSchema. |
| Stale hint after the writer stops managing a pod | Writers remove their entry (W4). A stale hint that is too large only makes node autoscalers more conservative. One that is too small can still cause churn, so writers publish increases promptly (W3). |
| Buggy or malicious writer inflates hints | Writing needs `pods/resourcehints` RBAC, and validation caps entry count and size. The worst case is extra nodes, traceable through `manager`. |
| Two pod autoscalers disagree | Consumers take the per-resource max across managers. |
| `pods/status` writers such as kubelet overwrite hints | The `pods/status` strategy preserves `status.resourceHints`. |
| Hint larger than any node | Consumers treat the pod as not movable and emit an event naming the manager. |

## Design Details

### API

New fields in `k8s.io/api/core/v1`. All are behind the `PodResourceHints`
feature gate.

```go
type PodStatus struct {
	// ...existing fields...

	// ResourceHints are advisory sizing hints, one entry per manager, written
	// only through the pods/resourcehints subresource. kubelet and
	// kube-scheduler ignore them.
	// +featureGate=PodResourceHints
	// +optional
	// +listType=map
	// +listMapKey=manager
	// +k8s:maxItems=4
	ResourceHints []PodResourceHint `json:"resourceHints,omitempty" protobuf:"bytes,NN,rep,name=resourceHints"`
}

// PodResourceHint is one manager's sizing hints for a pod.
type PodResourceHint struct {
	// Manager is the writer's domain-prefixed name, for example
	// "autoscaling.k8s.io/vpa-updater".
	// +required
	Manager string `json:"manager"`

	// UpdateTime is when the manager last changed this entry.
	// +required
	UpdateTime metav1.Time `json:"updateTime"`

	// Replacement is what a replacement of this pod would request if created
	// now, merged over its spec per container and per resource.
	// +optional
	Replacement *ResourceHintValues `json:"replacement,omitempty"`
}

// ResourceHintValues are requests for some containers and, with pod-level
// resources, for the pod.
type ResourceHintValues struct {
	// Containers lists requests for entries in spec.containers or
	// spec.initContainers. Unlisted containers and resources keep their spec values.
	// +optional
	// +listType=map
	// +listMapKey=name
	Containers []ContainerResourceHint `json:"containers,omitempty"`

	// PodRequests are pod-level requests, used when spec.resources is set.
	// +optional
	PodRequests ResourceList `json:"podRequests,omitempty"`
}

type ContainerResourceHint struct {
	// +required
	Name string `json:"name"`
	// +optional
	Requests ResourceList `json:"requests,omitempty"`
}
```

Example, a startup-boosted pod after its in-place shrink to 500m:

```yaml
status:
  resourceHints:
  - manager: autoscaling.k8s.io/vpa-updater
    updateTime: "2026-10-16T18:02:11Z"
    replacement:
      containers:
      - name: app
        requests: {cpu: "3"}
```

### The resourcehints subresource

`pods/resourcehints` supports `get`, `update` and `patch`, including
server-side apply. Like `pods/resize`, it changes only its own field,
`status.resourceHints`. The `pods` and `pods/status` endpoints preserve stored
hints, so kubelet status updates and user edits never drop them. Each writer
uses server-side apply with its own field manager and touches only its own
entry.

RBAC for a pod autoscaler:

```yaml
- apiGroups: [""]
  resources: ["pods/resourcehints"]
  verbs: ["get", "patch", "update"]
```

Node autoscalers need nothing new. They already `list` and `watch` pods.

When the feature gate is disabled, the subresource is not served, and the
field is dropped on write unless it is already set on the stored object.

### Validation

- At most 4 entries, each with a unique, domain-prefixed `manager` (name segment at most 63 characters).
- Container names must exist in `spec.containers` or `spec.initContainers`. Ephemeral containers are not allowed.
- Quantities are non-negative, and resource names are valid standard or extended names, including hugepages.
- `podRequests` requires `spec.resources`.
- `updateTime` is at most 5 minutes in the future.
- No check against limits, since a replacement may get different limits.

### Writer contract

A manager (a pod autoscaler, or any controller that changes pod requests
at admission) that publishes hints:

1. **W1** sets `replacement` to what its own admission path would give a new pod from the same owner now, including startup boost, for only the containers and resources it controls.
2. **W2** omits `replacement` when it matches the pod's current requests within the writer's actuation threshold.
3. **W3** rewrites an entry only when a value changes beyond that threshold, or when it resizes or evicts the pod, never on a timer alone. It publishes increases promptly. Writers that resize in place update the hint before the resize when it increases, and after when it decreases or is removed.
4. **W4** removes its entry when it stops managing the pod.

### Consumer contract

A node autoscaler that reads hints. `hinted(pod, field)` is the pod's requests
with `field` merged per container and per resource. When the pod sets
pod-level `spec.resources`, `podRequests` is merged over it the same way. With
more than one manager, take the per-container, per-resource max, which is the
churn-safe direction.

1. **C1 Moving a pod.** When simulating eviction of a running pod (consolidation, scale-down, drift, expiration, node repair), size it as `hinted(pod, replacement)`, or `max(spec, allocated)` without a hint. This includes pods re-injected from nodes being drained.
2. **C2 Pending pods.** Do not apply hints to pending pods, since admission already sized them.
3. **C3 Pods that stay.** Size them as today, `max(spec, allocated)`.
4. **C4 Re-evaluation.** Re-evaluate consolidation when a pod's hints change.
5. **C5 Fail open.** Missing or invalid hints mean today's behavior. Never block on hints.
6. **C6 Observability.** Expose which manager's hint changed a decision.

### Notes from the prototypes

Each prototype is one commit on top of the noted upstream commit:

- kube-apiserver (API, subresource, validation):
  [jigisha620/kubernetes@pod-resource-hints-prototype](https://github.com/jigisha620/kubernetes/tree/pod-resource-hints-prototype), on v1.37.1.
- VPA updater (writer):
  [jigisha620/autoscaler@pod-resource-hints-prototype](https://github.com/jigisha620/autoscaler/tree/pod-resource-hints-prototype), on `97af4eb811ef`.
- Karpenter (consumer):
  [jigisha620/karpenter@pod-resource-hints-prototype](https://github.com/jigisha620/karpenter/tree/pod-resource-hints-prototype), on `6eac93bac87e`.
- Cluster Autoscaler (consumer):
  [jigisha620/cluster-autoscaler@pod-resource-hints-prototype](https://github.com/jigisha620/cluster-autoscaler/tree/pod-resource-hints-prototype), on `c75655b2217b`.

In kwok e2e runs of the churn loop, Karpenter without hints made 13
disruptions and created 15 nodes in 6 minutes. With a `replacement` hint it
made none on 1 node in 15 minutes. Cluster Autoscaler with a hint removed no
nodes.

Two findings matter for API review:

- Older typed clients drop `status.resourceHints` on decode, so a
  read-modify-write erases hints. Writers MUST use server-side apply on the
  subresource.
- The subresource must be declared for declarative validation
  (`+k8s:supportsSubresource="/resourcehints"`), or every write fails.

### How VPA would write hints

Informative; the design is owned by VPA maintainers. The updater, which
already holds `pods/resize` RBAC, computes `replacement` with the admission
controller's `GetContainersResourcesForPod`. It writes after each resize or
eviction decision, and when the recommendation crosses its update threshold.
The recommender needs no pod RBAC.

### How Karpenter would read hints

Informative. Karpenter already merges per-container predictions over pods
being moved in `Scheduler.updateCachedPodData`. Hints plug into the same place
for C1, and into `buildDaemonOverheadGroups` for DaemonSet overhead. For C4,
Karpenter marks the cluster unconsolidated when a pod's hints change and
resets `consolidateAfter`. Its VPA source can then be deprecated, as its RFC
plans.

### How Cluster Autoscaler would read hints

Informative. CAS has no pod autoscaler integration today. C1 goes in
`simulator.findPlaceFor`, where `ClearTPURequests` already rewrites requests.
Capacity buffers with a `scalableRef` size placeholder pods from
`replacement`.

Open for CAS maintainers: CAS picks scale-down candidates by utilization
before it simulates, so a node whose pods are large by spec but small by
`replacement` is never simulated. Whether candidate selection should consider
`replacement` is their decision.

### Workload-level hints

Per-pod hints are the alpha deliverable, because every node autoscaler already
watches pods and every workload kind, including CRDs, produces them.
Workload-level hints would cut writes from one per pod to one per workload,
and would let node autoscalers size replicas that do not exist yet.
Candidates are the Workload API ([KEP-4671]) and a `/scale`-like
`resourcehints` subresource on workload kinds. Both would reuse
`PodResourceHint`. The choice is deferred to beta, after alpha measures real
write volumes.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None.

##### Unit tests

- `pkg/apis/core/validation`: every validation rule above.
- `pkg/registry/core/pod`: the `resourcehints` strategy changes only
  `status.resourceHints`. `pods` and `pods/status` updates preserve it, and the
  field is dropped when the gate is disabled.

Coverage targets are set when the implementation PR lands.

##### Integration tests

- `test/integration/pods`: two managers write hints with SSA. Both entries
  survive a kubelet-style `pods/status` update and a `pods/resize` call.
- RBAC: `pods/resourcehints` alone can write hints but not status or spec.
  `pods/status` alone cannot change hints.
- Gate on, write, gate off: the field is preserved and the subresource is not
  served.

##### e2e tests

- Create a pod, publish hints, resize it in place, and check that hints are
  unchanged. Alpha feature tag.
- Out of tree, Karpenter, Cluster Autoscaler and VPA each carry kwok e2e
  tests: the churn loop stops with hints, and VPA publishes `replacement` for
  boosted and recreate-only pods.

### Graduation Criteria

#### Alpha

- Feature gate `PodResourceHints`, default off.
- API, subresource, validation, and unit and integration tests.
- VPA writer prototype and both consumer prototypes stop the churn loop.

#### Beta

- VPA, Cluster Autoscaler and Karpenter support hints in released versions.
- Write volume measured at scale (5000 nodes, 150k pods), and workload-level
  hints decided.
- e2e tests for all subresource operations.

#### GA

- Two releases at beta with no API changes.
- Two independent writers and both node autoscalers in production use.
- Conformance tests for the subresource.

#### Deprecation

N/A.

### Upgrade / Downgrade Strategy

Upgrade: nothing changes until a writer starts publishing. Downgrade to a
version without the field drops hints from storage on the next write of the
object. Consumers fall back to today's behavior (C5).

### Version Skew Strategy

Only kube-apiserver is involved. kubelet does not read or write hints. Kubelets
older than the apiserver send full status updates without the field, and the
`pods/status` strategy preserves stored hints. Node autoscalers built against an
older `k8s.io/api` ignore the field.

## Production Readiness Review Questionnaire

The remaining questions (rollout and rollback planning, monitoring,
dependencies and troubleshooting) will be answered before this KEP moves to
`implementable`.

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `PodResourceHints`
  - Components depending on the feature gate: kube-apiserver
- [x] Other
  - Writers and consumers each have their own opt-in flag.

###### Does enabling the feature change any default behavior?

No. Nothing writes hints until a writer is configured to.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Writers lose the subresource and consumers fall back to today's
behavior. Stored hints stay until the pod's next write.

###### What happens if we reenable the feature if it was previously rolled back?

Preserved hints become visible again, and writers update them on their next
change.

###### Are there any tests for feature enablement/disablement?

Yes, integration tests (see Test Plan).

### Scalability

###### Will enabling / using this feature result in any new API calls?

Yes. Writers patch `pods/resourcehints` only when a hint changes (W2, W3), so
in-place writers add at most one patch per resize. Recreate-only modes write
one patch per pod for each recommendation change; see the write-volume row in
[Risks and Mitigations](#risks-and-mitigations). Consumers make no new calls.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

Pods with hints grow by about 200 to 600 bytes per manager entry, capped by
validation (4 entries).

## Implementation History

- 2026-06-29: [kubernetes/autoscaler#9898] opened.
- 2026-07-09: Karpenter in-place pod vertical scaling RFC merged ([karpenter#3037]).
- 2026-10-13: Karpenter VPA prediction source merged ([karpenter#3235]).
- 2026-10-16: This KEP drafted.
- 2026-10-17: Prototypes of kube-apiserver, VPA (writer), Karpenter and Cluster Autoscaler (consumers). kwok e2e shows the startup-boost churn loop stopping in both node autoscalers.
- 2026-11-11: Scope reduced to the `replacement` hint after reviewing the
  discussion in [karpenter#3037], [kubernetes/autoscaler#9898] and SIG
  Autoscaling Slack. Dry-run drawbacks verified on a test cluster.

## Drawbacks

- Pod status gains a field that neither kubelet nor scheduler uses. Its only
  purpose is coordination between out-of-tree controllers.
- Per-pod writes, even when limited, scale with pod count rather than workload
  count.
- Writers must reimplement nothing, but they must compute `replacement`
  honestly. A writer that cannot predict its own admission output gains little.

## Alternatives

### Node autoscalers read each pod autoscaler's CRD

What Karpenter does today with VPA. It couples every node autoscaler to every
pod autoscaler's schema and admission logic, and cannot see VPA's boosted
value, which is not in VPA status.

### Aggregated "pod recommendation" API

Modeled on `metrics.k8s.io` and favored by VPA maintainers in
[kubernetes/autoscaler#9898]. It allows only one implementer per cluster, and
puts a synchronous call on the node autoscaler's critical path for every
simulated pod.

### Pod annotation

No schema or validation, and writing it needs `pods` patch, which also allows
changing labels and other annotations. It can serve as an out-of-tree stopgap
with the same shape as `PodResourceHint`.

### Shared CRD

Avoids core API changes, but every consumer needs another watch, owner
resolution, and a dependency on whoever installs the CRD.

### Dry-run-only pod create

A node autoscaler dry-runs a create of the replacement from the owner's pod
template and reads the admitted object ([karpenter#3037],
[kubernetes/autoscaler#9898]). It sees every webhook mutation, needs no pod
autoscaler changes, and can be cached per owner. Its drawbacks:

1. **RBAC.** Dry-run needs `create pods` until a dry-run-only permission
   exists ([kubernetes#95449]).
2. **ResourceQuota.** Quota counts the dry-run pod on top of the pod it
   replaces. In a namespace at quota the dry-run is rejected even though the
   real replacement fits after eviction. Reproduced on v1.33 with both `pods`
   and `requests.cpu` quotas.
3. **Requester identity.** The workload controller creates the real
   replacement, and the node autoscaler sends the dry-run, so policies that
   match on the requesting user can treat them differently.
4. **Dry-run can differ from the real create.** Webhooks see `dryRun: true`
   and may skip work, so the result can differ from the real replacement. This
   is allowed, but expected to be rare.

Dry-run is complementary. It also predicts the replacement's shape (sidecars,
labels, tolerations), which hints do not.

### Replacement PodTemplate owned by the workload controller

Proposed in [karpenter#3037](https://github.com/kubernetes-sigs/karpenter/pull/3037#issuecomment-4629353910).
Requires every admission webhook to mutate templates as well as pods.

## Infrastructure Needed (Optional)

None.

[kubernetes/autoscaler#9898]: https://github.com/kubernetes/autoscaler/issues/9898
[karpenter#2346]: https://github.com/kubernetes-sigs/karpenter/issues/2346
[karpenter#3037]: https://github.com/kubernetes-sigs/karpenter/pull/3037
[karpenter#3134]: https://github.com/kubernetes-sigs/karpenter/pull/3134
[karpenter#3235]: https://github.com/kubernetes-sigs/karpenter/pull/3235
[KEP-4671]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-scheduling/4671-gang-scheduling

[kubernetes#95449]: https://github.com/kubernetes/kubernetes/issues/95449
