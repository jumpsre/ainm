package backend_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Include complete rows so a replaced credential or role cannot pass a count-only check.
func (f *inventoryAPI) adminSnapshot(id string) string {
	f.t.Helper()
	var state string
	err := f.db.QueryRow(f.t.Context(), `SELECT jsonb_build_array(
		to_jsonb(a),
		(SELECT jsonb_agg(role_id ORDER BY role_id) FROM admin_roles WHERE admin_id=a.id),
		(SELECT jsonb_agg(c ORDER BY c.id) FROM admin_recovery_codes c WHERE admin_id=a.id),
		(SELECT jsonb_agg(s ORDER BY s.id) FROM admin_sessions s WHERE admin_id=a.id)
	)::text FROM admins a WHERE a.id=$1`, id).Scan(&state)
	check(f.t, err)
	return state
}

func (f *inventoryAPI) assertAdminRefusal(id, method, path string, body payload, status int, code string) {
	f.t.Helper()
	before := f.adminSnapshot(id)
	response := f.call(method, path, body, status, code)
	requestID := response["error"].(payload)["request_id"].(string)
	if requestID == "" {
		f.t.Fatal("missing request ID")
	}
	if f.adminSnapshot(id) != before {
		f.t.Fatalf("%s %s changed administrator data", method, path)
	}
	f.assertDB("SELECT NOT EXISTS(SELECT FROM audit_logs WHERE request_id=$1)", requestID)
}

func TestAdminSelfProtection(t *testing.T) {
	f := allocationFixture(t)
	f.call("POST", "/auth/reauth", payload{"password": f.password}, 204, "")
	// A second active super admin ensures the self checks also apply when losing one is safe.
	f.call("POST", "/admins", payload{"username": "second", "roles": []string{"super_admin"}}, 201, "")
	f.exec(`UPDATE admins SET must_change_password=false, totp_secret_enc=$2,
		totp_enabled_at=now(), totp_last_step=1 WHERE id=$1`, f.admin, []byte("bound secret"))
	f.exec("INSERT INTO admin_recovery_codes(id,admin_id,code_hash) VALUES($1,$2,'existing code hash')", uuid.Must(uuid.NewV7()), f.admin)
	path := "/admins/" + f.admin
	for _, body := range []payload{{}, {"roles": []string{}}, {"roles": "auditor"}, {"roles": []any{nil}}, {"roles": []string{"auditor"}, "extra": true}} {
		f.assertAdminRefusal(f.admin, "PUT", path+"/roles", body, 400, "VALIDATION_FAILED")
	}
	for _, tc := range []struct {
		method, path string
		body         payload
	}{
		{"POST", path + "/disable", nil},
		{"PUT", path + "/roles", payload{"roles": []string{"auditor"}}},
		{"PUT", "/admins/" + strings.ToUpper(f.admin) + "/roles", payload{"roles": []string{"auditor"}}},
		{"PUT", path + "/roles", payload{"roles": []string{"unknown"}}},
		{"POST", path + "/reset-credentials", nil},
	} {
		f.assertAdminRefusal(f.admin, tc.method, tc.path, tc.body, 409, "SELF_PROTECTED")
		f.call("GET", "/auth/me", nil, 200, "")
	}
	for _, want := range [][]any{{"auditor", "super_admin"}, {"super_admin"}} {
		f.call("PUT", path+"/roles", payload{"roles": want}, 200, "")
		got := f.call("GET", "/auth/me", nil, 200, "")["admin"].(payload)["roles"]
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("roles after successful update = %v, want %v", got, want)
		}
	}
}

func TestLastSuperAdminProtection(t *testing.T) {
	f := allocationFixture(t)
	second := f.allocationSession()
	f.token, f.csrf = second.token, second.csrf
	secondID := f.call("GET", "/auth/me", nil, 200, "")["admin"].(payload)["id"].(string)
	f.exec("UPDATE admin_roles SET role_id=(SELECT id FROM roles WHERE name='ops_admin') WHERE admin_id=$1", secondID)
	f.exec("UPDATE admin_sessions SET reauthenticated_at=now() WHERE admin_id=$1", secondID)
	f.exec("UPDATE roles SET role_permissions=array_append(role_permissions,'admin:manage') WHERE name='ops_admin'")
	defer f.exec("UPDATE roles SET role_permissions=array_remove(role_permissions,'admin:manage') WHERE name='ops_admin'")

	path := "/admins/" + f.admin
	f.assertAdminRefusal(f.admin, "POST", path+"/disable", nil, 409, "LAST_SUPER_ADMIN")
	f.assertAdminRefusal(f.admin, "PUT", path+"/roles", payload{"roles": []string{"auditor"}}, 409, "LAST_SUPER_ADMIN")
}
