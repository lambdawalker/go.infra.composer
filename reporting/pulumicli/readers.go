// Package pulumicli consumes allowlisted Pulumi identities and completion events.
package pulumicli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	r "github.com/lambdawalker/go.infra.composer/reporting"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

var ErrInvalidInput = errors.New("invalid Pulumi report input")

type resource struct {
	SourcePosition string `json:"sourcePosition"`
	StackTrace     []struct {
		SourcePosition string `json:"sourcePosition"`
	} `json:"stackTrace"`
	Custom  *bool                      `json:"custom"`
	URN     string                     `json:"urn"`
	ID      string                     `json:"id"`
	Type    string                     `json:"type"`
	Parent  string                     `json:"parent"`
	Outputs map[string]json.RawMessage `json:"outputs"`
	Inputs  map[string]json.RawMessage `json:"inputs"`
	resourceDependencies
}

// Dependency metadata contains logical resource identities. Property names and
// input/output values do not contribute to relationship labels.
type resourceDependencies struct {
	Dependencies         []string            `json:"dependencies"`
	PropertyDependencies map[string][]string `json:"propertyDependencies"`
}

func plain(m map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(m[key], &s)
	return s
}
func name(urn string) string     { p := strings.Split(urn, "::"); return p[len(p)-1] }
func provider(typ string) string { return strings.Split(typ, ":")[0] }

func inventoryResource(s resource) bool {
	return s.URN != "" && s.Type != "" && !strings.HasPrefix(s.Type, "pulumi:")
}
func parentType(field, child, typ string) bool {
	parts := strings.Split(strings.ToLower(typ), ":")
	kind := parts[len(parts)-1]
	switch field {
	case "bucket":
		return kind == "bucket" || kind == "bucketv2"
	case "apiId":
		return kind == "api" || kind == "restapi"
	case "role", "roleArn":
		switch child {
		case "aws:iam/rolePolicy:RolePolicy", "aws:iam/rolePolicyAttachment:RolePolicyAttachment":
			return kind == "role"
		}
	case "function", "functionArn":
		return kind == "function"
	case "userPoolId", "userPoolArn":
		return kind == "userpool"
	case "rule", "ruleArn":
		return kind == "eventrule" || kind == "rule"
	case "secretId", "secretArn":
		return kind == "secret"
	case "domainName":
		return child != "aws:acm/certificate:Certificate" && (kind == "domainname" || kind == "domain")
	}
	return false
}

// ReadState reads `pulumi stack export` JSON. State is recorded, never live evidence.
// Only safe identity/relationship metadata and allowlisted recorded settings survive.
func ReadState(rd io.Reader, at time.Time) ([]r.Artifact, error) {
	return ReadStateWithProject(rd, at, "")
}

// ReadStateWithProject resolves recorded call sites relative to the repository.
func ReadStateWithProject(rd io.Reader, at time.Time, projectDir string) ([]r.Artifact, error) {
	var root struct {
		Version    int `json:"version"`
		Deployment *struct {
			Manifest  *struct{}  `json:"manifest"`
			Resources []resource `json:"resources"`
		} `json:"deployment"`
	}
	d := json.NewDecoder(rd)
	if e := d.Decode(&root); e != nil {
		var field *json.UnmarshalTypeError
		if errors.As(e, &field) {
			return nil, fmt.Errorf("%w: unexpected JSON type for %s at byte %d", ErrInvalidInput, field.Field, field.Offset)
		}
		return nil, fmt.Errorf("%w: could not decode stack export JSON", ErrInvalidInput)
	}
	if root.Deployment == nil {
		return nil, fmt.Errorf("%w: missing deployment object", ErrInvalidInput)
	}
	if root.Deployment.Resources == nil && !(root.Version == 3 && root.Deployment.Manifest != nil) {
		return nil, fmt.Errorf("%w: missing resource list outside a version 3 deployment with a manifest", ErrInvalidInput)
	}
	as := safeArtifacts(root.Deployment.Resources, r.Observation{Status: r.Recorded, Source: "pulumi-state", ObservedAt: at})
	i := 0
	for _, s := range root.Deployment.Resources {
		if inventoryResource(s) {
			as[i].Declaration = declaration(s.SourcePosition, projectDir)
			for _, frame := range s.StackTrace {
				if as[i].Declaration != nil {
					break
				}
				as[i].Declaration = declaration(frame.SourcePosition, projectDir)
			}
			as[i].Configuration = r.NewStateConfiguration(s.Type, s.Outputs, at)
			i++
		}
	}
	return as, nil
}

