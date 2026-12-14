// Package stack provisions the standard shared environment directory.
package stack

import (
	"fmt"

	"github.com/lambdawalker/go.infra.composer/standardindex/customdomain"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

const indexType = "composer:discovery:SharedIndex"

type indexGroup struct{ pulumi.ResourceState }

// Every existing index resource previously lived at the stack root.
func (g *indexGroup) child() pulumi.ResourceOption {
	return pulumi.Composite(pulumi.Parent(g), pulumi.Aliases([]pulumi.Alias{{NoParent: pulumi.Bool(true)}}))
}

// Run preserves the shared API, directory table and domain resource identities.
func Run(ctx *pulumi.Context) error {
	const index = true
	c := config.New(ctx, "")
	domain, err := customdomain.ReadSettings(c)
	if err != nil {
		return err
	}
	group := &indexGroup{}
	if err := ctx.RegisterComponentResource(indexType, "shared-index", group); err != nil {
		return err
	}
	api, err := apigatewayv2.NewApi(ctx, "api", &apigatewayv2.ApiArgs{Description: indexDescription(index, "api"), Tags: indexTags(index, "api"), ProtocolType: pulumi.String("HTTP")}, group.child())
	if err != nil {
		return err
	}
	apiLogs, err := cloudwatch.NewLogGroup(ctx, "apiLogs", &cloudwatch.LogGroupArgs{Tags: indexTags(index, "apiLogs"), RetentionInDays: pulumi.Int(7)}, group.child())
	if err != nil {
		return err
	}
	stage, err := apigatewayv2.NewStage(ctx, "stage", &apigatewayv2.StageArgs{
		Description: indexDescription(index, "stage"), Tags: indexTags(index, "stage"),
		ApiId: api.ID(), Name: pulumi.String("$default"), AutoDeploy: pulumi.Bool(true),
		DefaultRouteSettings: &apigatewayv2.StageDefaultRouteSettingsArgs{ThrottlingRateLimit: pulumi.Float64(5), ThrottlingBurstLimit: pulumi.Int(10)},
		AccessLogSettings:    &apigatewayv2.StageAccessLogSettingsArgs{DestinationArn: apiLogs.Arn, Format: pulumi.String(`{"requestId":"$context.requestId","routeKey":"$context.routeKey","status":"$context.status","integrationError":"$context.integrationErrorMessage"}`)},
	}, group.child())
	if err != nil {
		return err
	}
	err = group.deployIndexFunctions(ctx, c, api)
	if err != nil {
		return err
	}
	endpoint := api.ApiEndpoint
	if domain.Provider != "" {
		endpoint, err = customdomain.Attach(ctx, domain, api, stage, customdomain.Metadata{CertificateTags: indexTags(index, "domainCertificate"), DomainTags: indexTags(index, "domain"), DNSComments: indexDNSComments}, group.child())
		if err != nil {
			return fmt.Errorf("configure domain: %w", err)
		}
	}
	ctx.Export("apiLogGroup", apiLogs.Name)
	ctx.Export("discoveryURL", pulumi.Sprintf("%s/v1/environments", endpoint))
	ctx.Export("discoveryRegion", pulumi.String(c.Require("deploymentRegion")))
	ctx.Export("discoveryExecutionArn", api.ExecutionArn)
	return ctx.RegisterResourceOutputs(group, pulumi.Map{})
}

const lambdaTrust = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`

func (group *indexGroup) functionRoute(ctx *pulumi.Context, api *apigatewayv2.Api, integration *apigatewayv2.Integration, handler *lambda.Function, name, method, path, auth string) error {
	_, err := apigatewayv2.NewRoute(ctx, name+"Route", &apigatewayv2.RouteArgs{ApiId: api.ID(), RouteKey: pulumi.String(method + " " + path), AuthorizationType: pulumi.String(auth), Target: pulumi.Sprintf("integrations/%s", integration.ID())}, group.child())
	if err != nil {
		return err
	}
	_, err = lambda.NewPermission(ctx, name+"Permission", &lambda.PermissionArgs{Action: pulumi.String("lambda:InvokeFunction"), Function: handler.Name, Principal: pulumi.String("apigateway.amazonaws.com"), SourceArn: pulumi.Sprintf("%s/$default/%s%s", api.ExecutionArn, method, permissionPath(path))}, group.child())
	return err
}
