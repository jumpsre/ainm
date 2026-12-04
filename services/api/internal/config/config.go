package config

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jumpsre/ainm/services/api/internal/secret"
)

type Service struct {
	DatabaseURL, Listen string
	StreamContext       context.Context
	PingInterval        time.Duration
	APIHosts            []string
	ProbeHost, ProbeURL string
	Secrets             *secret.Envelope
	CookieSecure        bool
	TrustedProxies      []string
	AccessTokenSeconds  int
}

func DatabaseURL() (string, error) {
	url := os.Getenv("ANM_DATABASE_URL")
	if url == "" {
		return "", errors.New("ANM_DATABASE_URL is required")
	}
	return url, nil
}

func Load() (Service, error) {
	var c Service
	var err error
	c.DatabaseURL, err = DatabaseURL()
	if err != nil {
		return c, err
	}
	c.Secrets, err = secret.Load(os.Getenv("ANM_MASTER_KEY_FILE"))
	if err != nil {
		return c, err
	}
	c.AccessTokenSeconds = 600
	if raw, ok := os.LookupEnv("ANM_ACCESS_TOKEN_TTL_SECONDS"); ok {
		c.AccessTokenSeconds, err = strconv.Atoi(raw)
		if err != nil || c.AccessTokenSeconds < 1 || c.AccessTokenSeconds > 600 {
			return c, errors.New("ANM_ACCESS_TOKEN_TTL_SECONDS must be an integer from 1 to 600")
		}
	}
	c.Listen = os.Getenv("ANM_LISTEN")
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8080"
	}
	c.CookieSecure = true
	if raw, ok := os.LookupEnv("ANM_COOKIE_SECURE"); ok {
		c.CookieSecure, err = strconv.ParseBool(raw)
		if err != nil {
			return c, errors.New("invalid ANM_COOKIE_SECURE")
		}
	}
	if err = c.controlPlane(os.Getenv("ANM_CLIENT_API_HOSTS"), os.Getenv("ANM_PROBE_URL")); err != nil {
		return c, err
	}
	c.TrustedProxies = TrustedProxies()
	return c, nil
}

func TrustedProxies() []string {
	var proxies []string
	if raw := os.Getenv("ANM_TRUSTED_PROXIES"); raw != "" {
		for _, proxy := range strings.Split(raw, ",") {
			proxies = append(proxies, strings.TrimSpace(proxy))
		}
	}
	return proxies
}
