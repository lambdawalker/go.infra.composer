package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/dnsprovider"
	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

type deploymentDomain struct {
	Version                  int
	Provider, Domain, ZoneID string
	PrimaryEnvironment       string `json:",omitempty"`
}

type deploymentDomainKey struct{}

func readDeploymentDomain(central string) (deploymentDomain, error) {
	var saved deploymentDomain
	err := readDeploymentJSON(filepath.Join(central, "domain.json"), &saved)
	if err != nil {
		return saved, err
	}
	if saved.Version != 1 || saved.validate() != nil {
		return saved, errors.New("invalid saved deployment domain")
	}
	return saved, nil
}

func (d deploymentDomain) validate() error {
	provider, ok := dnsprovider.Lookup(d.Provider)
	if !ok || provider.ID != d.Provider {
		return errors.New("select Cloudflare or AWS Route 53")
	}
	if !validInput("domain", d.Domain) || !strings.Contains(d.Domain, ".") || len(d.Domain) > 190 {
		return errors.New("enter a domain you control without a URL or wildcard")
	}
	if d.ZoneID != "" && ((d.Provider == "cloudflare" && !pattern(`^[a-fA-F0-9]{32}$`, d.ZoneID)) || (d.Provider == "route53" && !pattern(`^Z[A-Z0-9]+$`, d.ZoneID))) {
		return errors.New("enter a valid DNS zone ID or leave it blank for automatic lookup")
	}
	return nil
}

// Keep older records readable so the operator can correct the domain without
// losing the vault or blocking teardown.
func (d deploymentDomain) checkPublicDomain() error {
	name := strings.ToLower(strings.TrimSuffix(d.Domain, "."))
	for _, zone := range []string{"example.com", "example.org", "example.net", "example", "invalid", "localhost", "test"} {
		if name == zone || strings.HasSuffix(name, "."+zone) {
			return fmt.Errorf("%s is a reserved example or test domain. Choose Configure domain and credentials and enter a domain in a public DNS zone you control", d.Domain)
		}
	}
	return nil
}

func (d deploymentDomain) hostname(deployment, environment string, simple bool) string {
	if d.Domain == "" {
		return ""
	}
	if environment == "" {
		environment = "index"
	} else {
		if simple {
			return environment + "." + d.Domain
		}
		environment = "env-" + environment
	}
	return environment + "-" + deploymentSlug(deployment) + "." + d.Domain
}

func (d deploymentDomain) config(deployment, environment string, simple bool) [][2]string {
	if d.Version == 0 {
		return nil
	}
	values := [][2]string{{"deploymentDNSProvider", d.Provider}, {"deploymentDomain", d.Domain}, {"deploymentDNSZoneID", d.ZoneID}, {"deploymentHostname", d.hostname(deployment, environment, simple)}}
	if simple && environment != "" {
		alias := ""
		if environment == d.PrimaryEnvironment {
			alias = d.Domain
		}
		values = append(values, [2]string{"deploymentPrimaryHostname", alias})
	}
	return values
}

func domainFrom(ctx context.Context) deploymentDomain {
	domain, _ := ctx.Value(deploymentDomainKey{}).(deploymentDomain)
	return domain
}

func mergeCredentials(local, shared providerCredentials) providerCredentials {
	if shared.Cloudflare != "" {
		local.Cloudflare = shared.Cloudflare
	}
	if shared.GitHub != "" {
		local.GitHub = shared.GitHub
	}
	return local
}

func domainAction() wizardweb.Option {
	return wizardweb.Option{Value: "configure-domain", Label: "Configure domain and credentials", Description: "Save the domain provider, base domain, and shared credentials for this deployment."}
}

// Domain selection belongs to the named deployment, so every checkout and stack
// loads the same settings. Only provider credentials are encrypted in the vault.
func (cli deployCLI) deploymentDomainSession(ctx context.Context, root, deployment, pass string, configure, force bool) (context.Context, error) {
	if !cli.spec.DeploymentDomain {
		return ctx, nil
	}
	central := cli.browserDataPath(root, deployment)
	domain, err := readDeploymentDomain(central)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ctx, err
	}
	credentials, err := readDeploymentCredentials(central, filepath.Join(central, "shared"), pass)
	if err != nil {
		return ctx, err
	}
	if configure && (domain.Version == 0 || force || domain.checkPublicDomain() != nil) {
		unlock, err := operationLock(filepath.Join(central, "workspace.lock"))
		if err != nil {
			return ctx, err
		}
		defer unlock()
		// Do not create a credential vault with a mistyped password when an older
		// deployment already has encrypted Pulumi passphrases.
		if err := verifyExistingDeploymentVault(central, pass); err != nil {
			return ctx, err
		}
		prior := domain.PrimaryEnvironment
		var choices []wizardweb.Option
		if cli.spec.EnvironmentHostnames {
			envs, e := cli.browserEnvironments(root, deployment)
			if e != nil {
				return ctx, e
			}
			choices = cli.spec.primaryChoices(envs, prior)
		}
		domain, credentials, err = collectDeploymentDomain(ctx, domain, credentials, choices)
		if err != nil {
			return ctx, err
		}
		if prior != domain.PrimaryEnvironment {
			warning := fmt.Sprintf("Change primary environment from %s to %s for %s. This can change DNS, certificates and sender identities. Redeploy the former primary first to release the base domain, then deploy the new primary.", primaryLabel(prior), primaryLabel(domain.PrimaryEnvironment), domain.Domain)
			if err := wizard(ctx).deliberate(warning, deployment); err != nil {
				return ctx, err
			}
		}
		if err := saveCredentials(filepath.Join(central, "credentials.bin"), pass, credentials); err != nil {
			return ctx, err
		}
		if err := saveDeploymentJSON(filepath.Join(central, "domain.json"), domain); err != nil {
			return ctx, err
		}
	}
	if session := wizard(ctx).browser; session != nil {
		session.Protect(credentials.Cloudflare, credentials.GitHub)
		session.SetCommonPasswordSaved(credentials.savedFields())
		selected := session.Environment()
		cli.publishSavedInventory(session, root, deployment, selected)
		cli.configureBrowserIndex(session, root, deployment, false)
	}
	ctx = context.WithValue(ctx, deploymentDomainKey{}, domain)
	return context.WithValue(ctx, credentialsKey{}, credentials), nil
}

