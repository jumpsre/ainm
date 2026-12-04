package auth

import (
	"crypto/ed25519"
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Parse the whole list before accepting a match. Commas inside quoted tags
// are opaque tag bytes, and a malformed suffix invalidates the entire field.
func matchesVersion(headers []string, version string) bool {
	field := strings.Trim(strings.Join(headers, ","), " \t")
	if field == "*" {
		return true
	}
	matched := false
	for field != "" {
		if field[0] == ',' {
			field = strings.TrimLeft(field[1:], " \t")
			continue
		}
		field = strings.TrimPrefix(field, "W/")
		if !strings.HasPrefix(field, "\"") {
			return false
		}
		tag, rest, ok := strings.Cut(field[1:], "\"")
		if !ok {
			return false
		}
		for i := range len(tag) {
			if tag[i] < 0x21 || tag[i] == 0x7f {
				return false
			}
		}
		matched = matched || tag == version
		field = strings.TrimLeft(rest, " \t")
		if field != "" && field[0] != ',' {
			return false
		}
	}
	return matched
}

func (s *ClientService) getConfig(r *clientRequest) (any, error) {
	var version int64
	var expires *time.Time
	var limit, hours, poll int
	var policy json.RawMessage
	err := r.tx.QueryRow(r, `SELECT (SELECT max(version) FROM config_versions WHERE user_id=u.id),u.expires_at,u.device_limit,
 (p.config#>>'{sync,offline_lease_hours}')::integer,(p.config#>>'{sync,poll_seconds}')::integer,
 (p.config-'sync') || jsonb_build_object('version',p.version)
 FROM users u CROSS JOIN policies p WHERE u.id=$1 AND p.is_default`, r.User).Scan(&version, &expires, &limit, &hours, &poll, &policy)
	if err != nil {
		return nil, err
	}
	decimal := strconv.FormatInt(version, 10)
	r.c.Header("ETag", `W/"`+decimal+`"`)
	if matchesVersion(r.c.Request.Header.Values("If-None-Match"), decimal) {
		return afterCommit(func() { r.c.Status(304) }), nil
	}
	lease := r.now.Add(time.Duration(hours) * time.Hour)
	if expires != nil {
		*expires = expires.UTC()
		if expires.Before(lease) {
			lease = *expires
		}
	}
	allocations, err := s.bundleAllocations(r)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(gin.H{
		"schema": 1, "user_id": r.User, "device_id": r.Device, "version": version,
		"issued_at": r.now, "lease_expires_at": lease,
		"account":     gin.H{"status": "active", "expires_at": expires, "device_limit": limit},
		"allocations": allocations, "policy": policy,
		"control_plane": gin.H{"api_hosts": s.settings.APIHosts, "probe_host": s.settings.ProbeHost},
		"sync":          gin.H{"poll_seconds": poll},
	})
	if err != nil {
		return nil, err
	}
	return gin.H{"payload": url64.EncodeToString(raw), "signature": url64.EncodeToString(ed25519.Sign(s.config.key, raw)), "kid": s.config.id}, nil
}
func (s *ClientService) bundleAllocations(r *clientRequest) ([]gin.H, error) {
	rows, err := r.tx.Query(r, `SELECT a.id,a.is_default,a.expires_at,coalesce(nullif(i.label,''),host(i.address)),
 jsonb_build_object('address',host(i.address),'version',i.ip_version,'country',nullif(i.country,''),'region',nullif(i.region,''),
 'city',nullif(i.city,''),'asn',i.asn,'isp',nullif(i.isp,''),'type',i.ip_type),
 n.id,n.name,n.protocol,n.server_address,n.server_port,n.transport,c.id,coalesce(c.username,''),c.secret_enc
 FROM ip_allocations a JOIN ip_resources i ON i.id=a.ip_id JOIN nodes n ON n.id=a.node_id JOIN proxy_credentials c ON c.id=a.credential_id
 WHERE a.user_id=$1 AND a.status='active' AND i.status='allocated' AND n.status='enabled' AND n.upstream_state IN ('ok','unknown')
 AND c.deleted_at IS NULL AND c.upstream_state IN ('ok','unknown') ORDER BY a.id`, r.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []gin.H{}
	for rows.Next() {
		var id, node, credential uuid.UUID
		var def bool
		var expires *time.Time
		var label, name, protocol, server, username string
		var port int
		var transport, ip json.RawMessage
		var encrypted []byte
		if err = rows.Scan(&id, &def, &expires, &label, &ip, &node, &name, &protocol, &server, &port, &transport, &credential, &username, &encrypted); err != nil {
			return nil, err
		}
		if expires != nil {
			*expires = expires.UTC()
		}
		plain, err := s.settings.Secrets.Decrypt(credential, encrypted)
		if err != nil {
			return nil, err
		}
		creds := gin.H{}
		if protocol == "vless" || protocol == "vmess" {
			creds["uuid"] = string(plain)
		} else {
			creds["password"] = string(plain)
		}
		clear(plain)
		if (protocol == "http" || protocol == "socks5") && username != "" {
			creds["username"] = username
		}
		result = append(result, gin.H{
			"allocation_id": id, "is_default": def, "expires_at": expires, "label": label, "ip": ip,
			"node": gin.H{"id": node, "name": name, "protocol": protocol, "server": server, "port": port, "transport": transport, "credential": creds},
		})
	}
	return result, rows.Err()
}

var ackError = regexp.MustCompile("^[A-Za-z0-9_.-]{1,64}$")

func (s *ClientService) ackConfig(r *clientRequest) (any, error) {
	f, err := r.body("version", "status", "measured_egress_ip", "error_code")
	if err != nil {
		return nil, err
	}
	var version int64
	var address, code *string
	status, _ := f.str("status", 1, 8)
	if json.Unmarshal(f["version"], &version) != nil || version < 1 || !slices.Contains([]string{"applied", "rejected", "failed"}, status) {
		return nil, invalid
	}
	if json.Unmarshal(f["error_code"], &code) != nil || code != nil && !ackError.MatchString(*code) {
		return nil, invalid
	}
	if json.Unmarshal(f["measured_egress_ip"], &address) != nil {
		return nil, invalid
	}
	if address != nil {
		ip, err := netip.ParseAddr(*address)
		if err != nil || ip.Zone() != "" || len(*address) > 45 {
			return nil, invalid
		}
		*address = ip.Unmap().String()
	}
	ack := gin.H{"version": version, "status": status, "measured_egress_ip": address, "error_code": code}
	tag, err := r.tx.Exec(r, `UPDATE devices SET config_ack=$1,config_ack_at=$2 WHERE id=$3 AND $4::bigint<=(SELECT max(version) FROM config_versions WHERE user_id=$5)`, ack, r.now, r.Device, version, r.User)
	if err == nil && tag.RowsAffected() == 0 {
		return nil, invalid
	}
	return nil, err
}
func (s *ClientService) probeConfig(r *clientRequest) (any, error) {
	return gin.H{"probe_host": s.settings.ProbeHost, "egress_url": s.settings.ProbeURL}, nil
}
