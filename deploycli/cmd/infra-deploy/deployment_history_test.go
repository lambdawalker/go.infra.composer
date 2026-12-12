package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestDeploymentHistorySelectsOutcomesInExactScope(t *testing.T) {
	local := filepath.Join(t.TempDir(), ".deploy")
	scope := reporting.Scope{Environment: "dev", Account: "123456789012", Region: "us-west-2",
		Backend: "s3://history/scope", Project: "project", Repository: "github.com/test/repo", Stack: "test-dev"}
	commit := strings.Repeat("a", 40)
	addReport := func(minute int, reportScope reporting.Scope, outcome, operation, apply string) string {
		t.Helper()
		at := time.Date(2026, time.November, 1, 19, minute, 0, 0, time.UTC)
		id := at.Format(reportDirectoryTime)
		dir := filepath.Join(local, "reports", reportScope.Environment, id)
		r := reporting.Report{
			Scope: reportScope, Metadata: reporting.Metadata{Outcome: outcome, Operation: operation, Revision: commit, FinishedAt: at},
			Artifacts: []reporting.Artifact{
				{Key: "lambda", PlannedAction: "update"},
				{Key: "table", PlannedAction: "create-replacement"},
				{Key: "bucket", PlannedAction: "same"},
			},
		}
		if err := writeFeatureBundle(dir, r, nil); err != nil {
			t.Fatal(err)
		}
		if apply != "" {
			if err := os.WriteFile(filepath.Join(dir, applyStatusFile), []byte(apply), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	addReport(0, scope, "succeeded", "deploy", "")
	wantSuccess := addReport(1, scope, "incomplete", "deploy", "")
	addReport(2, scope, "failed", "deploy", "failed")
	wantFailure := addReport(3, scope, "failed", "deploy", "succeeded")
	preview := addReport(4, scope, "succeeded", "preview", "")
	addReport(5, scope, "cancelled", "deploy", "not-started")
	otherScope := scope
	otherScope.Backend = "s3://other/scope"
	otherBackend := addReport(6, otherScope, "succeeded", "deploy", "")
	otherScope = scope
	otherScope.Environment = "qa"
	addReport(7, otherScope, "succeeded", "deploy", "")

	olderTeardown := addReport(8, scope, "failed", "destroy", "")
	newerTeardown := addReport(9, scope, "succeeded", "destroy", "")
	got := deploymentHistory(local, scope)
	if len(got) != 5 || got[2].Outcome != "cancelled" || got[3].ID != newerTeardown || got[4].ID != olderTeardown || got[0].ID != wantSuccess || got[1].ID != wantFailure {
		t.Fatalf("wrong reports selected: %+v", got)
	}
	for _, record := range got[:2] {
		if record.ApplyStatus != "succeeded" || record.Revision != commit ||
			record.Updated != 1 || record.Replaced != 1 || record.Other != 0 {
			t.Errorf("incorrect history summary: %+v", record.DeploymentHistoryEntry)
		}
	}
	var row wizardweb.StackStatus
	addRecordedStatus(&row, local, local, scope)
	if row.Attempt == nil || row.Attempt.ID != newerTeardown || row.Changes == nil || row.Changes.Operation != "deploy" || !showRemoved(&row, time.Time{}, false) || row.EndpointURL != "" || row.Health != "Absent after teardown" {
		t.Fatalf("incorrect teardown status: %+v", row)
	}
	remaining, err := got[0].Prune()
	if err != nil || len(remaining) != 1 || remaining[0].ID != newerTeardown || remaining[0].Prune != nil {
		t.Fatalf("after prune: %v, %v", remaining, err)
	}
	for _, id := range []string{preview, otherBackend, newerTeardown} {
		if _, err := os.Stat(filepath.Join(local, "reports", "dev", id, "artifacts.html")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(local, "reports", "dev", wantSuccess)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("older deploy remained: %v", err)
	}

}

func TestHistoryRecordsPreparationFailureWithoutCloudEvidence(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, ".deploy")
	active := fixture(t, "email")
	target := Settings{
		Environment: "dev", Account: "123456789012", Region: "us-west-2", Backend: "s3://history/scope",
	}
	const stack = "test-dev"
	started := time.Now().UTC().Add(-time.Second)
	err := errors.New("provider message with sensitive raw output")
	if err := active.saveEarlyDeploymentFailure(t.Context(), root, root, stack, local, target, started, err); err != nil {
		t.Fatal(err)
	}
	scope := reporting.Scope{
		Environment: target.Environment, Account: target.Account, Region: target.Region, Backend: target.Backend,
		Project: active.spec.PulumiProject, Repository: active.owner(), Stack: stack,
	}
	got := deploymentHistory(local, scope)
	if len(got) != 1 || got[0].Outcome != "failed" || got[0].ApplyStatus != "not-started" || len(got[0].Report.Artifacts) != 0 {
		t.Fatalf("wrong history for preparation failure: %+v", got)
	}
	path := filepath.Join(local, "reports", "dev", got[0].ID, "artifacts.json")
	data, readErr := os.ReadFile(path)
	if readErr != nil || strings.Contains(string(data), err.Error()) {
		t.Fatalf("preparation failure report error = %v", readErr)
	}
}

func TestReconcileHistoricalURLTimeout(t *testing.T) {
	status := http.StatusServiceUnavailable
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	defer server.Close()
	old := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = old }()
	local := t.TempDir()
	scope := reporting.Scope{Account: "123456789012", Region: "us-west-2", Backend: "s3://history/scope", Environment: "dev", Stack: "dev"}
	at := time.Now().UTC()
	id := at.Format(reportDirectoryTime)
	dir := filepath.Join(local, "reports", "dev", id)
	report := reporting.Report{Scope: scope, Metadata: reporting.Metadata{Operation: "deploy", Outcome: "failed", FinishedAt: at}, Warnings: []string{"discovery_publication_skipped"}, IssueLogs: map[string][]string{"deployment_failed": {"stack applied, discovery publication skipped: readiness timed out for GET " + server.URL + " (expected HTTP 200) after 40 attempts"}}}
	if err := writeFeatureBundle(dir, report, nil); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(dir, applyStatusFile), []byte("succeeded")); err != nil {
		t.Fatal(err)
	}
	records := deploymentHistory(local, scope)
	if len(records) != 1 || records[0].Outcome != "inconclusive" {
		t.Fatal(records)
	}
	if _, err := records[0].Recheck(t.Context(), nil); err == nil {
		t.Fatal("accepted unavailable endpoint")
	}
	status = http.StatusOK
	records, err := records[0].Recheck(t.Context(), nil)
	if err != nil || len(records) != 1 || records[0].Outcome != "incomplete" || !records[0].ReadinessVerified || !records[0].PublicationSkipped {
		t.Fatal(records, err)
	}
}