// safeArtifacts is shared by state and preview extraction. Provider IDs are only
// internal relationship keys during preview; ApplyPreview clears them before return.
func safeArtifacts(resources []resource, observation r.Observation) []r.Artifact {
	var as []r.Artifact
	ids := map[string][]resource{}
	byURN := map[string]bool{}
	logGroups := map[string]bool{}
	for _, s := range resources {
		if !inventoryResource(s) {
			continue
		}
		byURN[s.URN] = true
		if s.Custom != nil && !*s.Custom {
			continue // Component outputs can alias their children.
		}
		// ARN is an internal, allowlisted alias only; never copied into the report.
		aliases := map[string]bool{}
		keys := []string{s.ID, plain(s.Outputs, "arn")}
		if s.Type == cloudWatchLogGroup {
			logGroups[s.URN] = true
			keys = append(keys, plain(s.Outputs, "name"), plain(s.Inputs, "name"))
		}
		for _, alias := range keys {
			if alias != "" && !aliases[alias] {
				ids[alias] = append(ids[alias], s)
				aliases[alias] = true
			}
		}
	}
	for _, s := range resources {
		if !inventoryResource(s) {
			continue
		}
		a := r.Artifact{Key: s.URN, Name: name(s.URN), Type: s.Type, Provider: provider(s.Type), ProviderID: s.ID, Parent: s.Parent, Component: s.Custom != nil && !*s.Custom, Observation: observation}
		a.Dependencies = s.keys(s.URN, byURN)
		a.LogDestination = loggingDestination(s, ids, logGroups)
		var tags map[string]json.RawMessage
		_ = json.Unmarshal(s.Outputs["tags"], &tags)
		var allTags map[string]json.RawMessage
		_ = json.Unmarshal(s.Outputs["tagsAll"], &allTags)
		if tags == nil {
			tags = make(map[string]json.RawMessage)
		}
		for _, key := range []string{"ic:domain", "ic:environment", "ic:owner"} {
			if value := allTags[key]; value != nil {
				tags[key] = value
			}
		}
		a.OwnershipDomain = plain(tags, "ic:domain")
		a.OwnershipEnvironment = plain(tags, "ic:environment")
		a.Owner = plain(tags, "ic:owner")
		a.OwnershipTagsRecorded = a.Owner != "" && a.OwnershipDomain != "" && a.OwnershipEnvironment != ""
		a.Feature = plain(tags, "ic:feature")
		var inputTags map[string]json.RawMessage
		_ = json.Unmarshal(s.Inputs["tags"], &inputTags)
		if a.Owner == "" {
			a.Owner = plain(inputTags, "ic:owner")
		}
		if a.Feature == "" {
			a.Feature = plain(inputTags, "ic:feature")
		}
		if !byURN[a.Parent] {
			a.Parent = ""
		}
		if a.Parent == "" {
			for _, field := range []string{"bucket", "apiId", "role", "roleArn", "function", "functionArn", "userPoolId", "userPoolArn", "rule", "ruleArn", "secretId", "secretArn", "domainName"} {
				id := plain(s.Outputs, field)
				if id == "" {
					id = plain(s.Inputs, field)
				}
				var candidates []string
				seen := map[string]bool{}
				for _, p := range ids[id] {
					if p.URN != a.Key && parentType(field, s.Type, p.Type) && !seen[p.URN] {
						candidates = append(candidates, p.URN)
						seen[p.URN] = true
					}
				}
				if id != "" && len(candidates) == 1 {
					a.Parent = candidates[0]
					break
				}
			}
		}
		if strings.Contains(strings.ToLower(s.Type), "bucketobject") {
			key := plain(s.Outputs, "key")
			if key == "" {
				key = plain(s.Inputs, "key")
			}
			if key != "" {
				a.Name = key
			}
		}
		a.Priority = Priority(s.Type)
		as = append(as, a)
	}
	return as
}

