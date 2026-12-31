package convert

import (
	"archive/zip"
	"bytes"
	"fmt"
)

type Output struct {
	Bytes       []byte
	ContentType string
	Filename    string
	Inline      bool
}

func EncodePages(rawPages [][]byte, format string, dpi, jpegQuality int, pdfLossless bool) (*Output, error) {
	if len(rawPages) == 0 {
		return nil, fmt.Errorf("no pages to encode")
	}

	switch format {
	case "pdf":
		return encodePDF(rawPages, dpi, jpegQuality, pdfLossless)
	case "png":
		if len(rawPages) == 1 {
			page, err := DecodePNM(rawPages[0])
			if err != nil {
				return nil, err
			}
			data, err := page.ToPNG()
			if err != nil {
				return nil, err
			}
			return &Output{
				Bytes:       data,
				ContentType: "image/png",
				Filename:    "scan.png",
				Inline:      true,
			}, nil
		}
		return encodeZIP(rawPages, "png", jpegQuality)
	case "jpeg":
		if len(rawPages) == 1 {
			page, err := DecodePNM(rawPages[0])
			if err != nil {
				return nil, err
			}
			data, err := page.ToJPEG(jpegQuality)
			if err != nil {
				return nil, err
			}
			return &Output{
				Bytes:       data,
				ContentType: "image/jpeg",
				Filename:    "scan.jpg",
				Inline:      true,
			}, nil
		}
		return encodeZIP(rawPages, "jpg", jpegQuality)
	case "zip":
		return encodeZIP(rawPages, "png", jpegQuality)
	default:
		return nil, fmt.Errorf("unsupported output format %q", format)
	}
}

func encodePDF(rawPages [][]byte, dpi, jpegQuality int, pdfLossless bool) (*Output, error) {
	images := make([]PDFImage, 0, len(rawPages))
	for i, raw := range rawPages {
		page, err := DecodePNM(raw)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", i+1, err)
		}

		var img PDFImage
		img.Width = page.Width
		img.Height = page.Height
		img.DPI = dpi

		switch page.Kind {
		case KindMono1:
			compressed, err := ZlibCompress(page.Mono1)
			if err != nil {
				return nil, fmt.Errorf("page %d: %w", i+1, err)
			}
			img.ColorSpace = ColorSpaceDeviceGray
			img.BitsPerComponent = 1
			img.Filter = FilterFlateDecode
			img.Data = compressed

		case KindGray8:
			img.ColorSpace = ColorSpaceDeviceGray
			img.BitsPerComponent = 8
			if pdfLossless {
				compressed, err := ZlibCompress(page.Gray)
				if err != nil {
					return nil, fmt.Errorf("page %d: %w", i+1, err)
				}
				img.Filter = FilterFlateDecode
				img.Data = compressed
			} else {
				jpg, err := page.ToJPEG(jpegQuality)
				if err != nil {
					return nil, fmt.Errorf("page %d: %w", i+1, err)
				}
				img.Filter = FilterDCTDecode
				img.Data = jpg
			}

		case KindRGB8:
			img.ColorSpace = ColorSpaceDeviceRGB
			img.BitsPerComponent = 8
			if pdfLossless {
				compressed, err := ZlibCompress(page.RGB)
				if err != nil {
					return nil, fmt.Errorf("page %d: %w", i+1, err)
				}
				img.Filter = FilterFlateDecode
				img.Data = compressed
			} else {
				jpg, err := page.ToJPEG(jpegQuality)
				if err != nil {
					return nil, fmt.Errorf("page %d: %w", i+1, err)
				}
				img.Filter = FilterDCTDecode
				img.Data = jpg
			}

		default:
			return nil, fmt.Errorf("page %d: unsupported page kind %d", i+1, page.Kind)
		}

		images = append(images, img)
	}

	pdfBytes, err := BuildPDF(images)
	if err != nil {
		return nil, err
	}
	return &Output{
		Bytes:       pdfBytes,
		ContentType: "application/pdf",
		Filename:    "scan.pdf",
		Inline:      true,
	}, nil
}

func encodeZIP(rawPages [][]byte, ext string, jpegQuality int) (*Output, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	for i, raw := range rawPages {
		page, err := DecodePNM(raw)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("page %d: %w", i+1, err)
		}

		var data []byte
		if ext == "jpg" {
			data, err = page.ToJPEG(jpegQuality)
		} else {
			data, err = page.ToPNG()
		}
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("page %d: %w", i+1, err)
		}

		name := fmt.Sprintf("page_%04d.%s", i+1, ext)
		// PNG and JPEG are already compressed, so store directly without re-deflating.
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:   name,
			Method: zip.Store,
		})
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("zip create %s: %w", name, err)
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("zip write %s: %w", name, err)
		}
	}

	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("zip finalize: %w", err)
	}

	return &Output{
		Bytes:       buf.Bytes(),
		ContentType: "application/zip",
		Filename:    "scan.zip",
		Inline:      false,
	}, nil
}
