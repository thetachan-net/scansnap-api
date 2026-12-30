package test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"scansnap-api/internal/scanner"
)

func TestScanRequestValidatePaperSizeAndConflicts(t *testing.T) {
	var omitted scanner.ScanRequest
	if err := json.Unmarshal([]byte(`{}`), &omitted); err != nil {
		t.Fatal(err)
	}
	geom, appErr := omitted.Validate(500)
	if appErr != nil {
		t.Fatalf("unexpected error: %v", appErr)
	}
	if geom.PageWidthMM == nil || *geom.PageWidthMM != 210 || geom.PageHeightMM == nil || *geom.PageHeightMM != 297 {
		t.Fatalf("expected default A4 page size, got %+v", geom)
	}
	if geom.WidthMM == nil || *geom.WidthMM != 210 || geom.HeightMM == nil || *geom.HeightMM != 297 {
		t.Fatalf("expected default A4 scan area, got %+v", geom)
	}

	var explicitNull scanner.ScanRequest
	if err := json.Unmarshal([]byte(`{"paper_size": null}`), &explicitNull); err != nil {
		t.Fatal(err)
	}
	geomNull, appErr := explicitNull.Validate(500)
	if appErr != nil {
		t.Fatalf("unexpected error: %v", appErr)
	}
	if geomNull.PageWidthMM != nil || geomNull.PageHeightMM != nil {
		t.Fatalf("expected omitted dimensions for paper_size=null, got %+v", geomNull)
	}

	var custom scanner.ScanRequest
	if err := json.Unmarshal([]byte(`{"page_width_mm": 100, "page_height_mm": 150}`), &custom); err != nil {
		t.Fatal(err)
	}
	geomCustom, appErr := custom.Validate(500)
	if appErr != nil {
		t.Fatalf("unexpected error: %v", appErr)
	}
	if geomCustom.PageWidthMM == nil || *geomCustom.PageWidthMM != 100 || geomCustom.WidthMM == nil || *geomCustom.WidthMM != 100 {
		t.Fatalf("unexpected custom geometry: %+v", geomCustom)
	}

	invalidPayloads := []string{
		`{"paper_size": "A4", "page_width_mm": 200}`,
		`{"source": "ADF Front", "duplex": true}`,
		`{"mode": "Sepia"}`,
		`{"resolution": 1200}`,
		`{"resolution": 0}`,
		`{"jpeg_quality": 0}`,
		`{"paper_size": "A5", "left_mm": 100, "width_mm": 60}`,
		`{"max_pages": 0}`,
		`{"max_pages": 501}`,
		`{"bgcolor": "Yellow"}`,
	}
	for _, payload := range invalidPayloads {
		var req scanner.ScanRequest
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			t.Fatalf("unmarshal %s failed: %v", payload, err)
		}
		if _, appErr := req.Validate(500); appErr == nil || appErr.Status != http.StatusBadRequest {
			t.Errorf("expected 400 for %s, got %v", payload, appErr)
		}
	}

	nan := math.NaN()
	nanReq := scanner.ScanRequest{PageWidthMM: &nan}
	if _, appErr := nanReq.Validate(500); appErr == nil || appErr.Status != http.StatusBadRequest {
		t.Errorf("expected 400 for NaN width, got %v", appErr)
	}
}

