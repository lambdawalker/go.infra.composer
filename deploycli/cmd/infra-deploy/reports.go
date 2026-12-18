package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lambdawalker/go.infra.composer/reporting"
	cli "github.com/lambdawalker/go.infra.composer/reporting/pulumicli"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (cli deployCLI) owner() string { return "github.com/" + cli.spec.Repository }

type reportRunner func(context.Context, string, ...string) ([]byte, error)
type featureReport struct {
	drift                            *reporting.Report
	ownershipDomain                  string
	driftPath                        string
	pendingCheck                     *historyURLCheck
	cli                              deployCLI
	bootstrap                        *reporting.Artifact
	report                           reporting.Report
	dir, stack, local, output, cache string
	run                              reportRunner
	previewLog                       string
	applied                          bool
	applyCompleted                   bool
}

func (cli deployCLI) beginFeatureReport(ctx context.Context, root, dir, stack, local string, s Settings, operation string, startedAt time.Time) *featureReport {
	r := &featureReport{ownershipDomain: domainFrom(ctx).Domain, cli: cli, dir: dir, stack: stack, local: local, run: func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		c := toolCommand(ctx, args...)
		c.Dir = dir
		if len(args) >= 3 && args[0] == "pulumi" && args[1] == "stack" && args[2] == "export" {
			var stderr bytes.Buffer
			c.Stderr = &stderr
			data, err := c.Output()
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				exit.Stderr = stderr.Bytes()
			}
			return data, err
		}
		return c.Output()
	}}
	r.report = reporting.Report{Scope: reporting.Scope{Repository: cli.owner(), Environment: s.Environment, Account: s.Account, Region: s.Region, Project: cli.spec.PulumiProject, Backend: s.Backend, Stack: stack}, Metadata: reporting.Metadata{Operation: operation, Outcome: "in_progress", StartedAt: startedAt}}
	r.output = filepath.Join(local, "reports", s.Environment, startedAt.UTC().Format(reportDirectoryTime))
	if b, e := r.run(ctx, root, "git", "rev-parse", "HEAD"); e == nil {
		r.report.Metadata.Revision = strings.TrimSpace(string(b))
	}
	if b, e := r.run(ctx, root, "git", "status", "--porcelain"); e == nil {
		r.report.Metadata.Dirty = len(bytes.TrimSpace(b)) > 0
	}
	return r
}

func (cli deployCLI) newFeatureReport(ctx context.Context, root, dir, stack, private, local string, s Settings, project, operation string) *featureReport {
	r := cli.beginFeatureReport(ctx, root, dir, stack, local, s, operation, time.Now().UTC())
	r.driftPath = driftCachePath(private, r.report.Scope)
	r.cache = reporting.CachePath(filepath.Join(private, "reports"), r.report.Scope)
	if previous, e := reporting.LoadCache(r.cache, r.report.Scope); e == nil {
		cli.spec.restoreCachedGroups(&previous)
		r.report = reporting.Merge(r.report, previous)
	}
	r.report.Artifacts = cli.ownFeature(r.report.Artifacts)
	r.readState(ctx)
	if b, e := os.ReadFile(filepath.Join(private, "state-bucket.json")); e == nil {
		var receipt bucketReceipt
		u, _ := url.Parse(s.Backend)
		if json.Unmarshal(b, &receipt) == nil && u != nil && receipt.Created && receipt.Name == u.Host && receipt.Account == s.Account && receipt.Region == s.Region {
			a := reporting.Artifact{Key: "bootstrap:state-bucket:" + receipt.Name, Name: receipt.Name, Type: "aws:s3/stateBucket", Description: cli.stateBucketDescription(), Provider: "aws", ProviderID: receipt.Name, Owner: cli.owner(), Feature: cli.spec.Feature, Priority: 20, Observation: reporting.Observation{Status: reporting.Unknown, Reason: reporting.CheckFailed, Source: "aws-s3-head-bucket", ObservedAt: time.Now().UTC()}}
			if _, e := r.run(ctx, root, "aws", "s3api", "head-bucket", "--bucket", receipt.Name, "--expected-bucket-owner", s.Account); e == nil {
				a.Observation.Status = reporting.Present
				a.Observation.Reason = ""
			}
			r.bootstrap = &a
		}
	}
	return r
}

