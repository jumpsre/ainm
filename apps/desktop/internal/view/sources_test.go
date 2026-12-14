//go:build !desktop && !e2e && !stack

// These tests read the port sources, which only the development machine
// and CI have next to the tests (docs/plan/M3d-plan.md section 6.1).

package view

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Every constant of these port types has its text: read from the port
// sources, so that a code added there and not here fails.
func TestCodesCovered(t *testing.T) {
	consts := portConsts(t)
	// The lists the untagged tests walk are complete.
	for typ, vals := range consts {
		known := knownConsts[typ]
		if known == nil {
			continue
		}
		for _, v := range vals {
			if !slices.Contains(known, v) {
				t.Errorf("%s %q is missing from knownConsts", typ, v)
			}
		}
	}
	for typ, table := range map[string]map[string]string{
		"ErrorCode": errorKeys, "ProblemCode": problemTitleKeys, "EndReason": endReasonKeys, "ConnectStep": stepKeys,
		"DiagKind": diagNameKeys, "ConnectionMode": methodKeys, "HelperStatus": helperKeys,
	} {
		if len(consts[typ]) == 0 {
			t.Fatalf("no %s constants found in the port sources", typ)
		}
		for _, v := range consts[typ] {
			if _, ok := table[v]; !ok {
				t.Errorf("%s %q has no text", typ, v)
			}
		}
	}
	for _, v := range consts["ProblemCode"] {
		if _, ok := problemBodyKeys[v]; !ok {
			t.Errorf("ProblemCode %q has no body", v)
		}
	}
	for _, v := range consts["ConnectionState"] {
		if v := ConsoleOf(snap(port.ConnectionState(v)), Recall{}); v.State.Key == "" || v.Button.Key == "" {
			t.Errorf("state %v has no text", v)
		}
	}
}

func portConsts(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("../../port/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("port sources: %v", err)
	}
	out := map[string][]string{}
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				vs := spec.(*ast.ValueSpec)
				id, ok := vs.Type.(*ast.Ident)
				if !ok || len(vs.Values) != len(vs.Names) {
					continue
				}
				for _, val := range vs.Values {
					if lit, ok := val.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						out[id.Name] = append(out[id.Name], strings.Trim(lit.Value, `"`))
					}
				}
			}
		}
	}
	return out
}
