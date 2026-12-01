package backend_test

import (
	"context"
	"testing"
	"time"
)

// Characterize v3.12.0 with the panel's default restart-on-disable setting.
// Deleting one VLESS client should terminate established streams across the
// local Xray, while credentials on the untouched inbound remain usable.
func TestDefaultRestartOnDelete(t *testing.T) {
	f := start(t, panelDefault)
	ctx := context.Background()
	revoked := allocation("default-revoked")
	other := allocation("default-control")
	check(t, f.p.Create(ctx, f.inbounds[0], revoked))
	check(t, f.p.Create(ctx, f.inbounds[1], other))

	// Let pending restarts from fixture provisioning run before attributing a
	// subsequent disconnection to the deletion. Both sockets must echo first.
	time.Sleep(35 * time.Second)
	revokedStream := live(t, f.ports[0], revoked)
	controlStream := live(t, f.ports[1], other)
	check(t, exchange(revokedStream, []byte(nonce(16))))
	check(t, exchange(controlStream, []byte(nonce(16))))

	started := time.Now()
	check(t, f.p.Delete(ctx, revoked.Email))
	var revokedClosed, controlClosed, reconnected time.Duration
	const observation = 45 * time.Second
	const limit = 60 * time.Second
	for {
		if revokedClosed == 0 && !streamAlive(t, revokedStream) {
			revokedClosed = time.Since(started)
		}
		if controlClosed == 0 && !streamAlive(t, controlStream) {
			controlClosed = time.Since(started)
		}
		if controlClosed != 0 && reconnected == 0 && probe(f.ports[1], other) == nil {
			reconnected = time.Since(started)
		}
		elapsed := time.Since(started)
		if elapsed >= observation && revokedClosed != 0 && controlClosed != 0 && reconnected != 0 {
			break
		}
		if elapsed >= limit {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("默认设置下自发起删除至观测结束 %s；被删客户端原连接断开 %s，另一入站原连接断开 %s，对照凭据首次重连成功 %s（0 表示未观测到）", time.Since(started), revokedClosed, controlClosed, reconnected)
	if revokedClosed == 0 || revokedClosed > limit || controlClosed == 0 || controlClosed > limit || reconnected == 0 || reconnected > limit {
		t.Fatalf("预期默认设置下两条原连接均在 %s 内断开，对照客户端可用原凭据重连", limit)
	}
	check(t, probe(f.ports[1], other))
	if err := probe(f.ports[0], revoked); !listenerOff(err) {
		t.Fatalf("恢复后被删凭据未被明确拒绝：%v", err)
	}
}
