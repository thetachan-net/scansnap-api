package scanner

import (
	"encoding/json"
	"fmt"
	"math"
	"scansnap-api/internal/httperr"
	"slices"
	"strings"
)

type OptionalString struct {
	Set   bool
	Value *string
}

func (o *OptionalString) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" { // 明示的に null が指定された場合は Value を nil にする
		o.Value = nil
		return nil
	}

	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}

	o.Value = &s
	return nil
}

const (
	MaxPageWidthMM     = 219.428
	MaxPageHeightMM    = 3008.67
	DefaultResolution  = 300
	DefaultJPEGQuality = 85
)

type ScanRequest struct {
	Source       string         `json:"source"`
	Duplex       bool           `json:"duplex"`
	Mode         string         `json:"mode"`
	Resolution   *int           `json:"resolution"`
	Format       string         `json:"format"`
	PaperSize    OptionalString `json:"paper_size"`
	PageWidthMM  *float64       `json:"page_width_mm"`
	PageHeightMM *float64       `json:"page_height_mm"`
	LeftMM       *float64       `json:"left_mm"`
	TopMM        *float64       `json:"top_mm"`
	WidthMM      *float64       `json:"width_mm"`
	HeightMM     *float64       `json:"height_mm"`
	JPEGQuality  *int           `json:"jpeg_quality"`
	PDFLossless  bool           `json:"pdf_lossless"`
	Brightness   *int           `json:"brightness"`
	Contrast     *int           `json:"contrast"`
	Emphasis     *int           `json:"emphasis"`
	Threshold    *int           `json:"threshold"`
	Variance     *int           `json:"variance"`
	SwSkip       *int           `json:"swskip"`
	SwDespeck    *int           `json:"swdespeck"`
	RIF          *bool          `json:"rif"`
	SwDeskew     *bool          `json:"swdeskew"`
	SwCrop       *bool          `json:"swcrop"`
	ALD          *bool          `json:"ald"`
	BgColor      *string        `json:"bgcolor"`
	DropoutColor *string        `json:"dropoutcolor"`
	DfAction     *string        `json:"df_action"`
	Overscan     *string        `json:"overscan"`
	BufferMode   *string        `json:"buffermode"`
	Prepick      *string        `json:"prepick"`
	MaxPages     *int           `json:"max_pages"`
}

type EffectiveGeometry struct {
	PageWidthMM  *float64
	PageHeightMM *float64
	LeftMM       *float64
	TopMM        *float64
	WidthMM      *float64
	HeightMM     *float64
}

func (r *ScanRequest) ResolveStaticSource() (string, bool, *httperr.AppError) {
	src := strings.TrimSpace(r.Source)

	switch strings.ToLower(src) {
	case "", "auto":
		return "", true, nil
	case "adf":
		if r.Duplex {
			return "ADF Duplex", false, nil
		}

		return "ADF Front", false, nil
	case "card":
		if r.Duplex {
			return "Card Duplex", false, nil
		}

		return "Card Front", false, nil
	case "adf front":
		return singleSidedSource("ADF Front", r.Duplex)
	case "adf back":
		return singleSidedSource("ADF Back", r.Duplex)
	case "card front":
		return singleSidedSource("Card Front", r.Duplex)
	case "card back":
		return singleSidedSource("Card Back", r.Duplex)
	case "adf duplex":
		return "ADF Duplex", false, nil
	case "card duplex":
		return "Card Duplex", false, nil
	default:
		return "", false, httperr.BadRequest(
			fmt.Sprintf("invalid source %q: expected auto, ADF, Card, ADF Front, ADF Back, ADF Duplex, Card Front, Card Back, or Card Duplex", src),
		)
	}
}

func singleSidedSource(name string, duplex bool) (string, bool, *httperr.AppError) {
	if duplex {
		return "", false, httperr.BadRequest(
			fmt.Sprintf("duplex=true conflicts with single-sided source %q", name),
		)
	}
	return name, false, nil
}

func (r *ScanRequest) EffectiveMode() string {
	if mode := strings.TrimSpace(r.Mode); mode != "" {
		return mode
	}
	return "Color"
}

