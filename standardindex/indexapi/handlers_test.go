package indexapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.infra.composer/discovery"
)

type directory struct {
	generation int64
	published  *discovery.Entry
	calls      int
	err        error
}

func (d *directory) List(context.Context) ([]discovery.Entry, error) {
	d.calls++
	if d.err != nil {
		return nil, d.err
	}
	if d.published == nil {
		return nil, nil
	}
	return []discovery.Entry{*d.published}, nil
}
func (d *directory) Begin(context.Context, string) (int64, error) {
	d.calls++
	if d.err != nil {
		return 0, d.err
	}
	d.generation++
	return d.generation, nil
}
func (d *directory) Publish(_ context.Context, entry discovery.Entry) error {
	d.calls++
	if d.err != nil {
		return d.err
	}
	if entry.Revision != d.generation {
		return discovery.ErrSuperseded
	}
	d.published = &entry
	return nil
}
func (d *directory) Retire(_ context.Context, _ string, revision int64) error {
	d.calls++
	if d.err != nil {
		return d.err
	}
	if revision != d.generation {
		return discovery.ErrSuperseded
	}
	d.published = nil
	return nil
}

func request(operation, body string) events.APIGatewayV2HTTPRequest {
	method, path := "POST", discovery.Path+"/dev/changes/"+operation
	if operation == "list" {
		method, path = "GET", discovery.Path
	}
	return events.APIGatewayV2HTTPRequest{Version: "2.0", RawPath: path, RouteKey: method + " " + path, Body: body, RequestContext: events.APIGatewayV2HTTPRequestContext{
		HTTP:       events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: method, Path: path},
		Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{IAM: &events.APIGatewayV2HTTPRequestContextAuthorizerIAMDescription{UserARN: "arn:aws:iam::123456789012:role/publisher"}},
	}}
}
func invoke(t *testing.T, h lambda.Handler, event events.APIGatewayV2HTTPRequest) events.APIGatewayV2HTTPResponse {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := h.Invoke(t.Context(), payload)
	if err != nil {
		t.Fatal("Lambda adapter failure", err)
	}
	var response events.APIGatewayV2HTTPResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestSeparateHandlersPreservePublicationAndRevisionFencing(t *testing.T) {
	store := &directory{generation: 1, published: &discovery.Entry{ID: "dev", Revision: 1, Configuration: discovery.Configuration{APIURL: "https://old.example"}}}
	list, begin, publish, retire := List(store), Begin(store), Publish(store), Retire(store)
	checkListing := func(want string) {
		t.Helper()
		event := request("list", "")
		event.RequestContext.Authorizer = nil
		response := invoke(t, list, event)
		var result struct {
			discovery.Index
			ChangeProtocol string `json:"changeProtocol"`
		}
		if json.Unmarshal([]byte(response.Body), &result) != nil || response.StatusCode != 200 || result.SchemaVersion != 1 || result.ChangeProtocol != "operation-paths-v1" || result.Environments == nil {
			t.Fatalf("bad directory: %+v", response)
		}
		if want == "" {
			if len(result.Environments) != 0 {
				t.Fatal("retired listing remains")
			}
		} else if len(result.Environments) != 1 || result.Environments[0].Configuration.APIURL != want {
			t.Fatal(result)
		}
	}
	result := invoke(t, begin, request("begin", `{"operation":"begin"}`))
	if result.StatusCode != 200 || result.Body != `{"revision":2}` {
		t.Fatal(result)
	}
	checkListing("https://old.example")
	for _, tc := range []struct {
		h        lambda.Handler
		op, body string
		status   int
	}{
		{publish, "publish", `{"operation":"publish","revision":1,"configuration":{"apiUrl":"https://stale.example"}}`, 409},
		{publish, "publish", `{"operation":"publish","revision":2,"configuration":{"apiUrl":"https://new.example"}}`, 204},
		{retire, "retire", `{"operation":"retire","revision":1}`, 409},
	} {
		if got := invoke(t, tc.h, request(tc.op, tc.body)); got.StatusCode != tc.status {
			t.Fatal(got)
		}
	}
	checkListing("https://new.example")
	if got := invoke(t, retire, request("retire", `{"operation":"retire","revision":2}`)); got.StatusCode != 204 {
		t.Fatal(got)
	}
	checkListing("")
	if got := invoke(t, begin, request("begin", `{"operation":"begin"}`)); got.Body != `{"revision":3}` {
		t.Fatal("retirement reset generation", got)
	}
}

func TestOperationIsolationAndValidation(t *testing.T) {
	valid := map[string]string{"begin": `{"operation":"begin"}`, "publish": `{"operation":"publish","revision":1,"configuration":{"apiUrl":"https://dev.example"}}`, "retire": `{"operation":"retire","revision":1}`}
	for operation, body := range valid {
		t.Run(operation, func(t *testing.T) {
			store := &directory{}
			handlers := map[string]lambda.Handler{"begin": Begin(store), "publish": Publish(store), "retire": Retire(store)}
			h := handlers[operation]
			for _, tc := range []struct {
				name   string
				modify func(*events.APIGatewayV2HTTPRequest)
				status int
			}{
				{"missing IAM", func(e *events.APIGatewayV2HTTPRequest) { e.RequestContext.Authorizer = nil }, 403},
				{"empty IAM identity", func(e *events.APIGatewayV2HTTPRequest) { e.RequestContext.Authorizer.IAM.UserARN = "" }, 403},
				{"legacy path", func(e *events.APIGatewayV2HTTPRequest) { e.RawPath = discovery.Path + "/dev/changes" }, 404},
				{"wrong method", func(e *events.APIGatewayV2HTTPRequest) { e.RequestContext.HTTP.Method = "GET" }, 404},
				{"invalid environment", func(e *events.APIGatewayV2HTTPRequest) { e.RawPath = discovery.Path + "/../changes/" + operation }, 404},
				{"unknown field", func(e *events.APIGatewayV2HTTPRequest) { e.Body = strings.TrimSuffix(body, "}") + `,"secret":"value"}` }, 400},
				{"trailing JSON", func(e *events.APIGatewayV2HTTPRequest) { e.Body += " {}" }, 400},
				{"encoded body", func(e *events.APIGatewayV2HTTPRequest) { e.IsBase64Encoded = true }, 400},
				{"large body", func(e *events.APIGatewayV2HTTPRequest) { e.Body = strings.Repeat("x", 4097) }, 413},
				{"invalid revision or configuration", func(e *events.APIGatewayV2HTTPRequest) { e.Body = `{"operation":"` + operation + `","revision":-1}` }, 400},
			} {
				t.Run(tc.name, func(t *testing.T) {
					event := request(operation, body)
					tc.modify(&event)
					if got := invoke(t, h, event); got.StatusCode != tc.status {
						t.Fatalf("want %d got %+v", tc.status, got)
					}
				})
			}
			for other, otherBody := range valid {
				if other != operation {
					if got := invoke(t, h, request(other, otherBody)); got.StatusCode != 404 {
						t.Fatal("cross-operation path accepted", got)
					}
					event := request(operation, otherBody)
					if got := invoke(t, h, event); got.StatusCode != 400 {
						t.Fatal("cross-operation body accepted", got)
					}
				}
			}
			if store.calls != 0 {
				t.Fatalf("invalid request reached storage %d times", store.calls)
			}
		})
	}
	store := &directory{}
	if got := invoke(t, List(store), request("begin", valid["begin"])); got.StatusCode != 404 || store.calls != 0 {
		t.Fatal("read Lambda accepts writes", got)
	}
}

func TestStorageErrorsAreBoundedAndPrivate(t *testing.T) {
	store := &directory{err: errors.New("private database details")}
	for op, h := range map[string]lambda.Handler{"list": List(store), "begin": Begin(store), "publish": Publish(store), "retire": Retire(store)} {
		body := `{"operation":"` + op + `"}`
		if op == "publish" {
			body = `{"operation":"publish","revision":1,"configuration":{"apiUrl":"https://dev.example"}}`
		}
		if op == "retire" {
			body = `{"operation":"retire","revision":1}`
		}
		response := invoke(t, h, request(op, body))
		if response.StatusCode != http.StatusServiceUnavailable || strings.Contains(response.Body, "private") {
			t.Fatal(response)
		}
	}
}

func TestMiddlewareAroundBegin(t *testing.T) {
	store := &directory{}
	var order []string
	outer := func(next Handler) Handler {
		return func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
			order = append(order, "start")
			req.Body = `{"operation":"begin"}`
			result, err := next(ctx, req)
			order = append(order, "finish")
			result.Headers = map[string]string{"X-Test": "done"}
			return result, err
		}
	}
	inner := func(next Handler) Handler {
		return func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
			order = append(order, "inner")
			return next(ctx, req)
		}
	}
	got := invoke(t, Begin(store, outer, inner), request("begin", "invalid"))
	if store.calls != 1 || got.StatusCode != http.StatusOK || got.Headers["X-Test"] != "done" || strings.Join(order, ",") != "start,inner,finish" {
		t.Fatalf("calls=%d response=%+v order=%v", store.calls, got, order)
	}
	reject := func(Handler) Handler {
		return func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
			return failure(403), nil
		}
	}
	if got := invoke(t, Begin(store, reject), request("begin", "{}")); got.StatusCode != 403 || store.calls != 1 {
		t.Fatal("rejected request reached storage")
	}
}
