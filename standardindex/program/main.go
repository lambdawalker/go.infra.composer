package main

import (
	"github.com/lambdawalker/go.infra.composer/standardindex/stack"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func main() { pulumi.Run(stack.Run) }
