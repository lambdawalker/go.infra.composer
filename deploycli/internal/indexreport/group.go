// Package indexreport prepares the shared stack hierarchy for display.
package indexreport

import (
	"slices"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

// Group includes the Pulumi stack container filtered out by inventory readers.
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
			Description: "Groups this deployment’s shared environment directory and its supporting resources.",
			Owner:       s.Repository, Feature: "Shared index", Provider: "pulumi",
			Observation: reporting.Observation{Status: reporting.Unknown, Reason: reporting.Unchecked},
		})
	}
	return report
}