// S3 objects display their object key, which can differ from the Pulumi name.
func logicalArtifactName(key, name string) string {
	if strings.HasPrefix(key, "urn:pulumi:") {
		urn, _, _ := strings.Cut(key, "#previous-physical-id:")
		if i := strings.LastIndex(urn, "::"); i >= 0 {
			return urn[i+2:]
		}
	}
	return name
}

func (m manifest) artifactFeature(key, name string) string {
	if strings.HasPrefix(key, "bootstrap:") {
		return m.Feature
	}
	name = logicalArtifactName(key, name)
	feature, longest := m.Feature, 0
	for prefix, label := range m.ArtifactFeaturePrefixes {
		if len(prefix) > longest && strings.HasPrefix(name, prefix) {
			feature, longest = label, len(prefix)
		}
	}
	return feature
}

func (m manifest) artifactDescription(key, name string) string {
	logical := logicalArtifactName(key, name)
	if exact := m.ArtifactDescriptions[logical]; exact != "" {
		return exact
	}
	// Retain display-name lookups for older manifests when no logical rule matches.
	description, longest := m.ArtifactDescriptions[name], 0
	for pattern, text := range m.ArtifactDescriptions {
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok && len(prefix) > longest && strings.HasPrefix(logical, prefix) {
			description, longest = text, len(prefix)
		}
	}
	return description
}

func isStateBucket(a reporting.Artifact) bool {
	return a.Type == "aws:s3/stateBucket" && strings.HasPrefix(a.Key, "bootstrap:state-bucket:")
}

func (cli deployCLI) describeArtifacts(as []reporting.Artifact) {
	for i := range as {
		if isStateBucket(as[i]) {
			as[i].Description = cli.stateBucketDescription()
		} else if description := cli.spec.artifactDescription(as[i].Key, as[i].Name); description != "" {
			as[i].Description = description
		}
	}
}

func (cli deployCLI) ownFeature(as []reporting.Artifact) []reporting.Artifact {
	cli.describeArtifacts(as)
	for i := range as {
		if as[i].Owner == "" {
			as[i].Owner = cli.owner()
		}
		as[i].Feature = cli.spec.artifactFeature(as[i].Key, as[i].Name)
		if idx := cli.spec.DiscoveryStack; idx != nil && idx.standardBuilds != nil && cli.spec.Feature == "Shared index" && !isStateBucket(as[i]) {
			as[i].Owner = "github.com/lambdawalker/go.infra.composer"
		}
	}
	return as
}

func (cli deployCLI) stateBucketDescription() string {
	if cli.spec.Feature == "Shared index" {
		return "Pulumi stores the shared index's resource IDs and encrypted configuration in this bucket. It reads this state to plan updates and teardown. Clients discover environments through the index API, so they never need access to the state bucket."
	}
	return "Pulumi records the resources it manages for each environment in this bucket. It uses the saved resource IDs to compare the next deployment with the existing stack. Keep the state available for future previews, updates and teardown."
}
func (r *featureReport) warn(code string) { r.report.Warnings = append(r.report.Warnings, code) }

func (r *featureReport) diagnostic(ctx context.Context, code, operation string, err error) {
	log := time.Now().UTC().Format(time.RFC3339) + " · " + operation
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		log += fmt.Sprintf("\nExit code: %d", exit.ExitCode())
	}
	if browser := wizard(ctx).browser; browser != nil {
		message := ""
		if err != nil {
			message = err.Error()
		}
		if exit != nil && len(exit.Stderr) > 0 {
			message += "\n" + string(exit.Stderr)
		}
		if message != "" {
			log += "\n" + browser.ReportDiagnostic(message)
		}
		if strings.HasPrefix(code, "deployment_") {
			if failures := browser.RecentCommandFailures(); failures != "" {
				log += "\n" + failures
			}
		}
	}
	if r.report.IssueLogs == nil {
		r.report.IssueLogs = make(map[string][]string)
	}
	r.report.IssueLogs[code] = append(r.report.IssueLogs[code], log)
}

