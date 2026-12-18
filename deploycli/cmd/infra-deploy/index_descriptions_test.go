package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
	"github.com/lambdawalker/go.infra.composer/reporting/pulumicli"
)

func TestIndexDescriptionsReachStatePreviewCacheAndReports(t *testing.T) {
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.ArtifactDescriptions = map[string]string{"handler": "Runs the environment application."}
	cli.spec.DiscoveryStack = &discoveryStackSpec{
		PulumiDir: "infrastructure/discovery", PulumiProject: "index", Stack: "shared",
		ArtifactDescriptions: map[string]string{
			"handler":   "Serves the shared environment directory.",
			"listRoute": "Returns published environment URLs to clients.",
		},
	}
	// Exercise the manifest decoder as well as validation of the optional catalog.
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, p := range []struct{ dir, name string }{{cli.spec.PulumiDir, cli.spec.PulumiProject}, {cli.spec.DiscoveryStack.PulumiDir, "index"}} {
		if err := os.MkdirAll(filepath.Join(root, p.dir), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p.dir, "Pulumi.yaml"), []byte("name: "+p.name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(cli.spec)
	if err := os.WriteFile(filepath.Join(root, "deploy.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	spec, err := readManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	cli.spec = spec
	indexCLI := cli.indexReportCLI()
	state := `{"deployment":{"resources":[{"urn":"urn:pulumi:shared::index::aws:lambda/function:Function::handler","type":"aws:lambda/function:Function","id":"index-handler"}]}}`
	r := &featureReport{cli: indexCLI, run: func(context.Context, string, ...string) ([]byte, error) { return []byte(state), nil }}
	r.readState(t.Context())
	if len(r.report.Artifacts) != 1 || r.report.Artifacts[0].Description != spec.DiscoveryStack.ArtifactDescriptions["handler"] {
		t.Fatalf("missing index purpose from state: %+v", r.report)
	}
	preview := `{"resourcePreEvent":{"metadata":{"urn":"urn:pulumi:shared::index::aws:apigatewayv2/route:Route::listRoute","type":"aws:apigatewayv2/route:Route","op":"create"}}}`
	artifacts, err := pulumicli.ApplyPreview(r.report.Artifacts, strings.NewReader(preview))
	if err != nil {
		t.Fatal(err)
	}
	r.report.Artifacts = indexCLI.ownFeature(artifacts)
	for _, a := range r.report.Artifacts {
		if a.Description != spec.DiscoveryStack.ArtifactDescriptions[a.Name] || a.Feature != "Shared index" {
			t.Fatalf("index preview lost purpose or scope: %+v", a)
		}
	}
	output := t.TempDir()
	if err := writeFeatureBundle(output, r.report, nil); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"html", "md", "json"} {
		b, err := os.ReadFile(filepath.Join(output, "artifacts."+ext))
		if err != nil {
			t.Fatal(err)
		}
		for _, description := range spec.DiscoveryStack.ArtifactDescriptions {
			if !strings.Contains(string(b), description) {
				t.Fatalf("%s report lost purpose %q", ext, description)
			}
		}
	}
	// A new checkout shows current descriptions even when the saved inventory predates them.
	deployment := "index-lion"
	target := cli.indexWorkspace(root, deployment)
	cached := target.Inventory
	cached.Artifacts = []reporting.Artifact{
		{Key: "urn:pulumi:shared::index::aws:lambda/function:Function::handler", Name: "handler", Type: "aws:lambda/function:Function", Description: "Old purpose"},
		{Key: "bootstrap:state-bucket:fixture", Name: "fixture", Type: "aws:s3/stateBucket", Description: "Old state purpose"},
	}
	private := filepath.Join(cli.browserDataPath(root, deployment), "shared")
	if err := reporting.SaveCache(reporting.CachePath(filepath.Join(private, "reports"), cached.Scope), cached); err != nil {
		t.Fatal(err)
	}
	target = cli.indexWorkspace(root, deployment)
	if target.Source != "saved" {
		t.Fatal("did not open saved inventory")
	}
	for _, a := range target.Inventory.Artifacts {
		want := spec.DiscoveryStack.ArtifactDescriptions[a.Name]
		if a.Type == "aws:s3/stateBucket" {
			want = indexCLI.stateBucketDescription()
		}
		if a.Description != want || a.Feature != "Shared index" {
			t.Fatalf("stale saved purpose: %+v", a)
		}
	}
	cached.Metadata = reporting.Metadata{Operation: "drift", FinishedAt: time.Now().UTC()}
	cached.Artifacts = cached.Artifacts[:1]
	cached.Artifacts[0].Observation = reporting.Observation{Status: reporting.Present, Source: "pulumi-refresh", ObservedAt: cached.Metadata.FinishedAt}
	if err := reporting.SaveCache(driftCachePath(private, cached.Scope), cached); err != nil {
		t.Fatal(err)
	}
	target = cli.indexWorkspace(root, deployment)
	if target.Source != "drift" || len(target.Inventory.Artifacts) != 2 || target.Inventory.Artifacts[0].Description != spec.DiscoveryStack.ArtifactDescriptions["handler"] {
		t.Fatalf("unexpected index purposes from %s: %+v", target.Source, target.Inventory.Artifacts)
	}
	environment := cli.ownFeature([]reporting.Artifact{{Name: "handler"}})
	if environment[0].Description != "Runs the environment application." {
		t.Fatal("index description leaked into environment")
	}
	cli.spec.DiscoveryStack.ArtifactDescriptions = nil
	if len(cli.indexReportCLI().spec.ArtifactDescriptions) != 0 {
		t.Fatal("legacy index inherited environment descriptions")
	}
}
