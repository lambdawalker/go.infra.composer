package indexreport

import (
	"reflect"
	"testing"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestGroupSharedStackKeepsChildrenAndSparseRouteAttachments(t *testing.T) {
	r := reporting.Report{Scope: reporting.Scope{Environment: "shared-index", Project: "discovery", Stack: "shared"}, Artifacts: []reporting.Artifact{
		{Key: "api", Name: "api", Type: "aws:apigatewayv2/api:Api"},
		{Key: "retire", Name: "retireRoute", Type: "aws:apigatewayv2/route:Route"},
		{Key: "publish", Name: "publishRoute", Type: "aws:apigatewayv2/route:Route", Dependencies: []string{"api"}},
		{Key: "child", Parent: "publish"}, {Key: "bootstrap:bucket"},
	}}
	g := Group(r)
	root := "urn:pulumi:shared::discovery::pulumi:pulumi:Stack::discovery-shared"
	if len(g.Artifacts) != 6 || g.Artifacts[5].Key != root || !g.Artifacts[5].Component || !reflect.DeepEqual(g, Group(g)) {
		t.Fatal("expected a single stable stack component")
	}
	for i, a := range g.Artifacts[:5] {
		if i == 3 && a.Parent != "publish" || i != 3 && a.Parent != root {
			t.Fatalf("unexpected parent for %s: %s", a.Key, a.Parent)
		}
	}
	links := reporting.ResolveAttachments(g.Artifacts, map[string]string{"retireRoute": "api"})
	if links["retire"] != "api" || links["publish"] != "api" || r.Artifacts[0].Parent != "" {
		t.Fatal("grouping lost a route attachment or changed the source report", links)
	}
}

func TestGroupPreservesDeclaredIndexRoot(t *testing.T) {
	for _, typ := range []string{"composer:discovery:SharedIndex", "example:custom:Directory"} {
		r := reporting.Report{Scope: reporting.Scope{Environment: "shared-index", Project: "discovery", Stack: "shared"}, Artifacts: []reporting.Artifact{
			{Key: "api", Parent: "index", Type: "aws:apigatewayv2/api:Api"},
			{Key: "index", Name: "shared-index", Type: typ, Component: true},
			{Key: "route", Parent: "index", Dependencies: []string{"api"}},
		}}
		got := Group(r)
		if len(got.Artifacts) != 3 || got.Artifacts[1].Parent != "" || got.Artifacts[0].Parent != "index" || !reflect.DeepEqual(got, r) {
			t.Fatalf("declared %s hierarchy changed: %+v", typ, got.Artifacts)
		}
	}
}
