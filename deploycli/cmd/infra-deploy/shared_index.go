package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

type sharedIndexRecord struct {
	Version                           int
	Deployment, PulumiProject, Stack  string
	Backend, Account, Region, Profile string
	URL, ExecutionARN                 string
	AppliedAt                         time.Time
	Status, LastError                 string
	CheckedAt, LastAttemptAt          time.Time
}

func (m manifest) sharedIndexSpec(deployment string) discoveryStackSpec {
	spec := *m.DiscoveryStack
	if m.DeploymentRegistry {
		spec.Stack += "-" + deploymentSlug(deployment)
	}
	return spec
}

func (cli deployCLI) savedSharedIndex(central, deployment string) (sharedIndexRecord, error) {
	var record sharedIndexRecord
	if err := readDeploymentJSON(filepath.Join(central, "shared", "index.json"), &record); err != nil {
		return record, err
	}
	spec := cli.spec.sharedIndexSpec(deployment)
	if record.Version != 1 || record.Deployment != deployment || record.PulumiProject != spec.PulumiProject ||
		(record.Stack != spec.Stack && record.Stack != cli.spec.DiscoveryStack.Stack) ||
		!validBackend(record.Backend) || !pattern(`^\d{12}$`, record.Account) || !validRegion(record.Region) || record.Profile == "" {
		return record, errors.New("invalid saved shared index")
	}
	if record.URL != "" {
		if err := (discoveryTarget{URL: record.URL, Region: record.Region}).validate(); err != nil {
			return record, err
		}
	}
	return record, nil
}

func saveInitialPulumiConfig(program, private, stack string) error {
	target := filepath.Join(private, "Pulumi.yaml")
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	initial := filepath.Join(program, "Pulumi."+stack+".yaml")
	raw, err := os.ReadFile(initial)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := atomicWrite(target, raw); err != nil {
		return err
	}
	return os.Remove(initial)
}

