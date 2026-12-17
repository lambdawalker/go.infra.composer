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

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

type indexOutputs struct{ DiscoveryURL, DiscoveryRegion, DiscoveryExecutionARN string }

func readIndexOutputs(ctx context.Context, dir string, record sharedIndexRecord) (indexOutputs, error) {
	var outputs indexOutputs
	raw, err := outputIn(ctx, dir, "pulumi", "stack", "output", "--stack", record.Stack, "--json", "--non-interactive")
	if err != nil {
		return outputs, err
	}
	if json.Unmarshal(raw, &outputs) != nil || outputs.DiscoveryRegion != record.Region ||
		!strings.HasPrefix(outputs.DiscoveryExecutionARN, "arn:") || !strings.Contains(outputs.DiscoveryExecutionARN, ":execute-api:"+record.Region+":"+record.Account+":") {
		return outputs, errors.New("shared stack outputs do not match the selected AWS account and region")
	}
	return outputs, (discoveryTarget{URL: outputs.DiscoveryURL, Region: outputs.DiscoveryRegion}).validate()
}

func verifySharedIndex(ctx context.Context, dir string, record sharedIndexRecord) error {
	if _, err := inspectStackTeardown(ctx, dir, record.PulumiProject, record.Stack); err != nil {
		return err
	}
	outputs, err := readIndexOutputs(ctx, dir, record)
	if err != nil {
		return err
	}
	if outputs.DiscoveryURL != record.URL || outputs.DiscoveryExecutionARN != record.ExecutionARN {
		return errors.New("shared index outputs changed; open Shared index and check its status")
	}
	return probeIndex(ctx, record.URL)
}

func (r *sharedIndexRecord) recordFailure(err error) {
	r.Status, r.LastError = "failed", indexFailureMessage(err)
	if check := wizardweb.PendingVerification(err); check != nil && !r.AppliedAt.IsZero() {
		r.Status = "inconclusive"
		r.LastError = check.Check + ". " + check.Error() + ". Retry with Check index status."
	}
}

func completeSharedIndex(ctx context.Context, dir, private string, record *sharedIndexRecord, probe func(context.Context, string) error) error {
	if _, err := inspectStackTeardown(ctx, dir, record.PulumiProject, record.Stack); err != nil {
		return err
	}
	outputs, err := readIndexOutputs(ctx, dir, *record)
	if err != nil {
		return err
	}
	record.URL, record.ExecutionARN = outputs.DiscoveryURL, outputs.DiscoveryExecutionARN
	if record.AppliedAt.IsZero() {
		record.AppliedAt = time.Now().UTC()
	}
	// Retain the deployed target before checking DNS or application readiness.
	// A failed probe must not hide outputs needed for recovery and teardown.
	record.Status, record.LastError = "checking", ""
	if err := saveDeploymentJSON(filepath.Join(private, "outputs.json"), outputs); err != nil {
		return err
	}
	if err := saveDeploymentJSON(filepath.Join(private, "index.json"), record); err != nil {
		return err
	}
	err = probe(ctx, outputs.DiscoveryURL)
	record.CheckedAt = time.Now().UTC()
	if err != nil {
		record.recordFailure(err)
		return errors.Join(err, saveDeploymentJSON(filepath.Join(private, "index.json"), record))
	}
	record.Status, record.LastError = "ready", ""
	return saveDeploymentJSON(filepath.Join(private, "index.json"), record)
}

