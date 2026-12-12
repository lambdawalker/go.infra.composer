package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
)

const deploymentRegistryVersion = 2

const animals = "badger beaver bison bobcat buffalo caribou cheetah cobra condor coyote crane dolphin eagle falcon ferret fox gecko heron ibis jaguar kestrel koala lemur leopard lion llama lynx macaw manta moose narwhal ocelot orca osprey otter owl panda panther parrot pelican penguin puma quail rabbit raven rhino seal sparrow stork tapir tiger toucan turtle viper walrus whale wolf wombat yak zebra"

type deploymentRecord struct {
	Version                     int
	Name, Repository            string
	PulumiProject, IndexProject string
}

func (m manifest) deploymentRecord(name string) deploymentRecord {
	r := deploymentRecord{Version: deploymentRegistryVersion, Name: name, Repository: strings.ToLower(m.Repository), PulumiProject: m.PulumiProject}
	if m.DiscoveryStack != nil {
		r.IndexProject = m.DiscoveryStack.PulumiProject
	}
	return r
}

// Compare the repository identity independently of its clone URL spelling.
func registryRepository(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "github.com/"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimPrefix(s, prefix)
			break
		}
	}
	return strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
}

func (r deploymentRecord) mismatch(dir string, want deploymentRecord) error {
	if r.Name != want.Name || registryRepository(r.Repository) != registryRepository(want.Repository) || r.PulumiProject != want.PulumiProject {
		return fmt.Errorf("saved deployment %q uses repository %q and Pulumi project %q; this checkout expects %q and %q", r.Name, r.Repository, r.PulumiProject, want.Repository, want.PulumiProject)
	}
	if r.IndexProject != want.IndexProject {
		// An older record can omit the index project. Confirm ownership using
		// the separately persisted index before accepting that record.
		var idx sharedIndexRecord
		if r.IndexProject == "" && want.IndexProject != "" && readDeploymentJSON(filepath.Join(dir, r.Name, "shared", "index.json"), &idx) == nil && idx.Version == 1 && idx.Deployment == r.Name && idx.PulumiProject == want.IndexProject {
			return nil
		}
		return fmt.Errorf("deployment %q has saved index project %q; this checkout expects %q", r.Name, r.IndexProject, want.IndexProject)
	}
	return nil
}

func readDeploymentRecord(path string) (deploymentRecord, error) {
	var r deploymentRecord
	err := readDeploymentJSON(path, &r)
	if err == nil && (r.Version != deploymentRegistryVersion || !validDeploymentName(r.Name) || r.Repository == "" || r.PulumiProject == "") {
		err = errors.New("invalid deployment registry record")
	}
	return r, err
}

func readDeploymentJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func saveDeploymentJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, append(data, '\n'))
}

