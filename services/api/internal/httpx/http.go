package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const RequestIDHeader = "X-Request-ID"

func Error(c *gin.Context, status int, code, message string) {
	ErrorWithDetails(c, status, code, message, nil)
}

func ErrorWithDetails(c *gin.Context, status int, code, message string, details map[string]string) {
	payload := gin.H{"code": code, "message": message, "request_id": c.GetString(RequestIDHeader)}
	if len(details) > 0 {
		payload["details"] = details
	}
	c.AbortWithStatusJSON(status, gin.H{"error": payload})
}

// Decode accepts a single non-null JSON object and rejects unknown fields.
func Decode[T any](c *gin.Context) (*T, bool) {
	reader := http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var value *T
	if err := decoder.Decode(&value); err != nil || value == nil || decoder.Decode(new(any)) != io.EOF {
		Error(c, 400, "VALIDATION_FAILED", "Invalid JSON request.")
		return nil, false
	}
	return value, true
}

func Router(pool *pgxpool.Pool, trustedProxies []string) (*gin.Engine, error) {
	engine := gin.New()
	if err := engine.SetTrustedProxies(trustedProxies); err != nil {
		return nil, errors.New("invalid ANM_TRUSTED_PROXIES")
	}
	engine.Use(func(c *gin.Context) {
		id := uuid.Must(uuid.NewV7()).String()
		c.Set(RequestIDHeader, id)
		c.Header(RequestIDHeader, id)
		defer func() {
			if recover() != nil {
				if !c.Writer.Written() {
					Error(c, http.StatusInternalServerError, "INTERNAL", "Internal server error.")
				} else {
					c.Abort()
				}
			}
		}()
		c.Next()
	})
	engine.NoRoute(func(c *gin.Context) { Error(c, http.StatusNotFound, "NOT_FOUND", "Resource not found.") })
	health := func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			Error(c, 503, "SERVICE_UNAVAILABLE", "Database unavailable.")
			return
		}
		c.JSON(200, gin.H{"status": "ok", "version": "1.0.0-m1"})
	}
	engine.GET("/admin/v1/healthz", health)
	engine.GET("/healthz", health)
	return engine, nil
}
