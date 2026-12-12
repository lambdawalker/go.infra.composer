package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

func (cli deployCLI) hasSharedIndex() bool {
	return cli.spec.DeploymentRegistry && cli.spec.DiscoveryStack != nil
}

func indexAction(action string) bool {
	switch action {
	case wizardweb.IndexDriftAction, "deploy-index", "register-index", "preview-index", "status-index", "report-index", "destroy-index":
		return true
	}
	return false
}

func requiresIndex(action string) bool {
	switch action {
	case "setup", "preview", "deploy", "github-setup":
		return true
	}
	return false
}

func indexActions(record sharedIndexRecord) []wizardweb.Option {
	label := "Preview and deploy shared index"
	if !record.AppliedAt.IsZero() {
		label = "Preview and update shared index"
	}
	return []wizardweb.Option{
		{Value: "deploy-index", Label: label, Description: "Review and apply changes to this deployment’s shared discovery index."},
		{Value: "register-index", Label: "Register existing shared index", Description: "Verify and save an existing index’s AWS target and state location."},
		{Value: "preview-index", Label: "Preview index changes", Description: "Build and review the proposed index resources."},
		{Value: wizardweb.IndexDriftAction, Label: "Check shared index drift", Description: "Verify resource presence with a read-only Pulumi refresh."},
		{Value: "status-index", Label: "Check index status", Description: "Verify the stack, outputs, and discovery endpoint."},
		{Value: "report-index", Label: "Generate index artifact report", Description: "Read the index resources and save its topology and artifact report."},
		{Value: "destroy-index", Label: "Remove shared index", Description: "Remove the index after all environment stacks have been removed."},
	}
}

func (cli deployCLI) indexReportCLI() deployCLI {
	spec := cli.spec
	spec.PulumiProject, spec.PulumiDir = spec.DiscoveryStack.PulumiProject, spec.DiscoveryStack.PulumiDir
	spec.Feature = "Shared index"
	if hints := spec.DiscoveryStack.standardAttachments; hints != nil {
		spec.ArtifactAttachments = hints
	}
	spec.ArtifactFeaturePrefixes = nil
	spec.ArtifactDescriptions = spec.DiscoveryStack.ArtifactDescriptions
	return deployCLI{spec: spec}
}

func (cli deployCLI) indexWorkspace(root, deployment string) wizardweb.EnvironmentTarget {
	if deployment == "" {
		if home, err := os.UserHomeDir(); err == nil {
			deployment = cli.spec.registeredProject(root, filepath.Join(home, ".infra-composer"), "")
		}
	}
	central := cli.browserDataPath(root, deployment)
	private := filepath.Join(central, "shared")
	record, err := cli.savedSharedIndex(central, deployment)
	state := &wizardweb.SharedIndex{Status: "setup", Message: "Deploy or register the shared index to enable environment deployments."}
	if err != nil {
		record = sharedIndexRecord{Deployment: deployment, PulumiProject: cli.spec.DiscoveryStack.PulumiProject}
		if validDeploymentName(deployment) {
			record.Stack = cli.spec.sharedIndexSpec(deployment).Stack
		}
		// A draft only supplies editable defaults and never establishes readiness.
		var draft sharedIndexRecord
		if readDeploymentJSON(filepath.Join(private, "settings.json"), &draft) == nil && draft.Deployment == deployment {
			record = draft
			if draft.Status == "failed" {
				state.Status, state.Message = "failed", draft.LastError
			}
		}
		if !errors.Is(err, os.ErrNotExist) {
			state.Status, state.Message = "failed", err.Error()
		}
	} else {
		state.Status = record.Status
		if state.Status == "" {
			state.Status = "setup"
			if record.URL != "" && !record.AppliedAt.IsZero() {
				state.Status = "ready"
			}
		}
		state.Ready = state.Status == "ready" && record.URL != "" && !record.AppliedAt.IsZero()
		if state.Ready {
			state.Message = "Shared index is deployed. Its live status is checked before environment deployment."
		}
		if record.LastError != "" {
			state.Message = record.LastError
		}
	}
	backend := record.Backend
	if backend == "" || backend == "new" {
		var receipt bucketReceipt
		if readDeploymentJSON(filepath.Join(private, "state-bucket.json"), &receipt) == nil && receipt.Name != "" {
			backend = "s3://" + receipt.Name + "/infra-composer/" + deployment
		}
	}
	parsed, _ := url.Parse(backend)
	bucket, prefix := "", ""
	if parsed != nil && parsed.Scheme == "s3" {
		bucket, prefix = parsed.Host, strings.TrimPrefix(parsed.Path, "/")
	}
	field := func(name, label, value string) wizardweb.Field {
		group := "Deployment"
		switch name {
		case "profile", "account", "region":
			group = "AWS SSO"
		case "index-bucket", "index-prefix", "index-backend", "pulumi-project", "stack":
			group = "Pulumi"
		case "index-url":
			group = "Endpoints"
		case "status", "applied", "checked", "attempt", "last-error":
			group = "Status"
		}
		return wizardweb.Field{Name: name, Group: group, Label: label, Value: value, ReadOnly: true}
	}
	fields := []wizardweb.Field{
		field("deployment", "Deployment", deployment), field("status", "Index status", state.Status),
		field("profile", "AWS SSO profile", record.Profile), field("account", "AWS account", record.Account), field("region", "AWS region", record.Region),
		field("index-bucket", "S3 state bucket", bucket), field("index-prefix", "State prefix", prefix), field("index-backend", "S3 state URL", backend),
		field("pulumi-project", "Pulumi project", record.PulumiProject), field("stack", "Pulumi stack", record.Stack), field("index-url", "Discovery URL", record.URL),
	}
	for _, item := range []struct {
		name, label string
		value       time.Time
	}{{"applied", "Last deployment or registration", record.AppliedAt}, {"checked", "Last status check", record.CheckedAt}, {"attempt", "Last attempt", record.LastAttemptAt}} {
		if !item.value.IsZero() {
			fields = append(fields, field(item.name, item.label, item.value.Format(time.RFC3339)))
		}
	}
	if record.LastError != "" {
		fields = append(fields, field("last-error", "Last error", record.LastError))
	}
	fields = append(fields, cli.domainFields(root, deployment, "")...)
	fields = append(fields, (providerCredentials{}).fields()...)
	fields = append(fields, pulumiPassphraseField(private))
	scope := reporting.Scope{Repository: cli.owner(), Project: record.PulumiProject, Environment: "shared-index", Account: record.Account, Region: record.Region, Backend: record.Backend, Stack: record.Stack}
	report := reporting.Report{Scope: scope}
	source := "repository"
	if cached, e := reporting.LoadCache(reporting.CachePath(filepath.Join(private, "reports"), scope), scope); e == nil {
		report, source = cached, "saved"
		if removed, ok := removedInventory(cached); ok {
			report, source = removed, "teardown"
		}
	}
	if record.Status == "removed" && source != "teardown" {
		report.Artifacts = nil
		source = "teardown"
	}
	// Apply the current catalog when opening an older inventory, without a cloud operation.
	report.Artifacts = cli.indexReportCLI().ownFeature(report.Artifacts)
	dirs := []wizardweb.DeploymentDirectory{
		{ID: "shared", Label: "Shared index records", Path: private, Description: "Saved settings, stack configuration, outputs, and encrypted vault."},
		{ID: "index-reports", Label: "Shared index reports", Path: filepath.Join(private, "reports"), Description: "Index topology, deployment history, and artifact reports."},
	}
	actions := indexActions(record)
	if err != nil || record.Version == 0 || !validBackend(record.Backend) {
		actions = actions[:3]
	}
	if cli.spec.DeploymentDomain {
		actions = append(actions, domainAction())
	}
	drift, _ := reporting.LoadCache(driftCachePath(private, scope), scope)
	if source == "teardown" {
		drift = reporting.Report{}
	} else {
		report, source = inventoryWithSavedDrift(report, source, drift)
	}
	return wizardweb.EnvironmentTarget{Drift: drift, Inventory: report, Source: source, Fields: fields, Actions: actions, Index: state, History: deploymentHistory(private, scope), Directories: dirs}
}

