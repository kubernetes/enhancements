# KEP-6507: EvictionRequest support in kubectl drain

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories (Optional)](#user-stories-optional)
    - [Story 1](#story-1)
    - [Story 2](#story-2)
    - [Story 3](#story-3)
    - [Story 4](#story-4)
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
    - [Grace period](#grace-period)
    - [PodGroup pods](#podgroup-pods)
    - [No automatic fallback](#no-automatic-fallback)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Command line](#command-line)
  - [Library](#library)
  - [EvictionRequest objects](#evictionrequest-objects)
    - [Naming and labels](#naming-and-labels)
  - [Waiting for completion](#waiting-for-completion)
  - [Timeout, interrupt and cleanup](#timeout-interrupt-and-cleanup)
  - [Output](#output)
  - [RBAC](#rbac)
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
  - [Use EvictionRequests automatically when the API is served](#use-evictionrequests-automatically-when-the-api-is-served)
  - [Fall back to the eviction endpoint when the API is not served](#fall-back-to-the-eviction-endpoint-when-the-api-is-not-served)
  - [Environment variable instead of a flag](#environment-variable-instead-of-a-flag)
  - [A value on an existing or new enum flag](#a-value-on-an-existing-or-new-enum-flag)
  - [Leave EvictionRequests in place when drain exits](#leave-evictionrequests-in-place-when-drain-exits)
  - [Generated names for EvictionRequests](#generated-names-for-evictionrequests)
  - [Do nothing in kubectl and wait for a declarative node maintenance API](#do-nothing-in-kubectl-and-wait-for-a-declarative-node-maintenance-api)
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

`kubectl drain` removes pods from a node by calling the API-initiated eviction endpoint
(`pods/eviction`) for every pod and retrying in a loop until the eviction is admitted.

[KEP-4563](/keps/sig-node/4563-eviction-request-api/README.md) introduced the declarative
EvictionRequest and Eviction APIs (`lifecycle.k8s.io/v1alpha1`). A requester creates an
EvictionRequest for a pod, the eviction request controller coordinates the pod's eviction
responders, and falls back to API-initiated eviction when no responder terminates the pod.

This KEP adds an opt-in mode to `kubectl drain` and to the `k8s.io/kubectl/pkg/drain` library in
which drain acts as an eviction requester: it creates one EvictionRequest per pod and observes the
status of those requests, instead of calling the eviction endpoint itself. The mode is selected
with a new `--use-eviction-request` flag and a corresponding field on `drain.Helper`. The default
behavior of drain does not change.

## Motivation

KEP-4563 lists `kubectl drain` as one of the main users of API-initiated eviction, and node drain
as the main scenario the EvictionRequest API wants to improve. The API is only useful when
requesters use it. Until a declarative node maintenance API exists, `kubectl drain` and the
controllers that vendor `k8s.io/kubectl/pkg/drain` are how most nodes are drained in practice.

Draining through the eviction endpoint has the problems described in the
[motivation of KEP-4563](/keps/sig-node/4563-eviction-request-api/README.md#motivation). The ones
that are specific to drain are:

- Workloads cannot take part in their own eviction. A single replica application either blocks
  the drain with a PodDisruptionBudget or is disrupted by it. With EvictionRequests the pod's
  eviction responders can, for example, surge a replacement or migrate state before the pod is
  terminated.
- Drain retries blocked evictions in a client side loop, every 5 seconds per pod. All the state of
  the drain lives in the kubectl process. Nothing in the cluster shows that a pod is wanted off its
  node, by whom, or why it has not left yet.
- Other requesters (descheduler, autoscaler) cannot see that a drain has already requested the
  eviction of a pod, and cannot coordinate with it.

KEP-4563 left kubectl out of scope and deferred the decision
([Adoption](/keps/sig-node/4563-eviction-request-api/README.md#adoption)) because drain might be
superseded by a declarative maintenance API. That API is not available yet, and
[kubernetes/enhancements#6507](https://github.com/kubernetes/enhancements/issues/6507) asks for
drain support now. An opt-in mode gives the EvictionRequest API a real requester in core, lets
workload authors test their responders with a tool they already use, and gives feedback on the
requester side of the API before it graduates.

### Goals

- Add an opt-in `--use-eviction-request` flag to `kubectl drain` that makes drain create
  EvictionRequests and wait on their status instead of calling the eviction endpoint.
- Expose the same behavior to library consumers through an opt-in field on `drain.Helper`.
- Keep the pod selection of drain (filters, `--force`, `--ignore-daemonsets`,
  `--delete-emptydir-data`, `--pod-selector`) unchanged in the new mode.
- Clean up after drain: remove the EvictionRequests it created when the pods are gone, and
  withdraw them when the drain is interrupted or times out.
- Do not change the behavior, API surface or RBAC requirements of drain when the option is not
  set.

### Non-Goals

- Making EvictionRequests the default for `kubectl drain`, or deprecating the use of the eviction
  endpoint.
- Falling back automatically from EvictionRequests to the eviction endpoint or to pod deletion.
- Supporting `--grace-period` in the new mode. EvictionRequest has no field to override the pod's
  termination grace period. This is a known limitation, see
  [Grace period](#grace-period).
- Draining pods that belong to a PodGroup (`.spec.schedulingGroup`) in the new mode. The eviction
  request controller rejects such requests in the alpha version of the API. This is a known
  limitation, see [PodGroup pods](#podgroup-pods).
- Evicting DaemonSet pods or mirror pods. They stay excluded by the existing drain filters.
- Implementing eviction responders, or changing the EvictionRequest and Eviction APIs.
- Adding a declarative node maintenance or node drain API.
- Changing `kubectl cordon` and `kubectl uncordon`.

## Proposal

When the user passes `--use-eviction-request`, `kubectl drain` works as follows:

1. Validate the flags. The flag cannot be combined with `--disable-eviction` or `--grace-period`.
2. Check through discovery that the cluster serves `evictionrequests` in
   `lifecycle.k8s.io/v1alpha1`. If it does not, fail before the node is cordoned.
3. Cordon the node (unchanged).
4. Select the pods to remove with the existing filters (unchanged).
5. Create one EvictionRequest for each selected pod, in the pod's namespace, with
   `.spec.intent: Eviction` and drain as the requester.
6. Watch the EvictionRequests. A pod is done when its request has the `TargetEvicted` condition
   set to `True`. A pod has failed when its request has the `Failed` condition set to `True`.
7. Delete the EvictionRequest of every pod that is done or has failed.
8. On `--timeout` or on an interrupt (Ctrl-C), set `.spec.intent: Withdrawn` on the remaining
   EvictionRequests, wait briefly for the eviction request controller to observe the withdrawal,
   delete them, and exit with an error. See [Timeout, interrupt and cleanup](#timeout-interrupt-and-cleanup).

```mermaid
sequenceDiagram
    actor Admin
    participant K as kubectl drain
    participant A as kube-apiserver
    participant C as eviction request controller
    participant R as eviction responders
    Admin->>K: drain node-1 --use-eviction-request
    K->>A: discovery (evictionrequests served?)
    K->>A: cordon node
    K->>A: list pods on node, apply drain filters
    loop each selected pod
        K->>A: create EvictionRequest (intent Eviction)
    end
    K->>A: watch EvictionRequests of this node
    C->>A: create one Eviction per pod, activate responders by priority
    R->>A: terminate pod (imperative evictor calls the eviction API last)
    C->>A: set TargetEvicted or Failed on the EvictionRequest
    A-->>K: watch event
    K->>A: delete EvictionRequest
    K-->>Admin: node drained, or error listing failed pods
```

The same behavior is available to library consumers by setting `Helper.UseEvictionRequest`.

### User Stories (Optional)

#### Story 1

As a cluster administrator, I drain nodes that run single replica applications whose controller
implements an eviction responder (for example, it starts a replacement pod on another node first).
I run `kubectl drain --use-eviction-request <node>` so that these applications move without
downtime and without a PodDisruptionBudget that blocks my drain.

#### Story 2

As a cluster administrator, I want to see what a running drain is waiting for. While the drain
runs, I can list the EvictionRequests it created and the Evictions behind them, and see which
responder is active for each pod and when it last reported progress.

#### Story 3

As the author of a node lifecycle controller that vendors `k8s.io/kubectl/pkg/drain`, I want to
opt my controller into EvictionRequests by setting a field on `drain.Helper` and my own requester
name, without reimplementing the drain logic.

#### Story 4

As an application owner who is writing an eviction responder, I want to trigger a real node drain
against my test cluster with standard tooling to check that my responder is called.

### Notes/Constraints/Caveats (Optional)

#### Grace period

`--grace-period` sets `DeleteOptions.gracePeriodSeconds` on the eviction or delete call that
kubectl makes. In the new mode kubectl does not make that call. The pod is terminated by a
responder, or by the imperative eviction responder, which uses the pod's own
`terminationGracePeriodSeconds`. EvictionRequest has no field to carry a grace period override.

Silently ignoring the flag would be surprising, in particular for `--grace-period=0`. Therefore
`--use-eviction-request` together with an explicitly set `--grace-period` is rejected with an
error. In the library, `UseEvictionRequest` requires `GracePeriodSeconds` to be negative, which is
the existing way to say "use the pod's grace period".

If a later version of the EvictionRequest API can express a grace period or an eviction type, this
restriction can be lifted.

#### PodGroup pods

In the alpha version of the EvictionRequest API, the eviction request controller rejects requests
that target a pod with `.spec.schedulingGroup`, by setting the `Failed` condition with reason
`EvictionInvalid`. See
[Validation](/keps/sig-node/4563-eviction-request-api/README.md#validation) and
[Workload API Support](/keps/sig-node/4563-eviction-request-api/README.md#workload-api-support)
in KEP-4563.

Drain does not add special handling for these pods. It creates the request, observes the `Failed`
condition, and reports the pod as failed with the message of the condition. The drain of that node
ends with an error and the pod stays on the node. An administrator who has to drain such a node
uses drain without `--use-eviction-request`, or excludes the pods with `--pod-selector`.

#### No automatic fallback

Drain never falls back from EvictionRequests to the eviction endpoint or to deletion, neither when
the API is not served nor when a single request fails. The user asked for a specific eviction
mechanism, and the two mechanisms give workloads different guarantees. The fallback to
API-initiated eviction that users expect already exists, on the server side, in the imperative
eviction responder.

### Risks and Mitigations

**Leaked EvictionRequests.** If kubectl is killed, or loses its connection before cleaning up, its
EvictionRequests stay in the cluster with the `Eviction` intent. The pods keep being evicted
although nobody waits for them, and on an uncordoned node replacement pods are not affected, but
the objects remain. Mitigations:

- EvictionRequests created by drain have a deterministic name and a label, so a later drain of the
  same node adopts and cleans them up, and an administrator can find and delete them with a label
  selector. See [Naming and labels](#naming-and-labels).
- Withdrawing and deleting on interrupt and timeout is done with a context that is independent of
  the canceled drain context. Requests that drain could withdraw but not delete no longer cause
  evictions.
- KEP-4563 considers garbage collection of EvictionRequests for a later stage.

**Less feedback on blocked evictions.** In the default mode drain prints the error of each failed
eviction call, for example a PodDisruptionBudget violation. In the new mode that error is seen by
the imperative eviction responder and recorded in the Eviction status, not returned to kubectl. In
alpha, drain prints which pods it is still waiting for, and the documentation explains how to
inspect the Evictions. Printing the active responder and its message is
left for a later release.

**Alpha API dependency.** `lifecycle.k8s.io/v1alpha1` can change incompatibly or be removed. The
flag is marked as alpha in its help text and can change or be removed with it. kubectl checks
discovery for the exact group version it was built for, and fails with a clear message otherwise.

**Privilege.** Permissions on `evictionrequests` in a namespace allow evicting the pods of that
namespace. This was reviewed in KEP-4563
([Risks and Mitigations](/keps/sig-node/4563-eviction-request-api/README.md#risks-and-mitigations)).
Drain does not need more than that, and an identity that can drain nodes today can already evict
those pods.

**Library consumers get new behavior by accident.** The zero value of the new `Helper` field keeps
the current behavior, so vendoring a new version of the library changes nothing.

## Design Details

### Command line

A new flag is added to `kubectl drain`:

```
--use-eviction-request=false:
    Alpha. Request the eviction of pods by creating EvictionRequests
    (lifecycle.k8s.io/v1alpha1) and wait for them to complete, instead of calling the
    eviction API directly. Requires the EvictionRequestAPI feature to be enabled in the
    cluster. Cannot be used with --disable-eviction or --grace-period.
```

Validation, done before the node is cordoned:

| Combination | Result |
| --- | --- |
| `--use-eviction-request --disable-eviction` | error |
| `--use-eviction-request --grace-period=N` (flag explicitly set, any value) | error |
| `--use-eviction-request` and `evictionrequests` not served in `lifecycle.k8s.io/v1alpha1` | error |
| `--use-eviction-request --dry-run=client` | prints the pods, creates nothing |
| `--use-eviction-request --dry-run=server` | creates the EvictionRequests with `dryRun: All`, does not wait |

All other flags keep their meaning. `--timeout` bounds the time drain waits for the
EvictionRequests of a node. `--skip-wait-for-delete-timeout` keeps working because it is
implemented as a pod filter.

The flag is opt-in for every invocation. There is no environment variable and no feature gate in
kubectl. A default can be set through `kuberc` like for any other flag.

### Library

`drain.Helper` in `k8s.io/kubectl/pkg/drain` gets two new fields:

```go
type Helper struct {
	...

	// UseEvictionRequest makes the drainer request the eviction of pods by creating
	// EvictionRequests (lifecycle.k8s.io) and waiting for them to complete, instead of
	// calling the eviction subresource or deleting the pods.
	// It cannot be combined with DisableEviction and requires GracePeriodSeconds to be
	// negative.
	// This is an alpha feature and depends on an alpha API.
	UseEvictionRequest bool

	// EvictionRequester is the value used for .spec.requester of the EvictionRequests.
	// It must be a domain-prefixed key (such as "acme.io/node-drainer") that identifies the
	// component that drains the node. It is required when UseEvictionRequest is set.
	EvictionRequester string
}
```

- `DeleteOrEvictPods` dispatches to a new unexported `requestEvictionOfPods` when
  `UseEvictionRequest` is set. Its signature does not change. Invalid combinations
  (`DisableEviction`, non-negative `GracePeriodSeconds`, empty `EvictionRequester`, API not served)
  return an error before any object is created.
- A new exported function `CheckEvictionRequestSupport(clientset kubernetes.Interface)` mirrors
  `CheckEvictionSupport` and reports whether `evictionrequests` is served in the group version
  that the library supports. kubectl calls it before cordoning.
- `Helper.Client` stays a `kubernetes.Interface`. The typed client for `lifecycle.k8s.io` is
  already part of that interface.
- The existing callbacks are reused. `OnPodDeletionOrEvictionStarted` is called when the
  EvictionRequest of a pod has been created or adopted, and `OnPodDeletionOrEvictionFinished` when
  the pod is done or has failed, both with `usingEviction=true`. The deprecated
  `OnPodDeletedOrEvicted` is called on success as today.
- `EvictPod` and `DeletePod` do not change.

kubectl sets `EvictionRequester` to `kubectl.kubernetes.io/drain`.

### EvictionRequest objects

For a pod `web-0` with UID `9a2e...` in namespace `shop`, on a node with UID `51c7...`, drain
creates:

```yaml
apiVersion: lifecycle.k8s.io/v1alpha1
kind: EvictionRequest
metadata:
  namespace: shop
  name: drain-9a2e...            # drain-<pod UID>
  labels:
    kubectl.kubernetes.io/drain-node-uid: 51c7...
spec:
  target:
    pod:
      name: web-0
      uid: 9a2e...
  requester: kubectl.kubernetes.io/drain
  intent: Eviction
```

#### Naming and labels

The name is derived from the pod UID, so it is unique per pod instance and stable across drain
invocations. This makes creation idempotent: a second drain of the same node, for example after a
crash or by a second administrator, finds the request of the first one instead of creating a
duplicate.

When the create call returns `AlreadyExists`, drain reads the existing object and:

- adopts it, if its target, requester and `Eviction` intent match what drain would have created;
- deletes it and creates a new one, if it matches but its intent is `Withdrawn` (a previous drain
  was interrupted and could not finish its cleanup);
- reports an error for that pod otherwise (the name is used by a different requester).

The node UID label is used to watch all requests of one drain with a single label selector, and to
let administrators find leftovers:

```
kubectl get evictionrequests -A -l kubectl.kubernetes.io/drain-node-uid=<node UID>
```

The node UID is used because node names can be longer than a label value. The label is set by the
library for all consumers, independent of the requester name.

### Waiting for completion

After creating the requests of a node, drain opens one watch on `evictionrequests` across all
namespaces, selected by the node UID label, and tracks the conditions of each request:

| Observation | Result for the pod |
| --- | --- |
| `TargetEvicted` is `True` | done, EvictionRequest is deleted |
| `Failed` is `True` | failed with the reason and message of the condition, EvictionRequest is deleted |
| EvictionRequest was deleted by someone else | failed, "eviction request was deleted" |
| none of the above | pending |

Drain does not poll pods and does not look at Evictions to decide whether a pod is done. The
eviction request controller owns that decision and copies it to the EvictionRequest
([Condition synchronization](/keps/sig-node/4563-eviction-request-api/README.md#condition-synchronization)).

If the watch fails, it is re-established with a fresh list. Errors that are not retriable fail the
drain of the node.

Drain returns for a node when no request is pending. If any pod failed, the drain of that node
fails with an aggregated error, as in the default mode.

### Timeout, interrupt and cleanup

Drain deletes every EvictionRequest it created or adopted before it returns. The request of a
pod that is done or has failed is deleted right away.

When drain exits, the evictions it asked for stop, as they do in the default mode when the process
is stopped. An expired `--timeout` and an interrupt (SIGINT, SIGTERM) are therefore handled in the
same way:

1. Drain stops creating EvictionRequests.
2. Drain sets `.spec.intent` to `Withdrawn` on every pending request. All requests are patched in
   parallel and before any waiting, because this is the step that cancels the evictions.
3. Drain waits until the eviction request controller has observed the withdrawal of each request:
   its `.status.observedGeneration` equals its `.metadata.generation`, or `TargetEvicted` is
   `True` because the pod was terminated anyway. The wait is bounded to 10 seconds for all
   requests of the node together.
4. Drain deletes the requests, also those for which the wait ran out.
5. Drain prints which pods were evicted and for which pods the eviction was withdrawn, and exits
   with an error. The node stays cordoned, as in the default mode.

```mermaid
stateDiagram-v2
    [*] --> Pending: create EvictionRequest, intent Eviction
    Pending --> Evicted: TargetEvicted is True
    Pending --> Failed: Failed is True, or request deleted by someone else
    Pending --> Withdrawn: Ctrl-C or --timeout, set intent Withdrawn
    Withdrawn --> Evicted: TargetEvicted is True
    Withdrawn --> Canceled: controller observed the withdrawal, or 10s passed
    Evicted --> [*]: delete request, pod reported as evicted
    Failed --> [*]: delete request, pod reported as failed
    Canceled --> [*]: delete request, pod reported as withdrawn
    Withdrawn --> [*]: second interrupt, request is left behind
```

The wait in step 3 is what separates a cancellation from an abrupt deletion. The Eviction of a pod
is owned by its EvictionRequests. If drain deleted its request right after the patch, the
controller would most likely see only the deletion, and the Eviction would be garbage collected
under the active responder instead of being marked as canceled. KEP-4563 asks requesters to set
`Withdrawn` and delete later for this reason
([EvictionRequest and Eviction Completion and Deletion](/keps/sig-node/4563-eviction-request-api/README.md#evictionrequest-and-eviction-completion-and-deletion)).

Drain waits for `observedGeneration` and not for the `Failed` condition with reason
`CanceledDueToNoRequesters`. Withdrawing removes only the intent of this requester. If another
requester has its own EvictionRequest for the same pod, the eviction of that pod continues and it
is never canceled, so drain would wait for the full 10 seconds every time.

The cleanup uses its own context, so it still runs after the drain context has been canceled:

- A second interrupt during the cleanup makes drain exit at once. It prints the namespace and name
  of the EvictionRequests it leaves behind. Requests that were already patched are `Withdrawn` and
  no longer cause evictions. The next drain with the flag replaces them
  ([Naming and labels](#naming-and-labels)).
- If a patch or delete call fails, drain prints the affected EvictionRequests and continues with
  the others.
- Cancellation cannot undo what has already happened. Pods that are terminating keep terminating,
  and a responder that cannot stop, for example in the middle of a migration, may still terminate
  its pod. Drain reports such a pod as evicted if it sees `TargetEvicted` before it deletes the
  request.
- If kubectl is killed (SIGKILL) or loses its connection to the API server, no cleanup happens.
  The requests keep the `Eviction` intent and the pods keep being evicted. See
  [Risks and Mitigations](#risks-and-mitigations).

Leaving the requests in place on `--timeout`, so that the eviction continues in the background, is
discussed in [Alternatives](#leave-evictionrequests-in-place-when-drain-exits).

### Output

```
$ kubectl drain node-1 --use-eviction-request --ignore-daemonsets
node/node-1 cordoned
requesting eviction of pod shop/web-0
requesting eviction of pod shop/cache-7c9d
pod/cache-7c9d evicted
waiting for eviction of 1 pod(s): shop/web-0
pod/web-0 evicted
node/node-1 drained
```

- One line per pod when its request is created, and one when it is done, like today.
- While pods are pending, drain prints the pending pods at a fixed interval.
- On failure: `error when requesting eviction of pod "web-0": <reason>: <message>`.

### RBAC

In addition to what drain needs today for nodes and pods, the new flag needs, in the namespaces of
the pods on the node:

| Resource | Verbs |
| --- | --- |
| `evictionrequests.lifecycle.k8s.io` | `create`, `get`, `patch`, `delete` |
| `evictionrequests.lifecycle.k8s.io` (cluster wide) | `list`, `watch` |

It no longer needs `create` on `pods/eviction` or `delete` on `pods`.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Prerequisite testing updates

None. The existing unit tests of `k8s.io/kubectl/pkg/drain` cover the default mode and guard
against regressions in it.

##### Unit tests

- `k8s.io/kubectl/pkg/drain`: `<date>` - `<coverage>` (to be filled in before `implementable`)
- `k8s.io/kubectl/pkg/cmd/drain`: `<date>` - `<coverage>` (to be filled in before `implementable`)

New cases, with a fake clientset:

- Validation of the `Helper` fields and of the flag combinations.
- Discovery: API served, not served, group served without the resource.
- Shape of the created EvictionRequests (name, namespace, label, target, requester, intent).
- `AlreadyExists`: adopt, recreate withdrawn, conflict with another requester.
- Completion: `TargetEvicted`, `Failed` (including `EvictionInvalid` for a PodGroup pod), request
  deleted by someone else, watch restart.
- Timeout and context cancellation: remaining requests are withdrawn first, then deleted once
  `observedGeneration` has caught up or the wait has run out; done ones are not touched again.
- A second interrupt during the cleanup leaves the withdrawn requests and reports them.
- Callbacks are invoked with the expected arguments.
- Client and server dry run.
- The default mode makes no calls to `lifecycle.k8s.io`.

##### Integration tests

- `test/integration`: drain a node through `drain.Helper` with `UseEvictionRequest` against a
  kube-apiserver and kube-controller-manager with `EvictionRequestAPI` enabled: pods without
  responders are evicted, a pod with a blocking PodDisruptionBudget keeps the drain pending until
  the timeout and its request is withdrawn and removed, a PodGroup pod fails the drain.
- `test/cmd/node-management.sh`: flag validation, and the error when the API is not served.

##### e2e tests

- `test/e2e/kubectl`: `kubectl drain --use-eviction-request` drains a node, and no
  EvictionRequests are left afterwards. The test is labeled with the `EvictionRequestAPI` feature
  gate and runs in the alpha jobs.

### Graduation Criteria

This KEP adds a flag and an option on `drain.Helper`. It has no feature gate of its own. The
maturity of the flag is the maturity of the EvictionRequest API it depends on, and the help text
of the flag states that level. This KEP does not graduate ahead of KEP-4563, i.e. the
`EvictionRequestAPI` feature.

#### Alpha

- The EvictionRequest API is alpha.
- `--use-eviction-request` and the `drain.Helper` fields are implemented as described, with
  tests and documentation. The behavior is opt-in.

#### Beta

- The EvictionRequest API is beta.
- kubectl uses the beta version of the API. The behavior stays opt-in.

#### GA

- The EvictionRequest API is GA.
- kubectl uses the GA version of the API.
- Graduation **could** mean that the behavior of the flag becomes the default for `kubectl drain`
  when the API is served. That is a change of default behavior and would be proposed as an
  update to this KEP.

### Upgrade / Downgrade Strategy

kubectl has no persisted state. Upgrading kubectl adds the flag, downgrading removes it. Scripts
that pass the flag fail with an "unknown flag" error on an older kubectl.

EvictionRequests left behind by a newer kubectl are plain API objects. They can be removed with
`kubectl delete` from any kubectl version that can talk to the resource.

### Version Skew Strategy

kubectl is supported within one minor version of the kube-apiserver. The flag depends on the
exact group version `lifecycle.k8s.io/v1alpha1`:

- Older control plane, or `EvictionRequestAPI` disabled: the resource is not served, drain fails
  in the discovery check before cordoning.
- Newer control plane that no longer serves `v1alpha1`: same result. When the API graduates,
  kubectl is updated to prefer the newest version it knows and that is served, like it does for
  `policy/v1` and `policy/v1beta1` evictions today.
- kube-apiserver serves the API but kube-controller-manager does not run the eviction request
  controller: the requests are accepted but never progress. Drain waits until `--timeout`,
  withdraws and deletes its requests, and fails. This is the skew that KEP-4563 documents as
  unsupported.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [ ] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name:
  - Components depending on the feature gate:
- [x] Other
  - Describe the mechanism: the `--use-eviction-request` flag of `kubectl drain`, or the
    `UseEvictionRequest` field of `drain.Helper` for library consumers. It is evaluated for each
    invocation. The cluster needs the `EvictionRequestAPI` feature gate of KEP-4563 enabled in
    kube-apiserver and kube-controller-manager.
  - Will enabling / disabling the feature require downtime of the control plane? No.
  - Will enabling / disabling the feature require downtime or reprovisioning of a node? No.

###### Does enabling the feature change any default behavior?

No. Without the flag, drain behaves as before and makes no calls to `lifecycle.k8s.io`.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes, by not passing the flag on the next invocation. A drain that is running with the flag can be
interrupted, which withdraws and removes its EvictionRequests.

###### What happens if we reenable the feature if it was previously rolled back?

A drain with the flag adopts EvictionRequests that an earlier, crashed drain of the same pods left
behind, and removes them when it finishes.

###### Are there any tests for feature enablement/disablement?

Unit tests cover both values of the option, and check that the default mode does not touch the
EvictionRequest API. There is no persisted kubectl state to convert.

### Rollout, Upgrade and Rollback Planning

###### How can a rollout or rollback fail? Can it impact already running workloads?

There is no rollout: the feature is used per invocation. Running workloads are affected only in
the way a drain affects them. If `EvictionRequestAPI` is disabled in the cluster while a drain
with the flag is running, the drain fails on its next API call or at `--timeout`; pods that were
not evicted yet stay on the cordoned node.

###### What specific metrics should inform a rollback?

`imperative_eviction_responder_controller_failed_evictions_total` (KEP-4563) rising during
drains, or drains that reach `--timeout` with the flag but not without it.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

Not applicable to kubectl. To be revisited for beta together with KEP-4563.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

No.

### Monitoring Requirements

###### How can an operator determine if the feature is in use by workloads?

EvictionRequests with `.spec.requester: kubectl.kubernetes.io/drain`, or with the
`kubectl.kubernetes.io/drain-node-uid` label, exist while a drain is running. API server audit
logs show the kubectl user agent creating `evictionrequests`.

###### How can someone using this feature know that it is working for their instance?

- [x] Other (treat as last resort)
  - Details: the output and exit code of `kubectl drain`, and the conditions of the
    EvictionRequests and the status of the Evictions while the drain is running.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

None for kubectl. The SLOs of the EvictionRequest API are covered by KEP-4563.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

- [x] Metrics
  - Metric name: `apiserver_request_total` and `apiserver_request_duration_seconds` for the
    `evictionrequests` resource.
  - Components exposing the metric: kube-apiserver

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

No. kubectl does not expose metrics.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

- EvictionRequest API (KEP-4563) served by kube-apiserver
  - Usage description: drain creates, watches and deletes EvictionRequests.
    - Impact of its outage on the feature: drain with the flag fails. Drain without the flag is
      not affected.
    - Impact of its degraded performance or high-error rates on the feature: drain is slower or
      fails at `--timeout`.
- eviction request controller and imperative eviction responder controller in
  kube-controller-manager
  - Usage description: they act on the EvictionRequests.
    - Impact of its outage on the feature: requests do not progress, drain fails at `--timeout`
      and withdraws its requests.
    - Impact of its degraded performance or high-error rates on the feature: drain is slower.

### Scalability

###### Will enabling / using this feature result in any new API calls?

Per drained node, with N pods to evict:

- N `create` and N `delete` calls on `evictionrequests`, plus up to N `patch` calls on timeout or
  interrupt.
- One `list` and one `watch` on `evictionrequests`, selected by label.
- One discovery request for `lifecycle.k8s.io/v1alpha1`.

These replace N or more `create` calls on `pods/eviction` (retried every 5 seconds while blocked)
and the `get` calls on each pod (every second until the pod is gone) of the default mode. For
blocked or slow evictions the number of calls made by kubectl goes down. The calls made by the
controllers on behalf of the requests are accounted for in KEP-4563.

###### Will enabling / using this feature result in introducing new API types?

No. It uses the types of KEP-4563.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

One EvictionRequest (and, created by the controller, one Eviction) per pod while the node is
being drained. They are removed when the drain ends.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

No.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

No.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

###### How does this feature react if the API server and/or etcd is unavailable?

Drain fails, like in the default mode. EvictionRequests that were already created stay in the
cluster, because the cleanup needs the API server. A later drain with the flag adopts and removes
them.

###### What are other known failure modes?

- EvictionRequests left behind by a killed kubectl
  - Detection: `kubectl get evictionrequests -A -l kubectl.kubernetes.io/drain-node-uid`
  - Mitigations: run the drain again with the flag, or delete the objects.
  - Diagnostics: the objects exist while no drain is running.
  - Testing: unit tests for adoption.
- Drain does not finish because a pod is not evicted
  - Detection: drain prints the pending pods and fails at `--timeout`.
  - Mitigations: inspect the Eviction of the pod for the active responder and its message; fix
    the blocking PodDisruptionBudget or responder; or drain without the flag.
  - Diagnostics: Eviction `.status.targetResponders` and `.status.responders`.
  - Testing: integration test with a blocking PodDisruptionBudget.
- Pod belongs to a PodGroup
  - Detection: drain reports `EvictionInvalid` for the pod.
  - Mitigations: drain without the flag, or exclude the pod with `--pod-selector`.
  - Diagnostics: the `Failed` condition message.
  - Testing: unit and integration tests.

###### What steps should be taken if SLOs are not being met to determine the problem?

Not applicable.

## Implementation History

- 2026-12-14: Initial KEP draft.

## Drawbacks

- `kubectl drain` gets a second eviction code path that has to be maintained while the
  EvictionRequest API is still alpha.
- The two modes differ in subtle ways (no grace period override, completion on terminal phase,
  different RBAC), which has to be documented and understood by users.
- The drain is still driven by a client process. If that process dies, the requests it created
  are not cleaned up by anything in the cluster.

## Alternatives

### Use EvictionRequests automatically when the API is served

Drain could detect the API and use it without a flag. This would change RBAC requirements and
drain semantics for existing users without them asking, on top of an alpha API. An explicit
opt-in is the safer start. Making it the default is a question for beta later when EvictionRequests
become GA.

### Fall back to the eviction endpoint when the API is not served

This would let one command line work against all clusters. It hides which mechanism was used,
and the mechanisms give workloads different guarantees. Scripts that need both can check for the
API first. Not proposed.

### Environment variable instead of a flag

kubectl has gated other alpha features with an environment variable (for example
`KUBECTL_KYAML`). Those features changed behavior that has no natural per-invocation switch.
Here the choice of eviction mechanism is a property of one drain, next to `--disable-eviction`,
and library consumers need a field on `drain.Helper` anyway. A flag that is documented as alpha
is simpler.

### A value on an existing or new enum flag

For example `--eviction-mode=evict|delete|request`, replacing `--disable-eviction`. This is
cleaner in the long run but changes an established flag. It can be reconsidered when the default
is discussed.

### Leave EvictionRequests in place when drain exits

Drain could create the requests and leave them for the controllers to finish, also on timeout
and interrupt. This moves drain towards a declarative model, but without a controller that owns
the requests nothing cleans them up or re-evaluates them, and stopping the process would no
longer stop the drain. That is the job of a node maintenance API, not of kubectl.

### Generated names for EvictionRequests

`generateName` avoids name conflicts by construction, but every drain invocation would create a
new set of objects, and leftovers of a crashed drain could only be found by label. Deterministic
names make creation idempotent.

### Do nothing in kubectl and wait for a declarative node maintenance API

This was the position of KEP-4563 at the time it was written. The EvictionRequest API would then
have no requester in core while it graduates, and users would have no simple way to exercise
responders.

## Infrastructure Needed (Optional)

None.
