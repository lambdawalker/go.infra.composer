# Validation record

The [portable implementation contract](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/implementation-contract.md) describes the composition behavior exercised here. This record covers the Go planner, simulator, static configuration contracts and native Pulumi adapter.

## Original milestone checks

On 2026-11-01, 37 top-level core/configuration/CLI/example tests (65 cases including subtests) and 4 native Pulumi tests passed:

- Core, configuration, examples and CLI tests passed on Go 1.25.0 and Go 1.27.3.
- Core module `go test -race ./...` and `go vet ./...` passed on Go 1.27.3.
- Optional Pulumi module `go test -race ./...` and `go vet ./...` passed with SDK v3.273.0 on Go 1.27.3.
- Formatting, whitespace and local documentation links were checked.
- Integrated/standalone CLI behavior and deliberate failure scenarios are covered by tests; CI builds the CLI independently.

## Behavior covered

| Area | Evidence |
|---|---|
| Matching/defaults | Explicit priority, incompatibility without fallback, unique matches, labels, defaults disabled/unused, final-set ambiguity and production rejection |
| Dependencies | Nested input edges, self/mutual/long cycles, runtime relationships, iterative 2,500-resource chain traversal, forwarded references and composite-cycle rejection |
| Plan isolation | Detached maps/slices, declaration mutation after planning, registration-order invariance and injection freeze |
| Values/secrets | Finite typed values, hostile/cyclic container rejection, nested secret wrapping, copied-plan formatting, contract sensitivity and originating-output protection |
| Execution | No executor call for invalid composition, typed repeatable simulation, cancellation for resource/empty/export-only plans and secret-safe results |
| Configuration | Full coverage, initial/default distinctions, unavailable-source policy, reader support, scopes/identities, source security constraints, ambiguity, freshness, collisions and writer conflicts |
| Native Pulumi | Official WithMocks registration, typed deferred outputs, nested inputs, dependencies, secret outputs/exports, unknown-kind preflight and nil/zero-plan rejection |

An independent code review identified nested forwarding recursion, formatting and sensitivity edge cases, and cancellation of empty plans. Each material finding received a regression reproduction before its fix; the full suites were rerun afterward. Sensitivity requirements now reject publicly declared offerings unless the offered value is explicitly protected. Sensitive references mark their originating resource output, which the adapter forwards using additional secret outputs.

## Limits

No AWS deployment, live permission/readiness check or production data operation was performed. Mocks do not prove provider behavior. Static configuration selection does not provision readers/writers or IAM. Local simulation has no durable job/state, encrypted credential store, release routing or recovery guarantee. Tests cover represented declarations and trusted factories; arbitrary code inside a Go feature/factory remains trusted code.

CI checks the root and Pulumi modules independently. The [deployment CLI](../deploycli/README.md) implements local credential storage, bootstrap and readiness checks. Hosted configuration editing, durable distributed jobs and client release coordination belong to the broader design.

## Teardown lifecycle validation (2026-11-02)

Added the dependency-free teardown engine, installed-CLI Pulumi/AWS driver and separate `infra-nuke` command. Validation passed on Go 1.27.3:

- Core module `go test -race ./...` and `go vet ./...`, including the existing simulator/configuration/ownership suites.
- Optional native Pulumi module `go test -race ./...` and `go vet ./...`.
- Linux and Windows amd64 builds of `cmd/infra-nuke`; existing `cmd/infra-compose` build and provider-free plan smoke check.
- Formatting, whitespace, new local Markdown links and example configuration JSON validation.
- Independent core/CLI and adapter review; material findings received regression coverage.

New tests cover environment/shared ordering, partial discovery, scoped identities, complete versus partial inventory evidence, retries after stack deletion, report-save failures, cancellation, recovery preflight and bucket/key ordering, and full/remaining-only verification without deletion. CLI tests use injected drivers and temporary files to verify typed authorization, locking, persisted reports and mode exclusivity.

