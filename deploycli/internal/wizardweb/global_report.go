package wizardweb

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

type StackStatus struct {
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
