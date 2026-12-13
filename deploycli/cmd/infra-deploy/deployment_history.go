package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/indexreport"
	"github.com/lambdawalker/go.infra.composer/deploycli/internal/wizardweb"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

const (
	reportDirectoryTime = "20060102T150405.000000000Z"
	applyStatusFile     = "deployment-apply-status"
	maxHistoryReport    = 16 << 20
)

// deploymentHistory reads the latest finished deployment report of each outcome.
// The exact scope comes from verified saved settings or the active deployment.
func deploymentHistory(local string, scope reporting.Scope) []wizardweb.DeploymentHistoryRecord {
	return readDeploymentHistory(local, scope, false)
}

func readDeploymentHistory(local string, scope reporting.Scope, includeLastApply bool) []wizardweb.DeploymentHistoryRecord {
	if scope.Account == "" || scope.Region == "" || scope.Backend == "" || scope.Stack == "" ||
		!pattern(`^[a-z][a-z0-9-]{0,30}$`, scope.Environment) {
		return nil
	}
	root, err := os.OpenRoot(filepath.Dir(local))
	if err != nil {
		return nil
	}
	defer root.Close()
	path := filepath.Base(local)
	for _, part := range []string{"reports", scope.Environment} {
		info, err := root.Lstat(path)
		if err != nil || !info.IsDir() {
			return nil
		}
		path = filepath.Join(path, part)
	}
	info, err := root.Lstat(path)
	if err != nil || !info.IsDir() {
		return nil
	}
	environment, err := root.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer environment.Close()
	entries, err := fs.ReadDir(environment.FS(), ".")
	if err != nil {
		return nil
	}
	var ids []string
	var newest string
	var finished time.Time
	var teardowns []wizardweb.DeploymentHistoryRecord
	var inconclusive, success, failure, lastApply, cancelled *wizardweb.DeploymentHistoryRecord
	for _, entry := range slices.Backward(entries) {
		id := entry.Name()
		if !entry.IsDir() {
			continue
		}
		if _, err := time.Parse(reportDirectoryTime, id); err != nil {
			continue
		}
		data, err := readHistoryFile(environment, filepath.Join(id, "artifacts.json"), maxHistoryReport)
		if err != nil {
			continue
		}
		var report reporting.Report
		if err := json.Unmarshal(data, &report); err != nil || report.SchemaVersion != reporting.SchemaVersion ||
			report.Scope != scope || report.Metadata.FinishedAt.IsZero() {
			continue
		}
		if !includeLastApply && (report.Metadata.Operation == "deploy" || report.Metadata.Operation == "destroy") {
			ids = append(ids, id)
			if report.Metadata.FinishedAt.After(finished) {
				newest, finished = id, report.Metadata.FinishedAt
			}
		}
		if report.Metadata.Operation == "destroy" && (!includeLastApply || len(teardowns) == 0) {
			teardowns = append(teardowns, historyRecord(environment, id, report))
		}
		if report.Metadata.Operation != "deploy" {
			continue
		}
		if report.Metadata.Outcome == "failed" || report.Metadata.Outcome == "inconclusive" {
			record := historyRecord(environment, id, report)
			if check, ok := readHistoryCheck(environment, id, record); ok {
				report.Metadata.Outcome = "inconclusive"
				if inconclusive == nil {
					record.Outcome = "inconclusive"
					record.PendingVerification = check.description()
					record.Report = report
					record.Recheck = func(ctx context.Context, hints map[string]string) ([]wizardweb.DeploymentHistoryRecord, error) {
						return reconcileDeployment(ctx, local, scope, id, check, hints)
					}
					inconclusive = &record
				}
			}
		}
		if includeLastApply && lastApply == nil {
			record := historyRecord(environment, id, report)
			if inconclusive != nil && inconclusive.ID == id {
				record = *inconclusive
			}
			if record.ApplyStatus == "succeeded" {
				lastApply = &record
			}
		}
		switch report.Metadata.Outcome {
		case "cancelled":
			if cancelled == nil {
				record := historyRecord(environment, id, report)
				cancelled = &record
			}
		case "succeeded", "incomplete":
			if success == nil {
				record := historyRecord(environment, id, report)
				success = &record
			}
		case "failed":
			if failure == nil {
				record := historyRecord(environment, id, report)
				failure = &record
			}
		}
		if success != nil && failure != nil && includeLastApply && lastApply != nil && len(teardowns) > 0 {
			break
		}
	}
	var history []wizardweb.DeploymentHistoryRecord
	for _, record := range []*wizardweb.DeploymentHistoryRecord{success, failure, lastApply, cancelled, inconclusive} {
		if record != nil {
			history = append(history, *record)
		}
	}
	history = append(history, teardowns...)
	if len(ids) > 1 && len(history) > 0 {
		// Bind the confirmation to the exact set presented, including older reports
		// omitted from the per-outcome summary. Later reports cannot be removed.
		key := filepath.Base(reporting.CachePath("", scope)) + "-" + newest
		history[0].PruneKey = key
		history[0].Prune = func() ([]wizardweb.DeploymentHistoryRecord, error) {
			base, err := os.OpenRoot(filepath.Join(local, "reports", scope.Environment))
			if err != nil {
				return nil, err
			}
			defer base.Close()
			kept, err := readHistoryFile(base, filepath.Join(newest, "artifacts.json"), maxHistoryReport)
			if err != nil {
				return nil, err
			}
			var retained reporting.Report
			if json.Unmarshal(kept, &retained) != nil || retained.Scope != scope || !retained.Metadata.FinishedAt.Equal(finished) {
				return nil, errors.New("latest history report changed")
			}
			for _, id := range ids {
				if id == newest {
					continue
				}
				data, err := readHistoryFile(base, filepath.Join(id, "artifacts.json"), maxHistoryReport)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return deploymentHistory(local, scope), err
				}
				var r reporting.Report
				if json.Unmarshal(data, &r) != nil || r.Scope != scope || r.Metadata.FinishedAt.IsZero() || (r.Metadata.Operation != "deploy" && r.Metadata.Operation != "destroy") {
					continue
				}
				if err := base.RemoveAll(id); err != nil {
					return deploymentHistory(local, scope), err
				}
			}
			return deploymentHistory(local, scope), nil
		}
	}
	return history
}

func readHistoryFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}

func historyRecord(root *os.Root, id string, report reporting.Report) wizardweb.DeploymentHistoryRecord {
	entry := wizardweb.DeploymentHistoryEntry{ReadinessVerified: len(report.IssueLogs["readiness_verified"]) > 0, PublicationSkipped: slices.Contains(report.Warnings, "discovery_publication_skipped"), ID: id, Operation: report.Metadata.Operation, Outcome: report.Metadata.Outcome,
		FinishedAt: report.Metadata.FinishedAt, Dirty: report.Metadata.Dirty}
	if pattern(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`, report.Metadata.Revision) {
		entry.Revision = report.Metadata.Revision
	}
	if entry.Outcome != "failed" {
		entry.ApplyStatus = "succeeded"
	}
	if status, err := readHistoryFile(root, filepath.Join(id, applyStatusFile), 32); err == nil {
		switch string(status) {
		case "not-started", "failed", "succeeded":
			entry.ApplyStatus = string(status)
		}
	}
	for _, artifact := range report.Artifacts {
		switch artifact.PlannedAction {
		case "create":
			entry.Created++
		case "update":
			entry.Updated++
		case "replace", "create-replacement", "delete-replaced":
			entry.Replaced++
		case "delete":
			entry.Deleted++
		case "", "same":
		default:
			entry.Other++
		}
	}
	return wizardweb.DeploymentHistoryRecord{DeploymentHistoryEntry: entry, Report: report}
}

func (r *featureReport) recordDeploymentHistory(ctx context.Context) {
	if r.report.Metadata.Operation != "deploy" {
		return
	}
	applyStatus := "not-started"
	if r.applyCompleted {
		applyStatus = "succeeded"
	} else if r.applied {
		applyStatus = "failed"
	}
	// The artifact bundle is authoritative. This optional marker distinguishes
	// apply failures from failures later in deployment, such as readiness checks.
	_ = atomicWrite(filepath.Join(r.output, applyStatusFile), []byte(applyStatus))
	if session := wizard(ctx).browser; session != nil {
		session.SetDeploymentHistory(deploymentHistory(r.local, r.report.Scope))
	}
}

func (r *featureReport) saveBundle(ctx context.Context) error {
	report := r.report
	if r.cli.hasSharedIndex() && report.Scope.Project == r.cli.spec.DiscoveryStack.PulumiProject {
		report = indexreport.Group(report)
	}
	if err := writeFeatureBundle(r.output, report, r.cli.spec.ArtifactAttachments); err != nil {
		return err
	}
	r.recordDeploymentHistory(ctx)
	return nil
}

// saveEarlyDeploymentFailure records a verified target even when preparation
// fails before a normal artifact report can read the stack. It leaves the
// inventory cache intact because no evidence was collected for this attempt.
func (cli deployCLI) saveEarlyDeploymentFailure(ctx context.Context, root, dir, stack, local string, target Settings, started time.Time, runErr error) error {
	if runErr == nil || errors.Is(runErr, context.Canceled) || ctx.Err() != nil {
		return nil
	}
	attempt := cli.beginFeatureReport(ctx, root, dir, stack, local, target, "deploy", started)
	attempt.report.Metadata.Outcome = "failed"
	attempt.report.Metadata.FinishedAt = time.Now().UTC()
	attempt.warn("deployment_preparation_failed")
	attempt.diagnostic(ctx, "deployment_preparation_failed", "Prepare deployment", runErr)
	return attempt.saveBundle(ctx)
}
