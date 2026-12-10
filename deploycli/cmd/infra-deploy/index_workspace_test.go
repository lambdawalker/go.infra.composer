package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestIndexGateRunsBeforeEnvironmentPreparation(t *testing.T) {
	for _, action := range []string{"setup", "preview", "deploy", "github-setup"} {
		t.Run(action, func(t *testing.T) {
			cli := fixture(t, "email")
			root, home := t.TempDir(), t.TempDir()
			t.Chdir(root)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CI", "true")
			t.Setenv("AWS_PROFILE", "")
			t.Setenv("AWS_DEFAULT_PROFILE", "")
			t.Setenv("PULUMI_CONFIG_PASSPHRASE", "fixture")
			cli.spec.DeploymentRegistry = true
			cli.spec.DiscoveryStack = &discoveryStackSpec{Stack: "shared", PulumiProject: "email-discovery"}
			err := cli.runWizard(t.Context(), []string{"--project", "index-lion", "--environment", "dev", "--action", action, "--approve", "--non-interactive"}, false)
			if err == nil || !strings.Contains(err.Error(), "shared index") {
				t.Fatalf("expected prerequisite failure, got %v", err)
			}
			if _, err := os.Stat(filepath.Join(home, ".infra-composer", "index-lion", "environments")); !os.IsNotExist(err) {
				t.Fatal("environment preparation began before index check")
			}
		})
	}
}

func TestIndexWorkspaceRestoresCentralRecordAndBlocksPartialSetup(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{Stack: "shared", PulumiProject: "email-discovery"}
	name, _, central, err := cli.projectPaths(t.Context(), root, "index-lion", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateDirectory(filepath.Join(central, "shared")); err != nil {
		t.Fatal(err)
	}
	record := sharedIndexRecord{Version: 1, Deployment: name, PulumiProject: "email-discovery", Stack: cli.spec.sharedIndexSpec(name).Stack, Profile: "fixture", Account: "123456789012", Region: "us-east-2", Backend: "s3://fixture/index"}
	if err := saveDeploymentJSON(filepath.Join(central, "shared", "index.json"), record); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.requireSavedIndex(central, name); err == nil {
		t.Fatal("partial index accepted")
	}
	if cli.indexWorkspace(root, name).Index.Ready {
		t.Fatal("bucket alone marked index ready")
	}
	record.URL = "https://example.test/v1/environments"
	record.AppliedAt = time.Now().UTC()
	record.Status = "ready"
	if err := saveDeploymentJSON(filepath.Join(central, "shared", "index.json"), record); err != nil {
		t.Fatal(err)
	}
	clone := t.TempDir()
	if _, _, _, err := cli.projectPaths(t.Context(), clone, name, false); err != nil {
		t.Fatal(err)
	}
	saved := cli.indexWorkspace(root, name).Inventory
	saved.Artifacts = []reporting.Artifact{{Key: "lambda", Name: "retireDeploymentEnvironment"}}
	if err := reporting.SaveCache(reporting.CachePath(filepath.Join(central, "shared", "reports"), saved.Scope), saved); err != nil {
		t.Fatal(err)
	}
	target := cli.indexWorkspace(clone, "") // Returning to actions uses the clone binding without an explicit project flag.
	if !target.Index.Ready || target.Inventory.Scope.Stack != record.Stack || len(target.Inventory.Artifacts) != 1 || target.Inventory.Artifacts[0].Key != "lambda" {
		t.Fatal("clone did not restore index")
	}
	found := false
	for _, field := range target.Fields {
		if field.Name == "index-bucket" && field.Value == "fixture" {
			found = true
		}
	}
	if !found {
		t.Fatal("index bucket missing")
	}
}

func TestIndexProbeRequiresValidDirectory(t *testing.T) {
	for _, body := range []string{`{"schemaVersion":1,"environments":[]}`, `{"schemaVersion":1}`, `{"schemaVersion":99,"environments":[]}`, `<html>error</html>`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		err := probeIndex(t.Context(), server.URL)
		server.Close()
		if (err == nil) != (body == `{"schemaVersion":1,"environments":[]}`) {
			t.Fatalf("probe response %s: %v", body, err)
		}
	}
}

func TestIndexRemovalRequiresEmptyEnvironmentState(t *testing.T) {
	resource := func(kind string, external bool) string {
		return fmt.Sprintf(`{"urn":"urn:pulumi:test-dev::test-app::%s::resource","type":%q,"external":%t}`, kind, kind, external)
	}
	for _, test := range []struct {
		name, state string
		allowed     bool
	}{
		{"empty", `{"deployment":{"resources":[]}}`, true},
		{"stack and provider", `{"deployment":{"resources":[` + resource("pulumi:pulumi:Stack", false) + `,` + resource("pulumi:providers:aws", false) + `]}}`, true},
		{"external reference", `{"deployment":{"resources":[` + resource("aws:s3/bucket:Bucket", true) + `]}}`, true},
		{"managed resource", `{"deployment":{"resources":[` + resource("aws:s3/bucket:Bucket", false) + `]}}`, false},
		{"pending operation", `{"deployment":{"pending_operations":[{}],"resources":[]}}`, false},
		{"invalid export", `{}`, false},
		{"wrong stack", `{"deployment":{"resources":[{"urn":"urn:pulumi:other::test-app::aws:s3/bucket:Bucket::resource","type":"aws:s3/bucket:Bucket"}]}}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := requireEmptyEnvironmentState([]byte(test.state), "test-app", "test-dev", "dev")
			if (err == nil) != test.allowed {
				t.Fatalf("allowed=%t, got %v", test.allowed, err)
			}
		})
	}
}

func TestIndexRemovalRejectsLostEnvironmentSettings(t *testing.T) {
	cli := fixture(t, "email")
	central := t.TempDir()
	private := filepath.Join(central, "environments", "dev")
	if err := privateDirectory(private); err != nil {
		t.Fatal(err)
	}
	if err := cli.requireEmptyEnvironments(t.Context(), t.TempDir(), central, "index-lion", "unused"); err != nil {
		t.Fatalf("empty draft: %v", err)
	}
	if err := saveDeploymentJSON(filepath.Join(private, "stack.json"), stackRecord{Account: "123456789012"}); err != nil {
		t.Fatal(err)
	}
	if err := cli.requireEmptyEnvironments(t.Context(), t.TempDir(), central, "index-lion", "unused"); err == nil || !strings.Contains(err.Error(), "restore its settings") {
		t.Fatalf("lost settings accepted: %v", err)
	}
}
