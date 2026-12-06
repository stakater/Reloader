# ADR-0001: e2e test strategy: one trustworthy behaviour suite for v1 and v2

- **Status:** Accepted
- **Date:** 2026-12-06
- **Story:** [An e2e test suite we can trust](../stories/e2e-test-suite.md)

## Context

Reloader has two supported release lines. v1 (`master`) receives security fixes
only; v2 (`v2`) is where features are developed. Both lines carry a Ginkgo e2e
suite under `test/e2e`. It installs Reloader with the Helm chart into kind and
checks reloads by watching the cluster. The two copies have drifted: v2's suite
is a reduced copy of v1's and tests almost none of v2's new features
([COVERAGE.md](../../test/e2e/COVERAGE.md)).

Reviewing the suite showed problems that make a green run prove less than it
should:

- "Not reloaded" checks sleep for 3 s, then watch for 5 s. Nothing in the test
  proves that Reloader was working, so a slow or crashed Reloader passes them.
- Some checks watch a signal that never changes. A CronJob is reloaded by
  creating a Job, but the ignore-CronJob tests watch the CronJob itself.
- Suites skip themselves when a dependency (CSI driver, Argo CRDs, OpenShift)
  is missing, and the run stays green.
- Tests share one namespace and one Reloader install per suite. A redeploy
  with `--reset-values` can silently drop settings for later tests.
- Everything runs one spec at a time. The flags suite installs Reloader again
  for each spec. The e2e step takes 20-27 minutes.

## Decision

### 1. One behaviour suite, tested against any image

The e2e suite tests **behaviour that users can observe** in a real cluster,
through Reloader's public interface: annotations, flags, chart values, alerts,
metrics, events and health endpoints. It does not test internal packages; unit
and envtest tests do that.

The suite is developed on the **v2 branch only**. It runs against any Reloader
image and chart:

- `RELOADER_IMAGE` selects the image (exists today).
- `RELOADER_CHART` selects the chart: a path or an OCI reference with a version.
  It defaults to the chart in the same checkout.

v1 has no e2e code of its own any more. CI on `master` checks out the suite from
the v2 branch at a pinned commit and runs it against the pull request's v1 image
and v1 chart. One fix to a test then protects both lines.

### 2. Labels say where a test applies and what it needs

| Label | Meaning | Run on |
|---|---|---|
| `v2-only` | The feature or behaviour exists only in v2 | v2 images |
| `v1-only` | Behaviour that differs in v1 (for example the event reason `ReloadFail`) | v1 images |
| `argo`, `csi`, `openshift` | The test needs that dependency in the cluster | Profiles that install it |
| `upgrade` | Installs one version and upgrades to another | Upgrade job |
| `quarantine` | Known flaky, has an open issue | Nightly only; does not gate merges |

A v1 run uses `--label-filter='!v2-only'`. A v2 run uses `--label-filter='!v1-only'`.
Where behaviour differs between lines, there is one test per behaviour, each
labelled. A test never branches on the version internally.

```mermaid
flowchart LR
  suite["Behaviour suite<br/>(test/e2e on v2)"]
  suite -->|"RELOADER_IMAGE / RELOADER_CHART<br/>label filter !v1-only"| v2run["v2 run<br/>v2 image + v2 chart"]
  suite -->|"pinned commit<br/>label filter !v2-only"| v1run["v1 run<br/>v1 image + v1 chart"]
  suite -->|"label upgrade"| up["Upgrade run<br/>v1 install, then upgrade to v2"]
  v2run --> junit["JUnit reports<br/>(published)"]
  v1run --> junit
  up --> junit
```

### 3. Quality rules

Every test must meet these rules. Reviewers check them, and the helpers in
`test/e2e/utils` make the right way the easy way.

1. **A test must be able to fail.** Every assertion watches a signal that
   Reloader really changes when it works.
1. **Every "not reloaded" check has a positive control.** The same change also
   targets a control workload that must reload. The test first waits for the
   control to reload, then asserts with Gomega's `Consistently` that the target
   stays unchanged for a window. If Reloader is slow or down, the control fails
   and so does the test.
