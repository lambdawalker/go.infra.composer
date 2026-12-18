# infra-deploy

This guide covers the deployment wizard on `main`, including named deployments and the [standard shared index](../standardindex/README.md). For a pinned installation, check the consumer’s tool manifest and open this guide at its `deploycli` revision.

A separately versioned Go CLI for standalone AWS feature demos. It shares
Composer's reporting model and Pulumi report readers. A consuming repo keeps
its infrastructure program, one deploy manifest, thin POSIX and Windows
launchers, and its GitHub workflow. Both launchers and CI run the same pinned
CLI. The Composer simulator and runtime packages remain independent of this
module.

The wizard uses the public [AWS icon catalog](awsicons/) for its artifact list and 3D topology.
Hover or keyboard-focus the **Depends on**, **Used by**, or **Subartifacts**
heading to preview all items listed in that section with amber borders in the
topology and artifact tree. Each row previews just that artifact. The selected
artifact keeps its blue border. Hidden targets are revealed temporarily without
changing filters or collapsed branches; clicking a row still selects the artifact.
Switching targets restores the camera for that workspace and deployment scope, including same-named environments in different AWS accounts.

### Inspect S3 uploads

When a bucket has eight or more leaf objects, **Topology** opens with the files
collapsed. The button above the scene shows the bucket name and file count.
Beside it you can see planned changes, missing files and failed checks. Expand
the bucket's files to browse 19 at a time, or enter an object key in **Find
artifact** and press Enter. **Changes only** keeps the bucket visible for
changed files. **Home** resets file pages. The tree, details and offline HTML
report retain the individual objects. A bucket policy or other resource stays
separate from its files.

Composer uses the [recorded S3 relationships](../reporting/README.md) for this
view. Existing Pulumi resources and their deployment plans stay unchanged.

## Define a deployment