func validDeploymentName(name string) bool {
	if !pattern(`^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$`, name) || len(name) > 120 {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if pattern(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])$`, part) {
			return false
		}
	}
	return true
}

func deploymentSlug(name string) string {
	// Keep the readable animal (or custom name ending) and a stable unique suffix.
	suffix := name[strings.LastIndexAny(name, ".-")+1:]
	digest := sha256.Sum256([]byte(name))
	return fmt.Sprintf("%s-%x", suffix[:min(len(suffix), 12)], digest[:6])
}

func deploymentRecordPath(composerDir, name string) string {
	return filepath.Join(composerDir, "_deployments", name+".json")
}

func (m manifest) deploymentChoices(composerDir string) ([]deploymentRecord, error) {
	index := filepath.Join(composerDir, "_deployments")
	entries, err := os.ReadDir(index)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var choices []deploymentRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		record, err := readDeploymentRecord(filepath.Join(index, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read deployment %s: %w", entry.Name(), err)
		}
		if entry.Name() != record.Name+".json" {
			return nil, errors.New("deployment registry filename does not match its record")
		}
		if record.mismatch(composerDir, m.deploymentRecord(record.Name)) == nil {
			choices = append(choices, record)
		}
	}
	return choices, nil
}

func (m manifest) suggestDeploymentName(composerDir string) (string, error) {
	words := strings.Fields(animals)
	for len(words) > 0 {
		i, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
		if err != nil {
			return "", err
		}
		at := int(i.Int64())
		prefix := strings.ToLower(m.Repository[strings.LastIndex(m.Repository, "/")+1:])
		name := prefix + "-" + words[at]
		if !validDeploymentName(name) {
			return "", errors.New("repository name cannot be used to suggest a deployment name")
		}
		if _, err := os.Stat(filepath.Join(composerDir, name)); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(deploymentRecordPath(composerDir, name)); errors.Is(err, os.ErrNotExist) {
				return name, nil
			} else if err != nil {
				return "", err
			}
		} else if err != nil {
			return "", err
		}
		words = slices.Delete(words, at, at+1)
	}
	return "", errors.New("all animal names are in use; enter a custom deployment name")
}

func (cli deployCLI) chooseDeployment(ctx context.Context, composerDir string) (string, bool, error) {
	choices, err := cli.spec.deploymentChoices(composerDir)
	if err != nil {
		return "", false, err
	}
	ui := wizard(ctx)
	if len(choices) != 0 {
		var selected string
		if ui.browser == nil {
			for i, record := range choices {
				ui.note(fmt.Sprintf("%d. %s", i+1, record.Name))
			}
			ui.note("0. Create a deployment")
			answer, err := ui.input("Choose a saved deployment by number, or enter 0 to create one", "", "")
			if err != nil {
				return "", false, err
			}
			if answer != "0" {
				for i, record := range choices {
					if answer == fmt.Sprint(i+1) {
						selected = record.Name
					}
				}
				if selected == "" {
					return "", false, errors.New("invalid deployment selection")
				}
			}
		} else {
			options := []wizardweb.Option{{Value: "+new", Label: "Create a deployment"}}
			for _, record := range choices {
				options = append(options, wizardweb.Option{Value: record.Name, Label: record.Name})
			}
			values, _, err := ui.browser.AskForm(ctx, wizardweb.Prompt{Label: "Choose a deployment", Fields: []wizardweb.Field{{
				Name: "deployment", Group: "Deployment", Label: "Attach this checkout", Kind: "select", Options: options,
			}}})
			if err != nil {
				return "", false, err
			}
			selected = values["deployment"]
			if selected == "" {
				return "", false, errors.New("choose a saved deployment or create a new one")
			}
			if selected == "+new" {
				selected = ""
			}
		}
		if selected != "" {
			return selected, false, nil
		}
	}
	fallback, err := cli.spec.suggestDeploymentName(composerDir)
	if err != nil {
		ui.note(err.Error())
	}
	name, err := ui.input("Deployment name", fallback, fallback)
	return name, true, err
}

func (cli deployCLI) resolveCheckoutBinding(ctx context.Context, dir, linked string) (string, error) {
	saved, err := readDeploymentRecord(deploymentRecordPath(dir, linked))
	if err != nil {
		return linked, nil
	} // deploymentPaths handles missing and unreadable records under the registry lock.
	mismatch := saved.mismatch(dir, cli.spec.deploymentRecord(linked))
	if mismatch == nil {
		return linked, nil
	}
	prompt := wizardweb.Prompt{
		Label: "Resolve checkout deployment", Message: mismatch.Error(),
		Fields: []wizardweb.Field{{
			Name: "resolution", Label: "Checkout binding", Kind: "select", Value: "keep",
			Options: []wizardweb.Option{
				{Value: "keep", Label: "Keep the current binding and stop"},
				{Value: "choose", Label: "Choose a compatible deployment or create one"},
			},
		}},
	}
	values, _, err := wizard(ctx).browser.AskForm(ctx, prompt)
	if err != nil {
		return "", err
	}
	if values["resolution"] != "choose" {
		return "", errQuit
	}
	return "", nil
}

func (cli deployCLI) deploymentPaths(ctx context.Context, root, requested string, ci bool) (string, string, string, error) {
	failure := func(err error) (string, string, string, error) { return "", "", "", err }
	home, err := os.UserHomeDir()
	if err != nil {
		return failure(err)
	}
	composerDir := filepath.Join(home, ".infra-composer")
	binding := filepath.Join(root, ".deploy", "deployment.json")
	name := requested
	var linked string
	if err := readDeploymentJSON(binding, &linked); err == nil {
		if !validDeploymentName(linked) {
			return failure(errors.New("invalid checkout deployment binding"))
		}
		if name == "" {
			name = linked
			if !ci && wizard(ctx).browser != nil {
				name, err = cli.resolveCheckoutBinding(ctx, composerDir, linked)
				if err != nil {
					return failure(err)
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return failure(err)
	}

	create := false
	if name == "" {
		if ci {
			return failure(errors.New("--project is required for an unbound checkout"))
		}
		name, create, err = cli.chooseDeployment(ctx, composerDir)
		if err != nil {
			return failure(err)
		}
	}
	if !validDeploymentName(name) {
		return failure(errors.New("use a deployment name with lowercase letters, digits, dots and hyphens, starting with a letter"))
	}
	index := filepath.Join(composerDir, "_deployments")
	if err := privateDirectory(index); err != nil {
		return failure(err)
	}
	unlock, err := operationLock(filepath.Join(index, name+".lock"))
	if err != nil {
		return failure(err)
	}
	defer unlock()
	central := filepath.Join(composerDir, name)
	want := cli.spec.deploymentRecord(name)
	existing, err := readDeploymentRecord(deploymentRecordPath(composerDir, name))
	switch {
	case err == nil:
		if create {
			return failure(errors.New("deployment name already exists; select it explicitly or choose a different name"))
		}
		if err := existing.mismatch(composerDir, want); err != nil {
			return failure(err)
		}
		if existing != want {
			if err := saveDeploymentJSON(deploymentRecordPath(composerDir, name), want); err != nil {
				return failure(err)
			}
		}
	case errors.Is(err, os.ErrNotExist):
		if linked == name {
			return failure(errors.New("checkout points to a missing deployment registry entry"))
		}
		// Mkdir reserves the central location without adopting legacy or foreign state.
		if err := os.Mkdir(central, 0700); err != nil {
			return failure(fmt.Errorf("reserve deployment directory: %w", err))
		}
		if err := saveDeploymentJSON(deploymentRecordPath(composerDir, name), want); err != nil {
			_ = os.Remove(central)
			return failure(err)
		}
	default:
		return failure(err)
	}
	if err := privateDirectory(central); err != nil {
		return failure(err)
	}
	if !ci {
		if err := privateDirectory(filepath.Dir(binding)); err != nil {
			return failure(err)
		}
		if err := saveDeploymentJSON(binding, name); err != nil {
			return failure(err)
		}
	}
	if registration, ok := ctx.Value(wizardRegistrationKey{}).(*wizardRegistration); ok {
		if err := registration.setProject(name); err != nil {
			return failure(err)
		}
	}
	return name, central, central, nil
}

func (m manifest) registeredProject(root, composerDir, requested string) string {
	if !m.DeploymentRegistry {
		return registeredProject(root, composerDir, requested)
	}
	name := requested
	if name == "" && readDeploymentJSON(filepath.Join(root, ".deploy", "deployment.json"), &name) != nil {
		return ""
	}
	if !validDeploymentName(name) {
		return ""
	}
	if got, err := readDeploymentRecord(deploymentRecordPath(composerDir, name)); err == nil && got.mismatch(composerDir, m.deploymentRecord(name)) == nil {
		return name
	}
	return ""
}

func (cli deployCLI) browserDataPath(root, requested string) string {
	if cli.spec.DeploymentRegistry {
		if home, err := os.UserHomeDir(); err == nil {
			composerDir := filepath.Join(home, ".infra-composer")
			if name := cli.spec.registeredProject(root, composerDir, requested); name != "" {
				return filepath.Join(composerDir, name)
			}
		}
	}
	return filepath.Join(root, ".deploy")
}
