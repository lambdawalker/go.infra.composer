// infra-deploy orchestrates a standalone feature deployment.
package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/discovery"
)

type Settings struct {
	Version                                        int
	Environment, Profile, Region, Account, Backend string
}

func main() {
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok && errors.Is(err, errQuit) {
				note("Wizard closed.")
				return
			}
			fmt.Fprintln(os.Stderr, r)
			os.Exit(1)
		}
	}()
	if len(os.Args) == 2 && os.Args[1] == "--input-child" {
		var b [256]byte
		for {
			n, err := os.Stdin.Read(b[:])
			if n > 0 {
				_, _ = os.Stdout.Write(b[:n])
			}
			if err != nil {
				return
			}
		}
	}

	root, e := os.Getwd()
	if e == nil {
		var spec manifest
		spec, e = readManifest(root)
		if e == nil {
			e = (deployCLI{spec}).run()
		}
	}
	if e != nil {
		if errors.Is(e, errQuit) {
			note("Wizard closed.")
			return
		}
		if errors.Is(e, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "\n  "+color("Stopped", "1;31")+"  "+e.Error())
		os.Exit(1)
	}
}

func command(ctx context.Context, dir string, args ...string) error {
	c := toolCommand(ctx, args...)
	c.Dir = dir
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Stdin = os.Stdin
	capture := captureDiagnostics(ctx, c)
	err := c.Run()
	capture(err)
	return err
}
func output(ctx context.Context, args ...string) ([]byte, error) {
	c := toolCommand(ctx, args...)
	c.Stderr = os.Stderr
	capture := captureDiagnostics(ctx, c)
	result, err := c.Output()
	capture(err)
	return result, err
}
func atomicWrite(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(name, path)
}
func vault(ctx context.Context, path, pass string) (string, error) {
	b, e := os.ReadFile(path)
	fresh := os.IsNotExist(e)
	if e != nil && !fresh {
		return "", e
	}
	if fresh {
		if ui := wizard(ctx); ui.browser == nil {
			again, e := ui.secret("Confirm vault passphrase:")
			if e != nil {
				return "", e
			}
			if again != pass {
				return "", errors.New("passphrases differ")
			}
		}
		b = make([]byte, 20)
		copy(b, []byte("OCV1"))
		if _, e = rand.Read(b[4:]); e != nil {
			return "", e
		}
	}
	if len(b) < 20 || string(b[:4]) != "OCV1" {
		return "", errors.New("invalid vault; restore backup")
	}
	g, e := vaultCipher(pass, b[4:20])
	if e != nil {
		return "", e
	}
	aad := []byte(path)
	if !fresh {
		if len(b) < 20+g.NonceSize() {
			return "", errors.New("corrupt vault")
		}
		plain, e := g.Open(nil, b[20:20+g.NonceSize()], b[20+g.NonceSize():], aad)
		if e != nil {
			return "", &vaultUnlockError{path: path, kind: "local"}
		}
		defer clear(plain)
		return string(plain), nil
	}
	pulumiPass, e := wizard(ctx).pulumiPassphrase()
	if e != nil {
		return "", e
	}
	nonce := make([]byte, g.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return "", e
	}
	b = append(b, nonce...)
	b = g.Seal(b, nonce, []byte(pulumiPass), aad)
	return pulumiPass, atomicWrite(path, b)
}
func confirm(ctx context.Context, destructive bool, target ...string) error {
	label := "Deploy the previewed changes? [Y/n]"
	if destructive {
		label = "Apply changes that delete or replace resources? [y/N]"
	}
	countdown := defaultCountdownSeconds
	if destructive {
		countdown = 0
	}
	yes, err := wizard(ctx).choose(label, "Apply saved plan", !destructive, countdown, target...)
	if err != nil {
		return err
	}
	if !yes {
		return wizard(ctx).declined("deployment cancelled")
	}
	return nil
}

func (cli deployCLI) build(ctx context.Context, root string, force bool) (string, error) {
	out := filepath.Join(root, cli.spec.BuildDir)
	if e := os.MkdirAll(out, 0700); e != nil {
		return "", e
	}
	unlock, e := operationLock(filepath.Join(out, "build.lock"))
	if e != nil {
		return "", e
	}
	defer unlock()
	if e = cli.prepareBuild(ctx, root, out, force); e != nil {
		return "", e
	}
	buildRoot := cli.spec.buildRoot(root)
	fingerprint, e := buildFingerprint(ctx, buildRoot, cli.spec.BuildPackage)
	if e != nil {
		return "", e
	}

	archive := filepath.Join(out, "lambda.zip")
	marker := archive + ".json"
	var old struct{ Input, Artifact string }
	if b, e := os.ReadFile(marker); e == nil {
		_ = json.Unmarshal(b, &old)
	}
	if b, e := os.ReadFile(archive); e == nil && !force {
		sum := sha256.Sum256(b)
		if old.Input == fingerprint && old.Artifact == hex.EncodeToString(sum[:]) {
			wizard(ctx).note("Build: reusing verified Lambda archive")
			return archive, nil
		}
	}
	temp, e := os.MkdirTemp(out, "build-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(temp)
	binary := filepath.Join(temp, "bootstrap")
	c := exec.CommandContext(ctx, "go", "build", "-trimpath", "-tags", "lambda.norpc", "-o", binary, cli.spec.BuildPackage)
	c.Dir = buildRoot
	c.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0")
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	capture := captureDiagnostics(ctx, c)
	e = c.Run()
	capture(e)
	if e != nil {
		return "", e
	}
	f, e := os.Create(filepath.Join(temp, "lambda.zip"))
	if e != nil {
		return "", e
	}
	z := zip.NewWriter(f)
	header := &zip.FileHeader{Name: "bootstrap", Method: zip.Deflate}
	header.SetMode(0755)
	w, e := z.CreateHeader(header)
	if e != nil {
		return "", e
	}
	b, e := os.ReadFile(binary)
	if e != nil {
		return "", e
	}
	if _, e = w.Write(b); e != nil {
		return "", e
	}
	if e = z.Close(); e != nil {
		return "", e
	}
	if e = f.Close(); e != nil {
		return "", e
	}
	after, e := buildFingerprint(ctx, buildRoot, cli.spec.BuildPackage)
	if e != nil {
		return "", e
	}
	if after != fingerprint {
		return "", errors.New("build inputs changed during compilation; retry")
	}
	b, e = os.ReadFile(f.Name())
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(b)
	if e = atomicWrite(archive, b); e != nil {
		return "", e
	}
	manifest, _ := json.Marshal(struct{ Input, Artifact string }{fingerprint, hex.EncodeToString(sum[:])})
	return archive, atomicWrite(marker, manifest)
}
func (cli deployCLI) run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return cli.runWizard(ctx, os.Args[1:], false)
}

