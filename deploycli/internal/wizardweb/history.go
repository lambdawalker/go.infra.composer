package wizardweb

import (
	"bytes"
	"net/http"
	"time"

	"github.com/lambdawalker/go.infra.composer/deploycli/internal/indexreport"
	"github.com/lambdawalker/go.infra.composer/reporting"
)

type DeploymentHistoryEntry struct {
	Operation   string    `json:"operation,omitempty"`
	ID          string    `json:"id"`
	FinishedAt  time.Time `json:"finishedAt"`
	Revision    string    `json:"revision,omitempty"`
	Dirty       bool      `json:"dirty,omitempty"`
	Outcome     string    `json:"outcome"`
	ApplyStatus string    `json:"applyStatus,omitempty"`
	Created     int       `json:"created"`
	Updated     int       `json:"updated"`
	Replaced    int       `json:"replaced"`
	Deleted     int       `json:"deleted"`
	Other       int       `json:"other"`
}

type DeploymentHistoryRecord struct {
	DeploymentHistoryEntry
	Report reporting.Report `json:"-"`
}

func (s *Session) RefreshTeardown(report reporting.Report, history []DeploymentHistoryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if report.Scope.Environment != s.targetScope() {
		return
	}
	s.setInventory(report, "pulumi-state")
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
