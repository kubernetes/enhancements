# KEP-6579: HPA topology-aware scaling

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1 (Optional)](#story-1-optional)
    - [Story 2 (Optional)](#story-2-optional)
    - [Story 3 (Optional)](#story-3-optional)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
  - [Risks and Mitigations](#risks-and-mitigations)
    - [Scale-in under in-zone routing](#scale-in-under-in-zone-routing)
    - [Over-provisioning](#over-provisioning)
    - [Runaway scale-out while new pods wait for nodes](#runaway-scale-out-while-new-pods-wait-for-nodes)
    - [Changes for HPAs that do not use the field](#changes-for-hpas-that-do-not-use-the-field)
    - [Controller startup and the node cache](#controller-startup-and-the-node-cache)
    - [Compatibility with existing tools](#compatibility-with-existing-tools)
    - [Security and UX review](#security-and-ux-review)
- [Design Details](#design-details)
  - [API](#api)
  - [Controller](#controller)
    - [Wiring](#wiring)
    - [Finding the domain of a pod](#finding-the-domain-of-a-pod)
    - [Computing the ratio](#computing-the-ratio)
    - [Reported status](#reported-status)
    - [Worked examples](#worked-examples)
  - [Open questions](#open-questions)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
      - [Manual validation on a multi-zone cluster](#manual-validation-on-a-multi-zone-cluster)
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
  - [API shape](#api-shape)
  - [How per-domain values combine](#how-per-domain-values-combine)
  - [Pods without a domain](#pods-without-a-domain)
  - [Reported status and controller wiring](#reported-status-and-controller-wiring)
  - [Solutions outside the HPA](#solutions-outside-the-hpa)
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
- [ ] Supporting documentation, such as additional design documents, links to mailing list discussions and SIG meetings, relevant PRs and issues, and release notes

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

The [Horizontal Pod Autoscaler][] (HPA) averages each per-pod metric over every pod of its target and scales on the ratio of that average to the target.
When a Service keeps traffic inside a zone, each zone's pods carry only that zone's load.
A zone with too few pods for its traffic then runs far above target while the average stays below it, and the HPA does not scale.

This KEP adds an optional alpha field, `spec.topology`, to the HorizontalPodAutoscaler in `autoscaling/v2` and `autoscaling/v1`.
With the field set, the HPA controller also evaluates Resource, ContainerResource, and Pods metrics for each topology domain, such as each zone, and scales on the domain with the highest ratio of current value to target.
It keeps the larger of that replica count and today's.

For example, take 8 pods in 4 zones and a CPU target of 70%, with the 2 pods in one zone at 125% of their request and the other 6 at 50%.
The average is 68%, within the default 10% tolerance, so today the HPA keeps 8 replicas.
With `spec.topology.key: topology.kubernetes.io/zone`, it sees 125% and scales to 15.

HPAs without the field compute exactly what they compute today.
The HPA still sets only the replica count, and scale-in removes pods without regard to domains, so it can remove the pods that fixed the hot domain.
With real `PreferSameZone` traffic, this made the HPA flap in 3 of 3 counted passes on each test cluster.
With one node per zone, the HPA still flapped in 2 of 2 counted passes with scale-in paced to 1 pod per 60 seconds, and in 0 of 3 with a 0.2 scale-down tolerance added.
We propose both as defaults from beta for HPAs with the field.
The field is behind the `HPATopologyAwareScaling` feature gate, which is off by default.

[Horizontal Pod Autoscaler]: https://kubernetes.io/docs/tasks/run-application/horizontal-pod-autoscale/

## Motivation

[Topology aware routing][kep-2433], the Service [`trafficDistribution`][kep-4444] field set to [`PreferSameZone`][kep-3015], and mesh locality load balancing keep each zone's requests on that zone's pods, to cut cross-zone latency and data transfer cost.
The load on one pod is then its zone's traffic divided by its zone's pod count.
Pods per zone and traffic per zone diverge in normal operation:

- A rollout surge, or a zone failure and recovery, leaves one zone with fewer pods than the others.
- A capacity shortage in one zone makes the scheduler place pods in other zones under a `ScheduleAnyway` spread constraint.
- Clients are not spread evenly across zones.

Issue [#139434][] describes one zone at 95% CPU and two at 10%, an average of about 38%, where the HPA does not react and the hot zone's pods fail under load.

The workaround today, one Deployment and one HPA per zone, multiplies manifests, rollouts, and disruption budgets by the number of zones, fixes a static minimum per zone, and does not scale across many services.
It does size and scale in each zone on its own, which this KEP does not.

In [#139434][], a SIG Autoscaling tech lead said that per-domain scale-out is worth exploring, but that scale-in balancing and placement are outside the HPA, because the target's controller chooses which pods to delete and the scheduler places pods.
This KEP takes the scale-out part, and leaves scale-in balancing to [#124149][].

[#139434]: https://github.com/kubernetes/kubernetes/issues/139434
[#124149]: https://github.com/kubernetes/kubernetes/issues/124149
[#143308]: https://github.com/kubernetes/kubernetes/issues/143308
[kep-2433]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/2433-topology-aware-hints
[kep-4444]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/4444-service-traffic-distribution
[kep-3015]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/3015-prefer-same-node
[kep-5982]: https://github.com/kubernetes/enhancements/pull/6502
[KEP-4742]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-node/4742-node-topology-downward-api
[kep-853]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-autoscaling/853-configurable-hpa-scale-velocity
[kep-4951]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-autoscaling/4951-configurable-hpa-tolerance
[kep-6003]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-autoscaling/6003-configurable-hpa-sync-period
[api-conventions]: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md
[api-changes]: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api_changes.md

### Goals

- Scale out when any one domain is above target beyond tolerance, even if the average is below target.
- Never recommend fewer replicas than the same HPA without `spec.topology`.
- Scale in only when the whole workload and every domain with samples from ready pods are below target.
- Keep every decision unchanged for HPAs without `spec.topology`, and for every HPA when the feature gate is off.
- Apply the existing HPA rules for tolerance, unready and missing pods, `behavior`, and stabilization, apart from the beta scale-in defaults.
- Report the hottest domain's value in `status.currentMetrics`.
- Add no API calls per HPA sync.

### Non-Goals

- Choosing which pods to delete on scale-in. [#124149][] tracks zone-aware victim selection.
- Placing new pods in a given domain.
- Per-domain replica counts, or a minimum and maximum per domain.
- Per-domain evaluation of Object and External metrics, which have one value for the whole workload.
- Aggregations other than `Max` in alpha.
- Changing how traffic is routed.

## Proposal

An HPA that uses `spec.topology`, defined in [API](#api), looks like this:

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: checkout
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: checkout
  minReplicas: 6
  maxReplicas: 60
  topology:
    key: topology.kubernetes.io/zone
    aggregation: Max
  metrics:
  - type: Resource
    resource:
      name: cpu
      target:
        type: Utilization
        averageUtilization: 70
  behavior:
    scaleDown:
      tolerance: 0.2
      policies:
      - type: Pods
        value: 1
        periodSeconds: 60
```

With the gate on and `spec.topology` set, the controller does the following for each Resource, ContainerResource, and Pods metric:

1. It runs today's calculation, unchanged.
2. It assigns each pod of the target to a domain, the value of the pod's label named `key`, or else of that label on the pod's node.
3. It runs the same calculation again, the per-domain calculation, which also computes the ratio of current value to target for each domain and keeps the highest ratio.
   It applies the tolerance, the unready and missing pod rules, and the replica formula to that ratio, as today's calculation does to the average.
4. It recommends the larger of the two replica counts, and, as today, the largest proposal across metrics, each of which can pick a different hottest domain.
5. It reports the hottest domain's value in `status.currentMetrics`.
   `kubectl get hpa` shows `cpu: 125%/70%` for the summary example, not `cpu: 68%/70%`.

### User Stories (Optional)

#### Story 1 (Optional)

A team runs a checkout service in three zones behind a Service with `trafficDistribution: PreferSameZone` and equal traffic per zone.
After a rollout, zone a has 2 pods at 120% of their CPU request and zones b and c have 4 each at 60%, an average of 72%, within tolerance of the 70% target, so the HPA does nothing and the zone a pods start to time out.
With `spec.topology.key: topology.kubernetes.io/zone`, the HPA scales from 10 to 18, and a zone topology spread constraint lets the scheduler place 4 of the 8 new pods in zone a, so every zone has 6.

#### Story 2 (Optional)

A platform team runs dozens of services as one Deployment and one HPA per zone, the workaround in [Motivation](#motivation).
With `spec.topology`, each service goes back to one Deployment and one HPA, with a zone topology spread constraint and in-zone routing.

#### Story 3 (Optional)

A team spreads a latency-sensitive workload across racks, and the mesh prefers endpoints in the same `topology.istio.io/subzone`, a node label that [PodTopologyLabelsAdmission][KEP-4742] does not copy to pods.
With `spec.topology.key: topology.istio.io/subzone`, the HPA reads the rack from each pod's node and scales on the hottest rack.

### Notes/Constraints/Caveats (Optional)

- The pod label comes first because the PodTopologyLabelsAdmission plugin from [KEP-4742][], beta and on by default since v1.35, copies the node's `topology.kubernetes.io/zone` and `topology.kubernetes.io/region` labels onto each pod at binding.
  The node label is a fallback for pods bound before their node had the label, which never receive it ([#143308][]), for clusters without the plugin, and for custom keys that the plugin does not copy.
  We plan to keep the fallback after the plugin is GA.
- With proportional zone-aware routing, such as Envoy zone-aware routing, each zone receives traffic in proportion to its endpoints, so load per pod stays even and `spec.topology` does not add pods, as modeled runs showed (see [Manual validation](#manual-validation-on-a-multi-zone-cluster)).
  Users can set the field without first knowing which routing mode each client uses, apart from the cost of the beta scale-in defaults.
- If every pod is in one domain and no metric sample comes from a pod outside the pod list, the per-domain calculation computes today's values.
  A key that matches no label on any pod or node is such a case, because every scheduled pod then falls in the empty domain.
  The two counts can then differ only where the direction guard in [Computing the ratio](#computing-the-ratio) keeps the current count.
- With a key that has about one pod per domain, such as `kubernetes.io/hostname`, the HPA scales the whole workload on its hottest pod, so with 100 single-pod domains, a 70% target, one pod at 210%, and the rest at 35%, it proposes 300 replicas where today's count is 52.
  The field documentation will recommend keys whose domains each hold several pods, such as zones.

### Risks and Mitigations

#### Scale-in under in-zone routing

The HPA only lowers `spec.replicas`, and the ReplicaSet controller picks the pods to delete without regard to domains.
Among ready pods, it prefers pods that share a node with more pods of the same workload, then pods that became ready most recently, compared in power-of-two age buckets.
It counts the pods on each node once per scale-in, before it deletes any.
After a scale-out driven by `spec.topology`, the newest pods are usually in the hot domain, so a later scale-in can remove the pods that fixed it, and the HPA scales out again.
A StatefulSet removes the highest ordinals first, which also ignores domains.

We measured this without a `behavior` field and with the 60 second downscale stabilization window described in [Manual validation](#manual-validation-on-a-multi-zone-cluster).
The default 5 minute window delays each scale-in but does not change which pods are removed.

- With one node per zone, the first scale-in of the [thin-zone case](#over-provisioning) removed all 6 thin-zone pods in 2 of 3 counted passes.
- With two nodes per zone, in 3 of 3 counted passes, that scale-in left a zone with 1 pod, and the HPA changed direction 3 or 4 times.
  With real `PreferSameZone` traffic, in 2 of 3 counted passes, a scale-in removed 5 of zone a's 6 pods, the remaining pod reached 232% or 238%, and the HPA scaled back to 24, its `maxReplicas`.

With one node per zone, every pod in the most populated zone ranks first, so one scale-in can empty a zone.
We expect more than two nodes per zone to spread the victims further, but we did not measure that.
Deleting the most recently ready pods first still favors the hot domain's pods.
The HPA without `spec.topology` did not flap in any counted pass, because it never reacts to the depleted zone.

The alpha mitigation has two parts, both set in `behavior.scaleDown`.
The first paces scale-in ([KEP-853][kep-853]), so that each removal shows up in the metrics before the next.
We recommend a `Pods` policy of 1 pod per period, with a period longer than the metric resolution plus the HPA sync period, as in the [Proposal](#proposal) example.

With modeled load, we ran a workload of 12 pods, 3 per zone, with one warm zone that then cools, under this policy on both clusters.
In 3 of 3 counted passes on each cluster, the HPA scaled in from 12 to 11 and stayed at 11.
The hottest zone settled at 68%, within tolerance of the 70% target.
`Max` stops scale-in at that point, so the HPA settles above the 8 replicas that balanced placement needs.
Without pacing, the same workload flapped in 1 of 3 counted passes on each cluster.

With one node per zone, pacing alone did not stop the flapping under real `PreferSameZone` traffic.
The HPA changed direction 3 or 5 times in 10 minutes in both counted passes.
Zone a read 61% with 4 pods, below the 63% scale-in threshold.
Each scale-in that left it with 3 pods made it read 81% at the next sync, above the 77% scale-out threshold.
No pod count kept zone a inside the tolerance band, so the paced scale-in went on until it removed a zone a pod, and the HPA then scaled out again.
With the default tolerance of 0.1, such a gap can occur in any domain of 2 to 5 pods.

The second part is a scale-down tolerance ([KEP-4951][kep-4951]) wide enough that some pod count fits inside the band.
For a domain with n pods, that is at least `(1 + u) / n - u`, where u is the scale-up tolerance, so 0.2 covers domains of 4 pods or more when u is 0.1.
With the same pacing and a scale-down tolerance of 0.2, which moves the scale-in threshold to 56%, the HPA did not change direction in 3 of 3 counted passes with one node per zone.
It held 16 replicas with zone a at 60% and never scaled in, so pacing never acted.
With two nodes per zone, none of 3 passes counted, because build processes ran on the host.
The wider tolerance costs pods, because the HPA scales in only once the workload and every domain are below 56%.

We therefore propose two beta defaults for HPAs with `spec.topology`, applied at sync time as the controller applies the downscale stabilization window from its flag today, so API defaulting does not store them.
The scale-down tolerance is the larger of 0.2 and the cluster-wide tolerance when `behavior.scaleDown.tolerance` is unset, and the scale-down policy is 1 pod per 60 seconds when `spec.behavior` is unset.
An HPA that sets `spec.behavior` keeps its stored scale-down policies, which API defaulting sets to 100% per 15 seconds when the HPA sets none.
Both change defaults that the API documentation states, so they need API review.
At 1 pod per 60 seconds, a scale-in from 60 replicas to 10 takes at least 49 minutes, so large workloads may need a `Percent` policy ([open question 1](#open-questions)).

[KEP-5982][kep-5982], the Pod Deletion Preference API, is related work on victim selection, and an external controller can already order victims with the `controller.kubernetes.io/pod-deletion-cost` annotation, which the ReplicaSet controller ranks above node co-location and this KEP does not set.

#### Over-provisioning

The HPA does not control placement, so when a domain is hot because it has too few pods, `Max` adds pods to every domain to fix one, a capacity cost that [#139434][] accepts to avoid a depleted zone.
With 3, 3, 3, and 1 pods per zone, even traffic per zone, and a 70% target, the single pod runs at 150%, and the proposal is `ceil(2.14 * 10)`, which is 22, about 2.4 times the 9 pods that balanced placement needs.
`maxReplicas` and the `behavior.scaleUp` policies bound the overshoot.
In 3 of 3 counted passes with one node per zone, this workload peaked at 21 or 22 replicas after 30 to 40 seconds.
The thin zone went from 1 pod to 6.

If the hot domain cannot receive pods, for example because it has no capacity and the spread constraint is `ScheduleAnyway`, the new pods land in other domains, the hot domain stays hot, and the HPA keeps scaling out up to `maxReplicas`.

#### Runaway scale-out while new pods wait for nodes

New pods that wait for Cluster Autoscaler or Karpenter to add a node are Pending, with no `spec.nodeName` and therefore no domain.

An early design gave pods without a node their own domain at 0% usage.
That domain never lowered the hot domain's ratio, so each sync multiplied a growing pod count by the same ratio.
With a 90 second node delay on a test cluster, that design scaled from 8 to 40, the maximum, in 30 seconds.

In the proposed design, each domain takes a share of the Pending pods' samples in proportion to its number of samples.
On a scale-up, their 0% fill lowers every domain's ratio by the same factor as the whole workload's when pods have equal requests, so pods that wait for nodes cannot compound a scale-out.
In every counted pass, 3 with one node per zone and 4 with two, the implementation held at 13 to 15 replicas for 51 to 62 seconds while 5 to 7 pods waited for nodes.

#### Changes for HPAs that do not use the field

Unless the gate is on and the field is set, the controller passes an empty topology key (see [Wiring](#wiring)), and the calculator runs only today's calculation, once, on the original samples.
The metrics client helpers that compute today's ratio are unchanged, and in a benchmark of that path the change made the same allocations per call as the code without it.

#### Controller startup and the node cache

With the gate on, the HPA controller also waits for the node informer cache before it starts its workers.
If the node cache cannot sync, no HPA is reconciled, including HPAs without the field.
In a default kube-controller-manager, other controllers already use the shared node informer.
A custom deployment that runs only the HPA controller with restricted credentials needs node list and watch access before it enables the gate.

#### Compatibility with existing tools

- A GitOps tool that applies a manifest with the field where the gate is off shows permanent drift, because the API server drops the field.
- Clients built without the field clear it on a full update (see [Version Skew Strategy](#version-skew-strategy)).
- Dashboards and monitors that compare `status.currentMetrics` with the target see the hottest domain's value, not the average.
  The status does not name the domain ([open question 2](#open-questions)).
- The HPAs that KEDA creates mostly use External metrics, which the field does not affect.
  For its CPU and memory scalers, which use Resource metrics, KEDA would have to pass the field through.
- Pod-level Resource metrics include sidecar containers in each domain's usage and request, while `ContainerResource` targets only the application container.

#### Security and UX review

The feature adds no RBAC rules.
kube-controller-manager's shared informers use the controller manager's own credentials, so the HPA controller's role needs no node permission.

Anyone who can label pods that match an HPA's selector can already change its input, because those pods count in today's average.
A compromised kubelet can move its own pods into another domain, but it can already report false metrics for them, so this adds no new capability.

SIG Autoscaling will review the API and status semantics, and we will ask wg-workload-aware-scheduling to review the interaction with placement and scale-in.
Security review follows the normal KEP and production readiness process.

## Design Details

### API

The internal type and both served versions gain one optional field and one new struct, as [KEP-6003][kep-6003] does for `syncPeriodSeconds`.
In `autoscaling/v2`, `HorizontalPodAutoscalerSpec` gains the field after `Behavior`, with protobuf tag 6:

```go
	Topology *HorizontalPodAutoscalerTopology `json:"topology,omitempty" protobuf:"bytes,6,opt,name=topology"`
```

In `autoscaling/v1`, it follows `TargetCPUUtilizationPercentage` with tag 5, the next free tag.
Each served version defines its own copy of the struct and enum type:

```go
type HorizontalPodAutoscalerTopology struct {
	Key string `json:"key" protobuf:"bytes,1,opt,name=key"`
	Aggregation HPATopologyAggregation `json:"aggregation,omitempty" protobuf:"bytes,2,opt,name=aggregation,casttype=HPATopologyAggregation"`
}

type HPATopologyAggregation string

const (
	MaxTopologyAggregation HPATopologyAggregation = "Max"
)
```

In both versions, the types carry these markers:

- `topology`: `+featureGate=HPATopologyAwareScaling`, `+optional`, and `+k8s:alpha(since: "1.39")=+k8s:optional`.
- `key`: `+required`, `+k8s:alpha(since: "1.39")=+k8s:required`, and `+k8s:alpha(since: "1.39")=+k8s:format=k8s-label-key`.
- `aggregation`: `+optional` and `+k8s:alpha(since: "1.39")=+k8s:optional`.
- `HPATopologyAggregation`: `+enum` and `+k8s:alpha(since: "1.39")=+k8s:enum`.

The `since` value assumes that the field merges in v1.39.

Both versions carry the same field documentation, the user-facing contract.
It states steps 2 and 3 of the [Proposal](#proposal), that Object and External metrics are not affected, that the `HPATopologyAwareScaling` alpha feature gate controls the field, and that `aggregation` defaults to `Max`, its only value.

A client that does not know an aggregation value should treat it as `Max` (see [Version Skew Strategy](#version-skew-strategy)).

Validation, in `pkg/apis/autoscaling/validation`:

- `key` is required, and `ValidateLabelName` checks that it is a valid label key.
- `aggregation` must be empty or `Max`, and any other value fails with `NotSupported`.
- The declarative markers above express the same rules in both served versions, in the alpha shadow form `+k8s:alpha(since: "1.39")` of other recent alpha fields.
  The API server runs them next to the handwritten checks and records any mismatch, but never enforces alpha declarative errors, so users see only the handwritten errors, which carry `MarkCoveredByDeclarative()`.

In `pkg/apis/autoscaling/v1` and `pkg/apis/autoscaling/v2`, `SetDefaults_HorizontalPodAutoscalerTopology` sets `aggregation` to `Max` when `topology` is set and `aggregation` is empty.
Defaulting never adds `topology` to an HPA that does not set it.

With the gate off, `dropDisabledFields` in `pkg/registry/autoscaling/horizontalpodautoscaler` clears `spec.topology` on create, and on update unless the stored object already has it.

Conversion between each served version and the internal type copies `key` and `aggregation` directly, so a client that reads and writes an HPA through either version keeps the field, as the [API change rules][api-changes] require.
The change defines no annotation for the field (see [API shape](#api-shape)), so `DropRoundTripHorizontalPodAutoscalerAnnotations` needs no change.
The API server no longer serves `autoscaling/v2beta1` and `autoscaling/v2beta2`, so they need no change.

### Controller

#### Wiring

- `NewHorizontalController` takes a node informer, and `NewReplicaCalculator` takes the node lister.
- The controller reads the gate once, at construction, and only with the gate on obtains the node lister, which registers the node informer, and waits for the node cache in `Run`.
- `topologyKeyForHpa` returns `spec.topology.key` when the gate is on and the field is set, and the empty string otherwise.
- The Resource and ContainerResource paths pass that key to `GetResourceReplicas` and `GetRawResourceReplicas`, and the Pods path to `GetMetricReplicas`, while the Object and External paths take no key.

#### Finding the domain of a pod

Once per calculation, `domainsOf` records each pod's domain from `domainOf`, and the pods without one, using the pod list the calculator already reads:

```go
func (c *ReplicaCalculator) domainOf(pod *v1.Pod, topologyKey string) (string, bool) {
	if domain := pod.Labels[topologyKey]; domain != "" {
		return domain, true
	}
	if pod.Spec.NodeName == "" || c.nodeLister == nil {
		return "", false
	}
	node, err := c.nodeLister.Get(pod.Spec.NodeName)
	if err != nil {
		return "", true
	}
	return node.Labels[topologyKey], true
}
```

The rules, in order:

1. A non-empty pod label named `key` gives the domain, and an empty value falls through to the node.
2. A pod with no `spec.nodeName` has no domain yet, and neither has a pod without the label when the calculator has no node cache.
   Each domain takes a share of the samples of such pods, in proportion to its number of samples.
3. Otherwise the domain is the node's value for `key`, read from the informer cache.
   A node without the label, or missing from the cache, gives the empty domain `""`, which is evaluated like any other domain.
4. A metric sample for a pod that is not in the pod list goes into no domain, and the whole workload's value treats it as today.
   Such samples come from pods that went away after the metrics API reported them.

Rule 2 prevents the [runaway scale-out](#runaway-scale-out-while-new-pods-wait-for-nodes), and rule 3 keeps real load on unlabeled nodes visible without diluting a hot zone.
[Pods without a domain](#pods-without-a-domain) lists the rejected designs.

#### Computing the ratio

Today's calculation has two passes.
`groupPods` sorts pods into ready, unready, missing, and ignored, and the first pass computes the usage ratio over the ready pods' samples.
The second pass fills in samples for unready pods on a scale-up and for missing pods, recomputes the ratio, and keeps the current count when the change is within tolerance or the direction flipped.
Fills are 0 on a scale-up.
On a scale-down, missing pods get 100% of the request, or the target if it is higher, for Resource metrics, and the target value for Pods and AverageValue metrics.
The replica count is `ceil(ratio * readyPods)` without fills, and `ceil(ratio * samples)` with fills.

With `spec.topology` set, `GetResourceReplicas` runs today's calculation, unchanged, on `maps.Clone(metrics)`, and returns its error, as today.
The per-domain calculation then runs on the original samples, and the larger count wins:

```go
	if domains != nil {
		topologyReplicas, topologyUtilization, topologyRawUtilization, err := c.calcResourceReplicas(metrics, podList, domains, currentReplicas, targetUtilization, resource, tolerances, container)
		if err != nil {
			return topologyReplicas, topologyUtilization, topologyRawUtilization, time.Time{}, err
		}
		replicaCount, utilization, rawUtilization = max(replicaCount, topologyReplicas), topologyUtilization, topologyRawUtilization
	}
```

The Pods and AverageValue paths follow the same pattern.
The per-domain calculation reads the same pods, samples, and requests, and its fills only add samples, so it cannot fail once today's calculation has succeeded.

The per-domain calculation differs from today's in two ways.
First, each of its passes computes a ratio for each domain and for the whole workload, and uses the highest:

- Each pass adds every sample, filled samples included, once to its domain's sums or to the shared sums of rule 2, and the samples of rule 4 to neither.
- Each domain's ratio uses its own sums plus its share of the shared sums.
- The whole workload's ratio is today's ratio over the same samples.
- For Resource metrics, a domain whose requests, with its share of the shared sums, add up to zero is not a candidate.
- Ties go to the whole workload first, and then to the domain whose name sorts first.

Second, when no sample needs a fill, the per-domain calculation keeps the current count if the highest ratio is above 1 and gives fewer replicas, or is below 1 and gives more.
Today's code has these guards only on the fill path.
While some pods terminate, today's calculation can therefore propose `ceil(ratio * readyPods)` below the current count with a ratio above 1, and an HPA with the field then holds the current count.

These properties follow:

- A domain, or the whole workload, above `1 + tolerance` after the fills makes the HPA scale out, unless a direction guard keeps the current count.
- The HPA scales in only when the whole workload and every domain with samples from ready pods are below target.
- On a scale-up, a domain with no usable samples is filled at 0 and cannot hold back a hot domain.
- On a scale-down, a domain whose pods all miss metrics, as in a zone partition, gets the scale-down fill and is not assumed idle, so it blocks scale-in until those pods start terminating.
- The HPA ignores unready pods on a scale-down today, so a domain with only unready pods does not block scale-in.

#### Reported status

`status.currentMetrics` holds first-pass values, as today.
For an HPA with the field, it shows the value of the candidate with the highest first-pass ratio, whichever calculation set the count.
Fills can move the ratios, as they move the average today, and today's count can win, so the status alone does not give the count.
For Resource and ContainerResource metrics, `averageUtilization` and `averageValue` come from the same candidate.
The tie rule keeps the status from alternating between equal domains.

#### Worked examples

Each pod requests 200m CPU, the target is 70% utilization, and the tolerance is 0.1.
The HPA truncates utilization to a whole percent, as today.

| Case | Pods and usage | Without `spec.topology` | With `spec.topology` |
| --- | --- | --- | --- |
| Hot zone | 8 ready pods, 2 per zone in a, b, c, and d. Zone a at 250m, others at 100m. | 1100m of 1600m is 68%, a ratio of 0.97, within tolerance. Stays at 8. | Zone a uses 500m of 400m, 125%, a ratio of 1.79. `ceil(1.79 * 8)` is 15. Status shows 125%. |
| New pods wait for nodes | The hot zone case after the scale-out, plus 7 Pending pods with no node. Current 15. | 68%, within tolerance. Stays at 15. | The first pass gives 1.79 for zone a. The HPA fills the 7 Pending pods at 0, and zone a takes 2/8 of their samples, 1.75 pods' worth, so it uses 500m of 750m, 66%, a ratio of 0.94, within tolerance. The whole workload is at 0.51. Stays at 15, and status shows 125%. |
| Every zone hot while new pods wait | 8 ready pods, 2 per zone, all at 280m, plus 4 Pending pods with no node. Current 12. | 140%, a ratio of 2.0. With the Pending pods filled at 0, 2240m of 2400m is 93%, a ratio of 1.33. `ceil(1.33 * 12)` is 16. | Each zone takes a quarter of the Pending pods' samples and after the fill uses 560m of 600m, 93%, a ratio of 1.33, tied with the whole workload, which wins the tie. Scales to 16, as without the field. |
| Zone a cools only partly | 12 ready pods, 3 per zone. Zone a at 130m, others at 90m. | 1200m of 2400m is 50%, a ratio of 0.71. `ceil(0.71 * 12)` is 9. | Zone a is at 65%, a ratio of 0.93, within tolerance, so the per-domain count is 12. The HPA keeps the larger count, 12, and status shows 65%. |
| Every zone cools | 12 ready pods, 3 per zone, all at 90m. | 45%, a ratio of 0.64. `ceil(0.64 * 12)` is 8. | Every zone at 45%. `ceil(0.64 * 12)` is 8. |
| Zone without metrics | 8 pods, 2 per zone, all at 100m. Zone d's 2 pods are Running and Ready with no metrics yet. Current 8. | The first pass gives 50%, a ratio of 0.71. With the missing pods filled at 200m, 1000m of 1600m is 62%, a ratio of 0.89. `ceil(0.89 * 8)` is 8. Stays at 8. | The first pass gives 0.71. With its pods filled at 200m, zone d is at 100%, a ratio of 1.43. The direction flipped, so the HPA stays at 8 and status shows the first-pass 50%. |

### Open questions

1. Scale-in defaults.
   We ask SIG Autoscaling for input on the beta defaults proposed in [Scale-in under in-zone routing](#scale-in-under-in-zone-routing), on a `Percent` policy for large workloads and a longer period for long sync periods or metric resolutions, and on whether the default tolerance should follow the formula there for the smallest domain instead of a fixed value.
2. Naming the domain.
   `status.currentMetrics` shows the hottest domain's value but does not name the domain.
   Options are a new optional status field, the `ScalingActive` condition message, or the `SuccessfulRescale` event message.
3. A usage signal for operators.
   We will decide before beta whether a controller metric should count the HPAs that use the field.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

The replica calculator tables in `replica_calculator_test.go` run through two helpers, `runResourceCase` and `runMetricCase`, instead of inline loops, and the test fixture can place pods on labeled nodes, so the cases of four existing tables rerun unchanged with the topology key set.

##### Unit tests

Coverage from `go test -cover`, before and after the change:

- `k8s.io/kubernetes/pkg/controller/podautoscaler`: `2026-12-15` - `91.1%` before, `92.7%` after
- `k8s.io/kubernetes/pkg/apis/autoscaling/validation`: `2026-12-15` - `95.5%` before, `95.7%` after
- `k8s.io/kubernetes/pkg/registry/autoscaling/horizontalpodautoscaler`: `2026-12-15` - `59.4%` before, `64.8%` after
- `k8s.io/kubernetes/pkg/apis/autoscaling/v1`: `2026-12-15` - `18.4%` before, `19.4%` after, mostly generated conversion code

New tests, with their case counts:

- `TestValidateHorizontalPodAutoscalerTopology` in `pkg/apis/autoscaling/validation`, 6 cases: valid, empty, and invalid keys, and an unsupported aggregation.
- `TestDeclarativeValidate` and `TestDeclarativeValidateUpdate` in `test/declarative_validation/autoscaling/horizontalpodautoscaler`, 5 and 2 new cases, check that declarative and handwritten validation give the same errors in both served versions.
- `TestSetDefaultsHorizontalPodAutoscalerTopology` in `pkg/apis/autoscaling/v1` and `pkg/apis/autoscaling/v2`, 3 cases each: an unset field, an empty aggregation, and an explicit `Max`.
- `TestHorizontalPodAutoscalerTopologyRoundTrip` in `pkg/apis/autoscaling/v1`, 5 cases, converts v1 to internal to v1 and v2 to internal to v1 to internal, and checks that no annotation appears.
  The autoscaling fuzzer sets an empty aggregation to `Max`, so `TestRoundTripTypes` covers the field in both served versions.
- `TestDropDisabledTopology`, 5 cases, and `TestUpdatesWithoutTopology`, 4 cases, in `pkg/registry/autoscaling/horizontalpodautoscaler` cover create and update with the gate on and off, and status and full updates from clients that do not know the field.
- In `pkg/controller/podautoscaler`:
  - `TestReplicaCalcResourceTopology`, 32 cases: the domain rules, fills, guards, tie rules, reported status, Pending and deleting pods, and errors.
  - `TestReplicaCalcPodMetricTopology`, 8 cases, and `TestReplicaCalcRawResourceTopology`, 3 cases: Pods metrics and `AverageValue` targets, including samples for pods outside the pod list.
  - `TestReplicaCalcDomainOf`, 8 cases, and `TestReplicaCalcResourceTopologyWithoutNodeLister`, 2 cases: rules 1 to 3.
  - `TestSampleTotalsMatchMetricsClient`, 7 cases, checks that the per-domain sums match the metrics client's arithmetic, including sums beyond the int64 range.
  - Every case of `TestReplicaCalcResourceScale`, `TestReplicaCalcPodMetric`, `TestReplicaCalcResourceTolerance`, and `TestReplicaCalcResourceMissingMetrics` reruns with the key set and every pod in one zone, and these 63 subtests must produce the existing expected values.
  - `TestTopologyAwareScaling`, 6 cases: the controller with the gate on and off, with and without the field, and with Resource, `AverageValue`, ContainerResource, and Pods metrics.
  - `TestTopologyAwareScalingInactiveMatchesAveraging`, 8 cases, checks that the gate off or the field unset gives the averaging result, and that the field never gives fewer replicas.
  - `BenchmarkTopologyResourceUsages` measures one per-domain pass with 4 zones and with 5000 single-pod domains.

We derived every expected value in the new tests by hand from the rules in this KEP.
A differential test, outside the committed tests, compared the calculator with today's code on 360,000 generated cases.
With the key unset, every result matched.
With the key set, no count was below today's, and no scale-in happened while a domain or the whole workload was at or above target.

##### Integration tests

`TestHPAWithTopology` in `test/integration/podautoscaler/behavior_test.go` creates two nodes with zone labels and a Deployment with 4 pods bound across them, and a fake metrics client reports one hot zone.

- `topology_set_scales_on_hot_zone`: with the gate on and the field set, the HPA reports the hot zone's 90%, and the Deployment scales from 4 to 8 replicas.
- `topology_unset_averages_zones`: without the field, the HPA reports the 50% average, and the Deployment stays at 4.
- `feature_gate_disabled_drops_field`: with the gate off, an HPA created with the field is stored without it.

- [TestHPAWithTopology](https://github.com/kubernetes/kubernetes/tree/master/test/integration/podautoscaler): [integration master](https://testgrid.k8s.io/sig-release-master-blocking#integration-master?include-filter-by-regex=TestHPAWithTopology), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=TestHPAWithTopology)

##### e2e tests

The e2e test in `test/e2e/autoscaling/horizontal_pod_autoscaling_topology.go` is marked with the `HPATopologyAwareScaling` feature gate.
The key is any label, so the test does not need a multi-zone cluster.
It runs two identical 2-pod Deployments with their own HPAs, sets `spec.topology` on one, labels each Deployment's pods into two domains with a test-only key, and loads one domain's pods through the API server pod proxy.
It passes when the HPA with `spec.topology` scales out to 4 replicas and the other stays at 2.
On the one-node-per-zone kind cluster described in [Manual validation](#manual-validation-on-a-multi-zone-cluster), the run reported 1 Passed and 0 Failed in 227 seconds.
The test runs in the periodic job `ci-kubernetes-e2e-autoscaling-hpa-cpu-alpha-beta`, which enables alpha and beta HPA features.

- [HPA topology-aware scaling](https://github.com/kubernetes/kubernetes/tree/master/test/e2e/autoscaling): [SIG autoscaling](https://testgrid.k8s.io/sig-autoscaling-hpa-periodics#gce-cos-autoscaling-hpa-cpu-alpha-beta&include-filter-by-regex=HPATopologyAwareScaling), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=HPATopologyAwareScaling)

##### Manual validation on a multi-zone cluster

With the gate on, we ran the implementation on two 4-zone kind clusters, with one and two nodes per zone.
The clusters ran metrics-server, and PodTopologyLabelsAdmission was on.
The kube-controller-manager ran with `--horizontal-pod-autoscaler-sync-period=10s` and `--horizontal-pod-autoscaler-downscale-stabilization=60s`.
A driver set each pod's CPU burner through the API server pod proxy to model in-zone routing and routing proportional to endpoints per zone.
Each scenario ran two identical workloads side by side, with and without `spec.topology`.
Every HPA used a CPU target of 70%.
Each cluster ran on one host, and zones were node labels only.
The runs therefore show no cross-zone latency, cost, or real zone failure.
We simulated the wait for node capacity, and no cluster autoscaler ran.
Each row rests on at least 3 counted passes per cluster unless it says 2.
A pass counts if the run finished, its preconditions held, the control plane binaries did not change, no build process ran on the host, and the cluster's VM kept at least 400 MiB of memory free.
With modeled load, the burner CPU in every loaded zone also had to be at most 5% below the model.
With two nodes per zone, 14 of 49 passes did not count, and later passes replaced 9 of them.
With one node per zone, 2 of 40 did not count, one of them an Istio run that stopped when the API server stopped answering.
Ranges span the counted passes.
Every claim in the table held in all of them.

| Scenario | Without `spec.topology` | With `spec.topology` |
| --- | --- | --- |
| Hot zone under in-zone routing, 8 replicas, zone a pods at 125% CPU, 2 counted passes with two nodes per zone | Stays at 8. Status shows 62% to 69%. | Scales out 20 to 31 seconds after the load shifted, and peaks at 15 or 16 with one node per zone and 18 or 19 with two. Zone a's median is 63%. Status shows the hottest zone. |
| Thin zone, 3, 3, 3, and 1 pods per zone, even traffic per zone | Stays at 10, its `minReplicas`, with the single pod at 150%. | Scales from 10 to 17 or 20 after 20 to 30 seconds, and peaks at 21 or 22 with one node per zone and 22 or 23 with two. The thin zone goes from 1 pod to 6. |
| Traffic proportional to endpoints per zone, thin-zone layout, 2 counted passes with two nodes per zone | Stays at 10. | Stays at 10. |
| Rollout under steady load, 8 replicas | Stays at 8. | Stays at 8. |
| Zone outage and recovery, 8 replicas. No recovery rollout left a zone with one ready pod, the case the thin-zone row covers. | Does not scale out. | Scales to 10 during the outage, then flaps. |
| Custom key, racks that span two zones, label on nodes only | Stays at 8. | Scales on the hot rack, to 10 or 11. |
| New pods wait 90 seconds for a node | Stays at 8. | Holds at 13 to 15 for 51 to 62 seconds while 5 to 7 pods wait, instead of compounding. |
| 2 pods at about 30% CPU on a node without the zone label, plus a hot zone | Stays at 8. | Peaks at 14 to 16 with one node per zone and 12 or 14 with two. The unlabeled pods stay at 30% to 31% and do not hide the hot zone. |

We also ran real request traffic in place of the modeled routing:

- Service `trafficDistribution: PreferSameZone`, with one fortio load generator pinned to each zone and per-request CPU work in the pods, in 3 counted passes per cluster.
  Without `spec.topology`, the HPA reported 51% to 67% and stayed at 8 replicas while zone a measured 117% to 121%.
  With `spec.topology`, it first scaled out 20 to 40 seconds after the load shifted, and zone a's median was 60% to 78%.
  With one node per zone, it changed direction 3 or 4 times and peaked at 15 or 17.
  With two, it changed direction 4 or 6 times and reached 24, its `maxReplicas`, only after scale-ins removed zone a pods.
  This is the scale-in interaction in [Risks and Mitigations](#scale-in-under-in-zone-routing), which also gives the results with pacing and a scale-down tolerance.
- Istio 1.32 locality load balancing, with native sidecars in every pod, a DestinationRule that sets outlier detection, and one load generator pinned to each zone, in 3 counted passes with two nodes per zone only.
  Each pod's CPU request includes the sidecar's 100m, so the generators sent 1.5 times the rate of the `PreferSameZone` runs.
  A first run at the same rate left zone a at 83% to 84% of the pod's request, below the scenario's 100% precondition, and none of its 3 passes counted.
  Without `spec.topology`, the HPA reported 56% to 71% and stayed at 8 replicas while zone a ran at 122% to 126%.
  With `spec.topology`, it scaled from 8 to 11 or 15 within 20 to 30 seconds and peaked at 14 to 16, and zone a's median was 64% to 66%.
  It did not scale in during the 5 minute hot phase, so the run does not test the scale-in interaction.

### Graduation Criteria

#### Alpha

- The `HPATopologyAwareScaling` feature gate, off by default, guards the API field and the controller behavior.
- The implementation includes validation, defaulting, the field in both served versions, and the controller change.
- The unit, integration, and e2e tests in the [Test Plan](#test-plan) are implemented and passing.
- User documentation for the HPA describes `spec.topology`, the status semantics, and the recommended scale-in pacing and scale-down tolerance.

#### Beta

- [Open questions](#open-questions) 1, 2, and 3 are resolved.
- Any scale-in defaults adopted have unit tests, and the `PreferSameZone` run with the recommended scale-in settings does not flap in 3 of 3 counted passes with two nodes per zone and scales in once the load drops.
- Feedback from production clusters using in-zone routing, including scale-in with and without the proposed defaults.
- The e2e test runs in the periodic SIG Autoscaling job, and this KEP links to it.
- The controller-side gate toggle test from [Feature Enablement and Rollback](#feature-enablement-and-rollback) passes.
- The upgrade, downgrade, and upgrade path is tested manually and documented in this KEP.
- All issues found during alpha are resolved.

#### GA

- Real-world usage in production clusters using in-zone routing, with at least two releases at beta.
- All issues and gaps identified as feedback during beta are resolved.

#### Deprecation

Not applicable.

### Upgrade / Downgrade Strategy

Upgrade:

- Existing HPAs keep working as today.
  To use the feature, enable `HPATopologyAwareScaling` on kube-apiserver and kube-controller-manager, and set `spec.topology` on an HPA.
- From beta, the proposed scale-in defaults change scale-in for HPAs with the field that leave those settings unset.

Downgrade:

- With the gate off in kube-controller-manager, every HPA averages again from its first sync after the restart, with or without the field.
- With the gate off in kube-apiserver, existing objects keep the field and updates preserve it, but new objects cannot set it.
- After a downgrade to a release without the field, the API server does not return it, and any write to the object removes it from storage.
- A downgrade from beta to alpha drops the scale-in defaults, so HPAs that need them must set `behavior.scaleDown`.

### Version Skew Strategy

Only kube-apiserver and kube-controller-manager are involved.

- A newer kube-apiserver with an older kube-controller-manager stores the field, and the controller ignores it and averages, as today.
- An older kube-apiserver with a newer kube-controller-manager cannot store the field, so the controller never sees it.
- A kube-controller-manager from this release reads only `spec.topology.key` and treats every HPA with the field as `Max`, even one with an aggregation value that a later release adds.
  A future value must therefore come behind its own feature gate, so that clusters turn it on only after every kube-controller-manager understands it.
- Where the gate differs across the API servers of a highly available control plane, a create through a server with the gate off drops the field, while an update through it keeps a stored field.
- A client built with an older client-go drops `spec.topology` when it reads an HPA through either served version and writes it back with an update.
  Patches and server-side apply keep the field.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `HPATopologyAwareScaling`
  - Components depending on the feature gate: `kube-apiserver` and `kube-controller-manager`

Changing the gate requires a restart of kube-apiserver and kube-controller-manager.
No node needs downtime or reprovisioning.

###### Does enabling the feature change any default behavior?

No scaling decision changes for HPAs that do not set `spec.topology`.
With the gate on, kube-controller-manager also waits for the node informer cache before it starts the HPA workers.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes.
With the gate off in kube-controller-manager, HPAs with the field average again at their next sync, and the field stays on the stored objects.
An HPA that scaled out on a hot domain then scales in to the averaged count after the downscale stabilization window, and the hot domain can run hot again, as before the feature.
Users can also remove the field from an HPA at any time to return it to averaging.

###### What happens if we reenable the feature if it was previously rolled back?

HPAs that still have the field evaluate per domain again at their first sync after kube-controller-manager restarts.
HPAs created while the gate was off in kube-apiserver lack the field, because the API server dropped it.

###### Are there any tests for feature enablement/disablement?

Yes.

- `TestDropDisabledTopology` covers the API server side, including an update with the gate off that keeps a stored field.
- The integration subtest `TestHPAWithTopology/feature_gate_disabled_drops_field` checks that a create with the gate off drops the field.
- In the `TestTopologyAwareScaling` case "topology is ignored with the feature gate disabled", the controller averages and reports the average with the field set.
- In one run on the one-node-per-zone kind cluster, we toggled the gate on the real kube-apiserver and kube-controller-manager binaries.
  With the gate off, an HPA created with the field was stored without it.
  With the gate on, a new HPA was stored with the field and with `aggregation` defaulted to `Max`, and the earlier HPA stayed without the field.
  With the gate off again, the stored field was kept, including through an unrelated update.

Before beta, we will add a controller-side toggle test that checks that an HPA with the field averages with the gate off in kube-controller-manager, and evaluates per domain again with the gate back on.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

- If the node informer cannot sync, the HPA controller does not start its workers, and no HPA is reconciled (see [Controller startup and the node cache](#controller-startup-and-the-node-cache)).
- During a rollout across several API servers, a create through a server with the gate off drops the field ([Version Skew Strategy](#version-skew-strategy)), and the user can apply the HPA again.
- During a rolling restart of a highly available control plane, the gate can differ between kube-controller-manager instances, so each leader change switches HPAs with the field between per-domain and averaged evaluation.
- Workloads whose HPA sets the field can scale out more, and can flap on scale-in, even with pacing alone (see [Risks and Mitigations](#risks-and-mitigations)).

###### What specific metrics should inform a rollback?

- `horizontal_pod_autoscaler_controller_desired_replicas{namespace,hpa_name}` oscillating for an HPA with the field, while its `SuccessfulRescale` events alternate direction, which shows flapping.
- `horizontal_pod_autoscaler_controller_desired_replicas` pinned at `maxReplicas` for HPAs with the field.
- `horizontal_pod_autoscaler_controller_reconciliations_total` with `error="internal"` rising after enablement.
- `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` rising by more than 5% after enablement.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Partly.
The live gate toggle in [Feature Enablement and Rollback](#feature-enablement-and-rollback) covered enablement and disablement on the real binaries.
The controller-side toggle test described there remains for beta.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

An HPA uses the feature when `spec.topology` is set.
For example, `kubectl get hpa -A -o json | jq -r '.items[] | select(.spec.topology) | .metadata.namespace + "/" + .metadata.name'` lists those HPAs.

###### How can someone using this feature know that it is working for their instance?

- [x] Events
  - Event Reason: `SuccessfulRescale`, with a message that names the metric above target, when a hot domain drives a scale-out.
- [x] API .status
  - Condition name: `ScalingActive` stays `True` while metrics are computed.
  - Other field: `status.currentMetrics` shows the hottest domain's value.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

`horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` has no HPA label, so the SLO is cluster-wide.
With the same HPAs and pod counts, the duration for Resource and Pods metrics should stay within 5% of its value before the field was enabled.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds`, `horizontal_pod_autoscaler_controller_metric_computation_total`, `horizontal_pod_autoscaler_controller_reconciliations_total`, `horizontal_pod_autoscaler_controller_desired_replicas`
  - [Optional] Aggregation method: by `metric_type`, `action`, and `error`, and by `namespace` and `hpa_name` for `desired_replicas`
  - Components exposing the metric: `kube-controller-manager`

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

- Per-domain utilization for each HPA, which we did not add because a domain label multiplies the series count by the number of HPAs and domains.
- The domain that decided each scaling action, which fits better in status or in an event than in a metric ([open question 2](#open-questions)).
- A count of HPAs that use the field ([open question 3](#open-questions)).

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- Resource metrics API, usually metrics-server, and a custom metrics adapter for Pods metrics
  - Usage description: the same as for every HPA today.
    - Impact of its outage on the feature: the HPA cannot compute the metric, as today.
    - Impact of its degraded performance or high-error rates on the feature: missing samples follow today's missing pod rules, per domain.
- Topology labels on pods, copied by the optional PodTopologyLabelsAdmission plugin in kube-apiserver, and on nodes, set by the kubelet, the cloud controller manager, or a node provisioner
  - Usage description: the domain of each pod, from its own label or else its node's.
    - Impact of its outage on the feature: without the plugin, the controller reads the node label. Scheduled pods on nodes without the label fall in the empty domain, and if every pod is there, the HPA behaves as with one domain, described in [Notes](#notesconstraintscaveats-optional).
    - Impact of its degraded performance or high-error rates on the feature: labels added late leave some pods without a pod label ([#143308][]), and the node fallback covers them.
- kube-scheduler with a topology spread constraint on the workload, recommended
  - Usage description: places new pods in the domains with the fewest pods.
    - Impact of its outage on the feature: new pods stay Pending, and every domain takes a share of their 0% fill, so the HPA does not keep scaling out.
    - Impact of its degraded performance or high-error rates on the feature: without a spread constraint, new pods may not land in the hot domain, and the HPA scales out further, up to `maxReplicas`.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No new calls per HPA sync.
The controller reads nodes from the shared informer cache, which other controllers in a default kube-controller-manager already watch, so the gate adds no new watch.
A kube-controller-manager that runs only the HPA controller adds one LIST and one WATCH of nodes when the gate is on.

###### Will enabling / using this feature result in introducing new API types?

No.
`HorizontalPodAutoscalerTopology` is a struct inside the existing HorizontalPodAutoscaler type.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

- API type: HorizontalPodAutoscaler.
- Estimated increase in size: 69 bytes in JSON, including the separating comma, and 36 bytes in protobuf for `"topology":{"key":"topology.kubernetes.io/zone","aggregation":"Max"}`.
  The key is at most 317 bytes, the longest valid label key.
  `autoscaling/v1` reads carry the same field at the same size.
- Estimated amount of new objects: none.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Not for HPAs without the field.
For an HPA with the field, the controller fetches the metrics once and runs both calculations in memory on the same samples, which adds the CPU cost below.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

- Memory in kube-controller-manager: the node cache, bounded by the node count, if no other controller in the process already holds it, and a copy of the metric samples during each calculation for an HPA with the field.
- CPU in kube-controller-manager, per metric computation for an HPA with the field:
  - One map from pod name to domain, and one set of pods without a domain.
  - One cache lookup per scheduled pod without the label.
  - Today's calculation, then the per-domain calculation, whose passes are linear in the number of samples plus the number of domains, not in domains times Pending pods.
  - In a benchmark with 5000 single-pod domains and 1000 Pending pods, one whole Resource calculation took 12.6 ms and allocated 8.35 MB, against 4.5 ms and 1.12 MB without the field.
    One per-domain pass took 2.1 ms with that layout and 0.39 ms with 4 zones.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.
The controller change uses no node resources, and `maxReplicas` bounds the extra replicas from a scale-out, as today.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

The same as the HPA today.
The controller reads pods and nodes from informer caches, so node labels can be stale while the API server is unavailable.
It cannot read the scale subresource or write status until the API server returns.

###### What are other known failure modes?

- Domain labels are missing
  - Detection: `status.currentMetrics` equals the average across pods, and `kubectl get pods -L <key>` and `kubectl get nodes -L <key>` show empty values.
  - Mitigations: label the nodes, or enable PodTopologyLabelsAdmission for zone and region keys.
  - Diagnostics: no new log messages in alpha.
  - Testing: unit tests cover pods with no domain and nodes without the label.
- Flapping on scale-in under in-zone routing
  - Detection: `horizontal_pod_autoscaler_controller_desired_replicas{namespace,hpa_name}` oscillates for the HPA, and its `SuccessfulRescale` events alternate direction.
  - Mitigations: pace scale-in and widen the scale-down tolerance with `behavior.scaleDown`, as in [Scale-in under in-zone routing](#scale-in-under-in-zone-routing), or remove `spec.topology`.
  - Diagnostics: no new log messages in alpha.
  - Testing: measured manually on the multi-zone test clusters.
- Scale-out to `maxReplicas` because the hot domain cannot receive pods
  - Detection: `horizontal_pod_autoscaler_controller_desired_replicas` at `maxReplicas`, while the hot domain keeps few pods and the new pods run in other domains.
  - Mitigations: add capacity in the hot domain, use a `DoNotSchedule` spread constraint, limit `behavior.scaleUp`, or remove `spec.topology`.
  - Diagnostics: no new log messages in alpha.
  - Testing: unit tests cover only the arithmetic.
- The node cache does not sync, and the HPA controller does not start
  - Detection: `horizontal_pod_autoscaler_controller_reconciliations_total` stops increasing, and kube-controller-manager logs show it waiting for caches to sync.
  - Mitigations: grant node list and watch access to the informer client, or turn the gate off.
  - Diagnostics: the existing cache sync log messages.
  - Testing: not covered by an automated test.

###### What steps should be taken if SLOs are not being met to determine the problem?

1. Compare `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` by `metric_type` before and after enabling the gate.
2. If it rose, remove `spec.topology` from the HPAs with the most pods, or turn the gate off, and report the pod and domain counts of those HPAs in an issue.
3. For a scaling decision that looks wrong, compute the per-domain average from `kubectl top pods` and the pod or node labels, and compare it with `status.currentMetrics`.

## Implementation History

- 2026-06-02: Feature request [#139434][] opened, and a SIG Autoscaling tech lead replied (see [Motivation](#motivation)).
- 2026-06-04: The issue author agreed to keep scale-in out of scope.
- 2026-12-14: Proposal to take the scale-out part posted on [#139434][].
- 2026-12-14: Tracking issue [#6579](https://github.com/kubernetes/enhancements/issues/6579) opened, and this KEP proposed as provisional, with an implementation tested on kind clusters.

## Drawbacks

- Cool domains get extra pods whenever one domain is hot.
- For HPAs with the field, `status.currentMetrics` usually shows the hottest domain, not the average.
- The feature can flap under in-zone routing, even with pacing alone, and a wider scale-down tolerance keeps more pods.
- To predict the replica count, users have to understand the HPA, scheduler placement, and routing together.
- kube-controller-manager needs the node cache whenever the gate is on.

## Alternatives

### API shape

- A `topology` field on each metric, as first sketched in the discussion on [#139434][].
  Routing defines the domain for every per-pod metric of a workload.
  A per-metric field would let one HPA evaluate CPU per zone and requests per second averaged, which makes the largest proposal hard to explain, and would need validation that rejects it on Object and External metrics.
  A per-metric override can still be added later without breaking the spec-level field.
- A field inside `behavior`, or a `scalingPolicy.topologyKey` field as proposed in [#139434][].
  Both read as rate policies, while the field changes how the HPA computes the metric.
- A flat `topologyKey` field without `aggregation`, as in topology spread constraints.
  A later aggregation mode would then need a new field, while `aggregation` defaulted to `Max` lets users omit it today.
- An annotation that carries the field on `autoscaling/v1`, as the HPA does for `metrics` and `behavior`.
  The [API conventions][api-conventions] allow no new annotations for alpha fields, and [KEP-6003][kep-6003] adds its field to both served versions.

### How per-domain values combine

- The per-domain calculation alone, without today's calculation beside it.
  Its count can fall below today's, for example during a rollout surge, when today's calculation proposes more replicas because more pods are ready than the current count.
- Sum of per-domain proposals, each domain sized alone.
  Cool domains shrink while the hot one grows, so with zone a at 2 pods and a ratio of 1.5 and zone b at 6 pods and 0.3, the sum is 3 plus 2, a scale-in from 8 to 5 while zone a is hot.
  The sum also assumes that the HPA controls where pods land, which it does not.
- Add only the hot domain's deficit.
  With even spreading across k domains, only 1 of every k new pods lands in the hot domain, so the HPA under-provisions for k rounds.
- Size every domain like the hot one, as the number of domains times `ceil(hotRatio * hotPods)`.
  This assumes an even spread that the HPA cannot see, and with 3 zones and 9 pods, a thin hot zone of 1 pod at a ratio of 1.9 gives 3 times 2, a scale-in to 6 caused by a hot zone.
- An average of the per-domain ratios, plain or weighted by pod count, which hides the hot domain again.
- The full calculation, run once per domain, with the largest replica count kept.
  One domain with no usable metrics fails the whole metric, and rounding happens twice.
- A separate per-domain evaluator, with the existing code used unchanged below 2 domains.
  It was right on every hand-worked case, but it keeps a second copy of the fill and direction rules to keep in sync by hand.
  The chosen design calls the existing rules in place, so future changes to them apply per domain.

### Pods without a domain

- Every pod without a domain in its own empty domain, including pods without a node.
  This design caused the runaway described in [Runaway scale-out while new pods wait for nodes](#runaway-scale-out-while-new-pods-wait-for-nodes).
- Every pod without a named domain shared into every domain, including scheduled pods on nodes without the label.
  In one hand-worked case, zone a at 1.79 times its target held at 6 replicas, because 2 pods at 60m on an unlabeled node joined its set.
  On a test cluster, this design scaled in from 11 to 9 replicas while the hot zone ran at 83%.
- Shared samples at full weight in every domain, without today's calculation beside it.
  Each domain then takes the 0% fill of every Pending pod, which lowers a hot domain's ratio far more than today's average does.
  In the [worked example](#worked-examples) where every zone is hot while new pods wait, that design held at 12 replicas, while the HPA without the field scaled to 16.
  Its cost also grows with domains times Pending pods, to 387 ms per calculation with 5000 single-pod domains and 1000 Pending pods.
- Drop pods without a domain.
  A key that matches nothing would leave no samples and stop the HPA, and their real load would be hidden.
- Fail the calculation when a pod has no domain, so any unscheduled pod would stop scaling.

### Reported status and controller wiring

- Report the average in `status.currentMetrics`.
  `kubectl get hpa` would show a value below target while the HPA scales out.
- Report the value of the candidate that set the count.
  Right after a scale-out, zero fills for the new pods can make a cool domain win the second pass, so the status would dip below target while one domain stays hot.
- Always register the node informer, which adds a node watch and a cache sync wait for clusters that never turn the gate on.
- Pass the whole `topology` struct to the replica calculator, which needs only the key while `Max` is the only aggregation.

### Solutions outside the HPA

- One Deployment and one HPA per zone, the workaround in [Motivation](#motivation).
- An External metric whose value is the hottest zone's utilization, from an adapter such as prometheus-adapter or KEDA.
  With a `Value` target, the HPA computes `ceil(readyPods * value / target)`, which matches `Max` without the fills.
  Each team has to join pods to zones and divide usage by requests per zone for every workload.
  A zone that reports no metrics drops out of such a query, so the HPA can scale in while that zone is unseen, and the query counts the CPU of starting pods, which the HPA treats as unready.
  We did not measure it.
- A `DoNotSchedule` zone spread constraint with the descheduler's `RemovePodsViolatingTopologySpreadConstraint` strategy.
  It keeps pod counts even across zones, which fixes a thin zone after a rollout or zone recovery, but not uneven clients, because even pod counts then still leave one zone hot.
  It works alongside `spec.topology`.
- Proportional zone-aware routing instead of in-zone routing, which sends traffic across zones whenever endpoints are unbalanced.
  [Notes](#notesconstraintscaveats-optional) describes how it works with `spec.topology`.
- Balance scale-in from the HPA.
  The HPA sets only the replica count, and the target's controller chooses the victims, work that belongs with [#124149][].

## Infrastructure Needed (Optional)

None.
