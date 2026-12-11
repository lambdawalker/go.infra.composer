package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/standardindex"
)

// This is the source revision of the embedded Go module, also used for permalinks.
const standardIndexRevision = "a72e251fc91b99ab9f29dfd48370fad3df4502d2"

type standardIndexSettings struct {
	PulumiProject string
	Stack         string
	Builds        map[string]lambdaBuildSpec
}

func (m *manifest) defaultIndex() error {
	if m.StandardIndex != nil && (!m.DeploymentRegistry || m.DiscoveryStack != nil) {
		return errors.New("StandardIndex requires DeploymentRegistry and is mutually exclusive with DiscoveryStack")
	}
	if !m.DeploymentRegistry || m.DiscoveryStack != nil {
		return nil
	}
	cfg := standardIndexSettings{}
	if m.StandardIndex != nil {
		cfg = *m.StandardIndex
	}
	if cfg.PulumiProject == "" {
		name := m.Feature
		if len(name) > 38 {
			name = name[:38]
		}
		cfg.PulumiProject = strings.TrimRight(name, "-") + "-discovery"
	}
	if cfg.Stack == "" {
		cfg.Stack = "shared"
	}
	var catalog struct {
		DiscoveryStack      discoveryStackSpec
		ArtifactAttachments map[string]string
	}
	data, err := standardindex.Files.ReadFile("catalog.json")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return err
	}
	spec := catalog.DiscoveryStack
	spec.Stack, spec.PulumiProject = cfg.Stack, cfg.PulumiProject
	spec.PulumiDir = ".deploy/standard-index/" + standardIndexRevision + "-" + cfg.PulumiProject + "/program"
	spec.standardBuilds = map[string]bool{}
	spec.Builds = map[string]lambdaBuildSpec{}
	for _, op := range []string{"list", "begin", "publish", "retire"} {
		key := op + "Archive"
		spec.Builds[key] = lambdaBuildSpec{Package: "./cmd/index-" + op, Directory: "dist/index-" + op}
		spec.standardBuilds[key] = true
	}
	for key, b := range cfg.Builds {
		if !spec.standardBuilds[key] {
			return fmt.Errorf("unknown standard index archive %q", key)
		}
		spec.Builds[key] = b
		spec.standardBuilds[key] = false
	}
	m.DiscoveryStack = &spec
	// Keep consumer-provided hints ahead of the default report catalog.
	maps.Copy(catalog.ArtifactAttachments, m.ArtifactAttachments)
	spec.standardAttachments = catalog.ArtifactAttachments
	return nil
}

// Publish a complete, disposable program directory in one rename. Another
// wizard may finish installing this identical revision concurrently.
func installStandardIndex(root string, spec discoveryStackSpec) error {
	dest := filepath.Dir(filepath.Join(root, filepath.FromSlash(spec.PulumiDir)))
	ready := func() bool { _, err := os.Stat(filepath.Join(dest, "program", "Pulumi.yaml")); return err == nil }
	if ready() {
		return nil
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, "install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := os.CopyFS(temp, standardindex.Files); err != nil {
		return err
	}
	project := "name: " + spec.PulumiProject + "\nruntime: go\ndescription: Shared environment directory\n"
	if err := os.WriteFile(filepath.Join(temp, "program", "Pulumi.yaml"), []byte(project), 0600); err != nil {
		return err
	}
	if err := os.Rename(temp, dest); err != nil && !ready() {
		return err
	}
	return nil
}

func loadStandardSources(s *wizardweb.Session, spec *discoveryStackSpec) {
	s.LoadStandardIndexSources(standardindex.Files, standardIndexRevision, spec.standardAttachments)
}