// Priority implements broad display tiers. Adapters may override with domain priorities.
func Priority(typ string) int {
	t := strings.ToLower(typ)
	for _, s := range []string{"domain", "endpoint", "distribution"} {
		if strings.Contains(t, s) {
			return 10
		}
	}
	for _, s := range []string{"bucketobject", "policyattachment", "permission", "route", "integration"} {
		if strings.Contains(t, s) {
			return 60
		}
	}
	for _, s := range []string{"bucket", "table", "secret", "role", "policy", "userpool"} {
		if strings.Contains(t, s) {
			return 20
		}
	}
	for _, s := range []string{"function", "api", "queue", "rule", "schedule"} {
		if strings.Contains(t, s) {
			return 30
		}
	}
	return 40
}

type metadata struct {
	URN  string `json:"urn"`
	Type string `json:"type"`
	Op   string `json:"op"`

	Old          *resource               `json:"old"`
	New          *resource               `json:"new"`
	Keys         []string                `json:"keys"`
	Diffs        []string                `json:"diffs"`
	DetailedDiff map[string]propertyDiff `json:"detailedDiff"`
}
type resourceEvent struct {
	Metadata metadata `json:"metadata"`
}

type event struct {
	Pre *struct {
		Metadata metadata `json:"metadata"`
	} `json:"resourcePreEvent"`
	Outputs       *resourceEvent `json:"resOutputsEvent"`
	LegacyOutputs *resourceEvent `json:"resourceOutputsEvent"`
}

func events(rd io.Reader, visit func(event)) error {
	s := bufio.NewScanner(rd)
	s.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for s.Scan() {
		if len(strings.TrimSpace(s.Text())) == 0 {
			continue
		}
		var e event
		if json.Unmarshal(s.Bytes(), &e) != nil {
			return ErrInvalidInput
		}
		if e.Outputs == nil {
			e.Outputs = e.LegacyOutputs
		}
		visit(e)
	}
	if s.Err() != nil {
		return ErrInvalidInput
	}
	return nil
}
func allowedAction(s string) string {
	switch s {
	case "same", "create", "update", "delete", "replace", "create-replacement", "delete-replaced", "read", "refresh", "import", "import-replacement":
		return s
	}
	return ""
}

// ApplyPreview adds intended actions; preview IDs never replace recorded physical IDs.
func ApplyPreview(as []r.Artifact, rd io.Reader) ([]r.Artifact, error) {
	out := append([]r.Artifact(nil), as...)
	index := map[string]int{}
	resourceIndex := map[string]int{}
	var resources []resource
	for i, a := range out {
		index[a.Key] = i
		resourceIndex[a.Key] = len(resources)
		custom := !a.Component
		resources = append(resources, resource{Custom: &custom, URN: a.Key, Type: a.Type, ID: a.ProviderID, Parent: a.Parent})
	}
	actions := map[string]string{}
	moves := identityMoves{}
	stateParents := map[string]bool{}
	parseErr := events(rd, func(e event) {
		if e.Pre == nil {
			return
		}
		m := e.Pre.Metadata
		action := allowedAction(m.Op)
		if m.URN == "" || action == "" {
			return
		}
		s := resource{}
		if m.New != nil {
			s = *m.New
		} else if m.Old != nil {
			s = *m.Old
		}
		hasStateIdentity := s.URN != ""
		s.URN = m.URN
		if m.Type != "" {
			s.Type = m.Type
		}
		if s.Type == "" {
			if i, ok := index[m.URN]; ok {
				s.Type = out[i].Type
			}
		}
		// Pulumi omits custom:false from step state, but includes the state URN.
		// Sparse event metadata can instead reuse the recorded classification.
		if s.Custom == nil {
			if hasStateIdentity {
				custom := false
				s.Custom = &custom
			} else if i, ok := resourceIndex[s.URN]; ok {
				s.Custom = resources[i].Custom
			}
		}
		if !inventoryResource(s) {
			return
		}
		stateParents[s.URN] = hasStateIdentity
		// Pulumi explicitly links the recorded and desired URNs when an alias
		// matches. Names alone cannot distinguish a move from distinct resources.
		if m.Old != nil && m.New != nil && m.Old.URN != "" && m.New.URN == m.URN && m.Old.URN != m.URN {
			moves[m.Old.URN] = m.URN
		}
		if i, ok := resourceIndex[s.URN]; ok {
			if s.Parent == "" && m.New == nil && m.Old == nil {
				s.Parent = resources[i].Parent
			}
			resources[i] = s
		} else {
			resourceIndex[s.URN] = len(resources)
			resources = append(resources, s)
		}
		actions[m.URN] = action
	})
	if len(moves) > 0 {
		out = moves.artifacts(out)
		index = map[string]int{}
		for i, a := range out {
			index[a.Key] = i
		}
		// Discard the superseded state rows, keeping desired event metadata.
		// Resolve all links together so child-first event order is harmless.
		kept := resources[:0]
		resourceIndex = map[string]int{}
		for _, s := range resources {
			if moves.key(s.URN) != s.URN {
				continue
			}
			s.Parent = moves.key(s.Parent)
			s.Dependencies = moves.keys(s.Dependencies)
			for property, dependencies := range s.PropertyDependencies {
				s.PropertyDependencies[property] = moves.keys(dependencies)
			}
			resourceIndex[s.URN] = len(kept)
			kept = append(kept, s)
		}
		resources = kept
	}
	// Resolve after the entire (possibly partial) stream so children may precede parents.
	for _, a := range safeArtifacts(resources, r.Observation{Status: r.Unknown, Reason: r.Unchecked}) {
		action, changed := actions[a.Key]
		if !changed {
			continue
		}
		if i, ok := index[a.Key]; ok {
			out[i].PlannedAction = action
			out[i].Component = a.Component
			if source := resources[resourceIndex[a.Key]]; a.LogDestination != "" || hasLoggingProperty(source) {
				out[i].LogDestination = a.LogDestination
			}
			if source := resources[resourceIndex[a.Key]]; stateParents[a.Key] || source.Parent != "" || a.Parent != "" {
				out[i].Parent = a.Parent
			}
			if source := resources[resourceIndex[a.Key]]; source.Dependencies != nil || source.PropertyDependencies != nil {
				out[i].Dependencies = a.Dependencies
			}
			continue
		}
		a.ProviderID = ""
		a.PlannedAction = action
		index[a.Key] = len(out)
		out = append(out, a)
	}
	return out, parseErr
}

