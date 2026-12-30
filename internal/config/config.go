package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"scansnap-api/internal/network"
)

const (
	DefaultListenAddr        = "[::]:8090"
	DefaultAllowedCIDRs      = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fd7a:115c:a1e0::/48"
	DefaultScanimageBin      = "scanimage"
	DefaultDevicePrefix      = "fujitsu:"
	DefaultScanTimeoutSecs   = 120
	DefaultStatusTimeoutSecs = 15
	DefaultMaxPagesLimit     = 500
)

type Config struct {
	ListenAddr    string
	AllowedCIDRs  *network.AllowList
	ScanimageBin  string
	DeviceName    string
	DevicePrefix  string
	ScanTimeout   time.Duration
	StatusTimeout time.Duration
	MaxPagesLimit int
	LogLevel      slog.Level
}

func LoadFromEnv() (*Config, error) {
	listenAddr := envNonEmpty("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = DefaultListenAddr
	}
	if err := validateListenAddr(listenAddr); err != nil {
		return nil, err
	}

	cidrsRaw := envNonEmpty("ALLOWED_CIDRS")
	if cidrsRaw == "" {
		cidrsRaw = DefaultAllowedCIDRs
	}
	allowList, err := network.ParseAllowListCSV(cidrsRaw)
	if err != nil {
		return nil, fmt.Errorf("invalid ALLOWED_CIDRS: %w", err)
	}

	scanimageBin := envNonEmpty("SCANIMAGE_BIN")
	if scanimageBin == "" {
		scanimageBin = DefaultScanimageBin
	}

	deviceName := envNonEmpty("DEVICE_NAME")

	devicePrefix := DefaultDevicePrefix
	if raw, ok := os.LookupEnv("DEVICE_PREFIX"); ok {
		devicePrefix = raw
	}

	scanTimeoutSecs, err := loadPositiveInt("SCAN_TIMEOUT_SECS", DefaultScanTimeoutSecs)
	if err != nil {
		return nil, err
	}
	statusTimeoutSecs, err := loadPositiveInt("STATUS_TIMEOUT_SECS", DefaultStatusTimeoutSecs)
	if err != nil {
		return nil, err
	}
	maxPagesLimit, err := loadPositiveInt("MAX_PAGES_LIMIT", DefaultMaxPagesLimit)
	if err != nil {
		return nil, err
	}

	logLevel, err := ParseLogLevel(envNonEmpty("LOG_LEVEL"))
	if err != nil {
		return nil, err
	}

	return &Config{
		ListenAddr:    listenAddr,
		AllowedCIDRs:  allowList,
		ScanimageBin:  scanimageBin,
		DeviceName:    deviceName,
		DevicePrefix:  devicePrefix,
		ScanTimeout:   time.Duration(scanTimeoutSecs) * time.Second,
		StatusTimeout: time.Duration(statusTimeoutSecs) * time.Second,
		MaxPagesLimit: maxPagesLimit,
		LogLevel:      logLevel,
	}, nil
}

func ParsePositiveInt(name, raw string) (int, error) {
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive integer", name, raw)
	}
	return v, nil
}

func ParseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid LOG_LEVEL %q: expected debug, info, warn, or error", raw)
	}
}

func validateListenAddr(addr string) error {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid LISTEN_ADDR %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid LISTEN_ADDR %q: port must be between 1 and 65535", addr)
	}
	return nil
}

func envNonEmpty(name string) string {
	return strings.TrimSpace(os.Getenv(name))
}

func loadPositiveInt(name string, defaultVal int) (int, error) {
	raw := envNonEmpty(name)
	if raw == "" {
		return defaultVal, nil
	}
	return ParsePositiveInt(name, raw)
}
