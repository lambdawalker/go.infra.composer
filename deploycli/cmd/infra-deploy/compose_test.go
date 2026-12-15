package main

import (
	"errors"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func composedFixture(t *testing.T) manifest {
	t.Helper()
	m := fixture(t, "email").spec
	m.Inputs[0].Compose = &composeSpec{
		Function:     "emailOnDomain",
		DefaultInput: "verify",
		Parameters: map[string]parameterBinding{
			"Address": {Source: "userInput"},
			"Domain":  {Source: "field", Name: "Domain"},
		},
	}
	m.Functions = map[string]functionSpec{
		"prefixedDomain": {
			Parameters: map[string]string{"Domain": "domain", "Prefix": "text"},
			Result:     "domain",
			Template:   "{{lower .Prefix}}.{{.Domain}}",
		},
	}
	m.Inputs = append(m.Inputs, inputSpec{
		Name: "Host", Label: "Delivery host", Kind: "domain", GitHubVariable: "BENCH_HOST_PREFIX",
		Compose: &composeSpec{
			Function: "prefixedDomain", DefaultInput: "Demo",
			Parameters: map[string]parameterBinding{
				"Domain": {Source: "field", Name: "Domain"},
				"Prefix": {Source: "userInput"},
			},
		},
	})
	return m
}

func TestComposedInputsResolveAndPreserveRawValues(t *testing.T) {
	m := composedFixture(t)
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fields := m.inputFlags(fs)
	var prompts []string
	ask := func(label, fallback, display string) (string, error) {
		prompts = append(prompts, label)
		switch label {
		case m.Inputs[0].Label:
			if display != "verify@example.test" || fallback != "verify" {
				t.Fatalf("sender fallback=%q display=%q", fallback, display)
			}
			if len(prompts) == 3 {
				return "wrong@yahoo.com", nil
			}
			return "email-verify", nil
		case m.Inputs[1].Label:
			return "recipient@external.test", nil
		case m.Inputs[2].Label:
			return "example.test", nil
		default:
			if display != "demo.example.test" || fallback != "Demo" {
				t.Fatalf("custom fallback=%q display=%q", fallback, display)
			}
			return fallback, nil
		}
	}
	if err := fields.collect(t.Context(), m.InputsFile, dir, "dev", false, false, ask); err != nil {
		t.Fatal(err)
	}
	if want := []string{m.Inputs[1].Label, m.Inputs[2].Label, m.Inputs[0].Label, m.Inputs[0].Label, m.Inputs[3].Label}; !slices.Equal(prompts, want) {
		t.Fatalf("prompts=%v want %v", prompts, want)
	}
	if fields[2].value != "email-verify@example.test" || fields[3].value != "demo.example.test" {
		t.Fatalf("resolved sender/host %q and %q", fields[2].value, fields[3].value)
	}
	if err := fields.save(m.InputsFile, dir); err != nil {
		t.Fatal(err)
	}
	want := fields.githubVariables()
	if want["BENCH_SENDER"] != "email-verify" || want["BENCH_HOST_PREFIX"] != "Demo" {
		t.Fatalf("GitHub vars must use raw inputs: %v", want)
	}
	again := m.inputFlags(flag.NewFlagSet("second", flag.ContinueOnError))
	if err := again.collect(t.Context(), m.InputsFile, dir, "dev", false, false, func(_, _, _ string) (string, error) {
		return "", errors.New("saved inputs should be reused")
	}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(want, again.githubVariables()) || again[3].value != fields[3].value {
		t.Fatal("reopening settings composed the saved output again")
	}
}

func TestCompositionConfigurationErrors(t *testing.T) {
	for _, tc := range []struct {
		description string
		change      func(*manifest)
		want        string
	}{
		{"unknown function", func(m *manifest) { m.Inputs[0].Compose.Function = "unknown" }, "unknown function"},
		{"unknown dependency", func(m *manifest) {
			m.Inputs[0].Compose.Parameters["Domain"] = parameterBinding{Source: "field", Name: "Missing"}
		}, "unknown field"},
		{"repeated dependency", func(m *manifest) {
			m.Inputs[0].Compose.Parameters["Address"] = parameterBinding{Source: "field", Name: "Domain"}
		}, "repeated dependency"},
		{"cycle", func(m *manifest) {
			m.Inputs[2].Compose = &composeSpec{
				Function: "prefixedDomain",
				Parameters: map[string]parameterBinding{
					"Prefix": {Source: "userInput"},
					"Domain": {Source: "field", Name: "Host"},
				},
			}
		}, "cyclic input dependencies"},
		{"built-in collision", func(m *manifest) { m.Functions["emailOnDomain"] = functionSpec{} }, "is a built-in"},
	} {
		t.Run(tc.description, func(t *testing.T) {
			m := composedFixture(t)
			tc.change(&m)
			if err := m.validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v; want %q", err, tc.want)
			}
		})
	}
}

func TestCtrlQQuitsPrompt(t *testing.T) {
	events := make(chan inputEvent, 1)
	events <- inputEvent{data: []byte{17}}
	_, err := askLoop(t.Context(), events, nil, "default", false, func(int, string) {})
	if !errors.Is(err, errQuit) {
		t.Fatalf("Ctrl+Q returned %v", err)
	}
}

func TestComposeCanReuseLegacySavedValue(t *testing.T) {
	spec := composedFixture(t)
	spec.Inputs[0].Compose.UseLegacyValueAsInput = true
	spec.Functions["defaultSenderAddress"] = functionSpec{
		Parameters: map[string]string{"Address": "text", "Domain": "domain"},
		Result:     "email", Template: `{{if contains .Address "@"}}{{.Address}}{{else}}{{.Address}}@{{.Domain}}{{end}}`,
	}
	spec.Inputs[0].Compose.Function = "defaultSenderAddress"
	if err := spec.validate(); err != nil {
		t.Fatal(err)
	}
	inputs := spec.inputFlags(flag.NewFlagSet("legacy", flag.ContinueOnError))
	dir := t.TempDir()
	file := filepath.Join(dir, spec.InputsFile)
	for _, test := range []struct{ saved, raw, resolved string }{
		{`{"Version":1,"Sender":"notify@other.example"}`, "notify@other.example", "notify@other.example"},
		{`{"Version":1,"Sender":"notify@other.example","ComposeInputs":{"Sender":"custom"}}`, "custom", "custom@example.test"},
	} {
		if err := os.WriteFile(file, []byte(test.saved), 0600); err != nil {
			t.Fatal(err)
		}
		defaults, err := inputs.defaults(spec.InputsFile, dir)
		if err != nil || defaults["Sender"] != test.raw {
			t.Fatalf("raw migration: %v, %v", defaults, err)
		}
		got, err := inputs[2].resolve(defaults["Sender"], "dev", map[string]string{"Domain": "example.test"})
		if err != nil || got != test.resolved {
			t.Fatalf("resolved sender = %q, %v", got, err)
		}
	}
}

func TestComposedEnvironmentUsesDeploymentScope(t *testing.T) {
	spec := composedFixture(t)
	spec.Functions["environmentSender"] = functionSpec{
		Parameters: map[string]string{"Address": "text", "Environment": "domain", "Domain": "domain"},
		Result:     "email",
		Template:   "{{.Address}}@{{.Environment}}.{{.Domain}}",
	}
	sender := spec.Inputs[0].Compose
	sender.Function = "environmentSender"
	sender.Parameters["Environment"] = parameterBinding{Source: "environment"}
	if err := spec.validate(); err != nil {
		t.Fatal(err)
	}
	flags := flag.NewFlagSet("environment", flag.ContinueOnError)
	inputs := spec.inputFlags(flags)
	if err := flags.Parse([]string{"--sender=verify", "--recipient=recipient@example.test", "--domain=example.test", "--host=demo"}); err != nil {
		t.Fatal(err)
	}
	if err := inputs.collect(t.Context(), spec.InputsFile, t.TempDir(), "qa", true, false, nil); err != nil {
		t.Fatal(err)
	}
	if got := inputs[2].value; got != "verify@qa.example.test" {
		t.Fatalf("CI sender = %q", got)
	}

	values := map[string]string{
		"feature.Sender": "verify", "feature.Recipient": "recipient@example.test",
		"feature.Domain": "example.test", "feature.Host": "demo",
	}
	draft, issues := resolveFeatureDraft(inputs, "dev", values)
	if len(issues) > 0 || draft[2].value != "verify@dev.example.test" {
		t.Fatalf("browser sender = %q, validation %v", draft[2].value, issues)
	}
	if inputs[2].value != "verify@qa.example.test" {
		t.Fatal("browser draft changed the existing sender")
	}

	sender.Parameters["Environment"] = parameterBinding{Source: "environment", Name: "dev"}
	if err := spec.validate(); err == nil || !strings.Contains(err.Error(), "environment binding") {
		t.Fatalf("invalid environment binding accepted: %v", err)
	}
}

func TestSharedDomainInputPreviewAndCI(t *testing.T) {
	m := fixture(t, "email").spec
	m.Inputs = m.Inputs[:2]
	m.Functions = map[string]functionSpec{"sender": {
		Parameters: map[string]string{"Address": "text", "Environment": "domain", "Domain": "domain"}, Result: "email",
		Template: `{{if contains .Address "@"}}{{.Address}}{{else}}{{.Address}}@{{.Environment}}.{{.Domain}}{{end}}`,
	}}
	m.Inputs[0].Compose = &composeSpec{Function: "sender", DefaultInput: "verify", UseLegacyValueAsInput: true,
		Parameters: map[string]parameterBinding{"Address": {Source: "userInput"}, "Environment": {Source: "environment"}, "Domain": {Source: "deploymentDomain"}}}
	if err := m.validate(); err == nil || !strings.Contains(err.Error(), "DeploymentDomain") {
		t.Fatalf("missing domain feature: %v", err)
	}
	m.DeploymentDomain = true
	m.DeploymentRegistry = true
	m.DiscoveryStack = &discoveryStackSpec{PulumiDir: "infrastructure/cmd/index", PulumiProject: "email-index", Stack: "shared"}
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("shared", flag.ContinueOnError)
	inputs := m.inputFlags(fs)
	form := deploymentForm{inputs: inputs, target: Settings{Environment: "dev"}}
	values := map[string]string{"feature.Sender": "verify", "base-domain": "untrusted.com", "feature.Recipient": "test@other.com"}
	if form.preview(values).Errors["feature.Sender"] == "" {
		t.Fatal("accepted missing shared domain")
	}
	inputs.bindDomain(deploymentDomain{Domain: "site.com"})
	for raw, want := range map[string]string{"verify": "verify@dev.site.com", "alerts": "alerts@dev.site.com", "custom@elsewhere.org": "custom@elsewhere.org"} {
		values["feature.Sender"] = raw
		preview := form.preview(values)
		draft, _ := form.validate(values)
		if preview.Values["feature.Sender"] != want || draft.inputs[0].value != want || draft.inputs[0].raw != raw {
			t.Fatal(raw, preview, draft.inputs[0].value)
		}
	}
	if err := fs.Parse([]string{"--sender=alerts", "--recipient=test@other.com"}); err != nil {
		t.Fatal(err)
	}
	if err := inputs.collect(t.Context(), m.InputsFile, t.TempDir(), "qa", true, false, nil); err != nil {
		t.Fatal(err)
	}
	if inputs[0].value != "alerts@qa.site.com" || inputs.githubVariables()["BENCH_SENDER"] != "alerts" {
		t.Fatal(inputs[0].value)
	}
	if m.inputPlan[0].deploymentDomain != "" {
		t.Fatal("shared domain leaked into manifest")
	}
}

func TestEnvironmentDomainSender(t *testing.T) {
	m := composedFixture(t)
	m.Inputs[0].Compose.Parameters["Domain"] = parameterBinding{Source: "environmentDomain"}
	if err := m.validate(); err == nil {
		t.Fatal("environmentDomain requires opt-in")
	}
	m.DeploymentRegistry = true
	m.DeploymentDomain = true
	m.EnvironmentHostnames = true
	m.AllowProduction = true
	m.DiscoveryStack = &discoveryStackSpec{PulumiDir: "infra/index", PulumiProject: "demo-index", Stack: "shared"}
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	inputs := m.inputFlags(flag.NewFlagSet("primary", flag.ContinueOnError))
	inputs.bindDomain(deploymentDomain{Domain: "demo.email-verification.apexfission.com", PrimaryEnvironment: "prod"})
	for env, prefix := range map[string]string{"prod": "", "dev": "dev."} {
		f := deploymentForm{inputs: inputs, target: Settings{Environment: env}}
		preview := f.preview(map[string]string{"feature.Sender": "verify"})
		if preview.Values["feature.Sender"] != "verify@"+prefix+"demo.email-verification.apexfission.com" {
			t.Fatal(preview)
		}
	}
}
