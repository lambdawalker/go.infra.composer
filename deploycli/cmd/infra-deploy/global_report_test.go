package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestGlobalReportListsIndexBeforeUnpublishedAppliedEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	base := filepath.Join(home, ".infra-composer")
	index := filepath.Join(base, "_deployments")
	private := filepath.Join(base, "test-fox", "environments", "dev")
	for _, dir := range []string{index, private} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	record := deploymentRecord{Version: 2, Name: "test-fox", Repository: "owner/repo", PulumiProject: "app", IndexProject: "directory"}
	if err := saveDeploymentJSON(filepath.Join(index, "test-fox.json"), record); err != nil {
		t.Fatal(err)
	}
	if err := saveDeploymentJSON(filepath.Join(private, "applied.json"), deploymentReceipt{Version: 1, Project: "test-fox", Environment: "dev", Region: "us-east-2", Stack: "dev-stack", AppliedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	scope := reporting.Scope{Repository: "github.com/owner/repo", Project: "app", Environment: "dev", Region: "us-east-2", Stack: "dev-stack"}
	if err := reporting.SaveCache(reporting.CachePath(filepath.Join(private, "reports"), scope), reporting.Report{SchemaVersion: reporting.SchemaVersion, Scope: scope, Artifacts: []reporting.Artifact{{Key: "resource"}}}); err != nil {
		t.Fatal(err)
	}
	rows, err := (deployCLI{}).globalReport(context.Background(), home, "", "")
	if err != nil || len(rows) != 2 || rows[0].Name != "Shared index" || rows[1].Name != "dev" || rows[1].Apply != "Applied" || rows[1].Publication != "Unchecked" || rows[1].Region != "us-east-2" || rows[1].ArtifactCount == nil || *rows[1].ArtifactCount != 1 || rows[0].ArtifactCount != nil {
		t.Fatalf("rows %+v, error %v", rows, err)
	}
}
