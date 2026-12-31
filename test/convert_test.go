package test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image/png"
	"io"
	"strconv"
	"strings"
	"testing"

	"scansnap-api/internal/convert"
)

func TestDecodePNMP4CommentAndPolarity(t *testing.T) {
	// 3x2 image:
	// row 0: black, white, black -> PBM 1010_0000 (0xA0) -> PDF 010_11111 (0x5F)
	// row 1: white, black, white -> PBM 0100_0000 (0x40) -> PDF 101_11111 (0xBF)
	raw := []byte("P4\n# ScanSnap lineart comment\n3 2\n\xA0\x40")
	page, err := convert.DecodePNM(raw)
	if err != nil {
		t.Fatalf("DecodePNM failed: %v", err)
	}
	if page.Kind != convert.KindMono1 || page.Width != 3 || page.Height != 2 {
		t.Fatalf("unexpected page: %+v", page)
	}
	if !bytes.Equal(page.Mono1, []byte{0x5F, 0xBF}) {
		t.Fatalf("Mono1 = %x; want 5fbf", page.Mono1)
	}

	pngBytes, err := page.ToPNG()
	if err != nil {
		t.Fatalf("ToPNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	wantY := [][]uint32{{0, 65535, 0}, {65535, 0, 65535}}
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			if r != wantY[y][x] {
				t.Errorf("pixel (%d,%d) = %d; want %d", x, y, r, wantY[y][x])
			}
		}
	}
}

func TestDecodePNMP5P6AndErrors(t *testing.T) {
	pgm := append([]byte("P5\n2 1\n255\n"), 0, 128)
	p5, err := convert.DecodePNM(pgm)
	if err != nil || p5.Kind != convert.KindGray8 || len(p5.Gray) != 2 {
		t.Fatalf("unexpected P5 result: %+v, err=%v", p5, err)
	}

	ppm := append([]byte("P6\n2 1\n255\n"), 255, 0, 0, 0, 0, 255)
	p6, err := convert.DecodePNM(ppm)
	if err != nil || p6.Kind != convert.KindRGB8 || len(p6.RGB) != 6 {
		t.Fatalf("unexpected P6 result: %+v, err=%v", p6, err)
	}
	jpg, err := p6.ToJPEG(85)
	if err != nil || !bytes.HasPrefix(jpg, []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("unexpected JPEG output: len=%d err=%v", len(jpg), err)
	}

	for _, bad := range [][]byte{
		[]byte("P4"),
		[]byte("P3\n1 1\n255\n0 0 0"),
		[]byte("P5\n2 2\n65535\n"),
		[]byte("P6\n2 2\n255\n\x01\x02"),
	} {
		if _, err := convert.DecodePNM(bad); err == nil {
			t.Errorf("expected error for malformed PNM %q", bad)
		}
	}
}