func (r *featureReport) readPreview(ctx context.Context, plan []byte) {
	if r.previewLog != "" {
		if f, err := os.Open(r.previewLog); err == nil {
			artifacts, err := cli.ApplyPreview(r.report.Artifacts, f)
			f.Close()
			r.report.Artifacts = r.cli.ownFeature(artifacts)
			if err != nil {
				r.warn("preview_events_invalid")
				r.diagnostic(ctx, "preview_events_invalid", "Parse Pulumi preview events", err)
			}
		} else {
			r.warn("preview_events_unavailable")
			r.diagnostic(ctx, "preview_events_unavailable", "Open Pulumi preview event log", err)
		}
	}
	if len(plan) != 0 {
		if artifacts, err := cli.ApplyPlanDependencies(r.report.Artifacts, bytes.NewReader(plan)); err == nil {
			r.report.Artifacts = r.cli.ownFeature(artifacts)
		} else {
			r.warn("preview_plan_invalid")
			r.diagnostic(ctx, "preview_plan_invalid", "Read saved preview plan dependencies", err)
		}
	}
}

// preview keeps the plan's safe relationship metadata for the final report.
// An interrupted apply can leave planned resources without a state row.
func (r *featureReport) preview(ctx context.Context, plan []byte) error {
	eventLog := r.previewLog
	r.readPreview(ctx, plan)
	r.previewLog = ""
	if eventLog != "" {
		defer os.Remove(eventLog)
	}
	r.publish(ctx)
	if ui := wizard(ctx); ui.browser != nil {
		return ui.preview(plan, r.cli.spec, eventLog)
	}
	return nil
}

func applyDeclaredOwnership(report *reporting.Report, domain string) {
	for i := range report.Artifacts {
		a := &report.Artifacts[i]
		if a.OwnershipEnvironment == "" {
			a.OwnershipEnvironment = report.Scope.Environment
			if a.OwnershipEnvironment == "shared-index" || a.Type == "aws:s3/stateBucket" {
				a.OwnershipEnvironment = "shared"
			}
		}
		if a.OwnershipDomain == "" {
			a.OwnershipDomain = domain
		}
	}
}

func (r *featureReport) publish(ctx context.Context) {
	browser := wizard(ctx).browser
	if browser == nil {
		return
	}
	report := r.report
	if r.bootstrap != nil {
		found := false
		for _, a := range report.Artifacts {
			if a.Key == r.bootstrap.Key {
				found = true
				break
			}
		}
		if !found {
			report.Artifacts = append(report.Artifacts, *r.bootstrap)
		}
	}
	applyDeclaredOwnership(&report, r.ownershipDomain)
	if r.drift != nil {
		browser.InventoryWithSource(reporting.Normalize(report), "drift")
		browser.SetDrift(*r.drift)
		return
	}
	browser.Inventory(reporting.Normalize(report))
}

// Describe the shape of a failed export without logging resource names, values or excerpts.
func stateExportSummary(data []byte) string {
	var header struct {
		Version    *int `json:"version"`
		Deployment *struct {
			Resources []struct{} `json:"resources"`
		} `json:"deployment"`
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "Export contained no JSON."
	}
	err := json.Unmarshal(data, &header)
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		prefix := data[:syntax.Offset]
		return fmt.Sprintf("Malformed JSON at byte %d (line %d).", syntax.Offset, 1+bytes.Count(prefix, []byte{'\n'}))
	}
	if err != nil {
		return "JSON has an unexpected checkpoint structure."
	}
	version := "unspecified"
	if header.Version != nil {
		version = fmt.Sprint(*header.Version)
	}
	shape := "deployment missing or null"
	if header.Deployment != nil {
		shape = "resources missing or null"
		if header.Deployment.Resources != nil {
			shape = fmt.Sprintf("%d resource entries", len(header.Deployment.Resources))
		}
	}
	return fmt.Sprintf("Checkpoint version: %s · %s", version, shape)
}

