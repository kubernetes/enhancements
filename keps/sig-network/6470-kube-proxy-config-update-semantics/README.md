# KEP-6470: Make the kube-proxy configuration file startup-only

<!-- toc -->
- [Release Signoff Checklist](#release-signoff-checklist)
- [Summary](#summary)
- [Motivation](#motivation)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Proposal](#proposal)
  - [User Stories](#user-stories)
  - [Notes, Constraints, and Caveats](#notes-constraints-and-caveats)
  - [Risks and Mitigations](#risks-and-mitigations)
- [Design Details](#design-details)
  - [Configuration update cases](#configuration-update-cases)
  - [Compatibility and migration](#compatibility-and-migration)
  - [Test Plan](#test-plan)
  - [Upgrade, Downgrade, and Version Skew](#upgrade-downgrade-and-version-skew)
- [Production Readiness Review Questionnaire](#production-readiness-review-questionnaire)
- [Drawbacks](#drawbacks)
- [Alternatives](#alternatives)
- [Implementation History](#implementation-history)
<!-- /toc -->

## Release Signoff Checklist

This KEP is provisional and is not targeting a release. The release checklist
will be completed after SIG Network accepts the proposal and a release
milestone is selected.

- [ ] (R) Enhancement issue in release milestone links to this KEP
- [ ] (R) KEP approvers approve status `implementable`
- [ ] (R) Design details are complete
- [ ] (R) Test plan is in place, with SIG Architecture and SIG Testing input
- [ ] (R) Production readiness review is complete and approved
- [ ] User-facing documentation and release note are prepared
- [ ] Implementation history and supporting links are current

## Summary

This KEP defines a deterministic lifecycle contract for the configuration file
passed to `kube-proxy` via `--config`: the file is read and validated at
startup only, and changes to it do not trigger process exit or in-place reload.

Today, `kube-proxy` installs an `fsnotify` watcher on the configuration file and
exits on `fsnotify.Write` or `fsnotify.Rename`, relying on a process supervisor
to restart it. This behavior is fragile and inconsistent: when a ConfigMap is
mounted as a projected volume, `kubelet` updates via symlink indirection
(`..data`) typically emit `Remove` and `Chmod` sequences rather than `Write` or
`Rename`. Adding `Remove` or `Chmod` triggers is explicitly rejected because it
couples node-level proxy exits to uncoordinated volume mutations without
readiness gating or rollout pacing.

To resolve the ambiguity cleanly, `kube-proxy` will transition to startup-only
configuration semantics after a deprecation period (subject to SIG Network and
deprecation-policy review, targeting a minimum 12-month window before removal
of the legacy direct-write exit). Existing `TestConfigChange` coverage must be
updated alongside removal so startup parsing, validation, and explicit restart
semantics remain tested.

## Motivation

`kube-proxy` does not support hot reload. Its existing watcher acts as an
event-driven exit hook, not a configuration-management mechanism.

In `kubernetes/kubernetes#132877` (reproduced on `kind` with server `v1.33.1`),
updating a ConfigMap mounted as a volume did not restart `kube-proxy` because
the observed events (`Remove`, `Chmod`) did not match the watcher's filter.
Patching `cmd/kube-proxy/app/options.go` to exit on `Remove` or `Chmod` is
unsafe: simultaneous symlink swaps across nodes can cause uncoordinated restarts
without rollout control or rollback safety. Conversely, keeping an undocumented
direct-write exit creates inconsistent behavior across filesystems, volume
types, and downstream patches.

Related references:
- `kubernetes/kubernetes#132877`
- `kubernetes/kubernetes#139204`
- `kubernetes/kubernetes#94022`
- [KEP-784](/keps/sig-network/784-kube-proxy-component-config)
- [kube-proxy command reference](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/#options)
- [ConfigMap volume updates](https://kubernetes.io/docs/tutorials/configuration/updating-configuration-via-a-configmap/)
- [DaemonSet rolling updates](https://kubernetes.io/docs/tasks/manage-daemon/update-daemon-set/)
- [Kubernetes deprecation policy](https://kubernetes.io/docs/reference/deprecation-policy/#deprecating-a-feature-or-behavior)
- [kubeadm kube-proxy reconfiguration](https://kubernetes.io/docs/tasks/administer-cluster/kubeadm/kubeadm-reconfigure/)

### Goals

- Establish startup-only semantics for `--config`: file edits never terminate
  or reload a running `kube-proxy` process.
- Eliminate filesystem-event coupling (`fsnotify` exit triggers) so behavior is
  deterministic across OSes, filesystems, and volume mount modes.
- Align updates with paced lifecycle management (DaemonSet `RollingUpdate` with
  versioned/immutable ConfigMaps where managed directly, or documented
  `kubeadm` reconfiguration + pod restart flows).
- Provide a clear deprecation path, warning logs, migration docs, and updated
  unit/integration tests.

### Non-Goals

- Implementing live, in-process reconfiguration of `kube-proxy`.
- Automatically restarting `kube-proxy` pods when a mutable ConfigMap changes.
- Changing the `kube-proxy` component configuration API, flags, or validation
  rules.
- Guaranteeing atomic cluster-wide restarts or zero-dataplane-impact reloads.
- Defining generic ConfigMap reload behavior for other Kubernetes components.

## Proposal

Steady-state contract:

1. `kube-proxy` reads and validates `--config` once at startup.
2. Subsequent changes to the file (in-place write, rename, removal, `chmod`,
   projected-volume swap) are ignored by the running process.
3. Operators apply changes via explicit process/pod replacement using their
   deployment's lifecycle manager:
   - **Direct DaemonSet management:** publish a new versioned or immutable
     ConfigMap, update the DaemonSet pod template reference, and roll out with
     `RollingUpdate`, readiness checks, and appropriate `maxUnavailable`.
   - **`kubeadm`-managed clusters:** follow the documented `kubeadm`
     reconfiguration flow (`kube-system/kube-proxy` ConfigMap + pod restart)
     and keep source configuration aligned for future upgrades.
   - **External supervisors / static deployments:** stage a complete file
     atomically, validate if tooling is available, and restart the service.

Deprecation and removal:

- **Deprecation phase:** retain the legacy watcher exit on triggering events,
  emit a clear deprecation warning (explicitly stating no reload/validation
  occurred), and document the migration path.
- **Removal phase:** remove the watcher and `fsnotify` exit logic after SIG
  Network sign-off and the applicable deprecation window (proposed minimum: 12
  months from announcement). No feature gate or dual runtime mode is added.

### User Stories

#### Paced cluster-wide configuration change

As a cluster operator, I want `kube-proxy` restarts to be governed by
DaemonSet rollout settings rather than uncoordinated filesystem events.

#### External kube-proxy lifecycle manager

As an operator managing `kube-proxy` outside a standard DaemonSet, I want
predictable startup-only behavior so my supervisor controls when restarts and
validation occur.

#### Configuration rollback

As an operator, I want to roll back a bad configuration by reverting the
referenced config/revision and restarting `kube-proxy` under existing rollout
controls.

#### Mutable ConfigMap consumer

As an operator editing a mutable ConfigMap, I want clear documentation that
editing the ConfigMap alone does not apply changes, plus explicit restart and
migration guidance.

### Notes, Constraints, and Caveats

- Editing a mutable ConfigMap does not trigger a DaemonSet rollout.
- `subPath` mounts do not receive normal projected-volume updates and require
  pod/process recreation anyway.
- Concurrent non-atomic writes can expose partial files if a restart happens
  mid-write; producers should write atomically or use versioned ConfigMaps.
- An invalid configuration causes startup failure on the replacement process;
  readiness probes, rollout pacing, and rollback artifacts (keeping the prior
  ConfigMap until rollout succeeds) remain essential.
- Multi-node rollouts are not atomic; mixed configurations can coexist during
  transitions.

### Risks and Mitigations

| Risk | Consequence | Mitigation |
| --- | --- | --- |
| Operators expect mutable ConfigMap edits to take effect | Config changes remain staged without applying | Document explicitly that edits require restart; recommend versioned ConfigMaps for DaemonSets |
| Automation relies on direct-write exit | Process stays on old config after removal | Deprecate with warning logs, migration docs, and `>= 12`-month notice prior to removal |
| Uncoordinated restarts on volume swaps | Simultaneous node disruption | Reject `fsnotify.Remove`/`Chmod` triggers; remove event-driven exits |
| Invalid config during rollout | Replacement pods fail startup | Validate before rollout where possible, keep prior revision, document rollback |
| Filesystem/OS differences in tests | Flaky or incomplete coverage | Test native update semantics per OS and projected-volume layouts on Linux |

## Design Details

### Configuration update cases

| Update case | Legacy behavior | Proposed steady-state behavior | Required coverage |
| --- | --- | --- | --- |
| Direct in-place write | May exit via watcher | Process keeps startup snapshot | Test no exit; docs on atomic staging |
| Atomic rename over path | May exit via watcher | Process keeps startup snapshot; restart reads new file | Process test for rename + restart |
| Mutable ConfigMap projected volume | Often no-op (`Remove`/`Chmod`) | Process keeps startup snapshot | Linux projected-volume integration test |
| ConfigMap mounted with `subPath` | No projected update | Process keeps startup snapshot | Docs on pod recreation |
| Versioned/immutable ConfigMap + DaemonSet update | Rollout via template change | Replacement pods load new version | Multi-node / e2e rollout & readiness test |
| Invalid new configuration | Watcher restart can fail | Running process stays up; restart fails validation | Test no exit + rollback docs |
| File missing / temporarily unavailable | Event-dependent | Running process stays up; restart fails if absent | Removal & startup error test |
| Unrelated restart | Reads current file | Reads and validates current file | Initial-load test & docs |

### Compatibility and migration

1. **Announce & warn:** In the deprecation release, keep the watcher active
   for backward compatibility during the transition, log a deprecation warning
   on triggering events, and publish release notes + migration guides.
2. **Remove:** In the removal release (after SIG Network validation and the
   deprecation period), delete the watcher and replace `TestConfigChange`
   assertions with tests verifying:
   - file changes do not terminate the running process,
   - explicit restarts load and validate the updated file,
   - server/startup error propagation remains intact.
3. **Rollback:** Reverting to a pre-removal release restores the legacy watcher
   behavior; it does not revert configuration already loaded by running
   processes.

### Test Plan

- **Deprecation phase:** keep legacy `TestConfigChange` green, add warning
  assertions, and verify no false claims of reload/validation.
- **Removal phase:** replace `TestConfigChange` with startup-snapshot,
  explicit-restart, invalid-config startup failure, missing-file, and OS-native
  update tests.
- **Linux integration:** projected ConfigMap symlink swap test verifying the
  process stays alive and consumes updates only on restart.
- **Rollout / skew:** DaemonSet rollout with `maxUnavailable` and readiness
  gates (coordinate with SIG Apps on rollout assumptions), plus mixed-version
  upgrade/downgrade coverage.

### Upgrade, Downgrade, and Version Skew

During rolling upgrades or downgrades, old instances may still exit on
triggering file events while upgraded instances ignore them. No API, flag, or
config-schema changes are introduced.

## Production Readiness Review Questionnaire

- **Feature enablement and rollback:** No feature gate; rollback uses
  config/revision rollback and, if needed, binary/image downgrade.
- **Rollout and recovery:** Documented via DaemonSet `RollingUpdate`,
  readiness checks, and retaining prior ConfigMaps until healthy.
- **Monitoring:** No new metrics; rely on existing `kube-proxy` startup logs and
  health/readiness status.
- **Dependencies and scalability:** No new API calls, controllers, or
  control-plane load.
- **Troubleshooting:** Document how to verify loaded config vs mounted file,
  trigger restarts, and recover from invalid configs.

## Drawbacks

- Direct file edits become a no-op until restart, which can surprise users
  relying on legacy watcher behavior.
- Deployments without DaemonSet rollout controls must own restart pacing in
  their lifecycle manager.
- Restoring legacy direct-write exit requires downgrading to a release that
  still contains the watcher.

## Alternatives

### Preserve and expand filesystem watching

Add `Remove`/`Chmod` handling, debouncing, and hashing. Rejected: fixes only
per-node detection, not cluster-wide pacing, rollback safety, or race
conditions.

### Implement live in-process reconfiguration

Reload proxy settings without restart. Rejected as out of scope: much larger
design with distinct reconciliation and dataplane transition risks.

### Delegate restarts to a configuration management controller

Introduce an external controller/sidecar to watch revisions and restart pods.
Rejected as a required dependency; operators may still use external tooling if
desired.

### Keep current behavior and document its limits

Leave the watcher as-is. Rejected: preserves inconsistent, filesystem-dependent
exit behavior without a clear lifecycle contract.

## Implementation History

- 2026-10-19: Provisional draft prepared for SIG Network review.
- 2026-10-20: Added deprecation period and `TestConfigChange` transition plan.
- 2026-12-19: Refined `#132877` rationale, rejected `Remove`/`Chmod` triggers,
  and aligned migration/rollback guidance.
