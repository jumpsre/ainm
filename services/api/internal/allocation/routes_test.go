package allocation_test

import (
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/jumpsre/ainm/services/api/internal/allocation"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/policy"
)

func TestRoutesMatchContract(t *testing.T) {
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
	for family, register := range map[string]func(*gin.Engine, *auth.Service){"allocations": allocation.Register, "policies": policy.Register} {
		t.Run(family, func(t *testing.T) {
			want := map[string]bool{}
			for path, ops := range spec.Paths {
				if strings.Split(path, "/")[1] != family {
					continue
				}
				for method := range ops {
					if method != "parameters" {
						want[strings.ToUpper(method)+" /admin/v1"+path] = true
					}
				}
			}
			router := gin.New()
			register(router, new(auth.Service))
			got := map[string]bool{}
			for _, route := range router.Routes() {
				got[route.Method+" "+strings.ReplaceAll(route.Path, ":id", "{id}")] = true
			}
			if len(want) == 0 || !maps.Equal(got, want) {
				t.Errorf("registered routes %v, contract %v", got, want)
			}
		})
	}
}
