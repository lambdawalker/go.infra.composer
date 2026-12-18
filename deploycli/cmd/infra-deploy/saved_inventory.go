package main

import (
	"encoding/json"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

// savedInventory is read-only. It can prepare the browser's workspace before
// the vault and AWS login, but its artifact evidence is never a live check.
// The regular deployment path validates malformed records and remote state.
func (cli deployCLI) savedInventory(root, requestedProject, requestedEnv string) (reporting.Report, string) {
	report := reporting.Report{Scope: reporting.Scope{
		Repository: cli.owner(), Project: cli.spec.PulumiProject,
	}}
	local := filepath.Join(root, ".deploy")
	home, err := os.UserHomeDir()
	if err != nil {
		return report, "repository"
	}
	composerDir := filepath.Join(home, ".infra-composer")
	project := cli.spec.registeredProject(root, composerDir, requestedProject)
	if project == "" {
		return report, "repository"
	}
	central := filepath.Join(composerDir, project)
	if cli.spec.DeploymentRegistry {
		local = central
	}
	if requestedEnv == "" {
		var flags struct {
			Version     int
			Environment string
		}
		if b, err := os.ReadFile(filepath.Join(local, "flags.json")); err == nil &&
			json.Unmarshal(b, &flags) == nil && flags.Version == 1 {
			requestedEnv = flags.Environment
		}
	}
	if !cli.spec.validEnvironment(requestedEnv) {
		return report, "repository"
	}
	report.Scope.Environment = requestedEnv
	report.Scope.Stack = cli.spec.stackName(project, requestedEnv)
	private := filepath.Join(central, "environments", requestedEnv)
	var settings Settings
	if b, err := os.ReadFile(filepath.Join(private, "settings.json")); err != nil ||
		json.Unmarshal(b, &settings) != nil || settings.Version != 1 ||
		settings.Environment != requestedEnv || !pattern(`^\d{12}$`, settings.Account) ||
		!validRegion(settings.Region) || !validBackend(settings.Backend) {
		return report, "selected-target"
	}
	report.Scope.Account = settings.Account
	report.Scope.Region = settings.Region
	report.Scope.Backend = settings.Backend
	cache := reporting.CachePath(filepath.Join(private, "reports"), report.Scope)
	previous, err := reporting.LoadCache(cache, report.Scope)
	// Older installations may have saved the teardown bundle but retained the
	// pre-teardown inventory cache. Prefer newer scoped operation evidence.
	if _, receiptErr := os.Stat(filepath.Join(private, "applied.json")); os.IsNotExist(receiptErr) && previous.Metadata.Operation != "destroy" {
		var latest reporting.Report
		for _, r := range deploymentHistory(local, report.Scope) {
			if r.FinishedAt.After(latest.Metadata.FinishedAt) {
				latest = r.Report
			}
		}
		if removed, ok := removedInventory(latest); ok && !removed.Metadata.FinishedAt.Before(previous.Metadata.FinishedAt) {
			cli.describeArtifacts(removed.Artifacts)
			return removed, "teardown"
		}
	}
	if err != nil {
		return report, "saved-target"
	}
	if removed, ok := removedInventory(previous); ok {
		cli.describeArtifacts(removed.Artifacts)
		return removed, "teardown"
	}
	cli.spec.restoreCachedGroups(&previous)
	if len(cli.spec.ArtifactFeaturePrefixes) > 0 || len(cli.spec.LegacyComponentNames) > 0 {
		previous.Artifacts = cli.ownFeature(previous.Artifacts)
	} else {
		// The current catalog can change independently of cached ownership.
		cli.describeArtifacts(previous.Artifacts)
	}
	// A previous report describes a known inventory, not present cloud state or
	// a plan for this run. Keep only safe identities and relationships.
	for i := range previous.Artifacts {
		previous.Artifacts[i].PlannedAction = ""
		previous.Artifacts[i].Observation = reporting.Observation{Status: reporting.Unknown, Reason: reporting.Unchecked}
	}
	previous.Metadata.Revision = ""
	return previous, "saved-report"
}

func removedInventory(report reporting.Report) (reporting.Report, bool) {
	if report.Metadata.Operation != "destroy" || (report.Metadata.Outcome != "succeeded" && report.Metadata.Outcome != "incomplete") {
		return report, false
	}
	report.Artifacts = slices.DeleteFunc(slices.Clone(report.Artifacts), func(a reporting.Artifact) bool { return !strings.HasPrefix(a.Key, "bootstrap:") })
	return report, true
}

// Legacy reports discarded component flags and parent links. A child URN keeps
// its parent's qualified type, but not its name. A manifest may supply the name
// for singleton root components. Never infer ownership from a name prefix.
func (m manifest) restoreCachedGroups(report *reporting.Report) {
	scope := "urn:pulumi:" + report.Scope.Stack + "::" + report.Scope.Project + "::"
	for _, typ := range slices.Sorted(maps.Keys(m.LegacyComponentNames)) {
		name := m.LegacyComponentNames[typ]
		key := scope + typ + "::" + name
		group := -1
		var children []int
		ambiguous := false
		for i, a := range report.Artifacts {
			if !strings.HasPrefix(a.Key, scope) || strings.Contains(a.Key, "#previous-physical-id:") {
				continue
			}
			path, _, ok := strings.Cut(strings.TrimPrefix(a.Key, scope), "::")
			if !ok {
				continue
			}
			switch path {
			case typ:
				if a.Key != key || a.Type != typ {
					ambiguous = true
				} else {
					group = i
				}
			case typ + "$" + a.Type:
				children = append(children, i)
			}
		}
		if ambiguous || (group < 0 && len(children) == 0) {
			continue
		}
		legacy := group < 0 || !report.Artifacts[group].Component
		if group < 0 {
			report.Artifacts = append(report.Artifacts, reporting.Artifact{Key: key, Name: name, Type: typ, Component: true,
				Observation: reporting.Observation{Status: reporting.Unknown, Reason: reporting.Unchecked}})
		} else {
			report.Artifacts[group].Component = true
		}
		for _, i := range children {
			if legacy || report.Artifacts[i].Parent == "" {
				report.Artifacts[i].Parent = key
			}
		}
	}
}

func (cli deployCLI) publishSavedInventory(session *wizardweb.Session, root, project, env string) {
	if session == nil {
		return
	}
	report, source := cli.savedInventory(root, project, env)
	drift := cli.savedDrift(root, project, report.Scope)
	report, source = inventoryWithSavedDrift(report, source, drift)
	session.InventoryWithSource(report, source)
	session.SetDrift(drift)
	session.SetDeploymentHistory(deploymentHistory(cli.browserDataPath(root, project), report.Scope))
	session.SetSettingsFields(cli.startupSettingsFields(root, project, env, report, source))
	session.SetDeploymentDirectories(cli.browserDeploymentDirectories(root, project, env))
}

// startupSettingsFields is a read-only form schema for the workspace before an
// action starts. It reads only nonsecret settings and manifest-ordered inputs;
// the live form replaces this snapshot when the user can edit it.
func (cli deployCLI) startupSettingsFields(root, requestedProject, requestedEnv string, report reporting.Report, source string) []wizardweb.Field {
	project := cli.spec.DefaultProject
	if project == "" {
		project = cli.spec.PulumiProject
	}
	if validProjectName(requestedProject) || (cli.spec.DeploymentRegistry && validDeploymentName(requestedProject)) {
		project = requestedProject
	}
	environment := requestedEnv
	if report.Scope.Environment != "" {
		environment = report.Scope.Environment
	}
	if environment == "" {
		environment = "dev"
	}
	form := deploymentForm{
		project:         project,
		target:          Settings{Version: 1, Environment: environment, Region: "us-east-2", Account: "auto", Backend: "new"},
		canCreateBucket: true, hasMemory: cli.spec.Memory != 0, memory: cli.spec.Memory,
		inputs: cli.spec.inputFlags(flag.NewFlagSet("workspace-inputs", flag.ContinueOnError)),
	}
	if cli.spec.DeploymentRegistry && source != "repository" {
		if home, err := os.UserHomeDir(); err == nil {
			composerDir := filepath.Join(home, ".infra-composer")
			if name := cli.spec.registeredProject(root, composerDir, requestedProject); name != "" {
				form.project = name
				private := filepath.Join(composerDir, name, "environments", environment)
				form.defaults, _ = form.inputs.defaults(cli.spec.InputsFile, private)
				var saved Settings
				if readDeploymentJSON(filepath.Join(private, "settings.json"), &saved) == nil && saved.Environment == environment &&
					saved.Account == report.Scope.Account && saved.Region == report.Scope.Region && saved.Backend == report.Scope.Backend {
					form.saved, form.target = saved, saved
				}
			}
		}
	} else if source != "repository" {
		// savedInventory verified that the local project belongs to this checkout
		// and that its central registry matches. Reuse that identity, not a hint.
		var record projectRecord
		if data, err := os.ReadFile(filepath.Join(root, ".deploy", "project.json")); err == nil &&
			json.Unmarshal(data, &record) == nil && record.Version == 1 && record.Root == root && validProjectName(record.Name) {
			form.project = record.Name
			if home, err := os.UserHomeDir(); err == nil && pattern(`^[a-z][a-z0-9-]{0,30}$`, environment) {
				private := filepath.Join(home, ".infra-composer", record.Name, "environments", environment)
				if defaults, err := form.inputs.defaults(cli.spec.InputsFile, private); err == nil {
					form.defaults = defaults
				}
				if report.Scope.Account != "" {
					var saved Settings
					if data, err := os.ReadFile(filepath.Join(private, "settings.json")); err == nil &&
						json.Unmarshal(data, &saved) == nil && saved.Version == 1 &&
						saved.Environment == environment && saved.Account == report.Scope.Account &&
						saved.Region == report.Scope.Region && saved.Backend == report.Scope.Backend {
						form.saved = saved
						form.target = saved
						if saved.Profile != "" {
							form.profiles = []wizardweb.Option{{Value: saved.Profile, Label: saved.Profile}}
						}
					}
				}
				if form.hasMemory {
					var flags struct{ Version, Memory int }
					if data, err := os.ReadFile(filepath.Join(private, "flags.json")); err == nil &&
						json.Unmarshal(data, &flags) == nil && flags.Version == 1 &&
						flags.Memory >= 128 && flags.Memory <= 10240 {
						form.memory = flags.Memory
					}
				}
			}
		}
	}
	form.pulumiProject, form.stack = cli.spec.PulumiProject, cli.spec.stackName(form.project, environment)
	form.private = filepath.Join(cli.browserDataPath(root, form.project), "environments", environment)
	domain, _ := readDeploymentDomain(cli.browserDataPath(root, form.project))
	form.domainFields = cli.domainFields(root, form.project, environment, true)
	form.inputs.bindDomain(domain)
	fields := form.fields()
	values := make(map[string]string)
	for _, field := range fields {
		if field.Group == "Project inputs" && !field.ReadOnly {
			values[field.Name] = field.Value
		}
	}
	form.inputs, _ = resolveFeatureDraft(form.inputs, environment, values)
	return form.acceptedFields(values)
}
