package main

import (
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestGlobalReportListsIndexBeforeUnpublishedAppliedEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := t.TempDir()
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "directory", Stack: "shared"}
	name, _, dir, err := cli.projectPaths(t.Context(), root, "email-ibis", false)
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(dir, "environments", "dev")
	scope := reporting.Scope{Repository: cli.owner(), Project: cli.spec.PulumiProject, Environment: "dev", Region: "us-east-2", Stack: cli.spec.stackName(name, "dev")}
	writeSavedInventoryFixture(t, filepath.Join(private, "applied.json"), deploymentReceipt{Version: 1, Project: name, Environment: "dev", Region: scope.Region, Stack: scope.Stack, AppliedAt: time.Now()})
	if err := reporting.SaveCache(reporting.CachePath(filepath.Join(private, "reports"), scope), reporting.Report{SchemaVersion: reporting.SchemaVersion, Scope: scope, Artifacts: []reporting.Artifact{{Key: "resource"}}}); err != nil {
		t.Fatal(err)
	}
	rows, err := cli.globalReport(t.Context(), root, "", "")
	if err != nil || len(rows) != 2 || rows[0].Name != "Shared index" || rows[1].Name != "dev" || rows[1].Apply != "Applied" || rows[1].Publication != "Unchecked" || rows[1].Region != "us-east-2" || rows[1].ArtifactCount == nil || *rows[1].ArtifactCount != 1 || rows[0].ArtifactCount != nil {
		t.Fatalf("rows %+v, error %v", rows, err)
	}
}

func TestGlobalReportOnlyReadsBoundDeployment(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "directory", Stack: "shared"}
	cli.spec.Discovery = &discoverySpec{APIURL: "api", ProbeMethod: "GET", ProbePath: "/health", ProbeStatus: 200}
	other := cli
	other.spec.Repository = "owner/test-feature"
	for _, d := range []struct {
		cli        deployCLI
		name, root string
	}{{cli, "email-ibis", root}, {cli, "email-fox", t.TempDir()}, {other, "test-fox", t.TempDir()}} {
		name, _, dir, err := d.cli.projectPaths(t.Context(), d.root, d.name, false)
		if err != nil {
			t.Fatal(err)
		}
		writeSavedInventoryFixture(t, filepath.Join(dir, "shared", "index.json"), sharedIndexRecord{
			Version: 1, Deployment: name, PulumiProject: "directory", Stack: d.cli.spec.sharedIndexSpec(name).Stack,
			Profile: "fixture", Region: "us-east-2", Account: "123456789012", Backend: "s3://fixture/index",
			URL: "https://index-" + name + ".example.test/v1/environments",
		})
		private := filepath.Join(dir, "environments", "dev")
		writeSavedInventoryFixture(t, filepath.Join(private, "applied.json"), deploymentReceipt{
			Version: 1, Project: name, Environment: "dev", Stack: d.cli.spec.stackName(name, "dev"), AppliedAt: time.Now(),
		})
		writeSavedInventoryFixture(t, filepath.Join(private, "outputs.json"), map[string]string{"api": "https://" + name + ".example.test"})
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var probes []string
	http.DefaultTransport = indexRoundTrip(func(r *http.Request) (*http.Response, error) {
		probes = append(probes, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"schemaVersion":1,"environments":[]}`))}, nil
	})
	for _, tc := range []struct {
		label, root, project, refresh, want string
	}{
		{"saved", root, "", "", "email-ibis"},
		{"live", root, "", "email-ibis", "email-ibis"},
		{"explicit launch", root, "email-fox", "", "email-fox"},
		{"sibling refresh", root, "", "email-fox", ""},
		{"foreign refresh", root, "", "test-fox", ""},
		{"foreign project", root, "test-fox", "", ""},
		{"missing registration", root, "missing", "", ""},
		{"unbound", t.TempDir(), "", "", ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			probes = nil
			rows, err := cli.globalReport(t.Context(), tc.root, tc.project, tc.refresh)
			if err != nil {
				t.Fatal(err)
			}
			var wantProbes []string
			if tc.want != "" && tc.refresh != "" {
				wantProbes = []string{"https://index-email-ibis.example.test/v1/environments", "https://email-ibis.example.test/health"}
			}
			if !slices.Equal(probes, wantProbes) {
				t.Fatalf("probed %v, want %v", probes, wantProbes)
			}
			if tc.want == "" {
				if len(rows) != 0 {
					t.Fatalf("unexpected stacks %+v", rows)
				}
				return
			}
			if len(rows) != 2 || rows[0].Name != "Shared index" || rows[1].Name != "dev" || rows[1].Stack != cli.spec.stackName(tc.want, "dev") {
				t.Fatalf("unexpected stacks %+v", rows)
			}
			for _, row := range rows {
				if row.Deployment != tc.want || !row.Current {
					t.Fatalf("out-of-scope row %+v", row)
				}
			}
		})
	}
}

func TestGlobalReportLegacyCheckoutUsesItsOwnProject(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	name, _, dir, err := cli.projectPaths(t.Context(), root, "legacy", false)
	if err != nil {
		t.Fatal(err)
	}
	writeSavedInventoryFixture(t, filepath.Join(dir, "environments", "dev", "settings.json"),
		Settings{Version: 1, Environment: "dev", Region: "us-east-2"})
	rows, err := cli.globalReport(t.Context(), root, "", "")
	if err != nil || len(rows) != 1 || rows[0].Deployment != name || rows[0].Stack != cli.spec.stackName(name, "dev") {
		t.Fatalf("legacy report = %+v, %v", rows, err)
	}
	if rows, err = cli.globalReport(t.Context(), t.TempDir(), name, ""); err != nil || len(rows) != 0 {
		t.Fatalf("unbound legacy report = %+v, %v", rows, err)
	}
}
