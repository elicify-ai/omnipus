package tools

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func a1PNG(t *testing.T, w, h int) []byte {
	t.Helper()
	// Two palette entries keep the 16 Mi-pixel boundary fixtures compact.
	im := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.White, color.Black})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func a1JPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func a1WebP(t *testing.T) []byte {
	t.Helper()
	// A real 1×1 lossless WebP, also used in the provider reply fixture.
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func a1GIF(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("R0lGODdhAQABAIAAAP///wAAACwAAAAAAQABAAACAkQBADs=")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func a1ZeroAxisJPEG(t *testing.T, width bool) []byte {
	t.Helper()
	data := a1JPEG(t, 8, 7)
	// JPEG baseline frame header: FF C0, 2-byte length, precision, height, width.
	sof := bytes.Index(data, []byte{0xff, 0xc0})
	if sof < 0 || sof+9 > len(data) {
		t.Fatal("fixture has no baseline JPEG frame header")
	}
	axis := sof + 5
	if width {
		axis += 2
	}
	data[axis], data[axis+1] = 0, 0
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || (width && (cfg.Width != 0 || cfg.Height != 7)) || (!width && (cfg.Height != 0 || cfg.Width != 8)) {
		t.Fatalf("zero-axis fixture did not reach the dimensions check: %+v, %v", cfg, err)
	}
	return data
}

// FR-20, FR-22, T-25: formats are identified by their encoded contents.
func TestA1CheckPictureReturnsExactFormatAndDimensions(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		w, h int
	}{
		{"png", a1PNG(t, 8, 7), 8, 7}, {"jpeg", a1JPEG(t, 9, 5), 9, 5}, {"webp", a1WebP(t), 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPicture(tc.data, "png", "jpeg", "webp")
			want := pictureInfo{Format: tc.name, Width: tc.w, Height: tc.h}
			if err != nil || got != want {
				t.Fatalf("checkPicture=%+v,%v, want %+v", got, err, want)
			}
		})
	}
}

// FR-22, T-25: header, allowed type, dimensions, pixel cap, then full decode.
func TestA1CheckPictureRefusesAtTheFirstFailedValidation(t *testing.T) {
	complete := a1PNG(t, 9, 7)
	cut := complete[:len(complete)-1]
	over := a1PNG(t, 4097, 4096)
	over = over[:len(over)-1]
	for _, body := range [][]byte{cut, over} {
		if _, err := png.DecodeConfig(bytes.NewReader(body)); err != nil {
			t.Fatalf("truncated fixture must still have a valid header: %v", err)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err == nil {
			t.Fatal("truncated fixture is still fully decodable")
		}
	}
	zeroWidth, zeroHeight := a1ZeroAxisJPEG(t, true), a1ZeroAxisJPEG(t, false)
	for _, tc := range []struct {
		name    string
		data    []byte
		formats []string
		want    string
	}{
		{"empty", nil, []string{"png"}, "invalid image: image: unknown format"},
		{"pdf", []byte("%PDF-1.7\n"), []string{"png", "jpeg", "webp"}, "invalid image: image: unknown format"},
		{"text", []byte("not a picture"), []string{"png"}, "invalid image: image: unknown format"},
		{"jpeg mismatch", a1JPEG(t, 9, 7), []string{"png"}, "invalid image: format mismatch"},
		{"webp mismatch", a1WebP(t), []string{"png", "jpeg"}, "invalid image: format mismatch"},
		{"mismatch before zero", zeroWidth, []string{"png"}, "invalid image: format mismatch"},
		{"zero width", zeroWidth, []string{"jpeg"}, "invalid image: non-positive dimensions"},
		{"zero height", zeroHeight, []string{"jpeg"}, "invalid image: non-positive dimensions"},
		{"mismatch before cap", over, []string{"jpeg"}, "invalid image: format mismatch"},
		{"cap before full decode", over, []string{"png"}, "image exceeds pixel limit"},
		{"incomplete body", cut, []string{"png"}, "invalid image: unexpected EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := checkPicture(tc.data, tc.formats...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("checkPicture error = %v, want %q", err, tc.want)
			}
		})
	}
}

// FR-22, T-25, Created picture #6: without a GIF decoder, a real GIF
// must be refused at the header stage.
func TestA1CheckPictureRefusesGIFAsAnInvalidHeader(t *testing.T) {
	// Use an encoded fixture instead of registering the GIF decoder in this
	// package's test binary: registration changes which stage is observable.
	_, err := checkPicture(a1GIF(t), "png", "jpeg", "webp")
	if err == nil || err.Error() != "invalid image: image: unknown format" {
		t.Fatalf("GIF error=%v, want invalid image header", err)
	}
}