Adapter tests use fake process runners. They exercise encrypted-state preservation, pending-operation refusal, component/custom-resource distinction, cross-region provider routing, foreign account/provider rejection, absence versus access denial, auxiliary log cleanup, versioned S3 deletion and recovery ownership. Backup tests include DynamoDB SYSTEM backups created after deletion and separate AWS Backup recovery-point listings; both block recovery while data remains.

No live AWS/Pulumi deployment, teardown, DNS change or KMS scheduling was executed. Unsupported resource types and resources outside configured projects/backends are not certified absent. Distributed deployment coordination and application-specific resources outside Pulumi remain integration responsibilities.

## Verification before the release candidate

On December 14, 2026, the root, Pulumi adapter, AWS discovery adapter and deployment CLI test suites passed at [`1bee5b5`](https://github.com/lambdawalker/go.infra.composer/tree/1bee5b535d112c72e011339561740e4458077768). Run `go test -count=1 ./...` separately in each module with Go 1.27.3. The [portable conformance kit](https://github.com/lambdawalker/design.infra.composer/tree/main/conformance) also exercises purpose-only descriptions, recorded ownership, logical components and external drift.

Before adopting the candidate, the test project used its [earlier tool manifest](https://github.com/lambdawalker/go.apexfission.aws.test-feature/blob/87bd92833c52aec42201458e94e9b5ee02c046b5/tools/deploy/go.mod) to run the wizard at [`fe6bd147`](https://github.com/lambdawalker/go.infra.composer/tree/fe6bd1475bc465f93dd1a336009b08fafabdd1aa). At that revision, run `go test -count=1 ./...` from `deploycli` and `node --test deploycli/internal/wizardweb/uitest/*.test.js` from the repository root. The [failed-preview test](../deploycli/cmd/infra-deploy/flow_test.go) exercises retained bootstrap evidence and retry. The [index test](../deploycli/cmd/infra-deploy/index_probe_test.go) exercises preserved outputs, inconclusive checks and recovery without reapplying. These tests use local fixtures.

## v0.1.0 release candidate

The [release candidate at `96d18fe01e17`](https://github.com/lambdawalker/go.infra.composer/commit/96d18fe01e175284ab060ed145916128b608ba91) includes the root, `adapters/pulumi`, `adapters/awsdiscovery`, `standardindex` and `deploycli`. All five modules passed the Go tests together in a temporary Go workspace on Go 1.27.3. The browser suite passed 68 tests, including separate camera views for the shared index and for same-named environments in different deployment scopes. All 26 portable conformance cases passed against the root module.

The [candidate’s CI run](https://github.com/lambdawalker/go.infra.composer/actions/runs/49384016961) uses the [CI workflow](../.github/workflows/ci.yml) to test the modules with their declared dependencies, including the wizard on Linux and Windows. The [browser regression](../deploycli/internal/wizardweb/uitest/workspace-tabs.test.js) and [conformance fixtures](https://github.com/lambdawalker/design.infra.composer/tree/376ba60422fb5816bd704da419781abf91c28fd0/conformance) use local data.

The [greeting test feature](https://github.com/lambdawalker/go.apexfission.aws.test-feature/tree/b0bbac921eb0ba4bb8f7a399462661043177089e) builds its wizard and environment against the candidate. Its [CI run](https://github.com/lambdawalker/go.apexfission.aws.test-feature/actions/runs/49391546577) covers the app, Pulumi mock tests and the pinned launcher. The local smoke check also served the wizard on loopback and built the Linux ARM64 greeting Lambda.

For release preparation, the Pulumi CI job also creates a temporary consumer module with `GOWORK=off`. It points only the adapter at the checkout, so Go resolves the core version from the adapter's published dependency pin. The [resource-label test](../adapters/pulumi/awslabels/labels_test.go) checks that the mock Lambda receives its original purpose description and the creating repository's `ic:owner` tag.

The project maintainer confirmed that the live deployment and teardown tests passed. The automated checks above use local fixtures.
