package wizardweb

import (
	"errors"
	"slices"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

type Environment struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type EnvironmentTarget struct {
	Inventory   reporting.Report
	Drift       reporting.Report
	Source      string
	Fields      []Field
	History     []DeploymentHistoryRecord
	Directories []DeploymentDirectory
	Actions     []Option
	Index       *SharedIndex
}

// SharedIndex describes the deployment prerequisite, independently of an environment.
type SharedIndex struct {
	Status  string `json:"status"`
	Ready   bool   `json:"ready"`
	Message string `json:"message,omitempty"`
}

func (s *Session) IndexSelected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view.IndexSelected
}

func (s *Session) ConfigureIndex(target EnvironmentTarget, selectIndex bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view.SharedIndex = target.Index
	if selectIndex || s.view.IndexSelected {
		s.view.IndexSelected = true
		s.view.Environment = ""
		s.setTarget(target)
	}
	s.view.Revision++
}

func (s *Session) setTarget(target EnvironmentTarget) {
	s.setInventory(target.Inventory, target.Source)
	s.setDrift(target.Drift)
	s.setDeploymentHistory(target.History)
	s.setSettingsFields(target.Fields)
	s.view.Folders = slices.Clone(target.Directories)
	if target.Actions != nil {
		s.view.ActionOptions = slices.Clone(target.Actions)
	}
	if target.Index != nil {
		s.view.SharedIndex = target.Index
	}
}

func (s *Session) targetScope() string {
	if s.view.IndexSelected {
		return "shared-index"
	}
	return s.view.Environment
}

var errEnvironmentUnavailable = errors.New("Choose an environment from the action menu.")

// ProjectTeardownAction is triggered by the project menu, outside the environment action cards.
const ProjectTeardownAction = "destroy-all"

func (s *Session) ConfigureEnvironments(selected string, options []Environment, canRemoveAll bool, resolve func(string, string) (EnvironmentTarget, error)) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A first attempt can leave an environment on disk before the wizard
	// records a last-used target. Reopen it when there is no choice to make.
	if !s.view.IndexSelected && selected == "" && len(options) == 1 {
		selected = options[0].Name
	}
	s.openEnvironment(selected)
	s.view.Environments = slices.Clone(options)
	s.view.CanRemoveAll = canRemoveAll
	s.resolveEnvironment = resolve
	s.view.Revision++
	return selected
}

// openEnvironment tracks tabs in the order they were first opened.
// The caller holds the session mutex.
func (s *Session) openEnvironment(name string) {
	if name != s.view.Environment {
		s.view.Folders = nil
	}
	s.view.Environment = name
	if name != "" && !slices.Contains(s.view.OpenEnvironments, name) {
		s.view.OpenEnvironments = append(s.view.OpenEnvironments, name)
	}
}

func (s *Session) Environment() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view.Environment
}

func (s *Session) selectEnvironment(id uint64, mode, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prompt := s.view.Prompt
	onResult := s.home != nil && s.view.Revision == id
	onMenu := s.view.Status == "running" && prompt != nil && prompt.ID == id &&
		(prompt.Kind == "actions" || prompt.Kind == "environment")
	if s.vaultLocked() || (!onMenu && !onResult) || s.resolveEnvironment == nil {
		return errEnvironmentUnavailable
	}
	if onMenu && prompt.Kind == "environment" && mode == "index" {
		return errors.New("Choose an environment to continue the requested action.")
	}
	if mode == "switch" && !slices.Contains(s.view.OpenEnvironments, name) {
		return errors.New("Open this environment from the main menu first.")
	}
	target, err := s.resolveEnvironment(mode, name)
	if err != nil {
		return err
	}
	if onResult {
		s.resetForActions()
	}
	s.view.IndexSelected = mode == "index"
	if s.view.IndexSelected {
		name = ""
	}
	s.openEnvironment(name)
	s.setTarget(target)
	s.view.Action, s.view.Error, s.view.Diagnostics = "", "", ""
	s.view.Activity, s.view.Substeps, s.view.Visited = nil, nil, nil
	s.view.Changes, s.view.ChangeCountsByOwner = nil, nil
	s.view.Reviewed, s.view.Total = false, 0
	if onMenu && prompt.Kind == "environment" {
		s.submitReply(reply{Value: &name})
		return nil
	}
	if onMenu {
		// An action answer from another tab must refer to the new target.
		next := *prompt
		next.ID = s.view.Revision + 1
		next.CountdownSeconds = 0
		if target.Actions != nil {
			next.Options = slices.Clone(s.view.ActionOptions)
		}
		s.view.Prompt = &next
	}
	s.view.Revision++
	return nil
}

func (s *Session) requestProjectTeardown(id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	prompt := s.view.Prompt
	if s.vaultLocked() || !s.view.CanRemoveAll || s.view.Status != "running" ||
		prompt == nil || prompt.Kind != "actions" || prompt.ID != id {
		return false
	}
	action := ProjectTeardownAction
	s.submitReply(reply{Value: &action})
	return true
}
