package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStandardIndexSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    *standardIndexSettings
		custom *discoveryStackSpec
	}{
		{"implicit", nil, nil},
		{"middleware", &standardIndexSettings{PulumiProject: "greeting-discovery", Stack: "shared", Builds: map[string]lambdaBuildSpec{"beginArchive": {Package: "./cmd/custom", Directory: "dist/custom"}}}, nil},
		{"custom", nil, &discoveryStackSpec{PulumiDir: "custom", Stack: "existing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := manifest{Feature: "greeting", DeploymentRegistry: true, StandardIndex: tc.cfg, DiscoveryStack: tc.custom}
			if err := m.defaultIndex(); err != nil {
				t.Fatal(err)
			}
			idx := m.DiscoveryStack
			if tc.custom != nil {
				if idx != tc.custom || idx.standardBuilds != nil {
					t.Fatal("custom stack replaced")
				}
				return
			}
			if idx.ArtifactDescriptions["shared-index"] == "" {
				t.Fatal("bundled index lacks the shared-index component description")
			}
			if len(idx.Builds) != 4 || idx.PulumiProject != "greeting-discovery" || idx.Stack != "shared" || !idx.standardBuilds["retireArchive"] {
				t.Fatalf("unexpected stack %+v", idx)
			}
			if tc.cfg != nil && (idx.standardBuilds["beginArchive"] || idx.Builds["beginArchive"].Package != "./cmd/custom") {
				t.Fatal("override ignored")
			}
			root := t.TempDir()
			if err := installStandardIndex(root, *idx); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, idx.PulumiDir, "Pulumi.yaml"))
			if err != nil || string(data) != "name: greeting-discovery\nruntime: go\ndescription: Shared environment directory\n" {
				t.Fatal(string(data), err)
			}
			if err := installStandardIndex(root, *idx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
