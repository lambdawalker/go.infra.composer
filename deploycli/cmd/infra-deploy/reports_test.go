package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
	"github.com/lambdawalker/go.infra.composer/reporting/pulumicli"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFeatureStateSafeAndOwned(t *testing.T) {
	raw := `{"deployment":{"resources":[{"urn":"urn:pulumi:dev::bench::aws:lambda/function:Function::ocr","type":"aws:lambda/function:Function","id":"fn-123","outputs":{"memorySize":1024,"timeout":90,"environment":{"SECRET":"never-export-this"},"policy":"private-policy"}}]}}`
	r := &featureReport{cli: fixture(t, "ocr"), run: func(context.Context, string, ...string) ([]byte, error) { return []byte(raw), nil }}
	r.readState(context.Background())
	if len(r.report.Artifacts) != 1 {
		t.Fatal(r.report)
	}
	a := r.report.Artifacts[0]
	if a.Owner != fixture(t, "ocr").owner() || a.Feature != "card-capture" || a.Observation.Status != reporting.Recorded {
		t.Fatal(a)
	}
	dir := t.TempDir()
	if e := writeFeatureBundle(dir, r.report, nil); e != nil {
		t.Fatal(e)
	}
	for _, ext := range []string{"json", "md", "html"} {
		b, e := os.ReadFile(filepath.Join(dir, "artifacts."+ext))
		if e != nil || bytes.Contains(b, []byte("never-export-this")) || bytes.Contains(b, []byte("private-policy")) {
			t.Fatal(ext, e, string(b))
		}
	}
}

func TestArtifactDescriptionsAndOwnersCoverStateAndPreview(t *testing.T) {
	spec := fixture(t, "email").spec
	spec.Feature = "host-app"
	spec.ArtifactFeaturePrefixes = map[string]string{"verification.": "email-verification"}
	spec.ArtifactDescriptions = map[string]string{
		"testhost.app-records": "Stores demo verification attempts.",
		"testhost.app-lambda":  "Handles demo verification requests.",
	}
	state := `{"deployment":{"resources":[
		{"urn":"urn:pulumi:test-dev::email-verification-testhost::aws:dynamodb/table:Table::testhost.app-records","type":"aws:dynamodb/table:Table","id":"records-table"},
		{"urn":"urn:pulumi:test-dev::email-verification-testhost::aws:dynamodb/table:Table::verification.backend-transactions","type":"aws:dynamodb/table:Table","id":"transactions-table"}
	]}}`
	r := &featureReport{cli: deployCLI{spec: spec}, run: func(context.Context, string, ...string) ([]byte, error) { return []byte(state), nil }}
	r.readState(context.Background())
	if len(r.report.Artifacts) != 2 || r.report.Artifacts[0].Description != "Stores demo verification attempts." {
		t.Fatalf("missing state purpose: %+v", r.report.Artifacts)
	}
	if r.report.Artifacts[0].Feature != "host-app" || r.report.Artifacts[1].Feature != "email-verification" {
		t.Fatalf("incorrect state artifact labels: %+v", r.report.Artifacts)
	}
	preview := `{"resourcePreEvent":{"metadata":{"urn":"urn:pulumi:test-dev::email-verification-testhost::aws:lambda/function:Function::testhost.app-lambda","type":"aws:lambda/function:Function","op":"create","new":{"id":"preview-only"}}}}
{"resourcePreEvent":{"metadata":{"urn":"urn:pulumi:test-dev::email-verification-testhost::aws:kms/key:Key::verification.backend-signing","type":"aws:kms/key:Key","op":"create"}}}`
	as, err := pulumicli.ApplyPreview(r.report.Artifacts, strings.NewReader(preview))
	if err != nil {
		t.Fatal(err)
	}
	as = r.cli.ownFeature(as)
	if len(as) != 4 || as[0].Description != "Stores demo verification attempts." || as[2].Description != "Handles demo verification requests." {
		t.Fatalf("missing preview purpose: %+v", as)
	}
	if as[2].Feature != "host-app" || as[3].Feature != "email-verification" {
		t.Fatalf("incorrect preview artifact labels: %+v", as)
	}
	if as[2].ProviderID != "" {
		t.Fatal("preview-only physical ID escaped into report")
	}
}

func TestArtifactFeatureUsesLogicalNameAndLongestPrefix(t *testing.T) {
	spec := manifest{Feature: "host-app", ArtifactFeaturePrefixes: map[string]string{
		"verification.": "email-verification", "verification.cache": "cache",
	}}
	for _, tc := range []struct{ key, name, want string }{
		{"urn:pulumi:dev::host::aws:s3:Object::verification.cache-object", "index.html", "cache"},
		{"urn:pulumi:dev::host::aws:kms:Key::verification.backend-signing#previous-physical-id:old::id", "display name", "email-verification"},
		{"bootstrap:state-bucket:verification.state", "verification.state", "host-app"},
		{"urn:pulumi:dev::host::aws:lambda:Function::testhost-app-lambda", "testhost-app-lambda", "host-app"},
	} {
		if got := spec.artifactFeature(tc.key, tc.name); got != tc.want {
			t.Errorf("feature for %q = %q, want %q", tc.key, got, tc.want)
		}
	}
}
func TestFeatureStateReadFailureInvalidatesPresence(t *testing.T) {
	r := &featureReport{cli: fixture(t, "ocr"), report: reporting.Report{Artifacts: []reporting.Artifact{{Key: "x", ProviderID: "old", Observation: reporting.Observation{Status: reporting.Present, ObservedAt: time.Now()}}}}, run: func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("sensitive provider diagnostic")
	}}
	r.readState(context.Background())
	if r.report.Artifacts[0].Observation.Status != reporting.Unknown || strings.Contains(strings.Join(r.report.Warnings, " "), "sensitive") {
		t.Fatal(r.report)
	}
}