func TestResolveAutoSource(t *testing.T) {
	sensors := map[string]any{
		"cover-open":  false,
		"card-loaded": true,
		"page-loaded": false,
	}
	if got, err := scanner.ResolveAutoSource(sensors, false); err != nil || got != "Card Front" {
		t.Fatalf("got %q, %v; want Card Front", got, err)
	}
	if got, err := scanner.ResolveAutoSource(sensors, true); err != nil || got != "Card Duplex" {
		t.Fatalf("got %q, %v; want Card Duplex", got, err)
	}

	sensors["card-loaded"] = false
	sensors["page-loaded"] = true
	if got, err := scanner.ResolveAutoSource(sensors, false); err != nil || got != "ADF Front" {
		t.Fatalf("got %q, %v; want ADF Front", got, err)
	}
	if got, err := scanner.ResolveAutoSource(sensors, true); err != nil || got != "ADF Duplex" {
		t.Fatalf("got %q, %v; want ADF Duplex", got, err)
	}

	sensors["page-loaded"] = false
	if _, err := scanner.ResolveAutoSource(sensors, false); err == nil || err.Status != http.StatusConflict {
		t.Fatalf("expected 409 when empty, got %v", err)
	}

	sensors["cover-open"] = true
	sensors["card-loaded"] = true
	if _, err := scanner.ResolveAutoSource(sensors, false); err == nil || err.Status != http.StatusConflict {
		t.Fatalf("expected 409 when cover open, got %v", err)
	}
}

func TestBuildScanArgs(t *testing.T) {
	swDeskew := true
	swCrop := false
	swSkip := 15
	bg := "White"
	dropout := "Red"
	bufMode := "On"
	maxPages := 10
	req := scanner.ScanRequest{
		Source:       "ADF",
		Duplex:       true,
		Mode:         "Color",
		SwDeskew:     &swDeskew,
		SwCrop:       &swCrop,
		SwSkip:       &swSkip,
		BgColor:      &bg,
		DropoutColor: &dropout,
		BufferMode:   &bufMode,
		MaxPages:     &maxPages,
	}
	geom, err := req.Validate(500)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := scanner.BuildScanArgs(
		"fujitsu:ScanSnap iX1300:1234567",
		"ADF Duplex",
		&req,
		geom,
		"/tmp/test/page_%04d.pnm",
	)
	want := []string{
		"--device-name", "fujitsu:ScanSnap iX1300:1234567",
		"--source", "ADF Duplex",
		"--mode", "Color",
		"--resolution", "300",
		"--page-width", "210",
		"--page-height", "297",
		"-l", "0",
		"-t", "0",
		"-x", "210",
		"-y", "297",
		"--swdeskew", "yes",
		"--swcrop", "no",
		"--swskip", "15",
		"--bgcolor", "White",
		"--dropoutcolor", "Red",
		"--buffermode", "On",
		"--batch-count=10",
		"--format=pnm",
		"--batch=/tmp/test/page_%04d.pnm",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("args mismatch:\ngot:  %q\nwant: %q", args, want)
	}
}

func TestClassifyScanFailure(t *testing.T) {
	if err := scanner.ClassifyScanFailure("scanimage: sane_start: Document feeder out of documents", 0); err == nil || err.Status != http.StatusConflict {
		t.Errorf("expected 409 for 0 pages out of documents, got %v", err)
	}
	if err := scanner.ClassifyScanFailure("scanimage: sane_start: Document feeder out of documents", 2); err != nil {
		t.Errorf("expected nil for >0 pages out of documents, got %v", err)
	}
	if err := scanner.ClassifyScanFailure("scanimage: sane_start: Document feeder jammed", 1); err == nil || err.Status != http.StatusConflict {
		t.Errorf("expected 409 for jam, got %v", err)
	}
	if err := scanner.ClassifyScanFailure("scanimage: sane_start: Cover open", 0); err == nil || err.Status != http.StatusConflict {
		t.Errorf("expected 409 for cover open, got %v", err)
	}
	if err := scanner.ClassifyScanFailure("scanimage: open of device 'fujitsu:foo' failed: Invalid argument", 0); err == nil || err.Status != http.StatusNotFound {
		t.Errorf("expected 404 for missing device, got %v", err)
	}
	if err := scanner.ClassifyScanFailure("double feed detected", 1); err == nil || err.Status != http.StatusConflict {
		t.Errorf("expected 409 for double feed, got %v", err)
	}
}

type scanMockExecutor struct {
	listOut     scanner.CommandOutput
	optionsOut  scanner.CommandOutput
	scanOut     scanner.CommandOutput
	writePages  int
	lastTempDir string
	started     chan struct{}
	release     chan struct{}
}

