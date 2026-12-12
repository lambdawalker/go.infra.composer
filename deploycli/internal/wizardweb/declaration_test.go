package wizardweb

import (
	"github.com/lambdawalker/go.infra.composer/reporting"
	"testing"
)

func TestGitHubDeclaration(t *testing.T) {
	d := &reporting.Declaration{Path: "infrastructure/shared/index.go", Line: 45}
	if got := declarationURL("github.com/team/feature", "", d); got != "https://github.com/team/feature/blob/HEAD/infrastructure/shared/index.go#L45" {
		t.Fatal(got)
	}
	d.Path = "../outside"
	if declarationURL("github.com/team/feature", "", d) != "" {
		t.Fatal("accepted an external path")
	}
}
