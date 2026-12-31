package convert

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
)

const (
	ColorSpaceDeviceGray = "/DeviceGray"
	ColorSpaceDeviceRGB  = "/DeviceRGB"

	FilterDCTDecode   = "/DCTDecode"
	FilterFlateDecode = "/FlateDecode"
)

type PDFImage struct {
	Width            int
	Height           int
	DPI              int
	ColorSpace       string
	BitsPerComponent int
	Filter           string
	Data             []byte
}

func ZlibCompress(input []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(input); err != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("failed to zlib-compress data: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize zlib stream: %w", err)
	}
	return buf.Bytes(), nil
}

// BuildPDF builds a minimal PDF 1.4 document with one page per image.
// Each page's MediaBox is sized in PDF points (px * 72 / dpi) to preserve physical dimensions.
func BuildPDF(images []PDFImage) ([]byte, error) {
	if len(images) == 0 {
		return nil, fmt.Errorf("cannot build PDF with zero pages")
	}

	var buf bytes.Buffer
	// PDF 1.4 header + binary comment recommended by the PDF spec.
	buf.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")

	pageCount := len(images)
	totalObjects := 2 + pageCount*3
	// offsets[id] records the byte offset of object id (1-indexed).
	offsets := make([]int, totalObjects+1)

	// Object 1: Catalog
	offsets[1] = buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	// Object 2: Pages
	kids := make([]string, pageCount)
	for i := range pageCount {
		kids[i] = fmt.Sprintf("%d 0 R", 3+i*3)
	}
	offsets[2] = buf.Len()
	fmt.Fprintf(&buf, "2 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n",
		strings.Join(kids, " "), pageCount)

	for i, img := range images {
		if img.Width <= 0 || img.Height <= 0 || img.DPI <= 0 {
			return nil, fmt.Errorf("PDF image must have positive width, height, and DPI")
		}
		if img.ColorSpace == "" || img.Filter == "" || img.BitsPerComponent <= 0 {
			return nil, fmt.Errorf("PDF image is missing color space, filter, or bits per component")
		}

		pageID := 3 + i*3
		contentID := 4 + i*3
		imageID := 5 + i*3

		widthPt := float64(img.Width) * 72.0 / float64(img.DPI)
		heightPt := float64(img.Height) * 72.0 / float64(img.DPI)

		// Page object
		offsets[pageID] = buf.Len()
		fmt.Fprintf(&buf,
			"%d 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.3f %.3f] /Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			pageID, widthPt, heightPt, imageID, contentID)

		// Content stream drawing /Im0 to fill the page
		content := fmt.Sprintf("q\n%.3f 0 0 %.3f 0 0 cm\n/Im0 Do\nQ\n", widthPt, heightPt)
		offsets[contentID] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n",
			contentID, len(content), content)

		// Image XObject
		offsets[imageID] = buf.Len()
		fmt.Fprintf(&buf,
			"%d 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent %d /Filter %s /Length %d >>\nstream\n",
			imageID, img.Width, img.Height, img.ColorSpace, img.BitsPerComponent, img.Filter, len(img.Data))
		buf.Write(img.Data)
		buf.WriteString("\nendstream\nendobj\n")
	}

	// Cross-reference table (each entry must be exactly 20 bytes including newline).
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", totalObjects+1)
	buf.WriteString("0000000000 65535 f \n")
	for id := 1; id <= totalObjects; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}

	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		totalObjects+1, xrefOffset)

	return buf.Bytes(), nil
}
