package backend_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jumpsre/ainm/services/api/xui"
)

func scopeMatrix(t *testing.T, f *fixture) {
	ctx := context.Background()
	id := f.inbounds[0]
	for _, scope := range []string{"monitor", "node-sync"} {
		t.Run(scope, func(t *testing.T) {
			f.logOnFailure(t)
			token := f.token(t, scope)
			reader, e := xui.New(f.base, token)
			check(t, e)
			_, e = reader.Status(ctx)
			check(t, e) // Distinguish a live restricted token from an invalid one.
			a := allocation(scope)
			target := allocation(scope + "-add")
			check(t, f.p.Create(ctx, id, a))
			addBody := map[string]any{"inboundIds": []int{id}, "client": map[string]any{"email": target.Email, "id": target.UUID, "subId": target.SubID, "enable": true}}
			// v3.12.0 characterization of the 16 contract operations.
			// Each boolean states whether the corresponding token may call the handler.
			routes := []struct {
				method, path      string
				body              any
				monitor, nodeSync bool
			}{
				{"GET", "server/status", nil, true, true},
				{"GET", "server/getXrayVersion", nil, true, false},
				{"GET", "inbounds/list", nil, false, true},
				{"GET", fmt.Sprintf("inbounds/get/%d", id), nil, false, false},
				{"POST", fmt.Sprintf("inbounds/setEnable/%d", id), map[string]bool{"enable": true}, false, false},
				{"POST", "clients/add", addBody, false, true},
				{"POST", "clients/update/" + a.Email, map[string]int64{"totalGB": 1234567}, false, true},
				{"GET", "clients/get/" + a.Email, nil, false, false},
				{"GET", "clients/list/paged", nil, false, false},
				{"GET", "clients/traffic/" + a.Email, nil, false, false},
				{"GET", "inbounds/trafficSnapshot", nil, false, true},
				{"POST", "clients/onlines", nil, false, true},
				{"POST", "clients/lastOnline", nil, false, true},
				{"GET", "server/getConfigJson", nil, false, false},
				{"GET", "server/networkInterfaces", nil, false, false},
				{"POST", "clients/del/" + a.Email, nil, false, true},
			}
			for _, r := range routes {
				code, v := f.request(t, token, r.method, r.path, r.body)
				allowed := r.monitor
				if scope == "node-sync" {
					allowed = r.nodeSync
				}
				switch {
				case !allowed && code == 403 && v.Success != nil && !*v.Success:
					t.Logf("%s %s %s：权限拒绝（403）", scope, r.method, r.path)
				case allowed && code == 200 && v.Success != nil && *v.Success:
					t.Logf("%s %s %s：允许且调用成功", scope, r.method, r.path)
					switch r.path {
					case "clients/add":
						rec, e := f.p.Account(ctx, target.Email)
						check(t, e)
						if rec.Client.UUID != target.UUID || len(rec.InboundIDs) != 1 || rec.InboundIDs[0] != id {
							t.Fatal("scope add readback mismatch")
						}
					case "clients/update/" + a.Email:
						rec, e := f.p.Account(ctx, a.Email)
						check(t, e)
						if rec.Client.TotalGB != 1234567 {
							t.Fatal("scope update readback mismatch")
						}
					case "clients/del/" + a.Email:
						_, e := f.p.Account(ctx, a.Email)
						if !errors.Is(e, xui.ErrMissing) {
							t.Fatalf("scope delete readback: %v", e)
						}
					case fmt.Sprintf("inbounds/setEnable/%d", id):
						got, e := f.p.Inbound(ctx, id)
						check(t, e)
						if !got.Enable {
							t.Fatal("scope setEnable readback mismatch")
						}
					}
				case allowed && r.path == "server/getXrayVersion" && code == 200 && v.Success != nil:
					// This handler queries GitHub and can reach its upstream rate limit.
					t.Logf("%s %s %s：通过权限检查，版本查询失败：%s", scope, r.method, r.path, v.Msg)
				default:
					t.Errorf("%s %s %s：预期允许=%t，实际 HTTP %d: %s", scope, r.method, r.path, allowed, code, v.Msg)
				}
			}
		})
	}
}
