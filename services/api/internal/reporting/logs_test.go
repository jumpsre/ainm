package reporting

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

func TestAuditIDPredicate(t *testing.T) {
	req := httptest.NewRequest("GET", "/?action=sync&object_or_request_id=ABCDEF0123456789ABCDEF0123456789&result=success", nil)
	f, err := parseFilters(&auth.Request{C: &gin.Context{Request: req}}, []string{"action", "object_or_request_id", "result"})
	if err != nil {
		t.Fatal(err)
	}
	const want = " WHERE action = $1 AND (resource_id = $2 OR request_id = $2) AND result = $3"
	if got := f.where(); got != want {
		t.Fatalf("predicate = %q, want %q", got, want)
	}
	if want := []any{"sync", "abcdef01-2345-6789-abcd-ef0123456789", "success"}; !reflect.DeepEqual(f.args, want) {
		t.Fatalf("args = %v, want %v", f.args, want)
	}
}
