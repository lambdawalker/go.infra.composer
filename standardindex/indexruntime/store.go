// Package indexruntime initializes the directory store for index executables.
package indexruntime

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/lambdawalker/go.infra.composer/adapters/awsdiscovery/registry"
)

func Store() registry.Store {
	table := os.Getenv("DISCOVERY_TABLE")
	if table == "" {
		log.Fatal("DISCOVERY_TABLE is required for the index function")
	}
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatal("load AWS configuration for discovery")
	}
	return registry.Store{DB: dynamodb.NewFromConfig(cfg), Table: table}
}
