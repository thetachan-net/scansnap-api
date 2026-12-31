package scanner

import (
	"fmt"
	"math"
	"scansnap-api/internal/httperr"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type OptionInfo struct {
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Current     any    `json:"current"`
	Inactive    bool   `json:"inactive"`
	Hardware    bool   `json:"hardware"`
	Description string `json:"description,omitempty"`
}

type ParsedOptions struct {
	Options []OptionInfo
	Sensors map[string]any
}

func ParseDeviceList(stdout, prefix string) (string, bool) {
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "Created directory:") {
			continue
		}
		backend, rest, ok := strings.Cut(line, ":")
		if !ok || backend == "" || rest == "" {
			continue
		}
		firstRune, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(firstRune) {
			continue
		}
		if !isValidBackendName(backend) {
			continue
		}
		if prefix != "" && !strings.HasPrefix(line, prefix) {
			continue
		}
		return line, true
	}
	return "", false
}

func isValidBackendName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func ParseScanimageOptions(stdout string) ParsedOptions {
	options := make([]OptionInfo, 0)
	sensors := make(map[string]any)
	currentGroup := ""

	for _, rawLine := range strings.Split(stdout, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "Created directory:") ||
			strings.HasPrefix(trimmed, "All options specific to device") {
			continue
		}

		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))

		// Section header (e.g., "  Standard:", "  Sensors:")
		if !strings.HasPrefix(trimmed, "-") && strings.HasSuffix(trimmed, ":") && indent <= 4 {
			currentGroup = strings.TrimSpace(strings.TrimSuffix(trimmed, ":"))
			continue
		}

		// Option line (e.g., "    --source ... [ADF Front]" or "    -l 0..219mm [0]")
		if strings.HasPrefix(trimmed, "-") && indent >= 2 {
			opt, ok := parseOptionLine(trimmed, currentGroup)
			if !ok {
				continue
			}
			if (opt.Hardware || currentGroup == "Sensors") && opt.Current != nil {
				sensors[opt.Name] = opt.Current
			}
			options = append(options, opt)
			continue
		}

		// Description line following an option
		if len(options) > 0 && indent >= 6 {
			last := &options[len(options)-1]
			if last.Description == "" {
				last.Description = trimmed
			} else {
				last.Description += " " + trimmed
			}
		}
	}

	return ParsedOptions{
		Options: options,
		Sensors: sensors,
	}
}

func parseOptionLine(line, group string) (OptionInfo, bool) {
	rest := strings.TrimSpace(line)
	inactive := false
	hardware := group == "Sensors"

	// Strip trailing tags like [hardware], [software], [read-only], [inactive].
	for {
		switch {
		case strings.HasSuffix(rest, "[hardware]"):
			hardware = true
			rest = strings.TrimSpace(strings.TrimSuffix(rest, "[hardware]"))
		case strings.HasSuffix(rest, "[software]"):
			rest = strings.TrimSpace(strings.TrimSuffix(rest, "[software]"))
		case strings.HasSuffix(rest, "[read-only]"):
			rest = strings.TrimSpace(strings.TrimSuffix(rest, "[read-only]"))
		case strings.HasSuffix(rest, "[inactive]"):
			inactive = true
			rest = strings.TrimSpace(strings.TrimSuffix(rest, "[inactive]"))
		default:
			goto tagsDone
		}
	}
tagsDone:

	// Split at the last " [" so `--swdeskew[=(yes|no)] [no]` keeps its domain intact.
	specPart := rest
	var current any
	if strings.HasSuffix(rest, "]") {
		if idx := strings.LastIndex(rest, " ["); idx >= 0 {
			valRaw := rest[idx+2 : len(rest)-1]
			if valRaw != "" {
				current = parseValue(valRaw)
			}
			specPart = strings.TrimSpace(rest[:idx])
		}
	}

	nameEnd := strings.IndexFunc(specPart, func(r rune) bool {
		return unicode.IsSpace(r) || r == '['
	})
	if nameEnd < 0 {
		nameEnd = len(specPart)
	}
	name := strings.TrimLeft(specPart[:nameEnd], "-")
	if name == "" {
		return OptionInfo{}, false
	}
	domain := strings.TrimSpace(specPart[nameEnd:])

	return OptionInfo{
		Name:     name,
		Group:    group,
		Domain:   domain,
		Current:  current,
		Inactive: inactive,
		Hardware: hardware,
	}, true
}

func parseValue(raw string) any {
	trimmed := strings.TrimSpace(raw)
	switch trimmed {
	case "yes", "true":
		return true
	case "no", "false":
		return false
	}
	if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f
	}
	return trimmed
}

func SummarizeStderr(stderr string) string {
	var parts []string
	for _, rawLine := range strings.Split(stderr, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "Created directory:") {
			continue
		}
		parts = append(parts, line)
	}
	return truncateRunes(strings.Join(parts, " | "), 500)
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

func sensorBool(sensors map[string]any, key string) bool {
	val, ok := sensors[key].(bool)

	return ok && val
}

func ResolveAutoSource(sensors map[string]any, duplex bool) (string, *httperr.AppError) {
	if sensorBool(sensors, "cover-open") {
		return "", httperr.Conflict("scanner cover is open")
	}

	if sensorBool(sensors, "card-loaded") {
		if duplex {
			return "Card Duplex", nil
		} else {
			return "Card Front", nil
		}
	}

	if sensorBool(sensors, "page-loaded") {
		if duplex {
			return "ADF Duplex", nil
		} else {
			return "ADF Front", nil
		}
	}

	return "", httperr.Conflict("no document loaded in scanner")
}

