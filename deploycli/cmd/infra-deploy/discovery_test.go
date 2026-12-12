package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/lambdawalker/go.infra.composer/discovery"
)

func TestDiscoveryPublishesOnlyMappedOutputs(t *testing.T) {
	spec := discoverySpec{
		APIURL: "mobileURL", CognitoIssuer: "issuer", CognitoUserPoolID: "pool", CognitoClientID: "client",
		ProbeMethod: "POST", ProbePath: "/v1/verification/status", ProbeStatus: http.StatusUnauthorized,
	}
	outputs := []string{"mobileURL", "issuer", "pool", "client"}
	if err := spec.validate(outputs); err != nil {
		t.Fatal(err)
	}
	if err := spec.validate(outputs[:3]); err == nil {
		t.Fatal("accepted an output outside the public allowlist")
	}
	entry, err := spec.fromOutputs([]byte(`{
		"mobileURL":"https://dev.components.example", "issuer":"https://issuer.example/pool",
		"pool":"us-east-2_demo", "client":"demo-client", "secret":"private-key"
	}`))
	if err != nil || entry.APIURL != "https://dev.components.example" {
		t.Fatalf("map discovery outputs: %+v %v", entry, err)
	}
	raw, err := json.Marshal(entry)
	if err != nil || strings.Contains(string(raw), "private-key") {
		t.Fatalf("unexpected discovery output: %s %v", raw, err)
	}
}

func TestDiscoverySignedLifecycle(t *testing.T) {
	for _, protocol := range []string{"", "operation-paths-v1"} {
		t.Run("protocol="+protocol, func(t *testing.T) {
			var operations []string
			var mu sync.Mutex
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if r.URL.Path != discovery.Path {
						t.Error("unexpected directory path")
					}
					fmt.Fprintf(w, `{"schemaVersion":1,"environments":[],"changeProtocol":%q}`, protocol)
					return
				}
				if !strings.Contains(r.Header.Get("Authorization"), "/us-east-2/execute-api/aws4_request") {
					t.Error("unexpected discovery route or request signature")
				}
				var c discovery.Change
				if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
					t.Error(err)
				}
				want := discovery.Path + "/dev/changes"
				if protocol != "" {
					want += "/" + c.Operation
				}
				if r.URL.Path != want {
					t.Errorf("path=%s want=%s", r.URL.Path, want)
				}
				mu.Lock()
				operations = append(operations, c.Operation)
				mu.Unlock()
				if c.Operation == "begin" {
					fmt.Fprint(w, `{"revision":17}`)
					return
				}
				if c.Revision != 17 {
					t.Error("update did not use the reserved revision")
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			client := discoveryClient{
				discoveryTarget: discoveryTarget{URL: server.URL + discovery.Path, Region: "us-east-2"},
				environment:     "dev", credentials: credentials.NewStaticCredentialsProvider("fixture", "fixture", ""), http: server.Client(),
			}
			ctx := t.Context()
			revision, err := client.begin(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, change := range []discovery.Change{
				{Operation: "publish", Revision: revision, Configuration: &discovery.Configuration{APIURL: "https://dev.example"}},
				{Operation: "retire", Revision: revision},
			} {
				if _, err := client.change(ctx, change); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if strings.Join(operations, ",") != "begin,publish,retire" {
				t.Fatalf("unexpected operations %v", operations)
			}
		})
	}
}

func TestDiscoveryRejectsInvalidCapabilitiesBeforeWriting(t *testing.T) {
	for _, body := range []string{`{}`, `{"schemaVersion":1,"environments":[],"changeProtocol":"https://other.test"}`, `{"schemaVersion":2,"environments":[]}`, `{"schemaVersion":1,"environments":[]} {}`, strings.Repeat("x", (1<<20)+1)} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Error("wrote before validating protocol")
			}
			fmt.Fprint(w, body)
		}))
		client := discoveryClient{discoveryTarget: discoveryTarget{URL: server.URL + discovery.Path, Region: "us-east-2"}, environment: "dev", http: server.Client()}
		if _, err := client.begin(t.Context(), t.TempDir()); err == nil {
			t.Error("invalid directory accepted")
		}
		server.Close()
	}
}

func TestDiscoveryWriteFailureDoesNotFallBack(t *testing.T) {
	for _, status := range []int{403, 404, 409, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			writes := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					fmt.Fprint(w, `{"schemaVersion":1,"environments":[],"changeProtocol":"operation-paths-v1"}`)
					return
				}
				writes++
				if r.URL.Path != discovery.Path+"/dev/changes/begin" {
					t.Error("unexpected write route")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			client := discoveryClient{discoveryTarget: discoveryTarget{URL: server.URL + discovery.Path, Region: "us-east-2"}, environment: "dev", http: server.Client(), credentials: credentials.NewStaticCredentialsProvider("fixture", "fixture", "")}
			if _, err := client.begin(t.Context(), t.TempDir()); err == nil || writes != 1 {
				t.Fatalf("failure caused fallback or was ignored: writes=%d err=%v", writes, err)
			}
		})
	}
}

func TestInteractiveReadinessContinuesPastOriginalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.WithValue(t.Context(), wizardKey{}, new(wizardweb.Session))
		attempts := 0
		client := &http.Client{Transport: indexRoundTrip(func(*http.Request) (*http.Response, error) {
			attempts++
			status := http.StatusServiceUnavailable
			if attempts == 43 {
				status = http.StatusOK
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		spec := discoverySpec{ProbePath: "/health", ProbeMethod: "GET", ProbeStatus: 200}
		if err := spec.ready(ctx, client, discovery.Configuration{APIURL: "https://example.test"}); err != nil || attempts != 43 {
			t.Fatalf("attempts=%d err=%v", attempts, err)
		}
	})
}
