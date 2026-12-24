# KEP-4080: Add generic control plane staging repository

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
  - [Notes/Constraints/Caveats (Optional)](#notesconstraintscaveats-optional)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [End State: k8s.io/generic-controlplane](#end-state-k8siogeneric-controlplane)
    - [Package Layout](#package-layout)
    - [Dependency Position](#dependency-position)
    - [What Stays in k8s.io/kubernetes](#what-stays-in-k8siokubernetes)
  - [Native Resource Set](#native-resource-set)
  - [Layering kube-apiserver on the Library](#layering-kube-apiserver-on-the-library)
  - [Split API Groups (core and certificates)](#split-api-groups-core-and-certificates)
  - [Scheme and Feature Gates](#scheme-and-feature-gates)
  - [Moved Packages](#moved-packages)
  - [Tooling](#tooling)
  - [Implementation Plan](#implementation-plan)
  - [Open Questions](#open-questions)
  - [Test Plan](#test-plan)
      - [Prerequisite testing updates](#prerequisite-testing-updates)
      - [Unit tests](#unit-tests)
      - [Integration tests](#integration-tests)
      - [e2e tests](#e2e-tests)
  - [Graduation Criteria](#graduation-criteria)
    - [Stable](#stable)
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
- [Infrastructure Needed (Optional)](#infrastructure-needed-optional)
<!-- /toc -->

## Release Signoff Checklist

<!--
**ACTION REQUIRED:** In order to merge code into a release, there must be an
issue in [kubernetes/enhancements] referencing this KEP and targeting a release
milestone **before the [Enhancement Freeze](https://git.k8s.io/sig-release/releases)
of the targeted release**.

For enhancements that make changes to code or processes/procedures in core
Kubernetes—i.e., [kubernetes/kubernetes], we require the following Release
Signoff checklist to be completed.

Check these off as they are completed for the Release Team to track. These
checklist items _must_ be updated for the enhancement to be released.
-->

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
- [ ] Supporting documentation—e.g., additional design documents, links to mailing list discussions/SIG meetings, relevant PRs/issues, release notes

<!--
**Note:** This checklist is iterative and should be reviewed and updated every time this enhancement is being considered for a milestone.
-->

[kubernetes.io]: https://kubernetes.io/
[kubernetes/enhancements]: https://git.k8s.io/enhancements
[kubernetes/kubernetes]: https://git.k8s.io/kubernetes
[kubernetes/website]: https://git.k8s.io/website

## Summary

This KEP proposes factoring *kube-apiserver* and *kube-controller-manager* to build
on a new staging repository that consumes `k/apiserver` but has a
bigger, carefully chosen subset of the functionality of *kube-apiserver* and 
*kube-controller-manager* such that it is reusable.

The factoring will be progressive: we will start with a new repo adding
nothing to `k/apiserver`, refactor in-place and then progressively move generic
functionality from *kube-apiserver* and *kube-controller-manager* to the new
repository.

The end state is **one** new staging repository, `k8s.io/generic-controlplane`
(`staging/src/k8s.io/generic-controlplane`, published as
`github.com/kubernetes/generic-controlplane`). It holds the native (non-workload)
API types, their REST storage, the authentication, authorization and admission
plumbing, the server and options construction, and the generic controllers
(garbage collection, namespace deletion). *kube-apiserver* and
*kube-controller-manager* consume this library and add only what is specific to
container orchestration. See [End State](#end-state-k8siogeneric-controlplane)
for the package layout, its position in the staging dependency graph and what
stays in `k/k`. A split into `-apiserver` and `-controllers` repositories was
considered and is discussed under [Alternatives](#alternatives).

## Motivation

A working kube-based control plane is more than just an apiserver component
built on `k/apiserver`. It includes standard resources (depending on context
namespaces, CRDs, RBAC, secrets, configmaps), and standard controllers (think 
of garbage collection, namespace deletion, etc.). *kube-apiserver* today is a
bundle of those resources with container orchestration, *kube-controller-manager* 
equally for the corresponding controllers.

Separating the generic parts from container orchestration will allow new 
use-cases building upon `k/apimachinery` and `k/apiserver`, while keeping a 
unified codebase and ecosystem, and by improving the factoring of 
*kube-apiserver* for easier maintenance due to less complexity by clear layering.

### Goals

- As always: every PR transforms a working system into a working system, and 
  PRs are of manageable size.
- Improve factoring of *kube-apiserver* through layering on-top of 
  `k/generic-controlplane`, reducing complexity through more explicit structure
  and reduction of code in `k/k`.
- `k/generic-controlplane` will provide
  - a `sample-generic-controlplane` binary
  - a modular, further customizable (in code) library suitable to build a 
    working kube-based control plane without vendoring k/k.
- `k/generic-controlplane` will (optionally) include the ability to define 
  resources by CustomResourceDefinition objects.
- `k/generic-controlplane` will be able to (optionally) delegate handling of 
  some kinds of objects to another server, as directed by APIService objects.
- `k/generic-controlplane` will allow customization (in code) of which generic
  (native) resources like secrets, configmaps, admission webhooks, RBAC, etc. 
  are served.
- `k/generic-controlplane` will not include the definitions of the resources in 
  Kubernetes for the management of containerized workloads.  For example, the 
  excluded resources include: nodes, pods, daemonsets, ingresses, services, 
  persistentvolumes.
- `k/generic-controlplane` as a library will be agnostic to being used in separate 
  binaries or in an all-in-one binary, both in a *hyperkube*-like subcommand way, 
  and in an all-in-one *k3s* like way.

### Non-Goals

- provide and ship a de-facto standard, full-featured generic-controlplane binary:
  
  i.e. this is clearly a library approach and consumer projects will define a 
  feature set of a control plane. There is no new deliverable beyond a staging 
  repository with a library and a sample binary only, with clear limited scope 
  of demonstrating plumbing.
- change anything noticeable to the user for existing binaries.
- change compatibility guarantees of (server-side) staging repositories
- create `k/kube-apiserver` or anything similar, although this work can lead the
  path by defining package structures suitable for `k/kube-apiserver`.
- keep old import paths working for out-of-tree importers of moved packages.
  `k8s.io/kubernetes` is not a supported library.
- remove the process-global scheme (`legacyscheme`) or the process-global
  feature gate. The library keeps today's model.

## Proposal

The desired outcome is a useful new library, while of course keeping everything 
working during iterative development. Success will be measured by community 
members saying that the new library is useful to them.

### User Stories (Optional)

<!--
Detail the things that people will be able to do if this KEP is implemented.
Include as much detail as possible so that people can understand the "how" of
the system. The goal here is to make this feel real for users without getting
bogged down.
-->

#### Story 1

Project *kube-hyper-mini* wants to maintain a main program that bundles
1. the subset of *kube-apiserver* that is not concerned with the management of 
   containerized workloads, 
2. a single-member etcd cluster, and 
3. the subset of *kube-controller-manager* that is not concerned with the 
   management of containerized workloads. This makes a convenient platform for 
   hosting kube-style APIs defined by CRDs and/or resources served by their own 
   extension apiserver.  They use `k/generic-controlplane` to get part (1).

#### Story 2

Project *kube-core* recognizes that the three parts of kube-hyper-mini scale out
differently, and wants instead to maintain a main program that is just the 
desired subset of *kube-apiserver*.  Their main program is very little more than 
a use of `k/generic-controlplane`.

### Notes/Constraints/Caveats (Optional)

<!--
What are the caveats to the proposal?
What are some important details that didn't come across above?
Go in to as much detail as necessary here.
This might be a good place to talk about core concepts and how they relate.
-->

- `k/generic-controlplane` is a server-side staging repository like
  `k/apiserver`. It is published with every Kubernetes release, but its Go API
  carries no stability guarantee beyond that of `k/apiserver`.
- A working end-to-end prototype of the end state exists. It was used to
  validate the layout and the dependency closure described below: kube-apiserver
  and kube-controller-manager build on the library, and a staging sample with
  embedded-etcd integration tests runs. The code is upstreamed in the steps of
  the [Implementation Plan](#implementation-plan).

### Risks and Mitigations

- This KEP is about code refactoring introducing another layer to the staging 
  repositories that kube-apiserver and kube-controller-manager are built from.
  With every code refactoring there is risk of bugs. The mitigation are small,
  easy reviewable “obvious” PRs, iteratively moving from the old to the new 
  structure.
- *Churn and rebase cost.* Several hundred files move. Open PRs touching them
  have to rebase. Mitigation: one group or package family per PR, pure moves
  separated from semantic changes, and moves timed early in a release cycle.
- *Backports.* Fixes to moved code cannot be cherry-picked mechanically to
  release branches that still have the old paths. Mitigation: no move happens
  after code freeze, and authors of moves help with path-adjusted backports
  for the supported release branches.
- *Reviewer load.* Moves touch code owned by SIG API Machinery and SIG Auth.
  Mitigation: OWNERS files move with the code, and security-sensitive packages
  (authentication, service account tokens, RBAC) move in dedicated PRs
  reviewed by SIG Auth.
- *Downstream breakage.* Projects importing `k8s.io/kubernetes` packages see
  import paths disappear. Mitigation: release notes list the old and new paths
  per release. The new paths are published and usable without vendoring `k/k`.
- *Silent divergence in split API groups.* Core and certificates are partly
  in the library and partly in `k/k`. Mitigation: `k/k` install packages are
  supersets of the library ones, and tests compare native-only and full scheme
  behavior (see [Split API Groups](#split-api-groups-core-and-certificates)).

## Design Details

![Staging repository dependencies](./staging-repos.svg)

### End State: k8s.io/generic-controlplane

One new staging repository, `staging/src/k8s.io/generic-controlplane`,
published as `k8s.io/generic-controlplane` and marked `library: true` in
`staging/publishing/rules.yaml`.

#### Package Layout

```
k8s.io/generic-controlplane
├── pkg/apis/                   internal types, conversion, defaulting, validation,
│   │                           fuzzers and install packages of the native API groups
│   ├── legacyscheme/           the process-wide Scheme/Codecs (k/k aliases it)
│   └── <group>/...             see "Native Resource Set"
├── pkg/apiserver/
│   ├── options/                Options, flags, validation, completion;
│   │                           authentication options; native authorization options
│   ├── server/                 generic config/server construction, CRD and
│   │                           aggregator composition, storage provider list
│   ├── registry/               REST storage of the native resources, printers,
│   │                           storage factory configuration
│   ├── admission/              admission initializers, exclusion list,
│   │                           certificates admission plugins
│   ├── authentication/         authenticator factory, service account tokens
│   │                           (incl. external JWT signer), bootstrap tokens
│   ├── authorization/          RBAC authorizer, authorization mode names
│   └── routes/                 logs and OIDC discovery routes
├── pkg/controllers/
│   ├── garbagecollection/      used by kube-controller-manager
│   ├── namespacedeletion/      used by kube-controller-manager
│   └── ...                     apiserver-internal controllers (system namespaces,
│                               identity lease GC, coordinated leader election,
│                               cluster authentication trust, CRD registration,
│                               legacy token tracking)
├── pkg/features/               feature gates owned by the code in this repository
├── pkg/generated/openapi/      OpenAPI definitions of the native types
├── cmd/sample-generic-controlplane/
└── test/integration/           embedded-etcd tests of the sample composition
```

`pkg/controllers` does not import `pkg/apis` or `pkg/apiserver`. This keeps a
later split into two repositories mechanically possible.

#### Dependency Position

`k/generic-controlplane` sits between the generic server libraries and
`k/k`. The [diagram](./staging-repos.svg) leaves out the server libraries it
composes.

- It depends on `k8s.io/api`, `k8s.io/apimachinery`, `k8s.io/apiserver`,
  `k8s.io/client-go`, `k8s.io/component-base`, `k8s.io/component-helpers`,
  `k8s.io/apiextensions-api`, `k8s.io/apiextensions-apiserver`,
  `k8s.io/kube-aggregator`, `k8s.io/controller-manager`,
  `k8s.io/cluster-bootstrap`, `k8s.io/externaljwt`, `k8s.io/kube-openapi`,
  `k8s.io/klog` and `k8s.io/utils`.
- Nothing in it imports `k8s.io/kubernetes`. `staging/publishing/import-restrictions.yaml`
  enforces this, and so does the publishing bot. No other staging repository
  imports it.
- Consumers: *kube-apiserver* and *kube-controller-manager* in `k/k`, and
  downstream generic control planes, which import it without vendoring `k/k`.

#### What Stays in k8s.io/kubernetes

Everything that is about container orchestration, plus Kubernetes' policy on
top of the generic mechanisms:

- workload API groups and kinds: apps, batch, autoscaling, policy, networking,
  discovery, node, scheduling, storage, resource, the workload kinds of the core
  group (pods, nodes, services, endpoints, persistent volumes and claims,
  replication controllers, limit ranges, pod templates, component statuses), and
  `PodCertificateRequest` in certificates.k8s.io. Their internal types,
  registries and printers stay too.
- the authorization modes beyond RBAC: Node authorizer, webhook, ABAC,
  structured authorization configuration and its reloading. Also the
  Kubernetes RBAC bootstrap policy.
- workload admission plugins, e.g. NodeRestriction, ServiceAccount, LimitRanger,
  PodSecurity, and the workload quota evaluators.
- resolution of Pod and Node bound service account tokens. The token
  machinery lives in the library and looks up pods and nodes through getters
  that kube-apiserver injects. Without them, a generic control plane rejects
  Pod/Node bindings.
- apiserver-internal controllers that need workload resources (kubernetes
  service, service CIDR, endpoint and peer endpoint reconcilers, mixed-version
  peer proxy).
- all kube-controller-manager controllers except garbage collection and
  namespace deletion.

### Native Resource Set

| Group | Resources served by the library |
| --- | --- |
| core (`""`) | namespaces, secrets, configmaps, serviceaccounts (incl. `token`), events, resourcequotas |
| admissionregistration.k8s.io | all |
| internal.apiserver.k8s.io | storageversions |
| authentication.k8s.io | all |
| authorization.k8s.io | all |
| certificates.k8s.io | certificatesigningrequests, clustertrustbundles |
| coordination.k8s.io | all |
| events.k8s.io | all |
| flowcontrol.apiserver.k8s.io | all |
| rbac.authorization.k8s.io | all |
| storagemigration.k8s.io | all |
| apiextensions.k8s.io, apiregistration.k8s.io | optional, via `k8s.io/apiextensions-apiserver` and `k8s.io/kube-aggregator` |

All versions served by kube-apiserver today are kept, and enablement still
follows `--runtime-config` and feature gates. Versioned workload types from
`k8s.io/api` may be used as client data (e.g. the namespace deleter deletes
pods first if pods are served), but the library never serves or stores them.

### Layering kube-apiserver on the Library

kube-apiserver and kube-controller-manager become thin layers on the library
and do not copy library code. The library offers a small set of extension
points through which kube-apiserver adds what is specific to Kubernetes:

- its admission plugins and authorization modes (Node, webhook, ABAC,
  structured authorization configuration),
- storage and OpenAPI configuration and quota evaluators for the workload
  resources,
- additional REST storage within native groups, e.g. `PodCertificateRequest`
  in certificates.k8s.io and the Kubernetes RBAC bootstrap policy,
- the Kubernetes-specific APIs and apiserver-internal controllers, as
  `controlplane.Instance` does today.

kube-controller-manager runs the library's garbage collector and namespace
controller with its own configuration and wiring. The library ships a native
default for every extension point, used by `cmd/sample-generic-controlplane`.
The exact Go API is settled in code review.

### Split API Groups (core and certificates)

Core and certificates.k8s.io mix native and workload kinds and are split by
kind. The library owns the internal types of the native kinds. `k/k` keeps the
workload kinds and aliases the native ones, so there is one Go type per kind
and `k/k` code compiles unchanged. External types in `k8s.io/api` do not
change. Code generation (conversion, defaulting, validation, OpenAPI) is
extended to produce the native subset for the library. Until generator support
lands, hand-maintained registration is guarded by tests against the generated
full registration.

### Scheme and Feature Gates

The process-wide scheme (`legacyscheme`) and the feature gates of moved code
become library-owned. `k/k` aliases and re-exports them, so flags, the
versioned feature list and its verification do not change.

### Moved Packages

A package that moves is deleted from `k/k` in the same PR, and in-tree
callers import the new path. Nothing is left behind for out-of-tree importers.
The only aliases in `k/k` are in the split API groups, where native and
workload kinds share one package and the aliases spare the in-tree users of
the native kinds a rewrite. Release notes list the moved import paths.

### Tooling

Publishing-bot rules, import restrictions, code generation and API
verification scripts are extended to the new repository. `go.mod`, `go.work`
and `vendor/` are regenerated with the usual scripts.

### Implementation Plan

The in-place split of kube-apiserver (`cmd/kube-apiserver`,
`pkg/kubeapiserver`, `pkg/controlplane`) is done (see
[Implementation History](#implementation-history)).
`pkg/controlplane/apiserver/samples/generic` and
`TestGenericControlplaneStartUp` exercise it without workload APIs.
kube-controller-manager needs no in-place split, because its generic
controllers move as whole packages.

The remaining work is mostly moving code. We expect about ten PRs over
several releases, with one or more PRs per step below. Each PR leaves `k/k`
building, regenerated and green, does not depend on later PRs, and keeps code
moves separate from semantic changes.

1. **Tooling.** Generator support for split groups (native conversion pass,
   subset registration for defaulting and validation, native OpenAPI
   selection) and verify scripts. No generated output changes.
2. **Repository bootstrap.** Module skeleton, OWNERS, SECURITY_CONTACTS,
   publishing rules and import restrictions, coordinated with repository
   provisioning (see [Infrastructure Needed](#infrastructure-needed-optional)).
   It carries one dependency-free package with a `k/k` consumer (e.g. the
   system namespaces controller), following the cri-client and
   component-helpers precedents.
3. **Scheme, feature gates, split groups.** `legacyscheme` and the library-owned
   gates move. Core and certificates are split into library and `k/k` parts.
4. **Leaf API groups**, moved whole, one or a few per PR: coordination,
   events, apiserverinternal, storagemigration, flowcontrol, admission,
   admissionregistration, authentication, authorization, rbac.
5. **Registries** of these groups, plus printers and storage factory
   configuration.
6. **Authentication and authorization**: authenticator factory, service account
   tokens, bootstrap tokens, RBAC authorizer. Reviewed by SIG Auth.
7. **Controllers**: apiserver-internal controllers, then garbage collection and
   namespace deletion, with kube-controller-manager switched over.
8. **Options and server layering**: the extension points above, admission
   initializers, CRD and aggregator composition.
   kube-apiserver becomes the thin layer described above.
9. **Sample and tests**: `cmd/sample-generic-controlplane` and the staging
   integration tests. The `k/k` sample is folded into it.

### Open Questions

- **Samples.** Keep one sample in staging and point `TestGenericControlplaneStartUp`
  at it, or keep the `k/k` sample as a test fixture for "Kubernetes on the library"?
- **Process-global state.** Is the shared `legacyscheme` and import-time
  feature gate registration acceptable for the library long-term (the
  Non-Goal above), or should we commit to a follow-up?
- **Quota.** Serve `resourcequotas` natively with object-count quota (generic
  admission plugin plus a quota controller in the library), or drop them from
  the native set?
- **Controller set.** Garbage collection and namespace deletion are in. Should
  the "default" service account, root CA publisher and CSR cleaner
  controllers follow?
- **OpenAPI selection.** Use a selection step over the canonical output, or
  type selection in `openapi-gen`?
- **Repository name.** `k8s.io/generic-controlplane` is assumed throughout.

### Test Plan

<!--
**Note:** *Not required until targeted at a release.*
The goal is to ensure that we don't accept enhancements with inadequate testing.

All code is expected to have adequate tests (eventually with coverage
expectations). Please adhere to the [Kubernetes testing guidelines][testing-guidelines]
when drafting this test plan.

[testing-guidelines]: https://git.k8s.io/community/contributors/devel/sig-testing/testing.md
-->

[x] I/we understand the owners of the involved components may require updates to
existing tests to make this code solid enough prior to committing the changes necessary
to implement this enhancement.

This KEP changes code organization, not behavior. The main regression signal
is the existing kube-apiserver and kube-controller-manager test suites, which
stay unchanged and must stay green after every PR. New tests cover the new
boundary: the native-only composition and the split API groups.

##### Prerequisite testing updates

<!--
Based on reviewers feedback describe what additional tests need to be added prior
implementing this enhancement to ensure the enhancements have also solid foundations.
-->

Before or together with the step that needs them:

- Round-trip and fuzz tests per native API group against a scheme built only
  from library install packages, plus a check that this scheme contains no
  workload kinds.
- For split groups: a test that a `k/k` install package alone yields a scheme
  that round-trips all kinds of the group (native and workload), and a test
  that defaulting and validation of native kinds agree between the native-only
  and the full scheme.
- `TestGenericControlplaneStartUp` (`test/integration/controlplane`) remains
  the end-to-end guard of the generic plumbing during the series. It is not
  duplicated.

##### Unit tests

<!--
In principle every added code should have complete unit test coverage, so providing
the exact set of tests will not bring additional value.
However, if complete unit test coverage is not possible, explain the reason of it
together with explanation why this is acceptable.
-->

<!--
Additionally, for Alpha try to enumerate the core package you will be touching
to implement this enhancement and provide the current unit coverage for those
in the form of:
- <package>: <date> - <current test coverage>
The data can be easily read from:
https://testgrid.k8s.io/sig-testing-canaries#ci-kubernetes-coverage-unit

This can inform certain test coverage improvements that we want to do before
extending the production code to implement this enhancement.
-->

Unit tests move with the code they test. Each move PR records the coverage of
the moved packages before and after the move, and coverage must not drop.
Packages with the largest moves, as tracked on
[ci-kubernetes-coverage-unit](https://testgrid.k8s.io/sig-testing-canaries#ci-kubernetes-coverage-unit):

- `k8s.io/kubernetes/pkg/controlplane/apiserver/...` → `k8s.io/generic-controlplane/pkg/apiserver/{options,server}`
- `k8s.io/kubernetes/pkg/apis/{admissionregistration,authentication,authorization,coordination,events,flowcontrol,rbac,storagemigration,...}` → `k8s.io/generic-controlplane/pkg/apis/...`
- `k8s.io/kubernetes/pkg/registry/...` (native groups) → `k8s.io/generic-controlplane/pkg/apiserver/registry/...`
- `k8s.io/kubernetes/pkg/serviceaccount`, `pkg/kubeapiserver/authenticator`, `plugin/pkg/auth/authorizer/rbac` → `k8s.io/generic-controlplane/pkg/apiserver/{authentication,authorization}/...`
- `k8s.io/kubernetes/pkg/controller/{garbagecollector,namespace}` → `k8s.io/generic-controlplane/pkg/controllers/{garbagecollection,namespacedeletion}`

Registry tests that need etcd keep using the embedded etcd test server in
the new repository.

##### Integration tests

<!--
Integration tests are contained in k8s.io/kubernetes/test/integration.
Integration tests allow control of the configuration parameters used to start the binaries under test.
This is different from e2e tests which do not allow configuration of parameters.
Doing this allows testing non-default options and multiple different and potentially conflicting command line options.
-->

<!--
This question should be filled when targeting a release.
For Alpha, describe what tests will be added to ensure proper quality of the enhancement.

For Beta and GA, add links to added tests together with links to k8s-triage for those tests:
https://storage.googleapis.com/k8s-triage/index.html
-->

- Unchanged, as regression signal: all of `test/integration` in `k/k`, in
  particular `test/integration/controlplane` (incl. `TestGenericControlplaneStartUp`),
  `test/integration/apiserver`, `test/integration/auth`,
  `test/integration/serviceaccount`, `test/integration/garbagecollector` and
  `test/integration/namespace`.
- New: `k8s.io/generic-controlplane/test/integration` runs the sample
  composition against embedded etcd. It covers native CRUD, CRDs and
  aggregation each on and off, garbage collection, and namespace deletion. It is
  added to the `pull-kubernetes-integration` job together with the sample.

##### e2e tests

<!--
This question should be filled when targeting a release.
For Alpha, describe what tests will be added to ensure proper quality of the enhancement.

For Beta and GA, add links to added tests together with links to k8s-triage for those tests:
https://storage.googleapis.com/k8s-triage/index.html

We expect no non-infra related flakes in the last month as a GA graduation criteria.
-->

No new e2e tests: there is no user-visible behavior to test. The existing e2e
and conformance suites of kube-apiserver and kube-controller-manager are the
regression signal and must stay green after every PR.

### Graduation Criteria

<!--
**Note:** *Not required until targeted at a release.*

Define graduation milestones.

These may be defined in terms of API maturity, [feature gate] graduations, or as
something else. The KEP should keep this high-level with a focus on what
signals will be looked at to determine graduation.

Consider the following in developing the graduation criteria for this enhancement:
- [Maturity levels (`alpha`, `beta`, `stable`)][maturity-levels]
- [Feature gate][feature gate] lifecycle
- [Deprecation policy][deprecation-policy]

Clearly define what graduation means by either linking to the [API doc
definition](https://kubernetes.io/docs/concepts/overview/kubernetes-api/#api-versioning)
or by redefining what graduation means.

In general we try to use the same stages (alpha, beta, GA), regardless of how the
functionality is accessed.

[feature gate]: https://git.k8s.io/community/contributors/devel/sig-architecture/feature-gates.md
[maturity-levels]: https://git.k8s.io/community/contributors/devel/sig-architecture/api_changes.md#alpha-beta-and-stable-versions
[deprecation-policy]: https://kubernetes.io/docs/reference/using-api/deprecation-policy/

Below are some examples to consider, in addition to the aforementioned [maturity levels][maturity-levels].

#### Alpha

- Feature implemented behind a feature flag
- Initial e2e tests completed and enabled

#### Beta

- Gather feedback from developers and surveys
- Complete features A, B, C
- Additional tests are in Testgrid and linked in KEP

#### GA

- N examples of real-world usage
- N installs
- More rigorous forms of testing—e.g., downgrade tests and scalability tests
- Allowing time for feedback

**Note:** Generally we also wait at least two releases between beta and
GA/stable, because there's no opportunity for user feedback, or even bug reports,
in back-to-back releases.

**For non-optional features moving to GA, the graduation criteria must include
[conformance tests].**

[conformance tests]: https://git.k8s.io/community/contributors/devel/sig-architecture/conformance-tests.md

#### Deprecation

- Announce deprecation and support policy of the existing flag
- Two versions passed since introducing the functionality that deprecates the flag (to address version skew)
- Address feedback on usage/changed behavior, provided on GitHub issues
- Deprecate the flag
-->

There is no feature gate and no user-visible behavior change, so the usual
alpha/beta stages don't apply. Intermediate releases ship a working subset of
the moves.

#### Stable

The KEP is `implemented` when:

- `k8s.io/generic-controlplane` is published by the publishing bot and tagged
  with Kubernetes releases.
- The packages listed in [Package Layout](#package-layout) live in the new
  repository. *kube-apiserver* and *kube-controller-manager* consume them, and
  no copy is left in `k/k`.
- `cmd/sample-generic-controlplane` and the staging integration tests run in
  presubmit CI.
- The open questions above are resolved and recorded in this KEP.

#### Deprecation

Nothing is deprecated. Moved import paths are listed in release notes (see
[Moved Packages](#moved-packages)).

### Upgrade / Downgrade Strategy

<!--
If applicable, how will the component be upgraded and downgraded? Make sure
this is in the test plan.

Consider the following in developing an upgrade/downgrade strategy for this
enhancement:
- What changes (in invocations, configurations, API use, etc.) is an existing
  cluster required to make on upgrade, in order to maintain previous behavior?
- What changes (in invocations, configurations, API use, etc.) is an existing
  cluster required to make on upgrade, in order to make use of the enhancement?
-->

Not applicable. Flags, APIs, storage encoding and behavior of
kube-apiserver and kube-controller-manager don't change.

### Version Skew Strategy

<!--
If applicable, how will the component handle version skew with other
components? What are the guarantees? Make sure this is in the test plan.

Consider the following in developing a version skew strategy for this
enhancement:
- Does this enhancement involve coordinating behavior in the control plane and
  in the kubelet? How does an n-2 kubelet without this feature available behave
  when this feature is used?
- Will any other components on the node change? For example, changes to CSI,
  CRI or CNI may require updating that component before the kubelet.
-->

Not applicable. Nothing on the wire or in etcd changes.

## Production Readiness Review Questionnaire

<!--

Production readiness reviews are intended to ensure that features merging into
Kubernetes are observable, scalable and supportable; can be safely operated in
production environments, and can be disabled or rolled back in the event they
cause increased failures in production. See more in the PRR KEP at
https://git.k8s.io/enhancements/keps/sig-architecture/1194-prod-readiness.

The production readiness review questionnaire must be completed and approved
for the KEP to move to `implementable` status and be included in the release.

In some cases, the questions below should also have answers in `kep.yaml`. This
is to enable automation to verify the presence of the review, and to reduce review
burden and latency.

The KEP must have a approver from the
[`prod-readiness-approvers`](http://git.k8s.io/enhancements/OWNERS_ALIASES)
team. Please reach out on the
[#prod-readiness](https://kubernetes.slack.com/archives/CPNHUMN74) channel if
you need any help or guidance.
-->

### Feature Enablement and Rollback

There will be no changes to system behavior. The typical alpha/beta/GA stages 
and requirements do not apply as this KEP proposed code moves of existing code, 
without changing its alpha/beta/GA status.

###### How can this feature be enabled / disabled in a live cluster?

<!--
Pick one of these and delete the rest.

Documentation is available on [feature gate lifecycle] and expectations, as
well as the [existing list] of feature gates.

[feature gate lifecycle]: https://git.k8s.io/community/contributors/devel/sig-architecture/feature-gates.md
[existing list]: https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/
-->

- [ ] Feature gate (also fill in values in `kep.yaml`)
  - Feature gate name:
  - Components depending on the feature gate:
- [x] Other
  - Describe the mechanism: Does not apply. This is a code move of existing code
    without functional changes.

###### Does enabling the feature change any default behavior?

<!--
Any change of default behavior may be surprising to users or break existing
automations, so be extremely careful here.
-->

No.

###### Can the feature be disabled once it has been enabled (i.e. can we roll back the enablement)?

<!--
Describe the consequences on existing workloads (e.g., if this is a runtime
feature, can it break the existing applications?).

Feature gates are typically disabled by setting the flag to `false` and
restarting the component. No other changes should be necessary to disable the
feature.

NOTE: Also set `disable-supported` to `true` or `false` in `kep.yaml`.
-->

Not applicable. There is nothing to enable. A regression caused by a move is fixed like any other bug, or the move is reverted.

###### What happens if we reenable the feature if it was previously rolled back?

Not applicable.

###### Are there any tests for feature enablement/disablement?

<!--
The e2e framework does not currently support enabling or disabling feature
gates. However, unit tests in each component dealing with managing data, created
with and without the feature, are necessary. At the very least, think about
conversion tests if API types are being modified.

Additionally, for features that are introducing a new API field, unit tests that
are exercising the `switch` of feature gate itself (what happens if I disable a
feature gate after having objects written with the new field) are also critical.
You can take a look at one potential example of such test in:
https://github.com/kubernetes/kubernetes/pull/97058/files#diff-7826f7adbc1996a05ab52e3f5f02429e94b68ce6bce0dc534d1be636154fded3R246-R282
-->

Not applicable. The existing unit, integration and e2e tests of kube-apiserver and kube-controller-manager stay unchanged and must pass after every PR.

### Rollout, Upgrade and Rollback Planning

<!--
This section must be completed when targeting beta to a release.
-->

Not applicable. This KEP moves existing code; it does not add, change or remove behavior of any component.

###### How can a rollout or rollback fail? Can it impact already running workloads?

<!--
Try to be as paranoid as possible - e.g., what if some components will restart
mid-rollout?

Be sure to consider highly-available clusters, where, for example,
feature flags will be enabled on some API servers and not others during the
rollout. Similarly, consider large clusters and how enablement/disablement
will rollout across nodes.
-->

Not applicable. Binaries built from the moved code behave identically, and nothing in flags, APIs or etcd changes.

###### What specific metrics should inform a rollback?

<!--
What signals should users be paying attention to when the feature is young
that might indicate a serious problem?
-->

Not applicable. Metric names and labels are unchanged.

###### Were upgrade and rollback tested? Was the upgrade->downgrade->upgrade path tested?

<!--
Describe manual testing that was done and the outcomes.
Longer term, we may want to require automated upgrade/rollback tests, but we
are missing a bunch of machinery and tooling and can't do that now.
-->

Not applicable. Existing upgrade/downgrade CI covers kube-apiserver and kube-controller-manager unchanged.

###### Is the rollout accompanied by any deprecations and/or removals of features, APIs, fields of API types, flags, etc.?

<!--
Even if applying deprecation policies, they may still surprise some users.
-->

No. Only Go import paths inside `k8s.io/kubernetes` change, which is not a supported library.

### Monitoring Requirements

<!--
This section must be completed when targeting beta to a release.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.
-->

Not applicable. This KEP moves existing code; it does not add, change or remove behavior of any component.

###### How can an operator determine if the feature is in use by workloads?

<!--
Ideally, this should be a metric. Operations against the Kubernetes API (e.g.,
checking if there are objects with field X set) may be a last resort. Avoid
logs or events for this purpose.
-->

Not applicable.

###### How can someone using this feature know that it is working for their instance?

<!--
For instance, if this is a pod-related feature, it should be possible to determine if the feature is functioning properly
for each individual pod.
Pick one more of these and delete the rest.
Please describe all items visible to end users below with sufficient detail so that they can verify correct enablement
and operation of this feature.
Recall that end users cannot usually observe component logs or access metrics.
-->

Not applicable.

###### What are the reasonable SLOs (Service Level Objectives) for the enhancement?

<!--
This is your opportunity to define what "normal" quality of service looks like
for a feature.

It's impossible to provide comprehensive guidance, but at the very
high level (needs more precise definitions) those may be things like:
  - per-day percentage of API calls finishing with 5XX errors <= 1%
  - 99% percentile over day of absolute value from (job creation time minus expected
    job creation time) for cron job <= 10%
  - 99.9% of /health requests per day finish with 200 code

These goals will help you determine what you need to measure (SLIs) in the next
question.
-->

Not applicable. Existing SLOs are unchanged.

###### What are the SLIs (Service Level Indicators) an operator can use to determine the health of the service?

<!--
Pick one more of these and delete the rest.
-->

Not applicable.

###### Are there any missing metrics that would be useful to have to improve observability of this feature?

<!--
Describe the metrics themselves and the reasons why they weren't added (e.g., cost,
implementation difficulties, etc.).
-->

No.

### Dependencies

<!--
This section must be completed when targeting beta to a release.
-->

The new repository has no runtime dependencies beyond those of the code it contains. Its build dependencies are listed in [Dependency Position](#dependency-position).

###### Does this feature depend on any specific services running in the cluster?

<!--
Think about both cluster-level services (e.g. metrics-server) as well
as node-level agents (e.g. specific version of CRI). Focus on external or
optional services that are needed. For example, if this feature depends on
a cloud provider API, or upon an external software-defined storage or network
control plane.

For each of these, fill in the following—thinking about running existing user workloads
and creating new ones, as well as about cluster-level services (e.g. DNS):
  - [Dependency name]
    - Usage description:
      - Impact of its outage on the feature:
      - Impact of its degraded performance or high-error rates on the feature:
-->

No.

### Scalability

<!--
For alpha, this section is encouraged: reviewers should consider these questions
and attempt to answer them.

For beta, this section is required: reviewers must answer these questions.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.
-->

Not applicable. This KEP moves existing code; it does not add, change or remove behavior of any component.

###### Will enabling / using this feature result in any new API calls?

<!--
Describe them, providing:
  - API call type (e.g. PATCH pods)
  - estimated throughput
  - originating component(s) (e.g. Kubelet, Feature-X-controller)
Focusing mostly on:
  - components listing and/or watching resources they didn't before
  - API calls that may be triggered by changes of some Kubernetes resources
    (e.g. update of object X triggers new updates of object Y)
  - periodic API calls to reconcile state (e.g. periodic fetching state,
    heartbeats, leader election, etc.)
-->

No.

###### Will enabling / using this feature result in introducing new API types?

<!--
Describe them, providing:
  - API type
  - Supported number of objects per cluster
  - Supported number of objects per namespace (for namespace-scoped objects)
-->

No. Existing API types change their Go package location only.

###### Will enabling / using this feature result in any new calls to the cloud provider?

<!--
Describe them, providing:
  - Which API(s):
  - Estimated increase:
-->

No.

###### Will enabling / using this feature result in increasing size or count of the existing API objects?

<!--
Describe them, providing:
  - API type(s):
  - Estimated increase in size: (e.g., new annotation of size 32B)
  - Estimated amount of new objects: (e.g., new Object X for every existing Pod)
-->

No.

###### Will enabling / using this feature result in increasing time taken by any operations covered by existing SLIs/SLOs?

<!--
Look at the [existing SLIs/SLOs].

Think about adding additional work or introducing new steps in between
(e.g. need to do X to start a container), etc. Please describe the details.

[existing SLIs/SLOs]: https://git.k8s.io/community/sig-scalability/slos/slos.md#kubernetes-slisslos
-->

No.

###### Will enabling / using this feature result in non-negligible increase of resource usage (CPU, RAM, disk, IO, ...) in any components?

<!--
Things to keep in mind include: additional in-memory state, additional
non-trivial computations, excessive access to disks (including increased log
volume), significant amount of data sent and/or received over network, etc.
This through this both in small and large cases, again with respect to the
[supported limits].

[supported limits]: https://git.k8s.io/community//sig-scalability/configs-and-limits/thresholds.md
-->

No.

###### Can enabling / using this feature result in resource exhaustion of some node resources (PIDs, sockets, inodes, etc.)?

<!--
Focus not just on happy cases, but primarily on more pathological cases
(e.g. probes taking a minute instead of milliseconds, failed pods consuming resources, etc.).
If any of the resources can be exhausted, how this is mitigated with the existing limits
(e.g. pods per node) or new limits added by this KEP?

Are there any tests that were run/should be run to understand performance characteristics better
and validate the declared limits?
-->

No.

### Troubleshooting

<!--
This section must be completed when targeting beta to a release.

For GA, this section is required: approvers should be able to confirm the
previous answers based on experience in the field.

The Troubleshooting section currently serves the `Playbook` role. We may consider
splitting it into a dedicated `Playbook` document (potentially with some monitoring
details). For now, we leave it here.
-->

Not applicable. This KEP moves existing code; it does not add, change or remove behavior of any component.

###### How does this feature react if the API server and/or etcd is unavailable?

Not applicable.

###### What are other known failure modes?

<!--
For each of them, fill in the following information by copying the below template:
  - [Failure mode brief description]
    - Detection: How can it be detected via metrics? Stated another way:
      how can an operator troubleshoot without logging into a master or worker node?
    - Mitigations: What can be done to stop the bleeding, especially for already
      running user workloads?
    - Diagnostics: What are the useful log messages and their required logging
      levels that could help debug the issue?
      Not required until feature graduated to beta.
    - Testing: Are there any tests for failure mode? If not, describe why.
-->

None beyond those of the moved code, which are unchanged.

###### What steps should be taken if SLOs are not being met to determine the problem?

Not applicable.

## Implementation History

<!--
Major milestones in the lifecycle of a KEP should be tracked in this section.
Major milestones might include:
- the `Summary` and `Motivation` sections being merged, signaling SIG acceptance
- the `Proposal` section being merged, signaling agreement on a proposed design
- the date implementation started
- the first Kubernetes release where an initial version of the KEP was available
- the version of Kubernetes where the KEP graduated to general availability
- when the KEP was retired or superseded
-->

- 2023-06-14: KEP merged as `provisional` ([kubernetes/enhancements#4052](https://github.com/kubernetes/enhancements/pull/4052)).
- v1.28: in-place split of generic and Kubernetes-specific options and
  construction of kube-apiserver, e.g.
  [kubernetes#118379](https://github.com/kubernetes/kubernetes/pull/118379) and
  [kubernetes#118633](https://github.com/kubernetes/kubernetes/pull/118633).
- v1.31: "Step 1" to "Step 12" PRs split `pkg/controlplane` into a generic
  control plane and the Kubernetes-specific part, from
  [kubernetes#124551](https://github.com/kubernetes/kubernetes/pull/124551) to
  [kubernetes#124530](https://github.com/kubernetes/kubernetes/pull/124530),
  which added the generic sample and `TestGenericControlplaneStartUp`.
- 2026-11-27: tracking issue reopened.
- 2026-12: KEP updated with the end state, the design and the implementation
  plan, based on a working prototype; proposed as `implementable`.

## Drawbacks

<!--
Why should this KEP _not_ be implemented?
-->

- One more staging repository to publish, tag and keep within its import
  restrictions.
- Code that has been in `k8s.io/kubernetes` for many releases moves. This
  costs contributors muscle memory, git blame and backport convenience, and it
  breaks out-of-tree importers of the old paths.
- The split of core and certificates puts one API group into two Go modules.
  This is the main source of the new complexity (see
  [Split API Groups](#split-api-groups-core-and-certificates)).

## Alternatives

<!--
What other approaches did you consider, and why did you rule them out? These do
not need to be as detailed as the proposal, but should include enough
information to express the idea and why it was not acceptable.
-->

- **Two repositories** (`k8s.io/generic-controlplane-apiserver` and
  `-controllers`), as considered in the original version of this KEP. Not
  chosen: the controller part is small (garbage collection, namespace
  deletion), consumers want both (see the user stories), and every repository
  adds provisioning, publishing and OWNERS overhead. `pkg/controllers` does not
  import the apiserver packages, so a later split stays possible without
  breaking the layering.
- **Grow `k8s.io/apiserver`** with native API types, registries and
  controllers. Not chosen: `k8s.io/apiserver` is the generic server machinery
  used by every aggregated API server, and it does not own Kubernetes APIs.
  Adding them would grow the dependency footprint of all its consumers.
- **Status quo: downstreams vendor `k8s.io/kubernetes`.** This is what
  generic control plane projects do today. It requires `replace` directives
  for all staging repositories, has no API boundary, and drags in the
  workload code.
- **Separate schemes** for native and Kubernetes types instead of one shared
  `legacyscheme`. This is more invasive: every registry and install path takes
  a scheme, and identical types appear in two schemes. Deferred (see
  Non-Goals).

## Infrastructure Needed (Optional)

<!--
Use this section if you need things from the project/SIG. Examples include a
new subproject, repos requested, or GitHub details. Listing these here allows a
SIG to get the process for these resources started right away.
-->

- A new repository `kubernetes/generic-controlplane` (request in
  `kubernetes/org`), plus publishing-bot configuration and branch protection
  (`kubernetes/test-infra`), following the staging repository guide
  (approval by SIG Architecture and SIG API Machinery).
- An entry in `sigs.yaml` placing the repository under SIG API Machinery.
