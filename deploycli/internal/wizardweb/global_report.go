package wizardweb

import (
	"context"
	"encoding/json"
	"github.com/lambdawalker/go.infra.composer/discovery"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type StackStatus struct {
	Attempt, Changes                                                                *DeploymentHistoryEntry
	AttemptPublication, EndpointURL, EndpointChecked, DiscoveryChecked              string
	Region                                                                          string
	ArtifactCount                                                                   *int
	Repository, Deployment, Name, Stack, Apply, Health, Publication, Checked, Probe string
	Attention, Current                                                              bool
}

type ReportReader func(context.Context, string) ([]StackStatus, error)

func (s *Session) SetReportReader(read ReportReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reportReader = read
}

func (s *Session) globalReport(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	read, locked := s.reportReader, s.vaultLocked()
	s.mu.Unlock()
	if locked {
		http.Error(w, "Unlock the wizard to view the report", 403)
		return
	}
	if read == nil {
		http.Error(w, "Wizard is starting", 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		// A deployment can contain several endpoints that time out independently.
		_ = http.NewResponseController(w).SetWriteDeadline(deadline.Add(2 * time.Second))
	}
	rows, err := read(ctx, r.URL.Query().Get("refresh"))
	if err != nil {
		http.Error(w, "Could not read the deployment registry", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rows)
}

func (s *Session) globalAttemptReport(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	locked := s.vaultLocked()
	s.mu.Unlock()
	if locked {
		http.Error(w, "Unlock the wizard", 403)
		return
	}
	q := r.URL.Query()
	deployment, env, id := q.Get("deployment"), q.Get("env"), q.Get("id")
	_, err := time.Parse("20060102T150405.000000000Z", id)
	if err != nil || !filepath.IsLocal(deployment) || filepath.Base(deployment) != deployment || strings.HasPrefix(deployment, ".") || !discovery.ValidEnvironment(env) {
		http.NotFound(w, r)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	base := filepath.Join(home, ".infra-composer", deployment)
	if q.Get("index") == "true" && env == "shared-index" {
		base = filepath.Join(base, "shared")
	}
	root, err := os.OpenRoot(filepath.Join(base, "reports", env))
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
