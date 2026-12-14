# AWS resource ownership labels

The package uses the Pulumi Go SDK without importing AWS provider SDKs into the core. Supply a validated `ownership.Metadata` scope once, select a feature scope at composition boundaries, and pass `awslabels.Option(ctx)` to each native AWS constructor.

```go
ctx, inventory, err := awslabels.Install(ctx, ownership.Metadata{
    Application: "attestra", Environment: "dev", Domain: "attestrabond.com",
    Owner: "go.attestra.aws", Feature: "application", Deployment: "attestra-dev",
})
if err != nil { return err }
featureCtx, err := awslabels.ForFeature(ctx, "verifyemail")
if err != nil { return err }
// lambda.NewFunction(featureCtx, "signup", args, awslabels.Option(featureCtx))
// Other AWS constructors forward the same option.
return inventory.Export(ctx, "resourceInventory")
```

`Ensure` reuses an installed scope or creates one from standalone project, environment and origin defaults. Its optional final owner argument sets the repository identifier in the derived scope. Export a non-nil tracker after construction. `ForFeature` changes the feature and preserves its inherited owner. `Option` requires an installed scope to collect inventory and transform AWS resources.

Tags are merged into the provider's actual tag-map input, discovered from the argument ElementType schema. Unrelated tags supplied in the resource declaration survive; changing reserved ownership values fails. Descriptions use an explicit mutable-property allowlist with service length limits. IAM managed-policy descriptions are excluded to avoid replacements. Names, parents, providers, protection and dependency options are preserved.

The inventory includes type, logical name, URN, provider ID, ownership labels, parent ID/URN and whether tags were supported. It exports no constructor arguments, policy bodies, environment maps or secret values. Missing SDK tag support (including legacy SES domain resources) is recorded as inventory-only. Cross-region providers receive labels through the same resource option. Context-scoped metadata avoids a process-global current-feature variable.

This is a resource-option API for typed provider argument structs. Untyped `pulumi.Map` inputs have no provider schema and are reported inventory-only. Provider resources, data-source invokes and resources created outside these constructors are not claimed by this tracker. Inspect the exported coverage and keep native mock tests asserting complete registration coverage.

For tags created manually outside IaC, reconcile them into the desired resource configuration or configure the AWS provider's `ignoreTags` for agreed operator-owned keys/prefixes before rollout. This transformation does not make live AWS reads to discover out-of-band tags; a reviewed preview must catch any proposed removal. CLI bootstrap labeling separately reads and merges actual existing tags.

A mutable description keeps its declared purpose. When that field is empty the adapter uses the Pulumi logical name. A purpose that exceeds the service limit fails validation. Domain and environment are tags. Set `Metadata.Owner` to a repository identifier such as `go.attestra.aws` to emit `ic:owner`. An empty owner omits that tag and leaves `ic:feature` independent.
