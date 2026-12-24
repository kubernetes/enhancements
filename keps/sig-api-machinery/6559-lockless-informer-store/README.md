# KEP-6559: Lockless Informer Store

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
    - [A controller lists a large namespace](#a-controller-lists-a-large-namespace)
    - [A controller author opts in one informer](#a-controller-author-opts-in-one-informer)
  - [Notes/Constraints/Caveats](#notesconstraintscaveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Snapshot](#snapshot)
  - [Writes](#writes)
  - [Indexes](#indexes)
  - [Selecting the store](#selecting-the-store)
  - [Compatibility with the existing store](#compatibility-with-the-existing-store)
  - [Benchmarks](#benchmarks)
  - [Test Plan](#test-plan)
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
  - [Persistent hash map](#persistent-hash-map)
  - [Lockless items with locked indexes](#lockless-items-with-locked-indexes)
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

The client-go informer store guards its items and indexes with one
`sync.RWMutex`. Controllers that list from the store hold the read lock while
the informer needs the write lock to apply each event. The two are prone to starving
each other and the cache can fall behind the apiserver.

This KEP adds an informer store that serves reads from an immutable snapshot
without taking a lock. Writers publish a new snapshot atomically. It is a
drop-in implementation of `ThreadSafeStore`, selected per informer with a
store option or process-wide with a feature gate.

## Motivation

[kubernetes/kubernetes#130767](https://github.com/kubernetes/kubernetes/issues/130767)
reports the problem in kube-controller-manager. Controllers listing pods from
the informer cache block the informer from applying events. The FIFO
backs up, the cache goes stale, and controllers act on old data.

It is easily reproduced in `BenchmarkSharedIndexInformer` reproduces it. We run a
shared informer at its maximum event rate while goroutines list a namespace
through the indexer. With the current store and ~40k pods:

- With no readers the informer applies 711k events/s.
- With one reader it applies 26.6k events/s.
- With ten readers it applies 3.1k events/s, and four goroutines are blocked
  on the store lock on average.

A mutex profile at 80k pods and 20 readers attributes 98% of all lock wait in
the process to the store's `RWMutex`.

The kube-apiserver watch cache already avoids this for its own reads. It
republishes an immutable clone of its btree after every write, so reads of the
latest state need no lock (see
[KEP-4988](/keps/sig-api-machinery/4988-snapshottable-api-server-cache)).
This KEP applies the same mechanism to the client-side store.

### Goals

- Reads of the informer store never block the writer, and writers never block
  reads.
- The new store is interchangeable with the current one behind the
  `ThreadSafeStore` interface, with the same observable behavior.
- It can be enabled for one informer, or for a whole binary without code
  changes.
- No new dependencies in client-go.

### Non-Goals

- Changing the `Store`, `Indexer` or `ThreadSafeStore` interfaces.
- Making the new store the default in alpha.
- Lock-free writes. Writers are still serialized by a mutex. There is usually a single writer that writes to the store.
- Changing the FIFO, reflector or event handler paths.

## Proposal

Add a second implementation of `ThreadSafeStore` to `k8s.io/client-go/tools/cache`.

- The store holds an `atomic.Pointer` to an immutable snapshot of the items,
  the indexes, the indexers and the last synced resource version.
- Readers load the pointer and read the snapshot. They take no lock.
- Writers take a mutex, build the next snapshot with copy-on-write btrees, and
  store the pointer.
- The store is selected with a new `LocklessThreadSafeStore` feature gate.

### User Stories

#### A controller lists a large namespace

A controller lists all pods of a namespace on every sync, like the StatefulSet
controller in the motivating issue. Today each list holds the read lock for
the length of the list, and the informer waits for all in-flight lists before
it can apply an event. With the lockless store the informer applies events at
the same rate regardless of how many lists are in flight.

#### A controller author opts in one informer

An operator author has one hot informer and several small ones. They pass
`cache.WithLocklessStore()` in the `StoreOptions` of the hot informer only.

### Notes/Constraints/Caveats

- Readers see a consistent point in time. They will see the items, every index and the
  resource version at a single point in time. This is the same guarantee the lock gives
  today.
- A write is visible to readers as soon as the write call returns.
- A write whose index function panics publishes nothing. Today such a write
  can leave the store partially updated.

### Risks and Mitigations

| Risk | Mitigation |
|---|---|
| Without contention, decoding a pod and writing it to the store takes 1.6x to 1.8x as long and allocates about 2x as much, see [Benchmarks](#benchmarks). | Off by default. Opt in for informers with contended reads. Measure in kube-controller-manager at scale before beta. |
| Single-goroutine `Get` is 5x to 10x slower than a map lookup. | It is faster than the current store once reads are concurrent. Measure real controllers before beta. |
| A behavior difference from the current store breaks a consumer. | A randomized test applies the same writes to both stores and compares every read. The whole `tools/cache` test suite runs against both stores. |
| Callers that mutate the `Indexers` map returned by `GetIndexers`. | Documented as unsupported. The current store already makes this a data race. |

## Design Details

A proof of concept is at
[michaelasp/kubernetes@lockfree-thread-safe-store](https://github.com/kubernetes/kubernetes/compare/master...michaelasp:kubernetes:lockfree-thread-safe-store).

### Snapshot

```go
type locklessSnapshot struct {
	items    *btree.BTree[locklessItem]                  // ordered by key
	indexers Indexers
	indexes  map[string]*btree.BTree[locklessIndexEntry] // ordered by (value, key)
	rv       string
}

type locklessStore struct {
	writeLock sync.Mutex
	snapshot  atomic.Pointer[locklessSnapshot]
}
```

A snapshot is immutable once published. The btree is the copy-on-write btree
from `k8s.io/utils/third_party/forked/golang/btree` that the watch cache uses,
so client-go gains no dependency.

### Writes

A write takes `writeLock`, lazily clones the trees of the current snapshot,
applies its changes to the clones and stores the new snapshot. Cloning is
O(1). Each change copies the nodes on the path from the root to the changed
leaf. Nodes that are not touched stay shared with older snapshots.

`Transaction` applies a whole batch to one clone and publishes once. `Replace`
builds new trees from scratch.

Old snapshots are freed by the garbage collector once no reader holds them.

### Indexes

Each index is one btree of entries ordered by `(indexValue, key)`. The keys of
one index value form a contiguous range, so `ByIndex` and `IndexKeys` are a
seek and a range scan.

- A write costs O(log n) per index value, however many keys share the value.
- Entries carry the object, so index reads need no lookup per key.
- There are no per-value sets, so no empty sets to clean up.

Carrying the object means every update rewrites its index entries, even when
the index values did not change.

### Selecting the store

```go
// For NewStore and NewIndexer.
func WithLocklessStore() StoreOption

// For NewThreadSafeStore.
func WithLocklessThreadSafeStore() ThreadSafeStoreOption

type SharedIndexInformerOptions struct {
	// ...
	StoreOptions []StoreOption
}

type InformerOptions struct {
	// ...
	StoreOptions []StoreOption
}
```

A store is lockless if the option is set or the `LocklessThreadSafeStore`
feature gate is enabled. Like other client-go gates it can be set with the
`KUBE_FEATURE_LocklessThreadSafeStore` environment variable.

The end state is the lockless store as the default, since most internal
controllers will benefit from separating readers and writers. However we
will not enable it by default in alpha.

### Compatibility with the existing store

- All `ThreadSafeStore` and `ThreadSafeStoreWithTransaction` methods are
  implemented with the same results, errors and resource version tracking.
- `NewThreadSafeStore` called with prepopulated `Indices` keeps returning the
  current store. That map is owned by the caller and cannot be shared with
  immutable snapshots.
- `GetIndexers` returns a map shared with readers. `AddIndexers` replaces it
  instead of modifying it.

### Benchmarks

Measured on the proof of concept on one 12-core arm64 machine. Each value is
current store → lockless store.

Maximum event throughput of a shared informer in events/s
(`BenchmarkSharedIndexInformer`), while readers list the whole namespace:

| Readers | 10k pods | 40k pods | 160k pods |
|---|---|---|---|
| 1 | 21.0k → 310k | 26.6k → 255k | 28.5k → 207k |
| 10 | 9.6k → 114k | 3.1k → 87.5k | 643 → 72.3k |
| 80 | 96 → 5.6k | 20 → 1.1k | 19 → 447 |

Goroutine-seconds blocked on locks per second, same benchmark:

| Readers | 10k pods | 40k pods | 160k pods |
|---|---|---|---|
| 1 | 0.91 → 0.02 | 0.91 → 0.009 | 0.94 → 0.002 |
| 10 | 3.4 → 0.40 | 4.1 → 0.14 | 4.6 → 0.07 |

Cost of a write without contention. Each operation decodes a pod from protobuf
and updates the store, as an informer does for every event. The pods are 6.4KB
encoded and 11.9KB in memory, the store has two indexes. Decoding alone takes
5.2µs to 5.8µs and allocates 15.2KB.

| | 10k pods | 100k pods |
|---|---|---|
| Time per event | 5.9µs → 9.5µs | 7.4µs → 13.4µs |
| Allocation per event | 15.3KB → 29.6KB | 15.3KB → 32.4KB |
| Store memory per pod | 137B → 198B | 143B → 200B |
| Store memory as a share of the pods | 1.2% → 1.7% | 1.2% → 1.7% |

Reads without contention, two indexes:

| Operation | 1k objects | 100k objects | 1M objects |
|---|---|---|---|
| `Get`, 1 goroutine | 12ns → 73ns | 24ns → 242ns | 119ns → 652ns |
| `Get`, 12 goroutines | 93ns → 9ns | 85ns → 28ns | 87ns → 80ns |
| `ByIndex`, 100 results | 1.6µs → 1.5µs | 2.5µs → 1.8µs | 7.7µs → 2.9µs |
| `List` | 7.7µs → 4.3µs | 570µs → 380µs | 8.2ms → 11.3ms |

The readers of the informer benchmark spin without think time, so the
contended numbers are a worst case. No real kube-controller-manager has been
measured yet.

### Test Plan

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

##### Unit tests

- `k8s.io/client-go/tools/cache`: `<date>` - `<coverage>`

New tests in the proof of concept:

- A randomized test applies the same writes to both stores and compares every
  read method after each write.
- A concurrent test requires every read to observe the items and indexes of
  exactly one write.
- A write whose index function panics leaves the store unchanged.
- The option selects the store through every constructor it is passed to.

The existing `tools/cache` suite passes with the gate enabled, under the race
detector.

##### Integration tests

Run the controller-manager and scheduler integration suites with the gate
enabled.

##### e2e tests

A CI job with the gate enabled in kube-controller-manager.

### Graduation Criteria

#### Alpha

- The lockless store, the store options and the feature gate are implemented,
  default off.
- Unit tests above are in place.
- Benchmarks comparing both stores are in the tree.

#### Beta

- Measured in kube-controller-manager in a large-scale test, with CPU, memory
  and informer lag compared against the current store.
- Integration and e2e suites pass with the gate enabled.

#### GA

- Graduate fully and begin the deprecation of regular thread safe store.

### Upgrade / Downgrade Strategy

The store is in-memory state rebuilt at process start. Nothing persists across
an upgrade or downgrade.

### Version Skew Strategy

The feature is local to one process. It does not change any API or any request
sent to the apiserver.

## Production Readiness Review Questionnaire

### Feature Enablement and Rollback

###### How can this feature be enabled / disabled in a live cluster?

- [x] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name: `LocklessThreadSafeStore`
  - Components depending on the feature gate: every component using client-go
    informers. The first target is kube-controller-manager.
- [x] Other
  - Describe the mechanism: `cache.WithLocklessStore()` passed by the code that
    creates a store or informer.
  - Will enabling / disabling the feature require downtime of the control
    plane? No. It requires restarting the component.
  - Will enabling / disabling the feature require downtime or reprovisioning
    of a node? No.

###### Does enabling the feature change any default behavior?

No API behavior changes. Reads of the store are returned in key order instead
of map order. CPU and memory use of the component change, see
[Scalability](#scalability).

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

Yes. Disable the gate and restart the component. The store holds no persistent
state.

###### What happens if we reenable the feature if it was previously rolled back?

The component starts with the lockless store again. There is no state to
reconcile.

###### Are there any tests for feature enablement/disablement?

A unit test covers store selection by the gate and by the option. The gate is
read when a store is created, so it cannot change for a running store.

### Rollout, Upgrade and Rollback Planning

TBD for beta.

### Monitoring Requirements

TBD for beta. Candidate signals are the existing informer metrics from
[KEP-4346](/keps/sig-api-machinery/4346-informer-metrics), in particular queue
depth and the store resource version.

### Dependencies

###### Does this feature depend on any specific services running in the cluster?

No.

### Scalability

###### Will enabling / using this feature result in any new API calls?

No.

###### Will enabling / using this feature result in introducing new API types?

No.

###### Will enabling / using this feature result in any new calls to the cloud provider?

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

No.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

Not expected. Informer event processing gets faster when reads are contended
and slower when they are not. To be confirmed in scale tests before beta.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

Yes, in components that enable it.

- CPU: without contention, decoding a pod and writing it to the store takes
  1.6x to 1.8x as long (7.4µs → 13.4µs at 100k pods with two indexes) and
  allocates about 2x as much (15.3KB → 32.4KB), which adds garbage collection
  work.
- RAM: about 200 bytes of store overhead per object with two indexes, against
  about 140 bytes today. For a 12KB pod that is 1.7% of its memory against
  1.2%.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

No.

### Troubleshooting

TBD for beta.

## Implementation History

- 2026-12-09: Proof of concept and initial KEP draft.

## Drawbacks

- Two store implementations to maintain while both exist.
- Higher write cost and memory use, paid by every informer that enables it,
  including ones without contention.
- Slower uncontended point reads.

## Alternatives

### Persistent hash map

[kubernetes/kubernetes#133241](https://github.com/kubernetes/kubernetes/pull/133241)
uses a persistent hash array mapped trie for the items and for each index.

- It adds a dependency to client-go.
- Its indexes map a value to a slice of keys that is copied on every change,
  which is O(keys per value) per write.

The proof of concept was extended to swap the data structure behind one
internal interface, and compared the btree with a hash array mapped trie
(`github.com/benbjohnson/immutable`) and a persistent radix tree. Both
alternatives used nested maps for the indexes, which avoids the slice copy.
Values are for 100k pods unless noted, current store first:

| | Current | Btree | Radix | HAMT |
|---|---|---|---|---|
| Decode and write, time | 7.4µs | 13.4µs | 10.3µs | 10.1µs |
| Decode and write, allocation | 15.3KB | 32.4KB | 19.3KB | 21.8KB |
| Store memory as a share of the pods | 1.2% | 1.7% | 2.7% | 2.1% |
| `Get`, 1 goroutine, 1M objects | 137ns | 699ns | 909ns | 299ns |
| `List`, 1M objects | 8.3ms | 12.9ms | 52ms | 63ms |
| Events/s, 160k pods, 10 readers | 615 | 78.9k | 94k | 122k |
| Namespace lists/s, 160k pods, 10 readers | 975 | 1,360 | 718 | 594 |

- All three remove the contention.
- The radix tree and the HAMT write faster and allocate less than the btree.
- Their scans are 4x to 5x slower than the btree, because every element is a
  separate allocation. On large namespace lists they serve fewer reads than
  the current store.

The btree is proposed because informer reads are dominated by scans, it uses
the least memory and it adds no dependency. The data structure stays behind
the internal interface, so it can be changed later without affecting callers.

### Lockless items with locked indexes

This is what the watch cache does today. Only the items are snapshotted and
the indexes stay behind the lock. Writes would copy one tree instead of one
per index. Namespaced listers read through the namespace index, so the
contended path of the motivating issue would stay locked.
