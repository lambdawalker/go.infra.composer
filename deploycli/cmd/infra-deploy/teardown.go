package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

type teardownBatchKey struct{}
type teardownProgressKey struct{}

// Each target contributes one equal share to resource removal.
func teardownProgress(ctx context.Context, fraction float64, step string) {
	if publish, ok := ctx.Value(teardownProgressKey{}).(func(float64, string)); ok {
		publish(fraction, step)
	}
}

type teardownBatch struct {
	project         string
	workspace       string
	vaultPassphrase string
	targets         map[string]Settings
}

type stackTeardown struct {
	protected  []string
	cloudflare bool
}

func inspectStackTeardown(ctx context.Context, dir, project, stack string) (stackTeardown, error) {
	raw, err := outputIn(ctx, dir, "pulumi", "stack", "export", "--stack", stack, "--non-interactive")
	if err != nil {
		return stackTeardown{}, fmt.Errorf("inspect stack before teardown: %w", err)
	}
	defer clear(raw)
	return readStackTeardown(raw, project, stack)
}

func readStackTeardown(raw []byte, project, stack string) (stackTeardown, error) {
	var state struct {
		Deployment *struct {
			Pending   []json.RawMessage `json:"pending_operations"`
			Resources []struct {
				URN, Type         string
				Protect, External bool
			}
		}
	}
	if err := json.Unmarshal(raw, &state); err != nil || state.Deployment == nil {
		return stackTeardown{}, errors.New("invalid Pulumi stack export")
	}
	if len(state.Deployment.Pending) != 0 {
		return stackTeardown{}, errors.New("reconcile pending Pulumi operations before removing this stack")
	}
	prefix := "urn:pulumi:" + stack + "::" + project + "::"
	var plan stackTeardown
	for _, resource := range state.Deployment.Resources {
		if !strings.HasPrefix(resource.URN, prefix) || resource.Type == "" {
			return stackTeardown{}, errors.New("Pulumi stack export contains a resource outside the selected stack or project")
		}
		if resource.External {
			continue
		}
		if resource.Protect {
			plan.protected = append(plan.protected, resource.URN)
		}
		if strings.HasPrefix(resource.Type, "cloudflare:") {
			plan.cloudflare = true
		}
	}
	return plan, nil
}

func (plan stackTeardown) withDNSCredentials(ctx context.Context, label string) (context.Context, error) {
	credentials := credentialsFrom(ctx)
	if !plan.cloudflare || credentials.configured(cloudflareField) {
		return ctx, nil
	}
	ui := wizard(ctx)
	const help = "Leave blank to use Pulumi provider configuration."
	if ui.browser != nil {
		values, _, err := ui.browser.AskForm(ctx, wizardweb.Prompt{
			Label:  label + " DNS credentials",
			Fields: []wizardweb.Field{{Name: cloudflareField, Label: "Cloudflare API token", Kind: "password", Help: help}},
		})
		if err != nil {
			return ctx, err
		}
		credentials.takeFormValues(values)
		ui.browser.Protect(credentials.Cloudflare)
		return context.WithValue(ctx, credentialsKey{}, credentials), nil
	}
	token, err := ui.secret(label + " Cloudflare API token. " + help)
	if err != nil {
		return ctx, err
	}
	credentials.Cloudflare = token
	return context.WithValue(ctx, credentialsKey{}, credentials), nil
}

// destroy runs only after confirmation and any required discovery retirement.
func (plan stackTeardown) destroy(ctx context.Context, stack string, run func(...string) error) error {
	for i, urn := range plan.protected {
		if err := run("state", "unprotect", urn, "--stack", stack, "--yes", "--non-interactive"); err != nil {
			return fmt.Errorf("remove Pulumi protection for %s: %w", urn, err)
		}
		teardownProgress(ctx, 0.5+0.2*float64(i+1)/float64(len(plan.protected)),
			fmt.Sprintf("Cleared protection on %d of %d resources", i+1, len(plan.protected)))
	}
	teardownProgress(ctx, 0.7, "Destroying Pulumi resources")
	if err := run("destroy", "--stack", stack, "--yes", "--non-interactive"); err != nil {
		return fmt.Errorf("destroy stack %s: %w", stack, err)
	}
	return nil
}

// destroyWithReport refreshes the inventory even when Pulumi stops partway through.
func (cli deployCLI) destroyWithReport(ctx context.Context, root, dir, stack, private, local string, settings Settings, plan stackTeardown, run func(...string) error) error {
	attempt := cli.newFeatureReport(ctx, root, dir, stack, private, local, settings, "", "destroy")
	attempt.applied = true
	err := plan.destroy(ctx, stack, run)
	if err == nil {
		teardownProgress(ctx, 0.9, "Saving teardown report")
	}
	attempt.applyCompleted = err == nil
	driftErr := os.Remove(driftCachePath(private, attempt.report.Scope))
	if errors.Is(driftErr, os.ErrNotExist) {
		driftErr = nil
	}
	reportErr := attempt.finish(ctx, err, false)
	if browser := wizard(ctx).browser; browser != nil {
		browser.RefreshTeardown(attempt.report, deploymentHistory(local, attempt.report.Scope))
	}
	return errors.Join(err, driftErr, reportErr)
}

