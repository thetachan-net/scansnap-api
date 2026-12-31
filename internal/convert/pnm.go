package convert

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
)

type PageKind int

const (
	KindMono1 PageKind = iota
	KindGray8
	KindRGB8
) // KindMono1 = 0, KindGray8 = 1, KindRGB8 = 2

type Page struct {
	Kind   PageKind
	Width  int
	Height int
	Mono1  []byte // 長さ ceil(Width/8) * Height
	Gray   []byte // 長さ Width * Height
	RGB    []byte // 長さ Width * Height * 3
}

func isPNMWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == 0x0B || b == 0x0C || b == '\r'
}

func readPNMUint(data []byte, pos *int) (int, error) {
	for *pos < len(data) {
		if isPNMWhitespace(data[*pos]) {
			*pos++
			continue
		}
		if data[*pos] == '#' {
			for *pos < len(data) && data[*pos] != '\n' && data[*pos] != '\r' {
				*pos++
			}
			continue
		}
		break
	}

	start := *pos
	for *pos < len(data) && data[*pos] >= '0' && data[*pos] <= '9' {
		*pos++
	}
	if *pos == start {
		if start >= len(data) {
			return 0, fmt.Errorf("unexpected EOF while reading PNM integer at offset %d", start)
		}
		return 0, fmt.Errorf("expected PNM integer at offset %d, got %q", start, data[start])
	}

	v, err := strconv.Atoi(string(data[start:*pos]))
	if err != nil {
		return 0, fmt.Errorf("invalid PNM integer %q at offset %d: %w", data[start:*pos], start, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("PNM integer must be positive, got %d at offset %d", v, start)
	}
	return v, nil
}

func DecodePNM(data []byte) (*Page, error) {
	if len(data) < 3 || !isPNMWhitespace(data[2]) {
		return nil, fmt.Errorf("invalid PNM header")
	}

	magic := string(data[:2])

	if magic != "P4" && magic != "P5" && magic != "P6" {
		return nil, fmt.Errorf("unsupported PNM format %q", magic)
	}

	pos := 2
	width, err := readPNMUint(data, &pos)
	if err != nil {
		return nil, fmt.Errorf("failed to read PNM width: %w", err)
	}
	height, err := readPNMUint(data, &pos)
	if err != nil {
		return nil, fmt.Errorf("failed to read PNM height: %w", err)
	}

	var maxval int
	if magic == "P5" || magic == "P6" {
		maxval, err = readPNMUint(data, &pos)
		if err != nil {
			return nil, fmt.Errorf("failed to read PNM maxval: %w", err)
		}
		if maxval != 255 {
			return nil, fmt.Errorf("unsupported PNM maxval %d (only 255 is supported)", maxval)
		}
	}

	if pos >= len(data) || !isPNMWhitespace(data[pos]) {
		return nil, fmt.Errorf("expected whitespace after PNM header")
	}
	pos++

	raster := data[pos:]
	switch magic {
	case "P4":
		stride := (width + 7) / 8
		if stride > math.MaxInt/height {
			return nil, fmt.Errorf("PBM P4 image size overflow")
		}
		expected := stride * height
		if len(raster) < expected {
			return nil, fmt.Errorf("truncated PBM P4 raster data: expected %d bytes, got %d", expected, len(raster))
		}
		rem := width % 8
		var padMask byte
		if rem != 0 {
			padMask = byte(0xFF >> rem)
		}
		mono := make([]byte, expected)
		for y := range height {
			rowStart := y * stride
			for x := range stride {
				// Invert PBM polarity (1=black, 0=white) to PDF DeviceGray (0=black, 1=white).
				inv := ^raster[rowStart+x]
				if padMask != 0 && x == stride-1 {
					// Set unused trailing bits in the row to white (1).
					inv |= padMask
				}
				mono[rowStart+x] = inv
			}
		}
		return &Page{
			Kind:   KindMono1,
			Width:  width,
			Height: height,
			Mono1:  mono,
		}, nil

	case "P5":
		if width > math.MaxInt/height {
			return nil, fmt.Errorf("PGM P5 image size overflow")
		}
		expected := width * height
		if len(raster) < expected {
			return nil, fmt.Errorf("truncated PGM P5 raster data: expected %d bytes, got %d", expected, len(raster))
		}
		gray := make([]byte, expected)
		copy(gray, raster[:expected])
		return &Page{
			Kind:   KindGray8,
			Width:  width,
			Height: height,
			Gray:   gray,
		}, nil

	case "P6":
		if width > math.MaxInt/height/3 {
			return nil, fmt.Errorf("PPM P6 image size overflow")
		}
		expected := width * height * 3
		if len(raster) < expected {
			return nil, fmt.Errorf("truncated PPM P6 raster data: expected %d bytes, got %d", expected, len(raster))
		}
		rgb := make([]byte, expected)
		copy(rgb, raster[:expected])
		return &Page{
			Kind:   KindRGB8,
			Width:  width,
			Height: height,
			RGB:    rgb,
		}, nil

	default:
		return nil, fmt.Errorf("unsupported PNM format %q", magic)
	}
}

func (p *Page) toImage() image.Image {
	rect := image.Rect(0, 0, p.Width, p.Height)
	switch p.Kind {
	case KindMono1:
		img := image.NewGray(rect)
		stride := (p.Width + 7) / 8
		for y := 0; y < p.Height; y++ {
			row := p.Mono1[y*stride : (y+1)*stride]
			for x := 0; x < p.Width; x++ {
				if (row[x/8]>>(7-(x%8)))&1 == 1 {
					img.SetGray(x, y, color.Gray{Y: 255})
				}
			}
		}
		return img

	case KindGray8:
		return &image.Gray{
			Pix:    p.Gray,
			Stride: p.Width,
			Rect:   rect,
		}

	case KindRGB8:
		img := image.NewRGBA(rect)
		for y := 0; y < p.Height; y++ {
			for x := 0; x < p.Width; x++ {
				i := (y*p.Width + x) * 3
				img.SetRGBA(x, y, color.RGBA{
					R: p.RGB[i],
					G: p.RGB[i+1],
					B: p.RGB[i+2],
					A: 255,
				})
			}
		}
		return img

	default:
		return nil
	}
}

func (p *Page) ToPNG() ([]byte, error) {
	img := p.toImage()
	if img == nil {
		return nil, fmt.Errorf("unsupported page kind: %d", p.Kind)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("failed to encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

func (p *Page) ToJPEG(quality int) ([]byte, error) {
	img := p.toImage()
	if img == nil {
		return nil, fmt.Errorf("unsupported page kind: %d", p.Kind)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("failed to encode JPEG: %w", err)
	}
	return buf.Bytes(), nil
}
