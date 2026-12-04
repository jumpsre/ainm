package xui

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestInboundEnvelope(t *testing.T) {
	var rows []Inbound
	err := decode(200, strings.NewReader(`{"success":true,"msg":"","obj":[{"id":3,"settings":"{\"decryption\":\"none\"}","streamSettings":"{\"network\":\"tcp\"}","sniffing":"{\"enabled\":false}"}]}`), &rows)
	if err != nil || len(rows) != 1 {
		t.Fatalf("inbounds: %v, %v", rows, err)
	}
	r := rows[0]
	if r.ID != 3 || string(r.Settings["decryption"]) != `"none"` || string(r.StreamSettings["network"]) != `"tcp"` || string(r.Sniffing["enabled"]) != "false" {
		t.Fatalf("wrong settings: %+v", r)
	}
}
func TestDecodeErrors(t *testing.T) {
	for _, c := range []struct {
		code int
		body string
		want error
	}{
		{401, "", ErrAuth}, {403, "", ErrForbidden}, {404, "", ErrAuth}, {503, "", ErrPanel},
		{200, `{"success":false,"msg":"Fetch (record not found)"}`, ErrMissing},
		{200, `{"success":false,"msg":"invalid request"}`, ErrPanel},
		{200, "<html></html>", ErrResponse}, {200, "{", ErrResponse}, {200, `{}`, ErrResponse}, {200, `{"success":true,"obj":null}`, ErrResponse}, {200, `{"success":true,"obj":{"settings":"{"}}`, ErrResponse},
	} {
		var v Inbound
		if err := decode(c.code, strings.NewReader(c.body), &v); !errors.Is(err, c.want) {
			t.Errorf("%d %q: got %v, want %v", c.code, c.body, err, c.want)
		}
	}
}

func TestNativeInboundSettings(t *testing.T) {
	var r Inbound
	err := decode(200, strings.NewReader(`{"success":true,"obj":{"settings":{"clients":[]},"streamSettings":null,"sniffing":{"enabled":true}}}`), &r)
	if err != nil || string(r.Settings["clients"]) != "[]" || r.StreamSettings != nil || string(r.Sniffing["enabled"]) != "true" {
		t.Fatalf("native settings: %+v, %v", r, err)
	}
}

// Guard the connector boundary itself, including endpoints outside Snapshot.
func TestConnectorReadOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	writes := regexp.MustCompile(`(?i)(^|/)(add|update|del|delete|setEnable|reset|install|restart)(/|$)`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					literal, err := strconv.Unquote(v.Value)
					if err != nil {
						t.Fatal(err)
					}
					if writes.MatchString(literal) {
						t.Errorf("write endpoint in %s", name)
					}
				}
			case *ast.CallExpr:
				selector, ok := v.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch selector.Sel.Name {
				case "Post", "PostForm", "NewRequest":
					t.Errorf("unapproved request constructor in %s", name)
				case "NewRequestWithContext":
					requests++
					if len(v.Args) != 4 {
						t.Errorf("invalid request in %s", name)
						return true
					}
					body, ok := v.Args[3].(*ast.Ident)
					if !ok || body.Name != "nil" {
						t.Errorf("unexpected request body in %s", name)
						return true
					}
					method, ok := v.Args[1].(*ast.SelectorExpr)
					if !ok || method.Sel.Name != "MethodGet" {
						t.Errorf("non-GET request in %s", name)
					}
				}
			}
			return true
		})
	}
	if requests != 1 {
		t.Fatalf("found %d request constructors", requests)
	}
}
