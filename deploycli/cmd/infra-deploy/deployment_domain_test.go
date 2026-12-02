package main

import (
	"context"
	"github.com/lambdawalker/go.infra.composer/reporting"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeploymentDomainValidationAndDistinctHostnames(t *testing.T) {
	for _, bad := range []deploymentDomain{
		{1, "unknown", "example.com", ""}, {1, "cloudflare", "https://example.com", ""},
		{1, "route53", "*.example.com", ""}, {1, "route53", "localhost", ""},
		{1, "route53", "example.com", "bad zone"}, {1, "cloudflare", "example.com", "not-a-zone-id"},
	} {
		if bad.validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	domain := deploymentDomain{1, "route53", "example.com", "Z123456"}
	if err := domain.validate(); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, deployment := range []string{"test-lion", "test-fox"} {
		for _, env := range []string{"", "dev", "qa", "index"} {
			name := domain.hostname(deployment, env)
			if names[name] || !strings.HasSuffix(name, ".example.com") || len(strings.Split(name, ".")[0]) > 63 {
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
	if err != nil || len(config) != 4 || config[3][1] != domain.hostname("test-lion", "dev") {
		t.Fatalf("%v %v", config, err)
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
	domain := deploymentDomain{1, "cloudflare", "example.com", ""}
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
			found = f.Value == domain.hostname(deployment, "dev")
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
