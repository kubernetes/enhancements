# KEP-6560: Field Projection for LIST and WATCH

<!-- DRAFT. Tracking issue: https://github.com/kubernetes/enhancements/issues/6560. Reviewers and approvers are TBD. -->

<!-- toc -->
- [Summary](#summary)
- [Motivation](#motivation)
  - [What the API server already shares, and what it does not](#what-the-api-server-already-shares-and-what-it-does-not)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [Building blocks](#building-blocks)
  - [User Stories](#user-stories)
    - [Story 1: CNI node agent watching all Pods](#story-1-cni-node-agent-watching-all-pods)
    - [Story 2: Node agents watching all Nodes](#story-2-node-agents-watching-all-nodes)
    - [Story 3: Bounded cost for the cluster operator](#story-3-bounded-cost-for-the-cluster-operator)
    - [Story 4: A controller that reads all of a Node except its image list](#story-4-a-controller-that-reads-all-of-a-node-except-its-image-list)
  - [Notes and Constraints](#notes-and-constraints)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [FieldView API](#fieldview-api)
  - [Requesting a view](#requesting-a-view)
  - [View cache](#view-cache)
  - [When an event is sent](#when-an-event-is-sent)
  - [resourceVersion semantics](#resourceversion-semantics)
  - [Bookmarks and watch resumption](#bookmarks-and-watch-resumption)
  - [LIST, GET and write responses](#list-get-and-write-responses)
  - [Writes made from a view object](#writes-made-from-a-view-object)
  - [Watch cache disabled](#watch-cache-disabled)
  - [Limits](#limits)
  - [View lifecycle](#view-lifecycle)
  - [client-go](#client-go)
  - [Relationship to KEP-5958](#relationship-to-kep-5958)
  - [Test Plan](#test-plan)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
      - [Scalability tests](#scalability-tests)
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
  - [Scalability](#scalability)
  - [Troubleshooting](#troubleshooting)
- [Implementation History](#implementation-history)
- [Drawbacks](#drawbacks)
- [Alternatives](#alternatives)
- [Review items to resolve](#review-items-to-resolve)
- [Open Questions](#open-questions)
<!-- /toc -->

## Summary

Many node agents watch every object of a resource but read only a few of its
fields. The main examples are CNI node agents that watch all Pods and all
Nodes. Each agent receives every change to every object, including the many
changes to fields it never reads.

This KEP adds **FieldViews**. A FieldView is a named, cluster-scoped, admin-defined
list of fields to keep (or to drop) for one resource. A client asks for a view in its
`Accept` header. The API server keeps one **view cache** per active view,
fed from the existing watch cache. It does three things:

1. It trims each object once per event, not once per client.
2. It sends a watch event only when the trimmed object (or the selector
   attributes) changed. Changes to fields outside the view are not sent.
3. It serves LIST and watch-list from the trimmed store, which is much smaller.

The API server caps the number of views per resource (default 10). That bounds
the extra memory and the extra trimming work per event.

## Motivation

In a cluster where every node runs an agent that watches all Pods, each Pod
write fans out to every node. With N nodes and W Pod writes per second, the
API server sends N × W events per second. Each event carries the full Pod,
even when the agent reads five fields of it.

![Today, every node agent receives every Pod write in full](images/problem.png)

In one production cluster we measured (OVN-Kubernetes in interconnect mode,
about 600 nodes, about 22.7k Pods):

- Pods saw about 38 writes per second on a 24-hour average, and about 56 at peak.
  Every write went to about 600 watchers.
- A Pod gets about 20 writes in its lifetime: kubelet status, CNI annotations,
  scheduler binding, controllers and deletion. A node agent on another node acts
  on 2 or 3 of them: IPs, labels, node name, phase. **About 85–90% of the events
  delivered change nothing the agent reads.**
- Clusters whose node agents watch all Pods and Nodes this way send 526–685 MB/s
  from the API server load balancer. Clusters of similar size whose agents filter
  to their own node send 27–49 MB/s. The difference cost about 5.6 cores of
  API server and kernel CPU per cluster.

We built this idea outside the API server as a controller. It watches Pods once,
keeps only the fields the agents need, and writes them into sharded custom
objects that the agents watch instead. With 100 agents reading 20k Pods, it
showed:

| Per agent | Watch all Pods | Watch the trimmed copy |
|---|---|---|
| Events per second | 38 | 8 |
| Watch bandwidth | 0.72 MB/s | 0.146 MB/s |
| Initial LIST size | 83.5 MB | 4.7 MB |
| Time to sync | 30.9 s (two LISTs throttled with 429 by APF) | 0.6 s |
| Agent memory | 195 MB | 43 MB |
| API server CPU over baseline, all 100 agents | +0.63 cores | +0.15 cores |

The test used synthetic Pods padded to about 19 KB each, so absolute numbers
are high. The ratios are the point. The controller also costs etcd writes (about
8 per second) and a second copy of the data. Doing the same work in the API
server's watch cache removes both.

### What the API server already shares, and what it does not

The API server already encodes each watch event once per distinct format and
transform, and sends the same bytes to every watcher that asked for that
combination (KEP-1152). This proposal does not change that. It addresses the
costs that remain: events sent for changes to fields the client doesn't care
about, the size of each object sent, and the cost of LISTs.

Code references are to kubernetes/kubernetes at commit
[`471bc45`](https://github.com/kubernetes/kubernetes/tree/471bc4539b3d7d4d3d2e550e5048706be691615a),
under `staging/src/k8s.io/apiserver/pkg/`.

- **Serialization is already shared per event.** `dispatchEvent` wraps each
  event in a `cachingObject`
  ([`setCachingObjects`, `storage/cacher/cacher.go:1316`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/storage/cacher/cacher.go#L1316),
  called from
  [`prepareEventForDispatch`, `cacher.go:1411`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/storage/cacher/cacher.go#L1411))
  and hands the same wrapped object to every watcher. That object caches one
  serialization per `runtime.Identifier`
  ([`storage/cacher/caching_object.go:136-152`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/storage/cacher/caching_object.go#L136-L152)).
  Each watch connection's encoder looks up the whole framed `WatchEvent` by an
  identifier made of the format, the event type and any transform
  (`as=PartialObjectMetadata`, `as=Table`, `drop=`)
  ([`endpoints/handlers/response.go:182-188`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/response.go#L182-L188)
  and
  [`123-147`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/response.go#L123-L147)).
  The first watcher to need an identifier encodes; the others reuse the bytes.
  [KEP-1152](https://github.com/kubernetes/enhancements/tree/master/keps/sig-api-machinery/1152-less-object-serializations)
  added this.
- **Each distinct encoding costs a full deep copy.** On a cache miss,
  `CacheEncode` encodes `o.GetObject()`, and `GetObject` deep-copies the whole
  wrapped object
  ([`caching_object.go:144`, `162-166`](https://github.com/kubernetes/kubernetes/blob/471bc4539b3d7d4d3d2e550e5048706be691615a/staging/src/k8s.io/apiserver/pkg/storage/cacher/caching_object.go#L162-L166);
  the copy guards against encoders that modify the object, kubernetes/kubernetes#82497). So every
  extra format or transform in use costs, per event, one deep copy of the full
  object, the transform, and one encode. The cost is constant in the number
  of watchers, but it grows with the number of distinct transforms in use.
- **KEP-5958 uses the same path.**
  [KEP-5958](https://github.com/kubernetes/enhancements/tree/master/keps/sig-api-machinery/5958-client-opt-out-managedfields)
  (`drop=metadata.managedFields`, alpha in v1.38,
  [kubernetes/kubernetes#139561](https://github.com/kubernetes/kubernetes/pull/139561))
  adds `drop` to the identifier. With both full and dropping watchers, each
  event is deep-copied and encoded twice, about 31–37 KiB more per Pod write
  in its benchmark. Its Beta criteria include reducing that extra deep copy.
- **What per-event sharing cannot do:**
  1. **Skip events.** Every write changes `resourceVersion`, so every write is
     an event for every matching watcher, with or without `drop=`. Only a cache
     that remembers the last trimmed object per key can tell that nothing
     the client reads has changed.
  2. **Shrink the object beyond managedFields.** A node agent needs about 1 KB of
     a 12 KB Pod. `drop=` removes managedFields only, 34–50% of the bytes
     depending on the format in the #139561 benchmark.
  3. **Make LIST and replays cheaper.** The `cachingObject` serializations are
     dropped after dispatch (comment at `cacher.go:1412-1418`). Each LIST
     encodes every object again, so N agents re-listing after a restart cost N
     full encodings of every Pod. Watch-list initial events and history
     replays are not `cachingObject`s either, so each watcher encodes them
     itself.

Per-watcher costs remain even when serialization is shared: writing the bytes,
TLS, HTTP/2 framing, the load balancer, and the client's decoding. These grow
with N × events × bytes. This KEP reduces all three of those factors except N.

### Goals

- Let a client receive only the fields it needs from LIST and WATCH of a
  built-in or custom resource, chosen from a server-side list of named views.
- Do the trimming once per event per view, independent of the number of
  clients.
- Send a watch event to a view's watchers only when the trimmed object or
  the attributes used by selectors changed.
- Serve LIST and watch-list for a view from a store of trimmed objects.
- Bound the API server's extra memory and CPU with a cap on views per resource.
- Keep typed clients working. A trimmed object is the same kind with fewer
  fields set.

### Non-Goals

- Arbitrary per-request field selection. Views are named and admin-defined so
  that the number of caches stays bounded.
- Computed or reshaped output, such as CEL expressions that build new fields.
  That may come later. See [Alternatives](#alternatives).
- Writes through a view. Trimmed objects are read-only.
- Changing how selectors work. Label and field selectors still apply to the
  full object.

## Proposal

### Building blocks

![With FieldViews, one trimmed view cache shared by every agent](images/solution.png)

| Object | Who creates it | What it is |
|---|---|---|
| `FieldView` (new, cluster-scoped) | Cluster admin or the agent's installer | A resource plus the list of fields to keep, or the list of fields to drop |
| View cache (in memory, per API server) | The API server, for each Ready FieldView | Trimmed objects, the selector attributes of each full object, and an event history |
| `Accept: …;view=<name>` | The client | Asks for a LIST or WATCH through the view |

A FieldView for an OVN-Kubernetes-style node agent that watches all Pods:

```yaml
apiVersion: views.apiserver.k8s.io/v1alpha1
kind: FieldView
metadata:
  name: ovn-pod-network
spec:
  resource:
    group: ""          # core
    resource: pods
  # Fields kept in addition to the identity fields (see below).
  # Everything else is dropped, including managedFields.
  fields:
  - .metadata.labels
  - .metadata.annotations['k8s.ovn.org/pod-networks']
  - .metadata.annotations['k8s.v1.cni.cncf.io/network-status']
  - .spec.nodeName
  - .spec.hostNetwork
  - .status.phase
  - .status.podIPs
  - .status.hostIP
status:
  conditions:
  - type: Ready
    status: "True"
    reason: CacheSynced
  observedGeneration: 1
```

The agent's request, falling back to the full object if the server does not
offer the view:

```
GET /api/v1/pods?watch=1&allowWatchBookmarks=true&resourceVersion=0
Accept: application/vnd.kubernetes.protobuf;view=ovn-pod-network, application/vnd.kubernetes.protobuf
```

The response's `Content-Type` carries `;view=ovn-pod-network` when the view
was applied. A Pod as the agent receives it:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: web-7d9c
  namespace: shop
  uid: 2f1c…
  resourceVersion: "48213"   # RV of the last change to this view of the Pod
  labels: {app: web}
  annotations:
    k8s.ovn.org/pod-networks: '{"default":{"ip_addresses":["10.244.3.17/24"],…}}'
spec:
  nodeName: node-17
status:
  phase: Running
  podIPs: [{ip: 10.244.3.17}]
  hostIP: 192.168.10.21
```

### User Stories

#### Story 1: CNI node agent watching all Pods

An OVN-Kubernetes node agent in interconnect mode watches every Pod to build
NetworkPolicy address sets. It reads labels, two annotations, node name, phase
and IPs. With the `ovn-pod-network` view:

- each agent receives events only when one of those fields changes, about 2 or 3
  per Pod lifetime instead of about 20;
- each event and the initial LIST are about 10× smaller;
- the agent drops its client-side trim function.

The same applies to other CNIs and network-policy agents that keep a cluster-wide
Pod map: Cilium, Antrea and Calico.

#### Story 2: Node agents watching all Nodes

Every CNI agent also watches all Nodes. Most read the addresses, `podCIDRs`, a
few labels and their own annotations. Node objects carry large label sets
written by device plugins and feature discovery, and get frequent status and
annotation updates. One view per agent family removes most of those bytes and
events.

#### Story 3: Bounded cost for the cluster operator

An operator lets the network agent and the service-mesh agent each install one
view. A third-party chart that tries to add an eleventh view for Pods gets
`Ready=False, reason=LimitExceeded`. Its clients fall back to full objects, and
API server memory stays bounded.

#### Story 4: A controller that reads all of a Node except its image list

Each Node reports the container images present on it in `status.images`, up to
50 entries by default (`--node-status-max-images`), each with its names and
size. In a large cluster this list is a big share of every Node object. A
controller manager that keeps a shared Node informer for controllers that read
conditions, taints, addresses, labels and capacity, but never the image list,
still receives, decodes and caches every image list on every Node, and every
change to it.

Clients that already need almost every field are better served by naming the
fields to drop than the fields to keep. The admin, or the component's own
installation, creates:

```yaml
apiVersion: views.apiserver.k8s.io/v1alpha1
kind: FieldView
metadata:
  name: node-without-images
spec:
  resource:
    group: ""          # core
    resource: nodes
  excludeFields:
  - .status.images
```

and the controller manager's Node informer requests `view=node-without-images`.
With the view:

- the informer cache, the initial LIST and every Node event are smaller by the
  size of the image list;
- the API server no longer sends an event when only the image list changed
  (the kubelet's periodic status report also updates condition heartbeat
  times, so those reports are still delivered);
- a field added to Node in a later release is kept automatically, because the
  view names only what it drops.

Clearing `status.images` in an informer transform on the client saves the same
client memory, but not the bytes sent or the events. Both carry the same
write hazard: a full `UpdateStatus` of an object from that cache
silently erases the image list on the server. With or without a view, the
controller has to patch only the status fields it owns (see
[Writes made from a view object](#writes-made-from-a-view-object)).

### Notes and Constraints

- A view is a pure subset of the object. The API server never adds or computes
  fields.
- Identity fields are always kept: `apiVersion`, `kind`, `metadata.name`,
  `metadata.namespace`, `metadata.uid`, `metadata.resourceVersion`,
  `metadata.deletionTimestamp`. Without them a client cannot key, order or
  notice deletion. They cannot be listed in `excludeFields`.
- A view object must not be written back whole. How the server enforces this
  is open; see
  [Writes made from a view object](#writes-made-from-a-view-object).
- Selectors are evaluated on the full object. The view cache stores each
  object's selector attributes (labels and the resource's selectable fields),
  so a watcher with `fieldSelector=spec.nodeName=node-17` works the same with
  or without a view.

### Risks and Mitigations

| Risk | Mitigation |
|---|---|
| Many views multiply memory and per-event CPU | Cap per resource (default 10, flag). Trimmed objects are small. Metrics per view. |
| A client writes a trimmed object back and wipes the fields the view hid | Clients patch or apply only the fields they own. A full update after a skipped event fails its `resourceVersion` precondition. Server-side enforcement is open (review item 9); see [Writes made from a view object](#writes-made-from-a-view-object). |
| A client expects an event for every write | Only clients that ask for a view get skipping, and the view's documentation says so. Clients that need every write keep using the full watch. |
| A view leaks data | A view only removes fields. The requester still needs `list`/`watch` RBAC on the resource. Creating a FieldView needs RBAC on `fieldviews`. |
| A bug in the view path breaks all watches of the resource | The view cache is a separate consumer of the base cacher, like a watcher. A failed trim marks the view NotReady and closes its watchers; base watchers are not affected. |

## Design Details

### FieldView API

```go
// FieldView names a set of fields of one resource that clients can request
// in LIST and WATCH. Cluster-scoped.
type FieldView struct {
    metav1.TypeMeta
    metav1.ObjectMeta
    Spec   FieldViewSpec
    Status FieldViewStatus
}

// Exactly one of Fields and ExcludeFields is set. The whole spec is
// immutable: to change a view, create one with a new name.
// +union
type FieldViewSpec struct {
    // Resource the view applies to.
    Resource GroupResource
    // Fields to keep, as paths. Every other field is dropped. Identity
    // fields are always kept.
    // +listType=set, maxItems=64
    Fields []string
    // Fields to drop, as paths. Every other field is kept, including
    // fields added to the resource in later releases. Identity fields
    // cannot be dropped.
    // +listType=set, maxItems=64
    ExcludeFields []string
}

type FieldViewStatus struct {
    ObservedGeneration int64
    // Ready, plus LimitExceeded, InvalidPath, UnknownResource reasons.
    Conditions []metav1.Condition
}
```

A keep list suits clients that read a few fields of a large object, such as
the node agents in Stories 1 and 2. An exclude list suits clients that read
almost everything except one or two large or noisy fields, such as Story 4.
Both compile to the same `fieldpath.Set` form and use the same trim, compare and
skip logic. The union leaves room for other selection forms later (see review
item 7).

Path syntax follows the `fieldPath` syntax already used by CRD validation rules:
`.spec.nodeName`, `.metadata.annotations['k8s.ovn.org/pod-networks']`, and
`.status.containerStatuses[*].ready` for a field inside every list item.
Paths are compiled against the resource's schema (OpenAPI for built-ins, the
structural schema for CRDs) into a `fieldpath.Set` from
`sigs.k8s.io/structured-merge-diff`. Paths that do not exist in the schema make
the view `Ready=False, reason=InvalidPath`.

Each API server reconciles FieldViews independently, like it does for
FlowSchemas. The whole `spec` is immutable. Changing the fields of a view
would change the shape of objects that clients already hold, which forces
every client to re-list at once (see [View lifecycle](#view-lifecycle)).

### Requesting a view

- A new `Accept` parameter, `view=<name>`, sits next to `as=` and `drop=`.
- The server answers with a view only if the view exists, is Ready on this API
  server, and is for the requested resource. Otherwise that `Accept` clause is
  not acceptable and negotiation moves to the next clause. If no clause is
  acceptable, the server returns 406, as for any unsupported media type.
- `view=` cannot be combined with `as=Table` or `as=PartialObjectMetadata` in
  alpha. It works with JSON, Protobuf and CBOR.
- `view=` with `pretty` returns 406, the same rule KEP-5958 uses for `drop=`
  with `pretty`.
- `view=` with `drop=` is not acceptable: a view already drops
  `managedFields`, and a client that wants more dropped asks for a different
  view.

### View cache

For each Ready view, the resource's `Cacher` holds a view cache:

- **Store:** key → {trimmed object, selector attributes, last-sent RV}.
- **History:** a ring buffer of view events, the same structure as
  `watchCache`'s, sized by the same rules.
- **Watchers:** registered on the view cache, not the base cacher. They get the
  same non-blocking dispatch and timeout budget as base watchers.

The view cache is fed from the base `Cacher` in `processEvent`, before
dispatch, so it sees events in the same order and at the same RVs as base
watchers. It never reads etcd. When it starts, it builds its store from the
base watch cache's current snapshot.

Trimming uses the compiled `fieldpath.Set`. Built-in types use a generated
fast path that copies only the kept fields from the typed Go object. The
generic path converts to a `typed.TypedValue` and calls `ExtractItems`
(`structured-merge-diff/v6/typed/typed.go:205`). The trimmed object is stored
already wrapped in a `cachingObject`, and its serializations are kept as long
as the object is unchanged. The same bytes then serve every watcher and every
LIST until the object changes.

### When an event is sent

For each base event on key K at revision R:

| Base event | Condition | View event |
|---|---|---|
| ADDED | always | ADDED at R |
| MODIFIED | trimmed object changed | MODIFIED at R |
| MODIFIED | trimmed object same, selector attributes changed | MODIFIED at R (per-watcher filtering may turn it into ADDED or DELETED for that watcher) |
| MODIFIED | trimmed object and selector attributes same | none; the view's progress RV becomes R |
| DELETED | always | DELETED at R |

With an exclude list, the last row means that only the excluded fields
changed, for example a Node write that changed nothing but `status.images`.

Comparing trimmed objects ignores `resourceVersion` and `managedFields`. The
comparison runs on small objects once per event per view.

### resourceVersion semantics

- A trimmed object's `metadata.resourceVersion` is the RV of the last view
  event for that key. It is a valid RV, and the object really looked like that
  at that RV.
- Watch events on a view are a subsequence of the base events, with their
  original RVs. RVs stay monotonic, so `resourceVersionMatch`, watch
  resumption and [comparable resource
  versions](https://github.com/kubernetes/enhancements/tree/master/keps/sig-api-machinery/5504-comparable-resource-version)
  work unchanged.
- A LIST's `metadata.resourceVersion` is the RV the view cache is current at
  (its progress RV), not the largest RV among its items.

### Bookmarks and watch resumption

The view cache sends bookmarks with its progress RV on the normal bookmark
schedule. A client whose view is quiet still keeps an up-to-date RV, so a
reconnect does not fall out of the history window. Watch from an RV older
than the view history returns 410 Gone, as today. Because view events are
fewer and smaller, the same history size covers a longer time window.

### LIST, GET and write responses

- **LIST and watch-list from the cache:** served from the view store after the
  usual consistency wait (the view's progress RV must reach the requested RV,
  the same rule as
  [KEP-2340](https://github.com/kubernetes/enhancements/tree/master/keps/sig-api-machinery/2340-Consistent-reads-from-cache)).
  Items reuse their cached serializations.
- **GET, LIST from etcd, and write responses (POST, PUT, PATCH):** the trim is
  applied to the response object per request. No skipping is involved.

### Writes made from a view object

**Problem.** A trimmed object is missing fields. If a client writes it back as
a whole object, the missing fields are removed from the stored object. Upstream
raised this when managedFields omission was first proposed: "The primary risk
in hiding fields is in accidentally causing some workflow that eventually
updates an object to then delete the hidden fields"
([kubernetes/kubernetes#90066](https://github.com/kubernetes/kubernetes/issues/90066#issuecomment-637023742)).

`resourceVersion` alone does not prevent this. A trimmed object carries the RV
of its last view event. If no event was skipped since then, that RV equals the
stored RV, and a PUT succeeds.

Not every write is dangerous:

| Write made from a view object | Can it wipe hidden fields? |
|---|---|
| PUT (update, including subresources such as `pods/status`) | Yes: the body replaces the stored object. |
| POST (create, for example cloning an object) | Yes: the new object lacks the hidden fields. |
| Server-side apply with the trimmed object as the applied configuration | Yes: fields this manager owned that are missing from the body are removed. |
| JSON merge patch or strategic merge patch computed by diffing two view objects | No: the patch only carries changed fields, and the hidden fields are not in either object. |
| JSON patch that replaces a whole parent field, such as `replace /status` | Yes. |

**Status: open (review item 9).** How the server recognizes and rejects a
write made from a view object is not decided. The options considered so far
are listed below. Until it is decided, the rules are:

**How a client writes safely after reading through a view.** A client that
needs to change an object it read through a view patches only the fields it
owns, for example a strategic merge patch of `status.conditions` on the
`status` subresource, or a server-side apply of only those fields. The hidden
fields are untouched. client-go documents this for the view option, and the
view informer's documentation says its objects must not be sent in an update.

**resourceVersion preconditions.** A view object's `resourceVersion` is the RV
of its last view event, not of the last write to the object. After a skipped
event (for a Node, an image-list change), the stored RV is newer. A patch or
update that sets `metadata.resourceVersion` as a precondition then fails with
`409 Conflict`, and the client re-reads and retries, as for any conflict. This
catches a full update made after a skipped event, but not one made when no
event was skipped. The conflict rate grows with the number of skipped writes.
Clients that only need to know they are writing the same object should use a
`metadata.uid` precondition instead. Clients that need optimistic concurrency
on the fields they own should use server-side apply, whose conflicts are per
field.

**Alternatives considered for this part.**

| Option | Status |
|---|---|
| A server-set annotation, `views.apiserver.k8s.io/view: <view name>`, on every object served through a view. The key is reserved, so stored objects never have it. `rest.BeforeCreate` and `rest.BeforeUpdate` reject any object that carries it, which covers PUT, the result of a PATCH and server-side apply, for built-ins, CRDs and subresources, with one map lookup. | Rejected in SIG API Machinery review (2026-12-09): the API server should not inject a field that is not part of the object into the objects it serves. It also costs memory per object per view (up to about 300 bytes for the map when the view keeps no other annotations), and an older API server in a skewed control plane would store the mark. |
| Serve view objects as a distinct kind whose schema is hosted by a CRD. The FieldView names a CRD (for example kind `OvnPodNetwork`) whose schema is exactly the kept fields. Objects are served as that kind. | Not chosen yet. It answers two points raised in SIG review: a client would never hold an invalid Pod, and a write of such an object to `/pods` fails on the kind. The CRD's published schema is also the single definition of the view, so a client generated from it cannot expect a field the view drops and silently read a zero value. It breaks drop-in use: existing typed informers of `v1.Pod` cannot consume it, and that problem must be solved first. |
| A new `ObjectMeta` field, such as `metadata.view` | Changes every type and the wire format for all clients. |
| Rely on the RV conflict alone | Misses the common case where nothing was skipped since the last event. |
| A `resourceVersion` value that can never match a stored one | RVs must stay real and comparable for watch resumption ([KEP-5504](https://github.com/kubernetes/enhancements/tree/master/keps/sig-api-machinery/5504-comparable-resource-version)). |
| Refuse `view=` on write requests only | Stops the server from returning view objects on writes, but does nothing about a client that read through a view and then writes. |

**Tests.**

- A merge patch computed from two view objects succeeds, and the hidden
  fields survive.
- An update with a `resourceVersion` precondition after a skipped event gets
  `409 Conflict`.
- Once item 9 is decided: PUT, POST, apply and subresource updates of a view
  object are rejected, for built-in types and CRDs, in JSON, protobuf and CBOR.

### Watch cache disabled

With `--watch-cache=false`, or for a resource without a watch cache, every
request applies the trim per request and per event, and no events are skipped.
The response is still correct, because skipping is an optimization: a client
must handle a MODIFIED event whose content did not change. This keeps
behavior consistent with and without the watch cache, as reviewers asked for
in KEP-5958.

### Limits

- `--max-field-views-per-resource` (default 10). Views past the limit, ordered
  by `creationTimestamp` then name, get `Ready=False, reason=LimitExceeded`.
- `--max-field-view-fields` (default 64) bounds `spec.fields`.
- Memory per view is roughly objects × trimmed size + history. For 20k Pods at
  about 1 KB that is about 20 MB plus history. Exposed as a metric.

### View lifecycle

A watch cannot move from one view shape to another. A client's informer holds
objects in the old shape, and after a switch the server only sends objects
whose kept fields change, so an object that never changes again would never
arrive in the new shape. Re-sending every object at a new resourceVersion would
invent events and RVs. Every change of shape therefore needs a re-list. The
lifecycle is designed so that those re-lists are spread out and never forced on
all clients at the same moment: closing every watcher of a widely used view at
once makes every node re-list together, the same thundering herd that
terminating all watchers of a CRD cacher causes.

- **Create:** the API server builds the view cache from the base snapshot and
  sets Ready. Until then the view's `Accept` clause is not acceptable, and
  clients get their fallback clause.
- **Change:** not allowed; `spec` is immutable. To change the fields, create a
  new view (for example `ovn-pod-network-v2`), roll the agent out to request
  the new name, then delete the old view. Existing watches on the old view are
  not touched. Clients move as the agent's own rollout restarts them, so the
  rollout's pacing (for a DaemonSet, `maxUnavailable`) also paces the
  re-lists. Both views count against the per-resource limit during the
  migration.
- **Delete:** the view drains instead of cutting its watchers.
  1. Each API server stops accepting new LIST and WATCH requests for the
     view. Those requests get the client's fallback clause.
  2. Watches that are already open keep receiving events from the view cache
     until they end at their normal server-side timeout (by default a random
     time between `--min-request-timeout` and twice that, 30 to 60 minutes).
     Their re-lists are spread over that window.
  3. The API server frees the view cache when its last watcher has ended.
     A draining view does not count against the limit; its memory stays in
     `apiserver_field_view_cache_bytes` until it is freed.
- **Resume after a change of view:** needs no special rule. A view's event
  history starts at the resourceVersion at which its cache was built. A client
  that resumes from an older resourceVersion, or from a view that no longer
  exists, gets 410 Gone and re-lists, as with any watch whose history has
  expired.
- **Limit:** the limit applies when a view is created (views past it, ordered by
  `creationTimestamp` then name, get `Ready=False, reason=LimitExceeded`). It
  never takes a Ready view away from a running API server. Lowering the limit
  takes effect at the next API server restart.
- **API server restart:** every watch to that server ends, as today. Views are
  rebuilt from the watch cache once it has synced.

### client-go

- `ListOptions`-level or informer-level option: `View string`. The client sends
  `view=<name>` with a fallback clause and reads `Content-Type` to learn
  whether the view was applied.
- When the server falls back, an optional client-side trim with the same path
  list keeps memory consistent. This matches KEP-5958's defensive stripping.
- The informer store holds trimmed objects. Handlers already have to accept
  events with no visible change.

### Relationship to KEP-5958

`drop=metadata.managedFields` is alpha in v1.38
([kubernetes/kubernetes#139561](https://github.com/kubernetes/kubernetes/pull/139561),
feature gate `ManagedFieldsOptOut`). It trims on the way out: per request for
GET and LIST, and per event and identifier for WATCH, copying the object only
along the path to `managedFields`. It skips no events and keeps no stored copy.
Every view drops managedFields, and the two parameters are not combined.

The `drop` parameter is designed to accept more fields later
(`drop=metadata.managedFields+metadata.annotations`). A generalized `drop=`
would cover the bytes part of Story 4 (`drop=status.images`) without a new
API. It would not cover:

- **Skipping.** `drop=` has no memory of what a watcher was last sent, so a
  write that changes only dropped fields is still an event for every watcher.
- **A bound on distinct transforms.** Every distinct `drop=` list in use adds,
  per event, one full deep copy, one trim and one encode (see
  [What the API server already shares](#what-the-api-server-already-shares-and-what-it-does-not)).
  Views are capped per resource.
- **Cheaper LIST and re-list.** With `drop=`, every LIST and watch-list trims
  every object it returns, starting from the full object, and keeps nothing for
  the next request: 600 agents re-listing 20,000 Pods trim 12 million objects.
  A view trims each object once, when it changes, and keeps the result, so a
  LIST or watch-list only encodes the stored, smaller objects. If the view also
  keeps each object's encoding (Open Question 4), a LIST copies stored bytes
  and encodes nothing. The bytes sent are the same either way.

The two share building blocks: `Accept` parameter negotiation with a fallback
clause, an unacceptable clause for an unsupported value, and the watch
identifier that keeps separate cached encodings. If KEP-5958 reaches Beta with
one deep copy shared across all encodings of an event, the per-event cost of
on-the-way-out trimming drops, and this KEP's comparison has to be redone with
that change.

### Test Plan

[ ] I/we understand the owners of the involved components may require updates
to existing tests to make this code reproducible.

##### Unit tests

- `k8s.io/apiserver/pkg/storage/cacher`: the emit/skip table above, selector
  attribute changes, delete, bookmarks carrying progress RV, history window,
  `spec` immutability, drain on delete (no new requests, open watches keep
  events until timeout, cache freed after the last watcher).
- Path compilation: valid and invalid paths, map keys, `[*]`, CRD schemas,
  both `fields` and `excludeFields`, exactly one of them set, identity fields
  rejected in `excludeFields`.
- Trim fast path equals the generic `ExtractItems` path for all built-in types
  (fuzz).
- Negotiation: unknown view, NotReady view, wrong resource, fallback clause.

##### Integration tests

- LIST, WATCH and watch-list through a view, for built-ins and CRDs, in JSON,
  Protobuf and CBOR.
- Field selector `spec.nodeName` through a view.
- Writes that touch only dropped fields produce no view events; writes that
  touch kept fields do. Both for a keep list and for an exclude list (a Node
  write that changes only `status.images` produces no event through
  `node-without-images`).
- A status patch of `status.conditions` from a Node read through
  `node-without-images` succeeds and leaves `status.images` unchanged; a
  patch with a stale `resourceVersion` precondition gets `409 Conflict`.
- The same requests with `--watch-cache=false`.
- An Update using a trimmed object after a skipped event gets a conflict.
- Limit enforcement and fallback.

##### e2e tests

- An informer through a view stays in sync with the full informer for the kept
  fields under churn.

##### Scalability tests

- A ClusterLoader2 test with N watchers of all Pods (full object) against N
  watchers through a view, under Pod status churn. Measure API server CPU, bytes
  sent, events per watcher, and LIST latency. Use Pods sized like real ones.

### Graduation Criteria

#### Alpha

- Feature gate `FieldViews`, off by default.
- FieldView API in `views.apiserver.k8s.io/v1alpha1`, with `fields` and
  `excludeFields`.
- LIST, WATCH and watch-list through views from the watch cache, for built-ins
  and CRDs. Per-request trim for the watch-cache-off path and for GET.
- Metrics listed in the PRR.

#### Beta

- The scalability test shows lower API server CPU and bytes than full watches
  for a realistic node-agent view, and bounded memory at the cap.
- At least one out-of-tree node agent (for example OVN-Kubernetes) uses views
  in a released version.
- client-go option and documentation.
- v1beta1 API.

#### GA

- Two releases at Beta with no view-related regressions.
- Conformance tests for LIST and WATCH through a view.

### Upgrade / Downgrade Strategy

Clients always send a fallback `Accept` clause, so an older API server that
does not recognize `view=` serves full objects. FieldView objects stored before
a downgrade are ignored by a server without the feature.

### Version Skew Strategy

In an HA control plane, some API servers may have a view Ready and others not.
A client reconnecting to a different server may switch between trimmed and full
objects. The response `Content-Type` tells it which one it got. client-go's
defensive trim keeps the informer store consistent.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

- Feature gate `FieldViews` on kube-apiserver.
- No default behavior changes. Views only apply to clients that ask for them.
- Disabling the gate makes the server ignore `view=`. Clients fall back to full
  objects on reconnect, and their informers re-list.

### Rollout, Upgrade and Rollback Planning

- A view-cache bug can fail that view's watches. The view is marked NotReady,
  its watchers close, and clients fall back. Base watches use an unchanged
  path.
- Roll back on growing `apiserver_field_view_errors_total`, view-related panics,
  or API server memory beyond the reported view cache size.

### Monitoring Requirements

New metrics, labeled by resource and view:

- `apiserver_field_view_events_total{result="sent|skipped"}`
- `apiserver_field_view_watchers`
- `apiserver_field_view_cache_bytes` (estimated)
- `apiserver_field_view_trim_duration_seconds`
- `apiserver_field_view_errors_total`

FieldView `status.conditions` shows per-server readiness. The status writer has
to be designed for multiple API servers. See open questions.

### Scalability

- **New API calls:** none in the hot path. FieldView reads at startup and on
  change.
- **Object sizes:** no change to stored objects. Responses are smaller.
- **API server CPU:** one trim and one compare per event per view, independent
  of watchers. Encoding happens only for events that are sent.
- **API server memory:** bounded by the per-resource cap. See
  [Limits](#limits).

### Troubleshooting

- A view that never becomes Ready: check its condition reason (InvalidPath,
  UnknownResource, LimitExceeded).
- Clients getting full objects: check the response `Content-Type` and view
  readiness on that API server.

## Implementation History

- 2026-12-08: draft written.
- 2026-12-09: discussed at SIG API Machinery. The annotation mark for writes was rejected and moved to alternatives.

## Drawbacks

- Adds an API type and a second cache structure to the cacher.
- A trimmed object is a new representation that clients must not write back.
- Skipping events changes a habit, not a guarantee. Some clients may assume an
  event per write.

## Alternatives

| Alternative | Why not instead |
|---|---|
| Client-side trim (`TransformFunc`, `informerObjectTrim`) | Saves client memory only. Network, API server and event count are unchanged, and a full update of a trimmed cached object silently erases the trimmed fields on the server. |
| KEP-5958 `drop=metadata.managedFields` | Removes 34–50% of the bytes depending on the format, skips no events. Complementary. See [Relationship to KEP-5958](#relationship-to-kep-5958). |
| Metadata-only watch (`as=PartialObjectMetadata`) | Lacks spec and status fields agents need. Still one event per write, because `resourceVersion` changes on every write. |
| Per-request field lists (`fields=a,b,c`) | Watchers that send the same list share one encoding per event, as `drop=` does. But the number of distinct lists is unbounded, and each one costs a full deep copy, a trim and an encode per event (`caching_object.go:162-166`). No events are skipped, and every LIST and re-list trims and encodes every object again. |
| A derived API per use case (the EndpointSlice pattern) | Works, but each use case needs its own API and controller, and each derived write costs etcd. The generic controller we built (sharded custom objects) proved the savings but adds about 8 etcd writes per second and a second copy of the data. |
| CEL-computed views | More expressive, harder to bound and validate. Possible later on top of this design. |
| Static API server configuration file instead of an API object | Simpler and safer to start with, but agents installed by charts could not ship their own view. Could be the alpha mechanism if reviewers prefer it. |

## Review items to resolve

These are concerns raised in reviews of earlier api-machinery KEPs and
watch-cache changes that apply to this design. They are listed by priority,
and are being worked through one at a time.

| # | Item | Status |
|---|---|---|
| 1 | **Same contract with `--watch-cache=false`.** Define the watch contract so both paths meet it: every change to a kept field is delivered, extra events are allowed, and an object's RV is the last RV delivered for it. Test both paths against it. | Open |
| 2 | **Keep the view feed out of the watch cache's hot path.** Run each view as an internal watcher on its own goroutine, with no work under the watchCache lock. A panic in one view marks only that view NotReady. | Open |
| 3 | **Detect mismatches between cache and source, and fall back automatically.** Compare the view store with a fresh trim of the base store, expose a mismatch metric, and fall back to per-request trimming. | Open |
| 4 | **Trim without deep copies, with benchstat on realistic pods, before alpha.** KEP-5958 slipped from v1.37 on this. The bar it then met in [kubernetes/kubernetes#139561](https://github.com/kubernetes/kubernetes/pull/139561): a benchstat table (n=6) of CPU, bytes written and B/op per format for a single object and a 1000-item LIST, plus a watch benchmark with mixed watchers. This KEP needs the same, comparing full watches, on-the-way-out trimming and a view. | Open |
| 5 | **Strict content negotiation.** Define the outcome for an unknown view, a view that is not Ready, a repeated `view=`, a view of the wrong resource, and `view` combined with `drop`, `pretty` or `as=`. | Partly drafted: unknown, NotReady and wrong-resource views make the clause unacceptable; `pretty` returns 406 and `drop` is not acceptable, as in KEP-5958. Repeated `view=` still open. |
| 6 | **Mark the response as trimmed.** In protobuf a dropped field and a zero field look the same, so the `Content-Type` must say a view was applied. | Open |
| 7 | **Extensible API.** Make the spec a union, with `fieldPaths` now and CEL reserved. Pin down the path grammar, with one spelling for each path. | Partly drafted: `fields` and `excludeFields` as a union (Story 4). Grammar and CEL still open. |
| 8 | **Justify the cap of 10 with data.** Give a worst-case memory formula. Decide whether priority and fairness size view LISTs by the trimmed size. | Open |
| 9 | **Writes can wipe hidden fields.** Reject any write made from a view object. | Open. The server-set annotation mark was rejected in SIG API Machinery review (2026-12-09). A distinct kind hosted by a CRD is listed as an alternative. See [Writes made from a view object](#writes-made-from-a-view-object). |
| 10 | **Production readiness.** A table per failure mode (detection, mitigations, diagnostics with commands, testing), metrics an operator can act on, the PRR file, every-GroupResource tests, and an answer on which in-tree component adopts it. | Open. Candidate in-tree adopter: the kube-controller-manager Node informer with an exclude view of `status.images` (Story 4). |

## Open Questions

1. API object or API server configuration file for alpha?
2. Path syntax: `fieldPath` style as proposed, or managedFields-style field
   sets?
3. Per-server readiness in `status`: one condition per API server identity, or
   only metrics?
4. Should stored serializations be kept for every trimmed object (faster LIST,
   more memory), or only during dispatch as today?
5. Name of the feature: FieldView, WatchView, or something else.
6. Definition skew between client and server. A client is written to expect
   some fields from a view, and the FieldView on the server may keep fewer. A
   field the client reads but the view drops arrives as a zero value, with no
   error (raised in SIG review, 2026-12-09). Options: the response carries the
   view's field list, or a hash of it, so the client can check it; or the view
   is served as a distinct kind whose schema is hosted by a CRD (see
   [Writes made from a view object](#writes-made-from-a-view-object)).
