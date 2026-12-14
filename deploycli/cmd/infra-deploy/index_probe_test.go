package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestIndexProbeHTTPDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, body, message string
		status              int
		retry               bool
	}{
		{"server error", "private response", "HTTP 500", 500, true},
		{"mapping", "private response", "custom-domain mapping", 404, true},
		{"throttle", "private response", "HTTP 429", 429, true},
		{"authorization", "private response", "public GET", 403, false},
		{"redirect", "private response", "redirects are not accepted", 302, false},
		{"malformed", "private response", "valid JSON", 200, false},
		{"wrong schema", `{"schemaVersion":2,"environments":[]}`, "schemaVersion 1", 200, false},
		{"missing array", `{"schemaVersion":1}`, "environments array", 200, false},
		{"trailing data", `{"schemaVersion":1,"environments":[]} "private response"`, "valid JSON", 200, false},
		{"oversized", `{"schemaVersion":1,"environments":[]}` + strings.Repeat(" ", 1<<20), "1 MiB", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet {
					t.Error("probe must be read-only")
				}
				w.Header().Set("Location", "/private-redirect")
				w.Header().Set("apigw-requestid", "request-123=")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			err := probeIndex(t.Context(), server.URL)
			var failure *indexProbeError
			if !errors.As(err, &failure) || failure.retryable != tc.retry || !strings.Contains(err.Error(), tc.message) || !strings.Contains(err.Error(), server.URL) {
				t.Fatalf("failure = %v", err)
			}
			if strings.Contains(err.Error(), "private") || requests.Load() != 1 {
				t.Fatalf("probe leaked data or followed a redirect: %v", err)
			}
			if tc.status != 200 && !strings.Contains(err.Error(), "request-123=") {
				t.Fatalf("missing API Gateway request ID: %v", err)
			}
		})
	}
}

type indexRoundTrip func(*http.Request) (*http.Response, error)

func (f indexRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type indexReadFailure struct{}

func (indexReadFailure) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }

func TestIndexProbeTransportDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		cause         error
		retry         bool
	}{
		{"DNS", "DNS hostname not found", &net.DNSError{Err: "private transport error", IsNotFound: true}, true},
		{"DNS timeout", "DNS lookup timed out", &net.DNSError{Err: "private transport error", IsTimeout: true}, true},
		{"TLS", "TLS certificate", &tls.CertificateVerificationError{Err: errors.New("private transport error")}, true},
		{"hostname mismatch", "does not cover", &tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "private"}}, true},
		{"untrusted issuer", "issuer is untrusted", &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{Cert: &x509.Certificate{}}}, true},
		{"expired", "validity period", &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}}, true},
		{"timeout", "request timed out", context.DeadlineExceeded, true},
		{"connection", "connection failed", errors.New("private transport error"), true},
		{"body timeout", "request timed out", context.DeadlineExceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: indexRoundTrip(func(*http.Request) (*http.Response, error) {
				if tc.name == "body timeout" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(indexReadFailure{})}, nil
				}
				return nil, tc.cause
			})}
			err := probeIndexWithClient(t.Context(), "https://index.example.test/v1/environments", client)
			var failure *indexProbeError
			if !errors.As(err, &failure) || failure.retryable != tc.retry || !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("failure = %v", err)
			}
			if strings.Contains(indexFailureMessage(err), "private") {
				t.Fatalf("raw transport error persisted: %v", err)
			}
		})
	}
	for _, endpoint := range []string{"https://user:private@index.example.test/", "https://index.example.test/?token=private", "https://index.example.test/#private", "private"} {
		if err := probeIndex(t.Context(), endpoint); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("unsafe endpoint: %v", err)
		}
	}
}

func TestIndexReadinessRetriesWithinBudget(t *testing.T) {
	for _, mode := range []string{"recovers", "permanent", "exhausted", "in-flight deadline", "cancel wait", "cancel request"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if strings.HasPrefix(mode, "cancel") {
					go func() { time.Sleep(time.Second); cancel() }()
				}
				attempts := 0
				started := time.Now()
				err := waitForIndex(ctx, "https://index.example.test/v1/environments", 15*time.Second, 5*time.Second, func(ctx context.Context, endpoint string) error {
					attempts++
					if mode == "cancel request" || (mode == "in-flight deadline" && attempts == 2) {
						<-ctx.Done()
						return ctx.Err()
					}
					if mode == "recovers" && attempts == 3 {
						return nil
					}
					return &indexProbeError{endpoint: endpoint, detail: "HTTP 503", retryable: mode != "permanent"}
				})
				switch mode {
				case "recovers":
					if err != nil || attempts != 3 || time.Since(started) != 10*time.Second {
						t.Fatalf("attempts=%d, err=%v", attempts, err)
					}
				case "permanent":
					if err == nil || attempts != 1 || time.Since(started) != 0 {
						t.Fatalf("permanent error retried: %v", err)
					}
				case "exhausted", "in-flight deadline":
					wantAttempts := 3
					if mode == "in-flight deadline" {
						wantAttempts = 2
					}
					if !errors.Is(err, context.DeadlineExceeded) || attempts != wantAttempts || !strings.Contains(err.Error(), "HTTP 503") || time.Since(started) != 15*time.Second {
						t.Fatalf("lost failure or unbounded retries: %v", err)
					}
				default:
					if !errors.Is(err, context.Canceled) || attempts != 1 || time.Since(started) != time.Second {
						t.Fatalf("cancellation not honored: %v", err)
					}
				}
			})
		})
	}
}

