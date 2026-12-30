package test

import (
	"log/slog"
	"testing"

	"scansnap-api/internal/config"
)

func TestParsePositiveInt(t *testing.T) {
	v, err := config.ParsePositiveInt("SCAN_TIMEOUT_SECS", "30")
	if err != nil || v != 30 {
		t.Fatalf("expected 30, nil; got %d, %v", v, err)
	}

	for _, invalid := range []string{"0", "-1", "abc", ""} {
		if _, err := config.ParsePositiveInt("MAX_PAGES_LIMIT", invalid); err == nil {
			t.Errorf("expected error for %q, got nil", invalid)
		}
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"":        slog.LevelInfo,
		"info":    slog.LevelInfo,
		"debug":   slog.LevelDebug,
		"WARN":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
	}
	for raw, want := range cases {
		got, err := config.ParseLogLevel(raw)
		if err != nil || got != want {
			t.Errorf("ParseLogLevel(%q) = %v, %v; want %v, nil", raw, got, err, want)
		}
	}

	if _, err := config.ParseLogLevel("trace"); err == nil {
		t.Error("expected error for invalid log level")
	}
}
