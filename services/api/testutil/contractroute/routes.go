// Package contractroute checks route registration against the frozen OpenAPI operations.
package contractroute

import (
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

type guard struct {
	permission string
	fresh      bool
	status     int
}
type Inspector struct{ last guard }

func (i *Inspector) Protected(p string, fresh bool, status int, handler auth.Handler) gin.HandlerFunc {
	return func(c *gin.Context) { i.last = guard{p, fresh, status}; c.Status(status) }
}

func Check(t *testing.T, engine *gin.Engine, i *Inspector, tags ...string) {
	t.Helper()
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
	count := 0
	for path, methods := range spec.Paths {
		for method, body := range methods {
			if method == "parameters" {
				continue
			}
			var op struct {
				Tags       []string                   `yaml:"tags"`
				Permission string                     `yaml:"x-permission"`
				Fresh      bool                       `yaml:"x-requires-reauth"`
				Responses  map[string]yaml.RawMessage `yaml:"responses"`
			}
			if err = yaml.Unmarshal(body, &op); err != nil {
				t.Fatal(err)
			}
			// Public health is registered by httpx and exercised through Caddy.
			if op.Permission == "none" || !slices.ContainsFunc(op.Tags, func(v string) bool { return slices.Contains(tags, v) }) {
				continue
			}
			count++
			i.last = guard{}
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(strings.ToUpper(method), "/admin/v1"+path, nil))
			if i.last.permission != op.Permission || i.last.fresh != op.Fresh || response.Code != i.last.status || response.Code/100 != 2 || op.Responses[strconv.Itoa(response.Code)] == nil {
				t.Errorf("%s %s registered guard %+v, HTTP %d", method, path, i.last, response.Code)
			}
		}
	}
	if count == 0 || count != len(engine.Routes()) {
		t.Fatalf("contract has %d operations, registered %d", count, len(engine.Routes()))
	}
}
