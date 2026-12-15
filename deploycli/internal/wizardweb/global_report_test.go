package wizardweb

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobalReportRefreshAndDownloadsStayInSessionDeployment(t *testing.T) {
	s := newSession("test", func() {})
	h := s.handler(testHost, "test")
	get := func(path string, status int) string {
		t.Helper()
		got := request(h, http.MethodGet, "/api/global-report"+path, testHost, "", "test", "")
		if got.Code != status {
			t.Fatalf("%s returned %d, want %d", path, got.Code, status)
		}
		return strings.TrimSpace(got.Body.String())
	}
	if got := get("", http.StatusOK); got != "[]" {
		t.Fatalf("unbound wizard returned %s", got)
	}
	const id = "20261215T123456.000000000Z"
	const attempt = "/attempt?id=" + id + "&env=dev&deployment="
	get(attempt+"email-ibis", http.StatusNotFound)
	rows := []StackStatus{}
	for _, name := range []string{"Shared index", "dev"} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id, "artifacts.html"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, StackStatus{Deployment: "email-ibis", Name: name, Current: true,
			Attempt: &DeploymentHistoryEntry{ID: id}, AttemptDir: dir})
	}
	var reads []string
	s.SetReportReader("email-ibis", func(_ context.Context, live string) ([]StackStatus, error) {
		reads = append(reads, live)
		return rows, nil
	})
	for _, other := range []string{"email-fox", "test-fox"} {
		get("?refresh="+other, http.StatusNotFound)
		get(attempt+other, http.StatusNotFound)
	}
	if len(reads) != 0 {
		t.Fatalf("read other deployments %v", reads)
	}
	if got := get("?refresh=email-ibis", http.StatusOK); !strings.Contains(got, "email-ibis") || strings.Contains(got, "AttemptDir") {
		t.Fatalf("unexpected public report %s", got)
	}
	if got := get(attempt+"email-ibis", http.StatusOK); got != "dev" {
		t.Fatalf("environment report = %q", got)
	}
	if got := get("/attempt?id="+id+"&env=shared-index&index=true&deployment=email-ibis", http.StatusOK); got != "Shared index" {
		t.Fatalf("index report = %q", got)
	}
	get(attempt+"email-ibis&index=true", http.StatusNotFound)
	get(strings.Replace(attempt, "env=dev", "env=qa", 1)+"email-ibis", http.StatusNotFound)
	get(strings.Replace(attempt, "123456", "123457", 1)+"email-ibis", http.StatusNotFound)
	if reads[0] != "email-ibis" || strings.Join(reads[1:], "") != "" {
		t.Fatalf("unexpected live checks %v", reads)
	}
}