1. **Assert the outcome, not only the trigger.** A reload test checks that the
   rollout finished (new pods ready, generation observed), or that the Job was
   created for a CronJob, or that the alert reached the receiver, or that the
   metric changed. A changed annotation alone is not enough.
1. **A missing dependency fails the run.** If a profile includes a dependency
   (CSI, Argo, OpenShift) and the cluster lacks it, the suite fails in its setup.
   Coverage that did not run is never reported as green.
1. **Isolation.** Each test creates its own namespace and deletes it afterwards.
   A test never changes a Reloader install that other tests share. Tests that
   need a different Reloader configuration use their own install, with a unique
   release name and namespace, so they can run in parallel.
1. **No fixed sleeps.** Wait with watches or `Eventually`/`Consistently`, using
   the timeout constants in `utils`. Positive timeouts allow for CI load. The
   negative window starts only after the positive control has passed.
1. **Use the default configuration unless the test is about something else.**
   The product defaults are the env-vars strategy and watching globally, so
   most tests run with them. Variants get their own labelled install.
1. **No retries hide flakes.** No `FlakeAttempts`. A flaky test gets the
   `quarantine` label and an issue, and is fixed or removed.

The positive-control pattern (rule 2):

```mermaid
sequenceDiagram
  participant T as Test
  participant K as Kubernetes API
  participant R as Reloader
  T->>K: create ConfigMap, control workload (annotated), target workload (ignored)
  T->>K: wait until both are ready
  T->>K: update ConfigMap
  K-->>R: ConfigMap changed
  R->>K: reload control workload
  T->>K: Eventually: control rolled out with the new data
  Note over T: Reloader has processed this change
  T->>K: Consistently, for the window: target unchanged
```

### 4. Proof that the suite can fail

CI runs a **mutation check**: the suite runs once with Reloader installed but
scaled to zero replicas. Every test must fail. A test that passes against a
Reloader that does nothing is broken and blocks the merge. The check runs
nightly and on pull requests that change `test/e2e`.

### 5. Profiles and speed

The suite runs in a few cluster **profiles**:

- `kind`: core features.
- `kind-full`: adds Argo Rollouts, the CSI driver and Vault.
- `openshift`: DeploymentConfig, on an OpenShift-compatible cluster.

Specs that share a Reloader configuration are grouped, so Reloader is
installed once per configuration, not once per spec. With isolation (rule 5),
specs run in parallel (`GINKGO_PROCS` > 1). The target is a full pull request
run in under 15 minutes.

### 6. Results

Every run writes a JUnit report and a Ginkgo JSON report as CI artifacts. The
nightly runs on both lines publish them, so the history of each test is
visible. [COVERAGE.md](../../test/e2e/COVERAGE.md) is updated in every pull
request that adds or changes a test or a feature.

### 7. Tools

- **Ginkgo v2 + Gomega + client-go** for the Reloader suite. This is the current
  stack. It asserts on typed Kubernetes objects, not on parsed `kubectl` output.
  It supports labels, tables, parallel runs and JUnit output, and keeps tests in
  the same language as the code.
- **Playwright** for the Reloader Enterprise components (gateway API and
  console), in the Enterprise repository. It tests the console in a real
  browser and calls the API, and the same tool covers both.
- **Not bats.** A shell test suite would end up parsing `kubectl` output and
  rewriting waits, and it has no typed assertions. That is more fragile
  than the Go suite we already have.

## Consequences

### Positive

- A green run means the feature works: every test can fail, and the mutation
  check proves it.
- One suite protects both release lines. A v1 security patch gets full
  regression coverage without any v1 test code to maintain.
- Upgrades from v1 to v2 are tested, not assumed.
- Parallel runs and grouped installs make the suite faster, even as it grows.

### Negative / costs

- Positive controls and outcome checks make each test longer to write and a
  little slower to run.
- CI on `master` depends on the v2 branch's suite and has to pin its commit.
  Bumping that pin is a deliberate step.
- The suite must keep working with the v1 chart. Values that differ between
  the charts need a mapping in the deploy helper.
- The mutation check and the extra profiles add CI time, mostly nightly.

### Migration

The existing tests are brought in line with these rules first: fix the checks
that cannot fail, add positive controls, and make missing dependencies fail.
New coverage comes after that. Then v1's e2e code is replaced by the shared
suite.