func (r *ScanRequest) EffectiveFormat() string {
	if format := strings.TrimSpace(r.Format); format != "" {
		return strings.ToLower(format)
	}

	return "pdf"
}

func (r *ScanRequest) EffectiveResolution() int {
	if r.Resolution != nil {
		return *r.Resolution
	}

	return DefaultResolution
}

func (r *ScanRequest) EffectiveJPEGQuality() int {
	if r.JPEGQuality != nil {
		return *r.JPEGQuality
	}

	return DefaultJPEGQuality
}

func validateIntRange(name string, v *int, min, max int) *httperr.AppError {
	if v == nil {
		return nil
	}
	if *v < min || *v > max {
		return httperr.BadRequest(
			fmt.Sprintf("%s must be between %d and %d, got %d", name, min, max, *v),
		)
	}
	return nil
}

func validateEnum(name string, v *string, allowed ...string) *httperr.AppError {
	if v == nil {
		return nil
	}
	if !slices.Contains(allowed, *v) {
		return httperr.BadRequest(
			fmt.Sprintf("invalid %s %q: expected one of %s", name, *v, strings.Join(allowed, ", ")),
		)
	}
	return nil
}

func validateFloatRange(name string, v *float64, min float64, inclusiveMin bool, max float64) *httperr.AppError {
	if v == nil {
		return nil
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) {
		return httperr.BadRequest(fmt.Sprintf("%s must be a finite number", name))
	}
	minInvalid := *v < min
	op := ">="
	if !inclusiveMin {
		minInvalid = *v <= min
		op = ">"
	}
	if minInvalid || *v > max {
		return httperr.BadRequest(
			fmt.Sprintf("%s must be %s %g and <= %g, got %g", name, op, min, max, *v),
		)
	}
	return nil
}

func (r *ScanRequest) Validate(maxPagesLimit int) (EffectiveGeometry, *httperr.AppError) {
	if _, _, err := r.ResolveStaticSource(); err != nil {
		return EffectiveGeometry{}, err
	}

	mode := r.EffectiveMode()
	if err := validateEnum("mode", &mode, "Lineart", "Halftone", "Gray", "Color"); err != nil {
		return EffectiveGeometry{}, err
	}

	format := r.EffectiveFormat()
	if err := validateEnum("format", &format, "pdf", "png", "jpeg", "zip"); err != nil {
		return EffectiveGeometry{}, err
	}

	if err := validateIntRange("resolution", r.Resolution, 50, 600); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("jpeg_quality", r.JPEGQuality, 1, 100); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("brightness", r.Brightness, -127, 127); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("contrast", r.Contrast, -127, 127); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("emphasis", r.Emphasis, -128, 127); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("threshold", r.Threshold, 0, 255); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("variance", r.Variance, 0, 255); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("swskip", r.SwSkip, 0, 100); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("swdespeck", r.SwDespeck, 0, 9); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateIntRange("max_pages", r.MaxPages, 1, maxPagesLimit); err != nil {
		return EffectiveGeometry{}, err
	}

	if err := validateEnum("bgcolor", r.BgColor, "Default", "White", "Black"); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateEnum("dropoutcolor", r.DropoutColor, "Default", "Red", "Green", "Blue"); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateEnum("df_action", r.DfAction, "Default", "Continue", "Stop"); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateEnum("overscan", r.Overscan, "Default", "Off", "On"); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateEnum("buffermode", r.BufferMode, "Default", "Off", "On"); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateEnum("prepick", r.Prepick, "Default", "Off", "On"); err != nil {
		return EffectiveGeometry{}, err
	}

	return r.resolveGeometry()
}

