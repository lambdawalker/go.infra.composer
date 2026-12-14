package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

type historyURLCheck struct {
	URL, Method string
	Expected    int
	Directory   bool
}

func (c historyURLCheck) description() string {
	if c.Directory {
		return "Shared index · GET " + c.URL + " · expected a valid environment directory"
	}
	return fmt.Sprintf("Environment readiness · %s %s · expected HTTP %d", c.Method, c.URL, c.Expected)
}

func (c historyURLCheck) unverified(err error) error {
	return &wizardweb.VerificationError{Check: c.description(), Cause: err}
}

var historicalTimeout = regexp.MustCompile(`readiness timed out for (GET|POST) (https://[^ ]+) \(expected HTTP ([0-9]{3})\) after [0-9]+ attempts`)
var historicalDirectory = regexp.MustCompile(`shared index endpoint (https://[^ ]+): (?:DNS|TLS|HTTP|connection|request)`)

func readHistoryCheck(root *os.Root, id string, record wizardweb.DeploymentHistoryRecord) (historyURLCheck, bool) {
	var check historyURLCheck
	if record.ApplyStatus != "succeeded" {
		return check, false
	}
	data, err := readHistoryFile(root, filepath.Join(id, "readiness-check.json"), 8192)
	if err == nil {
		if json.Unmarshal(data, &check) != nil {
			return check, false
		}
	} else if record.Outcome == "failed" {
		for _, log := range record.Report.IssueLogs["deployment_failed"] {
			if m := historicalTimeout.FindStringSubmatch(log); len(m) > 0 {
				check.Method, check.URL = m[1], m[2]
				check.Expected, _ = strconv.Atoi(m[3])
				break
			}
			if record.Report.Scope.Environment == "shared-index" {
				if m := historicalDirectory.FindStringSubmatch(log); len(m) > 0 {
					check.URL = m[1]
					check.Directory = true
					break
				}
			}
		}
	}
	u, e := url.Parse(check.URL)
	return check, e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (check.Directory || ((check.Method == "POST" || check.Method == "GET") && check.Expected >= 100 && check.Expected <= 599))
}

func reconcileDeployment(ctx context.Context, local string, scope reporting.Scope, id string, check historyURLCheck, hints map[string]string) ([]wizardweb.DeploymentHistoryRecord, error) {
	latest := func() (reporting.Report, bool) {
		var report reporting.Report
		for _, r := range deploymentHistory(local, scope) {
			if r.ID == id && r.Outcome == "inconclusive" {
				report = r.Report
			}
			if r.ID > id {
				return report, false
			}
		}
		return report, report.Scope == scope
	}
	if _, ok := latest(); !ok {
		return nil, errors.New("deployment superseded")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if check.Directory {
		if err := probeIndex(ctx, check.URL); err != nil {
			return nil, err
		}
	} else {
		req, err := http.NewRequestWithContext(ctx, check.Method, check.URL, nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		res.Body.Close()
		if res.StatusCode != check.Expected {
			return nil, errors.New("endpoint is not ready")
		}
	}
	report, ok := latest()
	if !ok {
		return nil, errors.New("deployment superseded")
	}
	report.Metadata.Outcome = "succeeded"
	if len(report.Warnings) > 0 {
		report.Metadata.Outcome = "incomplete"
	}

	if report.IssueLogs == nil {
		report.IssueLogs = map[string][]string{}
	}
	report.IssueLogs["readiness_verified"] = []string{time.Now().UTC().Format(time.RFC3339) + " · Endpoint verified after deployment: " + strings.TrimSpace(check.URL)}
	dir := filepath.Join(local, "reports", scope.Environment, id)
	if err := writeFeatureBundle(dir, report, hints); err != nil {
		return nil, err
	}
	return deploymentHistory(local, scope), nil
}