func collectDeploymentDomain(ctx context.Context, current deploymentDomain, credentials providerCredentials, choices []wizardweb.Option) (deploymentDomain, providerCredentials, error) {
	ui := wizard(ctx)
	var message string
	if err := current.checkPublicDomain(); err != nil {
		message = err.Error()
		if ui.browser == nil {
			ui.note(message)
		}
	}
	saved := credentials.savedFields()
	for {
		values := map[string]string{}
		if ui.browser != nil {
			fields := []wizardweb.Field{
				{Name: "dns-provider", Group: "Domain", Label: "Domain provider", Kind: "select", Value: current.Provider,
					Options: []wizardweb.Option{{Value: "route53", Label: "AWS Route 53"}, {Value: "cloudflare", Label: "Cloudflare"}}},
				{Name: "base-domain", Group: "Domain", Label: "Base domain", Value: current.Domain, Help: "Enter a domain or subdomain in a public zone you control with the selected provider. The index and each environment get separate hostnames under it."},
				{Name: "dns-zone-id", Group: "Domain", Label: "DNS zone ID (optional)", Value: current.ZoneID, Help: "Optional ID of the public DNS zone containing this domain. Leave blank to find the closest matching zone when deploying."},
				{Name: "route53-auth", Group: "Domain", Label: "Route 53 authentication", Value: "Uses the stack’s AWS SSO profile.", ReadOnly: true, WhenField: "dns-provider", WhenValue: "route53"},
			}
			secretFields := credentials.fields()
			for i := range secretFields {
				secretFields[i].Saved = saved[secretFields[i].Name]
			}
			secretFields[0].WhenField, secretFields[0].WhenValue = "dns-provider", "cloudflare"
			secretFields[0].Help = "Token with Zone Read and DNS Edit access to the containing public zone. Leave blank to keep the saved token."
			secretFields[1].Help = "Optional shared GitHub token. Leave blank to keep the saved value."
			fields = append(fields, secretFields...)
			var err error
			prompt := wizardweb.Prompt{Label: "Configure deployment domain", Modal: true, Message: message, Fields: fields}
			if len(choices) > 0 {
				field := wizardweb.Field{Name: "primary-environment", Group: "Domain", Label: "Primary environment", Kind: "select", Options: choices, Value: primaryValue(current.PrimaryEnvironment), Composed: true, Help: "Each environment keeps its own hostname. Only the primary also publishes the base domain. Use a unique base domain per deployment."}
				prompt.Fields = append(prompt.Fields, field)
				prompt.PreviewFields = []string{"base-domain", "primary-environment"}
				prompt.Preview = primaryPreview
			}
			values, _, err = ui.browser.AskForm(ctx, prompt)
			if err != nil {
				return current, credentials, err
			}
		} else {
			for _, field := range []struct{ name, label, prior string }{{"dns-provider", "Domain provider (route53 or cloudflare)", current.Provider}, {"base-domain", "Base domain", current.Domain}, {"dns-zone-id", "DNS zone ID (blank for lookup)", current.ZoneID}} {
				value, err := ui.input(field.label, field.prior, field.prior)
				if err != nil {
					return current, credentials, err
				}
				values[field.name] = value
			}
			if len(choices) > 0 {
				names := []string{}
				for _, o := range choices {
					names = append(names, o.Value)
				}
				selected, e := ui.input("Primary environment ("+strings.Join(names, ", ")+"; - for none)", primaryValue(current.PrimaryEnvironment), primaryLabel(current.PrimaryEnvironment))
				if e != nil {
					return current, credentials, e
				}
				values["primary-environment"] = selected
			}
			if values["dns-provider"] == "cloudflare" && !credentials.configured(cloudflareField) {
				value, err := ui.secret("Cloudflare API token")
				if err != nil {
					return current, credentials, err
				}
				values[cloudflareField] = value
			}
		}
		primary := current.PrimaryEnvironment
		if len(choices) > 0 {
			selected := values["primary-environment"]
			if !slices.ContainsFunc(choices, func(o wizardweb.Option) bool { return o.Value == selected }) {
				return current, credentials, errors.New("choose a listed primary environment or None")
			}
			primary = selected
			if primary == "-" {
				primary = ""
			}
		}
		current = deploymentDomain{Version: 1, PrimaryEnvironment: primary, Provider: strings.TrimSpace(values["dns-provider"]), Domain: strings.ToLower(strings.TrimSuffix(strings.TrimSpace(values["base-domain"]), ".")), ZoneID: strings.TrimSpace(values["dns-zone-id"])}
		if provider, ok := dnsprovider.Lookup(current.Provider); ok {
			current.Provider = provider.ID
		}
		if current.Provider != "cloudflare" {
			delete(values, cloudflareField)
		}
		credentials.takeFormValues(values)
		if current.Provider == "cloudflare" && credentials.Cloudflare == "" {
			credentials.Cloudflare = strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN"))
		}
		if ui.browser != nil {
			ui.browser.Protect(credentials.Cloudflare, credentials.GitHub)
		}
		err := current.validate()
		if err == nil {
			err = current.checkPublicDomain()
		}
		if err == nil && current.Provider == "cloudflare" && credentials.Cloudflare == "" {
			err = errors.New("enter a Cloudflare API token")
		}
		if err == nil {
			return current, credentials, nil
		}
		message = err.Error()
		if ui.browser == nil {
			ui.note(message)
		}
	}
}