// ReadRefresh starts every artifact unknown. Only exact physical identity resourceOutputsEvent
// completions with op same/update/delete supply current evidence. Call only with a
// read-only refresh event stream; normal preview outputs do not establish presence.
func ReadRefresh(rd io.Reader, as []r.Artifact, at time.Time) ([]r.Artifact, error) {
	out := append([]r.Artifact(nil), as...)
	index := map[string]int{}
	for i, a := range out {
		index[a.Key] = i
		out[i].Observation = r.Observation{Status: r.Unknown, Source: "pulumi-refresh", ObservedAt: at, Reason: r.Unchecked}
	}
	e := events(rd, func(e event) {
		if e.Outputs == nil {
			return
		}
		m := e.Outputs.Metadata
		i, ok := index[m.URN]
		if !ok || out[i].ProviderID == "" {
			return
		}
		if m.Type != "" && out[i].Type != "" && m.Type != out[i].Type {
			return
		}
		status := r.Unknown
		reason := r.InvalidEvidence
		switch m.Op {
		case "same", "update":
			if m.New != nil && m.New.ID == out[i].ProviderID {
				status = r.Present
				reason = ""
				if m.Op == "update" {
					reason = r.ExternalChange
				}
			}
		case "delete":
			if m.Old != nil && m.Old.ID == out[i].ProviderID && m.New == nil {
				status = r.Absent
				reason = r.NotFound
			}
		}
		out[i].Observation = r.Observation{Status: status, Source: "pulumi-refresh", ObservedAt: at, Reason: reason}
	})
	return out, e
}

func declaration(position, projectDir string) *r.Declaration {
	if projectDir == "" || !fs.ValidPath(projectDir) {
		return nil
	}
	u, err := url.Parse(position)
	if err != nil || u.Scheme != "project" || u.Host != "" || u.User != nil || u.RawQuery != "" || !strings.HasPrefix(u.Path, "/") {
		return nil
	}
	file := path.Join(projectDir, strings.TrimPrefix(u.Path, "/"))
	lineText, _, _ := strings.Cut(u.Fragment, ",")
	line, err := strconv.Atoi(lineText)
	if err != nil || line < 1 || !fs.ValidPath(file) || file == "." || strings.ContainsAny(file, "\\:\r\n") {
		return nil
	}
	return &r.Declaration{Path: file, Line: line}
}