func (r *ScanRequest) resolveGeometry() (EffectiveGeometry, *httperr.AppError) {
	hasCustomPage := r.PageWidthMM != nil || r.PageHeightMM != nil

	preset := ""
	switch {
	case r.PaperSize.Set && r.PaperSize.Value != nil:
		if hasCustomPage {
			return EffectiveGeometry{}, httperr.BadRequest(
				"paper_size cannot be combined with page_width_mm or page_height_mm",
			)
		}
		preset = strings.TrimSpace(*r.PaperSize.Value)
	case r.PaperSize.Set && r.PaperSize.Value == nil:
		preset = ""
	case !hasCustomPage:
		preset = "A4"
	}

	var pageW, pageH *float64
	switch preset {
	case "":
		pageW, pageH = r.PageWidthMM, r.PageHeightMM
	case "A4":
		pageW, pageH = floatPtr(210.0), floatPtr(297.0)
	case "A5":
		pageW, pageH = floatPtr(148.0), floatPtr(210.0)
	case "B5": // JIS B5
		pageW, pageH = floatPtr(182.0), floatPtr(257.0)
	case "Letter":
		pageW, pageH = floatPtr(215.872), floatPtr(279.364)
	default:
		return EffectiveGeometry{}, httperr.BadRequest(
			fmt.Sprintf("invalid paper_size %q: expected A4, A5, B5, Letter, or null", preset),
		)
	}

	if err := validateFloatRange("page_width_mm", pageW, 0, false, MaxPageWidthMM); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateFloatRange("page_height_mm", pageH, 0, false, MaxPageHeightMM); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateFloatRange("left_mm", r.LeftMM, 0, true, MaxPageWidthMM); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateFloatRange("top_mm", r.TopMM, 0, true, MaxPageHeightMM); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateFloatRange("width_mm", r.WidthMM, 0, false, MaxPageWidthMM); err != nil {
		return EffectiveGeometry{}, err
	}
	if err := validateFloatRange("height_mm", r.HeightMM, 0, false, MaxPageHeightMM); err != nil {
		return EffectiveGeometry{}, err
	}

	left := derefFloat(r.LeftMM, 0)
	top := derefFloat(r.TopMM, 0)
	widthLimit := derefFloat(pageW, MaxPageWidthMM)
	heightLimit := derefFloat(pageH, MaxPageHeightMM)

	const eps = 0.01
	if r.WidthMM != nil {
		if left+*r.WidthMM > widthLimit+eps {
			return EffectiveGeometry{}, httperr.BadRequest(
				fmt.Sprintf("left_mm (%g) + width_mm (%g) exceeds page width (%g mm)", left, *r.WidthMM, widthLimit),
			)
		}
	} else if r.LeftMM != nil && left >= widthLimit {
		return EffectiveGeometry{}, httperr.BadRequest(
			fmt.Sprintf("left_mm (%g) must be smaller than page width (%g mm)", left, widthLimit),
		)
	}

	if r.HeightMM != nil {
		if top+*r.HeightMM > heightLimit+eps {
			return EffectiveGeometry{}, httperr.BadRequest(
				fmt.Sprintf("top_mm (%g) + height_mm (%g) exceeds page height (%g mm)", top, *r.HeightMM, heightLimit),
			)
		}
	} else if r.TopMM != nil && top >= heightLimit {
		return EffectiveGeometry{}, httperr.BadRequest(
			fmt.Sprintf("top_mm (%g) must be smaller than page height (%g mm)", top, heightLimit),
		)
	}

	// Fill -l/-t/-x/-y explicitly when a page size is set so sane-fujitsu
	// scans the full requested page instead of defaulting to US Letter.
	effL, effW := r.LeftMM, r.WidthMM
	if pageW != nil && r.WidthMM == nil {
		if r.LeftMM == nil {
			effL = floatPtr(0)
			effW = floatPtr(*pageW)
		} else {
			effW = floatPtr(*pageW - *r.LeftMM)
		}
	}
	effT, effH := r.TopMM, r.HeightMM
	if pageH != nil && r.HeightMM == nil {
		if r.TopMM == nil {
			effT = floatPtr(0)
			effH = floatPtr(*pageH)
		} else {
			effH = floatPtr(*pageH - *r.TopMM)
		}
	}

	return EffectiveGeometry{
		PageWidthMM:  pageW,
		PageHeightMM: pageH,
		LeftMM:       effL,
		TopMM:        effT,
		WidthMM:      effW,
		HeightMM:     effH,
	}, nil
}

func floatPtr(v float64) *float64 { return &v }

func derefFloat(p *float64, fallback float64) float64 {
	if p == nil {
		return fallback
	}
	return *p
}
