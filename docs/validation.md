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

## Checking the current documentation

On December 14, 2026, the root, Pulumi adapter, AWS discovery adapter and deployment CLI test suites passed at [`1bee5b5`](https://github.com/lambdawalker/go.infra.composer/tree/1bee5b535d112c72e011339561740e4458077768). Run `go test -count=1 ./...` separately in each module with Go 1.27.3. The [portable conformance kit](https://github.com/lambdawalker/design.infra.composer/tree/main/conformance) also exercises purpose-only descriptions, recorded ownership, logical components and external drift.
