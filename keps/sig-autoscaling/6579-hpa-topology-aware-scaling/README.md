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
A zone with too few pods for its traffic then runs far above target while the average across zones stays below it, and the HPA does not scale.

This KEP adds an optional alpha field, `spec.topology`, to the `autoscaling/v2` HorizontalPodAutoscaler.
When the field is set, the HPA controller evaluates Resource, ContainerResource, and Pods metrics separately for each topology domain, such as each zone.
It then scales the whole workload on the domain with the highest ratio of current value to target.

For example, take 8 pods in 4 zones with a CPU target of 70%.
The 2 pods in one zone run at 125% of their request and the other 6 run at 50%.
The average is 68%, within the default 10% tolerance, so the HPA keeps 8 replicas today.
With `spec.topology.key: topology.kubernetes.io/zone`, the HPA sees 125% and scales to 15 replicas.

Object and External metrics are unchanged.
The HPA still sets only the replica count.
The scheduler decides where new pods land, and the workload controller decides which pods are removed on scale-in.
The field is behind the `HPATopologyAwareScaling` feature gate, which is off by default.

[Horizontal Pod Autoscaler]: https://kubernetes.io/docs/tasks/run-application/horizontal-pod-autoscale/

## Motivation

Without in-zone routing, a Service spreads requests over all ready endpoints.
Load per pod is then about the same in every zone, and the average is a fair signal.

In-zone routing changes that.
[Topology aware routing][kep-2433], the Service [`trafficDistribution`][kep-4444] field set to [`PreferSameZone`][kep-3015], and mesh locality load balancing keep each zone's requests on that zone's pods.
Users turn them on to cut cross-zone latency and data transfer cost.
Under in-zone routing, the load on one pod is its zone's traffic divided by the number of pods in that zone.

Pods per zone and traffic per zone drift apart in normal operation:

- A rollout surge, or a zone failure and recovery, leaves one zone with fewer pods than the others.
- A capacity shortage in one zone makes the scheduler place pods in other zones under a `ScheduleAnyway` spread constraint.
- Clients are not spread evenly across zones.