// destroyAll works through the normal single-environment teardown path so each
// entry is retired before its own stack is destroyed. The shared index is last.
func (cli deployCLI) destroyAll(ctx context.Context, project, indexBackend, vaultPassphrase string, ci bool) (result error) {
	if ci {
		return errors.New("all-environments teardown requires interactive confirmation")
	}
	if cli.spec.DiscoveryStack == nil {
		return errors.New("this repository has no declared shared discovery stack")
	}
	ui := wizard(ctx)
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	name, local, central, err := cli.projectPaths(ctx, root, project, false)
	if err != nil {
		return err
	}
	var shared sharedIndexRecord
	if cli.spec.DeploymentRegistry {
		shared, err = cli.savedSharedIndex(central, name)
		if err != nil {
			return fmt.Errorf("read saved shared index: %w", err)
		}
		if indexBackend != "" && indexBackend != shared.Backend {
			return errors.New("S3 backend differs from saved shared index")
		}
		indexBackend = shared.Backend
	}
	if !validBackend(indexBackend) {
		var err error
		indexBackend, err = ui.input("Shared discovery index S3 state URL", "", "")
		if err != nil {
			return err
		}
		if !validBackend(indexBackend) {
			return errors.New("enter the existing s3://bucket/prefix for the shared discovery index")
		}
	}
	batch := &teardownBatch{project: name, workspace: local, vaultPassphrase: vaultPassphrase, targets: make(map[string]Settings)}
	if ui.browser != nil || cli.spec.DeploymentRegistry {
		unlock, err := operationLock(filepath.Join(local, "workspace.lock"))
		if err != nil {
			return err
		}
		defer unlock()
	}
	dirs, err := os.ReadDir(filepath.Join(central, "environments"))
	if err != nil && !(shared.Version != 0 && errors.Is(err, os.ErrNotExist)) {
		return fmt.Errorf("list saved environments: %w", err)
	}
	var environments []string
	var indexAccess Settings
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		if !pattern(`^[a-z][a-z0-9-]{0,30}$`, dir.Name()) {
			return fmt.Errorf("invalid saved environment name %q", dir.Name())
		}
		var saved Settings
		private := filepath.Join(central, "environments", dir.Name())
		b, err := os.ReadFile(filepath.Join(private, "settings.json"))
		if shared.Version != 0 && errors.Is(err, os.ErrNotExist) {
			if _, stackErr := os.Stat(filepath.Join(private, "stack.json")); errors.Is(stackErr, os.ErrNotExist) {
				continue
			}
		}
		if err != nil || json.Unmarshal(b, &saved) != nil || saved.Version != 1 || saved.Environment != dir.Name() ||
			!validBackend(saved.Backend) || (ui.browser != nil &&
			(!pattern(`^\d{12}$`, saved.Account) || !validRegion(saved.Region) || saved.Profile == "")) {
			return fmt.Errorf("saved target for %q is incomplete; resolve it before teardown", dir.Name())
		}
		environments = append(environments, dir.Name())
		batch.targets[dir.Name()] = saved
		if indexAccess.Account == "" {
			indexAccess = saved
		} else if indexAccess.Account != saved.Account || (shared.Version == 0 && indexAccess.Region != saved.Region) {
			return errors.New("saved environments span multiple AWS accounts or regions; remove them individually")
		}
	}
	slices.Sort(environments)
	if len(environments) == 0 && shared.Version == 0 {
		return errors.New("no saved deployment environments found")
	}
	var indexPassphrase string
	if shared.Version != 0 {
		if indexAccess.Account != "" && indexAccess.Account != shared.Account {
			return errors.New("shared index and environments use different AWS accounts")
		}
		indexAccess = Settings{Profile: shared.Profile, Region: shared.Region, Account: shared.Account}
		indexPassphrase, err = vault(ctx, filepath.Join(central, "shared", "vault.bin"), vaultPassphrase)
		if err == nil {
			var credentials providerCredentials
			var loadErr error
			if cli.sharedDomainCredentials(central) {
				credentials, loadErr = readDeploymentCredentials(central, filepath.Join(central, "shared"), vaultPassphrase)
			} else {
				credentials, loadErr = readCredentials(filepath.Join(central, "shared", "credentials.bin"), vaultPassphrase)
			}
			if loadErr != nil {
				return loadErr
			}
			ctx = context.WithValue(ctx, credentialsKey{}, mergeCredentials(credentials, credentialsFrom(ctx)))
		}
	} else {
		indexPassphrase, err = ui.secret("Shared discovery index Pulumi passphrase")
	}
	if err != nil {
		return err
	}
	if indexPassphrase == "" {
		return errors.New("shared index Pulumi passphrase required")
	}
	resetPassphrase, err := setRunEnv("PULUMI_CONFIG_PASSPHRASE", indexPassphrase)
	if err != nil {
		return err
	}
	defer resetPassphrase()
	_, _, err = checkConnection(ctx, root, indexAccess, false, 2, false)
	if err != nil {
		return fmt.Errorf("index account access: %w", err)
	}
	restoreAWS, err := connectionEnv(indexAccess.Profile, indexAccess.Region, false)
	if err != nil {
		return err
	}
	defer restoreAWS()
	index := *cli.spec.DiscoveryStack
	if shared.Version != 0 {
		index.Stack = shared.Stack
		ctx = withPulumiTarget(ctx, shared.Backend, filepath.Join(central, "shared", "Pulumi.yaml"))
	}
	indexDir := filepath.Join(root, index.PulumiDir)
	indexBucket, _, _ := strings.Cut(strings.TrimPrefix(indexBackend, "s3://"), "/")
	if err := command(ctx, root, "aws", "s3api", "head-bucket", "--bucket", indexBucket, "--expected-bucket-owner", indexAccess.Account); err != nil {
		return fmt.Errorf("verify shared index state bucket ownership: %w", err)
	}
	if err := command(ctx, indexDir, "pulumi", "login", indexBackend, "--non-interactive"); err != nil {
		return err
	}
	raw, err := outputIn(ctx, indexDir, "pulumi", "stack", "ls", "--json", "--non-interactive")
	if err != nil {
		return err
	}
	if err := requireDiscoveryStack(raw, index); err != nil {
		return err
	}
	indexPlan, err := inspectStackTeardown(ctx, indexDir, index.PulumiProject, index.Stack)
	if err != nil {
		return err
	}
	indexCtx, err := indexPlan.withDNSCredentials(ctx, "Shared discovery index")
	if err != nil {
		return err
	}
	ui.note("Environments: " + strings.Join(environments, ", "))
	ui.note("Shared discovery index: " + index.PulumiProject + "/" + index.Stack)
	ui.note("Index state: " + indexBackend)
	if ui.browser != nil {
		targets := make([]string, 0, len(environments)+1)
		for _, environment := range environments {
			targets = append(targets, environment+" · "+cli.spec.stackName(name, environment))
		}
		targets = append(targets, "Shared index · "+index.PulumiProject+"/"+index.Stack)
		if err := ui.browser.ConfirmTeardown(ctx, wizardweb.TeardownTarget{
			Scope: "project", Title: "Tear down all environments and index", Name: name,
			Targets: targets,
			Effects: []string{
				fmt.Sprintf("Composer will clear Pulumi protection and remove resources managed by the listed stacks in AWS account %s, region %s.", indexAccess.Account, indexAccess.Region),
				"Composer will retire each environment from discovery and remove the shared index after every environment succeeds.",
				"If an environment cannot be removed, teardown stops before removing the index.",
			},
			Intent: "I want to tear down all environments and the index", Final: "Tear down all environments and index", Type: name,
		}); err != nil {
			return err
		}
		ctx = context.WithValue(ctx, teardownBatchKey{}, batch)
	} else if err := ui.deliberate("Type the deployment name to approve all environments and index teardown", name); err != nil {
		return err
	} else if cli.spec.DeploymentRegistry {
		ctx = context.WithValue(ctx, teardownBatchKey{}, batch)
	}
	report := wizardweb.DeletionReport{ID: uint64(time.Now().UnixMilli())}
	for _, env := range environments {
		report.Targets = append(report.Targets, wizardweb.DeletionTarget{Stack: cli.spec.stackName(name, env), Status: "Pending"})
	}
	report.Targets = append(report.Targets, wizardweb.DeletionTarget{Stack: index.Stack, Status: "Pending"})
	current := 0
	update := func(status string) {
		report.Targets[current].Status = status
		if status == "Removing stack" {
			report.Targets[current].AdvanceStep("Removing retained Pulumi stack")
		}
		if status == "Stack removed" {
			report.Targets[current].AdvanceStep("")
		}
		if status == "Resources removed" {
			report.Targets[current].Progress = 1
			report.Targets[current].AdvanceStep("")
		}
		if ui.browser != nil {
			ui.browser.SetDeletionReport(report)
		}
	}
	defer func() {
		if ui.browser == nil {
			return
		}
		report.Finished = true
		if result != nil {
			report.Error = result.Error()
			if report.Targets[current].Status != "Resources removed" && report.Targets[current].Status != "Stack removed" {
				report.Targets[current].Status = "Stopped"
			}
		}
		ui.browser.SetDeletionReport(report)
	}()
	if ui.browser != nil {
		publish := func(fraction float64, step string) {
			report.Targets[current].Progress = fraction
			report.Targets[current].AdvanceStep(step)
			ui.browser.SetDeletionReport(report)
		}
		ctx = context.WithValue(ctx, teardownProgressKey{}, publish)
		indexCtx = context.WithValue(indexCtx, teardownProgressKey{}, publish)
	}
	update("Removing resources")
	for _, environment := range environments {
		ui.note("Removing environment " + environment)
		// The destroy action verifies each target again before retiring discovery.
		if err := cli.runWizard(ctx, []string{"--action", "destroy", "--project", name, "--environment", environment, "--terminal"}, false); err != nil {
			return fmt.Errorf("environment %s: %w", environment, err)
		}
		update("Resources removed")
		current++
		update("Removing resources")
	}
	stack := index.Stack
	if ui.browser == nil {
		if err := ui.deliberate("Type the shared discovery stack name to destroy its index", stack); err != nil {
			return err
		}
	}
	// A nested destroy may have switched Pulumi to another backend.
	if err := command(ctx, indexDir, "pulumi", "login", indexBackend, "--non-interactive"); err != nil {
		return err
	}
	teardownProgress(indexCtx, 0.15, "Checking shared index stack")
	raw, err = outputIn(ctx, indexDir, "pulumi", "stack", "ls", "--json", "--non-interactive")
	if err != nil {
		return err
	}
	if err := requireDiscoveryStack(raw, index); err != nil {
		return err
	}
	teardownProgress(indexCtx, 0.3, "Inspecting shared index resources")
	indexPlan, err = inspectStackTeardown(indexCtx, indexDir, index.PulumiProject, stack)
	if err != nil {
		return err
	}
	teardownProgress(indexCtx, 0.5, "Preparing resources for teardown")
	ui.phase("apply", "Remove shared discovery index")
	private := filepath.Join(central, "shared")
	indexAccess.Environment, indexAccess.Backend = "shared-index", indexBackend
	if err := cli.indexReportCLI().destroyWithReport(indexCtx, root, indexDir, stack, private, private, indexAccess, indexPlan, func(args ...string) error {
		return command(indexCtx, indexDir, append([]string{"pulumi"}, args...)...)
	}); err != nil {
		return err
	}
	update("Resources removed")
	if shared.Version != 0 {
		shared.URL, shared.ExecutionARN, shared.AppliedAt = "", "", time.Time{}
		shared.Status, shared.LastError = "removed", ""
		if ui.browser != nil {
			defer cli.configureBrowserIndex(ui.browser, root, name, true)
		}
		if err := saveDeploymentJSON(filepath.Join(central, "shared", "index.json"), shared); err != nil {
			return err
		}
	}
	if ui.browser == nil {
		return nil
	}
	confirm, err := ui.browser.Ask(ctx, wizardweb.Prompt{Kind: "finish-deletion", Label: name})
	if err != nil {
		return err
	}
	if confirm == "keep" {
		return nil
	}
	if confirm != "remove "+name {
		return errors.New("complete teardown was not confirmed")
	}
	for i, target := range report.Targets {
		current = i
		dir, settings, records := indexDir, indexAccess, private
		if i < len(environments) {
			env := environments[i]
			dir, settings, records = filepath.Join(root, cli.spec.PulumiDir), batch.targets[env], filepath.Join(central, "environments", env)
		}
		update("Removing stack")
		err := func() error {
			restore, err := connectionEnv(settings.Profile, settings.Region, false)
			if err != nil {
				return err
			}
			defer restore()
			scoped := withPulumiTarget(ctx, settings.Backend, "")
			ui.note("Removing retained Pulumi stack " + target.Stack)
			if err := command(scoped, dir, "pulumi", "stack", "rm", target.Stack, "--yes", "--non-interactive"); err != nil {
				return fmt.Errorf("remove stack %s: %w", target.Stack, err)
			}
			update("Stack removed")
			for _, file := range []string{"stack.json", "Pulumi.yaml"} {
				if err := os.Remove(filepath.Join(records, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}

	return nil
}

var errDiscoveryStackMissing = errors.New("shared discovery stack is missing from the selected S3 backend")

func requireDiscoveryStack(raw []byte, index discoveryStackSpec) error {
	var stacks []struct{ Name string }
	if json.Unmarshal(raw, &stacks) != nil {
		return errors.New("invalid shared discovery stack listing")
	}
	for _, stack := range stacks {
		if stack.Name == index.Stack ||
			strings.HasSuffix(stack.Name, "/"+index.PulumiProject+"/"+index.Stack) {
			return nil
		}
	}
	return errDiscoveryStackMissing
}