func TestCompleteIndexRetainsOutputsAndRecoversWithoutApply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mock executables")
	}
	var healthy atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"schemaVersion":1,"environments":[]}`))
	}))
	defer server.Close()
	root, home, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{Stack: "shared", PulumiProject: "email-discovery"}
	_, _, central, err := cli.projectPaths(t.Context(), root, "index-lion", false)
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(central, "shared")
	if err := privateDirectory(private); err != nil {
		t.Fatal(err)
	}
	mock, err := os.ReadFile("testdata/tools.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "pulumi"), mock, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(root, "commands.jsonl")
	t.Setenv("MOCK_LOG", log)
	applied := time.Now().UTC().Add(-time.Hour)
	record := sharedIndexRecord{Version: 1, Deployment: "index-lion", PulumiProject: "email-discovery", Stack: cli.spec.sharedIndexSpec("index-lion").Stack,
		Account: "123456789012", Region: "us-east-2", Backend: "s3://fixture/index", Profile: "fixture", Status: "checking", AppliedAt: applied}
	outputs := indexOutputs{DiscoveryURL: server.URL + "/v1/environments", DiscoveryRegion: record.Region, DiscoveryExecutionARN: "arn:aws:execute-api:us-east-2:123456789012:fixture"}
	raw, err := json.Marshal(outputs)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOCK_INDEX_OUTPUTS", string(raw))
	check := func(ctx context.Context, endpoint string) error {
		var stored indexOutputs
		if err := readDeploymentJSON(filepath.Join(private, "outputs.json"), &stored); err != nil || stored != outputs {
			t.Fatalf("outputs not persisted before probe: %+v, %v", stored, err)
		}
		if cli.indexWorkspace(root, record.Deployment).Index.Ready {
			t.Fatal("checking state allowed environment deployment")
		}
		return probeIndexWithClient(ctx, endpoint, server.Client())
	}
	if err := completeSharedIndex(t.Context(), root, private, &record, check); err == nil {
		t.Fatal("unhealthy endpoint accepted")
	}
	saved, err := cli.savedSharedIndex(central, record.Deployment)
	if err != nil || saved.Status != "failed" || saved.URL != outputs.DiscoveryURL || saved.ExecutionARN != outputs.DiscoveryExecutionARN || !saved.AppliedAt.Equal(applied) || saved.CheckedAt.IsZero() || !strings.Contains(saved.LastError, "HTTP 500") {
		t.Fatalf("failed probe lost deployed state: %+v, %v", saved, err)
	}
	if cli.indexWorkspace(root, record.Deployment).Index.Ready {
		t.Fatal("failed index allowed environment deployment")
	}
	stopped := errors.New("readiness check stopped by user")
	err = completeSharedIndex(t.Context(), root, private, &saved, func(_ context.Context, endpoint string) error {
		return (historyURLCheck{URL: endpoint, Directory: true}).unverified(stopped)
	})
	if !errors.Is(err, stopped) {
		t.Fatal(err)
	}
	saved, err = cli.savedSharedIndex(central, record.Deployment)
	if err != nil || saved.Status != "inconclusive" || !saved.AppliedAt.Equal(applied) || !strings.Contains(saved.LastError, outputs.DiscoveryURL) || !strings.Contains(saved.LastError, stopped.Error()) || cli.indexWorkspace(root, record.Deployment).Index.Ready {
		t.Fatalf("interrupted verification: %+v, %v", saved, err)
	}
	healthy.Store(true)
	if err := completeSharedIndex(t.Context(), root, private, &saved, check); err != nil {
		t.Fatal(err)
	}
	saved, err = cli.requireSavedIndex(central, record.Deployment)
	if err != nil || saved.LastError != "" || !saved.AppliedAt.Equal(applied) || !cli.indexWorkspace(root, record.Deployment).Index.Ready {
		t.Fatalf("status recovery failed: %+v, %v", saved, err)
	}
	commands, err := os.ReadFile(log)
	if err != nil || strings.Contains(string(commands), `"up"`) || strings.Contains(string(commands), `"preview"`) {
		t.Fatalf("recovery attempted redeployment: %s, %v", commands, err)
	}
}
