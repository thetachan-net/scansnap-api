package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"scansnap-api/internal/httperr"
)

type StatusResponse struct {
	Connected *bool          `json:"connected"`
	Device    *string        `json:"device"`
	Busy      bool           `json:"busy"`
	Sensors   map[string]any `json:"sensors"`
	Message   string         `json:"message,omitempty"`
}

type OptionsResponse struct {
	Device  string         `json:"device"`
	Options []OptionInfo   `json:"options"`
	Sensors map[string]any `json:"sensors"`
}

type ScanResult struct {
	Source     string
	Pages      [][]byte
	DurationMs int64
}

// Service serializes access to the USB scanner so HTTP handlers and future
// button watchers share the same lock.
type Service struct {
	exec          CommandExecutor
	mu            sync.Mutex
	metaMu        sync.Mutex
	lastDevice    string
	deviceName    string
	devicePrefix  string
	statusTimeout time.Duration
	scanTimeout   time.Duration
	maxPagesLimit int
}

func NewService(
	exec CommandExecutor,
	deviceName, devicePrefix string,
	statusTimeout, scanTimeout time.Duration,
	maxPagesLimit int,
) *Service {
	return &Service{
		exec:          exec,
		lastDevice:    deviceName,
		deviceName:    deviceName,
		devicePrefix:  devicePrefix,
		statusTimeout: statusTimeout,
		scanTimeout:   scanTimeout,
		maxPagesLimit: maxPagesLimit,
	}
}

func (s *Service) Status(ctx context.Context) StatusResponse {
	if !s.mu.TryLock() {
		last := s.getLastDevice()
		var connected *bool
		var device *string
		if last != "" {
			connected = boolPtr(true)
			device = strPtr(last)
		}
		return StatusResponse{
			Connected: connected,
			Device:    device,
			Busy:      true,
			Sensors:   nil,
			Message:   "scanner is busy",
		}
	}
	defer s.mu.Unlock()

	device, appErr := s.resolveDevice(ctx)
	if appErr != nil {
		if appErr.Status == 404 {
			s.setLastDevice("")
			return StatusResponse{
				Connected: boolPtr(false),
				Device:    nil,
				Busy:      false,
				Sensors:   nil,
				Message:   appErr.Message,
			}
		}
		var devPtr *string
		if last := s.getLastDevice(); last != "" {
			devPtr = strPtr(last)
		}
		return StatusResponse{
			Connected: boolPtr(false),
			Device:    devPtr,
			Busy:      false,
			Sensors:   nil,
			Message:   appErr.Message,
		}
	}

	opts, appErr := s.readOptions(ctx, device)
	if appErr != nil {
		return StatusResponse{
			Connected: boolPtr(false),
			Device:    strPtr(device),
			Busy:      false,
			Sensors:   nil,
			Message:   appErr.Message,
		}
	}

	return StatusResponse{
		Connected: boolPtr(true),
		Device:    strPtr(device),
		Busy:      false,
		Sensors:   opts.Sensors,
	}
}

func (s *Service) Options(ctx context.Context) (*OptionsResponse, *httperr.AppError) {
	if !s.mu.TryLock() {
		return nil, httperr.Conflict("scanner is busy")
	}
	defer s.mu.Unlock()

	device, appErr := s.resolveDevice(ctx)
	if appErr != nil {
		return nil, appErr
	}
	return s.readOptions(ctx, device)
}

func (s *Service) Scan(ctx context.Context, req *ScanRequest) (*ScanResult, *httperr.AppError) {
	if req == nil {
		req = &ScanRequest{}
	}

	// Validate before taking the lock or touching USB.
	geom, appErr := req.Validate(s.maxPagesLimit)
	if appErr != nil {
		return nil, appErr
	}
	source, needsSensors, appErr := req.ResolveStaticSource()
	if appErr != nil {
		return nil, appErr
	}

	if !s.mu.TryLock() {
		return nil, httperr.Conflict("scanner is busy")
	}
	defer s.mu.Unlock()

	started := time.Now()
	device, appErr := s.resolveDevice(ctx)
	if appErr != nil {
		return nil, appErr
	}

	if needsSensors {
		opts, appErr := s.readOptions(ctx, device)
		if appErr != nil {
			return nil, appErr
		}
		source, appErr = ResolveAutoSource(opts.Sensors, req.Duplex)
		if appErr != nil {
			return nil, appErr
		}
	}

	tmpDir, err := os.MkdirTemp("", "scansnap-*")
	if err != nil {
		return nil, httperr.Internal(fmt.Sprintf("failed to create temp dir: %v", err))
	}
	defer os.RemoveAll(tmpDir)

	batchPattern := filepath.Join(tmpDir, "page_%04d.pnm")
	args := BuildScanArgs(device, source, req, geom, batchPattern)
	out, err := s.exec.Run(ctx, args, s.scanTimeout)
	if err != nil {
		return nil, toAppError(err)
	}

	paths, err := collectBatchPages(tmpDir)
	if err != nil {
		return nil, httperr.Internal(err.Error())
	}
	if out.ExitCode != 0 {
		if appErr := ClassifyScanFailure(out.Stderr, len(paths)); appErr != nil {
			return nil, appErr
		}
	}
	if len(paths) == 0 {
		return nil, httperr.Conflict("no pages scanned (document feeder may be empty)")
	}

	pages := make([][]byte, 0, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, httperr.Internal(fmt.Sprintf("failed to read scanned page: %v", err))
		}
		pages = append(pages, data)
	}

	durationMs := time.Since(started).Milliseconds()
	slog.Info("scan completed",
		"device", device,
		"source", source,
		"pages", len(pages),
		"duration_ms", durationMs,
	)

	return &ScanResult{
		Source:     source,
		Pages:      pages,
		DurationMs: durationMs,
	}, nil
}

func collectBatchPages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read temp scan dir: %w", err)
	}

	var paths []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "page_") && strings.HasSuffix(name, ".pnm") {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths, nil
}

func (s *Service) resolveDevice(ctx context.Context) (string, *httperr.AppError) {
	if s.deviceName != "" {
		return s.deviceName, nil
	}

	out, err := s.exec.Run(ctx, []string{"-f", "%d\n"}, s.statusTimeout)
	if err != nil {
		return "", toAppError(err)
	}
	if out.ExitCode != 0 {
		return "", httperr.Internal(fmt.Sprintf("failed to list scanners: %s", SummarizeStderr(out.Stderr)))
	}

	device, ok := ParseDeviceList(out.Stdout, s.devicePrefix)
	if !ok {
		return "", httperr.NotFound(fmt.Sprintf("no scanner matching prefix %q found", s.devicePrefix))
	}
	s.setLastDevice(device)
	return device, nil
}

func (s *Service) readOptions(ctx context.Context, device string) (*OptionsResponse, *httperr.AppError) {
	out, err := s.exec.Run(ctx, []string{"-d", device, "-A"}, s.statusTimeout)
	if err != nil {
		return nil, toAppError(err)
	}
	if out.ExitCode != 0 {
		return nil, ClassifyScanFailure(out.Stderr, 0)
	}

	parsed := ParseScanimageOptions(out.Stdout)
	return &OptionsResponse{
		Device:  device,
		Options: parsed.Options,
		Sensors: parsed.Sensors,
	}, nil
}

func toAppError(err error) *httperr.AppError {
	var appErr *httperr.AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return httperr.Internal(err.Error())
}

func (s *Service) getLastDevice() string {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	return s.lastDevice
}

func (s *Service) setLastDevice(device string) {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	s.lastDevice = device
}

func boolPtr(v bool) *bool { return &v }

func strPtr(v string) *string { return &v }
