package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/discovery"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

type healthObservation struct {
	URL, Method string
	Expected    int
	Passed      bool
	At          time.Time
}

func addRecordedStatus(row *wizardweb.StackStatus, dir, private string, scope reporting.Scope) {
	for _, entry := range readDeploymentHistory(dir, scope, true) {
		e := entry.DeploymentHistoryEntry
		if row.Attempt == nil || e.FinishedAt.After(row.Attempt.FinishedAt) {
			row.Attempt = &e
			row.AttemptDir = filepath.Join(dir, "reports", scope.Environment)
			row.AttemptPublication = ""
			for _, w := range entry.Report.Warnings {
				switch w {
				case "discovery_publication_skipped":
					row.AttemptPublication = "Publication skipped"
				case "discovery_publication_failed":
					row.AttemptPublication = "Publication failed"
				}
			}
		}
		if e.Operation != "destroy" && e.ApplyStatus == "succeeded" && (row.Changes == nil || e.FinishedAt.After(row.Changes.FinishedAt)) {
			row.Changes = &e
		}
	}
	if row.Attempt != nil && row.Attempt.Outcome == "failed" {
		row.Attention = true
	}

	path := reporting.CachePath(filepath.Join(private, "reports"), scope)
	report, err := reporting.LoadCache(path, scope)
	if err != nil {
		return
	}
	count := len(report.Artifacts)
	row.ArtifactCount = &count
}

// A completed destroy is evidence about managed resources even when post-destroy
// inventory collection was incomplete. A newer apply receipt supersedes it.
func showRemoved(row *wizardweb.StackStatus, applied time.Time, indexRemoved bool) bool {
	attempt := row.Attempt
	removed := attempt != nil && attempt.Operation == "destroy" && attempt.ApplyStatus == "succeeded" && !applied.After(attempt.FinishedAt)
	if !removed && !indexRemoved {
		return false
	}
	row.Apply = "Resources removed by teardown"
	row.Health = "Absent after teardown"
	row.Publication = "Removed from discovery"
	if row.Name == "Shared index" {
		row.Publication = "Directory removed"
	}
	row.Attention = attempt != nil && attempt.Outcome == "failed"
	row.EndpointURL, row.Probe, row.EndpointChecked, row.DiscoveryChecked, row.Checked = "", "", "", "", ""
	row.ArtifactCount = nil
	if removed {
		row.Checked = attempt.FinishedAt.Format(time.RFC3339)
	}
	return true
}

// Keep a running wizard on its verified deployment even if another launch
// changes the checkout pointer. Revalidate the registration on each read.
func (cli deployCLI) bindGlobalReport(session *wizardweb.Session, root, name string) {
	session.SetReportReader(name, func(ctx context.Context, live string) ([]wizardweb.StackStatus, error) {
		return cli.globalReport(ctx, root, name, live)
	})
}

