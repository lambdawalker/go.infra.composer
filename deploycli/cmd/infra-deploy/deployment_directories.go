package main

import (
	"os"
	"path/filepath"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

func (cli deployCLI) browserDeploymentDirectories(root, requestedProject, environment string) []wizardweb.DeploymentDirectory {
	local := filepath.Join(root, ".deploy")
	data := cli.browserDataPath(root, requestedProject)
	reports := filepath.Join(data, "reports")
	validEnvironment := cli.spec.validEnvironment(environment)
	if validEnvironment {
		reports = filepath.Join(reports, environment)
	}
	directories := []wizardweb.DeploymentDirectory{
		{ID: "workspace", Label: "Repository deployment data", Path: local, Description: "Project identity, wizard settings, and local deployment files."},
	}
	if home, err := os.UserHomeDir(); err == nil {
		composerDir := filepath.Join(home, ".infra-composer")
		if project := cli.spec.registeredProject(root, composerDir, requestedProject); project != "" {
			projectDir := filepath.Join(composerDir, project)
			directories = append(directories, wizardweb.DeploymentDirectory{
				ID: "project", Label: "Saved project records", Path: projectDir, Description: "Infra Composer records for this project and its environments.",
			})
			if cli.spec.DeploymentRegistry && cli.spec.DiscoveryStack != nil {
				directories = append(directories, wizardweb.DeploymentDirectory{
					ID: "shared", Label: "Saved shared index records", Path: filepath.Join(projectDir, "shared"),
					Description: "Shared index backend, stack configuration, outputs, and encrypted vault.",
				})
			}
			if validEnvironment {
				directories = append(directories, wizardweb.DeploymentDirectory{
					ID: "environment", Label: "Saved environment records", Path: filepath.Join(projectDir, "environments", environment),
					Description: "AWS target, stack records, outputs, and discovery settings.",
				})
			}
		}
	}
	if validEnvironment && !cli.spec.DeploymentRegistry {
		directories = append(directories, wizardweb.DeploymentDirectory{
			ID: "vault", Label: "Local environment files", Path: filepath.Join(local, "environments", environment),
			Description: "Mirrored environment settings and encrypted vault files.",
		})
	}
	directories = append(directories,
		wizardweb.DeploymentDirectory{ID: "reports", Label: "Deployment reports", Path: reports, Description: "Saved reports from Pulumi previews and deployments."},
		wizardweb.DeploymentDirectory{ID: "build", Label: "Build artifacts", Path: filepath.Join(root, cli.spec.BuildDir), Description: "Packaged deployment artifacts and build receipts."},
		wizardweb.DeploymentDirectory{ID: "pulumi", Label: "Pulumi project", Path: filepath.Join(root, cli.spec.PulumiDir), Description: "The Pulumi program and local stack configuration."},
	)
	if index := cli.spec.DiscoveryStack; index != nil {
		directories = append(directories, wizardweb.DeploymentDirectory{
			ID: "discovery", Label: "Shared discovery index project", Path: filepath.Join(root, index.PulumiDir),
			Description: "The Pulumi program and local configuration for the shared index.",
		})
	}
	return directories
}