func TestSharedIndexReportKeepsPlannedPermissionsAfterPartialApply(t *testing.T) {
	const prefix = "urn:pulumi:shared::greeting-discovery::"
	const functionType = "aws:lambda/function:Function"
	const permissionType = "aws:lambda/permission:Permission"
	const roleType = "aws:iam/role:Role"
	operations := []struct{ operation, function string }{
		{"list", "listDeploymentEnvironments"},
		{"begin", "beginDeploymentEnvironmentChange"},
		{"publish", "publishDeploymentEnvironment"},
		{"retire", "retireDeploymentEnvironment"},
	}
	var state []map[string]any
	var events bytes.Buffer
	plans := make(map[string]any)
	want := make(map[string]string)
	for _, item := range operations {
		fn := prefix + functionType + "::" + item.function
		roleName := item.function + "Role"
		permission := prefix + permissionType + "::" + item.operation + "Permission"
		state = append(state,
			map[string]any{"urn": prefix + roleType + "::" + roleName, "type": roleType, "id": roleName},
			map[string]any{"urn": fn, "type": functionType, "id": item.function, "inputs": map[string]string{"role": roleName}},
		)
		op := "create"
		if item.operation == "list" {
			op = "same"
			state = append(state, map[string]any{"urn": permission, "type": permissionType, "id": "list-id",
				"inputs": map[string]string{"function": item.function}})
		}
		plans[permission] = map[string]any{"steps": []string{op}, "goal": map[string]any{
			"custom": true, "type": permissionType, "propertyDependencies": map[string][]string{"function": {fn}},
		}}
		// Pulumi's event log omits property dependencies. Include one
		// permission that can only be recovered from the saved plan.
		if item.operation != "retire" {
			err := json.NewEncoder(&events).Encode(map[string]any{"resourcePreEvent": map[string]any{"metadata": map[string]any{
				"urn": permission, "type": permissionType, "op": op,
				"new": map[string]any{"urn": permission, "type": permissionType, "custom": true},
			}}})
			if err != nil {
				t.Fatal(err)
			}
		}
		want[permission] = fn
	}
	stateJSON, err := json.Marshal(map[string]any{"deployment": map[string]any{"resources": state}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := json.Marshal(map[string]any{"resourcePlans": plans})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	attempt := &featureReport{
		cli: fixture(t, "email"), output: dir, cache: filepath.Join(dir, "inventory.json"),
		report: reporting.Report{
			Scope:    reporting.Scope{Environment: "shared-index", Project: "greeting-discovery", Stack: "shared"},
			Metadata: reporting.Metadata{Operation: "deploy"},
		},
		run:        func(context.Context, string, ...string) ([]byte, error) { return bytes.Clone(stateJSON), nil },
		previewLog: filepath.Join(dir, "preview-events.json"),
	}
	if err := os.WriteFile(attempt.previewLog, events.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	attempt.readState(ctx)
	if err := attempt.preview(ctx, plan); err != nil {
		t.Fatal(err)
	}
	attempt.applied = true
	if err := attempt.finish(ctx, errors.New("apply interrupted"), false); err != nil {
		t.Fatal(err)
	}
	saved, err := reporting.LoadCache(attempt.cache, attempt.report.Scope)
	if err != nil {
		t.Fatal(err)
	}
	got := reporting.ResolveAttachments(saved.Artifacts, nil)
	for permission, fn := range want {
		if got[permission] != fn {
			t.Errorf("%s attached to %q, want %q", permission, got[permission], fn)
		}
	}
	for _, a := range saved.Artifacts {
		if a.Type == permissionType && a.Name != "listPermission" &&
			(a.Observation.Status != reporting.Unknown || a.ProviderID != "" || a.PlannedAction != "create") {
			t.Errorf("planned permission treated as deployed: %+v", a)
		}
	}
}

func TestStateFailureInDownloadedIssueCard(t *testing.T) {
	session := new(wizardweb.Session)
	session.Protect("example-sensitive-value")
	ctx := context.WithValue(t.Context(), wizardKey{}, session)
	r := featureReport{stack: "shared-fox", run: func(context.Context, string, ...string) ([]byte, error) {
		return []byte("raw-state-output"), errors.New("state backend unavailable\nrequest example-sensitive-value")
	}}
	r.readState(ctx)
	var page bytes.Buffer
	if err := reporting.WriteHTML(&page, r.report); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Pulumi could not read the stack state", "pulumi stack export --stack shared-fox", "state backend unavailable", "[redacted]"} {
		if !strings.Contains(page.String(), text) {
			t.Fatalf("issue card missing %q", text)
		}
	}
	for _, secret := range []string{"example-sensitive-value", "raw-state-output"} {
		if strings.Contains(page.String(), secret) {
			t.Fatal("report exposed protected data")
		}
	}
}
