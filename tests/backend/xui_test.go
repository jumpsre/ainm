package backend_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jumpsre/ainm/services/api/xui"
)

func TestPanel(t *testing.T) {
	f := start(t, restartDisabled)
	ctx := context.Background()
	invalid, e := xui.New(f.base, nonce(16))
	check(t, e)
	if _, e = invalid.Status(ctx); !errors.Is(e, xui.ErrAuth) {
		t.Fatalf("invalid bearer: %v", e)
	}
	if code, _ := f.request(t, "", "GET", "server/status", nil); code != 404 {
		t.Fatalf("missing bearer: HTTP %d", code)
	}
	t.Log("Bearer 认证：管理令牌可读状态，无令牌和错误令牌均被拒绝")
	user := allocation("revoke")
	same := allocation("same")
	other := allocation("other")
	first, second := f.inbounds[0], f.inbounds[1]
	for _, a := range []xui.Account{user, same} {
		check(t, f.p.Create(ctx, first, a))
	}
	check(t, f.p.Create(ctx, first, user))
	check(t, f.p.Create(ctx, second, other))
	user.Enable = false
	user.ExpiryTime = time.Now().Add(time.Hour).UnixMilli()
	check(t, f.p.Update(ctx, first, user))
	got, e := f.p.Account(ctx, user.Email)
	check(t, e)
	if got.Client.Enable || got.Client.ExpiryTime != user.ExpiryTime || got.Client.UUID != user.UUID {
		t.Fatal("disabled account readback mismatch")
	}
	user.Enable = true
	check(t, f.p.Update(ctx, first, user))
	t.Log("创建、重复创建、禁用和更改到期时间均通过回读校验")

	t.Run("traffic", func(t *testing.T) {
		meter := allocation("meter")
		check(t, f.p.Create(ctx, first, meter))
		before, e := f.p.Traffic(ctx, meter.Email)
		check(t, e)
		c := live(t, f.ports[0], meter)
		// Count the successful handshake's 16 echoed application bytes as well.
		data := bytes.Repeat([]byte("0123456789abcdef"), 4096)
		for range 16 {
			check(t, exchange(c, data))
		}
		check(t, c.Close())
		sent := int64(16*len(data) + 16)
		deadline := time.Now().Add(20 * time.Second)
		// Characterize v3.12.0 per-user accounting, allowing a 1 KiB
		// difference per direction for this 1 MiB application payload.
		const tolerance int64 = 1024
		var previousUp, previousDown int64
		for {
			current, e := f.p.Traffic(ctx, meter.Email)
			check(t, e)
			up, down := current.Up-before.Up, current.Down-before.Down
			upErr, downErr := up-sent, down-sent
			if time.Now().After(deadline) {
				t.Fatalf("20 s 内流量读数未收敛：实传 %d B，上行 %d B（%+d），下行 %d B（%+d），各方向容差 %d B", sent, up, upErr, down, downErr, tolerance)
			}
			if up == previousUp && down == previousDown && upErr >= -tolerance && upErr <= tolerance && downErr >= -tolerance && downErr <= tolerance {
				t.Logf("连续两次读数稳定，流量：各方向实传 %d B；面板上行 %d B（误差 %+d B），下行 %d B（误差 %+d B）", sent, up, upErr, down, downErr)
				break
			}
			previousUp, previousDown = up, down
			time.Sleep(time.Second)
		}
	})
	t.Run("revocation", func(t *testing.T) {
		existing := live(t, f.ports[0], user)
		start := time.Now()
		check(t, f.p.Delete(ctx, user.Email))
		if _, e := f.p.Account(ctx, user.Email); !errors.Is(e, xui.ErrMissing) {
			t.Fatalf("deleted account lookup: %v", e)
		}
		// Require repeated credential-specific failures while a fresh connection on
		// the very same listener still moves data with the control credential.
		var firstFailure time.Duration
		consecutive := 0
		for time.Since(start) < 60*time.Second {
			bad := probe(f.ports[0], user)
			elapsed := time.Since(start)
			good := probe(f.ports[0], same)
			if disconnected(bad) && good == nil {
				if consecutive == 0 {
					firstFailure = elapsed
				}
				consecutive++
				if consecutive == 3 {
					break
				}
			} else {
				consecutive = 0
			}
			time.Sleep(200 * time.Millisecond)
		}
		if consecutive != 3 || time.Since(start) > 60*time.Second {
			t.Fatal("删除后 60 s 内未确认新连接被持续拒绝")
		}
		t.Logf("自发起删除至首次确认新连接被拒 %s；同一入站有效凭据仍可传输", firstFailure)
		// v3.12.0, restartXrayOnClientDisable=false: deleting the user
		// rejects new sessions but the already authenticated stream forwards.
		if !streamAlive(t, existing) {
			t.Fatal("删除后原连接已断开，预期仍可回显")
		}
		t.Logf("删除后 %s，原连接仍可回显", time.Since(start))
		check(t, f.p.Delete(ctx, user.Email))
		t.Log("重复删除成功")
	})
	t.Run("dedicated-inbound", func(t *testing.T) {
		dedicated := live(t, f.ports[0], same)
		control := live(t, f.ports[1], other)
		check(t, f.p.SetEnable(ctx, first, false))
		deadline := time.Now().Add(20 * time.Second)
		for {
			err := probe(f.ports[0], same)
			if time.Now().After(deadline) {
				t.Fatalf("20 s 内未确认入站停用，最后一次探测：%v", err)
			}
			if listenerOff(err) {
				break
			}
			if err != nil {
				t.Fatalf("入站停用状态无法确认：%v", err)
			}
			time.Sleep(150 * time.Millisecond)
		}
		// v3.12.0 characterization with forced restart disabled: both
		// established VLESS streams are expected to survive a listener toggle.
		// Hold it off beyond the panel's 30 s pending-restart cycle.
		offSince := time.Now()
		dedicatedAlive, controlAlive := true, true
		for {
			if dedicatedAlive {
				dedicatedAlive = streamAlive(t, dedicated)
			}
			if controlAlive {
				controlAlive = streamAlive(t, control)
			}
			if err := probe(f.ports[0], same); !listenerOff(err) {
				t.Fatalf("停用期间新连接未被明确拒绝：%v", err)
			}
			if time.Since(offSince) >= 35*time.Second {
				break
			}
			time.Sleep(time.Second)
		}
		offDuration := time.Since(offSince)
		check(t, f.p.SetEnable(ctx, first, true))
		live(t, f.ports[0], same)
		live(t, f.ports[1], other)
		dedicatedAfter := dedicatedAlive && streamAlive(t, dedicated)
		controlAfter := controlAlive && streamAlive(t, control)
		t.Logf("入站确认停用 %s；专属入站原连接在停用期间/恢复后存活=%t/%t，另一入站原连接存活=%t/%t", offDuration, dedicatedAlive, dedicatedAfter, controlAlive, controlAfter)
		if !dedicatedAfter || !controlAfter {
			t.Fatal("v3.12.0 特征不符：预期启停专属入站后，两条原连接均持续传输")
		}
	})
	for _, kind := range []string{"expiry", "quota"} {
		t.Run(kind, func(t *testing.T) {
			a := allocation(kind)
			check(t, f.p.Create(ctx, first, a))
			c := live(t, f.ports[0], a)
			trigger := time.Now()
			if kind == "expiry" {
				trigger = trigger.Add(3 * time.Second)
				a.ExpiryTime = trigger.UnixMilli()
				check(t, f.p.Update(ctx, first, a))
				time.Sleep(time.Until(trigger))
			} else {
				a.TotalGB = 32768
				check(t, f.p.Update(ctx, first, a))
				c = live(t, f.ports[0], a)
				check(t, exchange(c, bytes.Repeat([]byte("x"), 65536)))
				trigger = time.Now()
			}
			// Characterize v3.12.0 enforcement in both the panel records and
			// Xray. A listener outage cannot establish credential revocation.
			var disabledAt time.Duration
			for {
				v, e := f.p.Traffic(ctx, a.Email)
				check(t, e)
				rec, e := f.p.Account(ctx, a.Email)
				check(t, e)
				var rejected, controlOK bool
				if !v.Enable && !rec.Client.Enable {
					if disabledAt == 0 {
						disabledAt = time.Since(trigger)
					}
					rejected = disconnected(probe(f.ports[0], a))
					controlOK = probe(f.ports[0], same) == nil
				}
				elapsed := time.Since(trigger)
				if elapsed > 60*time.Second {
					t.Fatalf("%s 超过 60 s：traffic.enable=%t、client.enable=%t、新连接被拒=%t、同入站对照可传输=%t", kind, v.Enable, rec.Client.Enable, rejected, controlOK)
				}
				if rejected && controlOK {
					t.Logf("%s：面板在 %s 内禁用，%s 内确认新连接被拒，同入站对照可传输", kind, disabledAt, elapsed)
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
		})
	}
	t.Run("scope", func(t *testing.T) { scopeMatrix(t, f) })
}
