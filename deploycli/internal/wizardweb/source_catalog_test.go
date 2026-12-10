package wizardweb

import (
	"github.com/lambdawalker/go.infra.composer/reporting"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCachedIndexFunctionWithoutPulumiSource(t *testing.T) {
	root := t.TempDir()
	program := `package stack
import "github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
type operation struct{ action,name string }
var operations=[]operation{{"begin","beginDeploymentEnvironmentChange"}}
func deploy(ctx Context) {for _,f:=range operations{lambda.NewFunction(ctx,f.name,nil)}}
`
	if err := os.WriteFile(filepath.Join(root, "stack.go"), []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"add", "stack.go"}, {"-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "fixture"}} {
		if b, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(b), err)
		}
	}
	s := newSession("fixture", func() {})
	s.LoadDeclarationSources(root, "github.com/team/feature")
	s.Inventory(reporting.Report{Scope: reporting.Scope{Repository: "github.com/team/feature"}, Artifacts: []reporting.Artifact{{Key: "fn", Name: "beginDeploymentEnvironmentChange", Type: "aws:lambda/function:Function"}}})
	got := s.snapshot().Inventory.Artifacts[0].DeclarationURL
	if !strings.HasPrefix(got, "https://github.com/team/feature/blob/") || !strings.HasSuffix(got, "/stack.go#L5") {
		t.Fatal(got)
	}
}
