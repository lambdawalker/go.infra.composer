package reporting

import (
	"embed"
	"encoding/json"
	"fmt"
	"github.com/lambdawalker/go.infra.composer/internal/reportui"
	"html/template"
	"io"
	"sort"
	"strings"
)

//go:embed report.html report.css workspace.js
var reportTemplates embed.FS

type repositoryRow struct{ Name, Repository string }

// Bare owner names inherit only the explicitly supplied application repository's
// organization; fully qualified ownership is preserved, never replaced.
func ownerRepository(owner, repository string) string {
	owner = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(owner), "https://"), "github.com/")
	repository = strings.TrimPrefix(strings.TrimPrefix(repository, "https://"), "github.com/")
	if owner == "" {
		return "Not specified"
	}
	if !strings.Contains(owner, "/") {
		if parts := strings.Split(repository, "/"); len(parts) == 2 {
			owner = parts[0] + "/" + owner
		}
	}
	if strings.Count(owner, "/") == 1 {
		return "github.com/" + owner
	}
	return owner
}
func shortOwner(owner string) string {
	owner = strings.TrimSuffix(owner, "/")
	if i := strings.LastIndex(owner, "/"); i >= 0 {
		return owner[i+1:]
	}
	if owner == "" {
		return "Owner not specified"
	}
	return owner
}
func featureRows(r Report) []repositoryRow {
	seen := map[repositoryRow]bool{}
	for _, a := range r.Artifacts {
		if a.Feature != "" {
			seen[repositoryRow{a.Feature, ownerRepository(a.Owner, r.Scope.Repository)}] = true
		}
	}
	rows := make([]repositoryRow, 0, len(seen))
	for row := range seen {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Repository < rows[j].Repository
	})
	return rows
}
func artifactIcon(a Artifact) string {
	t := strings.ToLower(a.Type)
	switch {
	case strings.Contains(t, "bucketobject"), strings.Contains(t, "objectv2"):
		return "file"
	case strings.Contains(t, "dns"), strings.Contains(t, "domain"), strings.Contains(t, "distribution"):
		return "globe"
	case strings.Contains(t, "permission"), strings.Contains(t, "policy"), strings.Contains(t, "role"), strings.Contains(t, "secret"), strings.Contains(t, "certificate"), strings.Contains(t, "userpool"):
		return "shield"
	case strings.Contains(t, "function"):
		return "function"
	case strings.Contains(t, "table"), strings.Contains(t, "bucket"):
		return "database"
	case strings.Contains(t, "queue"), strings.Contains(t, "topic"):
		return "queue"
	case strings.Contains(t, "route"), strings.Contains(t, "integration"), strings.Contains(t, "api"):
		return "network"
	case strings.Contains(t, "environment"):
		return "environment"
	case strings.Contains(t, "log"), strings.Contains(t, "alarm"):
		return "activity"
	default:
		return "box"
	}
}

type IssueCard struct{ Title, Log string }

func ReportIssueCards(r Report) []IssueCard {
	var cards []IssueCard
	seen := map[string]bool{}
	add := func(code string) {
		if seen[code] {
			return
		}
		seen[code] = true
		title := strings.ReplaceAll(code, "_", " ")
		if code == "state_read_failed" {
			title = "Pulumi could not read the stack state"
		}
		log := strings.Join(r.IssueLogs[code], "\n\n")
		if log == "" {
			log = "No additional diagnostic output was recorded for this issue."
		}
		cards = append(cards, IssueCard{title, code + "\nStack: " + r.Scope.Stack + "\n" + log})
	}
	for _, code := range r.Warnings {
		add(code)
	}
	if r.Metadata.Outcome == "failed" || r.Metadata.Outcome == "cancelled" {
		add("deployment_" + r.Metadata.Outcome)
	}
	for _, a := range issues(r) {
		var lines []string
		for _, f := range artifactFields(a) {
			if f.Value != "" {
				lines = append(lines, f.Label+": "+f.Value)
			}
		}
		reason := string(a.Observation.Reason)
		if reason == "" {
			reason = string(a.Observation.Status)
		}
		if a.PlannedAction != "" {
			reason += " · " + a.PlannedAction
		}
		cards = append(cards, IssueCard{fmt.Sprintf("%s · %s", display(a), reason), strings.Join(lines, "\n")})
	}
	return cards
}

var page = template.Must(template.Must(template.New("report.html").Funcs(template.FuncMap{
	"style": func() template.CSS { return workspaceStyle }, "runtime": func() template.JS { return workspaceRuntime },
	"controller": func() template.JS {
		return template.JS(staticText(reportui.UI, "issue-copy.js") + "\n" + staticText(reportTemplates, "workspace.js"))
	},
	"duration": duration, "fields": artifactFields, "display": display, "shortOwner": shortOwner,
	"purposeParagraphs": purposeParagraphs,
	"dependencyKeys":    func(keys []string) (string, error) { data, err := json.Marshal(keys); return string(data), err },
	"ownerRepository":   ownerRepository, "icon": artifactIcon,
	"dict": func(nodes []Node, repository string) any {
		return struct {
			Nodes      []Node
			Repository string
		}{nodes, repository}
	},
}).ParseFS(reportTemplates, "report.html")).ParseFS(reportui.UI, "topology.html"))

func WriteHTML(w io.Writer, r Report) error {
	return WriteHTMLWithAttachmentHints(w, r, nil)
}

// WriteHTMLWithAttachmentHints includes project-declared service attachments for
// inventories without recorded structural dependencies.
func WriteHTMLWithAttachmentHints(w io.Writer, r Report, hints map[string]string) error {
	r = Normalize(r)
	artwork, err := snapshotArtwork(r.Artifacts)
	if err != nil {
		return err
	}
	counts := map[Status]int{Present: 0, Recorded: 0, Unknown: 0, Absent: 0}
	for _, a := range r.Artifacts {
		counts[a.Observation.Status]++
	}
	attachments := ResolveAttachments(r.Artifacts, hints)
	return page.Execute(w, struct {
		Report
		Nodes       []Node
		Context     []field
		Summary     string
		IssueCards  []IssueCard
		Issues      []Artifact
		Features    []repositoryRow
		Artwork     map[string]string
		Counts      map[Status]int
		Attachments map[string]string
	}{r, displayHierarchy(r.Artifacts, attachments), contextFields(r)[2:], summary(r), ReportIssueCards(r), issues(r), featureRows(r), artwork, counts, attachments})
}
