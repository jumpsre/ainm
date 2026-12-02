package inventory

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

func TestInventoryRoutesMatchContract(t *testing.T) {
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.RawMessage `yaml:"paths"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	Register(engine, new(auth.Service), nil)
	actual := map[string]bool{}
	for _, route := range engine.Routes() {
		actual[route.Method+" "+strings.ReplaceAll(strings.TrimPrefix(route.Path, "/admin/v1"), ":id", "{id}")] = true
	}
	type operation struct {
		Permission string                     `yaml:"x-permission"`
		Reauth     bool                       `yaml:"x-requires-reauth"`
		Responses  map[string]yaml.RawMessage `yaml:"responses"`
	}
	want := map[string]operation{}
	for path, ops := range spec.Paths {
		family := strings.Split(path, "/")[1]
		if !oneOf(family, "ips nodes credentials") {
			continue
		}
		for method, b := range ops {
			if method == "parameters" {
				continue
			}
			var op operation
			if err = yaml.Unmarshal(b, &op); err != nil {
				t.Fatal(err)
			}
			want[strings.ToUpper(method)+" "+path] = op
		}
	}
	if len(want) == 0 || len(actual) != len(want) {
		t.Fatalf("registered %d routes, expected %d", len(actual), len(want))
	}
	registerRoutes(nil, func(method, path, permission string, reauth bool, status int, _ auth.Handler) {
		key := method + " " + strings.ReplaceAll(path, ":id", "{id}")
		op := want[key]
		if !actual[key] || permission != op.Permission || reauth != op.Reauth || status < http.StatusOK || status >= 300 || op.Responses[strconv.Itoa(status)] == nil {
			t.Errorf("registration differs from contract for %s", key)
		}
		delete(want, key)
	})
	if len(want) != 0 {
		t.Fatal("missing contracted operations")
	}
}
