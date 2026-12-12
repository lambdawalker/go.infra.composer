# Standard environment directory

The four Lambda executables each serve one operation. The stack keeps a directory table and separate execution roles, policies, permissions, integrations and logs for each function.

To customize one operation, build a Go main in your feature and override the corresponding archive in the standard stack's Builds map. Use the same middleware in all four entry points for a deployment-wide policy. Middleware runs in registration order before the handler and reverse order after it. The wrapped handler validates the resulting request. An error after next returns cannot roll back a completed write. Avoid retrying writes from finish hooks. The begin operation reserves a new revision on each successful call.

For example, a publish-only entry point can use the following code:

```go
package main

import (
    "context"

    "github.com/aws/aws-lambda-go/events"
    "github.com/aws/aws-lambda-go/lambda"
    "github.com/lambdawalker/go.infra.composer/standardindex/indexapi"
    "github.com/lambdawalker/go.infra.composer/standardindex/indexruntime"
)

func addRequestID(next indexapi.Handler) indexapi.Handler {
    return func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
        result, err := next(ctx, req)
        if result.Headers == nil {
            result.Headers = map[string]string{}
        }
        result.Headers["X-Request-Id"] = req.RequestContext.RequestID
        return result, err
    }
}

func main() {
    lambda.StartHandler(indexapi.Publish(indexruntime.Store(), addRequestID))
}
```

## Reusing the API custom domain

A client Pulumi stack can import `github.com/lambdawalker/go.infra.composer/standardindex/customdomain` independently of the directory stack. Call `customdomain.ReadSettings` with the stack configuration. When a provider is configured, call `customdomain.Attach(ctx, settings, api, stage, customdomain.Metadata{})` and export the returned HTTPS endpoint. With no provider configured, use the API Gateway endpoint. The helper registers one custom domain per stack using the existing Pulumi logical names. Optional metadata supplies certificate tags, domain tags and Cloudflare comments for the certificate and endpoint DNS records.
