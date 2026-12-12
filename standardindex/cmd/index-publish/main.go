package main

import (
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.infra.composer/standardindex/indexapi"
	"github.com/lambdawalker/go.infra.composer/standardindex/indexruntime"
)

func main() { lambda.StartHandler(indexapi.Publish(indexruntime.Store())) }
