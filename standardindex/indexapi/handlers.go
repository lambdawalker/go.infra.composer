// Package indexapi supplies one Lambda handler per directory operation.
package indexapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.infra.composer/discovery"
)

type Lister interface {
	List(context.Context) ([]discovery.Entry, error)
}
type Beginner interface {
	Begin(context.Context, string) (int64, error)
}
type Publisher interface {
	Publish(context.Context, discovery.Entry) error
}
type Retirer interface {
	Retire(context.Context, string, int64) error
}

type handler func(context.Context, events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse

// Handler is the typed invocation wrapped by middleware. Store failures are
// represented by HTTP responses. Middleware can also return an invocation error.
type Handler func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error)
type Middleware func(Handler) Handler

func adapt(middleware []Middleware, h handler) lambda.Handler {
	var next Handler = func(ctx context.Context, event events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		return h(ctx, event), nil
	}
	for i := len(middleware) - 1; i >= 0; i-- {
		next = middleware[i](next)
	}
	return lambda.NewHandler(next)
}

func List(store Lister, middleware ...Middleware) lambda.Handler {
	return adapt(middleware, func(ctx context.Context, event events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse {
		if event.RequestContext.HTTP.Method != http.MethodGet || event.RawPath != discovery.Path {
			return failure(http.StatusNotFound)
		}
		entries, err := store.List(ctx)
		if err != nil {
			return failure(http.StatusServiceUnavailable)
		}
		if entries == nil {
			entries = []discovery.Entry{}
		}
		slices.SortFunc(entries, func(a, b discovery.Entry) int { return strings.Compare(a.ID, b.ID) })
		return response(http.StatusOK, struct {
			discovery.Index
			ChangeProtocol string `json:"changeProtocol"`
		}{discovery.Index{SchemaVersion: 1, Environments: entries}, "operation-paths-v1"})
	})
}

func Begin(store Beginner, middleware ...Middleware) lambda.Handler {
	return adapt(middleware, func(ctx context.Context, event events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse {
		id, change, status := decodeChange(event, "begin")
		if status != 0 {
			return failure(status)
		}
		if change.Revision != 0 || change.Configuration != nil {
			return failure(http.StatusBadRequest)
		}
		revision, err := store.Begin(ctx, id)
		if err != nil {
			return storageFailure(err)
		}
		return response(http.StatusOK, discovery.Receipt{Revision: revision})
	})
}

func Publish(store Publisher, middleware ...Middleware) lambda.Handler {
	return adapt(middleware, func(ctx context.Context, event events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse {
		id, change, status := decodeChange(event, "publish")
		if status != 0 {
			return failure(status)
		}
		if change.Revision < 1 || change.Configuration == nil || change.Configuration.Validate() != nil {
			return failure(http.StatusBadRequest)
		}
		if err := store.Publish(ctx, discovery.Entry{ID: id, Revision: change.Revision, Configuration: *change.Configuration}); err != nil {
			return storageFailure(err)
		}
		return response(http.StatusNoContent, nil)
	})
}

func Retire(store Retirer, middleware ...Middleware) lambda.Handler {
	return adapt(middleware, func(ctx context.Context, event events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse {
		id, change, status := decodeChange(event, "retire")
		if status != 0 {
			return failure(status)
		}
		if change.Revision < 1 || change.Configuration != nil {
			return failure(http.StatusBadRequest)
		}
		if err := store.Retire(ctx, id, change.Revision); err != nil {
			return storageFailure(err)
		}
		return response(http.StatusNoContent, nil)
	})
}

// Shared transport validation cannot dispatch to another operation. Every entry
// point supplies a fixed operation and a store exposing only its own method.
func decodeChange(event events.APIGatewayV2HTTPRequest, operation string) (string, discovery.Change, int) {
	var change discovery.Change
	id, prefix := strings.CutPrefix(event.RawPath, discovery.Path+"/")
	id, suffix := strings.CutSuffix(id, "/changes/"+operation)
	if event.RequestContext.HTTP.Method != http.MethodPost || !prefix || !suffix || !discovery.ValidEnvironment(id) {
		return "", change, http.StatusNotFound
	}
	if a := event.RequestContext.Authorizer; a == nil || a.IAM == nil || a.IAM.UserARN == "" {
		return "", change, http.StatusForbidden
	}
	if len(event.Body) > 4096 {
		return "", change, http.StatusRequestEntityTooLarge
	}
	if event.IsBase64Encoded {
		return "", change, http.StatusBadRequest
	}
	d := json.NewDecoder(strings.NewReader(event.Body))
	d.DisallowUnknownFields()
	if d.Decode(&change) != nil || d.Decode(new(any)) != io.EOF || change.Operation != operation {
		return "", change, http.StatusBadRequest
	}
	return id, change, 0
}

func storageFailure(err error) events.APIGatewayV2HTTPResponse {
	if errors.Is(err, discovery.ErrSuperseded) {
		return failure(http.StatusConflict)
	}
	return failure(http.StatusServiceUnavailable)
}

func failure(status int) events.APIGatewayV2HTTPResponse {
	return response(status, map[string]string{"error": http.StatusText(status)})
}

func response(status int, value any) events.APIGatewayV2HTTPResponse {
	body := ""
	if value != nil {
		encoded, _ := json.Marshal(value)
		body = string(encoded)
	}
	return events.APIGatewayV2HTTPResponse{StatusCode: status, Body: body, Headers: map[string]string{"Content-Type": "application/json", "Cache-Control": "no-store"}}
}
