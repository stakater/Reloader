# e2e coverage

What the e2e suite proves today, per feature and per release line. Update this
file in every pull request that adds or changes a test or a feature. The rules
the tests must meet are in
[ADR-0001](../../docs/adr/0001-e2e-test-strategy.md#3-quality-rules).

**Snapshot:** 2026-12-06, from the code and the CI logs of `master` (v1) and `v2`.

## Legend

| Value | Meaning |
|---|---|
| **Well** | Happy path plus at least one negative or edge case |
| **Thin** | Happy path only, or one or two cases |
| **None** | No e2e test |
| **Skipped** | Tests exist but never run in CI |
| **Can't fail** | Tests exist, but they watch a signal that doesn't change |
| n/a | The feature doesn't exist on that line |

## Summary

| | v1 | v2 |
|---|---|---|
| Cases declared | 318 | 276 |
| Cases run in CI | 237 | 203 |
| Pending (known product gaps) | 11 | 11 |
| Always skipped (OpenShift, no cluster in CI) | 36 | 30 |
| e2e time in CI (run one at a time) | ~27 min | ~20 min |

v2's suite is a reduced copy of v1's. Apart from the suspended-CronJob test, it
covers no feature that exists only in v2.

## Workload kinds

| Feature | v1 | v2 | Where |
|---|---|---|---|
| Deployment, DaemonSet, StatefulSet | Well | Well | `core/workloads_test.go`, `core/reference_methods_test.go` |
| CronJob (starts a Job on change) | Thin | Thin | `core/workloads_test.go` |
| CronJob suspended: no Job started | n/a | Thin | `core/workloads_test.go` |
| Job (recreated on change) | Thin | Thin | `advanced/job_reload_test.go` |
| Argo Rollout | Well | Well | `argo/rollout_test.go`, core tables (label `argo`) |
| Argo `rollout-strategy` annotation | Thin | Thin | `argo/rollout_test.go` |
| OpenShift DeploymentConfig | Skipped (support in v1 not confirmed in code) | Skipped | core tables (label `openshift`) |

## Resources and how workloads reference them

| Feature | v1 | v2 | Where |
|---|---|---|---|
| ConfigMap and Secret data change | Well | Well | `core/workloads_test.go` |
| Labels-only change: no reload | Well | Well | `core/workloads_test.go` |
| Annotation-only change, `binaryData`, immutable ConfigMap | None | None | |
| `env.valueFrom`, `envFrom`, volume, projected volume | Well | Well | `core/reference_methods_test.go` |
| Init containers | Well | Well | `core/reference_methods_test.go` |
| Multiple containers | Thin | Thin | `advanced/multi_container_test.go` |
| Several ConfigMaps and Secrets, sequential updates | Well | Well | `core/workloads_test.go` |

## Annotations

| Feature | v1 | v2 | Where |
|---|---|---|---|
| `reloader.stakater.com/auto`, and `auto: "false"` | Well | Well | `annotations/auto_reload_test.go` |
| Typed auto (`configmap.` / `secret.reloader.stakater.com/auto`) | Well | Well | `annotations/auto_reload_test.go` |
| Named reload, lists, regex | Well | Well | `annotations/combination_test.go`, `advanced/regex_test.go` |
| Annotations on the pod template | Well | Well | `core/workloads_test.go` |
| Exclude annotations | Well | Well | `annotations/exclude_test.go` |
| Exclude or search on the pod template | Pending: not supported | Pending: not supported | `annotations/exclude_test.go`, `annotations/search_match_test.go` |
| Search and match | Well | Well | `annotations/search_match_test.go` |
| `reloader.stakater.com/ignore` on a ConfigMap or Secret | Thin, no positive control | Thin, no positive control | `annotations/resource_ignore_test.go` |
| Pause period: paused on reload | Thin | Thin | `annotations/pause_period_test.go` |
| Pause period: resumed after the period, changes during a pause | None | None | |
| Value of the `last-reloaded-from` annotation | Thin (changed, value not checked) | Thin | |
| Custom annotation keys (`--*-annotation` flags, chart `custom_annotations`) | None | None | |

## Reload strategy and event flags

| Feature | v1 | v2 | Where |
|---|---|---|---|
| `--reload-strategy=annotations` | Well | Well | most suites use it |
| `--reload-strategy=env-vars` (the default) | Thin | Thin | `core/workloads_test.go` (label `envvars`) |
| `--auto-reload-all` | Thin | Thin | `flags/auto_reload_all_test.go` |
| `--reload-on-create`, `--reload-on-delete` | Well | Well | `flags/reload_on_*_test.go` |
| `--sync-after-restart` | None | None | |
| `--webhook-url` | None | None | |

## Scope and filtering

| Feature | v1 | v2 | Where |
|---|---|---|---|
| Watch globally (the default) | Thin | Thin | `flags/watch_globally_test.go` |
| `watchGlobally=false` (own namespace) | Well | Well | `flags/watch_globally_test.go` |
| `reloader.namespaces` (scoped Roles) | Well | Well | v1 `flags/watch_globally_test.go`, v2 `flags/watch_namespaces_test.go` |
| `--namespaces-to-ignore` | Thin | Thin | `flags/namespace_ignore_test.go` |
| `--namespace-selector` | Thin (relabel at runtime not tested) | Thin (same) | `flags/namespace_selector_test.go` |
| `--resource-label-selector` | Thin | Thin | `flags/resource_selector_test.go` |
| `--resources-to-ignore` | Well | Well | `flags/ignore_resources_test.go` |
| `--ignored-workload-types` | Can't fail (CronJob); Jobs alone none | Can't fail (CronJob); Jobs alone none | `flags/ignored_workloads_test.go` |

## CSI

| Feature | v1 | v2 | Where |
|---|---|---|---|
| SecretProviderClass reload with Vault | Well (~38 cases) | Thin (4 cases) | v1 across suites (label `csi`), v2 `csi/csi_test.go` |
| CSI enabled but CRDs absent | None | None | |

## Alerting

| Feature | v1 | v2 | Where |
|---|---|---|---|
| Alert on reload: Slack, Teams, Google Chat, raw | None | None | |
| Webex, structured JSON alerts | n/a | None | |
| Alert proxy and additional info | None | None | |

## Operability

| Feature | v1 | v2 | Where |
|---|---|---|---|
| Kubernetes events (reload succeeded or failed) | None | None | |
| Prometheus metrics, chart ServiceMonitor and PodMonitor | None | None | |
| HA with leader election (failover, no double reload) | None | None | |
| Health endpoints (v1 `/live`; v2 `/healthz`, `/readyz`) | Implicit (Helm waits for readiness) | Implicit | |
| pprof, log format and level | None | None | |
| Meta-info ConfigMap | None | None | |
| Keeps reloading other workloads after one update fails | None | None | |

## Install and upgrade

| Feature | v1 | v2 | Where |
|---|---|---|---|
| Helm chart, cluster-wide RBAC | Implicit (every suite installs it) | Implicit | `utils/helm.go` |
| Helm chart, namespaced RBAC | Well | Well | see Scope |
| Chart hardening values (read-only root filesystem, network policy, PDB, VPA) | None | None | |
| Enterprise subchart | n/a | None | |
| Plain manifests and Kustomize | None | None | |
| Upgrade from v1 to v2 | n/a | None | |

## Known behaviour differences between v1 and v2

These need `v1-only` / `v2-only` tests (see the ADR) and a migration guide:

- v2 removed `--rollout-strategy-annotation` and `--last-reloaded-from-annotation`.
- In scoped mode, v1 also watches the release namespace; v2 does not.
- The event reason for a failed reload is `ReloadFail` in v1 and `ReloadFailed` in v2.

## Quality problems in the current tests

Being fixed before new coverage is added:

- "Not reloaded" checks sleep 3 s, then watch for 5 s, with no positive control.
- The ignore-CronJob tests watch the CronJob's pod template. Reloader creates a
  Job instead, so they can't fail.
- The CSI and Argo suites skip when their dependencies are missing; the
  OpenShift cases always skip.
- The env-vars context installs Reloader again with `--reset-values` and drops
  `watchGlobally=false`. Later core tests run against a cluster-wide Reloader.
- Most tests check that an annotation changed, not that the rollout finished.
- Everything runs one spec at a time; the flags suite installs Reloader again for
  each of its 27 specs.

## Not verified

- v2 refusing to start with the removed v1 flags: inferred from the default behaviour of
  the flag parser, not run.
- OpenShift DeploymentConfig reload on v1: no handling code was found, although
  the README lists DeploymentConfig.
- Unit test coverage was checked by searching, not by reading every test.