func (cli deployCLI) globalReport(ctx context.Context, root, project, live string) ([]wizardweb.StackStatus, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(home, ".infra-composer")
	current := cli.spec.registeredProject(root, base, project)
	rows := []wizardweb.StackStatus{}
	if current == "" || (live != "" && live != current) {
		return rows, nil
	}
	// Resolve only this deployment. The refresh parameter may request live
	// checks for it, but never selects another entry from the user's registry.
	d := cli.spec.deploymentRecord(current)
	row := wizardweb.StackStatus{Repository: d.Repository, Deployment: current, Current: true, Apply: "No apply receipt", Health: "Unchecked", Publication: "Unchecked"}
	dir := filepath.Join(base, current)
	local := dir
	if !cli.spec.DeploymentRegistry {
		local = filepath.Join(root, ".deploy")
	}

	published := map[string]int64{}
	checked := false
	directoryAt := ""
	if cli.hasSharedIndex() {
		r := row
		r.Name = "Shared index"
		r.Stack = cli.spec.sharedIndexSpec(current).Stack
		if idx, err := cli.savedSharedIndex(dir, current); err == nil {
			r.Stack = idx.Stack
			r.Region = idx.Region
			if (discoveryTarget{URL: idx.URL, Region: idx.Region}).validate() == nil {
				r.EndpointURL = idx.URL
			}
			addRecordedStatus(&r, filepath.Join(dir, "shared"), filepath.Join(dir, "shared"), reporting.Scope{Repository: cli.owner(), Project: idx.PulumiProject, Environment: "shared-index", Account: idx.Account, Region: idx.Region, Backend: idx.Backend, Stack: idx.Stack})
			if !showRemoved(&r, idx.AppliedAt, idx.Status == "removed") {
				if !idx.AppliedAt.IsZero() {
					r.Apply = "Applied"
				}
				if !idx.CheckedAt.IsZero() {
					r.Health = idx.Status
					r.Checked = idx.CheckedAt.Format(time.RFC3339)
					r.EndpointChecked = r.Checked
					r.Attention = r.Attention || idx.Status == "failed"
				}
				if live != "" && (discoveryTarget{URL: idx.URL, Region: idx.Region}).validate() == nil {
					directory, err := reportDirectory(ctx, idx.URL)
					r.Checked = time.Now().UTC().Format(time.RFC3339)
					directoryAt = r.Checked
					r.EndpointChecked = r.Checked
					r.DiscoveryChecked = r.Checked
					if err != nil {
						r.Health = "Unable to verify directory"
						r.Attention = true
					} else {
						checked = true
						r.Health = "Directory valid"
						r.Attention = r.Attempt != nil && r.Attempt.Outcome == "failed"
						r.Publication = fmt.Sprintf("%d environments", len(directory.Environments))
						if len(directory.Environments) == 1 {
							r.Publication = "1 environment"
						}
						for _, env := range directory.Environments {
							published[env.ID] = env.Revision
						}
					}
				}
			}
		}
		rows = append(rows, r)
	}
	envs, _ := os.ReadDir(filepath.Join(dir, "environments"))
	for _, env := range envs {
		if !env.IsDir() || !discovery.ValidEnvironment(env.Name()) {
			continue
		}
		r := row
		r.Name = env.Name()
		private := filepath.Join(dir, "environments", r.Name)
		var receipt deploymentReceipt
		if readDeploymentJSON(filepath.Join(private, "applied.json"), &receipt) == nil && receipt.Version == 1 && receipt.Environment == r.Name && receipt.Project == current && receipt.Stack == cli.spec.stackName(current, r.Name) && !receipt.AppliedAt.IsZero() {
			r.Apply = "Applied"
			r.Stack = receipt.Stack
			r.Region = receipt.Region
			addRecordedStatus(&r, local, private, reporting.Scope{Repository: cli.owner(), Project: d.PulumiProject, Environment: r.Name, Account: receipt.Account, Region: receipt.Region, Backend: receipt.Backend, Stack: receipt.Stack})
		} else {
			var target Settings
			if readDeploymentJSON(filepath.Join(private, "settings.json"), &target) == nil && target.Version == 1 && target.Environment == r.Name {
				r.Region = target.Region
				r.Stack = cli.spec.stackName(current, r.Name)
				addRecordedStatus(&r, local, private, reporting.Scope{Repository: cli.owner(), Project: d.PulumiProject, Environment: r.Name, Account: target.Account, Region: target.Region, Backend: target.Backend, Stack: r.Stack})
			}
		}
		if showRemoved(&r, receipt.AppliedAt, false) {
			rows = append(rows, r)
			continue
		}
		var publication struct {
			Revision int64
			At       time.Time
		}
		if readDeploymentJSON(filepath.Join(private, "published-revision.json"), &publication) == nil && publication.Revision > 0 {
			r.Publication = fmt.Sprintf("Published · revision %d", publication.Revision)
			if r.Apply != "Applied" {
				r.Publication = fmt.Sprintf("Last recorded publication · revision %d", publication.Revision)
			}
			r.DiscoveryChecked = publication.At.UTC().Format(time.RFC3339)
		}
		if directoryAt != "" && !checked {
			r.Attention = true
		}
		if checked {
			if rev, ok := published[r.Name]; ok {
				r.Publication = fmt.Sprintf("Published · revision %d", rev)
			} else {
				r.Publication = "Unpublished"
				r.Attention = r.Attention || r.Apply == "Applied"
			}
			r.Checked = directoryAt
			r.DiscoveryChecked = directoryAt
		}
		probe := cli.spec.Discovery
		if probe == nil {
			probe = cli.spec.HealthCheck
		}
		if probe != nil && probe.ProbeMethod == http.MethodGet {
			if raw, err := os.ReadFile(filepath.Join(private, "outputs.json")); err == nil {
				if conf, err := probe.fromOutputs(raw); err == nil {
					r.Probe = "GET " + probe.ProbePath + fmt.Sprintf(" · expected HTTP %d", probe.ProbeStatus)
					r.EndpointURL = strings.TrimRight(conf.APIURL, "/") + probe.ProbePath
					var observation healthObservation
					if readDeploymentJSON(filepath.Join(private, "endpoint-check.json"), &observation) == nil && observation.URL == r.EndpointURL && observation.Method == probe.ProbeMethod && observation.Expected == probe.ProbeStatus && !observation.At.IsZero() {
						r.EndpointChecked = observation.At.UTC().Format(time.RFC3339)
						if observation.Passed {
							r.Health = fmt.Sprintf("HTTP %d", probe.ProbeStatus)
						} else {
							r.Health = "Readiness failed"
							if live == "" {
								r.Attention = true
							}
						}
					}
					if live != "" {
						code, err := reportGet(ctx, r.EndpointURL, nil)
						r.Checked = time.Now().UTC().Format(time.RFC3339)
						r.EndpointChecked = r.Checked
						if err != nil {
							r.Health = "Unable to check"
							r.Attention = true
						} else {
							r.Health = fmt.Sprintf("HTTP %d", code)
							r.Attention = r.Attention || code != probe.ProbeStatus
						}
					}
				}
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func reportGet(ctx context.Context, address string, dest *discovery.Index) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	client := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if dest != nil && res.StatusCode == 200 {
		raw, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		if err != nil || len(raw) > 1<<20 {
			return 0, errors.New("invalid directory")
		}
		err = json.Unmarshal(raw, dest)
		if err != nil {
			return 0, err
		}
	}
	return res.StatusCode, nil
}
func reportDirectory(ctx context.Context, address string) (discovery.Index, error) {
	var dir discovery.Index
	code, err := reportGet(ctx, address, &dir)
	if err == nil && (code != 200 || dir.SchemaVersion != 1 || dir.Environments == nil) {
		err = errors.New("invalid directory")
	}
	return dir, err
}