Every project must follow the [Pulumi component hierarchy](../adapters/pulumi/README.md#required-component-hierarchy).
Check the artifact tree and topology for separate sibling groups for each
feature and host application, including demos. In the shared stack, the
standard index groups the directory, API, handlers and optional domain under
`shared-index`. Custom discovery programs must supply their own index root.

Place a `deploy.json` at the consumer repository root. The [email verification
fixture](cmd/infra-deploy/testdata/email.json) shows required SES inputs and
a Pulumi default. The [OCR fixture](cmd/infra-deploy/testdata/ocr.json) shows a
benchmark that stores memory settings and verifies remote ownership before
writing identity configuration.

| Manifest fields | Responsibility |
| --- | --- |
| `Version`, `Repository`, `Feature`, `Title`, `Description` | Schema version, canonical GitHub owner/repo, default artifact feature, and console labels |
| `DefaultProject` | Optional project name suggested on the first interactive run. Defaults to `PulumiProject`. |
| `PulumiProject`, `PulumiDir`, `StackPrefix` | Existing Pulumi project name, relative program directory, and stack prefix |
| `BucketPrefix` | Name prefix for newly authorized S3 state storage |
| `BuildPackage`, `BuildDir` | Go Lambda package and archive directory under `dist/` |
| `Memory`, `StackIdentity` | Optional Lambda memory setting and opt-in ownership verification for programs with a compatible `deploymentIdentity` output |
| `InputsFile`, `Inputs`, `Functions`, `ConfigDefaults` | Optional versioned nonsecret settings, validated input flags, composition functions, and defaults written only for missing Pulumi keys |
| `LegacyComponentNames` | Optional map from a singleton root component’s Pulumi type to its logical name. When an older saved inventory lacks component ownership, the wizard uses the qualified types in child URNs to restore the group on startup. |
| `ArtifactAttachments` | Optional map from a resource’s logical name to its display host’s logical name. Use it for older inventories or to declare a dedicated Lambda execution role or DNS record. Both artifacts must exist in the inventory, have compatible types and share a Pulumi scope. |
| `ArtifactIconVariants` | Optional map of exact logical names to icon variants. Use `jwt` for API Gateway v2 JWT authorizers to distinguish them from Lambda request authorizers. |
| `ArtifactDescriptions` | Optional map of Pulumi logical names and prefixes to nonsecret descriptions for the wizard and exported reports. |
| `ArtifactFeaturePrefixes` | Optional map from Pulumi logical resource name prefixes to artifact feature labels. The longest matching prefix wins. Unmatched resources and the bootstrap state bucket use `Feature`. |
| `Outputs` | Allowlist of nonsecret string outputs for status and persisted output receipts |
| `GitHub` | Workflow and environment prefix. A managed policy name enables reviewed role/policy setup. Without one, GitHub setup uses an existing protected environment, OIDC provider and explicitly supplied role. |
| `DiscoveryStack` | Optional shared index program directory, Pulumi project and stack to remove after all saved environments. Its own `ArtifactDescriptions` map describes index resources independently of the environment stack. |

The manifest describes a single isolated stack per environment. It contains
no cloud credentials, target account IDs or executable shell snippets.
The tool checks the directory's `Pulumi.yaml` project name against the
manifest before opening any deployment records.

Use the Pulumi logical name after the last `::` in the URN. For generated names,
append a single `*` to a nonempty literal prefix. Exact logical names take
precedence, followed by the longest matching prefix. This works even when the
wizard displays an S3 object key instead of the Pulumi name. A legacy entry
keyed by the display name still works when no logical name rule matches.

```json
{
  "ArtifactDescriptions": {
    "file-*": "The build publishes this file to private storage. The distribution retrieves it when a client requests the corresponding path.",
    "file-images/icon-*": "The toolbar loads this image when it opens. The build includes a content hash in the filename so clients pick up revisions.",
    "file-index.html": "The distribution serves this page at the site root. It references the scripts and styles for the current release.\n\nIf the page opens without styles, check that the files it references exist in the same release."
  }
}
```

Explain who uses the resource, what data it handles and any important access
or retention limits. Use one paragraph of up to 300 UTF-8 bytes. For a distinct
second topic, insert `\n\n` and write one more paragraph of up to 300 bytes.
Use plain text without credentials, tabs or other line breaks.

Set `DiscoveryStack.ArtifactDescriptions` independently for the shared index.
Reopening either stack applies the current catalog to its saved inventory
without redeploying. Newly generated HTML, Markdown and JSON reports preserve
paragraph breaks. Existing exports keep the wording from their original run.

For a component's test host, set `Feature` to `host-app` and map the
imported component's name prefix to its feature label. For example,
`"ArtifactFeaturePrefixes": {"verification.": "email-verification"}`
labels the verifier's storage and signing resources separately from the host.

In the browser, owner badges filter the artifact tree and proposed changes.
The preview shows deletion and replacement steps first. Artifact details
include before-and-after values for supported settings, replacement fields
reported by Pulumi, and links to direct dependencies and dependents.

Overview shows the latest successful deployment and failed attempt for the
selected target, with downloads for their artifact reports. **Check drift**
previews a refresh for a saved stack, records when it checked, and separates
changed, missing, and unverified resources. The check does not apply changes
to the stack. The same operation is available as
`--action drift --environment <environment>`.

Pin a reviewed module version or commit in both launchers. For example,
from a consumer checkout where `infra-deploy` is already installed:

```sh
infra-deploy --action build
infra-deploy --action preview --environment dev
```

Run `--help` from that checkout to see its commands and input flags. Plain
terminal use defaults to deploy. After the interface choice, the wizard asks
for the local vault passphrase before collecting settings. On a fresh checkout,
**Create local vault password** shows both password fields in one untimed
dialog. **Generate passphrase** fills both fields with a 25-word passphrase.
**Show passphrases** reveals it so you can store it. A mismatch stays in the
dialog. Existing local or supported legacy vaults use **Unlock local vault**.
The unlocked browser session reuses the password until it locks or ends.
The separate Pulumi passphrase uses the same paired dialog in the browser.
Enter the original passphrase when attaching to an existing stack.

The review screen displays nonsecret values before AWS or GitHub sign-in.
Use Tab and Enter to open an editable field. Smaller terminals show a numbered
menu. Choose Continue to sign in and run target checks. Project and environment
select the vault and receipt scope at startup. An existing account, region and
S3 state URL are tied to that scope. Use `--environment` for a different
deployment environment. Ctrl+Q exits during prompts or review. Active external
commands use Ctrl+C. Text input stops the 15-second default timer.

CI uses explicit target arguments, an assumed role and a separate deploy
approval. Deletion, replacement and teardown require deliberate interactive
confirmation.

## Run the browser wizard

In a local desktop terminal, the shared CLI first asks whether to continue in
the terminal or launch the web interface. Press Enter or wait 15 seconds to
stay in the terminal. Headless and SSH sessions skip the question and go
straight to the terminal wizard. CI stays noninteractive.

Use `--terminal` to skip the choice and stay in the terminal, or `--server` to
start the browser wizard directly. Both flags work with `infra-deploy`,
`./deploy.sh`, and `deploy.bat`. Add `--no-open` to `--server` to print the URL
without opening a browser. Build, cache cleanup, and settings export skip the
interface question.

### Option visibility

Every user-facing deployment option must have a place in the wizard. Put a setting
in **Settings**, an operation in **Actions** or its related workflow, and a
policy that affects the next plan in the target summary or preview. Advanced
controls can be grouped behind a clearly labeled section.

When a manifest, saved record, or launch option controls a capability, show
its effective state and source before it affects the operator's next decision.
Use an editable control for settings the operator owns. Use a read-only or
disabled control with a reason for a value fixed by project policy, target
identity, permissions, or a missing prerequisite. Keep the parent capability
visible when subordinate fields are conditional. For example, show **Enable
custom domain** even when it is off, and show it checked and read-only when
`DeploymentDomain` requires it.

The browser and CLI use the same validation and approval rules. An option
that can only be set before launch should show the effective session value
and where to change it. Credential controls show availability or saved status
and accept replacement input through the vault workflow.

When adding or changing an option, check that its enabled, disabled, and
inapplicable states are understandable from the relevant stack's workspace.
See the [configuration design](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/configuration-and-administration.md)
and [current wizard visibility audit](docs/wizard-option-visibility-audit.md).

### Browser ports

The first browser launch reserves a port on `127.0.0.1` for the repository
in `deploy.json`. All checkouts of that repository share the reservation.
Composer stores it in `~/.infra-composer/.ports/index.yaml` and skips ports
assigned to other repositories even when their wizards are offline.
The registry is local to your user account. Other applications can still
bind an idle port.

```yaml
version: 1
firstPort: 18400
lastPort: 18999
repositories:
    example/email-verification: 18400
    example/card-designer: 18401
```

To customize automatic allocation, edit `firstPort` and `lastPort` while the
wizards are stopped. Existing assignments survive range changes. Simultaneous
launches share a file lock and keep their sockets bound during allocation.

Repeat a default browser launch (including plain `--server`) from the same
checkout to reopen that session. Other checkouts and launches with additional
options such as `--no-open` start independent sessions. If the reserved port
is busy, Composer prints a warning and chooses a temporary port for that
session. The next launch tries the original reservation again.

| Arguments | Effect |
| --- | --- |
| `--server --wizard-port 18510` | Use this port once. `--port` is an alias unless the feature defines a Port input. |
| `--server --reserve-port 18510` | Save this port for the repository after binding it successfully. |
| `--release-port` | Remove the current repository's idle reservation and exit. |

Explicit ports must be available, between 1024 and 65535, and free of other
repositories' reservations. Each new session has a fresh private URL.

### Running wizards

Each running browser wizard writes a JSON entry under
`~/.infra-composer/_wizards/` with its repository, port, process ID, start
time and instance ID. The project name is included when its identity has
been verified. A first-run entry gains the project name after project setup.
Normal shutdown removes only the running instance's entry. The port reservation persists.

After a forced exit an entry can be stale. To verify an entry, send a local
`HEAD` request to `http://127.0.0.1:<port>/` and compare the
`X-Infra-Composer-Instance` header with `instanceId` from the record. Skip
unreachable entries or mismatched IDs. The index contains no session token.
Use the private URL printed in the launching terminal to open the wizard.

Use **Theme** in the header to choose **System**, **Light**, or **Dark**.
New wizard sessions follow your system appearance. A manual choice stays in
the current browser tab when you reload.
Vault and stack passphrases use password fields. The **Credentials** panel
accepts Cloudflare and GitHub tokens. After you confirm the AWS account, new
tokens are encrypted locally with the vault passphrase for that project and
environment. A green **Saved in vault** ribbon identifies saved credentials
while the password field stays blank. Leave the field blank
to keep the existing token or enter a new value to replace it. Saved tokens
are used for the corresponding tool in preference to its environment token.
Noninteractive runs continue to use their externally supplied credentials. Without `--action`, select a target and click its action card. The browser shows the action name, target and a 20-second confirmation.
Use the main menu in the header to create a draft with **New
Environment** or to select a recorded deployment or saved setup with **Open
Environment**. The menu uses local records for this project. A recorded
deployment means the wizard previously saved a successful apply receipt.
Each opened environment has a tab in the header. If no target was specified or
remembered, the wizard opens the only local environment automatically, including
one left by an incomplete first deployment. Switch tabs between operations to
load that environment's settings and artifact inventory.
**New Environment** selects a name
without provisioning cloud resources. The terminal still asks for the
environment when needed, and command-line runs still accept `--environment`.
Review and edit the applicable
settings in one form. Continue validates the full form and saves the accepted
project inputs as defaults for that environment. Account, region, and state
location for an existing deployment stay bound to its verified scope.
Choose **Add AWS SSO profile** to run the AWS CLI setup in the launching
terminal. The browser keeps your form edits and refreshes the profile list
when setup finishes. When run without an attached terminal, configure the
profile separately with `aws configure sso`, then choose **Refresh AWS profiles**.
When an AWS SSO session needs renewal, the AWS CLI opens the sign-in page on
a local desktop. You can also use **Open AWS sign-in** in the web wizard,
including when it runs over SSH. Complete the sign-in in your browser to continue.

The web wizard uses a resizable workspace throughout the run. The left pane
tracks progress and deployment context. The stack editor includes Actions, Overview, Settings, Folders, History & drift, Topology, Issues and Process output. The right pane shows artifact details and a
searchable hierarchy. Settings is available from startup with the saved target
summary, and the wizard places its editable configuration form there when needed.
The workspace loads the last saved target and report
before asking for credentials, when available. On startup, cached artifacts are unchecked unless a matching saved drift report has applicable refresh evidence. Each observation retains its original timestamp. During Preview, recorded
state remains visible while Pulumi prepares the plan, then proposed operations
appear in Overview. Pulumi presence is recorded state, not a live AWS check.
Vault passphrase and short confirmation prompts use a blocking dialog. An
inactivity lock keeps the workspace visible behind the dialog.

Routine browser confirmations such as **Use this AWS account** and **Apply saved plan** use a 15-second countdown. Plans that delete or replace resources require explicit approval. For a destructive shared-index plan, type the stack name. Teardown has its own explicit review and typed confirmation.

A deployment settings form with valid saved defaults can continue after 20 seconds. Continue and Stop appear at the bottom of Settings. The top controls appear when the bottom row is below the visible area. Editing or scrolling pauses the settings timer. A background tab keeps its deadline and accepts the default on the next timer tick after expiry. A suspended browser can delay that tick. Passwords require input.

During an operation, **Stop wizard** is in the Overview action card. During endpoint verification, **Stop checking** ends the probe and preserves the applied stack. After an action exits and releases its locks, the unlocked browser returns to Overview and makes the action cards available again. A startup failure before action selection offers **Return to actions**. For a failed or stopped action, **Copy diagnostics** includes the stage, error and available redacted process output.

The action cards apply to the selected environment. **Remove this environment**
retires it from the discovery index, clears Pulumi protection for resources
managed by the selected stack, and destroys them. The wizard reads the existing
stack state, so teardown does not require a new artifact build. It uses the
saved or supplied Cloudflare credential when the stack includes Cloudflare DNS.
Pulumi keeps the empty stack and state backend available for a subsequent deploy.

In the browser, open the **Folders** tab to find the project and
selected environment records, encrypted vault files, reports, build artifacts,
and Pulumi configuration. **Open folder** launches the file manager on the
machine running the wizard. The paths are also shown for use in headless sessions.
For projects with a shared discovery index, choose **Tear Down All Environments
and Index** from the main menu while at the Actions screen. This verifies the
declared shared index and its existing S3 state URL first. In the browser,
the project teardown panel opens during discovery and stays behind the
confirmation dialogs. Environment and shared-index tabs are disabled while
teardown runs. The dialogs ask for intent, acknowledgment of effects and an
exact typed name. Enter the stack name for one environment or the project name for
the full list of stacks and the shared index. Use **Cancel** to leave the review. The final dialog lets you copy the required text before entering it. On successful project teardown the wizard closes the teardown panel and displays the global report. The terminal still asks for the project and individual stack names
for project-wide removal. Composer destroys the index after all saved environments
succeed. If any teardown fails, the wizard stops for recovery and a retry.
The shared index requires its own Pulumi passphrase. If the index uses
Cloudflare, use a token with edit access to its DNS zone. A failed destroy
keeps the stack available for retry. If Pulumi reports pending operations,
reconcile them before retrying so their resource identities are known.

Removing GitHub configuration targets the selected environment's saved GitHub
deployment record. It deletes its GitHub environment and its secrets,
variables and protection rules. If this wizard created a dedicated IAM role
and its tags still identify the project, it also removes that role and its
declared inline policy. A preexisting role and the shared OIDC provider stay
available to other deployments.

After 20 minutes of inactivity, the browser wizard locks. Enter the vault
passphrase to resume from the same step. Operations already running continue
while the page is locked. Use **Close wizard** when idle or press Ctrl+C in the terminal to end the session. If you close the tab, reopen
the URL printed in the terminal while the local process is still running.
Browser mode is interactive and cannot be combined with `--non-interactive`.

## Publish environment discovery

Applications with a shared discovery stack can add a `Discovery` declaration
to the deploy manifest. Map `APIURL` and optional `CognitoIssuer`,
`CognitoUserPoolID`, and `CognitoClientID` to public names in `Outputs`.
Set `ProbeMethod`, `ProbePath`, and `ProbeStatus` for an unauthenticated HTTP
readiness check. The deploy CLI publishes only those mapped outputs after a
successful apply and probe.

Pass the shared URL with `--discovery-index` (or
`INFRA_DISCOVERY_INDEX_URL`) and its signing region with `--discovery-region`
(or `INFRA_DISCOVERY_INDEX_REGION`). The region defaults to the stack region.
The wizard stores the discovery destination for that deployment scope.
Confirmed destroy retires its entry before removing the stack resources.
Preview and setup leave the directory unchanged.

## Compose deployment inputs

Use `Label` for the field name and optional `Help` for instructions shown below
the field in the browser form. The browser shows the resolved value beside a
composed input and recalculates it as you edit. A field derived entirely from
other inputs is read-only. The form validates fields as you edit them and
checks AWS sign-in, account matching, and existing state bucket access on
Continue. If a check fails, the wizard reopens the form with your entries and
highlights the affected field. It saves settings once the target passes these checks.

A field's `Compose.Function` selects a built-in or project function.
`Compose.Parameters` binds the function's named arguments. Use `userInput`
at most once per field, a resolved `field` by exact name, a `literal` string,
or a value from the selected deployment. The following sources work with
`text` and `domain` parameters in browser previews, terminal runs and CI.

| Source | Value | Required manifest option |
| --- | --- | --- |
| `{"Source":"environment"}` | Selected environment name | None |
| `{"Source":"deploymentDomain"}` | Saved base domain for every environment | `DeploymentDomain` |
| `{"Source":"environmentDomain"}` | Base domain for the [primary environment](#primary-environment-and-short-hostnames), otherwise `<environment>.<domain>` | `EnvironmentHostnames` |

`DefaultInput` supplies the raw input when the user accepts the displayed
composed default. Omit it to require input on the first run.

This fragment uses the built-in `emailOnDomain` for the SES sender and
declares a project function for deriving a hostname. Put these entries
alongside the other fields in `deploy.json`.

```json
{
  "Functions": {
    "prefixedDomain": {
      "Parameters": {"Prefix": "text", "Domain": "domain"},
      "Result": "domain",
      "Template": "{{lower .Prefix}}.{{.Domain}}"
    }
  },
  "Inputs": [
    {
      "Name": "Sender", "Label": "SES sender", "Kind": "email",
      "GitHubVariable": "BENCH_SENDER",
      "Compose": {
        "Function": "emailOnDomain",
        "DefaultInput": "verify",
        "Parameters": {
          "Address": {"Source": "userInput"},
          "Domain": {"Source": "field", "Name": "SenderDomain"}
        }
      }
    },
    {
      "Name": "DemoHost", "Label": "Demo host", "Kind": "domain",
      "Compose": {
        "Function": "prefixedDomain",
        "Parameters": {
          "Prefix": {"Source": "literal", "Value": "demo"},
          "Domain": {"Source": "field", "Name": "SenderDomain"}
        }
      }
    },
    {
      "Name": "SenderDomain", "Label": "Sender domain", "Kind": "domain",
      "GitHubVariable": "BENCH_SENDER_DOMAIN"
    }
  ]
}
```

With `asdf.com`, Enter accepts `verify@asdf.com`, `email-verify` becomes
`email-verify@asdf.com`, and a complete address on another domain is rejected.
The derived `DemoHost` becomes `demo.asdf.com`. Input declaration order is
flexible. The CLI resolves dependencies before their consumers and rejects
unknown fields, repeated dependencies, and cycles before prompting.

Project functions receive named string arguments with declared kinds
(`text`, `email`, or `domain`). Their Go text templates evaluate locally
with helpers `lower`, `trim`, `contains`, and `reject`. Use `reject "message"` to
return a validation error. The CLI validates the result against the output
field's kind. Function names and parameter bindings are checked at startup.

A field with no `userInput` binding is derived. Omit its `GitHubVariable`.
For prompted fields, flags and GitHub variables carry the raw input. The CLI
keeps the raw value for future edits and sends the resolved value to Pulumi.
When migrating a plain field to a prompted composition, use
`Compose.UseLegacyValueAsInput` if the previous saved value is valid as raw
input. The wizard prefers a saved raw value once one exists. CI must supply
all prompted values explicitly.

## Adopt an existing deployment

Use the existing checkout, project key, environment, AWS profile/account,
region, S3 URL including the state prefix, and Pulumi stack. The CLI uses the
existing central project records under `~/.infra-composer/<project>/`, and
the same versioned, path-bound encrypted vault under the ignored `.deploy/`
directory. It reads the existing feature settings and recovery receipts.
Preserve recovery copies. A change of launcher does not require stack export,
state import or key rotation. If the project, account or backend is different
from a saved target, stop and investigate the mismatch.

Release the existing wizard's lock only after confirming the previous run has
ended. Validate adoption with a preview and inspect the target and any
replacements before apply. A local validation or preview alone does not
establish that all provider permissions and live integrations are ready.

Composed applications can reuse these deployment primitives once their
multi-stack dependency, shared-output verification and credential-vault
contracts are supported. The standalone command currently accepts one target
per invocation.

## Verify locally

```sh
go test -race ./...
go vet ./...
go build ./cmd/infra-deploy
```

Run these commands in `deploycli/`. The two feature fixtures exercise the same
engine with fake AWS/Pulumi/Go commands. The tests cover target discovery,
saved plans, explicit CI approval, existing settings, prompt editing and
report sanitization. The tests do not connect to cloud services.

## Select a DNS provider

For a project that needs a DNS hosting choice, add an input of kind
`dnsProvider` to its `Inputs` list.

```json
{
  "Name": "DNSProvider",
  "Label": "Who hosts the domain's public DNS?",
  "Kind": "dnsProvider",
  "GitHubVariable": "BENCH_DNS_PROVIDER"
}
```

The wizard offers AWS Route 53 and Cloudflare. Choose the service answering
public DNS for the relevant zone, which can differ from the domain registrar.
The choice is editable before sign-in and remembered per environment. The CLI
stores the canonical ID (`route53` or `cloudflare`) and passes it as the
`dnsprovider` Pulumi configuration key. CI passes it explicitly as
`--dnsprovider`. Selecting the provider only saves the choice and displays
instructions for adding records.

DNS providers live in [`internal/dnsprovider`](internal/dnsprovider), with one
source file per provider and a shared list of selectable providers.

## Standalone websites and nested Go modules

An application can opt into the same CLI without moving its backend module:

```json
{
  "BuildWorkingDir": "backend",
  "BuildPackage": "./cmd/lambda",
  "BuildDir": "dist/deploy",
  "StackPrefix": "{project}-",
  "AllowProduction": true,
  "BindDeploymentInputs": true,
  "RefreshBeforePreview": true,
  "PrepareBuild": {
    "Directory": "deploy",
    "Package": "./cmd/assets",
    "Inputs": ["web", "packages", "assets", "deploy"],
    "Outputs": ["web/dist", "backend/internal/catalog/catalog.json"],
    "Tools": ["node", "npm"]
  },
  "HealthCheck": {
    "APIURL": "siteUrl",
    "ProbeMethod": "GET",
    "ProbePath": "/api/config",
    "ProbeStatus": 200
  }
}
```

These are optional fields added to the existing manifest, not a complete
manifest. `PrepareBuild` executes `go run <Package>` in its repository-relative
`Directory`. The package is trusted repository code: review it like the Pulumi
program. No arbitrary shell command is accepted. It must produce every declared
output and return nonzero on failure. The consumer owns only its application
build recipe, not a fork of the deployment wizard.

The shared CLI caches prepared outputs using source bytes, the Go dependency
graph/toolchain, declared recipe and optional Node/npm versions. Input traversal
excludes `.git`, `.deploy`, `node_modules` and `dist`; output traversal excludes
nothing. Missing/empty outputs, symlinks, tampering and changed inputs invalidate
reuse or fail closed. Declare every source/lockfile and every generated file
that Pulumi consumes. Environment-dependent build configuration must also be a
declared input; ambient environment variables are not a build configuration API.
`--force-rebuild` reruns preparation and Lambda compilation; `clean-cache` clears
both cache receipts. It leaves generated files in place but they are verified or
rebuilt before reuse.

Existing manifests retain their plan/archive approval checks and preview refresh
policy. `RefreshBeforePreview` opts into `--refresh`. `BindDeploymentInputs` (or
a declared `PrepareBuild`) additionally checks current Go inputs, infrastructure
source/configuration and declared preparation inputs/outputs before apply.
The build lock remains held through preview/approval/apply. A changed prepared
website, config file or source requires a fresh preview. No frontend compiler
runs inside the Pulumi program.

`{project}-` preserves applications whose established stack naming is
`<selected-project>-<environment>`. Literal prefixes keep their existing behavior.
`AllowProduction` is false by default for isolated test hosts; applications must
explicitly opt in. This does not grant apply approval or relax destructive-plan
confirmation. An empty `GitHub.EnvironmentPrefix` preserves existing environment
names such as `dev`, `qa` and `prod` and their OIDC trust/protection rules.

`HealthCheck` reuses the bounded HTTPS readiness probe without requiring a shared
discovery index. Its URL must be an allowlisted stack output. It runs only after
apply; failure reports **applied, readiness failed**. The applied receipt remains
an apply fact, not an end-to-end acceptance claim.

## Named deployments

Manifests can set `"DeploymentRegistry": true` to use the named-deployment
wizard. On an unbound checkout, the wizard lists the deployments registered
for that repository on this computer. Select an existing deployment or create
one using the suggested repository name plus a random animal. Use
`--project <deployment-name>` to attach explicitly or to start another
deployment. Each name has its own stack names, even when several deployments
share an S3 bucket.

The registry is under `~/.infra-composer/_deployments/`. Deployment data is
under `~/.infra-composer/<deployment-name>/`. The checkout holds only the
deployment pointer and reproducible build artifacts. In the central directory,
`environments/` holds target settings, encrypted Pulumi configuration and
vault files, stack receipts, outputs, and discovery settings. The
`shared/` directory holds the corresponding records for the discovery stack,
and `reports/` holds deployment reports. GitHub setup records stay with the
environment. AWS credentials come from the saved AWS profile and the wizard
still requires the operator's vault unlock password.

**Global report** shows the active deployment’s shared index and environments.
The name above the stacks identifies the deployment. **Needs attention**,
automatic and manual status checks, and HTML downloads use that same scope.
Other deployments stay separate even when they share a repository or both
have an environment named `dev`. An unbound checkout shows no stacks until
you select or create a deployment.

The **Shared index** tab appears first, including on a new deployment. Its
**Actions**, **Settings**, **Topology**, and process output belong to the index
stack. Use **Preview and deploy shared index** or **Register existing shared
index** to establish the prerequisite. Settings show the state bucket, prefix,
full S3 URL, AWS target, stack identity, public endpoint, and saved vault marker.
The S3 fields have copy controls and a link to the AWS Console.

The local vault password unlocks saved credentials; it is separate from each
stack's Pulumi passphrase. If credential unlock fails during deployment
configuration, the browser clears the rejected password and opens another unlock
dialog with the failing file's path. Canceling leaves the existing file intact.
Other vault authentication failures also clear the cached password before the
next action. A wrong password, damaged encrypted data, or a vault copied to a
different path can fail authentication: vaults are bound to their original paths.
Do not delete a vault to recover from this error; use its original local password
and location, or restore a backup at that location.

When present, the deployment's `credentials.bin` is authoritative. Retained
per-stack credential files are read only as a fallback when that file is absent,
including during teardown. Before creating deployment-wide credentials on an
older deployment, the wizard validates the password against an existing vault
without modifying it, preventing an accidental second password.

Environment setup, previews, deployment, and GitHub deployment configuration
require a deployed index. The CLI checks its saved identity and verifies the
remote stack, outputs, and discovery endpoint before environment preparation.
A failed check sends the browser to the index workspace. **Check index status**
verifies recovery and enables the environment actions again.

After a successful index apply, the wizard saves the validated stack outputs and applied timestamp before probing the discovery URL. Readiness requires HTTP 200 with a schema-version-1 directory and an environments array. DNS, connection and TLS errors, HTTP 404/429 and server errors are retried. Access denial, redirects and an invalid directory end that check. Individual requests have a 12-second timeout. The terminal retries for up to two minutes. The browser shows attempts and the last observation until the check finishes or the operator selects **Stop checking**.

An applied index with unfinished endpoint verification records `inconclusive` and displays the check, endpoint and reason. The index still gates environment deployment. **Check index status** reads the existing stack and probes its endpoint. A failed standalone check records `failed`. A successful one restores `ready` and clears the error without running another preview or apply. See the [recovery test](cmd/infra-deploy/index_probe_test.go).

For environment deployments, unfinished post-apply readiness is also reported as **Deployment complete with inconclusive checks**, with the expected result and any skipped discovery publication. The report records provider presence separately through a read-only Pulumi refresh. Partial or missing evidence leaves individual artifacts unchecked. A preview or apply failure is recorded at the stage that failed. See the [report writer](cmd/infra-deploy/reports.go) and [bootstrap and retry test](cmd/infra-deploy/flow_test.go).

Index actions are also available as `--action deploy-index`, `preview-index`,
`register-index`, `status-index`, `report-index`, and `destroy-index`.
Index setup accepts `--index-backend s3://bucket/prefix` or `new`, builds the
repository's Lambda archive, and applies the reviewed saved Pulumi plan.
Registration saves the existing stack's configuration, passphrase, and outputs.
Index settings, partial attempts, status, reports, and topology snapshots are
stored under `~/.infra-composer/<deployment-name>/shared/` and are reused when
another checkout attaches to that deployment.

**Remove shared index** verifies that all recorded environment stacks are
empty before asking for confirmation. **Tear Down All Environments and Index**
removes environments first and the index last. Both retain the recorded S3
state location for recovery and redeployment.

### Deployment domain and shared credentials

The **Domain** section appears in Settings for every environment and shared
index. Open **Edit domain settings** there or choose **Configure domain and
credentials** in Actions. **Enable custom domain** applies to the entire
deployment and starts off for optional domains.
Select
Cloudflare or AWS Route 53 and a base domain within a public DNS zone you control.
Cloudflare requires a token with Zone Read and DNS Edit access. Route 53 uses
each stack's AWS profile. An optional zone ID selects the containing public DNS
zone. Otherwise the consumer finds the closest matching public zone.
The zone must be accessible to every stack's selected credentials.

The wizard saves nonsecret domain settings in
`~/.infra-composer/<deployment>/domain.json` and shared Cloudflare/GitHub tokens
in the encrypted `credentials.bin` alongside it. Stack Pulumi passphrases remain
in their own encrypted vaults. Standalone deployments store the domain record
and its vault under the checkout's `.deploy/`. Blank token fields keep saved credentials.
**Configure domain and credentials** reopens the dialog from either stack's
Actions. Changes take effect when each stack is next deployed; updating a setting
does not itself change DNS or infrastructure.

The domain panel shows the base domain and the selected stack's hostname.
Turn off **Enable custom domain** to clear Composer's domain configuration on
the next preview and apply for each stack. The wizard keeps the saved domain
and credentials for re-enabling or removing existing DNS records. Manifests
with `"DeploymentDomain": true` require a domain for their deployment inputs
and open the domain form on first setup.

Consumer Pulumi programs must implement these reserved configuration keys:

| Key | Value |
| --- | --- |
| `deploymentDNSProvider` | `cloudflare` or `route53` |
| `deploymentDomain` | Base domain or subdomain for stack hostnames |
| `deploymentDNSZoneID` | Optional containing public zone ID; blank requests closest matching zone lookup |
| `deploymentHostname` | The index always uses `index-<deployment-slug>.<domain>`. Environments use `env-<environment>-<deployment-slug>.<domain>` by default and `<environment>.<domain>` with `EnvironmentHostnames` enabled. |
| `deploymentPrimaryHostname` | The base domain for the primary and an empty string for every other environment. Omitted for the index and when `EnvironmentHostnames` is disabled. |

### Primary environment and short hostnames

Set `"EnvironmentHostnames": true` alongside `"DeploymentDomain": true` in
`deploy.json` only when the environment Pulumi program handles both hostnames.
Use a unique base domain per named deployment. The environment hostname
becomes `<environment>.<domain>` and the index keeps its slug. In this
mode, environment names cannot end in a hyphen. Review DNS and certificate
replacements when migrating existing stacks.

Open **Actions → Configure domain and credentials** and choose **Primary
environment**. The default is **None**. To change or clear the selection,
type the deployment name. The wizard saves one optional `PrimaryEnvironment`
in the shared domain record. Projects must enable `AllowProduction` separately
to select `prod` or `production`.

For a primary `prod`, map both `prod.<domain>` and `<domain>` to the same
service with TLS and DNS for each. Keep the prefixed hostname for discovery.
For composed fields use `{"Source":"environmentDomain"}` to obtain the bare
domain for the primary and the prefixed hostname otherwise. The existing
`deploymentDomain` source always returns the configured base domain.

After saving the change, update CI copies of the domain record for every
affected environment. Redeploy the previous primary first. Its Pulumi program
must release the base hostname when `deploymentPrimaryHostname` is empty.
Then deploy the new primary, if any, and verify both HTTPS endpoints.

[Preview the hostnames and sender addresses](https://lambdawalker.github.io/go.infra.composer/#domains)
or see the [deployment design](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/architecture.md#primary-environment-and-short-hostnames).

Without `EnvironmentHostnames`, the slug in each hostname includes a hash of
the full deployment name, isolating multiple deployments of the same repository.
Environment programs can consume the reserved configuration keys to provision
their hostname. The built-in index provisions its custom domain from those keys.
CI reads the saved nonsecret domain record without an interactive dialog. Provider
tokens go through process environment variables and stay out of Pulumi config.

### Ownership on AWS resources

The wizard sets AWS provider defaults for `ic:owner`, `ic:environment` and the configured base domain (`ic:domain`) one key at a time. The standard index uses environment `shared` and owner `github.com/lambdawalker/go.infra.composer`. Environment and custom-index stacks use the repository declared in the manifest. A wizard-managed state bucket uses `shared` and that manifest repository. Bootstrap merges its existing bucket tags and rejects conflicting ownership. After a base domain correction, retry the same deployment. The wizard updates the managed state bucket’s `ic:domain` when its bootstrap receipt matches the bucket, account and region and its existing repository, project, environment and management tags match. This preserves other tags and all state objects.

Tag-capable resources using the default AWS provider receive these defaults on apply. Resources without a tag input can still have declared ownership in the artifact report. The report's `ownershipTagsRecorded` flag requires all three tags in the Pulumi output data. See the [ownership standard](https://github.com/lambdawalker/design.infra.composer/blob/main/docs/resource-ownership.md).

### Independent shared-index Lambda builds

`DiscoveryStack.Builds` optionally maps Pulumi archive configuration keys to
separate Go entry points. For example:

```json
"Builds": {
  "listArchive": {"Package": "./cmd/index-list", "Directory": "dist/index-list"},
  "beginArchive": {"Package": "./cmd/index-begin", "Directory": "dist/index-begin"},
  "publishArchive": {"Package": "./cmd/index-publish", "Directory": "dist/index-publish"},
  "retireArchive": {"Package": "./cmd/index-retire", "Directory": "dist/index-retire"}
}
```

Each key must end in `Archive`; packages are relative to `BuildWorkingDir`.
Output directories must be separate, nonoverlapping paths under `dist/`,
including separation from the environment `BuildDir`. The wizard uses the
existing source fingerprint and archive digest checks for each executable,
builds Linux ARM64 `bootstrap` archives, and holds their locks through preview
and apply. Index builds do not run the environment's `PrepareBuild` recipe.
Manifests without `Builds` retain their original single `archive` behavior.

The discovery publisher reads the public directory before its first write.
An optional `changeProtocol: "operation-paths-v1"` selects three fixed POST paths:
`/v1/environments/<environment>/changes/begin`, `/publish` and `/retire`
(the latter two share the same prefix). Bodies retain the existing change
schema and requests remain SigV4-signed. An absent capability uses the original
`/changes` path, so existing index implementations remain supported. Invalid
or unknown capabilities stop before writing; an unsuccessful write never
falls back to another endpoint. Upgrade publisher IAM policies to authorize
the operation paths when adopting this protocol.

### Standard shared index

A manifest with `DeploymentRegistry: true` uses Composer’s versioned shared index by default. The default project is the feature name (up to 38 characters) followed by `-discovery`, with stack prefix `shared`. The wizard materializes a disposable copy in the checkout's ignored .deploy directory. State, credentials, stack selection and teardown records use the named deployment as before.

Use `StandardIndex` to preserve existing project and stack names or replace individual Lambda builds. Unspecified operations use the bundled executable. For example:

```json
"StandardIndex": {
  "PulumiProject": "greeting-discovery",
  "Stack": "shared",
  "Builds": {
    "publishArchive": {"Package": "./cmd/custom-publish", "Directory": "dist/custom-publish"}
  }
}
```

A custom executable can compose the Go middleware described in the [standard index guide](../standardindex/README.md). Match the standardindex module version pinned in [go.mod](go.mod). Specify the existing `DiscoveryStack` block instead for a completely custom Pulumi implementation.
