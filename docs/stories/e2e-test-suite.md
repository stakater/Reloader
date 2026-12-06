# Story: an e2e test suite we can trust

- **Status:** Accepted
- **Date:** 2026-12-06
- **Design:** [ADR-0001: e2e test strategy](../adr/0001-e2e-test-strategy.md)
- **Coverage today:** [test/e2e/COVERAGE.md](../../test/e2e/COVERAGE.md)

## Who and why

**As a Reloader maintainer**, I want an end-to-end suite where a green run means every
supported feature works in a real cluster, **so that** I can merge, release and ship a
security patch without testing by hand, on both supported release lines (v1 and v2).

**As a Reloader user**, I want every documented feature (annotations, flags, chart
values, alerting, HA, CSI, metrics) to be proven before a release, and upgrades from
v1 to v2 to be proven safe, **so that** a new version never surprises me in production.

**As a Reloader Enterprise customer**, I want the same proof for the Enterprise
build and the Enterprise components, **so that** I can rely on the support and
the release guarantees I pay for.

## The problem today

The suite exists and has good foundations: tests watch the cluster instead of
sleeping, and one table runs across all workload kinds. But a green run proves
less than it seems:

- Some checks cannot fail. "Not reloaded" checks have no positive control, so
  they pass when Reloader is slow or down. One ignore check watches an object
  that Reloader never changes.
- Missing dependencies (CSI driver, Argo CRDs, OpenShift) skip their tests and
  the run stays green.
- v2 adds many features (alerting sinks, webhook mode, HA, metrics, events,
  OpenShift), and almost none of them have e2e tests. The v2 suite has fewer
  tests than v1.
- Nothing tests an upgrade from v1 to v2.

## Acceptance criteria

1. Every user-facing feature in [COVERAGE.md](../../test/e2e/COVERAGE.md) has
   an e2e test on each line that ships it, covering the happy path and at least
   one negative or edge case. Any exception is listed with a reason.
1. Every test meets the quality rules in
   [ADR-0001](../adr/0001-e2e-test-strategy.md#3-quality-rules).
1. The suite fails when Reloader does nothing: run against a Reloader scaled to
   zero replicas, every test fails. CI runs this check.
1. One suite serves both lines. Run against a v1 image, it skips only tests
   labelled for v2-only behaviour.
1. An upgrade test installs v1, upgrades to v2 and proves that no workload
   restarts and that reloads still work.
1. The suite runs on every pull request and nightly on both lines. Its results
   are published as JUnit reports.
1. A full pull request run takes under 15 minutes.

## Out of scope

- Unit and controller tests (`go test ./...` with envtest) stay where they are.
  This story covers tests against a deployed Reloader only.
- The Enterprise components (gateway API and console) are tested in the
  Enterprise repository, with Playwright. This repository tests the Reloader
  controller in both editions.
- Load and performance tests (`test/loadtest`).
