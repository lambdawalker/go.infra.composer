package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexBuildValidation(t *testing.T) {
	for _, build := range []lambdaBuildSpec{{"../escape", "dist/index"}, {"./cmd/index", "../escape"}, {"./cmd/index", "dist/testhost"}, {"./cmd/index", "dist/testhost/nested"}, {"./cmd/index", "dist"}} {
		m := fixture(t, "email").spec
		m.DiscoveryStack = &discoveryStackSpec{Builds: map[string]lambdaBuildSpec{"listArchive": build}}
		if m.validateIndexBuilds() == nil {
			t.Errorf("invalid build accepted: %+v", build)
		}
	}
	m := fixture(t, "email").spec
	m.DiscoveryStack = &discoveryStackSpec{Builds: map[string]lambdaBuildSpec{"listArchive": {"./cmd/list", "dist/index"}, "beginArchive": {"./cmd/begin", "dist/INDEX"}}}
	if m.validateIndexBuilds() == nil {
		t.Fatal("case-insensitive collision accepted")
	}
	m.DiscoveryStack.Builds = map[string]lambdaBuildSpec{"aws:region": {"./cmd/list", "dist/index"}}
	if m.validateIndexBuilds() == nil {
		t.Fatal("reserved config key accepted")
	}
}

func TestIndexBuildsUseSeparateArchivesAndReleaseLocks(t *testing.T) {
	cli, root, log := preparedFixture(t)
	cli.spec.DiscoveryStack = &discoveryStackSpec{Builds: map[string]lambdaBuildSpec{}}
	for _, operation := range []string{"list", "begin", "publish", "retire"} {
		cli.spec.DiscoveryStack.Builds[operation+"Archive"] = lambdaBuildSpec{"./cmd/" + operation, "dist/index-" + operation}
	}
	for attempt := 0; attempt < 2; attempt++ {
		config, unlock, err := cli.buildIndex(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if len(config) != 4 {
			t.Fatal("missing archives")
		}
		for _, item := range config {
			if !strings.HasSuffix(item[1], filepath.Join("index-"+strings.TrimSuffix(item[0], "Archive"), "lambda.zip")) {
				t.Fatal(item)
			}
			z, err := zip.OpenReader(item[1])
			if err != nil {
				t.Fatal(err)
			}
			if len(z.File) != 1 || z.File[0].Name != "bootstrap" || z.File[0].Mode().Perm() != 0755 {
				t.Fatal("invalid Lambda archive")
			}
			z.Close()
		}
		unlock()
	}
	raw, _ := os.ReadFile(log)
	if strings.Count(string(raw), `["go", "build",`) != 4 || strings.Contains(string(raw), `["go", "run",`) {
		t.Fatalf("reused app preparation or rebuilt cached Lambdas: %s", raw)
	}
	t.Setenv("MOCK_BUILD_FAIL_PACKAGE", "./cmd/list")
	os.Remove(filepath.Join(root, "dist/index-list/lambda.zip"))
	if _, _, err := cli.buildIndex(t.Context(), root); err == nil {
		t.Fatal("partial build failure ignored")
	}
	release, err := operationLock(filepath.Join(root, "dist/index-begin/build.lock"))
	if err != nil {
		t.Fatal("earlier build lock leaked", err)
	}
	release()
	cli.spec.DiscoveryStack.Builds = nil
	config, unlock, err := cli.buildIndex(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if len(config) != 1 || config[0][0] != "archive" {
		t.Fatal("legacy archive changed")
	}
}
