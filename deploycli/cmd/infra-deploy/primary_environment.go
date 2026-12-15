package main

import (
	"strings"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

func primaryLabel(name string) string {
	if name == "" {
		return "None"
	}
	return name
}

// "-" cannot be an environment name. Keep "none" available as an actual name.
func primaryValue(name string) string {
	if name == "" {
		return "-"
	}
	return name
}

func (m manifest) primaryChoices(envs []wizardweb.Environment, saved string) []wizardweb.Option {
	options := []wizardweb.Option{{Value: "-", Label: "None"}}
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] && m.validEnvironment(name) {
			options = append(options, wizardweb.Option{Label: name, Value: name})
			seen[name] = true
		}
	}
	for _, env := range envs {
		add(env.Name)
	}
	add(saved)
	for _, name := range []string{"dev", "qa", "prod"} {
		add(name)
	}
	return options
}

func primaryPreview(values map[string]string) wizardweb.FormPreview {
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(values["base-domain"]), "."))
	env := values["primary-environment"]
	result := wizardweb.FormPreview{Values: map[string]string{}}
	if env != "" && env != "-" && validInput("domain", base) && validInput("domain", env) {
		result.Values["primary-environment"] = env + "." + base + " and " + base
	}
	return result
}
