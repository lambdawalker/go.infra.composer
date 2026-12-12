package stack

import "github.com/pulumi/pulumi/sdk/v3/go/pulumi"

// Keep cloud-console purposes aligned with DiscoveryStack.ArtifactDescriptions
// in deploy.json. Cloudflare uses the shorter summaries below. The infrastructure
// tests check both surfaces and full catalog coverage.
var indexPurposes = map[string]string{
	"api":                              "Exposes the shared environment directory over HTTPS. Public GET lists environments. Separate IAM-authorized POST routes reserve revisions and publish or retire entries.",
	"apiLogs":                          "Keeps shared index API Gateway request IDs with routes and HTTP statuses plus integration errors for 7 days. Use request IDs to investigate failed Lambda invocations. Request and response bodies are excluded.",
	"beginDeploymentEnvironmentChange": "Reserve the next revision for an environment deployment or retirement. Keeps its last published URL available. Requires an IAM-authorized begin request.",
	"beginDeploymentEnvironmentChangeIntegration": "Invokes only beginDeploymentEnvironmentChange from its begin route using the Lambda ARN and API Gateway proxy payload format 2.0.",
	"beginDeploymentEnvironmentChangeLogs":        "Keeps beginDeploymentEnvironmentChange runtime and application logs for 7 days. Use these logs to investigate failures of the begin operation.",
	"beginDeploymentEnvironmentChangeRole":        "Execution identity for beginDeploymentEnvironmentChange. Assumed only by this operation Lambda.",
	"certificateDNS":                              "Publishes the ACM DNS validation CNAME for the shared index hostname in the selected public zone. Retain it while the certificate is used so ACM can renew it.",
	"directory":                                   "Stores published environment IDs and revisions with their public API URLs for this deployment. Revision checks prevent stale updates. Clients read through the index API. Retirement removes a published entry.",
	"domain":                                      "Binds the shared index hostname to a regional API Gateway endpoint with its ACM certificate and TLS 1.2 policy. Clients use this hostname to discover environment URLs.",
	"domainCertificate":                           "Provides the ACM TLS certificate for the shared index HTTPS hostname. DNS validation proves control of that hostname. API Gateway uses the certificate to serve the directory securely.",
	"domainDNS":                                   "Resolves the shared index hostname to the regional API Gateway target. Uses a CNAME in the selected public zone. Cloudflare proxying is disabled.",
	"listDeploymentEnvironments":                  "List published environment IDs and revisions with their public API URLs. Returns the directory write protocol for deployment tools. This function has read-only DynamoDB access.",
	"listDeploymentEnvironmentsIntegration":       "Invokes only listDeploymentEnvironments from its list route using the Lambda ARN and API Gateway proxy payload format 2.0.",
	"listDeploymentEnvironmentsLogs":              "Keeps listDeploymentEnvironments runtime and application logs for 7 days. Use these logs to investigate failures of the list operation.",
	"listDeploymentEnvironmentsRole":              "Execution identity for listDeploymentEnvironments. Assumed only by this operation Lambda.",
	"publishDeploymentEnvironment":                "Publish an environment API URL at its reserved revision. Rejects superseded revisions so stale deployments cannot overwrite newer entries. Requires an IAM-authorized publish request.",
	"publishDeploymentEnvironmentIntegration":     "Invokes only publishDeploymentEnvironment from its publish route using the Lambda ARN and API Gateway proxy payload format 2.0.",
	"publishDeploymentEnvironmentLogs":            "Keeps publishDeploymentEnvironment runtime and application logs for 7 days. Use these logs to investigate failures of the publish operation.",
	"publishDeploymentEnvironmentRole":            "Execution identity for publishDeploymentEnvironment. Assumed only by this operation Lambda.",
	"retireDeploymentEnvironment":                 "Remove an environment from the published directory at its reserved revision. Retains its revision counter to reject stale requests. Requires an IAM-authorized retire request.",
	"retireDeploymentEnvironmentIntegration":      "Invokes only retireDeploymentEnvironment from its retire route using the Lambda ARN and API Gateway proxy payload format 2.0.",
	"retireDeploymentEnvironmentLogs":             "Keeps retireDeploymentEnvironment runtime and application logs for 7 days. Use these logs to investigate failures of the retire operation.",
	"retireDeploymentEnvironmentRole":             "Execution identity for retireDeploymentEnvironment. Assumed only by this operation Lambda.",
	"stage":                                       "Publishes shared index routes on the default API stage with a 5 requests/second rate limit and burst limit of 10. Sends request status and integration errors to the API access log group.",
}

// Cloudflare Free zones limit DNS comments to 100 characters. Keep the full
// purposes above and in deploy.json; these summaries only go to Cloudflare.
var indexDNSComments = map[string]string{
	"certificateDNS": "Validates the shared index TLS certificate with ACM. Keep this CNAME for automatic renewal.",
	"domainDNS":      "Routes the shared index hostname to API Gateway. DNS only; Cloudflare proxy disabled.",
}

func indexDescription(index bool, name string) pulumi.StringPtrInput {
	if !index {
		return nil
	}
	return pulumi.String(indexPurposes[name])
}

func indexTags(index bool, name string) pulumi.StringMap {
	if !index {
		return nil
	}
	return pulumi.StringMap{
		"Component":   pulumi.String("shared-index"),
		"Description": pulumi.String(indexPurposes[name]),
	}
}
