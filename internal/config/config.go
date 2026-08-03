// Package config loads runtime settings from the environment so the same
// binary can run unchanged on a laptop, in Docker and on the board's companion
// Raspberry Pi.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the fully-resolved runtime configuration.
type Config struct {
	// Addr is the listen address, e.g. ":8080".
	Addr string
	// StaticDir is the directory served under /static.
	StaticDir string
	// LogLevel is one of debug, info, warn, error.
	LogLevel string
	// LogFormat is "text" or "json". JSON is the right choice behind a log
	// aggregator; text is easier to read during development.
	LogFormat string

	// MaxSessions caps concurrent sessions.
	MaxSessions int
	// SessionTTL is the idle timeout before a session is evicted.
	SessionTTL time.Duration
	// SweepInterval is how often idle sessions are reaped.
	SweepInterval time.Duration
	// AIBudget caps engine thinking time per move.
	AIBudget time.Duration

	// HardwareToken, when set, is required in the X-Board-Token header on the
	// /hardware endpoint. Empty disables the check — acceptable on a private
	// LAN, but it should always be set when the server is reachable publicly.
	HardwareToken string
	// EnableSimulator serves the board simulator at /simulator. It is a
	// development tool that stands in for the physical board, so it defaults on
	// while there is no hardware, and should be turned off on a public host.
	EnableSimulator bool
	// AllowedOrigins is the CORS allow-list. Empty means same-origin only.
	AllowedOrigins []string
	// RateLimit is the sustained per-IP request rate (requests/second) for
	// mutating endpoints. Zero disables limiting.
	RateLimit float64
	// RateBurst is the per-IP burst allowance.
	RateBurst int

	// ReadHeaderTimeout guards against slowloris.
	ReadHeaderTimeout time.Duration
	// WriteTimeout must stay 0: SSE responses are long-lived by design.
	ShutdownTimeout time.Duration
}

// Load reads configuration from the environment, applying defaults for anything
// unset. It returns an error listing every invalid variable at once rather than
// failing on the first, so a bad deploy config is fixed in one pass.
func Load() (Config, error) {
	var errs []string
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Sprintf(format, args...))
	}

	c := Config{
		Addr:              envStr("COTUONGX_ADDR", ":8080"),
		StaticDir:         envStr("COTUONGX_STATIC_DIR", "web/static"),
		LogLevel:          strings.ToLower(envStr("COTUONGX_LOG_LEVEL", "info")),
		LogFormat:         strings.ToLower(envStr("COTUONGX_LOG_FORMAT", "text")),
		HardwareToken:     os.Getenv("COTUONGX_HARDWARE_TOKEN"),
		ReadHeaderTimeout: 5 * time.Second,
		ShutdownTimeout:   10 * time.Second,
	}

	var err error
	if c.MaxSessions, err = envInt("COTUONGX_MAX_SESSIONS", 500); err != nil {
		fail("COTUONGX_MAX_SESSIONS: %v", err)
	}
	if c.SessionTTL, err = envDuration("COTUONGX_SESSION_TTL", 2*time.Hour); err != nil {
		fail("COTUONGX_SESSION_TTL: %v", err)
	}
	if c.SweepInterval, err = envDuration("COTUONGX_SWEEP_INTERVAL", 5*time.Minute); err != nil {
		fail("COTUONGX_SWEEP_INTERVAL: %v", err)
	}
	if c.AIBudget, err = envDuration("COTUONGX_AI_BUDGET", 2*time.Second); err != nil {
		fail("COTUONGX_AI_BUDGET: %v", err)
	}
	if c.RateLimit, err = envFloat("COTUONGX_RATE_LIMIT", 20); err != nil {
		fail("COTUONGX_RATE_LIMIT: %v", err)
	}
	if c.RateBurst, err = envInt("COTUONGX_RATE_BURST", 40); err != nil {
		fail("COTUONGX_RATE_BURST: %v", err)
	}
	if c.EnableSimulator, err = envBool("COTUONGX_ENABLE_SIMULATOR", true); err != nil {
		fail("COTUONGX_ENABLE_SIMULATOR: %v", err)
	}

	if origins := os.Getenv("COTUONGX_ALLOWED_ORIGINS"); origins != "" {
		for _, o := range strings.Split(origins, ",") {
			if o = strings.TrimSpace(o); o != "" {
				c.AllowedOrigins = append(c.AllowedOrigins, o)
			}
		}
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		fail("COTUONGX_LOG_LEVEL: %q is not one of debug|info|warn|error", c.LogLevel)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		fail("COTUONGX_LOG_FORMAT: %q is not one of text|json", c.LogFormat)
	}

	if len(errs) > 0 {
		return c, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return c, nil
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def, fmt.Errorf("%q is not an integer", v)
	}
	return n, nil
}

func envFloat(key string, def float64) (float64, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def, fmt.Errorf("%q is not a number", v)
	}
	return f, nil
}

func envBool(key string, def bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def, fmt.Errorf("%q is not a boolean (try true/false, 1/0)", v)
	}
	return b, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def, fmt.Errorf("%q is not a duration (try 30s, 5m, 2h)", v)
	}
	return d, nil
}
