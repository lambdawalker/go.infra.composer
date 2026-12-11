package wizardweb

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"strconv"
	"strings"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

// Read the committed program so GitHub and the parser use identical line numbers.
func (s *Session) LoadDeclarationSources(root, repository string) {
	git := func(args ...string) ([]byte, error) {
		return exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	}
	raw, err := git("rev-parse", "HEAD")
	if err != nil {
		return
	}
	revision := strings.TrimSpace(string(raw))
	if !commitRevision.MatchString(revision) {
		return
	}
	files, err := git("grep", "-l", "-z", "-F", "github.com/pulumi/pulumi-", revision, "--", "*.go", ":(exclude)*_test.go")
	if err != nil {
		return
	}
	links := map[string]string{}
	for _, entry := range strings.Split(string(files), "\x00") {
		file, ok := strings.CutPrefix(entry, revision+":")
		if !ok {
			continue
		}
		data, err := git("show", entry)
		if err != nil {
			continue
		}
		scanDeclarations(file, data, func(kind, name string, line int) {
			if name == "" {
				return
			}
			key := kind + "::" + name
			location := declarationURL(repository, revision, &reporting.Declaration{Path: file, Line: line})
			if previous, ok := links[key]; ok && previous != location {
				location = ""
			}
			links[key] = location
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.declarationLinks = links
}

// Resolve literal constructor names and names produced by a range over a Go
// table. Only literal data participates. The program is never executed.
func scanDeclarations(file string, data []byte, record func(string, string, int)) {
	positions := token.NewFileSet()
	tree, err := parser.ParseFile(positions, file, data, 0)
	if err != nil {
		return
	}
	packages := map[string]string{}
	for _, imp := range tree.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		_, tail, ok := strings.Cut(path, "github.com/pulumi/pulumi-")
		if !ok {
			continue
		}
		provider, _, _ := strings.Cut(tail, "/")
		_, module, ok := strings.Cut(tail, "/go/"+provider+"/")
		if !ok {
			continue
		}
		alias := module
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		packages[alias] = provider + ":" + module
	}
	tables := map[*ast.Object]ast.Expr{}
	ast.Inspect(tree, func(n ast.Node) bool {
		if loop, ok := n.(*ast.RangeStmt); ok && loop.Tok == token.DEFINE {
			if value, ok := loop.Value.(*ast.Ident); ok && value.Obj != nil {
				tables[value.Obj] = loop.X
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		fn, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if fn.Sel.Name == "RegisterResource" {
			if kind, ok := stringLiteral(call.Args[0]); ok {
				record(kind, "", positions.Position(call.Pos()).Line)
			}
		}
		pkg, ok := fn.X.(*ast.Ident)
		if !ok || packages[pkg.Name] == "" {
			return true
		}
		kind, ok := strings.CutPrefix(fn.Sel.Name, "New")
		if !ok || kind == "" {
			return true
		}
		names := resourceNames(call.Args[1], tables)
		if len(names) == 0 {
			names = []string{""}
		}
		for _, name := range names {
			record(packages[pkg.Name]+"/"+strings.ToLower(kind[:1])+kind[1:]+":"+kind, name, positions.Position(call.Pos()).Line)
		}
		return true
	})
}
func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}
func resourceNames(expr ast.Expr, tables map[*ast.Object]ast.Expr) []string {
	if name, ok := stringLiteral(expr); ok {
		return []string{name}
	}
	if add, ok := expr.(*ast.BinaryExpr); ok && add.Op == token.ADD {
		suffix, ok := stringLiteral(add.Y)
		if !ok {
			return nil
		}
		names := resourceNames(add.X, tables)
		for i := range names {
			names[i] += suffix
		}
		return names
	}
	field, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	item, ok := field.X.(*ast.Ident)
	if !ok || item.Obj == nil {
		return nil
	}
	table, ok := tables[item.Obj].(*ast.Ident)
	if !ok || table.Obj == nil {
		return nil
	}
	def, ok := table.Obj.Decl.(*ast.ValueSpec)
	if !ok || len(def.Values) != 1 {
		return nil
	}
	rows, ok := def.Values[0].(*ast.CompositeLit)
	if !ok {
		return nil
	}
	array, ok := rows.Type.(*ast.ArrayType)
	if !ok {
		return nil
	}
	typ, ok := array.Elt.(*ast.Ident)
	if !ok || typ.Obj == nil {
		return nil
	}
	spec, ok := typ.Obj.Decl.(*ast.TypeSpec)
	if !ok {
		return nil
	}
	structure, ok := spec.Type.(*ast.StructType)
	if !ok {
		return nil
	}
	var columns []string
	for _, f := range structure.Fields.List {
		for _, id := range f.Names {
			columns = append(columns, id.Name)
		}
	}
	var names []string
	for _, elt := range rows.Elts {
		row, ok := elt.(*ast.CompositeLit)
		if !ok {
			continue
		}
		for i, v := range row.Elts {
			if kv, ok := v.(*ast.KeyValueExpr); ok {
				key, ok := kv.Key.(*ast.Ident)
				if !ok || key.Name != field.Sel.Name {
					continue
				}
				v = kv.Value
			} else if i >= len(columns) || columns[i] != field.Sel.Name {
				continue
			}
			if name, ok := stringLiteral(v); ok {
				names = append(names, name)
			}
		}
	}
	return names
}

// LoadStandardIndexSources keeps Composer declarations scoped to the index tab.
func (s *Session) LoadStandardIndexSources(files fs.FS, revision string, hints map[string]string) {
	links := map[string]string{}
	for _, dir := range []string{"stack", "customdomain"} {
		entries, _ := fs.ReadDir(files, dir)
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			file := dir + "/" + e.Name()
			data, err := fs.ReadFile(files, file)
			if err != nil {
				continue
			}
			scanDeclarations(file, data, func(kind, name string, line int) {
				key := kind + "::" + name
				dest := declarationURL("github.com/lambdawalker/go.infra.composer", revision, &reporting.Declaration{Path: "standardindex/" + file, Line: line})
				if prev, ok := links[key]; ok && prev != dest {
					dest = ""
				}
				links[key] = dest
			})
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.standardIndexLinks = links
	s.standardIndexAttachments = hints
}
