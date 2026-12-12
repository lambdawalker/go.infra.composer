package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/lambdawalker/go.infra.composer/discovery"
)

// Only controlled diagnostics may be persisted in the nonsecret registry.
// Response bodies, redirect locations, and raw transport errors stay out.
type indexProbeError struct {
	endpoint, detail string
	retryable        bool
	cause            error
}

func (e *indexProbeError) Error() string {
	return fmt.Sprintf("shared index endpoint %s: %s", e.endpoint, e.detail)
}
func (e *indexProbeError) Unwrap() error { return e.cause }

func indexFailureMessage(err error) string {
	var failure *indexProbeError
	if errors.As(err, &failure) {
		return failure.Error() + ". After resolving it, run Check index status."
	}
	return "Index operation failed. Review the operation log and retry."
}

func probeIndex(ctx context.Context, endpoint string) error {
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return probeIndexWithClient(ctx, endpoint, client)
}

func probeIndexWithClient(ctx context.Context, endpoint string, client *http.Client) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid shared index endpoint URL")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("invalid shared index endpoint URL")
	}
	response, err := client.Do(request)
	if err != nil {
		return indexTransportFailure(ctx, endpoint, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail := fmt.Sprintf("HTTP %d", response.StatusCode)
		switch {
		case response.StatusCode >= 500:
			detail += "; check API Gateway integration and Lambda logs"
		case response.StatusCode == http.StatusNotFound:
			detail += "; check the custom-domain mapping and /v1/environments route"
		case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
			detail += "; the environment directory must allow public GET requests"
		case response.StatusCode >= 300 && response.StatusCode < 400:
			detail += "; redirects are not accepted"
		}
		if requestID := response.Header.Get("apigw-requestid"); pattern(`^[A-Za-z0-9+=/_-]{1,128}$`, requestID) {
			detail += " (API Gateway request ID " + requestID + ")"
		}
		return &indexProbeError{endpoint: endpoint, detail: detail, retryable: response.StatusCode >= 500 || response.StatusCode == 404 || response.StatusCode == 429}
	}
	const maxBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return indexTransportFailure(ctx, endpoint, err)
	}
	if len(body) > maxBody {
		return &indexProbeError{endpoint: endpoint, detail: "HTTP 200 response exceeds the 1 MiB directory limit"}
	}
	var index discovery.Index
	if json.Unmarshal(body, &index) != nil {
		return &indexProbeError{endpoint: endpoint, detail: "HTTP 200 response is not a valid JSON environment directory"}
	}
	if index.SchemaVersion != 1 || index.Environments == nil {
		return &indexProbeError{endpoint: endpoint, detail: "HTTP 200 response is not a schemaVersion 1 environment directory with an environments array"}
	}
	return nil
}

func indexTransportFailure(ctx context.Context, endpoint string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	failure := describeTransportFailure(err)
	failure.endpoint = endpoint
	return failure
}

func describeTransportFailure(err error) *indexProbeError {
	failure := &indexProbeError{detail: "connection failed; check connectivity and proxy settings", retryable: true, cause: err}
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.As(err, &dns):
		failure.detail = "DNS lookup failed; check the hostname's DNS records and delegation"
		if dns.IsNotFound {
			failure.detail = "DNS hostname not found; wait for DNS propagation or check the record and delegation"
		} else if dns.IsTimeout {
			failure.detail = "DNS lookup timed out; check the local resolver and connectivity"
		}
	case errors.As(err, &certificate):
		failure.detail = "TLS certificate verification failed; check the custom domain certificate and local trust store"
		var hostname x509.HostnameError
		var authority x509.UnknownAuthorityError
		var invalid x509.CertificateInvalidError
		switch {
		case errors.As(certificate.Err, &hostname):
			failure.detail = "TLS certificate does not cover the endpoint hostname; check DNS and the API Gateway custom domain certificate"
		case errors.As(certificate.Err, &authority):
			failure.detail = "TLS certificate issuer is untrusted; check the served certificate chain and local trust store"
		case errors.As(certificate.Err, &invalid) && invalid.Reason == x509.Expired:
			failure.detail = "TLS certificate is outside its validity period; check the certificate dates and system clock"
		}
	case errors.As(err, &timeout) && timeout.Timeout():
		failure.detail = "request timed out; check connectivity and API Gateway/Lambda readiness"
	}
	return failure
}

func awaitIndex(ctx context.Context, endpoint string) error {
	if wizard(ctx).browser == nil {
		wizard(ctx).note("Waiting up to 2 minutes for the shared index endpoint to become ready.")
	}
	return waitForIndex(ctx, endpoint, 2*time.Minute, 5*time.Second, probeIndex)
}

func waitForIndex(ctx context.Context, endpoint string, timeout, interval time.Duration, probe func(context.Context, string) error) (result error) {
	parent := ctx
	update := func(int, string) {}
	if session := wizard(ctx).browser; session != nil {
		var finish func() error
		ctx, update, finish = session.BeginReadiness(ctx, endpoint, http.MethodGet, http.StatusOK)
		defer func() {
			if err := finish(); err != nil {
				result = err
			}
		}()
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	deadline, bounded := ctx.Deadline()
	var last error
	observation := ""
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil || (bounded && !time.Now().Before(deadline)) {
			break
		}
		update(attempt, observation)
		err := probe(ctx, endpoint)
		// Preserve the last useful failure when an in-flight attempt exhausts the budget.
		if ctx.Err() != nil || (bounded && !time.Now().Before(deadline)) {
			break
		}
		if err == nil {
			return nil
		}
		var failure *indexProbeError
		if !errors.As(err, &failure) || !failure.retryable {
			return err
		}
		last = err
		observation = failure.detail
		update(attempt, observation)
		wizard(ctx).note(failure.Error() + "; retrying shortly.")
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return fmt.Errorf("shared index readiness timed out after %s; the applied stack is retained. Run Check index status after resolving the failure: %w", timeout, errors.Join(context.DeadlineExceeded, last))
}
