package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type sharedIndexRecord struct {
	Version                           int
	Deployment, PulumiProject, Stack  string
	Backend, Account, Region, Profile string
	URL, ExecutionARN                 string
	AppliedAt                         time.Time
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

func (cli deployCLI) configureSharedIndex(ctx context.Context, root, deployment, backend, profile, region, account, passphrase string, deploy bool) error {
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
	if err := privateDirectory(private); err != nil {
		return err
	}
	record, err := cli.savedSharedIndex(central, deployment)
	if errors.Is(err, os.ErrNotExist) {
		record = sharedIndexRecord{Version: 1, Deployment: deployment, PulumiProject: spec.PulumiProject, Stack: spec.Stack}
		if !deploy {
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
	credentials, err := readCredentials(credentialPath, passphrase)
	if err != nil {
		return err
	}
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
	if deploy {
		archive, err := cli.build(ctx, root, false)
		if err != nil {
			return err
		}
		unlock, err := operationLock(filepath.Join(filepath.Dir(archive), "build.lock"))
		if err != nil {
			return err
		}
		defer unlock()
		for _, item := range [][2]string{{"aws:region", record.Region}, {"deploymentRegion", record.Region}, {"archive", archive}, {"deploymentName", deployment}} {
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
		if err := run("preview", "--stack", record.Stack, "--save-plan", file.Name(), "--non-interactive"); err != nil {
			return err
		}
		plan, err := os.ReadFile(file.Name())
		if err != nil {
			return err
		}
		if err := ui.deliberate("Type the shared stack name to apply its saved preview", record.Stack); err != nil {
			return err
		}
		current, err := os.ReadFile(file.Name())
		if err != nil || string(plan) != string(current) {
			return errors.New("shared index preview changed after review")
		}
		if err := run("up", "--stack", record.Stack, "--plan", file.Name(), "--yes", "--non-interactive"); err != nil {
			return err
		}
	}
	raw, err := outputIn(ctx, dir, "pulumi", "stack", "output", "--stack", record.Stack, "--json", "--non-interactive")
	if err != nil {
		return err
	}
	var outputs struct{ DiscoveryURL, DiscoveryRegion, DiscoveryExecutionARN string }
	if err := json.Unmarshal(raw, &outputs); err != nil || outputs.DiscoveryRegion != record.Region ||
		!strings.HasPrefix(outputs.DiscoveryExecutionARN, "arn:") || !strings.Contains(outputs.DiscoveryExecutionARN, ":execute-api:"+record.Region+":"+record.Account+":") {
		return errors.New("shared stack outputs do not match the selected AWS account and region")
	}
	if err := (discoveryTarget{URL: outputs.DiscoveryURL, Region: outputs.DiscoveryRegion}).validate(); err != nil {
		return err
	}
	record.URL, record.ExecutionARN, record.AppliedAt = outputs.DiscoveryURL, outputs.DiscoveryExecutionARN, time.Now().UTC()
	if err := saveDeploymentJSON(path, record); err != nil {
		return err
	}
	return saveDeploymentJSON(filepath.Join(private, "outputs.json"), outputs)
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
