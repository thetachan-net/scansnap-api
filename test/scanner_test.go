package test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"scansnap-api/internal/scanner"
)

type mockExecutor struct {
	listOut    scanner.CommandOutput
	optionsOut scanner.CommandOutput
	started    chan struct{}
	release    chan struct{}
}

func (m *mockExecutor) Run(_ context.Context, args []string, _ time.Duration) (scanner.CommandOutput, error) {
	if len(args) > 0 && args[0] == "-f" {
		if m.started != nil {
			close(m.started)
			<-m.release
		}
		return m.listOut, nil
	}
	if slices.Contains(args, "-A") {
		return m.optionsOut, nil
	}
	return scanner.CommandOutput{}, nil
}

const sampleScanimageOptions = `
All options specific to device 'fujitsu:ScanSnap iX1300:1234567':
  Standard:
    --source ADF Front|ADF Back|ADF Duplex|Card Front|Card Back|Card Duplex [ADF Front]
        Selects the scan source (such as a document-feeder).
    --mode Lineart|Halftone|Gray|Color [Lineart]
        Selects the scan mode.
    --resolution 50..600dpi (in steps of 1) [600]
  Geometry:
    -l 0..219.428mm (in steps of 0.0211639) [0]
    --page-width 0..219.428mm (in steps of 0.0211639) [215.872]
  Enhancement:
    --swdeskew[=(yes|no)] [no]
        Rotate image to correct skew.
    --ht-type Dither|Diffusion [inactive]
  Sensors:
    --page-loaded[=(yes|no)] [no] [hardware]
    --card-loaded[=(yes|no)] [yes] [hardware]
    --cover-open[=(yes|no)] [no] [hardware]
    --error-code 0..255 [0] [hardware]
    --skew-angle -128..127 [-2] [hardware]
`

func TestParseDeviceList(t *testing.T) {
	out := strings.Join([]string{
		"Created directory: /var/lib/snmp/cert_indexes",
		"scanimage: no SANE devices found",
		"escl:http://192.168.1.50:80",
		"fujitsu:ScanSnap iX1300:1234567",
	}, "\n")

	dev, ok := scanner.ParseDeviceList(out, "fujitsu:")
	if !ok || dev != "fujitsu:ScanSnap iX1300:1234567" {
		t.Fatalf("got %q, %v; want fujitsu device", dev, ok)
	}

	if _, ok := scanner.ParseDeviceList("Created directory: /var/lib/snmp/cert_indexes\n", "fujitsu:"); ok {
		t.Error("expected no device when only SNMP warning is present")
	}

	if _, ok := scanner.ParseDeviceList("scanimage: no SANE devices found\n", ""); ok {
		t.Error("expected error line with space after colon to be ignored")
	}

	dev, ok = scanner.ParseDeviceList(out, "")
	if !ok || dev != "escl:http://192.168.1.50:80" {
		t.Fatalf("empty prefix got %q, %v; want escl device", dev, ok)
	}
}

func TestParseScanimageOptions(t *testing.T) {
	parsed := scanner.ParseScanimageOptions(sampleScanimageOptions)

	findOpt := func(name string) *scanner.OptionInfo {
		for i := range parsed.Options {
			if parsed.Options[i].Name == name {
				return &parsed.Options[i]
			}
		}
		return nil
	}

	src := findOpt("source")
	if src == nil || src.Group != "Standard" || src.Current != "ADF Front" {
		t.Fatalf("unexpected source option: %+v", src)
	}
	if src.Description != "Selects the scan source (such as a document-feeder)." {
		t.Errorf("unexpected description: %q", src.Description)
	}

	deskew := findOpt("swdeskew")
	if deskew == nil || deskew.Domain != "[=(yes|no)]" || deskew.Current != false || deskew.Inactive {
		t.Fatalf("unexpected swdeskew option: %+v", deskew)
	}

	ht := findOpt("ht-type")
	if ht == nil || !ht.Inactive || ht.Current != nil {
		t.Fatalf("unexpected ht-type option: %+v", ht)
	}

	if parsed.Sensors["page-loaded"] != false {
		t.Errorf("page-loaded = %v; want false", parsed.Sensors["page-loaded"])
	}
	if parsed.Sensors["card-loaded"] != true {
		t.Errorf("card-loaded = %v; want true", parsed.Sensors["card-loaded"])
	}
	if parsed.Sensors["error-code"] != int64(0) {
		t.Errorf("error-code = %#v; want int64(0)", parsed.Sensors["error-code"])
	}
	if parsed.Sensors["skew-angle"] != int64(-2) {
		t.Errorf("skew-angle = %#v; want int64(-2)", parsed.Sensors["skew-angle"])
	}
}