func (r *featureReport) stateReadContext() string {
	phase := "inventory collection"
	if r.report.Metadata.Operation == "deploy" {
		phase = "before apply"
		if r.applied {
			phase = "after apply attempt"
		}
	}
	return fmt.Sprintf("Operation: %s · %s\nEnvironment: %s · Region: %s\nCommand: pulumi stack export --stack %s", r.report.Metadata.Operation, phase, r.report.Scope.Environment, r.report.Scope.Region, r.stack)
}

func (r *featureReport) readState(ctx context.Context) {
	wizard(ctx).note("Reading Pulumi stack state for " + r.stack)
	b, e := r.run(ctx, r.dir, "pulumi", "stack", "export", "--stack", r.stack)
	if e != nil {
		r.warn("state_read_failed")
		r.diagnostic(ctx, "state_read_failed", "Export command failed\n"+r.stateReadContext(), e)
		for i := range r.report.Artifacts {
			r.report.Artifacts[i].Observation = reporting.Observation{Status: reporting.Unknown, Reason: reporting.CheckFailed, Source: "pulumi-state", ObservedAt: time.Now().UTC()}
		}
		return
	}
	as, e := cli.ReadStateWithProject(bytes.NewReader(b), time.Now().UTC(), filepath.ToSlash(r.cli.spec.PulumiDir))
	defer clear(b)
	if e != nil {
		r.warn("state_invalid")
		detail := fmt.Sprintf("Parse exported Pulumi state\n%s\nExport succeeded: %d bytes\n%s\nParser: %s", r.stateReadContext(), len(b), stateExportSummary(b), e)
		r.diagnostic(ctx, "state_invalid", detail, nil)
		for i := range r.report.Artifacts {
			r.report.Artifacts[i].Observation = reporting.Observation{Status: reporting.Unknown, Reason: reporting.CheckFailed, Source: "pulumi-state", ObservedAt: time.Now().UTC()}
		}
		return
	}
	wizard(ctx).detail("Resources read from stack state", fmt.Sprint(len(as)))
	if r.report.Metadata.Operation == "destroy" {
		r.report.Artifacts = r.cli.ownFeature(as)
		return
	}
	previous := r.report
	r.report.Artifacts = r.cli.ownFeature(as)
	// Retain planned actions and old identities only as unknown on replacements/removal.
	seen := map[string]bool{}
	for i := range r.report.Artifacts {
		a := &r.report.Artifacts[i]
		seen[a.Key] = true
		for _, old := range previous.Artifacts {
			if old.Key == a.Key {
				a.PlannedAction = old.PlannedAction
				if old.ProviderID != "" && old.ProviderID != a.ProviderID {
					old.Key += "#previous-physical-id:" + old.ProviderID
					old.Observation = reporting.Observation{Status: reporting.Unknown, Reason: reporting.IdentityChanged}
					r.report.Artifacts = append(r.report.Artifacts, old)
				}
				break
			}
		}
	}
	for _, old := range previous.Artifacts {
		if !seen[old.Key] {
			old.Observation = reporting.Observation{Status: reporting.Unknown, Reason: reporting.Unchecked}
			r.report.Artifacts = append(r.report.Artifacts, old)
		}
	}
}

type refreshReportRunner struct{ run reportRunner }

