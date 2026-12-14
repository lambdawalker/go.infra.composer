# go.infra.composer

Compose independent backend features in Go through contracts, provider injection and validated resource plans.

The root module implements the [portable composition contract](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/implementation-contract.md). The example CLI runs its local simulator. The [deployment wizard](deploycli/README.md) is a separate Go module that runs Pulumi.

Read the [documentation site](https://lambdawalker.github.io/go.infra.composer/) for a local planning quickstart and a walkthrough of deployment, verification and teardown. For offline use, open [docs/index.html](docs/index.html) in a browser from your checkout.

## Library version

The **v0.1.0 release candidate** is merge commit [`96d18fe01e17`](https://github.com/lambdawalker/go.infra.composer/commit/96d18fe01e175284ab060ed145916128b608ba91). It brings the ownership-aware core, named-deployment wizard and standard shared index together on `main`. The root Go tag is pending publication. Pin the candidate from a consumer module with this command.

```sh
go get github.com/lambdawalker/go.infra.composer@96d18fe01e17
```

The root module includes the planner, simulator, configuration contracts, approval policy, discovery protocol, reporting and teardown coordinator. The [validation record](docs/validation.md#v010-release-candidate) covers this revision. The earlier [`ac36fd3` snapshot](https://github.com/lambdawalker/go.infra.composer/tree/ac36fd3f954b6a499f99e5fe63288e2d10d8c87a) documents the core before reconciliation.

The [deployment CLI](deploycli/README.md), [standard shared index](standardindex/README.md), [Pulumi adapter](adapters/pulumi/README.md) and [AWS discovery adapter](adapters/awsdiscovery/README.md) are independently versioned Go modules. The [wizard’s module file](deploycli/go.mod) lists its core and standard index requirements. The test feature pins the CLI, root and standard index to the candidate in its [wizard manifest](https://github.com/lambdawalker/go.apexfission.aws.test-feature/blob/b0bbac921eb0ba4bb8f7a399462661043177089e/tools/deploy/go.mod). Its [Pulumi project](https://github.com/lambdawalker/go.apexfission.aws.test-feature/blob/b0bbac921eb0ba4bb8f7a399462661043177089e/infrastructure/go.mod) uses the same root and index.

## Run locally

The root module requires Go 1.25 or later. The four nested modules at this revision specify Go 1.27.3.

See the [draft v0.1.0 release notes](docs/releases/v0.1.0.md) for module installation and release validation.

```sh
go run ./cmd/infra-compose --scenario integrated --environment qa
go run ./cmd/infra-compose --scenario auth --environment dev
go run ./cmd/infra-compose --scenario email --environment dev
go run ./cmd/infra-compose --plan-only --json
go test -race ./...
go vet ./...
```

The integrated example uses both features. Standalone examples use isolated test-only defaults; production refuses those providers. Deliberate failure scenarios include `self`, `mutual`, `long`, `missing` and `ambiguous`:

```sh
go run ./cmd/infra-compose --scenario mutual --json
go run ./cmd/infra-compose --scenario auth --environment prod
```

The CLI exits 1 for composition/execution failure and 2 for invalid arguments. `go run` itself wraps the program's exit status; a built binary exposes it directly. JSON diagnostics go to stderr; successful plans/results go to stdout.

## Compose features

```go
package main

import (
    "context"
    "fmt"

    composer "github.com/lambdawalker/go.infra.composer"
    "github.com/lambdawalker/go.infra.composer/examples/authentication"
    "github.com/lambdawalker/go.infra.composer/examples/emailvalidation"
)

func main() {
    app := composer.NewApplication("backend", authentication.Feature(), emailvalidation.Feature())
    // Both packages understand neutral contracts, not each other's implementation.
    err := app.Inject("authentication", "email-validator", "emailvalidation", "validator")
    if err != nil { panic(err) }
    err = app.Inject("emailvalidation", "users", "authentication", "users")
    if err != nil { panic(err) }

    result, err := app.Deploy(context.Background(), composer.Environment{Name: "qa"}, composer.NewSimulator())
    if err != nil { panic(err) }
    fmt.Println(result) // Secret-aware public representation.
}
```

Feature declarations contain resources, offerings, requirements and optional defaults. Resource inputs use `Literal`, `ResourceRef`, `RequirementRef`, `Object` and `List`; `Secret` carries sensitivity. Explicit bindings win; otherwise exactly one compatible registered provider is selected before an enabled default. Final-set ambiguity is an error. Explicit providers must be registered with the application; no implicit repository lookup occurs.

Contract matching checks capability identity, exact positive major, required scalar fields/types, sensitivity and selecting labels. Minor/patch range solving is not implemented. Unknown resources/outputs, missing fields, incompatible/default/test providers, duplicate owners and creation cycles fail before an executor is called. Diagnostics include stable codes, declaration origins/reasons and suggested corrections. Call `composer.Origin()` in modules for source file/line provenance.

Mutual runtime references are allowed; only creation prerequisites must be acyclic. Inputs automatically add edges, including nested references. Explicit prerequisites require reasons. The graph traversal handles long chains without recursive DFS.

Successful plans own copies of all data; accessors return detached views. Application injection/default-policy changes are frozen after a successful plan. Declarations are Go data: do not mutate them concurrently with planning; construct a new application to change composition. Untrusted serialized plans cannot become validated executable plans.

## Configuration contracts

The [configuration package](configuration/README.md) validates the complete property/consumer/binding inventory. It separates Application and Artifact categories from sensitivity, distinguishes initial values from missing-value defaults, rejects insecure or unsupported sources and resolves eligible sources by security controls, provider rank and cost. Ties or incomparable policies fail explicitly.

It produces a binding plan. It does not install runtime readers, create IAM permissions or mutate AWS settings; applications must validate that plan before their deployment/update workflow. There is no silent runtime fallback after access failure.

## Pulumi integration

**Required project hierarchy.** Every Composer project must register a separate
top-level Pulumi component for each reusable feature instance and for each
host application, including demos and test hosts. These components are siblings
in the environment stack. The shared index has its own top-level component
in its separate stack. Each component owns its resources through Pulumi parent
links, directly or through subcomponents. See the [implementation and migration
rules](adapters/pulumi/README.md#required-component-hierarchy).

The [optional adapter](adapters/pulumi/README.md) registers a validated plan through a trusted, bounded Go factory registry. It preserves native typed outputs, explicit/input dependencies and secret marking. It preflights every resource kind before invoking constructors. Use native provider SDK factories for real infrastructure; the included [local component example](adapters/pulumi/examples/local) requires no cloud provider.

The adapter is a nested module so importing the core does not pull in the Pulumi SDK. From `adapters/pulumi`, run:

```sh
go test -race ./...
go vet ./...
```

Tests use official `pulumi.WithMocks`. They verify registration semantics, not cloud permissions, DNS readiness, provider replacement behavior or deployment recovery. No cloud deployment was performed for this milestone.

## AWS artifact names

The dependency-free [AWS name catalog](awsnames/names.go) provides syntax
checks for the resource names used by the AWS deployment CLI and Pulumi
adapters. Rules are specific to each resource type. For example, periods
are valid in DynamoDB table names and invalid in Lambda function names.
The [Pulumi helpers](adapters/pulumi/README.md#validating-other-aws-resource-names)
check auto-name bases and explicit or computed names.

## Deployment approvals

The dependency-free [`approval`](approval/README.md) package supplies explicit/manual and opt-in timed approval policy. Applications provide prompts and deployment-tool integration. Only routine operations can auto-approve on the policy's own deadline; sensitive/destructive operations, cancellation and input failures always require an explicit decision or stop the operation. The default remains manual.

## Standalone feature deployment

The optional [`infra-deploy` CLI](deploycli/README.md) runs an isolated
feature's AWS deployment from a versioned manifest. It supplies a shared
wizard, build cache, saved-plan approval, scoped state/vault handling,
GitHub setup and Composer artifact reports. Consumer repositories pin the
CLI in thin launchers and retain their own infrastructure programs.

## Public environment discovery

Applications can deploy the [AWS discovery component](adapters/awsdiscovery/README.md)
once on a shared stack. The [discovery package](discovery) defines the versioned
public directory and revision-checked update protocol. A deploy manifest can
opt in to publication after apply and an endpoint readiness probe.

## All-environment teardown

The dependency-free [`teardown`](teardown/README.md) package coordinates report-backed destruction across every configured application environment, then shared **admin/index** projects. The installed Pulumi/AWS CLI adapter verifies resource absence, continues independent targets after failures, and gates explicitly configured state-bucket/KMS cleanup on successful primary cleanup. A separate `infra-nuke` command provides typed scope confirmation, private reporting and full/remaining-only checks. It performs real teardown when authorized; `infra-compose` continues to simulate deployments.

See the [configuration and commands](teardown/README.md) before running it. Discovery covers configured projects/backends and saved inventories, rather than claiming account-wide orphan discovery. Application-specific resources outside Pulumi need a cleanup integration.

## Secret and execution boundaries

Plans, values and simulator results redact sensitive content when formatted or JSON-encoded. Sensitivity propagates through forwarding, nested inputs, resource outputs and exports; sensitive output references mark their originating native outputs too. `Value.Node()` intentionally exposes plaintext to trusted executors. Do not serialize/log a Node or embed credentials in IDs, source paths, names or URLs. Pulumi secret marking cannot protect a factory that prints plaintext.

The simulator returns deterministic typed fixtures and `local://` string outputs. It does not emulate services, persist deployments or implement idempotent updates. Cancellation returns failure and available progress; it never implies already completed effects were reversed.

## Scope and evidence

Implemented: declaration contracts, matching/injection/defaults, environment policy, reference/graph validation, plan isolation, secret-aware values, local execution, independent examples, CLI, static configuration validation and native Pulumi integration.

The [deployment CLI](deploycli/README.md) has its own encrypted local vault, state-bucket bootstrap and endpoint checks. The [teardown coordinator](teardown/README.md) persists scoped recovery evidence. Distributed job coordination, hosted configuration writers and administration panels, client release routing, package discovery and general version solving remain design work.

See [implementation design](docs/design.md), [plan](docs/superpowers/plans/2026-11-01-go-composer.md) and [validation record](docs/validation.md). CI tests the core and optional adapter independently.

## Resource ownership

`ownership.Metadata` validates the canonical tags and adds `ic:owner` when a repository identifier is supplied. The optional Pulumi adapter preserves the declared resource purpose in mutable descriptions and records tagging support for each registered resource. See the [adapter guide](adapters/pulumi/awslabels/README.md) and [ownership standard](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/resource-ownership.md).

## License

Infra Composer is licensed under the [Apache License, Version 2.0](LICENSE). Bundled assets retain their [font and icon licenses](deploycli/internal/wizardweb/ui/licenses) and the [Three.js notice](internal/reportui/vendor/three-LICENSE.txt).
