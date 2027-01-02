package image

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestBrandingContentType(t *testing.T) {
	tests := []struct {
		name   string
		reader *bytes.Reader
		want   string
	}{
		{"png", encodePNG(t, 16, 16), "image/png"},
		{"ico", bytes.NewReader([]byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0}), "image/x-icon"},
		{"svg", bytes.NewReader([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)), ""},
		{"html", bytes.NewReader([]byte("<!DOCTYPE html><html></html>")), ""},
		{"empty", bytes.NewReader(nil), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.reader.Seek(1, 0)
			if got := BrandingContentType(tt.reader); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			if offset, _ := tt.reader.Seek(0, 1); offset != 0 {
				t.Fatal("reader not rewound")
			}
		})
	}
}

func encodePNG(t *testing.T, w, h int) *bytes.Reader {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func TestGetDimensions(t *testing.T) {
	tests := []struct {
		name string
		data *bytes.Reader
		w, h int
	}{
		{"png", encodePNG(t, 300, 200), 300, 200},
	}

	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, image.NewRGBA(image.Rect(0, 0, 640, 480)), nil); err != nil {
		t.Fatal(err)
	}
	tests = append(tests, struct {
		name string
		data *bytes.Reader
		w, h int
	}{"jpeg", bytes.NewReader(jbuf.Bytes()), 640, 480})

	var gbuf bytes.Buffer
	pimg := image.NewPaletted(image.Rect(0, 0, 12, 34), []color.Color{color.Black, color.White})
	if err := gif.Encode(&gbuf, pimg, nil); err != nil {
		t.Fatal(err)
	}
	tests = append(tests, struct {
		name string
		data *bytes.Reader
		w, h int
	}{"gif", bytes.NewReader(gbuf.Bytes()), 12, 34})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h, err := GetDimensions(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if w != tt.w || h != tt.h {
				t.Fatalf("got %dx%d, want %dx%d", w, h, tt.w, tt.h)
			}
		})
	}
}

func TestGetDimensionsInvalid(t *testing.T) {
	if _, _, err := GetDimensions(bytes.NewReader([]byte("not an image"))); err == nil {
		t.Fatal("expected error for invalid data")
	}
}

func TestCreateThumb(t *testing.T) {
	thumb, err := CreateThumb(DefThumbSize, encodePNG(t, 400, 300))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(thumb)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != DefThumbSize {
		t.Fatalf("thumb width = %d, want %d", cfg.Width, DefThumbSize)
	}
	if cfg.Height <= 0 || cfg.Height > DefThumbSize {
		t.Fatalf("thumb height = %d, want (0, %d]", cfg.Height, DefThumbSize)
	}
}

func TestCreateThumbRejectsHugeDimensions(t *testing.T) {
	// A GIF header declaring 65535x65535 (4.3 gigapixels) with no pixel data:
	// DecodeConfig reads only the header, so the guard must fire before any decode.
	huge := []byte{'G', 'I', 'F', '8', '9', 'a', 0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00, 0x00}
	_, err := CreateThumb(DefThumbSize, bytes.NewReader(huge))
	if err == nil {
		t.Fatal("expected error for image exceeding maxDecodePixels")
	}
	if !strings.Contains(err.Error(), "too-large") {
		t.Fatalf("expected the size guard to reject it, got: %v", err)
	}
}

func TestCreateThumbInvalid(t *testing.T) {
	if _, err := CreateThumb(DefThumbSize, bytes.NewReader([]byte("junk"))); err == nil {
		t.Fatal("expected error for invalid data")
	}
}

func TestCreateThumbSize(t *testing.T) {
	for _, tt := range []struct{ w, h, wantW, wantH int }{
		{400, 300, DefThumbSize, 113},
		{40, 30, DefThumbSize, 113},
		{1080, 2400, DefThumbSize, 333},
		{2, 20_000, 1, DefThumbSize * maxThumbAspect},
	} {
		thumb, err := CreateThumb(DefThumbSize, encodePNG(t, tt.w, tt.h))
		if err != nil {
			t.Fatal(err)
		}
		if w, h, err := GetDimensions(thumb); err != nil || w != tt.wantW || h != tt.wantH {
			t.Fatalf("%dx%d thumb = %dx%d, %v, want %dx%d", tt.w, tt.h, w, h, err, tt.wantW, tt.wantH)
		}
	}
}

func TestDecodeRejectsLongEdge(t *testing.T) {
	long := encodePNG(t, 1, maxDecodeEdge+1)
	if _, err := CreateThumb(DefThumbSize, long); err == nil {
		t.Fatal("CreateThumb accepted a too-long edge")
	}
	long.Seek(0, 0)
	if _, err := Downscale(AvatarMaxDim, long); err == nil {
		t.Fatal("Downscale accepted a too-long edge")
	}
}