func TestBuildPDFMultipageAndXref(t *testing.T) {
	compressed, err := convert.ZlibCompress([]byte{0xFF, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := convert.BuildPDF([]convert.PDFImage{
		{
			Width:            2480,
			Height:           3508,
			DPI:              300,
			ColorSpace:       convert.ColorSpaceDeviceGray,
			BitsPerComponent: 1,
			Filter:           convert.FilterFlateDecode,
			Data:             compressed,
		},
		{
			Width:            2480,
			Height:           3508,
			DPI:              300,
			ColorSpace:       convert.ColorSpaceDeviceRGB,
			BitsPerComponent: 8,
			Filter:           convert.FilterDCTDecode,
			Data:             []byte{0xFF, 0xD8, 0xFF, 0xD9},
		},
	})
	if err != nil {
		t.Fatalf("BuildPDF failed: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) {
		t.Fatal("missing PDF header")
	}
	if !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("missing PDF EOF marker")
	}
	if !bytes.Contains(pdf, []byte("/Count 2")) {
		t.Error("missing /Count 2")
	}
	if !bytes.Contains(pdf, []byte("/MediaBox [0 0 595.200 841.920]")) {
		t.Error("missing expected A4 MediaBox")
	}

	needle := []byte("startxref\n")
	startXrefPos := bytes.LastIndex(pdf, needle)
	if startXrefPos < 0 {
		t.Fatal("missing startxref")
	}
	after := strings.TrimSpace(strings.TrimSuffix(string(pdf[startXrefPos+len(needle):]), "%%EOF\n"))
	xrefOffset, err := strconv.Atoi(after)
	if err != nil {
		t.Fatalf("invalid xref offset %q: %v", after, err)
	}
	if !bytes.HasPrefix(pdf[xrefOffset:], []byte("xref\n")) {
		t.Fatalf("offset %d does not point to xref table", xrefOffset)
	}

	lines := strings.Split(string(pdf[xrefOffset:startXrefPos]), "\n")
	if lines[1] != "0 9" || lines[2] != "0000000000 65535 f " {
		t.Fatalf("unexpected xref header: %q", lines[:3])
	}
	for id := 1; id <= 8; id++ {
		entry := lines[2+id]
		if len(entry) != 19 { // + '\n' = 20 bytes
			t.Errorf("xref entry %d length = %d; want 19", id, len(entry))
		}
		off, err := strconv.Atoi(entry[:10])
		if err != nil {
			t.Fatalf("invalid offset for object %d: %v", id, err)
		}
		wantPrefix := fmt.Sprintf("%d 0 obj\n", id)
		if !bytes.HasPrefix(pdf[off:], []byte(wantPrefix)) {
			t.Errorf("object %d offset %d does not start with %q", id, off, wantPrefix)
		}
	}
}

func samplePPM() []byte {
	return append([]byte("P6\n2 2\n255\n"),
		255, 0, 0, 0, 255, 0,
		0, 0, 255, 10, 20, 30,
	)
}

func TestEncodePagesFormats(t *testing.T) {
	// Multi-page PNG auto-wraps into ZIP.
	zipOut, err := convert.EncodePages([][]byte{samplePPM(), samplePPM()}, "png", 300, 85, false)
	if err != nil {
		t.Fatalf("EncodePages(png x2) failed: %v", err)
	}
	if zipOut.ContentType != "application/zip" || zipOut.Filename != "scan.zip" || zipOut.Inline {
		t.Fatalf("unexpected zip metadata: %+v", zipOut)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipOut.Bytes), int64(len(zipOut.Bytes)))
	if err != nil {
		t.Fatalf("zip.NewReader failed: %v", err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != "page_0001.png" || zr.File[1].Name != "page_0002.png" {
		t.Fatalf("unexpected zip entries: %d", len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	first, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.HasPrefix(first, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("first zip entry is not a PNG")
	}

	// Single-page JPEG.
	jpgOut, err := convert.EncodePages([][]byte{samplePPM()}, "jpeg", 300, 80, false)
	if err != nil || jpgOut.ContentType != "image/jpeg" || !bytes.HasPrefix(jpgOut.Bytes, []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("unexpected jpeg output: err=%v ct=%q", err, jpgOut.ContentType)
	}

	// Lossless PDF uses FlateDecode + DeviceRGB.
	pdfLossless, err := convert.EncodePages([][]byte{samplePPM()}, "pdf", 300, 80, true)
	if err != nil {
		t.Fatalf("EncodePages(pdf lossless) failed: %v", err)
	}
	if pdfLossless.ContentType != "application/pdf" {
		t.Fatalf("ContentType = %q; want application/pdf", pdfLossless.ContentType)
	}
	if !bytes.Contains(pdfLossless.Bytes, []byte("/Filter /FlateDecode")) ||
		!bytes.Contains(pdfLossless.Bytes, []byte("/ColorSpace /DeviceRGB")) {
		t.Error("expected FlateDecode DeviceRGB in lossless PDF")
	}

	// Default Color PDF uses DCTDecode.
	pdfDefault, err := convert.EncodePages([][]byte{samplePPM()}, "pdf", 300, 85, false)
	if err != nil {
		t.Fatalf("EncodePages(pdf default) failed: %v", err)
	}
	if !bytes.Contains(pdfDefault.Bytes, []byte("/Filter /DCTDecode")) {
		t.Error("expected DCTDecode in default color PDF")
	}
}
