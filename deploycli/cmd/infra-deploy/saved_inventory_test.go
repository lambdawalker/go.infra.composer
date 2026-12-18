package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

func writeSavedInventoryFixture(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestStartupSettingsShowSavedTargetAndManifestInputs(t *testing.T) {
	spec := composedFixture(t)
	if err := spec.validate(); err != nil {
		t.Fatal(err)
	}
	cli := deployCLI{spec}
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := projectRecord{Version: 1, Name: "demo", Root: root}
	local := filepath.Join(root, ".deploy")
	private := filepath.Join(home, ".infra-composer", project.Name)
	writeSavedInventoryFixture(t, filepath.Join(local, "project.json"), project)
	writeSavedInventoryFixture(t, filepath.Join(local, "flags.json"), struct {
		Version     int
		Environment string
	}{1, "dev"})
	writeSavedInventoryFixture(t, filepath.Join(private, "project.json"), project)
	envDir := filepath.Join(private, "environments", "dev")
	saved := Settings{Version: 1, Environment: "dev", Profile: "attest", Account: "123456789012", Region: "us-west-2", Backend: "s3://test-state/project"}
	writeSavedInventoryFixture(t, filepath.Join(envDir, "settings.json"), saved)
	writeSavedInventoryFixture(t, filepath.Join(envDir, spec.InputsFile), map[string]any{
		"Version": 1, "ComposeInputs": map[string]string{"Sender": "custom", "Host": "mobile"},
		"Recipient": "test@example.test", "Domain": "example.test",
	})

	report, source := cli.savedInventory(root, "", "")
	fields := cli.startupSettingsFields(root, "", "", report, source)
	get := func(name string) wizardweb.Field {
		t.Helper()
		for _, field := range fields {
			if field.Name == name {
				return field
			}
		}
		t.Fatalf("missing %s", name)
		return wizardweb.Field{}
	}
	if source != "saved-target" || get("project").Value != "demo" || report.Scope.Environment != "dev" ||
		get("profile").Value != "attest" || get("region").Value != "us-west-2" ||
		get("account").Value != saved.Account || get("backend").Value != saved.Backend {
		t.Fatalf("saved target not reflected: %s %+v", source, fields[:6])
	}
	for _, field := range fields {
		if field.Name == "environment" {
			t.Fatal("environment selector still appears in Settings")
		}
	}
	if get("feature.Sender").Value != "custom" || get("feature.Host").Value != "mobile" ||
		get("feature.Recipient").Value != "test@example.test" || get("feature.Domain").Value != "example.test" {
		t.Fatalf("saved feature inputs absent: %+v", fields)
	}
	var names []string
	for _, field := range fields {
		if field.Group == "Project inputs" {
			names = append(names, field.Name)
		}
	}
	if !slices.Equal(names, []string{"feature.Recipient", "feature.Domain", "feature.Sender", "feature.Host"}) {
		t.Fatalf("manifest dependency order changed: %v", names)
	}
	for _, name := range []string{cloudflareField, githubField} {
		field := get(name)
		if field.Kind != "password" || field.Value != "" || field.Saved {
			t.Fatalf("credential exposed before vault unlock: %+v", field)
		}
	}
	derived := composedFixture(t)
	host := derived.Inputs[len(derived.Inputs)-1]
	host.GitHubVariable = ""
	host.Compose.DefaultInput = ""
	prefix := "demo"
	host.Compose.Parameters["Prefix"] = parameterBinding{Source: "literal", Value: &prefix}
	derived.Inputs[len(derived.Inputs)-1] = host
	if err := derived.validate(); err != nil {
		t.Fatal(err)
	}
	var resolvedHost string
	for _, field := range (deployCLI{derived}).startupSettingsFields(root, "", "", report, source) {
		if field.Name == "feature.Host" {
			resolvedHost = field.Value
		}
	}
	if resolvedHost != "demo.example.test" {
		t.Fatalf("saved inputs did not resolve the dependent field: %q", resolvedHost)
	}

	fallback := cli.startupSettingsFields(root, "other", "qa", reporting.Report{}, "repository")
	if fallback[0].Value != "other" {
		t.Fatalf("new project not shown: %+v", fallback[0])
	}
	for _, field := range fallback {
		if field.Name == "feature.Sender" && field.Value != "verify" {
			t.Fatalf("composed default absent: %+v", field)
		}
	}
}

func TestSavedInventoryShowsRecordedNamesWithoutClaimingLivePresence(t *testing.T) {
	cli := fixture(t, "email")
	cli.spec.Feature = "host-app"
	cli.spec.ArtifactFeaturePrefixes = map[string]string{"verification.": "email-verification"}
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := projectRecord{Version: 1, Name: "demo", Root: root}
	local := filepath.Join(root, ".deploy")
	private := filepath.Join(home, ".infra-composer", project.Name)
	writeSavedInventoryFixture(t, filepath.Join(local, "project.json"), project)
	writeSavedInventoryFixture(t, filepath.Join(local, "flags.json"), struct {
		Version     int
		Environment string
	}{1, "dev"})
	writeSavedInventoryFixture(t, filepath.Join(private, "project.json"), project)
	settings := Settings{Version: 1, Environment: "dev", Account: "123456789012", Region: "us-east-2", Backend: "s3://demo-state/infra-composer/demo"}
	envDir := filepath.Join(private, "environments", "dev")
	writeSavedInventoryFixture(t, filepath.Join(envDir, "settings.json"), settings)
	scope := reporting.Scope{
		Repository: cli.owner(), Project: cli.spec.PulumiProject, Environment: "dev",
		Stack: cli.spec.StackPrefix + "dev", Account: settings.Account, Region: settings.Region, Backend: settings.Backend,
	}
	old := reporting.Report{
		Scope: scope, Metadata: reporting.Metadata{Revision: "prior-commit"},
		Artifacts: []reporting.Artifact{{
			Key: "urn:example:lambda", Name: "demo-lambda", Type: "aws:lambda/function:Function",
			PlannedAction: "delete", ProviderID: "sensitive-internal-id", Feature: "email-verification", Description: "Old purpose.",
			Observation: reporting.Observation{Status: reporting.Present, ObservedAt: time.Now().UTC()},
		}},
	}
	cache := reporting.CachePath(filepath.Join(envDir, "reports"), scope)
	if err := reporting.SaveCache(cache, reporting.Normalize(old)); err != nil {
		t.Fatal(err)
	}

	got, source := cli.savedInventory(root, "", "")
	if source != "saved-report" || got.Scope != scope || got.Metadata.Revision != "" || len(got.Artifacts) != 1 {
		t.Fatalf("unexpected bootstrap inventory: source=%s report=%+v", source, got)
	}
	a := got.Artifacts[0]
	if a.Feature != "host-app" {
		t.Fatalf("saved artifact retained the old owner label: %+v", a)
	}
	if a.Name != "demo-lambda" || a.PlannedAction != "" || a.Observation.Status != reporting.Unknown || a.Observation.Reason != reporting.Unchecked {
		t.Fatalf("stale cached evidence leaked into bootstrap view: %+v", a)
	}
	// A catalog update is independent of feature and hierarchy migrations.
	cli.spec.ArtifactFeaturePrefixes, cli.spec.LegacyComponentNames = nil, nil
	const current = "Handles requests.\n\nChecks the caller before reading data."
	cli.spec.ArtifactDescriptions = map[string]string{"demo-lambda": current}
	reopened, _ := cli.savedInventory(root, "", "")
	if len(reopened.Artifacts) != 1 || reopened.Artifacts[0].Description != current || reopened.Artifacts[0].Feature != old.Artifacts[0].Feature {
		t.Fatalf("reopening should refresh just the purpose: %+v", reopened.Artifacts)
	}
	if stored, err := reporting.LoadCache(cache, scope); err != nil || stored.Artifacts[0].Description != "Old purpose." {
		t.Fatalf("reopening changed historical evidence: %v", err)
	}
	if other, source := cli.savedInventory(root, "another-project", "dev"); source != "repository" || len(other.Artifacts) != 0 || other.Scope.Environment != "" {
		t.Fatalf("a different project reused local records: %s %+v", source, other)
	}
	if other, source := cli.savedInventory(root, "demo", "qa"); source != "selected-target" || len(other.Artifacts) != 0 || other.Scope.Environment != "qa" || other.Scope.Stack != cli.spec.StackPrefix+"qa" {
		t.Fatalf("a different environment reused dev records: %s %+v", source, other)
	}
	old.Scope.Account = "999999999999"
	writeSavedInventoryFixture(t, cache, reporting.Normalize(old))
	if other, source := cli.savedInventory(root, "demo", "dev"); source != "saved-target" || len(other.Artifacts) != 0 || other.Scope.Account != settings.Account {
		t.Fatalf("a mismatched report was trusted: %s %+v", source, other)
	}
}

func TestRestoreLegacyComponentHierarchy(t *testing.T) {
	const scope = "urn:pulumi:test-dev::project::"
	const typ = "example:verification:Backend"
	const parent = scope + typ + "::verification.backend"
	const keyType = "aws:kms/key:Key"
	const tableType = "aws:dynamodb/table:Table"
	spec := manifest{LegacyComponentNames: map[string]string{typ: "verification.backend"}}
	for _, hasGroup := range []bool{false, true} {
		report := reporting.Report{Scope: reporting.Scope{Stack: "test-dev", Project: "project"}, Artifacts: []reporting.Artifact{
			{Key: scope + typ + "$" + keyType + "::verification.backend-signing", Type: keyType},
			{Key: scope + typ + "$" + tableType + "::verification.backend-transactions", Type: tableType},
			{Key: scope + keyType + "::verification.backend-independent", Type: keyType},
		}}
		if hasGroup {
			report.Artifacts = append(report.Artifacts, reporting.Artifact{Key: parent, Type: typ})
		}
		spec.restoreCachedGroups(&report)
		spec.restoreCachedGroups(&report)
		if len(report.Artifacts) != 4 || !report.Artifacts[3].Component || report.Artifacts[3].Key != parent ||
			report.Artifacts[0].Parent != parent || report.Artifacts[1].Parent != parent || report.Artifacts[2].Parent != "" {
			t.Fatalf("incorrect ownership (cached group %v): %+v", hasGroup, report.Artifacts)
		}
	}
	report := reporting.Report{Scope: reporting.Scope{Stack: "test-dev", Project: "project"}, Artifacts: []reporting.Artifact{
		{Key: parent, Type: typ}, {Key: scope + typ + "::other", Type: typ},
		{Key: scope + typ + "$" + keyType + "::key", Type: keyType}}}
	spec.restoreCachedGroups(&report)
	if report.Artifacts[2].Parent != "" {
		t.Fatal("ambiguous parent assigned")
	}
}

func TestStackSwitchRestoresCheckedInventory(t *testing.T) {
	cli := fixture(t, "email")
	const current = "Current purpose.\n\nDetails for this environment."
	cli.spec.ArtifactDescriptions = map[string]string{"resource": current}
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := projectRecord{Version: 1, Name: "demo", Root: root}
	central := filepath.Join(home, ".infra-composer", project.Name)
	writeSavedInventoryFixture(t, filepath.Join(root, ".deploy", "project.json"), project)
	writeSavedInventoryFixture(t, filepath.Join(central, "project.json"), project)
	private := filepath.Join(central, "environments", "dev")
	writeSavedInventoryFixture(t, filepath.Join(private, "settings.json"), Settings{Version: 1, Environment: "dev", Account: "123456789012", Region: "us-east-2", Backend: "s3://test-state/project"})
	report, _ := cli.savedInventory(root, project.Name, "dev")
	now := time.Now().UTC()
	report.Metadata = reporting.Metadata{Operation: "drift", StartedAt: now.Add(-time.Second), FinishedAt: now}
	report.Artifacts = []reporting.Artifact{{Key: "urn:pulumi:dev::demo::type::resource", Name: "resource", Description: "Old purpose.", Observation: reporting.Observation{Status: reporting.Present, Source: "pulumi-refresh", ObservedAt: now}}}
	if err := reporting.SaveCache(driftCachePath(private, report.Scope), report); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "qa", "dev"} {
		target, err := cli.resolveBrowserEnvironment(root, project.Name, "switch", env)
		if err != nil {
			t.Fatal(err)
		}
		if env == "qa" {
			if !target.Drift.Metadata.FinishedAt.IsZero() || len(target.Inventory.Artifacts) > 0 {
				t.Fatal("other environment inherited dev drift")
			}
		} else if target.Source != "drift" || len(target.Inventory.Artifacts) != 1 || target.Inventory.Artifacts[0].Observation.Status != reporting.Present || !target.Drift.Metadata.FinishedAt.Equal(now) {
			t.Fatalf("did not restore checked inventory: %+v", target.Inventory)
		} else if target.Inventory.Artifacts[0].Description != current || target.Drift.Artifacts[0].Description != current {
			t.Fatal("saved drift replaced the current purpose")
		}
	}
}
