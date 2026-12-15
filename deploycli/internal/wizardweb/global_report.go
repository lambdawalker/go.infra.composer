package wizardweb

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/lambdawalker/go.infra.composer/discovery"
)

type StackStatus struct {
	AttemptDir                                                                      string `json:"-"`
	Attempt, Changes                                                                *DeploymentHistoryEntry
	AttemptPublication, EndpointURL, EndpointChecked, DiscoveryChecked              string
	Region                                                                          string
	ArtifactCount                                                                   *int
	Repository, Deployment, Name, Stack, Apply, Health, Publication, Checked, Probe string
	Attention, Current                                                              bool
}

type ReportReader func(context.Context, string) ([]StackStatus, error)

func (s *Session) SetReportReader(deployment string, read ReportReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.ReportDeployment != deployment {
		s.view.ReportDeployment = deployment
		s.view.Revision++
	}
	s.reportReader = read
}

func (s *Session) reportAccess() (string, ReportReader, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view.ReportDeployment, s.reportReader, s.vaultLocked()
}

func (s *Session) globalReport(w http.ResponseWriter, r *http.Request) {
	deployment, read, locked := s.reportAccess()
	if locked {
		http.Error(w, "Unlock the wizard to view the report", 403)
		return
	}
	live := r.URL.Query().Get("refresh")
	if live != "" && live != deployment {
		http.NotFound(w, r)
		return
	}
	if deployment == "" || read == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]StackStatus{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		// A deployment can contain several endpoints that time out independently.
		_ = http.NewResponseController(w).SetWriteDeadline(deadline.Add(2 * time.Second))
	}
	rows, err := read(ctx, live)
	if err != nil {
		http.Error(w, "Could not read the deployment registry", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rows)
}

func (s *Session) globalAttemptReport(w http.ResponseWriter, r *http.Request) {
	deployment, read, locked := s.reportAccess()
	if locked {
		http.Error(w, "Unlock the wizard", 403)
		return
	}
	q := r.URL.Query()
	env, id := q.Get("env"), q.Get("id")
	_, err := time.Parse("20060102T150405.000000000Z", id)
	if deployment == "" || read == nil || q.Get("deployment") != deployment || err != nil || !discovery.ValidEnvironment(env) {
		http.NotFound(w, r)
		return
	}
	if q.Get("index") == "true" {
		if env != "shared-index" {
			http.NotFound(w, r)
			return
		}
		env = "Shared index"
	}
	// Only offer an attempt from the active deployment's verified history.
	// The browser cannot supply a filesystem location or trigger a live probe.
	rows, err := read(r.Context(), "")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var dir string
	for _, row := range rows {
		if row.Deployment == deployment && row.Name == env && row.Attempt != nil && row.Attempt.ID == id {
			dir = row.AttemptDir
			break
		}
	}
	if dir == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(filepath.Join(id, "artifacts.html"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", `attachment; filename="deployment-report.html"`)
	http.ServeContent(w, r, "artifacts.html", time.Time{}, f)
}
