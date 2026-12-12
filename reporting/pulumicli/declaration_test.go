package pulumicli

import "testing"

func TestDeclaration(t *testing.T) {
	d := declaration("project:///../internal/stack/index.go#45,3", "infrastructure/discovery")
	if d == nil || d.Path != "infrastructure/internal/stack/index.go" || d.Line != 45 {
		t.Fatalf("%+v", d)
	}
	for _, pos := range []string{"file:///home/me/code.go#2", "project:///../../../private.go#2", "project:///index.go#0"} {
		if declaration(pos, "infrastructure/discovery") != nil {
			t.Errorf("accepted %s", pos)
		}
	}
}