In each case the zone with the fewest pods for its traffic runs hot while the average stays near or below target.
Issue [#139434][] describes one zone at 95% CPU and two zones at 10%, an average of about 38%.
The HPA does not react, and the pods in the hot zone fail under load.
Production clusters using in-zone routing have hit the same pattern.
After a rollout, a zone with too few pods ran hot while the HPA's average across zones looked fine.

The workaround today is one Deployment and one HPA per zone.
It multiplies manifests, rollouts, and disruption budgets by the number of zones.
It fixes a static minimum per zone, and it does not scale across many services.

In [#139434][], a SIG Autoscaling tech lead said that per-domain scale-out is worth exploring.
The same comment said that balancing scale-in across zones is outside the HPA, because the target's controller chooses which pods to delete.
This KEP takes the scale-out part.
Zone-aware scale-in continues in [#124149][].

The HPA can find the zone of each pod without new API calls.
The HPA controller already lists the pods of its target.
[KEP-4742][] adds the PodTopologyLabelsAdmission plugin, beta and on by default since v1.35.
The plugin copies the node's `topology.kubernetes.io/zone` and `topology.kubernetes.io/region` labels onto each pod when the pod is bound.

[#139434]: https://github.com/kubernetes/kubernetes/issues/139434
[#124149]: https://github.com/kubernetes/kubernetes/issues/124149
[#143308]: https://github.com/kubernetes/kubernetes/issues/143308
[kep-2433]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/2433-topology-aware-hints
[kep-4444]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/4444-service-traffic-distribution
[kep-3015]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-network/3015-prefer-same-node
[kep-5982]: https://github.com/kubernetes/enhancements/pull/6502
[KEP-4742]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-node/4742-node-topology-downward-api
[kep-853]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-autoscaling/853-configurable-hpa-scale-velocity

### Goals

- Scale out when any one topology domain is above target beyond tolerance, even if the average across domains is below target.
- Scale in only when every domain is below target.
- Keep every decision identical to today for HPAs that do not set `spec.topology`.
  The same holds for HPAs whose pods are all in one domain, and for every HPA when the feature gate is off.
- Apply the existing HPA rules unchanged: tolerance, the handling of unready and missing pods, `behavior`, and stabilization.
- Report the value that drove the decision in `status.currentMetrics`.
- Add no API calls per HPA sync.

### Non-Goals

- Choosing which pods to delete on scale-in. The ReplicaSet controller owns that choice, and [#124149][] tracks zone-aware victim selection.
- Placing new pods in a given domain. The scheduler and topology spread constraints own placement.
- Per-domain replica counts, or a minimum and maximum per domain.
- Per-domain evaluation of Object and External metrics, which have one value for the whole workload.
- Aggregations other than `Max` in alpha.
- Changing how traffic is routed.

## Proposal

We propose a new optional field, `topology`, on `HorizontalPodAutoscalerSpec` in `autoscaling/v2`:

- `topology.key`: (string, required) the label key that defines a domain, such as `topology.kubernetes.io/zone`.
- `topology.aggregation`: (string, optional) how per-domain values combine. `Max` is the only supported value and the default.

An HPA that uses the field looks like this:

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
      policies:
      - type: Pods
        value: 1
        periodSeconds: 60
```

When the gate is on and `spec.topology` is set, the controller does the following for each Resource, ContainerResource, and Pods metric:

1. It assigns each pod of the target to a domain. The domain is the pod's own label named `key`, otherwise that label on the pod's node.
2. It runs today's calculation. Where today it computes one ratio of current value to target over all pods, it computes the ratio for each domain and keeps the highest.
3. It applies the tolerance, the unready and missing pod rules, and the replica formula to that highest ratio, as it does today to the average.
4. It reports the hottest domain's value in `status.currentMetrics`. `kubectl get hpa` shows `cpu: 125%/70%` for the example in the summary, not `cpu: 68%/70%`.

The result is the documented HPA formula, `desiredReplicas = ceil(currentReplicas * currentMetricValue / desiredMetricValue)`, with the hottest domain's value as `currentMetricValue`.
That is the formula proposed in [#139434][].

Everything else stays as it is.
HPAs without the field, Object and External metrics, and HPAs whose pods are all in one domain compute exactly what they compute today.

### User Stories (Optional)

#### Story 1 (Optional)

A team runs a checkout service in three zones behind a Service with `trafficDistribution: PreferSameZone`.
Traffic per zone is equal.
After a rollout, zone a has 2 pods and zones b and c have 4 pods each.
The pods in zone a run at 120% of their CPU request and the pods in zones b and c run at 60%.
The average is 72%, within tolerance of the 70% target, so the HPA does nothing and the zone a pods start to time out.

The team sets `spec.topology.key: topology.kubernetes.io/zone`.
The HPA now sees zone a at 120% and scales out.
The Deployment has a zone topology spread constraint, so the scheduler places most of the new pods in zone a.
The team also sets a scale-down policy of 1 pod per 60 seconds.
A later scale-in then cannot remove the new zone a pods faster than the HPA observes the effect.

#### Story 2 (Optional)

A platform team runs dozens of services as one Deployment and one HPA per zone to work around the averaging.
Each service has three copies of its manifests, three rollouts, and a fixed minimum per zone.
With `spec.topology`, each service goes back to one Deployment and one HPA, with a zone topology spread constraint and in-zone routing.

#### Story 3 (Optional)

A cluster spreads a latency-sensitive workload across racks.
Nodes carry an `example.com/rack` label, and routing prefers endpoints in the same rack.
PodTopologyLabelsAdmission copies only the zone and region labels, so pods do not carry the rack label.
The team sets `spec.topology.key: example.com/rack`.
The HPA reads the rack from each pod's node and scales on the hottest rack.

### Notes/Constraints/Caveats (Optional)

- The HPA does not control placement.
  It scales the whole workload by the hottest domain's ratio, and the scheduler decides where the new pods go.
  With a zone topology spread constraint, the scheduler favors the domains with the fewest pods, which under in-zone routing is usually the hot domain.
  Cool domains also get some of the new pods.
  [#139434][] accepts that extra capacity as the cost of avoiding a starved zone.
- The pod label comes first because PodTopologyLabelsAdmission puts the zone on most pods at binding.
  The node label is a fallback for three cases.
  The first is pods bound before their node had the label, which never receive it ([#143308][]).
  The second is clusters without the admission plugin, and the third is custom keys that the plugin does not copy.
- With zone-aware proportional load balancing, such as Envoy zone-aware routing, each zone receives traffic in proportion to its endpoints.
  Load per pod stays even, so every domain shows about the same ratio and `spec.topology` does not add pods.
  We confirmed this on a test cluster, where the HPA with `spec.topology` stayed at 10 replicas (see [Manual validation](#manual-validation-on-a-multi-zone-cluster)).
  Users can set the field without first knowing which routing mode each client uses.
- For an HPA with the field, `status.currentMetrics` shows the hottest domain's value, not the average.
  The status does not name the domain.
  [Open question 2](#open-questions) covers reporting the domain.
- If every pod is in one domain, the HPA computes exactly what it computes without the field.
  The same holds when the key matches no label on any pod or node.
- An HPA with several metrics evaluates each metric on its own, so each metric can pick a different hottest domain.
  The HPA then takes the largest replica proposal across metrics, as it does today.
- One corner case is inherited from the HPA as it is today.
  When some pods are being deleted and no pod is unready or missing, the proposal is `ceil(ratio * readyPods)`.
  That proposal can be below the current replica count even when the ratio is above 1.
  The default scale-down stabilization window of 5 minutes ignores such a proposal unless it persists for the whole window.
  [Open question 5](#open-questions) asks whether `spec.topology` should always apply a direction guard.

### Risks and Mitigations

#### Scale-in under in-zone routing

This is the most important interaction of this KEP with the rest of the system.

The HPA only lowers `spec.replicas`.
The ReplicaSet controller picks the pods to delete, and it does not consider topology domains.
Among ready pods, it prefers to delete pods that share a node with more pods of the same workload, and then pods that became ready most recently.
It counts the workload's pods on each node once per scale-in, before it deletes any pod.
After a scale-out driven by `spec.topology`, the newest pods are usually the ones the scheduler placed in the hot domain.
A later scale-in can therefore remove the pods that fixed the hot domain, and the HPA then scales out again.

We measured this on the test clusters with the default `behavior`.
See [Manual validation](#manual-validation-on-a-multi-zone-cluster) for the setup.

- Thin zone, one node per zone.
  After the scale-out to 22, one scale-in from 22 to 10 removed every pod in zones a and c.
  Zones b and d kept 5 pods each.
- Thin zone, two nodes per zone.
  The replica count went from 10 to 20 and 22, then to 11, 10, 17, 10, 20, and 22.
- Hot zone, one node per zone.
  After the scale-out to 16, zone-blind scale-ins and scale-outs took the count to 14, 13, 15, and 18.
- Hot zone, two nodes per zone.
  After the load cooled, the count went from 16 to 8, 11, 9, and 14, and one zone was back at 103%.
- One warm zone that then cools, with 12 pods, 3 per zone, and two nodes per zone.
  The count went from 12 to 8, 10, 12, 9, and 14, and one zone reached 135%.

With one node per zone, every pod in the most populated zone ranks first, so one scale-in can empty whole zones.
With two nodes per zone, the victims spread over more nodes, and the HPA still flapped.
Production clusters have many nodes per zone, which spreads the victims further.
The rule that deletes the most recently ready pods first still favors the pods in the hot domain.

The HPA without `spec.topology` does not flap in the same situation, because it never reacts to the depleted zone.
That depleted zone is the original problem that this KEP addresses.

The mitigation for alpha is to pace scale-in with `behavior.scaleDown` ([KEP-853][kep-853]).
Each removal should take effect, and show up in the metrics, before the HPA makes the next one.
We recommend a `Pods` policy of 1 pod per period, with a period longer than the metric resolution plus the HPA sync period:

```yaml
behavior:
  scaleDown:
    policies:
    - type: Pods
      value: 1
      periodSeconds: 60
```

We ran the warm-zone scenario above with this policy on both topologies.
On each topology, the HPA scaled in from 12 to 11 and then stayed at 11, with no flapping.
With two nodes per zone, the hottest zone settled at 69%, within tolerance of the 70% target.
`Max` stops scale-in at that point, so the HPA settles above the count that balanced placement needs.

The user documentation for `spec.topology` will recommend this pacing for alpha.
Unpaced scale-in flapped on both test topologies, and 1 pod per 60 seconds was stable on both.
We therefore propose that from beta, when `spec.topology` is set and `behavior.scaleDown` is not, the HPA uses a paced scale-down policy by default.
[Open question 1](#open-questions) asks SIG Autoscaling for input on that default.

Victim selection that respects domains is out of scope and belongs with [#124149][].
[KEP-5982][kep-5982], the Pod Deletion Preference API, is related upstream work on victim selection.
An external controller can already steer victims with the `controller.kubernetes.io/pod-deletion-cost` annotation, which the ReplicaSet controller ranks above node co-location.
This KEP does not set that annotation.

#### Over-provisioning

`Max` scales the whole workload by the hottest domain's ratio.
When a domain is hot because it has too few pods, the formula adds pods to every domain to fix one.
Take 3, 3, 3, and 1 pods per zone, even traffic per zone, and a 70% target.
The single pod runs at 150%, so the proposal is `ceil(2.14 * 10)`, which is 22.
Balanced placement needs about 9 pods, so the proposal is about 2.4 times that count.

The overshoot is bounded by `maxReplicas` and the `behavior.scaleUp` policies.
On the test cluster with one node per zone, this workload scaled from 10 to 20 and then 22 within 20 seconds.
The thin zone went from 1 pod to 5.
Scale-in then brings the count back down, but it does not respect domains (see [Scale-in under in-zone routing](#scale-in-under-in-zone-routing)).

If the hot domain cannot receive pods, for example because it has no capacity and the spread constraint is `ScheduleAnyway`, the new pods land in other domains.
The hot domain stays hot, and the HPA keeps scaling out up to `maxReplicas`.
Pods that stay Pending do not cause this, because they temper every domain (see the next section).

#### Runaway scale-out while new pods wait for nodes

New pods often wait for a node to be provisioned.
They are Pending, have no `spec.nodeName`, and therefore no domain yet.

An early design gave such pods their own empty domain.
On a scale-up, the HPA fills Pending pods in at 0% usage.
In that design, the fill never reached the hot domain, so the hot domain's ratio stayed high while the pod count grew.
Each sync multiplied the larger pod count by the same ratio.
The test cluster simulated a node provisioning delay of 90 seconds.
The desired count went from 8 to 10, 17, 28, and then 40, the maximum, within 30 seconds.
Then 31 pods landed in one zone.

In the proposed design, a pod without a node joins every domain's sample set.
Its 0% fill tempers every domain, as today it tempers the average.
On the same test, with two worker nodes per zone, the proposed design scaled from 8 to 15 when the zone ran hot. Seven new pods then waited about 70 seconds for capacity, and the HPA held at 15 the whole time. When capacity arrived, all seven landed in one zone, and the zone-blind scale-ins and re-scale-outs described in [Scale-in under in-zone routing](#scale-in-under-in-zone-routing) followed (15, 11, 9, 11, 13).

#### Changes for HPAs that do not use the field

A change that alters any decision for HPAs that do not set the field would be a regression.
The controller reads the gate once at construction.
It passes an empty topology key unless the gate is on and the field is set.
With an empty key, the code calls the same functions with the same inputs as today.
With one domain, the single sample set equals today's input.
The existing replica calculator cases rerun with the key set and every pod in one zone, 63 subtests in all.
They must produce their existing expected values (see [Unit tests](#unit-tests)).

#### Controller startup and the node cache

When the gate is on, the HPA controller waits for the node informer cache to sync before it starts its workers.
Today it waits only for the HPA and pod caches.
If the node cache cannot sync, no HPA is reconciled, including HPAs that do not use the field.
In a default kube-controller-manager, other controllers already use the shared node informer, and the shared informers' client can list and watch nodes.
A custom deployment that runs only the HPA controller with restricted credentials needs node list and watch access before it enables the gate.

#### Security and UX review

The feature adds no RBAC rules.
kube-controller-manager's shared informers use the controller manager's own credentials, not the HPA controller's service account, so the HPA role needs no node permission.

Domain values come from pod labels and node labels.
Anyone who can set labels on pods that match an HPA's selector can already change that HPA's input, because those pods count in today's average.
Node labels are set by the kubelet, the cloud controller manager, or a node provisioner.
A compromised kubelet can move its own pods into another domain.
It can already report false metrics for those pods, so this adds no new capability.

SIG Autoscaling reviewers will review the API and the status semantics.
We will ask wg-workload-aware-scheduling to review the interaction with placement and scale-in.
Security review follows the normal KEP and production readiness process.

## Design Details

### API

The `autoscaling/v2` types gain one optional field and one new struct:

```go
type HorizontalPodAutoscalerSpec struct {
	ScaleTargetRef CrossVersionObjectReference `json:"scaleTargetRef" protobuf:"bytes,1,opt,name=scaleTargetRef"`
	MinReplicas *int32 `json:"minReplicas,omitempty" protobuf:"varint,2,opt,name=minReplicas"`
	MaxReplicas int32 `json:"maxReplicas" protobuf:"varint,3,opt,name=maxReplicas"`
	Metrics []MetricSpec `json:"metrics,omitempty" protobuf:"bytes,4,rep,name=metrics"`
	Behavior *HorizontalPodAutoscalerBehavior `json:"behavior,omitempty" protobuf:"bytes,5,opt,name=behavior"`
	Topology *HorizontalPodAutoscalerTopology `json:"topology,omitempty" protobuf:"bytes,6,opt,name=topology"`
}

type HorizontalPodAutoscalerTopology struct {
	Key string `json:"key" protobuf:"bytes,1,opt,name=key"`
	Aggregation HPATopologyAggregation `json:"aggregation,omitempty" protobuf:"bytes,2,opt,name=aggregation,casttype=HPATopologyAggregation"`
}

type HPATopologyAggregation string

const (
	MaxTopologyAggregation HPATopologyAggregation = "Max"
)
```

The field documentation, which is the user-facing contract:

| Field | Type | Description |
| --- | --- | --- |
| `spec.topology` | `HorizontalPodAutoscalerTopology`, optional | When set, the HPA evaluates Resource, ContainerResource, and Pods metrics separately for each topology domain and scales on the domain with the highest ratio of current value to target. Object and External metrics are not affected. When not set, metrics are averaged across all pods. Alpha, gated by `HPATopologyAwareScaling`. |
| `spec.topology.key` | string, required | The label key that defines a domain, such as `topology.kubernetes.io/zone`. The domain of a pod is the value of this label on the pod, or on the pod's node when the pod does not carry it. |
| `spec.topology.aggregation` | `HPATopologyAggregation`, optional | How per-domain values combine into one value. `Max`, the only supported value, uses the domain with the highest ratio of current value to target. Defaults to `Max`. |

Validation, in `pkg/apis/autoscaling/validation`:

- `key` is required and must be a valid label key, checked with `ValidateLabelName`.
- `aggregation` must be empty or `Max`. Any other value fails with `NotSupported`.
- The checks are handwritten, and the field has no declarative validation tags.
  An `autoscaling/v1` request carries the field in an annotation, which tags on the `autoscaling/v2` types cannot reach.

Defaulting, in `pkg/apis/autoscaling/v2`:

- `SetDefaults_HorizontalPodAutoscalerTopology` sets `aggregation` to `Max` when it is empty.

Gate handling, in `pkg/registry/autoscaling/horizontalpodautoscaler`:

- With the gate off, `dropDisabledFields` clears `spec.topology` on create.
  On update, it clears the field unless the stored object already has it.
  This is the standard pattern for alpha fields.

The `autoscaling/v1` round trip:

- `autoscaling/v1` has no `topology` field.
  Converting to v1 stores the field as JSON in the annotation `autoscaling.alpha.kubernetes.io/topology`, as the HPA already does for `metrics`, `behavior`, and tolerances.
- Converting from v1 reads the annotation back.
  Malformed JSON or an empty `key` is ignored, and an empty `aggregation` defaults to `Max`.
- `DropRoundTripHorizontalPodAutoscalerAnnotations` removes the annotation, so it never shows up on v2 reads.

The `autoscaling/v2beta1` and `autoscaling/v2beta2` versions are no longer served, so they need no change.

### Controller

#### Wiring

- `NewHorizontalController` takes a node informer, passed from `cmd/kube-controller-manager/app/autoscaling.go` and from `startHPAControllerAndWaitForCaches` in the integration tests.
- The controller reads the gate once, at construction.
  It obtains the node lister, and so registers the node informer, only when the gate is on.
  `Run` waits for the node cache only in that case.
- `topologyKeyForHpa` returns `spec.topology.key` when the gate is on and the field is set, and the empty string otherwise.
- `GetResourceReplicas`, `GetRawResourceReplicas`, and `GetMetricReplicas` take that key.
  The Resource and ContainerResource paths use the first two, and the Pods path uses the third.
  The Object and External paths do not take the key.
- `NewReplicaCalculator` takes the node lister.

The calculator needs only the key, not the whole struct, while `Max` is the only aggregation.

#### Finding the domain of a pod

The calculator builds a map from pod name to domain, once per calculation, from the pod list it already reads:

```go
type podDomains map[string]string

func (c *ReplicaCalculator) domainOf(pod *v1.Pod, topologyKey string) (string, bool) {
	if domain := pod.Labels[topologyKey]; domain != "" {
		return domain, true
	}
	if pod.Spec.NodeName == "" {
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

1. A non-empty pod label named `key` gives the domain.
   An empty label value falls through to the node.
2. A pod with no `spec.nodeName` has no domain yet.
   Its samples join every domain's sample set.
3. Otherwise the domain is the node's value for `key`, read from the informer cache.
   A node without the label, or a node missing from the cache, gives the empty domain `""`.
   The empty domain is evaluated like any other domain.
4. A metric sample for a pod that is not in the pod list joins every domain's sample set.

Rule 2 prevents the runaway described in [Risks and Mitigations](#runaway-scale-out-while-new-pods-wait-for-nodes).
Rule 3 keeps real load on unlabeled nodes visible without diluting a hot zone.
See [Pods without a domain](#pods-without-a-domain) for the designs that lost.

#### Computing the ratio

Today's calculation has two passes.
The first pass computes the usage ratio over the ready pods' samples.
If there are unready pods on a scale-up, or missing pods, the calculator fills in their samples:

- Missing pods: 0 on a scale-up.
  On a scale-down they get 100% of the request, or the target if it is higher, for Resource metrics, and the target value for Pods and AverageValue metrics.
- Unready pods: 0 on a scale-up.

The second pass then recomputes the ratio, and guards keep the current count when the change is within tolerance or the direction flipped.

The proposal changes only the two ratio computations.
Each one splits the samples into per-domain sets and keeps the highest ratio.
For Resource metrics:

```diff
-	usageRatio, utilization, rawUtilization, err := metricsclient.GetResourceUtilizationRatio(metrics, requests, targetUtilization)
+	domains := c.domainsOf(podList, topologyKey)
+	usageRatio, utilization, rawUtilization, err := domains.resourceUtilizationRatio(metrics, requests, targetUtilization)
```

For Pods and AverageValue metrics, the combining function is:

```go
func (d podDomains) metricUsageRatio(metrics metricsclient.PodMetricsInfo, targetUsage int64) (usageRatio float64, usage int64) {
	for i, group := range d.split(metrics) {
		groupRatio, groupUsage := metricsclient.GetMetricUsageRatio(group, targetUsage)
		if i == 0 || groupRatio > usageRatio {
			usageRatio, usage = groupRatio, groupUsage
		}
	}
	return usageRatio, usage
}
```

`split` returns one sample set per domain, sorted by domain name, with the shared samples of rules 2 and 4 copied into each set.
When no sample belongs to a domain, `split` returns the input as the only set.

Everything else stays workload-wide and unchanged:

- `groupPods`, which sorts pods into ready, unready, missing, and ignored.
- The fills. A filled sample lands in its pod's own domain, or in every domain for a pod without a node.
- The tolerance check, applied once, to the highest ratio.
- The direction guards.
- The replica count: `ceil(ratio * readyPods)` without fills, and `ceil(ratio * samples)` with fills.

These properties follow:

- The HPA scales out when the hottest domain is above `1 + tolerance`.
  The unready and missing pod rules that today temper the average now temper each domain.
- The HPA scales in only when the hottest domain is below `1 - tolerance`, which means every domain is below target.
- A domain above a ratio of 1 puts the calculation on the scale-up branch, so the fills and guards treat it as a scale-up.
- On a scale-up, a domain with no usable samples is filled at 0 and cannot hold back a hot domain.
- On a scale-down, a domain whose pods all miss metrics is filled at 100% of its request, or at the target when that is higher.
  A domain the HPA cannot see, as in a zone partition, is never assumed idle, so it blocks scale-in.
- The HPA ignores unready pods on a scale-down today, so a domain with only unready pods does not block scale-in.

If one domain's ratio computation fails, for example because the requests of its pods sum to zero, the calculator skips that domain.
It returns the error only when no domain yields a ratio, so a single domain returns the same error as today.

#### Reported status

`status.currentMetrics` holds the first-pass values of the hottest domain.
For Resource and ContainerResource metrics, that is both `averageUtilization` and `averageValue` from the same domain.
For Pods metrics, it is that domain's `averageValue`.
Ties go to the domain whose name sorts first, so the status does not alternate between equal domains.

#### Worked examples

Each pod requests 200m CPU, the target is 70% utilization, and the tolerance is 0.1.
Utilization is truncated to a whole percent, as today.

| Case | Pods and usage | Without `spec.topology` | With `spec.topology` |
| --- | --- | --- | --- |
| Hot zone | 8 ready pods, 2 per zone in a, b, c, and d. Zone a at 250m, others at 100m. | 1100m of 1600m is 68%. The ratio is 0.97, within tolerance. Stays at 8. | Zone a uses 500m of 400m, which is 125%. The ratio is 1.79. `ceil(1.79 * 8)` is 15. Status shows 125%. |
| New pods wait for nodes | The hot zone case after the scale-out: 8 ready pods plus 7 Pending pods with no node. Current 15. | 68%, within tolerance. Stays at 15. | The first pass gives 1.79. The 7 Pending pods are filled at 0 in every domain. Zone a then uses 500m of 1800m, which is 27% and a ratio of 0.39. The direction flipped, so the HPA stays at 15. |
| Zone a cools only partly | 12 ready pods, 3 per zone. Zone a at 130m, others at 90m. | 1200m of 2400m is 50%. The ratio is 0.71. `ceil(0.71 * 12)` is 9. | Zone a is at 65%, a ratio of 0.93, within tolerance. Stays at 12. |
| Every zone cools | 12 ready pods, 3 per zone, all at 90m. | 45%, a ratio of 0.64. `ceil(0.64 * 12)` is 8. | Every zone at 45%. `ceil(0.64 * 12)` is 8. |
| Zone without metrics | 8 pods, 2 per zone, all at 100m. Zone d's 2 pods are Running and Ready with no metrics yet. Current 8. | The first pass gives 50%, a ratio of 0.71. The missing pods are filled at 200m, which gives 1000m of 1600m, 62%, and a ratio of 0.89. `ceil(0.89 * 8)` is 8. Stays at 8. | The first pass gives 0.71. Zone d is filled at 200m per pod, which is 100% and a ratio of 1.43. The direction flipped, so the HPA stays at 8. |

### Open questions

1. Scale-in pacing default.
   Without pacing, scale-in under in-zone routing removed the pods that fixed a hot domain, and the HPA flapped on both test topologies.
   A `Pods` policy of 1 pod per 60 seconds was stable on both (see [Scale-in under in-zone routing](#scale-in-under-in-zone-routing)).
   For alpha, the documentation recommends `behavior.scaleDown` with a `Pods` policy of 1 pod per period longer than the metric resolution plus the sync period.
   We propose that from beta, when `spec.topology` is set and `behavior.scaleDown` is not, the HPA uses a paced scale-down policy by default.
   We ask SIG Autoscaling for input on that default and its period.
2. Reporting the deciding domain.
   `status.currentMetrics` shows the hottest domain's value but not its name.
   Options are a new optional status field, the `ScalingActive` condition message, or the `SuccessfulRescale` event message.
3. A usage signal for operators.
   Today the only way to find HPAs that use the field is to read the HPA objects.
   Decide before beta whether a controller metric should count them.
4. The node fallback once PodTopologyLabelsAdmission is GA.
   We expect to keep it, because custom keys such as racks are not copied by the plugin, and because of [#143308][].
5. A direction guard for every calculation when `spec.topology` is set.
   The no-fill path has no direction guard today (see [Notes](#notesconstraintscaveats-optional)).
   Adding one only for HPAs with the field would need a change to lines that the unset path shares.
6. More aggregations.
   The `aggregation` field leaves room for other modes without a new field.
   We have no use case for one yet.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

The replica calculator tables in `replica_calculator_test.go` run through two helpers, `runResourceCase` and `runMetricCase`, instead of inline loops.
The test fixture can place pods on nodes with labels.
With these two changes, the cases of four existing tables rerun with the topology key set and every pod in one zone.
The existing cases and their expected values do not change.

##### Unit tests

Coverage from `go test -cover` before and after the change, one line per package in the template's form:

- `k8s.io/kubernetes/pkg/controller/podautoscaler`: `2026-12-14` - `91.1%` before, `91.9%` after
- `k8s.io/kubernetes/pkg/apis/autoscaling/validation`: `2026-12-14` - `95.5%` before, `95.7%` after
- `k8s.io/kubernetes/pkg/registry/autoscaling/horizontalpodautoscaler`: `2026-12-14` - `59.4%` before, `60.6%` after
- `k8s.io/kubernetes/pkg/apis/autoscaling/v1`: `2026-12-14` - `18.4%` before, `19.7%` after, mostly generated conversion code

New tests:

- `pkg/apis/autoscaling/validation`: `TestValidateHorizontalPodAutoscalerTopology` covers an unset field, a zone key with the default aggregation, and a custom key with `Max`.
  It also covers an empty key, an invalid key, and an unsupported aggregation.
- `pkg/apis/autoscaling/v2`: `TestSetDefaultsHorizontalPodAutoscalerTopology` has 3 cases.
  An unset field stays unset, an empty aggregation defaults to `Max`, and an explicit `Max` is kept.
- `pkg/apis/autoscaling/v1` and `pkg/apis/autoscaling/v2`: `TestHorizontalPodAutoscalerAnnotations` includes the new `autoscaling.alpha.kubernetes.io/topology` annotation.
- `pkg/apis/autoscaling/v1`: `TestTopologyRoundTripThroughV1` covers the annotation round trip and the default aggregation.
  It also covers an annotation with an empty key, which the conversion ignores.
- `pkg/apis/autoscaling/fuzzer`: the autoscaling fuzzer normalizes `spec.topology`, so `TestRoundTripTypes` covers the field.
- `pkg/registry/autoscaling/horizontalpodautoscaler`: `TestDropDisabledTopology` covers create and update with the gate on and off.
  It includes an update with the gate off that keeps a field the stored object already has.
- `pkg/controller/podautoscaler`:
  - `TestReplicaCalcResourceTopology`, 19 cases.
    They cover averaging without the key, a hot zone, the node-label fallback, and the pod label taking precedence.
    They cover scheduled pods on an unlabeled node, a hot pod on a node missing from the cache, and no pod with a zone.
    They cover scale-down only when every zone is below target, a zone at target that blocks scale-down, and zones without metrics on scale-up and scale-down.
    They cover unready pods in hot and cold zones, a zone with only unready pods that does not block scale-in, pods waiting for a node, and pods being deleted in a lost zone.
    They also cover the tie rule, and a zero and the default scale-up tolerance applied to the hottest zone.
  - `TestReplicaCalcPodMetricTopology`, 4 cases, for Pods metrics.
    They cover averaging without the key, a hot zone, scale-down only when every zone is below target, and a zone without metrics on scale-down.
  - `TestReplicaCalcRawResourceTopology`, 2 cases, for Resource metrics with an `AverageValue` target.
    They cover averaging without the key and a hot zone.
  - Every case of `TestReplicaCalcResourceScale`, `TestReplicaCalcPodMetric`, `TestReplicaCalcResourceTolerance`, and `TestReplicaCalcResourceMissingMetrics` reruns with the key set and every pod in one zone.
    These 63 subtests must produce the existing expected values.
  - `TestTopologyAwareScaling` in `horizontal_test.go` runs the controller.
    With the gate on, it scales on the hottest zone and reports that zone's value.
    With the gate off, it ignores the field.
    Without the field, it averages.
    With a Pods metric, it scales on the hottest zone.

Every expected value in the new tests is derived by hand from the rules in this KEP.

##### Integration tests

The implementation passes the node informer to the controller from `startHPAControllerAndWaitForCaches` in `test/integration/podautoscaler`.
On master, that helper passes only the HPA and pod informers.

`TestHPAWithTopology` in `behavior_test.go`, next to `TestHPAWithTolerance`, creates two nodes with zone labels and a Deployment with 4 pods bound across them.
A fake metrics client reports pod metrics with one hot zone.
The test has 3 subtests:

- `topology_set_scales_on_hot_zone`: with the gate on and the field set, the HPA reports the hot zone's 90%, and the Deployment scales from 4 to 8 replicas.
- `topology_unset_averages_zones`: without the field, the HPA reports the 50% average, and the Deployment stays at 4.
- `feature_gate_disabled_drops_field`: with the gate off, an HPA created with the field is stored without it.

- [TestHPAWithTopology](https://github.com/kubernetes/kubernetes/tree/master/test/integration/podautoscaler): [integration master](https://testgrid.k8s.io/sig-release-master-blocking#integration-master?include-filter-by-regex=TestHPAWithTopology), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=TestHPAWithTopology)

##### e2e tests

The e2e test is in `test/e2e/autoscaling/horizontal_pod_autoscaling_topology.go`, marked with the `HPATopologyAwareScaling` feature gate.
The key is any label, so the test does not need a multi-zone cluster.
It runs two identical Deployments of 2 pods, each with its own HPA, and sets `spec.topology` on only one of the HPAs.
In each Deployment, the test labels the pods into two domains with a test-only key.
It then sets CPU load on the pods of one domain through the API server pod proxy.
The test passes when the HPA with `spec.topology` scales out to 4 replicas and the other HPA stays at 2.
On the 4-zone kind cluster described in [Manual validation](#manual-validation-on-a-multi-zone-cluster), the run reported 1 Passed and 0 Failed in 206 seconds.
The test is meant for the SIG Autoscaling job that enables alpha and beta HPA features.

- [HPA topology-aware scaling](https://github.com/kubernetes/kubernetes/tree/master/test/e2e/autoscaling): [SIG autoscaling](https://testgrid.k8s.io/sig-autoscaling-hpa-presubmits#gci-gce-autoscaling-hpa-cpu-alpha-beta-pull&include-filter-by-regex=HPATopologyAwareScaling), [triage search](https://storage.googleapis.com/k8s-triage/index.html?test=HPATopologyAwareScaling)

##### Manual validation on a multi-zone cluster

We ran the implementation on kind clusters with 4 zones, in two topologies: one worker node per zone, and two worker nodes per zone.
The control plane ran the implementation branch with the gate on.
The clusters ran metrics-server, and PodTopologyLabelsAdmission was on.
The kube-controller-manager ran with `--horizontal-pod-autoscaler-sync-period=10s` and `--horizontal-pod-autoscaler-downscale-stabilization=60s`.
The defaults are 15 seconds and 5 minutes, so the timings below are shorter than on a default cluster.
Each pod ran a CPU burner whose load the test set per pod through the API server pod proxy.
A driver modeled routing in three ways: in-zone, even per zone, and proportional to endpoints per zone, which is how Envoy zone-aware load balancing behaves.
Each scenario ran two identical workloads side by side, one with `spec.topology` and one without.
Every HPA used a CPU target of 70%.

| Scenario | Without `spec.topology` | With `spec.topology` |
| --- | --- | --- |
| Hot zone under in-zone routing, 8 replicas, zone a pods at 125% CPU | Stays at 8. Status shows 69%. | With one node per zone, scales from 8 to 14 about 30 seconds after the load shifted, then to 16. Zone a runs near 60%. With two nodes per zone, scales from 8 to 13 and then 16. Zone a runs at 63%. Status shows the hottest zone. |
| Thin zone, 3, 3, 3, and 1 pods per zone, even traffic per zone | Stays at 10 with the single pod at 150%. | With one node per zone, scales from 10 to 20 and then 22 within 20 seconds. The thin zone goes from 1 pod to 5. With two nodes per zone, scales from 10 to 20 and then 22. |
| Traffic proportional to endpoints per zone, thin-zone layout | Stays at 10. | Stays at 10. |
| Rollout under steady load, 8 replicas | Stays at 8. | Stays at 8. No scale-down during or after the rollout. |
| Zone outage and recovery. During the recovery rollout, zone a drops to one pod at 110%. | Does not scale out. | Scales to 10 or 11 in one sync. |
| Custom key, racks that span two zones, label on nodes only | Not recorded. | Scales on the hot rack, to 12. |
| New pods wait 90 seconds for a node | Stays at 8. | Two nodes per zone: scales to 15 and holds at 15 while 7 pods wait about 70 seconds, instead of compounding. The incumbent design that counted pending pods as their own domain went from 8 to 40 in 30 seconds. |
| 2 pods at about 30% CPU on a node without the zone label, plus a hot zone | Not recorded. | With one node per zone, scales from 8 to 13 and then 15. With two nodes per zone, scales from 8 to 13. The unlabeled pods stay at about 30% and do not hide the hot zone. |
| Scale-in after a topology scale-out, default `behavior` | Does not react to the depleted zone. | Flaps on both topologies, as described in [Scale-in under in-zone routing](#scale-in-under-in-zone-routing). |
| Scale-in with `behavior.scaleDown` at 1 pod per 60 seconds. 12 pods, 3 per zone, with one warm zone, and then every zone cools. | Not recorded. | Scales in from 12 to 11 and stays at 11 on both topologies, with no flapping. With two nodes per zone, the hottest zone settles at 69%. |

We also ran real request traffic in place of the modeled routing:

- Service `trafficDistribution: PreferSameZone`, with one fortio load generator pinned to each zone and per-request CPU work in the pods.
  Without `spec.topology`, the HPA stayed at 8 replicas while zone a measured 121% CPU.
  During the hot phase it reported between 61% and 66%.
  With `spec.topology`, it scaled from 8 to 14 about 40 seconds after the load shifted, and then to 16.
  Zone a then measured 60%.
  Later scale-ins removed pods from zone a and the HPA scaled out again, up to 18, which is the scale-in interaction described in [Risks and Mitigations](#scale-in-under-in-zone-routing).
- Istio 1.32 locality load balancing, with native sidecars in every pod, a DestinationRule that sets outlier detection, and one load generator pinned to each zone.
  Without `spec.topology`, the HPA stayed at 8 replicas while the pods in zone a ran at 124% of the application container's request.
  During the hot phase it reported between 44% and 46%, the average over all pods with the sidecar's request included.
  With `spec.topology`, it scaled from 8 to 10 and then 12 within about 30 seconds.
  The hot zone fell from 79% to 57% of the pod's request, which includes the sidecar.
  The same scale-in interaction followed.
  Pod-level Resource metrics count the sidecar's usage and request. `ContainerResource` targets only the application container.

### Graduation Criteria

#### Alpha

- The `HPATopologyAwareScaling` feature gate, off by default, guards the API field and the controller behavior.
- Validation, defaulting, the `autoscaling/v1` round trip, and the controller change are implemented.
- The unit tests, the integration test, and the e2e test in the [Test Plan](#test-plan) are implemented and passing.
- User documentation for the HPA describes `spec.topology`, the status semantics, and the recommended scale-down pacing.

#### Beta

- Open questions 1, 2, and 3 are resolved.
  They cover the scale-down default, reporting the deciding domain, and the usage signal.
- Feedback from production clusters using in-zone routing, including scale-in with and without scale-down pacing.
- The e2e test is in Testgrid and linked in this KEP.
- The upgrade, downgrade, and upgrade path is tested manually and documented in this KEP.
- All issues found during alpha are resolved.

#### GA

- Real-world usage in production clusters using in-zone routing, with at least two releases at beta.
- All issues and gaps identified as feedback during beta are resolved.

#### Deprecation

Not applicable. This KEP deprecates nothing.

### Upgrade / Downgrade Strategy

Upgrade:

- Existing HPAs keep working as they do today.
  To use the feature, enable `HPATopologyAwareScaling` on kube-apiserver and kube-controller-manager, and set `spec.topology` on an HPA.

Downgrade:

- With the gate turned off in kube-controller-manager, every HPA averages again from its first sync after the restart, whether or not it has the field.
- With the gate turned off in kube-apiserver, existing objects keep the field, and updates preserve it.
  New objects cannot set it.
- After a downgrade to a release without the field, the API server does not return the field, and any write to the object removes it from storage.

### Version Skew Strategy

Only kube-apiserver and kube-controller-manager are involved.
No node component changes.

- A newer kube-apiserver with an older kube-controller-manager accepts and stores the field, and the controller ignores it.
  The HPA averages, which is today's behavior.
- An older kube-apiserver with a newer kube-controller-manager cannot store the field, so the controller never sees it.
- A kube-controller-manager from this release reads only `spec.topology.key`.
  When a later release adds an aggregation value, this older kube-controller-manager ignores the value and treats every HPA with the field as `Max`.
  A future aggregation value must therefore come behind its own feature gate, so that clusters turn it on only after every kube-controller-manager understands it.
- In a highly available control plane where the gate differs across API servers, a create through a server with the gate off drops the field.
  An update through such a server keeps a field that is already stored.
- PodTopologyLabelsAdmission runs in kube-apiserver.
  When it is off or older, pods lack the zone label and the controller uses the node label.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `HPATopologyAwareScaling`
  - Components depending on the feature gate: `kube-apiserver` and `kube-controller-manager`

Changing the gate requires a restart of kube-apiserver and kube-controller-manager, as for every gate.
No node needs downtime or reprovisioning.

###### Does enabling the feature change any default behavior?

No.
HPAs that do not set `spec.topology` compute the same results.
With the gate on, kube-controller-manager also waits for the node informer cache before it starts the HPA workers.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes.
With the gate off in kube-controller-manager, HPAs that have the field average again at their next sync.
The field stays on the stored objects.
Users can also remove the field from an HPA at any time to return that HPA to averaging.

###### What happens if we reenable the feature if it was previously rolled back?

HPAs that still have the field evaluate per domain again at their first sync after kube-controller-manager restarts.
HPAs created while the gate was off in kube-apiserver do not have the field, because the API server dropped it.
An HPA with a hot domain can scale out right after re-enablement, which is the intended behavior.

###### Are there any tests for feature enablement/disablement?

Yes.

- `TestDropDisabledTopology` covers the API server side, including an update with the gate off that keeps a stored field.
- The integration subtest `TestHPAWithTopology/feature_gate_disabled_drops_field` runs an API server with the gate off and checks that an HPA created with the field is stored without it.
- `TestTopologyAwareScaling` has a case named "topology is ignored with the feature gate disabled".
  With the field set and the gate off, the controller averages and reports the average.
- On the 4-zone kind cluster, we toggled the gate on the real kube-apiserver and kube-controller-manager binaries.
  With the gate off, an HPA created with the field was stored without it.
  With the gate on, a new HPA was stored with the field and with `aggregation` defaulted to `Max`, and the earlier HPA stayed without the field.
  With the gate off again, the stored field was kept, including through an unrelated update.

Before beta, we will add a controller-side toggle test.
It will check that an HPA with the field averages with the gate off in kube-controller-manager, and evaluates per domain again with the gate back on.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

- If the node informer cannot sync, the HPA controller does not start its workers, and no HPA is reconciled.
  See [Controller startup and the node cache](#controller-startup-and-the-node-cache).
- During a rollout across several API servers, a create through a server with the gate off drops the field.
  The user sees an HPA without `spec.topology` and can apply it again.
- Workloads whose HPA sets the field can scale out more, and can flap on scale-in without pacing.
  See [Risks and Mitigations](#risks-and-mitigations).
  Workloads whose HPA does not set the field are not affected.

###### What specific metrics should inform a rollback?

- `horizontal_pod_autoscaler_controller_desired_replicas{namespace,hpa_name}` oscillating for an HPA with the field, while the `SuccessfulRescale` events of that HPA alternate between scale-up and scale-down.
  That pattern shows flapping.
  `horizontal_pod_autoscaler_controller_reconciliations_total` has no HPA label, so it cannot show flapping for one HPA.
- `horizontal_pod_autoscaler_controller_desired_replicas` pinned at `maxReplicas` for HPAs with the field.
- `horizontal_pod_autoscaler_controller_reconciliations_total` with `error="internal"` rising after enablement.
- `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` rising by more than 5% after enablement.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Partly.
The live gate toggle in [Feature Enablement and Rollback](#feature-enablement-and-rollback) covered enablement and disablement on the real binaries.
It checked the stored objects at each step.
The integration subtest `TestHPAWithTopology/feature_gate_disabled_drops_field` covers the API server side with the gate off.
The controller-side toggle test remains for beta.
It will check that an HPA with the field scales per domain, averages with the gate off, and scales per domain again with the gate back on.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

An HPA uses the feature when `spec.topology` is set.
For example, `kubectl get hpa -A -o json | jq -r '.items[] | select(.spec.topology) | .metadata.namespace + "/" + .metadata.name'` lists those HPAs.
[Open question 3](#open-questions) covers a controller metric for beta.

###### How can someone using this feature know that it is working for their instance?

- [x] Events
  - Event Reason: `SuccessfulRescale`, with a message that names the metric above target, when a hot domain drives a scale-out.
- [x] API .status
  - Condition name: `ScalingActive` stays `True` while metrics are computed.
  - Other field: `status.currentMetrics` shows the hottest domain's value.
    While one domain is hot, `kubectl get hpa` shows a value above target even when the average is below target.

To check a value by hand, list the pods with their domain, for example with `kubectl get pods -l <selector> -L topology.kubernetes.io/zone`.
Then compare the per-domain average from `kubectl top pods` with the value in `status.currentMetrics`.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

`horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` has no HPA label, so the SLO is cluster-wide.
With the same HPAs and pod counts, the duration for Resource and Pods metrics should stay within 5% of its value before the field was enabled.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds`, `horizontal_pod_autoscaler_controller_metric_computation_total`, `horizontal_pod_autoscaler_controller_reconciliations_total`, `horizontal_pod_autoscaler_controller_desired_replicas`
  - [Optional] Aggregation method: by `metric_type`, `action`, and `error`, and by `namespace` and `hpa_name` for `desired_replicas`
  - Components exposing the metric: `kube-controller-manager`

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

- Per-domain utilization for each HPA.
  We did not add it, because a domain label multiplies the series count by the number of HPAs and domains.
- The domain that decided each scaling action.
  It fits better in status or in an event than in a metric. See [open question 2](#open-questions).
- A count of HPAs that use the field. See [open question 3](#open-questions).

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- Resource metrics API, usually metrics-server, and a custom metrics adapter for Pods metrics
  - Usage description: the same as for every HPA today.
    - Impact of its outage on the feature: the HPA cannot compute the metric, as today.
    - Impact of its degraded performance or high-error rates on the feature: missing samples follow today's missing pod rules, per domain.
- Topology labels on nodes, set by the kubelet, the cloud controller manager, or a node provisioner
  - Usage description: the domain of pods that do not carry the label themselves.
    - Impact of its outage on the feature: scheduled pods on nodes without the label fall in the empty domain. If every pod is there, the HPA averages, as without the field.
    - Impact of its degraded performance or high-error rates on the feature: labels added late leave some pods without a pod label ([#143308][]). The node fallback covers them.
- PodTopologyLabelsAdmission in kube-apiserver, optional
  - Usage description: copies the zone and region labels onto pods at binding, so most pods carry their domain.
    - Impact of its outage on the feature: the controller reads the node label instead.
    - Impact of its degraded performance or high-error rates on the feature: none beyond the node lookups.
- kube-scheduler with a topology spread constraint on the workload, recommended
  - Usage description: places new pods in the domains with the fewest pods.
    - Impact of its outage on the feature: new pods stay Pending, and Pending pods temper every domain, so the HPA does not keep scaling out.
    - Impact of its degraded performance or high-error rates on the feature: without a spread constraint, new pods may not land in the hot domain.
      The HPA then scales out further, up to `maxReplicas`.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No new calls per HPA sync.
The controller reads nodes from the shared informer cache.
In a default kube-controller-manager, other controllers already watch nodes through the same shared informer, so the gate adds no new watch.
A kube-controller-manager that runs only the HPA controller adds one LIST and one WATCH of nodes when the gate is on.

###### Will enabling / using this feature result in introducing new API types?

No.
`HorizontalPodAutoscalerTopology` is a struct inside the existing HorizontalPodAutoscaler type.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

- API type: HorizontalPodAutoscaler.
- Estimated increase in size: 69 bytes in JSON and 36 bytes in protobuf for `"topology":{"key":"topology.kubernetes.io/zone","aggregation":"Max"}`.
  The key is at most 317 bytes, the longest valid label key.
  The same JSON appears in the annotation on `autoscaling/v1` reads.
- Estimated amount of new objects: none.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

No.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

- Memory in kube-controller-manager: the node cache, if no other controller in the process already holds it.
  It is bounded by the node count.
- CPU in kube-controller-manager, per metric computation for an HPA with the field:
  - One map from pod name to domain.
  - One cache lookup per scheduled pod without the label.
  - Up to two splits of the samples into per-domain sets.
  - Each step is linear in the number of pods, the same order as the existing per-pod loops.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.
The controller change uses no node resources.
Extra replicas from a scale-out are bounded by `maxReplicas`, as today.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

The same as the HPA today.
The controller reads pods and nodes from informer caches, so node labels can be stale while the API server is unavailable.
It cannot read the scale subresource or write status until the API server returns.

###### What are other known failure modes?

- Domain labels are missing
  - Detection: `status.currentMetrics` equals the average across pods. `kubectl get pods -L <key>` and `kubectl get nodes -L <key>` show empty values.
  - Mitigations: label the nodes, or enable PodTopologyLabelsAdmission for zone and region keys.
  - Diagnostics: no new log messages in alpha.
  - Testing: unit tests cover pods with no domain and nodes without the label.
- Flapping on scale-in under in-zone routing
  - Detection: `horizontal_pod_autoscaler_controller_desired_replicas{namespace,hpa_name}` oscillates for the HPA, and its `SuccessfulRescale` events alternate direction.
  - Mitigations: pace scale-in with `behavior.scaleDown`, as in [Scale-in under in-zone routing](#scale-in-under-in-zone-routing), or remove `spec.topology`.
  - Diagnostics: no new log messages in alpha.
  - Testing: measured manually on the multi-zone test cluster.
- Scale-out to `maxReplicas` because the hot domain cannot receive pods
  - Detection: `horizontal_pod_autoscaler_controller_desired_replicas` at `maxReplicas`, while the pods in the hot domain stay few and the new pods run in other domains.
  - Mitigations: add capacity in the hot domain, use a `DoNotSchedule` spread constraint, limit `behavior.scaleUp`, or remove `spec.topology`.
  - Diagnostics: no new log messages in alpha.
  - Testing: not covered by an automated test. The arithmetic is covered by unit tests.
- The node cache does not sync, and the HPA controller does not start
  - Detection: `horizontal_pod_autoscaler_controller_reconciliations_total` stops increasing, and kube-controller-manager logs show it waiting for caches to sync.
  - Mitigations: grant node list and watch access to the informer client, or turn the gate off.
  - Diagnostics: the existing cache sync log messages.
  - Testing: not covered by an automated test.

###### What steps should be taken if SLOs are not being met to determine the problem?

1. Compare `horizontal_pod_autoscaler_controller_metric_computation_duration_seconds` by `metric_type` before and after enabling the gate.
2. If it rose, remove `spec.topology` from the HPAs with the most pods, or turn the gate off.
   Report the pod and domain counts of those HPAs in an issue.
3. For a scaling decision that looks wrong, compute the per-domain average from `kubectl top pods` and the pod or node labels, and compare it with `status.currentMetrics`.

## Implementation History

- 2026-06-02: Feature request [#139434][] opened.
- 2026-12-14: Scope narrowed to per-domain scale-out in [#139434][]. First draft of this KEP.
- 2026-12: Prototype implementation validated on 4-zone kind clusters with one and two worker nodes per zone.
- 2026-12: The question to SIG Autoscaling on [#139434][] about this design is pending.

## Drawbacks

- Cool domains get extra pods whenever one domain is hot. That costs capacity.
- `status.currentMetrics` means something different for HPAs with the field. It shows the hottest domain, not the average.
- Without scale-down pacing, the feature can flap under in-zone routing, because scale-in does not respect domains.
- The outcome depends on scheduler placement and on routing, so users have to understand three features together to predict the replica count.
- kube-controller-manager needs the node cache whenever the gate is on.

## Alternatives

Before choosing this design, we built four implementations of the controller change.
We checked each against the same hand-worked cases and ran them on the multi-zone test cluster.
This section records why the others lost.

### API shape

- A `topology` field on each metric, as first sketched in [#139434][].
  The domain comes from how the workload's traffic is routed, which applies to every per-pod metric of the workload.
  With a per-metric field, one HPA could evaluate CPU per zone and requests per second averaged, which makes the winning proposal hard to explain.
  The field would also need validation that rejects it on Object and External metrics.
  A per-metric override can still be added later without breaking the spec-level field, if a use case appears.
- A field inside `behavior`, such as `scalingPolicy.topologyKey` from [#139434][].
  `behavior` controls how fast the replica count changes, not how the metric is computed.
- A key without an `aggregation` field.
  A later aggregation mode would then need a new field.
  With `aggregation` defaulted to `Max`, users can omit it today.

### How per-domain values combine

- Sum of per-domain proposals, where each domain is sized alone and the results are added.
  Cold domains shrink while the hot one grows, which can net a scale-down while a zone is hot.
  For example, zone a has 2 pods at a ratio of 1.5 and zone b has 6 pods at 0.3.
  Zone a needs 3 pods and zone b needs 2, a total of 5 against a current 8.
  The sum also assumes that the HPA controls where pods land, which it does not.
- Add only the hot domain's deficit.
  With even spreading across k domains, only 1 of every k new pods lands in the hot domain, so the HPA under-provisions for k rounds.
- Size every domain like the hot one, as the number of domains times `ceil(hotRatio * hotPods)`.
  This assumes an even spread that the HPA cannot see.
  With 3 zones and 9 pods, a thin hot zone with 1 pod at a ratio of 1.9 gives 3 times 2, which is 6.
  That is a scale-down caused by a hot zone.
- An average of the per-domain ratios, or an average weighted by pod count.
  Both hide the hot domain again.
- The full calculation, run once per domain, with the largest replica count kept.
  One domain with no usable metrics fails the whole metric, and rounding happens twice.
- A separate per-domain evaluator, with the existing code used unchanged when there are fewer than 2 domains.
  It gave the right answer on every hand-worked case.
  It lost because it keeps a second copy of the fill and direction rules, which must be kept in sync with the existing code by hand.
  The chosen design calls the existing rules in place, so a future change to them applies per domain automatically.
  This design also applied the direction guard on every path.
  We did not adopt that guard.
  The case it catches exists in the HPA today, and fixing it means changing lines that the unset path shares (see [open question 5](#open-questions)).

### Pods without a domain

- Every pod without a domain in its own empty domain, including pods without a node.
  Pending pods formed a domain at 0% usage that never tempered the hot zone.
  On the test cluster the desired count went from 8 to 40 in 30 seconds while nodes were provisioned (see [Risks and Mitigations](#runaway-scale-out-while-new-pods-wait-for-nodes)).
  This design also scaled in while a zone had no metrics.
- Every pod without a named domain shared into every domain, including scheduled pods on nodes without the label.
  Those pods diluted a hot zone.
  In one hand-worked case, zone a at 1.79 times its target held at 6 replicas, because 2 pods at 60m on an unlabeled node joined its set.
  On the test cluster, this candidate scaled in from 11 to 9 replicas while the hot zone ran at 83%.
  With the chosen rule, the HPA scaled from 8 to 13 and then 15 with one node per zone, and from 8 to 13 with two nodes per zone.
- Drop pods without a domain.
  A key that matches nothing would leave no samples, and the HPA would stop.
  Their real load would also be hidden.
- Fail the calculation when a pod has no domain.
  Any unscheduled pod would stop scaling.

### Reported status and controller wiring

- Report the average in `status.currentMetrics`.
  `kubectl get hpa` would show a value below target while the HPA scales out.
- Always register the node informer.
  It adds a node watch and a cache sync wait for clusters that never turn the gate on.
- Pass the whole `topology` struct to the replica calculator.
  The calculator needs only the key while `Max` is the only aggregation.

### Solutions outside the HPA

- One Deployment and one HPA per zone, the workaround today.
  See [Motivation](#motivation).
- An External metric that computes the hottest zone's value through a metrics adapter.
  Every team has to build and run that aggregation.
  External metrics also skip the HPA's unready and missing pod rules, which are what make rollouts and blind zones safe.
- Proportional zone-aware routing instead of in-zone routing.
  It keeps load even, so the averaging HPA works.
  It sends traffic across zones whenever endpoints are unbalanced, which in-zone routing exists to avoid.
  The two features compose.
  With proportional routing, `spec.topology` added no pods on the test cluster.
- Balance scale-in from the HPA.
  The HPA sets only the replica count, and the target's controller chooses the victims.
  That work belongs with [#124149][].

## Infrastructure Needed (Optional)

None.
The e2e test runs in the existing SIG Autoscaling job for alpha and beta HPA features.
