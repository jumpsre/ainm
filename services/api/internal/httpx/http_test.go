package httpx

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestStrictJSON(t *testing.T) {
	router, err := Router(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	type input struct {
		Name string `json:"name"`
	}
	router.POST("/test", func(c *gin.Context) {
		if v, ok := Decode[input](c); ok {
			c.String(200, v.Name)
		}
	})
	for _, body := range []string{`{"name":"ok"}`, `{"unknown":1}`, `{} {}`, `null`, `[]`, `{"name":`, ""} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", "/test", strings.NewReader(body)))
		if body == `{"name":"ok"}` {
			if w.Code != 200 || w.Body.String() != "ok" {
				t.Fatal("valid body rejected")
			}
			continue
		}
		var result struct {
			Error struct {
				Code, Message string
				RequestID     string `json:"request_id"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		id := w.Header().Get(RequestIDHeader)
		if w.Code != 400 || result.Error.Code != "VALIDATION_FAILED" || result.Error.Message == "" || result.Error.RequestID != id || uuid.Validate(id) != nil {
			t.Errorf("unexpected error response %d %s", w.Code, w.Body)
		}
	}
}