func TestSummarizeStderr(t *testing.T) {
	raw := "Created directory: /var/lib/snmp/cert_indexes\n  line 1  \n\nline 2\n"
	if got := scanner.SummarizeStderr(raw); got != "line 1 | line 2" {
		t.Errorf("got %q; want %q", got, "line 1 | line 2")
	}

	long := strings.Repeat("あ", 510)
	got := scanner.SummarizeStderr(long)
	if !strings.HasSuffix(got, "...") || len([]rune(got)) != 503 {
		t.Errorf("unexpected truncated length: %d", len([]rune(got)))
	}
}

func TestServiceStatusAndOptions(t *testing.T) {
	exec := &mockExecutor{
		listOut: scanner.CommandOutput{
			ExitCode: 0,
			Stdout:   "fujitsu:ScanSnap iX1300:1234567\n",
		},
		optionsOut: scanner.CommandOutput{
			ExitCode: 0,
			Stdout:   sampleScanimageOptions,
		},
	}
	svc := scanner.NewService(exec, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	status := svc.Status(context.Background())
	if status.Connected == nil || !*status.Connected || status.Busy {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.Device == nil || *status.Device != "fujitsu:ScanSnap iX1300:1234567" {
		t.Fatalf("unexpected device: %v", status.Device)
	}
	if status.Sensors["card-loaded"] != true {
		t.Errorf("expected card-loaded=true, got %v", status.Sensors["card-loaded"])
	}

	opts, appErr := svc.Options(context.Background())
	if appErr != nil {
		t.Fatalf("unexpected options error: %v", appErr)
	}
	if opts.Device != "fujitsu:ScanSnap iX1300:1234567" || len(opts.Options) == 0 {
		t.Fatalf("unexpected options response: %+v", opts)
	}
}

func TestServiceNotFoundAndBusyConflict(t *testing.T) {
	missingSvc := scanner.NewService(&mockExecutor{
		listOut: scanner.CommandOutput{ExitCode: 0, Stdout: ""},
	}, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	st := missingSvc.Status(context.Background())
	if st.Connected == nil || *st.Connected || st.Device != nil {
		t.Fatalf("expected disconnected status, got %+v", st)
	}
	if _, appErr := missingSvc.Options(context.Background()); appErr == nil || appErr.Status != http.StatusNotFound {
		t.Fatalf("expected 404 error, got %v", appErr)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	busySvc := scanner.NewService(&mockExecutor{
		listOut:    scanner.CommandOutput{ExitCode: 0, Stdout: "fujitsu:ScanSnap iX1300:1234567\n"},
		optionsOut: scanner.CommandOutput{ExitCode: 0, Stdout: sampleScanimageOptions},
		started:    started,
		release:    release,
	}, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = busySvc.Options(context.Background())
	}()

	<-started
	busyStatus := busySvc.Status(context.Background())
	if !busyStatus.Busy || busyStatus.Sensors != nil {
		t.Fatalf("expected busy status without sensors, got %+v", busyStatus)
	}
	if _, appErr := busySvc.Options(context.Background()); appErr == nil || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 conflict while busy, got %v", appErr)
	}

	close(release)
	<-done
}

type cachingMockExecutor struct {
	listCalls  int
	staleOnce  bool
	listDevice string
}

func (m *cachingMockExecutor) Run(_ context.Context, args []string, _ time.Duration) (scanner.CommandOutput, error) {
	if len(args) > 0 && args[0] == "-f" {
		m.listCalls++
		return scanner.CommandOutput{ExitCode: 0, Stdout: m.listDevice + "\n"}, nil
	}
	if slices.Contains(args, "-A") {
		if m.staleOnce {
			m.staleOnce = false
			return scanner.CommandOutput{
				ExitCode: 1,
				Stderr:   "scanimage: open of device 'fujitsu:old' failed: Invalid argument",
			}, nil
		}
		return scanner.CommandOutput{ExitCode: 0, Stdout: sampleScanimageOptions}, nil
	}
	return scanner.CommandOutput{}, nil
}

func TestServiceCachesDeviceAndRediscoversOnNotFound(t *testing.T) {
	exec := &cachingMockExecutor{listDevice: "fujitsu:ScanSnap iX1300:1234567"}
	svc := scanner.NewService(exec, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	if _, err := svc.Options(context.Background()); err != nil {
		t.Fatalf("first Options failed: %v", err)
	}
	if _, err := svc.Options(context.Background()); err != nil {
		t.Fatalf("second Options failed: %v", err)
	}
	if exec.listCalls != 1 {
		t.Fatalf("expected device list to be cached (1 call), got %d", exec.listCalls)
	}

	exec.staleOnce = true
	exec.listDevice = "fujitsu:ScanSnap iX1300:9999999"
	opts, err := svc.Options(context.Background())
	if err != nil {
		t.Fatalf("Options after stale cache failed: %v", err)
	}
	if exec.listCalls != 2 || opts.Device != "fujitsu:ScanSnap iX1300:9999999" {
		t.Fatalf("expected re-discovery to new device, listCalls=%d device=%q", exec.listCalls, opts.Device)
	}
}
