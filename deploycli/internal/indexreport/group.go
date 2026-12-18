// Package indexreport prepares the shared stack hierarchy for display.
package indexreport

import (
	"slices"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

// Group restores a display container for older, flat index inventories.
// Use a copy so the group never becomes evidence for refresh or teardown.
func Group(report reporting.Report) reporting.Report {
	s := report.Scope
	if s.Environment != "shared-index" || s.Stack == "" || s.Project == "" {
		return report
	}
	const typ = "pulumi:pulumi:Stack"
	key := "urn:pulumi:" + s.Stack + "::" + s.Project + "::" + typ + "::" + s.Project + "-" + s.Stack
	known := make(map[string]bool, len(report.Artifacts))
	for _, a := range report.Artifacts {
		// A declared root already represents the index in the tree and topology.
		// Wrapping it again would introduce a second level only in the report.
		if a.Component && a.Type != typ && (a.Parent == "" || a.Parent == key) {
			return report
		}
		known[a.Key] = true
	}
	report.Artifacts = slices.Clone(report.Artifacts)
	for i, a := range report.Artifacts {
		if a.Key != key && (a.Parent == "" || !known[a.Parent]) {
			report.Artifacts[i].Parent = key
		}
	}
	if !known[key] {
		report.Artifacts = append(report.Artifacts, reporting.Artifact{
			Key: key, Name: s.Project + " / " + s.Stack, Type: typ, Component: true,
			Description: "The shared index keeps a directory of published environments. Clients use its API to find the address for each environment. Expand this group to inspect the directory and the resources that handle lookup and publication.",
			Owner:       s.Repository, Feature: "Shared index", Provider: "pulumi",
			Observation: reporting.Observation{Status: reporting.Unknown, Reason: reporting.Unchecked},
		})
	}
	return report
}
