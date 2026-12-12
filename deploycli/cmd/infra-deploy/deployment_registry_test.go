package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNamedDeploymentSurvivesFreshCloneAndIsolatesInstances(t *testing.T) {
	home, first, clone := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "email-discovery", Stack: "shared"}
	const lion = "go.apexfission.aws.email-verification-lion"
	const fox = "go.apexfission.aws.email-verification-fox"
	name, local, central, err := cli.projectPaths(t.Context(), first, lion, false)
	if err != nil || name != lion || local != central || central != filepath.Join(home, ".infra-composer", lion) {
		t.Fatalf("first checkout = %s %s %s, %v", name, local, central, err)
	}
	writeSavedInventoryFixture(t, filepath.Join(central, "environments", "dev", "settings.json"),
		Settings{1, "dev", "fixture", "us-east-2", "123456789012", "s3://fixture/state"})
	name, _, rebound, err := cli.projectPaths(t.Context(), clone, lion, false)
	if err != nil || rebound != central || name != lion {
		t.Fatalf("fresh checkout = %s %s, %v", name, rebound, err)
	}
	if options, err := cli.browserEnvironments(clone, ""); err != nil || len(options) != 1 || options[0].Name != "dev" {
		t.Fatalf("saved environments = %v, %v", options, err)
	}
	entries, err := os.ReadDir(filepath.Join(clone, ".deploy"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "deployment.json" {
		t.Fatalf("checkout contains deployment data beyond its pointer: %v %v", entries, err)
	}
	if _, _, _, err := cli.projectPaths(t.Context(), clone, fox, false); err != nil {
		t.Fatal(err)
	}
	if cli.spec.stackName(lion, "dev") == cli.spec.stackName(fox, "dev") || cli.spec.sharedIndexSpec(lion).Stack == cli.spec.sharedIndexSpec(fox).Stack {
		t.Fatal("two deployments share stack names")
	}
	composerDir := filepath.Dir(central)
	choices, err := cli.spec.deploymentChoices(composerDir)
	if err != nil || len(choices) != 2 {
		t.Fatalf("saved choices = %v, %v", choices, err)
	}
	other := cli
	other.spec.Repository = "example/unrelated"
	if _, _, _, err := other.projectPaths(t.Context(), t.TempDir(), lion, false); err == nil {
		t.Fatal("another repository attached to the deployment")
	}
	if choices, err := other.spec.deploymentChoices(composerDir); err != nil || len(choices) != 0 {
		t.Fatalf("another repository sees %v, %v", choices, err)
	}
	suggested, err := cli.spec.suggestDeploymentName(composerDir)
	if err != nil || !strings.HasPrefix(suggested, "go.apexfission.aws.email-verification-") || suggested == lion || suggested == fox {
		t.Fatalf("default name = %s, %v", suggested, err)
	}
}

func TestSharedIndexRecordIsScopedAndReusable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "email-discovery", Stack: "shared"}
	const name = "email-verification-lion"
	_, _, central, err := cli.projectPaths(t.Context(), t.TempDir(), name, false)
	if err != nil {
		t.Fatal(err)
	}
	spec := cli.spec.sharedIndexSpec(name)
	record := sharedIndexRecord{Version: 1, Deployment: name, PulumiProject: spec.PulumiProject, Stack: spec.Stack,
		Backend: "s3://fixture/index-state", Account: "123456789012", Region: "us-east-2", Profile: "sso",
		URL: "https://example.test/v1/environments"}
	writeSavedInventoryFixture(t, filepath.Join(central, "shared", "index.json"), record)
	if got, err := cli.savedSharedIndex(central, name); err != nil || got != record {
		t.Fatalf("saved shared index = %+v, %v", got, err)
	}
	if _, err := cli.savedSharedIndex(central, "email-verification-fox"); err == nil {
		t.Fatal("other deployment accepted the index")
	}
	record.Deployment = "email-verification-fox"
	if err := validateSharedIndexClaim(filepath.Join(home, ".infra-composer", "_deployments"), record); err == nil {
		t.Fatal("another deployment claimed the same shared stack")
	}
}

func TestCentralConfigPassedBeforeLiteralPulumiValues(t *testing.T) {
	args := []string{"pulumi", "config", "set", "--stack", "lion-dev", "--", "archive", "/checkout/app.zip"}
	got := pulumiConfigArgs(args, "central.yaml")
	want := []string{"pulumi", "config", "set", "--stack", "lion-dev", "--config-file", "central.yaml", "--", "archive", "/checkout/app.zip"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pulumi args = %v, want %v", got, want)
	}
}

func TestResolveSavedIdentityOnStartup(t *testing.T) {
	home, checkout := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cli := fixture(t, "email")
	cli.spec.DeploymentRegistry = true
	cli.spec.DiscoveryStack = &discoveryStackSpec{PulumiProject: "email-discovery"}
	const name = "test-fox"
	_, _, central, err := cli.deploymentPaths(t.Context(), checkout, name, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(central)
	want := cli.spec.deploymentRecord(name)
	saved := want
	saved.Repository = "https://github.com/" + saved.Repository + ".git"
	saved.IndexProject = ""
	path := deploymentRecordPath(dir, name)
	if err := saveDeploymentJSON(path, saved); err != nil {
		t.Fatal(err)
	}
	if got := cli.spec.registeredProject(checkout, dir, ""); got != "" {
		t.Fatal("accepted an unverified index")
	}
	writeSavedInventoryFixture(t, filepath.Join(central, "shared", "index.json"), sharedIndexRecord{Version: 1, Deployment: name, PulumiProject: want.IndexProject})
	if got := cli.spec.registeredProject(checkout, dir, ""); got != name {
		t.Fatal("bound deployment missing at startup")
	}
	choices, err := cli.spec.deploymentChoices(dir)
	if err != nil || len(choices) != 1 {
		t.Fatalf("choices: %v %v", choices, err)
	}
	if _, _, _, err := cli.deploymentPaths(t.Context(), checkout, "", false); err != nil {
		t.Fatal(err)
	}
	if got, err := readDeploymentRecord(path); err != nil || got != want {
		t.Fatalf("record: %+v %v", got, err)
	}
	saved.IndexProject = "foreign-index"
	if err := saved.mismatch(dir, want); err == nil || !strings.Contains(err.Error(), "foreign-index") {
		t.Fatal(err)
	}
}
