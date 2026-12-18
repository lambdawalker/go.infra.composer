package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// A manifest declares one isolated Lambda/Pulumi target. It contains no
// credentials, concrete AWS target settings or executable shell fragments.
type manifest struct {
	Version              int
	Title                string
	Description          string
	Repository           string
	Feature              string
	DefaultProject       string
	DeploymentRegistry   bool
	DeploymentDomain     bool
	EnvironmentHostnames bool
	PulumiProject        string
	PulumiDir            string
	StackPrefix          string
	BucketPrefix         string
	BuildPackage         string
	BuildDir             string
	BuildWorkingDir      string
	PrepareBuild         *prepareBuildSpec
	AllowProduction      bool
	BindDeploymentInputs bool
	RefreshBeforePreview bool
	HealthCheck          *discoverySpec
	Memory               int
	StackIdentity        bool
	Outputs              []string
	InputsFile           string
	Inputs               []inputSpec
	Functions            map[string]functionSpec
	ConfigDefaults       map[string]string
	ArtifactDescriptions map[string]string
	ArtifactAttachments  map[string]string
	ArtifactIconVariants map[string]string
	// Type to logical name for singleton root components in pre-hierarchy reports.
	LegacyComponentNames map[string]string
	GitHub               githubSpec
	Discovery            *discoverySpec
	StandardIndex        *standardIndexSettings
	DiscoveryStack       *discoveryStackSpec
	inputPlan            []plannedInput

	ArtifactFeaturePrefixes map[string]string
}

type githubSpec struct {
	Workflow          string
	EnvironmentPrefix string
	ManagedPolicy     string
	Prompt            bool
}

type discoveryStackSpec struct {
	standardAttachments             map[string]string
	standardBuilds                  map[string]bool
	PulumiDir, PulumiProject, Stack string
	ArtifactDescriptions            map[string]string
	Builds                          map[string]lambdaBuildSpec
}

type lambdaBuildSpec struct {
	Package, Directory string
}

type inputSpec struct {
	Help           string
	Name           string // Stable saved record key. Lowercase form is the flag and Pulumi config key.
	Label          string
	Kind           string
	GitHubVariable string
	Compose        *composeSpec
}

type deployCLI struct{ spec manifest }

func readManifest(root string) (manifest, error) {
	var m manifest
	data, err := os.ReadFile(filepath.Join(root, "deploy.json"))
	if err != nil {
		return m, fmt.Errorf("read deploy.json at repository root: %w", err)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&m); err != nil {
		return m, fmt.Errorf("parse deploy.json: %w", err)
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return m, fmt.Errorf("deploy.json must contain one manifest")
	}
	if err = m.defaultIndex(); err != nil {
		return m, err
	}
	if err = m.validate(); err != nil {
		return m, err
	}
	if m.DiscoveryStack != nil {
		if m.DiscoveryStack.standardBuilds != nil {
			if err := installStandardIndex(root, *m.DiscoveryStack); err != nil {
				return m, err
			}
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(m.DiscoveryStack.PulumiDir), "Pulumi.yaml"))
		if err != nil {
			return m, fmt.Errorf("read discovery Pulumi project: %w", err)
		}
		var index struct{ Name string }
		if err = yaml.Unmarshal(data, &index); err != nil || index.Name != m.DiscoveryStack.PulumiProject {
			return m, fmt.Errorf("discovery Pulumi.yaml must name %q", m.DiscoveryStack.PulumiProject)
		}
	}
	data, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(m.PulumiDir), "Pulumi.yaml"))
	if err != nil {
		return m, fmt.Errorf("read target Pulumi project: %w", err)
	}
	var p struct{ Name string }
	if err = yaml.Unmarshal(data, &p); err != nil || p.Name != m.PulumiProject {
		return m, fmt.Errorf("Pulumi.yaml name must match manifest project %q", m.PulumiProject)
	}
	return m, nil
}

