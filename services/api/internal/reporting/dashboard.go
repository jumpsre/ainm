// Package reporting serves the administrative dashboard and event history.
package reporting

import (
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

func Register(router *gin.Engine, s interface {
	Protected(string, bool, int, auth.Handler) gin.HandlerFunc
}) {
	g := router.Group("/admin/v1")
	g.GET("/dashboard/summary", s.Protected("dashboard:read", false, 200, summary))
	g.GET("/login-logs", s.Protected("audit:read", false, 200, page(true)))
	g.GET("/audit-logs", s.Protected("audit:read", false, 200, page(false)))
	g.GET("/audit-logs/export", s.Protected("audit:export", false, 200, export))
}

const loginColumns = "id,occurred_at,subject_type,login_name,result,reason,coalesce(host(source_ip),'') AS source_ip"

func summary(r *auth.Request) (any, error) {
	// One statement gives all aggregates and both lists the same snapshot.
	const query = `SELECT jsonb_build_object('generated_at',now(),
 'users',(SELECT jsonb_build_object('total',count(*),'active',count(*) FILTER(WHERE status='active'),'disabled',count(*) FILTER(WHERE status='disabled')) FROM users),
 'devices',(SELECT jsonb_build_object('total',count(*),'online',count(*) FILTER(WHERE d.status='active' AND u.status='active' AND d.last_seen_at >= now()-interval '5 minutes')) FROM devices d JOIN users u ON u.id=d.user_id),
 'ips',(SELECT jsonb_build_object('total',coalesce(sum(n),0),'by_status',coalesce(jsonb_object_agg(status,n),'{}')) FROM (SELECT status,count(*) n FROM ip_resources GROUP BY status) counts),
 'nodes',(SELECT jsonb_build_object('total',count(*),'enabled',count(*) FILTER(WHERE status='enabled'),'disabled',count(*) FILTER(WHERE status='disabled')) FROM nodes WHERE NOT retired),
 'panels',(SELECT jsonb_build_object('total',count(*),'failing',count(*) FILTER(WHERE enabled AND last_sync_ok=false)) FROM panels),
 'allocations',(SELECT jsonb_build_object('active',count(*) FILTER(WHERE status='active'),'revoking',count(*) FILTER(WHERE status='revoking'),
 'revoking_overdue',count(*) FILTER(WHERE status='revoking' AND revoked_at < now()-make_interval(mins=>(SELECT revoke_alert_minutes FROM settings WHERE id)))) FROM ip_allocations),
 'expiring',(SELECT coalesce(jsonb_agg(e ORDER BY expires_at,id,kind),'[]') FROM (
 SELECT 'user' AS kind,id,coalesce(nullif(display_name,''),username) AS label,expires_at FROM users
 UNION ALL SELECT 'ip',id,coalesce(nullif(label,''),host(address)),expires_at FROM ip_resources
 ) e WHERE expires_at BETWEEN now() AND now()+interval '7 days'),
 'recent_logins',(SELECT coalesce(jsonb_agg(l ORDER BY occurred_at DESC,id DESC),'[]') FROM
 (SELECT ` + loginColumns + ` FROM login_logs ORDER BY occurred_at DESC,id DESC LIMIT 10) l))`
	var out json.RawMessage
	err := r.Tx.QueryRow(r, query).Scan(&out)
	return out, err
}
