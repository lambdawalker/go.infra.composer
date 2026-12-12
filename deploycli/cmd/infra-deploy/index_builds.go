package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

func (m manifest) validateIndexBuilds() error {
	if m.DiscoveryStack == nil {
		return nil
	}
	builds := m.DiscoveryStack.Builds
	if len(builds) > 16 {
		return fmt.Errorf("DiscoveryStack.Builds supports at most 16 archives")
	}
	dirs := []string{strings.ToLower(m.BuildDir)}
	for key, build := range builds {
		if !pattern(`^[a-z][A-Za-z0-9]*Archive$`, key) || !strings.HasPrefix(build.Package, "./") ||
			!repoPath(strings.TrimPrefix(build.Package, "./")) || !repoPath(build.Directory) || !strings.HasPrefix(build.Directory, "dist/") {
			return fmt.Errorf("invalid shared index build %q", key)
		}
		dir := strings.ToLower(build.Directory)
		for _, other := range dirs {
			if dir == other || strings.HasPrefix(dir, other+"/") || strings.HasPrefix(other, dir+"/") {
				return fmt.Errorf("shared index build directories must be distinct and not overlap")
			}
		}
		dirs = append(dirs, dir)
	}
	return nil
}

// Build and lock each independent Lambda archive until the saved plan has been
// applied. Older manifests retain their single archive and preparation behavior.
func (cli deployCLI) buildIndex(ctx context.Context, root string) ([][2]string, func(), error) {
	builds := cli.spec.DiscoveryStack.Builds
	keys := make([]string, 0, len(builds))
	for key := range builds {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		keys = []string{"archive"}
	}
	var locks []func()
	unlock := func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i]()
		}
		locks = nil
	}
	var config [][2]string
	for _, key := range keys {
		builder := cli
		if key != "archive" {
			build := builds[key]
			builder.spec.BuildPackage, builder.spec.BuildDir = build.Package, build.Directory
			builder.spec.PrepareBuild = nil
			if cli.spec.DiscoveryStack.standardBuilds[key] {
				builder.spec.BuildWorkingDir = filepath.Dir(cli.spec.DiscoveryStack.PulumiDir)
			}
		}
		archive, err := builder.build(ctx, root, false)
		if err != nil {
			unlock()
			return nil, nil, fmt.Errorf("build shared index %s: %w", key, err)
		}
		release, err := operationLock(filepath.Join(filepath.Dir(archive), "build.lock"))
		if err != nil {
			unlock()
			return nil, nil, err
		}
		locks = append(locks, release)
		config = append(config, [2]string{key, archive})
	}
	return config, unlock, nil
}
