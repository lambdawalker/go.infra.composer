package stack

import (
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/dynamodb"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

type indexFunction struct{ operation, name, method, path, auth, action string }

var indexFunctions = []indexFunction{
	{"list", "listDeploymentEnvironments", "GET", "/v1/environments", "NONE", "dynamodb:Scan"},
	{"begin", "beginDeploymentEnvironmentChange", "POST", "/v1/environments/{environment}/changes/begin", "AWS_IAM", "dynamodb:UpdateItem"},
	{"publish", "publishDeploymentEnvironment", "POST", "/v1/environments/{environment}/changes/publish", "AWS_IAM", "dynamodb:UpdateItem"},
	{"retire", "retireDeploymentEnvironment", "POST", "/v1/environments/{environment}/changes/retire", "AWS_IAM", "dynamodb:UpdateItem"},
}

func permissionPath(path string) string { return strings.ReplaceAll(path, "{environment}", "*") }

// Adopt the old generic handler and its supporting resources as the read-only
// function. The three write functions are new; shared data and URLs stay in place.
func (group *indexGroup) functionChild(operation, oldName string) pulumi.ResourceOption {
	if operation != "list" {
		return group.child()
	}
	return pulumi.Composite(group.child(), pulumi.Aliases([]pulumi.Alias{{Name: pulumi.String(oldName), NoParent: pulumi.Bool(true)}}))
}

func (group *indexGroup) deployIndexFunctions(ctx *pulumi.Context, c *config.Config, api *apigatewayv2.Api) error {
	table, err := dynamodb.NewTable(ctx, "directory", &dynamodb.TableArgs{Tags: indexTags(true, "directory"), BillingMode: pulumi.String("PAY_PER_REQUEST"), HashKey: pulumi.String("id"), Attributes: dynamodb.TableAttributeArray{&dynamodb.TableAttributeArgs{Name: pulumi.String("id"), Type: pulumi.String("S")}}}, group.child(), pulumi.Protect(true))
	if err != nil {
		return err
	}
	for _, f := range indexFunctions {
		role, err := iam.NewRole(ctx, f.name+"Role", &iam.RoleArgs{Description: indexDescription(true, f.name+"Role"), Tags: indexTags(true, f.name+"Role"), AssumeRolePolicy: pulumi.String(lambdaTrust)}, group.functionChild(f.operation, "role"))
		if err != nil {
			return err
		}
		logs, err := cloudwatch.NewLogGroup(ctx, f.name+"Logs", &cloudwatch.LogGroupArgs{Tags: indexTags(true, f.name+"Logs"), RetentionInDays: pulumi.Int(7)}, group.functionChild(f.operation, "logs"))
		if err != nil {
			return err
		}
		policy, err := iam.NewRolePolicy(ctx, f.name+"Policy", &iam.RolePolicyArgs{Role: role.Name, Policy: pulumi.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":[%q],"Resource":%q},{"Effect":"Allow","Action":["logs:CreateLogStream","logs:PutLogEvents"],"Resource":%q}]}`, f.action, table.Arn, pulumi.Sprintf("%s:*", logs.Arn))}, group.functionChild(f.operation, "policy"))
		if err != nil {
			return err
		}
		options := pulumi.Composite(group.functionChild(f.operation, "handler"), pulumi.DependsOn([]pulumi.Resource{policy}))
		function, err := lambda.NewFunction(ctx, f.name, &lambda.FunctionArgs{
			Description: indexDescription(true, f.name), Tags: indexTags(true, f.name), Code: pulumi.NewFileArchive(c.Require(f.operation + "Archive")), Role: role.Arn,
			Handler: pulumi.String("bootstrap"), Runtime: pulumi.String("provided.al2023"), Architectures: pulumi.StringArray{pulumi.String("arm64")}, MemorySize: pulumi.Int(128), Timeout: pulumi.Int(10),
			LoggingConfig: &lambda.FunctionLoggingConfigArgs{LogFormat: pulumi.String("Text"), LogGroup: logs.Name},
			Environment:   &lambda.FunctionEnvironmentArgs{Variables: pulumi.StringMap{"DISCOVERY_TABLE": table.Name}},
		}, options)
		if err != nil {
			return err
		}
		integration, err := apigatewayv2.NewIntegration(ctx, f.name+"Integration", &apigatewayv2.IntegrationArgs{Description: indexDescription(true, f.name+"Integration"), ApiId: api.ID(), IntegrationType: pulumi.String("AWS_PROXY"), IntegrationUri: function.Arn, IntegrationMethod: pulumi.String("POST"), PayloadFormatVersion: pulumi.String("2.0")}, group.functionChild(f.operation, "integration"))
		if err != nil {
			return err
		}
		if err := group.functionRoute(ctx, api, integration, function, f.operation, f.method, f.path, f.auth); err != nil {
			return err
		}
		ctx.Export(f.operation+"LambdaLogGroup", logs.Name)
		if f.operation == "list" {
			ctx.Export("lambdaLogGroup", logs.Name)
		}
	}
	return nil
}
