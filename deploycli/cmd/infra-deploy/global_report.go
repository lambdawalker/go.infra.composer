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

func recordedArtifacts(private string, scope reporting.Scope) *int {
	path := reporting.CachePath(filepath.Join(private, "reports"), scope)
	report, err := reporting.LoadCache(path, scope)
	if err != nil {
		return nil
	}
	count := len(report.Artifacts)
	return &count
}

func (cli deployCLI) globalReport(ctx context.Context, root, project, live string) ([]wizardweb.StackStatus, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(home, ".infra-composer")
	entries, err := os.ReadDir(filepath.Join(base, "_deployments"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	current := cli.spec.registeredProject(root, base, project)
	rows := []wizardweb.StackStatus{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		d, err := readDeploymentRecord(filepath.Join(base, "_deployments", e.Name()))
		if err != nil || d.Name+".json" != e.Name() {
			continue
		}
		if live != "" && live != d.Name {
			continue
		}
		row := wizardweb.StackStatus{Repository: d.Repository, Deployment: d.Name, Current: d.Name == current, Apply: "Unrecorded", Health: "Unchecked", Publication: "Unchecked"}
		dir := filepath.Join(base, d.Name)
		var idx sharedIndexRecord
		published := map[string]int64{}
		checked := false
		if d.IndexProject != "" {
			r := row
			r.Name = "Shared index"
			r.Stack = d.IndexProject
			if readDeploymentJSON(filepath.Join(dir, "shared", "index.json"), &idx) == nil && idx.Deployment == d.Name {
				r.Stack = idx.Stack
				r.Region = idx.Region
				r.ArtifactCount = recordedArtifacts(filepath.Join(dir, "shared"), reporting.Scope{Repository: "github.com/" + d.Repository, Project: idx.PulumiProject, Environment: "shared-index", Account: idx.Account, Region: idx.Region, Backend: idx.Backend, Stack: idx.Stack})
				if !idx.AppliedAt.IsZero() {
					r.Apply = "Applied"
				}
				if !idx.CheckedAt.IsZero() {
					r.Health = idx.Status
					r.Checked = idx.CheckedAt.Format(time.RFC3339)
					r.Attention = idx.Status == "failed"
				}
				if live != "" && (discoveryTarget{URL: idx.URL, Region: idx.Region}).validate() == nil {
					directory, err := reportDirectory(ctx, idx.URL)
					r.Checked = time.Now().UTC().Format(time.RFC3339)
					if err != nil {
						r.Health = "Unable to verify directory"
						r.Attention = true
					} else {
						checked = true
						r.Health = "Directory valid"
						r.Attention = false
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
			if readDeploymentJSON(filepath.Join(private, "applied.json"), &receipt) == nil && receipt.Version == 1 && receipt.Environment == r.Name && receipt.Project == d.Name && !receipt.AppliedAt.IsZero() {
				r.Apply = "Applied"
				r.Stack = receipt.Stack
				r.Region = receipt.Region
				r.ArtifactCount = recordedArtifacts(private, reporting.Scope{Repository: "github.com/" + d.Repository, Project: d.PulumiProject, Environment: r.Name, Account: receipt.Account, Region: receipt.Region, Backend: receipt.Backend, Stack: receipt.Stack})
			}
			if checked {
				if rev, ok := published[r.Name]; ok {
					r.Publication = fmt.Sprintf("Published · revision %d", rev)
				} else {
					r.Publication = "Unpublished"
					r.Attention = r.Apply == "Applied"
				}
				r.Checked = time.Now().UTC().Format(time.RFC3339)
			}
			probe := cli.spec.Discovery
			if probe == nil {
				probe = cli.spec.HealthCheck
			}
			if live != "" && probe != nil && d.Repository == strings.ToLower(cli.spec.Repository) && probe.ProbeMethod == http.MethodGet {
				if raw, err := os.ReadFile(filepath.Join(private, "outputs.json")); err == nil {
					if conf, err := probe.fromOutputs(raw); err == nil {
						r.Probe = "GET " + probe.ProbePath + fmt.Sprintf(" · expected HTTP %d", probe.ProbeStatus)
						code, err := reportGet(ctx, strings.TrimRight(conf.APIURL, "/")+probe.ProbePath, nil)
						r.Checked = time.Now().UTC().Format(time.RFC3339)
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
			rows = append(rows, r)
		}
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