func (m *scanMockExecutor) Run(_ context.Context, args []string, _ time.Duration) (scanner.CommandOutput, error) {
	if len(args) > 0 && args[0] == "-f" {
		return m.listOut, nil
	}
	if slices.Contains(args, "-A") {
		return m.optionsOut, nil
	}
	if m.started != nil {
		close(m.started)
		<-m.release
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--batch=") {
			pattern := strings.TrimPrefix(a, "--batch=")
			m.lastTempDir = filepath.Dir(pattern)
			for i := 1; i <= m.writePages; i++ {
				p := filepath.Join(m.lastTempDir, fmt.Sprintf("page_%04d.pnm", i))
				data := append([]byte("P6\n1 1\n255\n"), byte(i), 2, 3)
				if err := os.WriteFile(p, data, 0o600); err != nil {
					return scanner.CommandOutput{}, err
				}
			}
		}
	}
	return m.scanOut, nil
}

func TestServiceScanAutoAndTempDirCleanup(t *testing.T) {
	exec := &scanMockExecutor{
		listOut:    scanner.CommandOutput{ExitCode: 0, Stdout: "fujitsu:ScanSnap iX1300:1234567\n"},
		optionsOut: scanner.CommandOutput{ExitCode: 0, Stdout: sampleScanimageOptions},
		scanOut:    scanner.CommandOutput{ExitCode: 7, Stderr: "scanimage: sane_start: Document feeder out of documents"},
		writePages: 2,
	}
	svc := scanner.NewService(exec, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	res, appErr := svc.Scan(context.Background(), &scanner.ScanRequest{})
	if appErr != nil {
		t.Fatalf("unexpected error: %v", appErr)
	}
	if res.Source != "Card Front" || len(res.Pages) != 2 {
		t.Fatalf("unexpected scan result: source=%q pages=%d", res.Source, len(res.Pages))
	}
	if _, err := os.Stat(exec.lastTempDir); !os.IsNotExist(err) {
		t.Errorf("expected temp dir %q to be removed, stat err=%v", exec.lastTempDir, err)
	}
}

func TestServiceScanEmptyAndBusyConflict(t *testing.T) {
	emptyExec := &scanMockExecutor{
		listOut:    scanner.CommandOutput{ExitCode: 0, Stdout: "fujitsu:ScanSnap iX1300:1234567\n"},
		optionsOut: scanner.CommandOutput{ExitCode: 0, Stdout: sampleScanimageOptions},
		scanOut:    scanner.CommandOutput{ExitCode: 0},
		writePages: 0,
	}
	emptySvc := scanner.NewService(emptyExec, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)
	if _, appErr := emptySvc.Scan(context.Background(), &scanner.ScanRequest{}); appErr == nil || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 for empty scan, got %v", appErr)
	}
	if _, err := os.Stat(emptyExec.lastTempDir); !os.IsNotExist(err) {
		t.Errorf("expected temp dir %q to be removed on error, stat err=%v", emptyExec.lastTempDir, err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	busyExec := &scanMockExecutor{
		listOut:    scanner.CommandOutput{ExitCode: 0, Stdout: "fujitsu:ScanSnap iX1300:1234567\n"},
		optionsOut: scanner.CommandOutput{ExitCode: 0, Stdout: sampleScanimageOptions},
		scanOut:    scanner.CommandOutput{ExitCode: 0},
		writePages: 1,
		started:    started,
		release:    release,
	}
	busySvc := scanner.NewService(busyExec, "", "fujitsu:", 5*time.Second, 30*time.Second, 500)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = busySvc.Scan(context.Background(), &scanner.ScanRequest{})
	}()

	<-started
	if _, appErr := busySvc.Scan(context.Background(), &scanner.ScanRequest{}); appErr == nil || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 for concurrent scan, got %v", appErr)
	}
	if st := busySvc.Status(context.Background()); !st.Busy {
		t.Fatalf("expected busy status during scan, got %+v", st)
	}

	close(release)
	<-done
}