func (cli deployCLI) configureSharedIndex(ctx context.Context, root, deployment, backend, profile, region, account, passphrase string, action string) (runErr error) {
	deploy := action == "deploy-index" || action == "preview-index"
	_, _, central, err := cli.deploymentPaths(ctx, root, deployment, false)
	if err != nil {
		return err
	}
	unlock, err := operationLock(filepath.Join(central, "workspace.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	ui := wizard(ctx)
	spec := cli.spec.sharedIndexSpec(deployment)
	private := filepath.Join(central, "shared")
	sharedCredentials := cli.sharedDomainCredentials(central)
	if err := privateDirectory(private); err != nil {
		return err
	}
	record, err := cli.savedSharedIndex(central, deployment)
	if action == wizardweb.IndexDriftAction {
		if err != nil {
			return fmt.Errorf("read saved shared index: %w", err)
		}
		vaultPath := filepath.Join(private, "vault.bin")
		if _, err := os.Stat(vaultPath); err != nil {
			return fmt.Errorf("read existing index vault: %w", err)
		}
		pass, err := vault(ctx, vaultPath, passphrase)
		if err != nil {
			return err
		}
		restore, err := setRunEnv("PULUMI_CONFIG_PASSPHRASE", pass)
		if err != nil {
			return err
		}
		defer restore()
		var credentials providerCredentials
		if sharedCredentials {
			credentials, err = readDeploymentCredentials(central, private, passphrase)
		} else {
			credentials, err = readCredentials(filepath.Join(private, "credentials.bin"), passphrase)
		}
		if err != nil {
			return err
		}
		ctx = context.WithValue(ctx, credentialsKey{}, mergeCredentials(credentialsFrom(ctx), credentials))
		target := Settings{Environment: "shared-index", Profile: record.Profile, Account: record.Account, Region: record.Region, Backend: record.Backend}
		return cli.indexReportCLI().checkStackDrift(ctx, root, private, deployment, target, record.Stack, true, false, 2)
	}
	recordOwned := err == nil
	previousStatus := record.Status
	record.LastAttemptAt = time.Now().UTC()
	if errors.Is(err, os.ErrNotExist) && !deploy && action != "register-index" {
		return errors.New("deploy or register the shared index first")
	}
	if errors.Is(err, os.ErrNotExist) {
		record = sharedIndexRecord{Version: 1, Deployment: deployment, PulumiProject: spec.PulumiProject, Stack: spec.Stack, LastAttemptAt: time.Now().UTC()}
		if action == "register-index" {
			record.Stack, err = ui.input("Existing shared stack name", cli.spec.DiscoveryStack.Stack, cli.spec.DiscoveryStack.Stack)
			if err != nil {
				return err
			}
			if record.Stack != spec.Stack && record.Stack != cli.spec.DiscoveryStack.Stack {
				return errors.New("expected this deployment’s shared stack or the manifest’s original shared stack")
			}
		}
	} else if err != nil {
		return err
	}

	var attempt *featureReport
	var reportErr error
	defer func() {
		if runErr != nil {
			record.recordFailure(runErr)
			runErr = errors.Join(runErr, saveDeploymentJSON(filepath.Join(private, "settings.json"), record))
			if recordOwned && validBackend(record.Backend) && record.Account != "" {
				runErr = errors.Join(runErr, saveDeploymentJSON(filepath.Join(private, "index.json"), record))
			}
		}
		if ui.browser != nil {
			cli.configureBrowserIndex(ui.browser, root, deployment, true)
		}
		if attempt != nil {
			runErr = errors.Join(runErr, reportErr)
			attempt.publish(ctx)
		}
	}()
	if deploy || action == "register-index" {
		if err := cli.collectIndexSettings(ctx, root, private, passphrase, &record, backend, profile, region, account, deploy); err != nil {
			return err
		}
	}
	bind := func(value *string, supplied, label, fallback string) error {
		if *value != "" {
			if supplied != "" && supplied != *value {
				return fmt.Errorf("%s differs from saved shared index", label)
			}
			return nil
		}
		if supplied != "" {
			*value = supplied
			return nil
		}
		var err error
		*value, err = ui.input(label, fallback, fallback)
		return err
	}
	if err := bind(&record.Profile, profile, "Shared index AWS profile", os.Getenv("AWS_PROFILE")); err != nil {
		return err
	}
	if err := bind(&record.Region, region, "Shared index AWS region", "us-east-2"); err != nil {
		return err
	}
	defaultBackend := ""
	if deploy {
		defaultBackend = "new"
	}
	if err := bind(&record.Backend, backend, "Shared index S3 backend (s3://bucket/prefix or new)", defaultBackend); err != nil {
		return err
	}
	bootstrap := deploy && record.Backend == "new"
	if (!validBackend(record.Backend) && !bootstrap) || record.Profile == "" || !validRegion(record.Region) {
		return errors.New("shared index requires an AWS profile, valid region and S3 backend")
	}
	if record.Account != "" && account != "" && account != record.Account {
		return errors.New("AWS account differs from saved shared index")
	}
	if record.Account == "" {
		record.Account = account
	}
	who, _, err := checkConnection(ctx, root, Settings{Profile: record.Profile, Region: record.Region, Account: record.Account, Backend: record.Backend}, false, 2, !bootstrap)
	if err != nil {
		return err
	}
	record.Account = who.Account
	restore, err := connectionEnv(record.Profile, record.Region, false)
	if err != nil {
		return err
	}
	defer restore()
	if bootstrap {
		bucket, err := bootstrapBucket(ctx, private, record.Account, record.Region, cli.spec.BucketPrefix)
		if err != nil {
			return err
		}
		record.Backend = "s3://" + bucket + "/infra-composer/" + deployment
		if err := verifyStateBucket(ctx, root, record.Backend, record.Account, record.Region); err != nil {
			return err
		}
	}
	if deploy {
		var receipt bucketReceipt
		path := filepath.Join(private, "state-bucket.json")
		err := readDeploymentJSON(path, &receipt)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		bucket, _, _ := strings.Cut(strings.TrimPrefix(record.Backend, "s3://"), "/")
		if receipt.Created && receipt.Name == bucket && receipt.Account == record.Account && receipt.Region == record.Region {
			if err := tagManagedStateBucket(ctx, bucket, record.Account, deployment, "shared", cli.owner()); err != nil {
				return err
			}
		}
	}
	record.LastAttemptAt = time.Now().UTC()
	if deploy {
		record.Status = "deploying"
	} else {
		record.Status = "checking"
	}
	record.LastError = ""
	if err := saveDeploymentJSON(filepath.Join(private, "settings.json"), record); err != nil {
		return err
	}
	if ui.browser != nil {
		cli.configureBrowserIndex(ui.browser, root, deployment, true)
	}
	vaultPath := filepath.Join(private, "vault.bin")
	pulumiPass, err := vault(ctx, vaultPath, passphrase)
	if err != nil {
		return err
	}
	reset, err := setRunEnv("PULUMI_CONFIG_PASSPHRASE", pulumiPass)
	if err != nil {
		return err
	}
	defer reset()
	credentialPath := filepath.Join(private, "credentials.bin")
	if sharedCredentials {
		credentialPath = filepath.Join(central, "credentials.bin")
	}
	var credentials providerCredentials
	if sharedCredentials {
		credentials, err = readDeploymentCredentials(central, private, passphrase)
	} else {
		credentials, err = readCredentials(credentialPath, passphrase)
	}
	if err != nil {
		return err
	}
	credentials = mergeCredentials(credentialsFrom(ctx), credentials)
	if token := os.Getenv("CLOUDFLARE_API_TOKEN"); token != "" && token != credentials.Cloudflare {
		credentials.Cloudflare = token
		if err := saveCredentials(credentialPath, passphrase, credentials); err != nil {
			return err
		}
	}
	ctx = context.WithValue(ctx, credentialsKey{}, credentials)
	dir := filepath.Join(root, spec.PulumiDir)
	ctx = withPulumiTarget(ctx, record.Backend, filepath.Join(private, "Pulumi.yaml"))
	run := func(args ...string) error { return command(ctx, dir, append([]string{"pulumi"}, args...)...) }
	list := func() ([]byte, error) {
		return outputIn(ctx, dir, "pulumi", "stack", "ls", "--json", "--non-interactive")
	}
	// Serialize claims of an existing stack across separately named deployments.
	registry := filepath.Join(filepath.Dir(central), "_deployments")
	claim := deploymentSlug(record.Account + "-" + strings.TrimRight(record.Backend, "/") + "-" + record.PulumiProject + "-" + record.Stack)
	releaseClaim, err := operationLock(filepath.Join(registry, "shared-index-"+claim+".lock"))
	if err != nil {
		return err
	}
	defer releaseClaim()
	if err := validateSharedIndexClaim(registry, record); err != nil {
		return err
	}
	recordOwned = true
	if err := saveDeploymentJSON(filepath.Join(private, "index.json"), record); err != nil {
		return err
	}
	if err := run("login", record.Backend, "--non-interactive"); err != nil {
		return err
	}
	path := filepath.Join(private, "index.json")
	if deploy {
		// Persist the target before creating a stack so the same operation can resume.
		if err := saveDeploymentJSON(path, record); err != nil {
			return err
		}
	}
	if !deploy {
		spec.Stack = record.Stack
		raw, err := list()
		if err != nil {
			return err
		}
		if err := requireDiscoveryStack(raw, spec); err != nil {
			return err
		}
		if _, err := inspectStackTeardown(ctx, dir, spec.PulumiProject, spec.Stack); err != nil {
			return err
		}
	} else if err := (deployCLI{spec: manifest{PulumiProject: spec.PulumiProject}}).ensureStack(ctx, dir, record.Stack, filepath.Join(private, "stack.json"),
		stackRecord{Account: record.Account, Region: record.Region, Backend: record.Backend}, true, run, list); err != nil {
		return err
	}
	reportCLI := cli.indexReportCLI()
	operation := "report"
	if action == "deploy-index" {
		operation = "deploy"
	}
	if action == "preview-index" {
		operation = "preview"
	}
	if action == "report-index" {
		ui.phase("prepare", "Generate shared index artifact report")
	}
	if action == "destroy-index" {
		if err := cli.requireEmptyEnvironments(ctx, root, central, deployment, passphrase); err != nil {
			return err
		}
		if err := run("login", record.Backend, "--non-interactive"); err != nil {
			return err
		}
		plan, err := inspectStackTeardown(ctx, dir, spec.PulumiProject, record.Stack)
		if err != nil {
			return err
		}
		ctx, err = plan.withDNSCredentials(ctx, "Shared index")
		if err != nil {
			return err
		}
		if ui.browser != nil {
			if err := ui.browser.ConfirmTeardown(ctx, wizardweb.TeardownTarget{Scope: "index", Title: "Remove shared index", Name: deployment, Targets: []string{record.Stack}, Effects: []string{"Remove the shared index resources from AWS."}, Intent: "I want to remove the shared index", Final: "Remove shared index", Type: record.Stack}); err != nil {
				return err
			}
		} else if err := ui.deliberate("Type the shared stack name to remove its index", record.Stack); err != nil {
			return err
		}
		ui.phase("apply", "Remove shared index")
		attempt.applied = true
		if err := reportCLI.destroyWithReport(ctx, root, dir, record.Stack, private, private, Settings{Environment: "shared-index", Account: record.Account, Region: record.Region, Backend: record.Backend}, plan, run); err != nil {
			return err
		}
		record.URL, record.ExecutionARN, record.AppliedAt = "", "", time.Time{}
		record.Status = "removed"
		return saveDeploymentJSON(path, record)
	}
	attempt = reportCLI.newFeatureReport(ctx, root, dir, record.Stack, private, private, Settings{Environment: "shared-index", Account: record.Account, Region: record.Region, Backend: record.Backend}, deployment, operation)
	// Finish while the stack lock, AWS profile/region and Pulumi passphrase
	// still belong to this attempt. Earlier defers restore the caller's settings.
	defer func() { reportErr = attempt.finish(ctx, runErr, attempt.applyCompleted) }()
	attempt.publish(ctx)
	if deploy || action == "register-index" {
		if err := saveInitialPulumiConfig(dir, private, record.Stack); err != nil {
			return err
		}
		if err := restoreStackConfig(func() ([]byte, error) {
			cmd := toolCommand(ctx, "pulumi", "config", "refresh", "--force", "--stack", record.Stack, "--non-interactive")
			cmd.Dir = dir
			return cmd.CombinedOutput()
		}); err != nil {
			return err
		}
	}
	if !deploy {
		if action == "report-index" {
			record.Status = previousStatus
			return saveDeploymentJSON(path, record)
		}
		ui.phase("apply", "Verify shared index")
		return completeSharedIndex(ctx, dir, private, &record, probeIndex)
	}

	if deploy {
		ui.phase("prepare", "Build shared index artifacts")
		archives, unlock, err := cli.buildIndex(ctx, root)
		if err != nil {
			return err
		}
		defer unlock()
		configuration := append(archives, [2]string{"aws:region", record.Region}, [2]string{"deploymentRegion", record.Region}, [2]string{"deploymentName", deployment})
		domainConfig, err := cli.domainConfig(ctx, deployment, "")
		if err != nil {
			return err
		}
		configuration = append(configuration, domainConfig...)
		if err := cli.setOwnershipTags(ctx, "shared", cli.spec.DiscoveryStack.standardBuilds != nil, run, record.Stack); err != nil {
			return err
		}
		for _, item := range configuration {
			if err := run("config", "set", "--stack", record.Stack, "--non-interactive", "--", item[0], item[1]); err != nil {
				return err
			}
		}
		file, err := os.CreateTemp(private, "index-plan-*.json")
		if err != nil {
			return err
		}
		file.Close()
		defer os.Remove(file.Name())
		events, err := os.CreateTemp(private, "index-preview-*.json")
		if err != nil {
			return err
		}
		events.Close()
		attempt.previewLog = events.Name()
		ui.phase("preview", "Preview shared index")
		if err := run("preview", "--stack", record.Stack, "--save-plan", file.Name(), "--event-log", attempt.previewLog, "--non-interactive"); err != nil {
			attempt.diagnostic(ctx, "preview_failed", "Preview shared index with Pulumi", err)
			return err
		}
		plan, err := os.ReadFile(file.Name())
		if err != nil {
			return err
		}
		if err := attempt.preview(ctx, plan); err != nil {
			return err
		}
		if action == "preview-index" {
			record.Status = "setup"
			if record.URL != "" && !record.AppliedAt.IsZero() {
				record.Status = previousStatus
				if record.Status == "" {
					record.Status = "ready"
				}
			}
			return saveDeploymentJSON(path, record)
		}
		destructive, err := destructivePlan(plan)
		if err != nil {
			return err
		}
		if destructive {
			err = ui.deliberate("Type the shared stack name to approve deletion or replacement", record.Stack)
		} else {
			var approved bool
			approved, err = ui.choose("Apply the shared index saved preview? [Y/n]", "Apply saved plan", true, defaultCountdownSeconds, "Stack "+record.Stack, "Region "+record.Region)
			if err == nil && !approved {
				err = ui.declined("deployment cancelled")
			}
		}
		if err != nil {
			return err
		}
		current, err := os.ReadFile(file.Name())
		if err != nil || string(plan) != string(current) {
			return errors.New("shared index preview changed after review")
		}
		ui.phase("apply", "Deploy shared index")
		attempt.applied = true
		if err := run("up", "--stack", record.Stack, "--plan", file.Name(), "--yes", "--non-interactive"); err != nil {
			return err
		}
		attempt.applyCompleted = true
		record.AppliedAt = time.Now().UTC()
		record.Status = "checking"
		if err := saveDeploymentJSON(path, record); err != nil {
			return err
		}
	}
	ui.phase("apply", "Verify shared index")
	return completeSharedIndex(ctx, dir, private, &record, func(ctx context.Context, endpoint string) error {
		err := awaitIndex(ctx, endpoint)
		if err != nil && attempt.applyCompleted {
			attempt.pendingCheck = &historyURLCheck{URL: endpoint, Directory: true}
			return attempt.pendingCheck.unverified(err)
		}
		return err
	})
}

func validateSharedIndexClaim(registry string, record sharedIndexRecord) error {
	entries, err := os.ReadDir(registry)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		if !validDeploymentName(name) || name == record.Deployment {
			continue
		}
		var other sharedIndexRecord
		err := readDeploymentJSON(filepath.Join(filepath.Dir(registry), name, "shared", "index.json"), &other)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if other.Account == record.Account && strings.TrimRight(other.Backend, "/") == strings.TrimRight(record.Backend, "/") &&
			other.PulumiProject == record.PulumiProject && other.Stack == record.Stack {
			return fmt.Errorf("shared index already belongs to deployment %s", name)
		}
	}
	return nil
}
