// brand-icons builds the app's icons from the images in brand/:
//
//	brand/icon.png -> frontend/public/favicon.ico (16, 32, 48 px)
//	               -> frontend/public/images/pwa-icon-192.png, pwa-icon-512.png
//	brand/logo.png -> frontend/public/images/logo.png (the logo in the emails)
//
// Run it from the repository root with `make brand-icons`, then rebuild the frontend.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/disintegration/imaging"
)

const minIconSize = 512

func main() {
	brandDir := flag.String("brand", "brand", "folder with icon.png and logo.png")
	outDir := flag.String("out", "frontend/public", "frontend public folder")
	flag.Parse()
	if err := run(*brandDir, *outDir); err != nil {
		log.Fatal(err)
	}
}

func run(brandDir, outDir string) error {
	icon, err := loadIcon(filepath.Join(brandDir, "icon.png"))
	if err != nil {
		return err
	}
	ico, err := buildICO(icon, 16, 32, 48)
	if err != nil {
		return err
	}
	if err := write(filepath.Join(outDir, "favicon.ico"), ico); err != nil {
		return err
	}
	for _, size := range []int{192, 512} {
		b, err := encodePNG(imaging.Resize(icon, size, size, imaging.Lanczos))
		if err != nil {
			return err
		}
		if err := write(filepath.Join(outDir, "images", fmt.Sprintf("pwa-icon-%d.png", size)), b); err != nil {
			return err
		}
	}
	return copyLogo(filepath.Join(brandDir, "logo.png"), filepath.Join(outDir, "images", "logo.png"))
}

// loadIcon reads a square PNG of at least 512 px.
func loadIcon(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w != h || w < minIconSize {
		return nil, fmt.Errorf("%s is %dx%d: it must be square and at least %dx%d", path, w, h, minIconSize, minIconSize)
	}
	return img, nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildICO writes an .ico whose images are PNGs, which every current browser reads.
func buildICO(img image.Image, sizes ...int) ([]byte, error) {
	images := make([][]byte, len(sizes))
	for i, size := range sizes {
		b, err := encodePNG(imaging.Resize(img, size, size, imaging.Lanczos))
		if err != nil {
			return nil, err
		}
		images[i] = b
	}

	var buf bytes.Buffer
	le := binary.LittleEndian
	// ICONDIR: reserved, type 1 (icon), count.
	_ = binary.Write(&buf, le, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		// ICONDIRENTRY: width, height (0 means 256), colours, reserved, planes, bit count, size, offset.
		_ = binary.Write(&buf, le, [4]uint8{uint8(size % 256), uint8(size % 256), 0, 0})
		_ = binary.Write(&buf, le, [2]uint16{1, 32})
		_ = binary.Write(&buf, le, [2]uint32{uint32(len(images[i])), uint32(offset)})
		offset += len(images[i])
	}
	for _, b := range images {
		buf.Write(b)
	}
	return buf.Bytes(), nil
}

// copyLogo checks that the logo is a PNG and copies it as it is.
func copyLogo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if _, err := png.DecodeConfig(in); err != nil {
		return fmt.Errorf("%s: %w", src, err)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return write(dst, b)
}

func write(path string, b []byte) error {
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return nil
}
