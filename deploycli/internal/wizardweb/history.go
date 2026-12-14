package wizardweb

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/indexreport"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

type DeploymentHistoryEntry struct {
	PendingVerification string    `json:"pendingVerification,omitempty"`
	PruneKey            string    `json:"pruneKey,omitempty"`
	ReadinessVerified   bool      `json:"readinessVerified,omitempty"`
	PublicationSkipped  bool      `json:"publicationSkipped,omitempty"`
	Operation           string    `json:"operation,omitempty"`
	ID                  string    `json:"id"`
	FinishedAt          time.Time `json:"finishedAt"`
	Revision            string    `json:"revision,omitempty"`
	Dirty               bool      `json:"dirty,omitempty"`
	Outcome             string    `json:"outcome"`
	ApplyStatus         string    `json:"applyStatus,omitempty"`
	Created             int       `json:"created"`
	Updated             int       `json:"updated"`
	Replaced            int       `json:"replaced"`
	Deleted             int       `json:"deleted"`
	Other               int       `json:"other"`
}

type DeploymentHistoryRecord struct {
	Prune func() ([]DeploymentHistoryRecord, error) `json:"-"`
	DeploymentHistoryEntry
	Recheck func(context.Context, map[string]string) ([]DeploymentHistoryRecord, error) `json:"-"`
	Report  reporting.Report                                                            `json:"-"`
}

func (s *Session) RefreshTeardown(report reporting.Report, history []DeploymentHistoryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if report.Scope.Environment != s.targetScope() {
		return
	}
	source := "pulumi-state"
	if report.Metadata.Outcome == "succeeded" || report.Metadata.Outcome == "incomplete" {
		source = "teardown"
	}
	s.setInventory(report, source)
	s.view.Drift = nil
	s.view.Changes, s.view.Total, s.view.Reviewed, s.view.ChangeCountsByOwner = nil, 0, false, nil
	s.setDeploymentHistory(history)
	s.view.Revision++
}

func (s *Session) SetDeploymentHistory(records []DeploymentHistoryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setDeploymentHistory(records)
	s.view.Revision++
}

func (s *Session) setDeploymentHistory(records []DeploymentHistoryRecord) {
	s.history = nil
	s.view.DeploymentHistory = nil
	for _, record := range records {
		if record.Report.Scope.Environment == s.targetScope() {
			s.history = append(s.history, record)
			s.view.DeploymentHistory = append(s.view.DeploymentHistory, record.DeploymentHistoryEntry)
		}
	}
}

func (s *Session) historyReport(id string) (reporting.Report, map[string]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.vaultLocked() {
		for _, record := range s.history {
			if record.ID == id && record.Report.Scope.Environment == s.targetScope() {
				report := record.Report
				if s.view.IndexSelected {
					report = indexreport.Group(reporting.Normalize(report))
				}
				return report, s.artifactAttachments, true
			}
		}
	}
	return reporting.Report{}, nil, false
}

func (s *Session) downloadHistoryReport(w http.ResponseWriter, r *http.Request) {
	report, hints, ok := s.historyReport(r.URL.Query().Get("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var page bytes.Buffer
	if err := reporting.WriteHTMLWithAttachmentHints(&page, report, hints); err != nil {
		http.Error(w, "Could not render the artifact report", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="artifacts.html"`)
	w.Write(page.Bytes())
}

func (s *Session) recheckHistory(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID string `json:"id"`
	}
	if !decodeReply(w, r, &request) {
		http.Error(w, "Invalid request", 400)
		return
	}
	s.mu.Lock()
	var latest DeploymentHistoryRecord
	for _, record := range s.history {
		if record.ID > latest.ID {
			latest = record
		}
	}
	if s.vaultLocked() || latest.ID != request.ID || latest.Recheck == nil || s.recheckingHistory {
		s.mu.Unlock()
		http.Error(w, "History changed", 409)
		return
	}
	s.recheckingHistory = true
	hints := s.artifactAttachments
	s.mu.Unlock()
	records, err := latest.Recheck(r.Context(), hints)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recheckingHistory = false
	if err != nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	for _, record := range s.history {
		if record.ID == latest.ID && record.Report.Scope == latest.Report.Scope {
			s.setDeploymentHistory(records)
			s.view.Revision++
			break
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Session) pruneHistory(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Key string `json:"key"`
	}
	if !decodeReply(w, r, &request) {
		http.Error(w, "Invalid request", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.vaultLocked() && !s.recheckingHistory {
		for _, record := range s.history {
			if record.Prune != nil && record.PruneKey == request.Key {
				records, err := record.Prune()
				if records != nil {
					s.setDeploymentHistory(records)
					s.view.Revision++
				}
				if err != nil {
					http.Error(w, "Could not remove all older reports. Refresh history and retry.", 500)
					return
				}
				w.WriteHeader(204)
				return
			}
		}
	}
	http.Error(w, "History changed or verification is in progress. Try again.", 409)
}
