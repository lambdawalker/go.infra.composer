package wizardweb

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestIndexTabScopesActionsInventoryAndHistory(t *testing.T) {
	s := newSession("test", func() {})
	index := EnvironmentTarget{Index: &SharedIndex{Status: "setup"}, Actions: []Option{{Value: "deploy-index"}}, Inventory: reporting.Report{Scope: reporting.Scope{Environment: "shared-index", Stack: "directory"}}, Fields: []Field{{Name: "index-bucket", Value: "state-bucket"}}}
	environment := EnvironmentTarget{Index: index.Index, Actions: []Option{{Value: "status"}}, Inventory: reporting.Report{Scope: reporting.Scope{Environment: "dev", Stack: "app"}}}
	s.ConfigureEnvironments("dev", []Environment{{Name: "dev"}}, true, func(mode, name string) (EnvironmentTarget, error) {
		if mode == "index" {
			return index, nil
		}
		return environment, nil
	})
	s.ConfigureIndex(index, true)
	if !s.view.IndexSelected || s.view.Environment != "" || s.view.Inventory.Stack != "directory" {
		t.Fatalf("index workspace: %+v", s.view)
	}
	s.view.Prompt = &Prompt{ID: s.view.Revision, Kind: "actions", Options: index.Actions}
	s.response = make(chan reply, 1)
	handler := s.handler(testHost, "secret")
	post := func(path, body string) int {
		return request(handler, http.MethodPost, path, testHost, "http://"+testHost, "secret", body).Code
	}
	if code := post("/api/answer", fmt.Sprintf(`{"id":%d,"value":"deploy"}`, s.view.Prompt.ID)); code != http.StatusConflict {
		t.Fatal("environment deploy accepted in index tab", code)
	}
	old := s.view.Prompt.ID
	if err := s.selectEnvironment(old, "switch", "dev"); err != nil {
		t.Fatal(err)
	}
	if s.view.IndexSelected || s.view.Inventory.Stack != "app" || len(s.view.Prompt.Options) != 1 || s.view.Prompt.Options[0].Value != "status" {
		t.Fatal("index data leaked into environment")
	}
	if code := post("/api/answer", fmt.Sprintf(`{"id":%d,"value":"deploy-index"}`, old)); code != http.StatusConflict {
		t.Fatal("stale index action accepted", code)
	}
	if code := post("/api/answer", fmt.Sprintf(`{"id":%d,"value":"deploy"}`, s.view.Prompt.ID)); code != http.StatusConflict {
		t.Fatal("blocked environment deploy accepted", code)
	}
	if err := s.selectEnvironment(s.view.Prompt.ID, "index", ""); err != nil {
		t.Fatal(err)
	}
	if s.view.Inventory.Stack != "directory" || s.view.SettingsFields[0].Value != "state-bucket" {
		t.Fatal("index workspace did not restore")
	}
}

func TestSharedCredentialRibbonsFollowEveryStackWithoutLeakingValues(t *testing.T) {
	s := newSession("test", func() {})
	s.SetCommonPasswordSaved(map[string]bool{"credential.cloudflare": true, "credential.github": true})
	fields := []Field{{Name: "credential.cloudflare", Kind: "password", Value: "must-not-escape"}, {Name: "credential.github", Kind: "password"}, {Name: "pulumi-passphrase", Kind: "password"}}
	s.ConfigureIndex(EnvironmentTarget{Fields: fields, Index: &SharedIndex{Status: "setup"}}, true)
	for _, f := range s.snapshot().SettingsFields {
		if f.Value != "" || (f.Name != "pulumi-passphrase" && !f.Saved) {
			t.Fatalf("unsafe shared fields: %+v", f)
		}
	}
	s.mu.Lock()
	s.view.IndexSelected = false
	s.view.Environment = "qa"
	s.mu.Unlock()
	s.SetPasswordSaved(map[string]bool{"credential.cloudflare": false, "pulumi-passphrase": true})
	s.SetSettingsFields(fields)
	for _, f := range s.snapshot().SettingsFields {
		if f.Value != "" || !f.Saved {
			t.Fatalf("missing environment ribbon: %+v", f)
		}
	}
}