func formatMM(v float64) string {
	s := fmt.Sprintf("%.3f", v)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

func BuildScanArgs(device, source string, req *ScanRequest, geom EffectiveGeometry, batchPattern string) []string {
	args := []string{
		"--device-name", device,
		"--source", source,
		"--mode", req.EffectiveMode(),
		"--resolution", strconv.Itoa(req.EffectiveResolution()),
	}

	if geom.PageWidthMM != nil {
		args = append(args, "--page-width", formatMM(*geom.PageWidthMM))
	}
	if geom.PageHeightMM != nil {
		args = append(args, "--page-height", formatMM(*geom.PageHeightMM))
	}
	if geom.LeftMM != nil {
		args = append(args, "-l", formatMM(*geom.LeftMM))
	}
	if geom.TopMM != nil {
		args = append(args, "-t", formatMM(*geom.TopMM))
	}
	if geom.WidthMM != nil {
		args = append(args, "-x", formatMM(*geom.WidthMM))
	}
	if geom.HeightMM != nil {
		args = append(args, "-y", formatMM(*geom.HeightMM))
	}

	if req.Brightness != nil {
		args = append(args, "--brightness", strconv.Itoa(*req.Brightness))
	}
	if req.Contrast != nil {
		args = append(args, "--contrast", strconv.Itoa(*req.Contrast))
	}
	if req.Threshold != nil {
		args = append(args, "--threshold", strconv.Itoa(*req.Threshold))
	}
	// GNU getopt_long requires `=` for optional-argument flags (including bool options) in scanimage.
	if req.RIF != nil {
		if *req.RIF {
			args = append(args, "--rif=yes")
		} else {
			args = append(args, "--rif=no")
		}
	}
	if req.Emphasis != nil {
		args = append(args, "--emphasis", strconv.Itoa(*req.Emphasis))
	}
	if req.Variance != nil {
		args = append(args, "--variance", strconv.Itoa(*req.Variance))
	}
	if req.SwDeskew != nil {
		if *req.SwDeskew {
			args = append(args, "--swdeskew=yes")
		} else {
			args = append(args, "--swdeskew=no")
		}
	}
	if req.SwCrop != nil {
		if *req.SwCrop {
			args = append(args, "--swcrop=yes")
		} else {
			args = append(args, "--swcrop=no")
		}
	}
	if req.SwSkip != nil {
		args = append(args, "--swskip", strconv.Itoa(*req.SwSkip))
	}
	if req.SwDespeck != nil {
		args = append(args, "--swdespeck", strconv.Itoa(*req.SwDespeck))
	}
	if req.BgColor != nil {
		args = append(args, "--bgcolor", *req.BgColor)
	}
	if req.DropoutColor != nil {
		args = append(args, "--dropoutcolor", *req.DropoutColor)
	}
	if req.DfAction != nil {
		args = append(args, "--df-action", *req.DfAction)
	}
	if req.Overscan != nil {
		args = append(args, "--overscan", *req.Overscan)
	}
	if req.BufferMode != nil {
		args = append(args, "--buffermode", *req.BufferMode)
	}
	if req.Prepick != nil {
		args = append(args, "--prepick", *req.Prepick)
	}
	if req.ALD != nil {
		if *req.ALD {
			args = append(args, "--ald=yes")
		} else {
			args = append(args, "--ald=no")
		}
	}

	// GNU getopt_long requires `=` for optional-argument flags in scanimage.
	if req.MaxPages != nil {
		args = append(args, fmt.Sprintf("--batch-count=%d", *req.MaxPages))
	}
	args = append(args, "--format=pnm")
	args = append(args, fmt.Sprintf("--batch=%s", batchPattern))

	return args
}

func ClassifyScanFailure(stderr string, pagesFound int) *httperr.AppError {
	lower := strings.ToLower(stderr)
	summary := SummarizeStderr(stderr)

	switch {
	case strings.Contains(lower, "cover open"):
		return httperr.Conflict(fmt.Sprintf("scanner cover is open: %s", summary))
	case strings.Contains(lower, "jammed"):
		return httperr.Conflict(fmt.Sprintf("document feeder jammed: %s", summary))
	case strings.Contains(lower, "double feed") ||
		strings.Contains(lower, "double-feed") ||
		strings.Contains(lower, "multifeed"):
		return httperr.Conflict(fmt.Sprintf("double feed detected: %s", summary))
	case strings.Contains(lower, "device busy") || strings.Contains(lower, "resource busy"):
		return httperr.Conflict(fmt.Sprintf("scanner device is busy: %s", summary))
	case strings.Contains(lower, "no such device") ||
		(strings.Contains(lower, "open of device") && strings.Contains(lower, "invalid argument")):
		return httperr.NotFound(fmt.Sprintf("scanner device not found: %s", summary))
	case strings.Contains(lower, "out of documents"):
		if pagesFound > 0 &&
			!strings.Contains(lower, "error during device i/o") &&
			!strings.Contains(lower, "open of device") {
			return nil
		}
		return httperr.Conflict("document feeder out of documents (no paper loaded)")
	default:
		if summary == "" {
			summary = "unknown error"
		}
		return httperr.Internal(fmt.Sprintf("scanimage failed: %s", summary))
	}
}