func (r refreshReportRunner) Run(ctx context.Context, dir string, args []string, _ io.Writer) error {
	_, e := r.run(ctx, dir, append(append([]string{"pulumi"}, args...), "--run-program=false")...)
	return e
}
func (r *featureReport) finish(ctx context.Context, runErr error, refresh bool) error {
	if r.previewLog != "" {
		r.readPreview(ctx, nil)
		os.Remove(r.previewLog)
		r.previewLog = ""
	}
	if r.report.Metadata.Operation == "destroy" && r.applyCompleted {
		r.report.Artifacts = nil // The backend bucket is added separately below.
	} else if r.applied {
		r.readState(ctx)
	}
	if refresh {
		started := time.Now().UTC()
		wizard(ctx).note("Checking resource presence with a read-only Pulumi refresh")
		as, e := cli.CollectRefresh(ctx, refreshReportRunner{r.run}, cli.RefreshOptions{Dir: r.dir, Stack: r.stack}, r.report.Artifacts)
		r.report.Artifacts = r.cli.ownFeature(as)
		if r.report.Metadata.Operation == "deploy" && r.applyCompleted {
			drift := reporting.Report{Scope: r.report.Scope, Metadata: reporting.Metadata{Operation: "drift", StartedAt: started, Outcome: "succeeded"}}
			for _, artifact := range as {
				if !strings.HasPrefix(artifact.Key, "urn:pulumi:") || strings.Contains(artifact.Key, "#previous-physical-id:") {
					continue
				}
				drift.Artifacts = append(drift.Artifacts, artifact)
				if !artifact.Component && artifact.Observation.Status == reporting.Unknown {
					drift.Metadata.Outcome = "incomplete"
				}
			}
			if e != nil {
				drift.Metadata.Outcome = "incomplete"
			}
			applyDeclaredOwnership(&drift, r.ownershipDomain)
			r.drift = &drift
		}
		if e != nil {
			r.warn("native_refresh_partial")
			r.diagnostic(ctx, "native_refresh_partial", "Refresh provider observations", e)
		}
	}
	if r.bootstrap != nil {
		filtered := r.report.Artifacts[:0]
		for _, a := range r.report.Artifacts {
			if !strings.HasPrefix(a.Key, "bootstrap:") {
				filtered = append(filtered, a)
			}
		}
		r.report.Artifacts = append(filtered, *r.bootstrap)
	}
	r.report.Metadata.FinishedAt = time.Now().UTC()
	r.report.Metadata.Outcome = "succeeded"
	if errors.Is(runErr, context.Canceled) && r.report.Metadata.Operation == "deploy" && !r.applied {
		r.report.Metadata.Outcome = "cancelled"
	} else if runErr != nil {
		r.report.Metadata.Outcome = "failed"
		if r.applyCompleted && r.pendingCheck != nil {
			r.report.Metadata.Outcome = "inconclusive"
			if err := os.MkdirAll(r.output, 0700); err != nil {
				return err
			}
			if err := saveDeploymentJSON(filepath.Join(r.output, "readiness-check.json"), r.pendingCheck); err != nil {
				return err
			}
		}
	} else if len(r.report.Warnings) > 0 {
		r.report.Metadata.Outcome = "incomplete"
	}
	if runErr != nil {
		r.diagnostic(ctx, "deployment_"+r.report.Metadata.Outcome, "Deployment "+r.report.Metadata.Operation, runErr)
	}
	applyDeclaredOwnership(&r.report, r.ownershipDomain)
	r.report = reporting.Normalize(r.report)
	wizard(ctx).note("Writing HTML, JSON and Markdown artifact reports")
	for _, warning := range r.report.Warnings {
		wizard(ctx).detail("Report warning", warning)
	}
	if e := r.saveBundle(ctx); e != nil {
		return e
	}
	if r.report.Metadata.Operation != "preview" {
		wizard(ctx).note("Saving inventory for the topology view")
		if e := reporting.SaveCache(r.cache, r.report); e != nil {
			return e
		}
	}
	if r.drift != nil {
		r.drift.Metadata.FinishedAt = r.report.Metadata.FinishedAt
		if err := reporting.SaveCache(r.driftPath, *r.drift); err != nil {
			return err
		}
	}
	wizard(ctx).heading("Feature artifact report")
	wizard(ctx).detail("HTML", filepath.Join(r.output, "artifacts.html"))
	wizard(ctx).detail("JSON / MD", r.output)
	return nil
}
func writeFeatureBundle(dir string, r reporting.Report, hints map[string]string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	for _, f := range []struct {
		ext   string
		write func(io.Writer, reporting.Report) error
	}{{"md", reporting.WriteMarkdown}, {"html", func(w io.Writer, report reporting.Report) error {
		return reporting.WriteHTMLWithAttachmentHints(w, report, hints)
	}}, {"json", reporting.WriteJSON}} {
		var b bytes.Buffer
		if e := f.write(&b, r); e != nil {
			return fmt.Errorf("render report: %w", e)
		}
		if e := atomicWrite(filepath.Join(dir, "artifacts."+f.ext), b.Bytes()); e != nil {
			return e
		}
	}
	return nil
}
