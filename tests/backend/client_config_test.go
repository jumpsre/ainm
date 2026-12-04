package backend_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// Use the released client's public HTTP flow to inspect the same credentials
// that the real panel fixture synchronized and the allocator assigned.
func (f *inventoryAPI) bundleReader() (string, func(string, string)) {
	t := f.t
	username := "sync-user"
	account := f.call("POST", "/users", payload{"username": username}, 201, "")
	user := account["user"].(payload)["id"].(string)
	base := strings.TrimSuffix(f.endpoint, "/admin/v1") + "/client/v1"
	var token string
	call := func(method, path string, body payload, status int) payload {
		t.Helper()
		var raw []byte
		var err error
		if body != nil {
			raw, err = json.Marshal(body)
			check(t, err)
		}
		req, err := http.NewRequest(method, base+path, bytes.NewReader(raw))
		check(t, err)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := f.client.Do(req)
		check(t, err)
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s: HTTP %d", path, resp.StatusCode)
		}
		var out payload
		if status != 204 {
			check(t, json.NewDecoder(resp.Body).Decode(&out))
		}
		return out
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	dev := payload{"install_id": uuid.NewString(), "public_key": base64.RawURLEncoding.EncodeToString(pub), "name": "sync fixture", "os": "linux", "arch": "amd64", "client_version": "test"}
	pair := call("POST", "/auth/login", payload{"login": username, "password": account["initial_password"], "device": dev, "remember": false}, 200)
	token = pair["access_token"].(string)
	call("POST", "/auth/password", payload{"current_password": account["initial_password"], "new_password": rand.Text()}, 204)
	return user, func(id, secret string) {
		t.Helper()
		reply := call("GET", "/config", nil, 200)
		raw, err := base64.RawURLEncoding.DecodeString(reply["payload"].(string))
		check(t, err)
		var config struct {
			Allocations []struct {
				ID   string `json:"allocation_id"`
				Node struct{ Credential map[string]string }
			}
		}
		check(t, json.Unmarshal(raw, &config))
		if secret == "" {
			if len(config.Allocations) != 0 {
				t.Fatal("excluded synchronized credential in bundle")
			}
			return
		}
		if len(config.Allocations) != 1 || config.Allocations[0].ID != id || len(config.Allocations[0].Node.Credential) != 1 || config.Allocations[0].Node.Credential["uuid"] != secret {
			t.Fatal("incorrect synchronized VLESS allocation")
		}
	}
}