func (cli deployCLI) runWizard(ctx context.Context, args []string, showActions bool) (runErr error) {
	ui := wizard(ctx)
	defer func() {
		var failure *vaultUnlockError
		if ui.browser != nil && errors.As(runErr, &failure) {
			ui.browser.ForgetVault()
		}
	}()
	batch, _ := ctx.Value(teardownBatchKey{}).(*teardownBatch)
	fs := flag.NewFlagSet("infra-deploy", flag.ContinueOnError)
	env := fs.String("environment", "", "isolated environment")
	var discoveryURL, discoveryRegion string
	if cli.spec.Discovery != nil {
		fs.StringVar(&discoveryURL, "discovery-index", os.Getenv("INFRA_DISCOVERY_INDEX_URL"), "HTTPS environment discovery index URL")
		fs.StringVar(&discoveryRegion, "discovery-region", os.Getenv("INFRA_DISCOVERY_INDEX_REGION"), "AWS region hosting the discovery index")
	}
	action := fs.String("action", "", "setup, build, clean-cache, preview, deploy, status, drift, destroy, destroy-all, github-setup, github-teardown, report; domain: configure-domain; shared index: deploy-index, register-index, preview-index, status-index, report-index, destroy-index (default: deploy interactively, preview in CI)")
	profile := fs.String("profile", "", "AWS SSO profile (omit in CI)")
	region := fs.String("region", "", "AWS region")
	account := fs.String("account", "", "expected AWS account")
	backend := fs.String("backend", "", "s3://bucket/dedicated-prefix")
	indexBackend := fs.String("index-backend", "", "S3 state URL for the shared discovery index")
	ci := fs.Bool("non-interactive", false, "complete explicit inputs required")
	var ports portOptions
	fs.IntVar(&ports.temporary, "wizard-port", 0, "one-time browser port (requires --server)")
	fs.IntVar(&ports.reserve, "reserve-port", 0, "save and use this repository's browser port (requires --server)")
	fs.BoolVar(&ports.release, "release-port", false, "release this repository's unused browser port and exit")
	server := fs.Bool("server", false, "open the interactive wizard in a local web browser")
	terminal := fs.Bool("terminal", false, "use the terminal wizard without asking which interface to open")
	noOpen := fs.Bool("no-open", false, "print the browser URL without opening it (requires --server)")
	approve := fs.Bool("approve", false, "explicit apply approval")
	project := fs.String("project", "", "deployment project name (saved after first run)")
	_ = fs.Bool("init-stack", false, "deprecated: stacks are detected automatically")
	exportPath := fs.String("export-settings", "", "export allowlisted nonsecret settings and exit before AWS access")
	importPath := fs.String("import-settings", "", "import compatible nonsecret settings; never import ownership/success")
	workers := fs.Int("workers", 2, "maximum concurrent prerequisite checks (1..8)")
	force := fs.Bool("force-rebuild", false, "ignore build cache")
	reconfigure := fs.Bool("reconfigure", false, "ask for saved settings again")
	adoptLegacy := fs.Bool("adopt-legacy-stack", false, "explicitly review adopting identity metadata for an existing legacy stack")
	refreshReport := fs.Bool("refresh-report", false, "verify report presence with read-only refresh")
	memory := new(int)
	if cli.spec.Memory != 0 {
		memory = fs.Int("memory", cli.spec.Memory, "Lambda memory MB")
	}
	inputs := cli.spec.inputFlags(fs)
	// Keep existing feature inputs named Port backward compatible.
	portAlias := fs.Lookup("port") == nil
	if portAlias {
		fs.IntVar(&ports.temporary, "port", 0, "alias for --wizard-port")
	}
	githubRole := fs.String("github-role", "", "compatible OIDC role ARN; omitted derives a project/environment role")
	githubPolicy := fs.String("github-policy", "", "reviewed least-privilege IAM policy JSON, required to create a role")
	githubSecretVersion := fs.String("github-secret-version", "", "nonsecret rotation identifier; change to redeliver secrets")
	skipGitHub := fs.Bool("skip-github", false, "skip optional GitHub reconciliation for this local run")
	forceReconcile := fs.Bool("force-reconcile", false, "reconcile managed GitHub settings and redeliver the secret")
	githubRepo := fs.String("github-repository", "", "verified repository")
	githubEnv := fs.String("github-environment", "", "GitHub deployment environment")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if os.Getenv("CI") != "" {
		*ci = true
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if ports.release {
		if fs.NFlag() != 1 || *ci {
			return errors.New("use --release-port alone in an interactive checkout")
		}
		_, err := wizardListener(ctx, cli.spec.Repository, ports)
		return err
	}
	var portFlags int
	fs.Visit(func(f *flag.Flag) {
		if (portAlias && f.Name == "port") || f.Name == "wizard-port" || f.Name == "reserve-port" {
			portFlags++
		}
	})
	if portFlags > 0 && (!*server || portFlags != 1 || !validPort(max(ports.temporary, ports.reserve))) {
		return errors.New("use --server with either --wizard-port or --reserve-port and a port from 1024 to 65535")
	}
	if *server && *terminal {
		return errors.New("--server and --terminal cannot be combined")
	}
	if *noOpen && !*server {
		return errors.New("--no-open requires --server")
	}
	if *ci && *server {
		return errors.New("--server requires an interactive run")
	}
	actionExplicit := *action != ""
	*action = defaultAction(*action, *ci)
	if *ci && *action == "deploy" && !*approve {
		return errors.New("noninteractive deploy requires explicit --action deploy --approve")
	}
	if *ci && (*profile != "" || os.Getenv("AWS_PROFILE") != "" || os.Getenv("AWS_DEFAULT_PROFILE") != "") {
		return errors.New("CI must use OIDC/assumed-role credentials, not --profile")
	}

	if *refreshReport && *action != "report" {
		return errors.New("--refresh-report requires --action report")
	}
	allowedActions := map[string]bool{"setup": true, "build": true, "clean-cache": true, "preview": true, "deploy": true, "status": true, "destroy": true, "destroy-all": true, "github-setup": true, "github-teardown": true, "report": true, wizardweb.DriftAction: true}
	if cli.spec.DeploymentRegistry {
		allowedActions["configure-domain"] = true
	}
	if cli.spec.DeploymentRegistry && cli.spec.DiscoveryStack != nil {
		for _, action := range indexActions(sharedIndexRecord{}) {
			allowedActions[action.Value] = true
		}
	}
	if !allowedActions[*action] {
		return errors.New("unknown action")
	}
	if ui.browser == nil && !*ci && !*terminal && !*server && *exportPath == "" &&
		*action != "build" && *action != "clean-cache" {
		serverSpecified := false
		fs.Visit(func(f *flag.Flag) {
			serverSpecified = serverSpecified || f.Name == "server"
		})
		if !serverSpecified {
			web, err := chooseWizardMode(ctx)
			if err != nil {
				return err
			}
			*server = web
		}
	}
	if *server && ui.browser == nil {
		if *env != "" && !cli.spec.validEnvironment(*env) {
			return errors.New("invalid environment (production requires AllowProduction in deploy.json)")
		}
		root, err := os.Getwd()
		if err != nil {
			return err
		}
		var registration *wizardRegistration
		register := func(port int, instanceID string) (func() error, error) {
			var err error
			registration, err = registerWizard(root, cli.spec.Repository, *project, port, instanceID)
			if err != nil {
				return nil, err
			}
			return registration.remove, nil
		}
		var reopen string
		if len(args) == 0 || (len(args) == 1 && (args[0] == "--server" || args[0] == "-server")) {
			var release func()
			reopen, release, err = claimWizard(root, cli.spec.Repository)
			if err != nil {
				return err
			}
			if reopen == "" {
				fmt.Println("Asked the running wizard in this checkout to reopen its browser.")
				return nil
			}
			defer release()
		}
		listener, err := wizardListener(ctx, cli.spec.Repository, ports)
		if err != nil {
			return err
		}
		return wizardweb.Serve(ctx, listener, cli.spec.Title, cli.spec.Repository, !*noOpen, reopen, register, func(ctx context.Context, session *wizardweb.Session, showActions bool) error {
			if !showActions {
				if !cli.spec.DeploymentRegistry {
					home, err := os.UserHomeDir()
					if err != nil {
						return err
					}
					if name := cli.spec.registeredProject(root, filepath.Join(home, ".infra-composer"), *project); name != "" {
						cli.bindGlobalReport(session, root, name)
					}
				}
				session.LoadDeclarationSources(root, cli.owner())
				if idx := cli.spec.DiscoveryStack; idx != nil && idx.standardBuilds != nil {
					loadStandardSources(session, idx)
				}
			}
			session.SetArtifactIconVariants(cli.spec.ArtifactIconVariants)
			session.SetArtifactAttachments(cli.spec.ArtifactAttachments)
			session.SetActionOptions(cli.wizardActionOptions(), "")
			selected := session.Environment()
			if !showActions {
				selected = *env
				if selected == "" {
					report, _ := cli.savedInventory(root, *project, "")
					selected = report.Scope.Environment
				}
			}
			options, err := cli.browserEnvironments(root, *project)
			if err != nil {
				return fmt.Errorf("read saved environments: %w", err)
			}
			selected = session.ConfigureEnvironments(selected, options, cli.spec.DiscoveryStack != nil, func(mode, name string) (wizardweb.EnvironmentTarget, error) {
				return cli.resolveBrowserEnvironment(root, *project, mode, name)
			})
			if !session.IndexSelected() {
				cli.publishSavedInventory(session, root, *project, selected)
			}
			forceIndex := indexAction(*action)
			if cli.hasSharedIndex() && !showActions && !cli.indexWorkspace(root, *project).Index.Ready {
				forceIndex = true
			}
			cli.configureBrowserIndex(session, root, *project, forceIndex)
			ctx = context.WithValue(ctx, wizardRegistrationKey{}, registration)
			ctx = context.WithValue(ctx, wizardKey{}, session)
			if showActions {
				return cli.runWizard(ctx, browserTargetArgs(*project, "", "", *skipGitHub), true)
			}
			ctx = context.WithValue(ctx, browserLaunchEnvironmentKey{}, selected)
			return cli.runWizard(ctx, args, false)
		})
	}
	if showActions {
		operation, err := ui.selectAction(cli.wizardActionOptions())
		if err != nil {
			return err
		}
		*action = operation
		*exportPath, *importPath = "", ""
		*refreshReport, *adoptLegacy, *forceReconcile = false, false, false
	} else if ui.browser != nil && batch == nil && (actionExplicit || *exportPath != "") {
		ui.browser.Action(*action)
	}
	ui.phase("settings", "Configure deployment")
	if ui.browser == nil {
		banner(cli.spec, *action, *env)
	}
	if *action == "clean-cache" {
		ui.phase("prepare", "Clear the build cache")
		root, e := os.Getwd()
		if e != nil {
			return e
		}
		dir := filepath.Join(root, cli.spec.BuildDir)
		if e = os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		unlock, e := operationLock(filepath.Join(dir, "build.lock"))
		if e != nil {
			return e
		}
		defer unlock()
		for _, name := range []string{"lambda.zip", "lambda.zip.json", "prepare.json"} {
			if e = os.Remove(filepath.Join(dir, name)); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		return nil
	}
	if *action == "build" {
		ui.phase("prepare", "Build deployment artifacts")
		root, e := os.Getwd()
		if e != nil {
			return e
		}
		_, e = cli.build(ctx, root, *force)
		return e
	}
	root, e := os.Getwd()
	if e != nil {
		return e
	}
	if cli.spec.DeploymentRegistry {
		name, _, _, err := cli.deploymentPaths(ctx, root, *project, *ci)
		if err != nil {
			return err
		}
		*project = name
		if ui.browser != nil {
			cli.bindGlobalReport(ui.browser, root, name)
			options, err := cli.browserEnvironments(root, name)
			if err != nil {
				return err
			}
			selected := ui.browser.ConfigureEnvironments(ui.browser.Environment(), options, cli.spec.DiscoveryStack != nil,
				func(mode, nameOfEnvironment string) (wizardweb.EnvironmentTarget, error) {
					return cli.resolveBrowserEnvironment(root, name, mode, nameOfEnvironment)
				})
			cli.publishSavedInventory(ui.browser, root, name, selected)
			cli.configureBrowserIndex(ui.browser, root, name, indexAction(*action))
		}
	}
	var vaultPassphrase string
	if batch != nil && batch.vaultPassphrase != "" {
		vaultPassphrase = batch.vaultPassphrase
	} else if *exportPath == "" {
		if *ci && os.Getenv("PULUMI_CONFIG_PASSPHRASE") == "" {
			return errors.New("PULUMI_CONFIG_PASSPHRASE secret required")
		}
		if !*ci {
			if ui.browser != nil {
				legacyHome, err := os.UserConfigDir()
				if err != nil {
					return err
				}
				vaultRoot, legacyVault := root, filepath.Join(legacyHome, "attestra", cli.spec.PulumiProject)
				if cli.spec.DeploymentRegistry {
					home, err := os.UserHomeDir()
					if err != nil {
						return err
					}
					vaultRoot, legacyVault = "", filepath.Join(home, ".infra-composer", *project)
				}
				create, err := newBrowserVault(vaultRoot, legacyVault)
				if err != nil {
					return err
				}
				vaultPassphrase, e = ui.browser.VaultPassphrase(ctx, create)
				if e == nil {
					selected := ui.browser.Environment()
					if cli.spec.validEnvironment(selected) {
						path := filepath.Join(cli.browserDataPath(root, *project), "environments", selected, "credentials.bin")
						if credentials, err := readCredentials(path, vaultPassphrase); err == nil {
							ui.browser.SetPasswordSaved(credentials.savedFields())
						}
					}
				}
			} else {
				vaultPassphrase, e = ui.secret("Local vault passphrase")
			}
			if e != nil {
				return e
			}
			if vaultPassphrase == "" {
				return errors.New("vault passphrase required")
			}
		}
	}
	if cli.spec.DeploymentRegistry && *ci {
		domain, err := readDeploymentDomain(cli.browserDataPath(root, *project))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("load deployment domain: %w", err)
		}
		ctx = context.WithValue(ctx, deploymentDomainKey{}, domain)
	}
	if cli.spec.DeploymentRegistry && !*ci && *exportPath == "" && batch == nil && *action != "configure-domain" {
		configure := (!actionExplicit && !showActions) || requiresIndex(*action) || *action == "deploy-index" || *action == "preview-index"
		vaultPassphrase, e = retryVaultUnlock(ctx, vaultPassphrase, func(pass string) error {
			var err error
			ctx, err = cli.deploymentDomainSession(ctx, root, *project, pass, configure, false)
			return err
		})
		if e != nil {
			return e
		}
	}
	if ui.browser != nil && !showActions && !actionExplicit && *exportPath == "" {
		*action, e = ui.selectAction(cli.wizardActionOptions())
		if e != nil {
			return e
		}
	}
	if *action == "configure-domain" {
		ui.phase("settings", "Configure the deployment domain")
		if *ci {
			return errors.New("configure the deployment domain in an interactive run")
		}
		_, err := retryVaultUnlock(ctx, vaultPassphrase, func(pass string) error {
			_, err := cli.deploymentDomainSession(ctx, root, *project, pass, true, true)
			return err
		})
		return err
	}
	if *action == "destroy-all" {
		return cli.destroyAll(ctx, *project, *indexBackend, vaultPassphrase, *ci)
	}
	if indexAction(*action) {
		if *ci {
			return errors.New("shared index setup requires an interactive run")
		}
		return cli.configureSharedIndex(ctx, root, *project, *indexBackend, *profile, *region, *account, vaultPassphrase, *action)
	}
	if cli.hasSharedIndex() && requiresIndex(*action) && *exportPath == "" {
		if _, err := cli.requireSavedIndex(cli.browserDataPath(root, *project), *project); err != nil {
			if ui.browser != nil {
				cli.configureBrowserIndex(ui.browser, root, *project, true)
			}
			return err
		}
	}
	if *action == "destroy" && *ci {
		return errors.New("interactive teardown confirmation required")
	}
	if ui.browser != nil && !*terminal && *exportPath == "" {
		selected := ui.browser.Environment()
		if selected == "" {
			selected, e = ui.browser.Ask(ctx, wizardweb.Prompt{Kind: "environment", Label: "Choose an environment from the main menu"})
			if e != nil {
				return e
			}
		}
		initial, _ := ctx.Value(browserLaunchEnvironmentKey{}).(string)
		if selected != *env && (*env != "" || (initial != "" && initial != selected)) {
			// Launch-time overrides stay with the initial environment.
			return cli.runWizard(ctx, browserTargetArgs(*project, selected, *action, *skipGitHub), false)
		}
		*env = selected
	}
	if ui.browser == nil && !*ci && *env == "" && (*action == "destroy" || *action == "github-teardown") {
		*env, e = ui.input("Environment to remove (dev, qa, or custom)", "", "")
		if e != nil {
			return e
		}
		if *env == "" {
			return errors.New("select an environment to remove")
		}
	}
	if *ci && *action == "github-setup" {
		return errors.New("GitHub setup requires interactive review")
	}
	projectName, local, central, e := cli.projectPaths(ctx, root, *project, *ci)
	if e != nil {
		return e
	}
	if ui.browser != nil && !cli.spec.DeploymentRegistry {
		cli.bindGlobalReport(ui.browser, root, projectName)
	}
	// A reviewed browser batch holds the workspace lock across all its targets.
	if batch == nil {
		workspaceUnlock, err := operationLock(filepath.Join(local, "workspace.lock"))
		if err != nil {
			return err
		}
		defer workspaceUnlock()
	} else if *action != "destroy" || projectName != batch.project || local != batch.workspace {
		return errors.New("operation is outside the approved teardown scope")
	}
	if cli.hasSharedIndex() && requiresIndex(*action) && *exportPath == "" {
		if err := cli.checkIndexPrerequisite(ctx, root, central, projectName, vaultPassphrase, *ci); err != nil {
			return err
		}
	}
	teardownProgress(ctx, 0.05, "Checking target settings")
	ui.detail("Project", projectName)
	var projectFlags struct {
		Version     int
		Environment string
	}
	projectFlagsPath := filepath.Join(local, "flags.json")
	if b, err := os.ReadFile(projectFlagsPath); err == nil {
		if json.Unmarshal(b, &projectFlags) != nil || projectFlags.Version > 1 {
			return errors.New("invalid .deploy/flags.json")
		}
		if *env == "" {
			*env = projectFlags.Environment
		}
	}

	if *env == "" {
		if *ci {
			return errors.New("--environment required")
		}
		names := []string{"dev", "qa"}
		if cli.spec.AllowProduction {
			names = append(names, "prod")
		}
		if entries, err := os.ReadDir(filepath.Join(central, "environments")); err == nil {
			for _, entry := range entries {
				if entry.IsDir() && entry.Name() != "dev" && entry.Name() != "qa" {
					names = append(names, entry.Name())
				}
			}
		}
		*env = ui.prompt("Environment ("+strings.Join(names, ", ")+", or custom name)", "dev")
	}
	if !cli.spec.validEnvironment(*env) {
		return errors.New("invalid environment (production requires AllowProduction in deploy.json)")
	}
	if _, e = os.Stat(filepath.Join(cli.spec.buildRoot(root), "go.mod")); e != nil {
		return errors.New("run from repository root or use deploy launcher")
	}
	private := filepath.Join(central, "environments", *env)
	localEnv := filepath.Join(local, "environments", *env)
	if localEnv != private {
		if e = privateDirectory(localEnv); e != nil {
			return e
		}
	}
	if e = privateDirectory(private); e != nil {
		return e
	}
	unlockEnvironment, e := operationLock(filepath.Join(private, "operation.lock"))
	if e != nil {
		return e
	}
	defer unlockEnvironment()
	if cli.spec.Memory != 0 && *action != wizardweb.DriftAction {
		var deploymentFlags struct{ Version, Memory int }
		memoryExplicit := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "memory" {
				memoryExplicit = true
			}
		})
		if *ci && !memoryExplicit {
			return errors.New("--memory required in CI; do not infer reviewed deployment configuration")
		}
		deploymentFlagsPath := filepath.Join(private, "flags.json")
		if b, err := os.ReadFile(deploymentFlagsPath); err == nil {
			if json.Unmarshal(b, &deploymentFlags) != nil || deploymentFlags.Version > 1 {
				return errors.New("invalid deployment flags")
			}
			if !memoryExplicit && deploymentFlags.Memory >= 128 && deploymentFlags.Memory <= 10240 {
				*memory = deploymentFlags.Memory
			}
		}
		if *memory < 128 || *memory > 10240 {
			return errors.New("memory must be 128..10240 MB")
		}
	}
	saved := Settings{Version: 1, Environment: *env}
	path := filepath.Join(private, "settings.json")
	legacyHome, _ := os.UserConfigDir()
	legacy := filepath.Join(legacyHome, "attestra", cli.spec.PulumiProject, *env)
	if _, err := os.Stat(path); os.IsNotExist(err) && projectName == cli.spec.PulumiProject {
		if previous, err := os.ReadFile(filepath.Join(legacy, "settings.json")); err == nil {
			if e = atomicWrite(path, previous); e != nil {
				return e
			}
			ui.note("Imported previous deployment settings")
		}
	}

	if b, e := os.ReadFile(path); e == nil {
		if json.Unmarshal(b, &saved) != nil || saved.Version != 1 || saved.Environment != *env {
			return errors.New("invalid settings")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if batch != nil && (batch.targets[*env].Environment == "" || batch.targets[*env] != saved) {
		return errors.New("saved environment changed after teardown review")
	}
	// The selected environment may differ from the last saved default. Replace
	// the early workspace snapshot before asking for cloud credentials.
	cli.publishSavedInventory(ui.browser, root, projectName, *env)
	if *exportPath != "" {
		if saved.Account == "" {
			return errors.New("no saved settings to export")
		}
		return exportSettings(*exportPath, projectName, saved)
	}
	var credentials, submittedCredentials providerCredentials
	credentialPath := filepath.Join(localEnv, "credentials.bin")
	sharedCredentials := cli.spec.DeploymentDomain
	if !*ci {
		vaultPath := filepath.Join(localEnv, "vault.bin")
		if *action == wizardweb.DriftAction {
			if _, err := os.Stat(vaultPath); err != nil {
				return errors.New("drift check requires the existing deployment vault")
			}
		}
		legacyVault := ""
		if projectName == cli.spec.PulumiProject {
			legacyVault = filepath.Join(legacy, "vault.bin")
		}
		pass, err := loadProjectVault(ctx, vaultPath, legacyVault, vaultPassphrase)
		if err == nil {
			if sharedCredentials {
				credentials, err = readDeploymentCredentials(central, localEnv, vaultPassphrase)
			} else {
				credentials, err = readCredentials(credentialPath, vaultPassphrase)
			}
		}
		if err != nil {
			if ui.browser != nil {
				ui.browser.ForgetVault()
			}
			return err
		}
		if sharedCredentials {
			credentials = mergeCredentials(credentials, credentialsFrom(ctx))
		} else {
			// Optional domains supply defaults. An environment can still use
			// its existing credential for a project-specific hostname.
			credentials = mergeCredentials(credentialsFrom(ctx), credentials)
		}
		submittedCredentials = credentials
		if sharedCredentials {
			credentialPath = filepath.Join(central, "credentials.bin")
		}
		restorePassphrase, err := setRunEnv("PULUMI_CONFIG_PASSPHRASE", pass)
		if err != nil {
			return err
		}
		defer restorePassphrase()
		if ui.browser != nil {
			ui.browser.Protect(pass, credentials.Cloudflare, credentials.GitHub)
			ui.browser.SetPasswordSaved(credentials.savedFields())
		}
	}
	if *action == wizardweb.DriftAction {
		if e = verifySavedTarget(saved, *account, *region, *backend); e != nil {
			return e
		}
		ctx = context.WithValue(ctx, credentialsKey{}, credentials)
		return cli.checkDrift(ctx, root, private, projectName, saved, *ci, *workers)
	}
	if *importPath != "" {
		imported, err := importSettings(*importPath, projectName, *env)
		if err != nil {
			return err
		}
		if err = verifySavedTarget(saved, imported.Account, imported.Region, imported.Backend); err != nil {
			return err
		}
		saved = imported
		ui.note("Using compatible imported nonsecret settings; remote discovery remains required")
	}
	if e = verifySavedTarget(saved, *account, *region, *backend); e != nil {
		return e
	}

	needsInputs := *action == "setup" || *action == "preview" || *action == "deploy" || *action == "github-setup"
	canCreateBucket := *action == "setup" || *action == "preview" || *action == "deploy"
	if !*ci {
		if *account == "" {
			*account = saved.Account
		}
		if *backend == "" {
			*backend = saved.Backend
			if *backend == "" && cli.spec.DeploymentRegistry && cli.spec.DiscoveryStack != nil {
				if index, err := cli.savedSharedIndex(central, projectName); err == nil {
					*backend = index.Backend
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	options := githubOptions{target: cli.spec, Root: root, Role: *githubRole, Repository: *githubRepo, Environment: *githubEnv, Project: projectName, Policy: *githubPolicy, SecretVersion: *githubSecretVersion, Force: *forceReconcile, Private: private}
	var reconcile bool
	offeredGitHub := !*ci && (*action == "github-setup" || (cli.spec.GitHub.Prompt && !*skipGitHub && (*action == "setup" || *action == "deploy")))
	var profiles []wizardweb.Option
	var profileListError error
	var who awsIdentity
	profileDefault := ""
	if !*ci && batch == nil {
		profiles, profileListError = listAWSProfiles(ctx)
		if profileListError != nil && ui.browser == nil {
			return profileListError
		}
		profileDefault = defaultAWSProfile(profiles)
		if profileDefault == "" && ui.browser == nil {
			return errors.New("no AWS profiles; run aws configure sso first")
		}
	}

	inputs.bindDomain(domainFrom(ctx))
	if batch != nil {
		*profile, *region, *account, *backend = saved.Profile, saved.Region, saved.Account, saved.Backend
		who, _, e = checkConnection(ctx, root, saved, false, *workers, true)
		if e != nil {
			return e
		}
	} else if ui.browser != nil && !*ci {
		form := deploymentForm{
			project: projectName, action: *action, root: root, saved: saved, profiles: profiles, canConfigureSSO: profileSetupTerminal(),
			target:          Settings{Version: 1, Environment: *env, Profile: *profile, Region: *region, Account: *account, Backend: *backend},
			canCreateBucket: canCreateBucket, memory: *memory, hasMemory: cli.spec.Memory != 0,
			credentials: credentials, vaultCredentials: credentials,
			pulumiProject: cli.spec.PulumiProject, stack: cli.spec.stackName(projectName, *env), private: private,
			domainFields: cli.domainFields(root, projectName, *env, false),
		}
		if form.target.Profile == "" {
			form.target.Profile = profileDefault
			for _, option := range profiles {
				if option.Value == saved.Profile {
					form.target.Profile = saved.Profile
					break
				}
			}
		}
		if form.target.Region == "" {
			form.target.Region = saved.Region
			if form.target.Region == "" {
				form.target.Region = "us-east-2"
			}
		}
		if *account == "" {
			form.target.Account = "auto"
		}
		if *backend == "" && canCreateBucket {
			form.target.Backend = "new"
		}
		if needsInputs {
			form.inputs = inputs
			form.defaults, e = inputs.defaults(cli.spec.InputsFile, private)
			if e != nil {
				return e
			}
		}
		if offeredGitHub {
			previous, err := readGitHubSettings(private)
			if err != nil {
				return err
			}
			github := options
			github.fillDefaults(previous, *env)
			form.github = &github
			form.configureGitHub = previous.Repository != "" || *reconfigure
		}
		var initialIssues map[string]string
		if profileListError != nil {
			initialIssues = map[string]string{"profile": profileListError.Error()}
		}
		if e = form.collect(ctx, initialIssues, func(target Settings) (string, error) {
			var field string
			var err error
			who, field, err = checkConnection(ctx, root, target, false, *workers, target.Backend != "new")
			return field, err
		}); e != nil {
			return e
		}
		*profile, *region, *account, *backend = form.target.Profile, form.target.Region, form.target.Account, form.target.Backend
		*memory, reconcile = form.memory, form.configureGitHub
		inputs = form.inputs
		submittedCredentials = form.credentials
		if form.github != nil {
			options = *form.github
		}
	} else {
		choose := func(v *string, prior, label, def string) error {
			if *v != "" {
				return nil
			}
			if !*ci && prior != "" && !*reconfigure {
				*v = prior
				ui.note(label + ": using saved setting")
				return nil
			}
			if *ci {
				return fmt.Errorf("%s required in CI", label)
			}
			if prior != "" {
				def = prior
			}
			*v = ui.prompt(label, def)
			return nil
		}
		if !*ci {
			if e = choose(profile, saved.Profile, "AWS SSO profile", profileDefault); e != nil {
				return e
			}
		}
		for _, v := range []struct {
			p               *string
			old, label, def string
		}{{region, saved.Region, "region", "us-east-2"}} {
			if e = choose(v.p, v.old, v.label, v.def); e != nil {
				return e
			}
		}
		if !*ci {
			if *backend == "" {
				def := ""
				label := "S3 state URL (s3://bucket/prefix)"
				if canCreateBucket {
					def = "new"
					label = "S3 state URL (s3://bucket/prefix or new)"
				}
				for {
					*backend = ui.prompt(label, def)
					if validBackend(*backend) || (canCreateBucket && *backend == "new") {
						break
					}
					ui.note("Enter an S3 state URL with a bucket and a prefix.")
				}
			}
			if offeredGitHub {
				reconcile, e = options.collectGitHub(ctx, *env, *action == "github-setup" || *reconfigure)
				if e != nil {
					return e
				}
			}
		}
		if needsInputs {
			if e = inputs.collect(ctx, cli.spec.InputsFile, private, *env, *ci, *reconfigure, ui.input); e != nil {
				return e
			}
		}
		if !*ci {
			regionField := textReviewField(ctx, "AWS region", region, "", validRegion)
			accountField := textReviewField(ctx, "AWS account", account, "auto", func(s string) bool {
				return s == "auto" || pattern(`^\d{12}$`, s)
			})
			stateField := textReviewField(ctx, "S3 state URL", backend, "", func(s string) bool {
				return validBackend(s) || (canCreateBucket && s == "new")
			})
			if saved.Account != "" {
				// These values identify the existing stack.
				regionField.edit, accountField.edit, stateField.edit = nil, nil, nil
			}
			rows := []reviewField{
				{label: "Project", value: func() string { return projectName }},
				{label: "Environment", value: func() string { return *env }},
				{label: "Action", value: func() string { return *action }},
				textReviewField(ctx, "AWS SSO profile", profile, "", func(s string) bool {
					return validInput("text", s)
				}),
				regionField, accountField, stateField,
			}
			if offeredGitHub && !reconcile {
				rows = append(rows, reviewField{label: "GitHub setup", value: func() string { return "Skip" }})
			}
			if cli.spec.Memory != 0 {
				memoryValue := fmt.Sprint(*memory)
				rows = append(rows, textReviewField(ctx, "Lambda memory (MB)", &memoryValue, "", func(s string) bool {
					n, err := strconv.Atoi(s)
					if err == nil && n >= 128 && n <= 10240 {
						*memory = n
						return true
					}
					return false
				}))
			}
			if reconcile {
				rows = append(rows, options.reviewGitHub(ctx)...)
			}
			if needsInputs {
				rows = append(rows, inputs.reviewFields(ctx, *env)...)
			}
			if e = reviewSettings(ctx, rows); e != nil {
				return e
			}
		}
	}
	if !*ci {
		inputs.showDNSGuidance(ctx)
		if *account == "auto" {
			*account = ""
		}
	}
	if !validRegion(*region) {
		return errors.New("valid region required")
	}
	if *ci && (*account == "" || *backend == "") {
		return errors.New("--account and --backend required in CI")
	}
	if *account != "" && !pattern(`^\d{12}$`, *account) {
		return errors.New("valid AWS account required")
	}
	newBucket := !*ci && canCreateBucket && *backend == "new"
	if !newBucket && !validBackend(*backend) {
		return errors.New("valid S3 state location required")
	}
	if e = verifySavedTarget(saved, *account, *region, *backend); e != nil {
		return e
	}
	if ui.browser == nil {
		who, _, e = checkConnection(ctx, root, Settings{Profile: *profile, Region: *region, Account: *account}, *ci, *workers, false)
		if e != nil {
			return e
		}
	}
	teardownProgress(ctx, 0.1, "Verify cloud access")
	ui.phase("connect", "Verify cloud access")
	restoreConnection, e := connectionEnv(*profile, *region, *ci)
	if e != nil {
		return e
	}
	defer restoreConnection()
	*account = who.Account
	ui.heading("AWS account")
	ui.detail("Account", *account)
	ui.detail("Identity", who.Arn)
	ui.detail("Region", *region)
	ui.detail("Environment", *env)
	ui.detail("Stack", cli.spec.stackName(projectName, *env))

	if !*ci && batch == nil {
		countdown := defaultCountdownSeconds
		if *action == "destroy" || *action == "github-teardown" {
			countdown = 0
		}
		yes, err := ui.choose("Proceed with this AWS account? [Y/n]", "Use this AWS account", true, countdown, "Account "+*account, "Region "+*region, "Stack "+cli.spec.stackName(projectName, *env))
		if err != nil {
			return err
		}
		if !yes {
			return ui.declined("account selection cancelled")
		}
	}
	if submittedCredentials != credentials {
		if err := saveCredentials(credentialPath, vaultPassphrase, submittedCredentials); err != nil {
			return fmt.Errorf("save provider credentials: %w", err)
		}
		if ui.browser != nil {
			ui.browser.SetPasswordSaved(submittedCredentials.savedFields())
			if sharedCredentials {
				ui.browser.SetCommonPasswordSaved(submittedCredentials.savedFields())
			}
		}
	}
	vaultPassphrase = ""
	ctx = context.WithValue(ctx, credentialsKey{}, submittedCredentials)
	if *action == "github-teardown" {
		return teardownGitHub(ctx, cli.spec, private, projectName, *env, *account)
	}
	if newBucket {
		name, err := bootstrapBucket(ctx, private, *account, *region, cli.spec.BucketPrefix)
		if err != nil {
			return err
		}
		*backend = "s3://" + name + "/infra-composer/" + projectName
	}
	teardownProgress(ctx, 0.2, "Verify deployment state")
	ui.phase("prepare", "Verify deployment state")
	ui.heading("Deployment state")
	ui.detail("S3 location", *backend)

	if ui.browser == nil || newBucket {
		if e = verifyStateBucket(ctx, root, *backend, *account, *region); e != nil {
			return e
		}
	}
	bucket, _, _ := strings.Cut(strings.TrimPrefix(*backend, "s3://"), "/")
	// Recover a legacy bootstrap receipt only when it matches the verified target.
	if _, err := os.Stat(filepath.Join(private, "state-bucket.json")); os.IsNotExist(err) && projectName == cli.spec.PulumiProject && (*action == "setup" || *action == "preview" || *action == "deploy") {
		if prior, err := os.ReadFile(filepath.Join(legacy, "state-bucket.json")); err == nil {
			var r bucketReceipt
			if json.Unmarshal(prior, &r) == nil && r.Created && r.Name == bucket && r.Account == *account && r.Region == *region {
				if e = atomicWrite(filepath.Join(private, "state-bucket.json"), prior); e != nil {
					return e
				}
			}
		}
	}
	// Only annotate a state bucket this wizard actually bootstrapped; preserve shared bucket ownership.
	if receiptBytes, err := os.ReadFile(filepath.Join(private, "state-bucket.json")); err == nil {
		var receipt bucketReceipt
		if json.Unmarshal(receiptBytes, &receipt) != nil {
			return errors.New("invalid state bucket receipt")
		}
		if (*action == "setup" || *action == "preview" || *action == "deploy") && receipt.Created && receipt.Name == bucket && receipt.Account == *account && receipt.Region == *region {
			if e = tagManagedStateBucket(ctx, bucket, *account, projectName, *env, cli.owner()); e != nil {
				return e
			}
		}
	}
	b, _ := json.MarshalIndent(Settings{1, *env, *profile, *region, *account, *backend}, "", "  ")
	if e = atomicWrite(path, b); e != nil {
		return e
	}
	if localEnv != private {
		if e = atomicWrite(filepath.Join(localEnv, "settings.json"), b); e != nil {
			return e
		}

	}

	dir := filepath.Join(root, cli.spec.PulumiDir)
	stack := cli.spec.stackName(projectName, *env)
	if cli.spec.DeploymentRegistry {
		ctx = withPulumiTarget(ctx, *backend, filepath.Join(private, "Pulumi.yaml"))
	}
	var activeFeatureReport *featureReport
	if *action == "deploy" {
		started := time.Now().UTC()
		target := Settings{1, *env, *profile, *region, *account, *backend}
		defer func() {
			if activeFeatureReport != nil {
				return
			}
			if err := cli.saveEarlyDeploymentFailure(ctx, root, dir, stack, local, target, started, runErr); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("failed deployment report could not be saved: %w", err))
			}
		}()
	}

	projectFlags.Version = 1
	projectFlags.Environment = *env
	flagsBytes, _ := json.MarshalIndent(projectFlags, "", "  ")
	if e = atomicWrite(projectFlagsPath, flagsBytes); e != nil {
		return e
	}
	if cli.spec.Memory != 0 {
		flags, _ := json.MarshalIndent(struct{ Version, Memory int }{1, *memory}, "", "  ")
		for _, dir := range []string{private, localEnv} {
			if e = atomicWrite(filepath.Join(dir, "flags.json"), flags); e != nil {
				return e
			}
		}
	}
	if needsInputs {
		if e = inputs.save(cli.spec.InputsFile, private); e != nil {
			return e
		}
	}
	if reconcile {
		ui.phase("prepare", "Prepare GitHub deployment")
		options.Settings = Settings{1, *env, *profile, *region, *account, *backend}
		options.variables = inputs.githubVariables()
		if e = options.applyGitHub(ctx); e != nil {
			return e
		}
	} else if offeredGitHub {
		if e = atomicWrite(filepath.Join(private, "github-skipped"), []byte("skipped\n")); e != nil {
			return e
		}
	}
	if *action == "github-setup" {
		return nil
	}

	teardownProgress(ctx, 0.3, "Prepare the Pulumi stack")
	ui.phase("prepare", "Prepare the Pulumi stack")
	if e = command(ctx, dir, "pulumi", "login", *backend, "--non-interactive"); e != nil {
		return e
	}
	if e = cli.ensureStack(ctx, dir, stack, filepath.Join(private, "stack.json"), stackRecord{Account: *account, Region: *region, Backend: *backend}, *action == "setup" || *action == "preview" || *action == "deploy",
		func(args ...string) error { return command(ctx, dir, append([]string{"pulumi"}, args...)...) },
		func() ([]byte, error) {
			return outputIn(ctx, dir, "pulumi", "stack", "ls", "--json", "--non-interactive")
		}); e != nil {
		return e
	}

	if cli.spec.DeploymentRegistry {
		if err := saveInitialPulumiConfig(dir, private, stack); err != nil {
			return err
		}
	}

	// Restore authoritative encrypted configuration before setting nonsecret values.
	if e = restoreStackConfig(func() ([]byte, error) {
		cmd := toolCommand(ctx, "pulumi", "config", "refresh", "--force", "--stack", stack, "--non-interactive")
		cmd.Dir = dir
		return cmd.CombinedOutput()
	}); e != nil {
		return e
	}
	if cli.spec.StackIdentity {
		stateBytes, e := outputIn(ctx, dir, "pulumi", "stack", "export", "--stack", stack)
		if e != nil {
			return e
		}
		if *adoptLegacy {
			if *ci {
				return errors.New("legacy identity adoption requires interactive review")
			}
			if e = ui.deliberate("Type the stack name after verifying its original ownership", stack); e != nil {
				return e
			}
		}
		e = verifyStackIdentity(stateBytes, projectName, *env, *adoptLegacy)
		clear(stateBytes)
		if e != nil {
			return e
		}
	}
	if *action == "report" || *action == "preview" || *action == "deploy" {
		attempt := cli.newFeatureReport(ctx, root, dir, stack, private, local, Settings{1, *env, *profile, *region, *account, *backend}, projectName, *action)
		if *action == "report" {
			ui.phase("prepare", "Generate environment artifact report")
			if err := attempt.finish(ctx, nil, *refreshReport); err != nil {
				return err
			}
			attempt.publish(ctx)
			return nil
		}
		eventFile, err := os.CreateTemp(private, "preview-events-*.json")
		if err != nil {
			return err
		}
		attempt.previewLog = eventFile.Name()
		eventFile.Close()
		defer func() {
			if err := attempt.finish(ctx, runErr, attempt.applied); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("feature report could not be saved: %w", err))
			}
			attempt.publish(ctx)
		}()
		activeFeatureReport = attempt
		attempt.publish(ctx)

	}
	if *action == "status" {
		ui.phase("prepare", "Read stack outputs")
		raw, e := outputIn(ctx, dir, "pulumi", "stack", "output", "--stack", stack, "--json")
		if e != nil {
			return e
		}
		safe, e := safeOutputs(raw, cli.spec.Outputs)
		if e != nil {
			return e
		}
		ui.result(string(safe))
		return nil
	}
	var index *discoveryClient
	if cli.spec.DeploymentRegistry && cli.spec.Discovery != nil && (*action == "deploy" || *action == "destroy") {
		shared, err := cli.savedSharedIndex(central, projectName)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && shared.URL != "" {
			if shared.Account != *account || (discoveryURL != "" && discoveryURL != shared.URL) ||
				(discoveryRegion != "" && discoveryRegion != shared.Region) {
				return errors.New("discovery target differs from this deployment’s saved shared index")
			}
			discoveryURL, discoveryRegion = shared.URL, shared.Region
		} else if *action == "deploy" {
			return errors.New("deploy or register the shared discovery index before deploying an environment")
		}
	}
	if cli.spec.Discovery != nil && (*action == "deploy" || *action == "destroy") {
		index, e = openDiscovery(ctx, private, *env, discoveryURL, discoveryRegion, *region)
		if e != nil {
			return e
		}
	}
	if *action == "destroy" {
		teardown, err := inspectStackTeardown(ctx, dir, cli.spec.PulumiProject, stack)
		if err != nil {
			return err
		}
		ctx, err = teardown.withDNSCredentials(ctx, "Environment")
		if err != nil {
			return err
		}
		ui.heading("Destroy this stack?")
		ui.detail("Stack", stack)
		ui.note("This clears Pulumi protection and permanently removes resources managed by this stack.")
		switch {
		case ui.browser != nil && batch == nil:
			target := wizardweb.TeardownTarget{
				Scope: "environment", Title: "Remove environment " + *env, Name: projectName + " / " + *env,
				Targets: []string{fmt.Sprintf("%s · AWS %s · %s", stack, *account, *region)},
				Effects: []string{"Composer will clear Pulumi protection and permanently delete resources managed by this stack."},
				Intent:  "I want to remove this environment", Final: "Remove this environment", Type: stack,
			}
			if index != nil {
				target.Effects = append(target.Effects, "Composer will retire this environment from discovery before deleting its stack resources.")
			}
			if err := ui.browser.ConfirmTeardown(ctx, target); err != nil {
				return err
			}
		case ui.browser == nil:
			if err := ui.deliberate("Type the stack name to destroy", stack); err != nil {
				return err
			}
		}
		teardownProgress(ctx, 0.4, "Destroy the confirmed stack")
		ui.phase("apply", "Destroy the confirmed stack")
		if index != nil {
			revision, err := index.begin(ctx, private)
			if err != nil {
				return err
			}
			if _, err := index.change(ctx, discovery.Change{Operation: "retire", Revision: revision}); err != nil {
				return fmt.Errorf("discovery retirement failed: %w", err)
			}
		}
		teardownProgress(ctx, 0.5, "Preparing resources for teardown")
		if err := cli.destroyWithReport(ctx, root, dir, stack, private, local, Settings{1, *env, *profile, *region, *account, *backend}, teardown, func(args ...string) error {
			return command(ctx, dir, append([]string{"pulumi"}, args...)...)
		}); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(private, "applied.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stack destroyed, but its deployment receipt could not be removed: %w", err)
		}
		if cli.spec.DeploymentRegistry {
			if err := os.Remove(filepath.Join(private, "discovery.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("stack destroyed, but its discovery receipt could not be removed: %w", err)
			}
		}
		return nil
	}

	if *action != "preview" && *action != "deploy" && *action != "setup" {
		return errors.New("unknown action")
	}
	if e = cli.spec.setMissingConfig(ctx, dir, stack); e != nil {
		return e
	}
	ui.phase("prepare", "Build deployment artifacts")
	ui.heading("Build deployment artifacts")
	archive, e := cli.build(ctx, root, *force)
	if e != nil {
		return e
	}
	config := [][2]string{{"aws:region", *region}, {"archive", archive}}
	domainConfig, err := cli.domainConfig(ctx, projectName, *env)
	if err != nil {
		return err
	}
	config = append(config, domainConfig...)
	if err := cli.setOwnershipTags(ctx, *env, false, func(args ...string) error {
		return command(ctx, dir, append([]string{"pulumi"}, args...)...)
	}, stack); err != nil {
		return err
	}
	if cli.spec.Memory != 0 {
		config = append(config, [2]string{"memory", fmt.Sprint(*memory)})
	}
	if cli.spec.StackIdentity {
		config = append(config, [2]string{"deploymentProject", projectName}, [2]string{"deploymentEnvironment", *env})
	}
	for _, field := range inputs {
		config = append(config, [2]string{strings.ToLower(field.spec.Name), field.value})
	}
	for _, pair := range config {
		if e = command(ctx, dir, "pulumi", "config", "set", "--stack", stack, "--non-interactive", "--", pair[0], pair[1]); e != nil {
			return e
		}
	}
	if *action == "setup" {
		return nil
	}
	plan := filepath.Join(private, "plan.json")
	defer os.Remove(plan)
	artifactUnlock, e := operationLock(filepath.Join(filepath.Dir(archive), "build.lock"))
	if e != nil {
		return e
	}
	defer artifactUnlock()
	archiveBytes, e := os.ReadFile(archive)
	if e != nil {
		return e
	}
	approvedArchive := sha256.Sum256(archiveBytes)
	approvedInputs, e := cli.deploymentDigest(ctx, root)
	if e != nil {
		return e
	}
	ui.phase("preview", "Preview changes with Pulumi")
	ui.heading("Preview changes")
	if e = command(ctx, dir, cli.previewArgs(stack, plan, activeFeatureReport.previewLog)...); e != nil {
		activeFeatureReport.diagnostic(ctx, "preview_failed", "Preview changes with Pulumi", e)
		return e
	}
	planBytes, e := os.ReadFile(plan)
	if e != nil {
		return e
	}
	if err := activeFeatureReport.preview(ctx, planBytes); err != nil {
		return err
	}
	if *action == "preview" {
		return nil
	}
	destructive, e := destructivePlan(planBytes)
	if e != nil {
		return e
	}
	ui.heading("Previewed target")
	for _, pair := range [][2]string{{"Project", projectName}, {"Account", *account}, {"Region", *region}, {"Environment", *env}, {"Stack", stack}, {"Backend", *backend}, {"Saved plan", plan}} {
		ui.detail(pair[0], pair[1])
	}
	if destructive {
		ui.heading("This plan includes deletion or replacement")
	}

	if *ci {
		if destructive {
			return errors.New("destructive plan requires separate operator review")
		}
		if !*approve {
			return errors.New("--approve required for noninteractive deploy")
		}
	} else if destructive && ui.browser == nil {
		if e = ui.deliberate("Type the stack name to approve deletion/replacement", stack); e != nil {
			return e
		}
	} else {
		if e = confirm(ctx, destructive, "Account "+*account, "Region "+*region, "Stack "+stack); e != nil {
			return e
		}
	}
	if current, err := os.ReadFile(plan); err != nil || sha256.Sum256(current) != sha256.Sum256(planBytes) {
		return errors.New("saved plan changed after approval; preview again")
	}
	if current, err := os.ReadFile(archive); err != nil || sha256.Sum256(current) != approvedArchive {
		return errors.New("artifact changed after preview; preview again")
	}
	if current, err := cli.deploymentDigest(ctx, root); err != nil || current != approvedInputs {
		return errors.New("deployment inputs or prepared artifacts changed after preview; preview again")
	}
	var revision int64
	if index != nil {
		revision, e = index.begin(ctx, private)
		if e != nil {
			return e
		}
	}
	activeFeatureReport.applied = true
	ui.phase("apply", "Apply the saved plan")
	ui.heading("Apply previewed changes")
	if e = command(ctx, dir, "pulumi", "up", "--stack", stack, "--plan", plan, "--yes", "--non-interactive"); e != nil {
		return e
	}
	activeFeatureReport.applyCompleted = true
	outputs, e := outputIn(ctx, dir, "pulumi", "stack", "output", "--stack", stack, "--json")
	if e != nil {
		return e
	}
	outputs, e = safeOutputs(outputs, cli.spec.Outputs)
	if e != nil {
		return e
	}
	if e = atomicWrite(filepath.Join(private, "outputs.json"), outputs); e != nil {
		return e
	}
	success, _ := json.Marshal(deploymentReceipt{1, projectName, *env, *account, *region, *backend, stack, canonicalHash(json.RawMessage(planBytes)), time.Now().UTC()})
	if e = atomicWrite(filepath.Join(private, "applied.json"), success); e != nil {
		return e
	}
	if cli.spec.HealthCheck != nil {
		connection, err := cli.spec.HealthCheck.fromOutputs(outputs)
		if err != nil {
			return fmt.Errorf("stack applied, readiness failed: %w", err)
		}
		client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if err := cli.spec.HealthCheck.ready(ctx, client, connection); err != nil {
			check := cli.spec.HealthCheck
			activeFeatureReport.pendingCheck = &historyURLCheck{URL: strings.TrimRight(connection.APIURL, "/") + check.ProbePath, Method: check.ProbeMethod, Expected: check.ProbeStatus}
			if index != nil {
				activeFeatureReport.warn("discovery_publication_skipped")
			}
			return activeFeatureReport.pendingCheck.unverified(fmt.Errorf("stack applied, readiness failed: %w", err))
		}
	}
	if index != nil {
		ui.phase("apply", "Verify environment readiness")
		ui.heading("Verify environment readiness")
		connection, err := cli.spec.Discovery.fromOutputs(outputs)
		if err != nil {
			activeFeatureReport.warn("discovery_publication_skipped")
			activeFeatureReport.diagnostic(ctx, "discovery_publication_skipped", "discovery publication skipped", err)
			return fmt.Errorf("stack applied, discovery publication skipped: %w", err)
		}
		probe := cli.spec.Discovery
		readinessErr := probe.ready(ctx, index.http, connection)
		observation := healthObservation{URL: strings.TrimRight(connection.APIURL, "/") + probe.ProbePath, Method: probe.ProbeMethod, Expected: probe.ProbeStatus, At: time.Now().UTC(), Passed: readinessErr == nil}
		if err := saveDeploymentJSON(filepath.Join(private, "endpoint-check.json"), observation); err != nil {
			activeFeatureReport.warn("endpoint_observation_save_failed")
			activeFeatureReport.diagnostic(ctx, "endpoint_observation_save_failed", "endpoint observation save failed", err)
		}
		if err := readinessErr; err != nil {
			activeFeatureReport.pendingCheck = &historyURLCheck{URL: observation.URL, Method: probe.ProbeMethod, Expected: probe.ProbeStatus}
			activeFeatureReport.warn("discovery_publication_skipped")
			activeFeatureReport.diagnostic(ctx, "discovery_publication_skipped", "discovery publication skipped", err)
			return activeFeatureReport.pendingCheck.unverified(fmt.Errorf("stack applied, discovery publication skipped: %w", err))
		}
		ui.phase("apply", "Publish environment discovery")
		ui.heading("Publish environment discovery")
		if _, err := index.change(ctx, discovery.Change{Operation: "publish", Revision: revision, Configuration: &connection}); err != nil {
			activeFeatureReport.warn("discovery_publication_failed")
			activeFeatureReport.diagnostic(ctx, "discovery_publication_failed", "discovery publication failed", err)
			return fmt.Errorf("stack applied, discovery publication failed: %w", err)
		}
		if err := saveDeploymentJSON(filepath.Join(private, "published-revision.json"), struct {
			Revision int64
			At       time.Time
		}{revision, time.Now().UTC()}); err != nil {
			return fmt.Errorf("discovery published, saving revision receipt: %w", err)
		}
	}
	ui.heading("Deployment complete")
	ui.result(string(outputs))
	return nil
}
func outputIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	c := toolCommand(ctx, args...)
	c.Dir = dir
	c.Stderr = os.Stderr
	capture := captureDiagnostics(ctx, c)
	result, err := c.Output()
	capture(err)
	return result, err
}
