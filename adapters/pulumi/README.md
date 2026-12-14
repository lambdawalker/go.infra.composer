# Native Pulumi adapter

This optional nested Go module keeps the Pulumi dependency outside the composer core. It pins the official Pulumi Go SDK v3.273.0 and requires Go 1.27.3 or newer.

The core dependency is pinned to an implementation commit, so downstream modules do not need a nonexistent development tag. The relative replace directive is only for working on this repository; Go ignores that directive when another module imports the adapter.

Call `pulumiadapter.Execute(ctx, plan, registry)` inside `pulumi.Run`. `registry` is a bounded map from composer kinds to trusted Go factories. A factory calls a provider SDK constructor (or `ctx.RegisterResource`), forwards the supplied resource options, and returns its resource and named native outputs. It must expose every declared output. No external constructor names, executable arguments, or serialized plans are accepted.

The adapter validates all kinds, declared output types, dependencies, and references before calling any factory. Resources follow the plan's topological order. Input references use native SDK outputs, including inside maps and lists. Declared sensitive outputs and secret-tainted resources are marked secret. The returned result retains native typed outputs and exports, and exports are also registered on the Pulumi stack. Factory registration errors deliberately omit provider error bodies, which may contain input values.


See `examples/local` for a complete provider-free Pulumi Go program. With the Pulumi CLI installed, run `pulumi preview` in that directory after selecting a stack and backend. An actual update writes state to the selected Pulumi backend; this repository does not perform one.

## Required component hierarchy

Every project must give each feature instance and each application its own
stable, top-level Pulumi component. Demo and test hosts follow the same rule.
For example, the environment stack can contain sibling components
`email-verification` and `testhost.app`. The former owns the backend and
verification runtime. The latter owns the demo API and host storage.
The separate index stack has its own root component, `shared-index` in the
standard implementation.

1. Register each root once with `ctx.RegisterComponentResource`. Use a stable
   type token and a name unique to the instance. Complete registration with
   `ctx.RegisterResourceOutputs`.
2. Pass `pulumi.Parent(group)` to each owned resource or intermediate component.
   Keep the options supplied by the adapter, including dependencies and secret
   handling. Pass the feature group to every factory creating feature resources,
   even when a host factory initiates the work.
3. Model cross-group references with outputs and dependencies. Tags and report
   attachment hints cannot establish Pulumi ancestry.
4. When reparenting existing resources, alias each previous identity. For a
   former stack-root resource use `pulumi.Aliases([]pulumi.Alias{{NoParent: pulumi.Bool(true)}})`.
   Preserve older rename aliases and protection flags. Preview against the
   original stack and investigate any unexpected replacement or deletion.
5. Test the registered parent links and inspect the preview and state report.
   Every managed resource should trace back to its owning group. Pulumi's
   internal stack and provider registrations are outside this rule.

Run validation from this directory:

```sh
go test ./...
go vet ./...
```

The tests use the official SDK's `WithMocks` monitor and do not contact a cloud. They check native references, dependency registration, secrecy, exports, and preflight refusal. These mocks provide evidence about SDK registration only. They do not prove provider schemas, credentials, IAM permissions, readiness, bootstrap behavior, real infrastructure deployment, persistent jobs, or recovery. Trusted factories remain responsible for provider-specific schemas and for forwarding the adapter's resource options. Secrets remain plaintext in trusted process memory and must not be logged by factories.

`reportpreview` is an optional offline adapter for native feature constructors.
`Catalog(environment, feature, owner, callback)` uses official `pulumi.WithMocks`,
allowlists only AWS region/caller-identity invokes, and retains safe metadata.
Mock outputs exist only to resolve constructor dependencies; ProviderID and all
presence evidence are cleared before return. `Archives` supplies private empty
ZIP fixtures for the duration of an offline callback and removes them afterward.
`Config` provides fixture-compatible secret outputs; no secret inputs enter reports.
`RunCLI` provides shared nonsecret configuration, scoped explicit app-cache
reconciliation and private `report.md`, `report.json`, `report.html` output files.
Project, account and backend must be explicitly supplied for cached app evidence.
The source scope and original evidence timestamps are retained; no provider check
or account verification occurs. Exact feature/type/logical-name matches must be
unique on both sides. Native S3 object logical names use URN suffixes, avoiding
object path display-name mismatches.

### Lambda function names

Use [`awsnames.LambdaFunctionName`](awsnames/lambda.go) before registering a
Lambda. Pass the logical name and the optional `lambda.FunctionArgs.Name`.
Use the returned name in the resource arguments so it can validate values
derived from Pulumi outputs. With a nil name the helper validates the base
used by default auto-naming and leaves name generation to the AWS provider.
An explicit physical name may differ from the logical name. A physical name
must contain 1–64 ASCII letters, digits, hyphens, or underscores. Custom
provider auto-naming patterns are evaluated by Pulumi.

Use [`awsnames.ValidateLambdaStatementID`](awsnames/lambda.go) for Lambda
permission statement IDs. It checks an explicit ID or the logical name used
as the base for default auto-naming. A statement ID accepts the same character
set as a function name and allows up to 100 characters.

### Validating other AWS resource names

The dependency-free [AWS name catalog](../../awsnames/names.go) covers the
caller-chosen names used by the email verification and discovery deployments.
Use `awsnames.NewAutoNamed` with a native constructor that uses the logical
name as its auto-name base. It checks that base before registration. Use
`awsnames.Input` for explicit names, including DNS names computed from resource
outputs. Both helpers preserve the resource options and naming scheme.

The catalog covers syntax. Pulumi and AWS still evaluate generated suffixes,
custom auto-naming patterns, provider-assigned IDs, uniqueness and availability.