func (cli deployCLI) configureBrowserIndex(session *wizardweb.Session, root, project string, force bool) {
	if !cli.hasSharedIndex() {
		return
	}
	target := cli.indexWorkspace(root, project)
	session.ConfigureIndex(target, force || session.Environment() == "")
	if !session.IndexSelected() {
		session.SetActionOptions(cli.browserEnvironmentTarget(root, project, session.Environment()).Actions, "")
	}
}

func (cli deployCLI) requireSavedIndex(central, deployment string) (sharedIndexRecord, error) {
	record, err := cli.savedSharedIndex(central, deployment)
	if err != nil {
		return record, fmt.Errorf("deploy or register the shared index before preparing an environment: %w", err)
	}
	if record.URL == "" || record.AppliedAt.IsZero() {
		return record, errors.New("deploy or register the shared index before preparing an environment")
	}
	return record, nil
}

// This runs under the deployment lock before environment setup can change cloud resources.
func (cli deployCLI) checkIndexPrerequisite(ctx context.Context, root, central, deployment, passphrase string, ci bool) (runErr error) {
	record, err := cli.requireSavedIndex(central, deployment)
	if err != nil {
		return err
	}
	private := filepath.Join(central, "shared")
	defer func() {
		record.CheckedAt = time.Now().UTC()
		record.Status, record.LastError = "ready", ""
		if runErr != nil {
			record.Status, record.LastError = "failed", indexFailureMessage(runErr)
		}
		runErr = errors.Join(runErr, saveDeploymentJSON(filepath.Join(private, "index.json"), record))
		if session := wizard(ctx).browser; session != nil {
			session.ConfigureIndex(cli.indexWorkspace(root, deployment), runErr != nil)
		}
	}()
	_, _, err = checkConnection(ctx, root, Settings{Profile: record.Profile, Account: record.Account, Region: record.Region, Backend: record.Backend}, ci, 2, true)
	if err != nil {
		return err
	}
	restore, err := connectionEnv(record.Profile, record.Region, ci)
	if err != nil {
		return err
	}
	defer restore()
	if !ci {
		if _, err := os.Stat(filepath.Join(private, "vault.bin")); err != nil {
			return errors.New("shared index vault is missing; register the index to recover its configuration")
		}
		secret, err := vault(ctx, filepath.Join(private, "vault.bin"), passphrase)
		if err != nil {
			return err
		}
		reset, err := setRunEnv("PULUMI_CONFIG_PASSPHRASE", secret)
		if err != nil {
			return err
		}
		defer reset()
	}
	ctx = withPulumiTarget(ctx, record.Backend, filepath.Join(private, "Pulumi.yaml"))
	dir := filepath.Join(root, cli.spec.DiscoveryStack.PulumiDir)
	if err := command(ctx, dir, "pulumi", "login", record.Backend, "--non-interactive"); err != nil {
		return err
	}
	return verifySharedIndex(ctx, dir, record)
}