func (m *manifest) validate() error {
	if m.EnvironmentHostnames && !m.DeploymentDomain {
		return fmt.Errorf("EnvironmentHostnames requires DeploymentDomain")
	}
	if m.DeploymentDomain && (!m.DeploymentRegistry || m.DiscoveryStack == nil) {
		return fmt.Errorf("DeploymentDomain requires a named deployment and shared discovery stack")
	}
	if m.DiscoveryStack != nil &&
		(!repoPath(m.DiscoveryStack.PulumiDir) || !pattern(`^[a-z][a-z0-9-]{0,47}$`, m.DiscoveryStack.PulumiProject) ||
			!pattern(`^[a-z][a-z0-9-]{0,47}$`, m.DiscoveryStack.Stack)) {
		return fmt.Errorf("invalid shared discovery stack")
	}
	if m.HealthCheck != nil {
		if err := m.HealthCheck.validate(m.Outputs); err != nil {
			return err
		}
	}
	if m.Discovery != nil {
		if err := m.Discovery.validate(m.Outputs); err != nil {
			return err
		}
	}
	if m.Version != 1 {
		return fmt.Errorf("unsupported deploy.json version %d", m.Version)
	}
	if m.Title == "" || !pattern(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`, m.Repository) {
		return fmt.Errorf("deployment title and GitHub repository are required")
	}
	if !pattern(`^[a-z][a-z0-9-]{0,47}$`, m.PulumiProject) || !pattern(`^[a-z][a-z0-9-]{0,47}$`, m.Feature) ||
		(!pattern(`^[a-z][a-z0-9-]{0,47}-$`, m.StackPrefix) && m.StackPrefix != "{project}-") || !pattern(`^[a-z][a-z0-9-]{0,29}$`, m.BucketPrefix) {
		return fmt.Errorf("invalid project, feature, stack prefix or bucket prefix")
	}
	if m.DefaultProject != "" && !validProjectName(m.DefaultProject) {
		return fmt.Errorf("invalid DefaultProject %q", m.DefaultProject)
	}
	if !repoPath(m.PulumiDir) || !repoPath(m.BuildDir) || !strings.HasPrefix(m.BuildDir, "dist/") ||
		!strings.HasPrefix(m.BuildPackage, "./") || !repoPath(strings.TrimPrefix(m.BuildPackage, "./")) {
		return fmt.Errorf("invalid Pulumi or build path; output must be under dist/")
	}
	if err := m.validateBuild(); err != nil {
		return err
	}
	if m.Memory != 0 && (m.Memory < 128 || m.Memory > 10240) {
		return fmt.Errorf("manifest memory must be 128..10240 MB")
	}
	if len(m.Inputs) > 0 && !pattern(`^[a-z][a-z0-9-]*\.json$`, m.InputsFile) {
		return fmt.Errorf("invalid feature inputs file")
	}
	seenFlags := map[string]bool{}
	seenVariables := map[string]bool{
		"BENCH_PROJECT": true, "BENCH_ACCOUNT": true, "BENCH_REGION": true, "BENCH_BACKEND": true,
		"BENCH_ENVIRONMENT": true, "BENCH_ROLE_ARN": true, "DEPLOY_CONFIG_SHA256": true,
	}
	for _, input := range m.Inputs {
		name := strings.ToLower(input.Name)
		// Reserve all built-in flags and the corresponding Pulumi configuration keys.
		if !pattern(`^[A-Za-z][A-Za-z0-9]*$`, input.Name) || seenFlags[name] ||
			strings.Contains("|environment|action|profile|region|account|backend|approve|project|workers|memory|archive|server|terminal|deploymentproject|deploymentenvironment|deploymentdnsprovider|deploymentdomain|deploymentdnszoneid|deploymenthostname|deploymentprimaryhostname|version|composeinputs|h|help|", "|"+name+"|") {
			return fmt.Errorf("invalid or duplicate feature flag %q", name)
		}
		if input.Label == "" || !inputKind(input.Kind) {
			return fmt.Errorf("invalid feature input %q", name)
		}
		seenFlags[name] = true
	}
	plan, err := planInputs(m.Inputs, m.Functions)
	if err != nil {
		return err
	}
	for _, input := range plan {
		if input.spec.Compose != nil {
			for _, binding := range input.spec.Compose.Parameters {
				if binding.Source == "environmentDomain" && !m.EnvironmentHostnames {
					return fmt.Errorf("input %s requires EnvironmentHostnames", input.spec.Name)
				}
				if binding.Source == "deploymentDomain" && !m.DeploymentDomain {
					return fmt.Errorf("input %s requires DeploymentDomain", input.spec.Name)
				}
			}
		}
		variable := input.spec.GitHubVariable
		if !input.acceptsInput() {
			if variable != "" {
				return fmt.Errorf("derived input %s cannot have a GitHub variable", input.spec.Name)
			}
			continue
		}
		if !pattern(`^BENCH_[A-Z0-9_]+$`, variable) || seenVariables[variable] {
			return fmt.Errorf("invalid or duplicate GitHub variable %q", variable)
		}
		seenVariables[variable] = true
	}
	for k := range m.ConfigDefaults {
		if !pattern(`^[A-Za-z][A-Za-z0-9]*$`, k) || seenFlags[strings.ToLower(k)] ||
			strings.Contains("|archive|memory|deploymentproject|deploymentenvironment|deploymentdnsprovider|deploymentdomain|deploymentdnszoneid|deploymenthostname|deploymentprimaryhostname|", "|"+strings.ToLower(k)+"|") {
			return fmt.Errorf("invalid Pulumi configuration default %q", k)
		}
	}
	if err := validateArtifactDescriptions(m.ArtifactDescriptions); err != nil {
		return err
	}
	if m.DiscoveryStack != nil {
		if err := validateArtifactDescriptions(m.DiscoveryStack.ArtifactDescriptions); err != nil {
			return fmt.Errorf("DiscoveryStack: %w", err)
		}
	}
	for typ, name := range m.LegacyComponentNames {
		if !pattern(`^[A-Za-z0-9_.-]+:[A-Za-z0-9_./-]*:[A-Za-z0-9_.-]+$`, typ) || !pattern(`^[A-Za-z0-9_.-]{1,128}$`, name) {
			return fmt.Errorf("invalid legacy component mapping for %q", typ)
		}
	}
	for child, host := range m.ArtifactAttachments {
		if child == host || !pattern(`^[A-Za-z0-9_.-]{1,128}$`, child) || !pattern(`^[A-Za-z0-9_.-]{1,128}$`, host) {
			return fmt.Errorf("invalid artifact attachment for %q", child)
		}
	}
	for name, variant := range m.ArtifactIconVariants {
		if !pattern(`^[A-Za-z0-9_.-]{1,128}$`, name) || variant != "jwt" {
			return fmt.Errorf("invalid artifact icon variant for %q", name)
		}
	}
	for prefix, feature := range m.ArtifactFeaturePrefixes {
		if !pattern(`^[A-Za-z0-9_.-]{1,128}$`, prefix) || !pattern(`^[a-z][a-z0-9-]{0,47}$`, feature) {
			return fmt.Errorf("invalid artifact feature label for prefix %q", prefix)
		}
	}
	if !pattern(`^[a-zA-Z0-9_-]+\.ya?ml$`, m.GitHub.Workflow) ||
		(m.GitHub.EnvironmentPrefix != "" && !pattern(`^[a-zA-Z0-9_-]+-$`, m.GitHub.EnvironmentPrefix)) ||
		(m.GitHub.ManagedPolicy != "" && !pattern(`^[A-Za-z0-9+=,.@_-]{1,128}$`, m.GitHub.ManagedPolicy)) {
		return fmt.Errorf("invalid GitHub workflow, environment prefix or managed policy name")
	}
	m.inputPlan = plan
	return nil
}

func repoPath(s string) bool {
	return filepath.IsLocal(s) && pattern(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`, s) &&
		filepath.ToSlash(filepath.Clean(s)) == s && s != "."
}

func validateArtifactDescriptions(descriptions map[string]string) error {
	for name, description := range descriptions {
		if prefix, ok := strings.CutSuffix(name, "*"); ok {
			// A generated resource prefix can include directories in an object key.
			if len(prefix) > 128 || !repoPath(strings.TrimSuffix(prefix, "/")) {
				return fmt.Errorf("invalid artifact description prefix %q", name)
			}
		} else if !pattern(`^[A-Za-z0-9_.-]{1,128}$`, name) {
			return fmt.Errorf("invalid artifact description name %q", name)
		}
		for _, paragraph := range strings.SplitN(description, "\n\n", 2) {
			if len(paragraph) > 300 || strings.TrimSpace(paragraph) == "" || strings.IndexFunc(paragraph, unicode.IsControl) >= 0 {
				return fmt.Errorf("invalid artifact description for %q (use one or two plain text paragraphs of up to 300 bytes each)", name)
			}
		}
	}
	return nil
}

func pattern(expr, value string) bool { return regexp.MustCompile(expr).MatchString(value) }
