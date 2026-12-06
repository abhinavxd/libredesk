package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{R: 37, G: 99, B: 235, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestRun(t *testing.T) {
	brand, out := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(out, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(brand, "icon.png"), 600, 600)
	writePNG(t, filepath.Join(brand, "logo.png"), 300, 60)
	if err := run(brand, out); err != nil {
		t.Fatal(err)
	}

	for name, size := range map[string]int{"pwa-icon-192.png": 192, "pwa-icon-512.png": 512} {
		f, err := os.Open(filepath.Join(out, "images", name))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(f)
		f.Close()
		if err != nil || cfg.Width != size || cfg.Height != size {
			t.Fatalf("%s: %dx%d, %v", name, cfg.Width, cfg.Height, err)
		}
	}

	logo, _ := os.ReadFile(filepath.Join(out, "images", "logo.png"))
	src, _ := os.ReadFile(filepath.Join(brand, "logo.png"))
	if !bytes.Equal(logo, src) {
		t.Fatal("logo.png was not copied as it is")
	}

	ico, err := os.ReadFile(filepath.Join(out, "favicon.ico"))
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint16(ico[0:]) != 0 || le.Uint16(ico[2:]) != 1 || le.Uint16(ico[4:]) != 3 {
		t.Fatalf("ico header % x", ico[:6])
	}
	for i, size := range []int{16, 32, 48} {
		entry := ico[6+16*i:]
		length, offset := le.Uint32(entry[8:]), le.Uint32(entry[12:])
		if int(entry[0]) != size || int(entry[1]) != size {
			t.Fatalf("entry %d is %dx%d", i, entry[0], entry[1])
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(ico[offset : offset+length]))
		if err != nil || cfg.Width != size {
			t.Fatalf("entry %d: %v %d", i, err, cfg.Width)
		}
	}
}

func TestRunRejectsSmallOrNonSquareIcon(t *testing.T) {
	for _, size := range [][2]int{{256, 256}, {600, 500}} {
		brand := t.TempDir()
		writePNG(t, filepath.Join(brand, "icon.png"), size[0], size[1])
		err := run(brand, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "square and at least 512x512") {
			t.Fatalf("%v: %v", size, err)
		}
	}
}

// brand/icon.png and brand/logo.png are the sources of the committed icons; they must stay valid.
func TestCommittedSources(t *testing.T) {
	if _, err := loadIcon("../../brand/icon.png"); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("../../brand/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := png.DecodeConfig(f); err != nil {
		t.Fatal(err)
	}
}
