package main

import (
	"context"
	"github.com/lambdawalker/go.infra.composer/reporting"
	"github.com/lambdawalker/go.infra.composer/reporting/pulumicli"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeploymentDomainValidationAndDistinctHostnames(t *testing.T) {
	for _, bad := range []deploymentDomain{
		{Version: 1, Provider: "unknown", Domain: "example.com", ZoneID: ""}, {Version: 1, Provider: "cloudflare", Domain: "https://example.com", ZoneID: ""},
		{Version: 1, Provider: "route53", Domain: "*.example.com", ZoneID: ""}, {Version: 1, Provider: "route53", Domain: "localhost", ZoneID: ""},
		{Version: 1, Provider: "route53", Domain: "example.com", ZoneID: "bad zone"}, {Version: 1, Provider: "cloudflare", Domain: "example.com", ZoneID: "not-a-zone-id"},
	} {
		if bad.validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	domain := deploymentDomain{Version: 1, Provider: "route53", Domain: "myexample.com", ZoneID: "Z123456"}
	if err := domain.validate(); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, deployment := range []string{"test-lion", "test-fox"} {
		for _, env := range []string{"", "dev", "qa", "index"} {
			name := domain.hostname(deployment, env, false)
			if names[name] || !strings.HasSuffix(name, ".myexample.com") || len(strings.Split(name, ".")[0]) > 63 {
				t.Fatal(name)
			}
			names[name] = true
		}
	}
	cli := fixture(t, "email")
	cli.spec.DeploymentDomain = true
	if _, err := cli.domainConfig(t.Context(), "test-lion", "dev"); err == nil {
		t.Fatal("missing domain accepted")
	}
	ctx := context.WithValue(t.Context(), deploymentDomainKey{}, domain)
	config, err := cli.domainConfig(ctx, "test-lion", "dev")
	if err != nil || len(config) != 4 || config[3][1] != domain.hostname("test-lion", "dev", false) {
		t.Fatalf("%v %v", config, err)
	}
}

func TestOptionalDomainSettingsForIndexAndEnvironment(t *testing.T) {
	cli := fixture(t, "email")
	root := t.TempDir()
	standalone := cli.domainFields(root, "site-ibis", "dev", true)
	if len(standalone) != 1 || standalone[0].Kind != "checkbox" || standalone[0].Value != "false" {
		t.Fatalf("missing Domain settings for standalone environment: %+v", standalone)
	}
	cli.spec.DeploymentRegistry = true
	for _, env := range []string{"", "dev"} {
		fields := cli.domainFields(root, "site-ibis", env, true)
		if len(fields) != 1 || fields[0].Kind != "checkbox" || fields[0].Value != "false" ||
			fields[0].Action == nil || fields[0].Action.Value != "configure-domain" {
			t.Fatalf("missing optional Domain settings for %q: %+v", env, fields)
		}
		if cfg, err := cli.domainConfig(t.Context(), "site-ibis", env); err != nil || len(cfg) != 0 {
			t.Fatalf("fresh stack should keep its generated endpoint: %v %v", cfg, err)
		}
	}
	domain := deploymentDomain{Version: 1, Provider: "cloudflare", Domain: "cards.apexfission.com"}
	ctx := context.WithValue(t.Context(), deploymentDomainKey{}, domain)
	for _, env := range []string{"", "dev"} {
		cfg, err := cli.domainConfig(ctx, "site-ibis", env)
		if err != nil || len(cfg) != 4 || cfg[3][1] != domain.hostname("site-ibis", env, false) {
			t.Fatalf("custom domain config for %q: %v %v", env, cfg, err)
		}
	}
	domain.Disabled = true
	ctx = context.WithValue(t.Context(), deploymentDomainKey{}, domain)
	cfg, err := cli.domainConfig(ctx, "site-ibis", "dev")
	if err != nil || len(cfg) != 5 {
		t.Fatalf("disabling must clear prior domain config: %v %v", cfg, err)
	}
	for _, pair := range cfg {
		if pair[1] != "" {
			t.Fatalf("retained old domain configuration: %v", pair)
		}
	}
	dir := t.TempDir()
	if err := saveDeploymentJSON(filepath.Join(dir, "domain.json"), domain); err != nil {
		t.Fatal(err)
	}
	if !cli.sharedDomainCredentials(dir) {
		t.Fatal("disabled stack still needs DNS credentials to remove its records")
	}
	saved, err := readDeploymentDomain(dir)
	if err != nil || saved != domain || customDomainField(saved, false).Value != "false" {
		t.Fatalf("disabled settings did not preserve the previous domain: %+v %v", saved, err)
	}
	if required := customDomainField(saved, true); required.Value != "true" || !required.ReadOnly {
		t.Fatal("manifest-required domain must remain enabled")
	}
}

func TestDeploymentDomainAndSharedSecretsSurviveClone(t *testing.T) {
	home, root, clone := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DeploymentDomain = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "email-discovery", Stack: "shared"}
	const deployment = "go.apexfission.aws.email-verification-lion"
	_, _, central, err := cli.projectPaths(t.Context(), root, deployment, false)
	if err != nil {
		t.Fatal(err)
	}
	domain := deploymentDomain{Version: 1, Provider: "cloudflare", Domain: "example.com", ZoneID: ""}
	if err := saveDeploymentJSON(filepath.Join(central, "domain.json"), domain); err != nil {
		t.Fatal(err)
	}
	shared := providerCredentials{Cloudflare: "private-cf", GitHub: "private-github"}
	if err := saveCredentials(filepath.Join(central, "credentials.bin"), "vault-pass", shared); err != nil {
		t.Fatal(err)
	}
	if err := privateDirectory(filepath.Join(central, "shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(central, "shared", "credentials.bin"), []byte("unreadable retained legacy vault"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := cli.projectPaths(t.Context(), clone, deployment, false); err != nil {
		t.Fatal(err)
	}
	ctx, err := cli.deploymentDomainSession(t.Context(), clone, deployment, "vault-pass", false, false)
	if err != nil || domainFrom(ctx) != domain || credentialsFrom(ctx) != shared {
		t.Fatalf("reopen failed: %v", err)
	}
	fields := cli.startupSettingsFields(clone, deployment, "dev", reporting.Report{}, "repository")
	found := false
	for _, f := range fields {
		if f.Name == "hostname" {
			found = f.Value == domain.hostname(deployment, "dev", false)
		}
	}
	if !found {
		t.Fatal("draft environment lost deployment domain")
	}
	index := cli.indexWorkspace(clone, deployment)
	groups := map[string]string{}
	for _, f := range index.Fields {
		groups[f.Name] = f.Group
	}
	for _, name := range []string{cloudflareField, githubField, "pulumi-passphrase"} {
		if groups[name] != "Credentials and vault" {
			t.Fatalf("missing credential field %s", name)
		}
	}
	if groups["profile"] != "AWS SSO" || groups["index-backend"] != "Pulumi" || groups["base-domain"] != "Domain" {
		t.Fatal(groups)
	}
	if _, err := cli.deploymentDomainSession(t.Context(), clone, deployment, "wrong", false, false); err == nil {
		t.Fatal("wrong vault password accepted")
	}
	for _, name := range []string{"domain.json", "credentials.bin"} {
		data, err := os.ReadFile(filepath.Join(central, name))
		if err != nil || strings.Contains(string(data), "private-") {
			t.Fatal("plain secret or missing file", name, err)
		}
	}
}

func TestDeploymentDomainContractCannotBeOverridden(t *testing.T) {
	for _, key := range []string{"deploymentDNSProvider", "deploymentDomain", "deploymentDNSZoneID", "deploymentHostname"} {
		cli := fixture(t, "email")
		cli.spec.ConfigDefaults = map[string]string{key: "unsafe"}
		if err := cli.spec.validate(); err == nil {
			t.Fatal("reserved default accepted", key)
		}
	}
	cli := fixture(t, "email")
	cli.spec.DeploymentDomain = true
	if err := cli.spec.validate(); err == nil {
		t.Fatal("domain requires named deployment and shared stack")
	}
}

func TestOwnershipTagsSetIndividualKeys(t *testing.T) {
	cli := fixture(t, "email")
	ctx := context.WithValue(t.Context(), deploymentDomainKey{}, deploymentDomain{Domain: "example.com"})
	for _, item := range []struct {
		env, owner string
		index      bool
	}{{"shared", "github.com/lambdawalker/go.infra.composer", true}, {"dev", cli.owner(), false}} {
		got := map[string]string{}
		err := cli.setOwnershipTags(ctx, item.env, item.index, func(args ...string) error {
			if args[2] != "--path" || args[4] != "target" {
				t.Fatal(args)
			}
			got[args[len(args)-2]] = args[len(args)-1]
			return nil
		}, "target")
		if err != nil || got[`aws:defaultTags.tags["ic:domain"]`] != "example.com" || got[`aws:defaultTags.tags["ic:environment"]`] != item.env || got[`aws:defaultTags.tags["ic:owner"]`] != item.owner {
			t.Fatal(got, err)
		}
	}
}

func TestIndexOwnershipEvidence(t *testing.T) {
	state := `{"deployment":{"resources":[{"type":"aws:apigatewayv2/api:Api","urn":"urn:pulumi:s::p::aws:apigatewayv2/api:Api::api","id":"api-1","outputs":{"tagsAll":{"ic:owner":"github.com/lambdawalker/go.infra.composer","ic:environment":"shared","ic:domain":"example.com"}}},{"type":"aws:apigatewayv2/route:Route","urn":"urn:pulumi:s::p::aws:apigatewayv2/route:Route::route","id":"route-1","inputs":{"apiId":"api-1"}}]}}`
	as, err := pulumicli.ReadState(strings.NewReader(state), time.Now())
	if err != nil || len(as) != 2 {
		t.Fatal(as, err)
	}
	report := reporting.Report{Scope: reporting.Scope{Environment: "shared-index"}, Artifacts: as}
	applyDeclaredOwnership(&report, "example.com")
	for _, a := range report.Artifacts {
		if a.OwnershipEnvironment != "shared" || a.OwnershipDomain != "example.com" || a.OwnershipTagsRecorded != (a.Name == "api") {
			t.Fatal(a)
		}
		if a.Name == "route" && a.Parent != "urn:pulumi:s::p::aws:apigatewayv2/api:Api::api" {
			t.Fatal(a)
		}
	}
}

func TestReservedDomainCanBeRepairedBeforePreview(t *testing.T) {
	cli := fixture(t, "email")
	cli.spec.DeploymentDomain = true
	dir := t.TempDir()
	for _, name := range []string{"demo.email-verification.example.com", "Example.ORG.", "example.net", "demo.test", "host.invalid", "demo.example", "demo.localhost"} {
		d := deploymentDomain{Version: 1, Provider: "route53", Domain: name}
		if err := d.checkPublicDomain(); err == nil {
			t.Errorf("allowed %s", name)
		}
	}
	d := deploymentDomain{Version: 1, Provider: "cloudflare", Domain: "demo.email-verification.example.com", ZoneID: ""}
	if err := saveDeploymentJSON(filepath.Join(dir, "domain.json"), d); err != nil {
		t.Fatal(err)
	}
	saved, err := readDeploymentDomain(dir)
	if err != nil || saved != d {
		t.Fatalf("cannot reopen for correction: %v", err)
	}
	ctx := context.WithValue(t.Context(), deploymentDomainKey{}, saved)
	for _, env := range []string{"", "dev"} {
		if _, err := cli.domainConfig(ctx, "ibis", env); err == nil || !strings.Contains(err.Error(), "Configure domain and credentials") {
			t.Fatalf("missing remediation: %v", err)
		}
	}
}

func TestPrimaryEnvironmentHostnames(t *testing.T) {
	cli := fixture(t, "email")
	cli.spec.DeploymentDomain = true
	cli.spec.EnvironmentHostnames = true
	d := deploymentDomain{Version: 1, Provider: "cloudflare", Domain: "demo.email-verification.apexfission.com", PrimaryEnvironment: "prod"}
	ctx := context.WithValue(t.Context(), deploymentDomainKey{}, d)
	if _, err := cli.domainConfig(ctx, "demo-ibis", "dev"); err == nil {
		t.Fatal("production gate bypassed")
	}
	cli.spec.AllowProduction = true
	for _, env := range []string{"prod", "dev", ""} {
		pairs, err := cli.domainConfig(ctx, "demo-ibis", env)
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]string{}
		for _, p := range pairs {
			values[p[0]] = p[1]
		}
		if env == "" {
			if len(pairs) != 4 || !strings.HasPrefix(values["deploymentHostname"], "index-") {
				t.Fatal(values)
			}
			continue
		}
		want := ""
		if env == "prod" {
			want = d.Domain
		}
		if values["deploymentHostname"] != env+"."+d.Domain || values["deploymentPrimaryHostname"] != want || len(pairs) != 5 {
			t.Fatal(values)
		}
	}
	preview := primaryPreview(map[string]string{"base-domain": d.Domain, "primary-environment": "prod"})
	if preview.Values["primary-environment"] != "prod."+d.Domain+" and "+d.Domain {
		t.Fatal(preview)
	}
	d.PrimaryEnvironment = ""
	if cfg := d.config("demo-ibis", "prod", true); cfg[4][1] != "" {
		t.Fatal("stale primary")
	}
}