func (cli deployCLI) domainFields(root, deployment, environment string) []wizardweb.Field {
	if !cli.spec.DeploymentDomain {
		return nil
	}
	domain, _ := readDeploymentDomain(cli.browserDataPath(root, deployment))
	return domain.fields(deployment, environment, cli.spec.EnvironmentHostnames)
}

func (domain deploymentDomain) fields(deployment, environment string, simple bool) []wizardweb.Field {
	provider := domain.Provider
	if p, ok := dnsprovider.Lookup(provider); ok {
		provider = p.Name
	}
	fields := []wizardweb.Field{
		{Name: "dns-provider", Group: "Domain", Label: "Domain provider", Value: provider, ReadOnly: true},
		{Name: "base-domain", Group: "Domain", Label: "Base domain", Value: domain.Domain, ReadOnly: true},
		{Name: "hostname", Group: "Domain", Label: "Stack hostname", Value: domain.hostname(deployment, environment, simple), ReadOnly: true},
		{Name: "dns-zone-id", Group: "Domain", Label: "DNS zone ID", Value: domain.ZoneID, ReadOnly: true, Help: "Blank finds the closest public DNS zone containing the base domain."},
	}
	if simple {
		fields = append(fields, wizardweb.Field{Name: "primary-environment", Group: "Domain", Label: "Primary environment", Value: primaryLabel(domain.PrimaryEnvironment), ReadOnly: true})
		if environment != "" && environment == domain.PrimaryEnvironment {
			fields = append(fields, wizardweb.Field{Name: "primary-hostname", Group: "Domain", Label: "Additional hostname", Value: domain.Domain, ReadOnly: true})
		}
	}
	return fields
}

func pulumiPassphraseField(private string) wizardweb.Field {
	_, err := os.Stat(filepath.Join(private, "vault.bin"))
	return wizardweb.Field{Name: "pulumi-passphrase", Group: "Credentials and vault", Label: "Pulumi passphrase", Kind: "password", Saved: err == nil, ReadOnly: true}
}

func (cli deployCLI) domainConfig(ctx context.Context, deployment, environment string) ([][2]string, error) {
	if !cli.spec.DeploymentDomain {
		return nil, nil
	}
	domain := domainFrom(ctx)
	if domain.Version == 0 {
		return nil, fmt.Errorf("configure this deployment’s domain before preparing a stack")
	}
	if err := domain.checkPublicDomain(); err != nil {
		return nil, err
	}
	if cli.spec.EnvironmentHostnames && domain.PrimaryEnvironment != "" && !cli.spec.validEnvironment(domain.PrimaryEnvironment) {
		return nil, errors.New("primary environment is not allowed by this project")
	}
	return domain.config(deployment, environment, cli.spec.EnvironmentHostnames), nil
}

// Configure individual default tag keys so operator-defined provider tags survive.
func (cli deployCLI) setOwnershipTags(ctx context.Context, environment string, standardIndex bool, set func(...string) error, stack string) error {
	owner := cli.owner()
	if standardIndex {
		owner = "github.com/lambdawalker/go.infra.composer"
	}
	for _, tag := range [][2]string{{"ic:owner", owner}, {"ic:environment", environment}, {"ic:domain", domainFrom(ctx).Domain}} {
		if tag[1] == "" {
			continue
		}
		key := fmt.Sprintf("aws:defaultTags.tags[%q]", tag[0])
		if err := set("config", "set", "--path", "--stack", stack, "--non-interactive", "--", key, tag[1]); err != nil {
			return err
		}
	}
	return nil
}