func (cli deployCLI) collectIndexSettings(ctx context.Context, root, private, passphrase string, record *sharedIndexRecord, backend, profile, region, account string, deploy bool) error {
	supplied := []struct {
		target *string
		value  string
	}{{&record.Backend, backend}, {&record.Profile, profile}, {&record.Region, region}, {&record.Account, account}}
	for _, item := range supplied {
		if *item.target == "" {
			*item.target = item.value
		}
	}
	ui := wizard(ctx)
	if ui.browser == nil {
		return nil
	}
	if record.Backend != "" && record.Profile != "" && record.Region != "" && record.Account != "" {
		return nil
	}
	var draft sharedIndexRecord
	if readDeploymentJSON(filepath.Join(private, "settings.json"), &draft) == nil && draft.Deployment == record.Deployment {
		for _, item := range []struct {
			target *string
			value  string
		}{{&record.Profile, draft.Profile}, {&record.Region, draft.Region}, {&record.Backend, draft.Backend}, {&record.Account, draft.Account}} {
			if *item.target == "" {
				*item.target = item.value
			}
		}
	}
	if record.Region == "" {
		record.Region = "us-east-2"
	}
	if record.Profile == "" {
		record.Profile = os.Getenv("AWS_PROFILE")
	}
	if record.Backend == "" && deploy {
		record.Backend = "new"
	}
	credentialPath := filepath.Join(private, "credentials.bin")
	sharedCredentials := cli.sharedDomainCredentials(filepath.Dir(private))
	if sharedCredentials {
		credentialPath = filepath.Join(filepath.Dir(private), "credentials.bin")
	}
	var storedCredentials providerCredentials
	var err error
	if sharedCredentials {
		storedCredentials, err = readDeploymentCredentials(filepath.Dir(private), private, passphrase)
	} else {
		storedCredentials, err = readCredentials(credentialPath, passphrase)
	}
	if err != nil {
		return err
	}
	credentials := mergeCredentials(credentialsFrom(ctx), storedCredentials)
	for {
		profiles, _ := listAWSProfiles(ctx)
		fields := []wizardweb.Field{
			{Name: "profile", Group: "AWS SSO", Label: "AWS SSO profile", Value: record.Profile, Options: profiles},
			{Name: "region", Group: "AWS SSO", Label: "AWS region", Value: record.Region},
			{Name: "account", Group: "AWS SSO", Label: "AWS account", Value: record.Account, Help: "Leave blank to use the signed-in account."},
			{Name: "backend", Group: "Pulumi", Label: "S3 state URL", Value: record.Backend, Help: "Enter s3://bucket/prefix. Use new to create the state bucket."},
			{Name: "pulumi-project", Group: "Pulumi", Label: "Pulumi project", Value: record.PulumiProject, ReadOnly: true},
			{Name: "stack", Group: "Pulumi", Label: "Pulumi stack", Value: record.Stack, ReadOnly: true},
		}
		fields = append(fields, cli.domainFields(root, record.Deployment, "", false)...)
		fields = append(fields, credentials.fields()...)
		fields = append(fields, pulumiPassphraseField(private))
		values, _, err := ui.browser.AskForm(ctx, wizardweb.Prompt{Label: "Shared index settings", Fields: fields})
		if err != nil {
			return err
		}
		credentials.takeFormValues(values)
		ui.browser.Protect(credentials.Cloudflare, credentials.GitHub)
		record.Profile, record.Region, record.Account, record.Backend = strings.TrimSpace(values["profile"]), strings.TrimSpace(values["region"]), strings.TrimSpace(values["account"]), strings.TrimSpace(values["backend"])
		if record.Profile == "" || !validRegion(record.Region) || (record.Account != "" && !pattern(`^\d{12}$`, record.Account)) || (!validBackend(record.Backend) && !(deploy && record.Backend == "new")) {
			ui.note("Enter a valid AWS profile, region, account, and S3 state URL.")
			continue
		}
		if err := saveCredentials(credentialPath, passphrase, credentials); err != nil {
			return err
		}
		if sharedCredentials {
			ui.browser.SetCommonPasswordSaved(credentials.savedFields())
		} else {
			ui.browser.SetPasswordSaved(credentials.savedFields())
		}
		return saveDeploymentJSON(filepath.Join(private, "settings.json"), record)
	}
}

// Inspect every known environment, including a failed first deployment, before removing the index.
func (cli deployCLI) requireEmptyEnvironments(ctx context.Context, root, central, deployment, passphrase string) error {
	entries, err := os.ReadDir(filepath.Join(central, "environments"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if !cli.spec.validEnvironment(entry.Name()) {
			return errors.New("invalid saved environment")
		}
		private := filepath.Join(central, "environments", entry.Name())
		var target Settings
		err := readDeploymentJSON(filepath.Join(private, "settings.json"), &target)
		if errors.Is(err, os.ErrNotExist) {
			if _, stackErr := os.Stat(filepath.Join(private, "stack.json")); errors.Is(stackErr, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("saved target for %q is incomplete; restore its settings before removing the shared index", entry.Name())
		}
		if err != nil {
			return err
		}
		if err := cli.checkEmptyEnvironment(ctx, root, private, deployment, entry.Name(), target, passphrase); err != nil {
			return err
		}
	}
	return nil
}

func (cli deployCLI) checkEmptyEnvironment(ctx context.Context, root, private, deployment, name string, target Settings, passphrase string) error {
	if target.Version != 1 || target.Environment != name || target.Profile == "" || !validBackend(target.Backend) || !validRegion(target.Region) || !pattern(`^\d{12}$`, target.Account) {
		return errors.New("invalid saved environment target")
	}
	restore, err := connectionEnv(target.Profile, target.Region, false)
	if err != nil {
		return err
	}
	defer restore()
	ctx = withPulumiTarget(ctx, target.Backend, filepath.Join(private, "Pulumi.yaml"))
	dir := filepath.Join(root, cli.spec.PulumiDir)
	if err := command(ctx, dir, "pulumi", "login", target.Backend, "--non-interactive"); err != nil {
		return err
	}
	listed, err := outputIn(ctx, dir, "pulumi", "stack", "ls", "--json", "--non-interactive")
	if err != nil {
		return err
	}
	err = requireDiscoveryStack(listed, discoveryStackSpec{PulumiProject: cli.spec.PulumiProject, Stack: cli.spec.stackName(deployment, name)})
	if errors.Is(err, errDiscoveryStackMissing) {
		return nil
	}
	if err != nil {
		return err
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

	raw, err := outputIn(ctx, dir, "pulumi", "stack", "export", "--stack", cli.spec.stackName(deployment, name), "--non-interactive")
	if err != nil {
		return fmt.Errorf("verify environment %s before removing the shared index: %w", name, err)
	}
	defer clear(raw)
	return requireEmptyEnvironmentState(raw, cli.spec.PulumiProject, cli.spec.stackName(deployment, name), name)
}

func requireEmptyEnvironmentState(raw []byte, project, stack, name string) error {
	if _, err := readStackTeardown(raw, project, stack); err != nil {
		return err
	}
	var state struct {
		Deployment struct {
			Resources []struct {
				Type     string
				External bool
			}
		}
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	for _, r := range state.Deployment.Resources {
		if !r.External && r.Type != "pulumi:pulumi:Stack" && !isProviderType(r.Type) {
			return fmt.Errorf("remove environment %s before removing the shared index", name)
		}
	}
	return nil
}
