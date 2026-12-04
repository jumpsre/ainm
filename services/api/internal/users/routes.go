// Package users implements administrative user and device management.
package users

import (
	"encoding/json"
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

type request = auth.Request

var invalid = auth.Problem(400, "VALIDATION_FAILED")
var missing = auth.Problem(404, "NOT_FOUND")
var exists = auth.Problem(409, "ALREADY_EXISTS")
var stale = auth.Problem(409, "VERSION_CONFLICT")

func Register(router *gin.Engine, sessions *auth.Service) {
	g := router.Group("/admin/v1")
	registerRoutes(func(method, path, perm string, status int, h auth.Handler) {
		g.Handle(method, path, sessions.Protected(perm, false, status, h))
	})
}

func registerRoutes(route func(method, path, permission string, status int, h auth.Handler)) {
	route("GET", "/users", "user:read", 200, page(userList))
	route("POST", "/users", "user:write", 201, create)
	route("GET", "/users/:id", "user:read", 200, getUser)
	route("PATCH", "/users/:id", "user:write", 200, update)
	for _, action := range []string{"enable", "disable", "reset-password", "force-logout"} {
		status := 200
		if action == "force-logout" {
			status = 204
		}
		route("POST", "/users/:id/"+action, "user:write", status, userAction(action))
	}
	route("GET", "/users/:id/devices", "device:read", 200, children(deviceList))
	route("GET", "/users/:id/allocations", "allocation:read", 200, children(allocationList))
	route("GET", "/devices", "device:read", 200, page(deviceList))
	for _, action := range []string{"enable", "disable", "unbind"} {
		route("POST", "/devices/:id/"+action, "device:write", 200, deviceAction(action))
	}
}

func target(r *request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.C.Param("id"))
	if err != nil {
		return uuid.Nil, missing
	}
	return id, nil
}

func dbError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return exists
	}
	return err
}

func record(r *request, source, predicate string, args ...any) (json.RawMessage, error) {
	var body json.RawMessage
	query, args := viewArgs(r, "SELECT row_to_json(v) FROM ("+source+" WHERE "+predicate+") v", args...)
	err := r.Tx.QueryRow(r, query, args...).Scan(&body)
	return body, dbError(err)
}
