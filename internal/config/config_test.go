package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load with a clean environment: %v", err)
	}

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"Addr", cfg.Addr, ":8080"},
		{"StaticDir", cfg.StaticDir, "web/static"},
		{"LogLevel", cfg.LogLevel, "info"},
		{"LogFormat", cfg.LogFormat, "text"},
		{"MaxSessions", cfg.MaxSessions, 500},
		{"SessionTTL", cfg.SessionTTL, 2 * time.Hour},
		{"AIBudget", cfg.AIBudget, 2 * time.Second},
		{"RateLimit", cfg.RateLimit, float64(20)},
		{"RateBurst", cfg.RateBurst, 40},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if cfg.HardwareToken != "" {
		t.Errorf("HardwareToken defaults to %q, want empty", cfg.HardwareToken)
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	t.Setenv("COTUONGX_ADDR", ":9999")
	t.Setenv("COTUONGX_LOG_LEVEL", "debug")
	t.Setenv("COTUONGX_LOG_FORMAT", "json")
	t.Setenv("COTUONGX_MAX_SESSIONS", "12")
	t.Setenv("COTUONGX_SESSION_TTL", "45m")
	t.Setenv("COTUONGX_AI_BUDGET", "750ms")
	t.Setenv("COTUONGX_HARDWARE_TOKEN", "board-token")
	t.Setenv("COTUONGX_ALLOWED_ORIGINS", "https://a.example , https://b.example")
	t.Setenv("COTUONGX_RATE_LIMIT", "2.5")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Addr != ":9999" || cfg.LogLevel != "debug" || cfg.LogFormat != "json" {
		t.Errorf("basic settings not applied: %+v", cfg)
	}
	if cfg.MaxSessions != 12 || cfg.SessionTTL != 45*time.Minute || cfg.AIBudget != 750*time.Millisecond {
		t.Errorf("numeric settings not applied: %+v", cfg)
	}
	if cfg.HardwareToken != "board-token" {
		t.Errorf("HardwareToken = %q", cfg.HardwareToken)
	}
	if cfg.RateLimit != 2.5 {
		t.Errorf("RateLimit = %v, want 2.5", cfg.RateLimit)
	}
	want := []string{"https://a.example", "https://b.example"}
	if len(cfg.AllowedOrigins) != len(want) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, want)
	}
	for i := range want {
		if cfg.AllowedOrigins[i] != want[i] {
			t.Errorf("AllowedOrigins[%d] = %q, want %q (whitespace should be trimmed)",
				i, cfg.AllowedOrigins[i], want[i])
		}
	}
}

func TestLoadReportsEveryInvalidVariableAtOnce(t *testing.T) {
	// A bad deploy config should be fixable in one pass, not one restart per
	// mistake.
	t.Setenv("COTUONGX_MAX_SESSIONS", "lots")
	t.Setenv("COTUONGX_SESSION_TTL", "forever")
	t.Setenv("COTUONGX_LOG_LEVEL", "chatty")

	_, err := Load()
	if err == nil {
		t.Fatal("Load accepted three invalid variables")
	}
	for _, key := range []string{"COTUONGX_MAX_SESSIONS", "COTUONGX_SESSION_TTL", "COTUONGX_LOG_LEVEL"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestSimulatorFlag(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EnableSimulator {
		t.Error("the simulator should default on while there is no physical board")
	}

	t.Setenv("COTUONGX_ENABLE_SIMULATOR", "false")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if cfg.EnableSimulator {
		t.Error("COTUONGX_ENABLE_SIMULATOR=false was ignored")
	}

	t.Setenv("COTUONGX_ENABLE_SIMULATOR", "maybe")
	if _, err = Load(); err == nil {
		t.Error("Load accepted a non-boolean COTUONGX_ENABLE_SIMULATOR")
	}
}
