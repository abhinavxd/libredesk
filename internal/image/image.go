// Package image provides utilities for processing image files, including
// retrieving image dimensions and creating thumbnails.
package image

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"io"

	"github.com/disintegration/imaging"
	"github.com/gabriel-vasile/mimetype"

	// Registers the WebP decoder with image.Decode, which imaging.Decode uses.
	_ "golang.org/x/image/webp"
)

const (
	// llmMaxDim caps an image's longest edge before it is sent to a vision model.
	llmMaxDim      = 1568
	llmJPEGQuality = 85
	// maxDecodePixels bounds width*height read from the header, blocking a small file that declares huge dimensions. 25 MP is ~100 MB of RGBA per agent worker.
	maxDecodePixels = 25_000_000
	// maxDecodeEdge is the largest edge a JPEG can have. The resize filter needs memory in proportion to the longest edge.
	maxDecodeEdge = 65_535
	// maxThumbAspect keeps long phone screenshots sharp at full thumbnail width.
	maxThumbAspect = 4
	// AvatarMaxDim caps an avatar's longest edge. The largest render is the 128px `lg` variant, at up to 4x DPI.
	AvatarMaxDim      = 512
	avatarJPEGQuality = 85
)

var (
	Exts         = []string{"gif", "png", "jpg", "jpeg", "webp"}
	DefThumbSize = 150
	ThumbPrefix  = "thumb_"
)

// IsImageByContent returns true when the file's magic bytes identify it as one
// of the raster formats this package can decode. Used as a fallback when the
// filename has no extension or an unreliable one (e.g. attachments arriving
// through email without proper file extensions).
func IsImageByContent(r io.ReadSeeker) bool {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false
	}
	defer r.Seek(0, io.SeekStart)
	mtype, err := mimetype.DetectReader(r)
	if err != nil {
		return false
	}
	switch mtype.String() {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// BrandingContentType returns the detected MIME type for supported images or an empty string and rewinds the reader.
func BrandingContentType(r io.ReadSeeker) string {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	defer r.Seek(0, io.SeekStart)
	mtype, err := mimetype.DetectReader(r)
	if err != nil {
		return ""
	}
	switch mtype.String() {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon":
		return mtype.String()
	}
	return ""
}

// GetDimensions returns the width and height of the image in the provided file without decoding the bitmap.
func GetDimensions(r io.Reader) (int, int, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

// CreateThumb generates a thumbnail of the given image file with the specified maximum dimension.
// The thumbnail is `thumbPxSize` wide, or maxThumbAspect times that high for a very tall image, keeping its aspect ratio.
func CreateThumb(thumbPxSize int, r io.ReadSeeker) (*bytes.Reader, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, err
	}
	if err := checkDecodeSize(cfg); err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := imaging.Decode(r, imaging.AutoOrientation(true))
	if err != nil {
		return nil, err
	}

	width, height := thumbPxSize, 0
	if size := img.Bounds(); size.Dy() > size.Dx()*maxThumbAspect {
		width, height = 0, thumbPxSize*maxThumbAspect
	}
	thumb := imaging.Resize(img, width, height, imaging.Lanczos)
	var out bytes.Buffer
	if err := imaging.Encode(&out, thumb, imaging.PNG); err != nil {
		return nil, err
	}

	return bytes.NewReader(out.Bytes()), nil
}

// EncodeForLLM decodes an image, downscales its longest edge to at most llmMaxDim, re-encodes it as
// JPEG, and returns the base64 payload plus media type for a vision model request.
func EncodeForLLM(content []byte) (data string, mediaType string, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return "", "", err
	}
	if err := checkDecodeSize(cfg); err != nil {
		return "", "", err
	}
	img, err := imaging.Decode(bytes.NewReader(content))
	if err != nil {
		return "", "", err
	}
	img = imaging.Fit(img, llmMaxDim, llmMaxDim, imaging.Lanczos)
	var out bytes.Buffer
	if err := imaging.Encode(&out, img, imaging.JPEG, imaging.JPEGQuality(llmJPEGQuality)); err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(out.Bytes()), "image/jpeg", nil
}

// Downscale fits the image within maxDim on both edges and re-encodes it in its source format.
func Downscale(maxDim int, r io.ReadSeeker) (*bytes.Reader, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return nil, err
	}
	if err := checkDecodeSize(cfg); err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	// Re-encoding drops EXIF, so bake in the rotation the browser would otherwise have honoured.
	img, err := imaging.Decode(r, imaging.AutoOrientation(true))
	if err != nil {
		return nil, err
	}

	img = imaging.Fit(img, maxDim, maxDim, imaging.Lanczos)

	var out bytes.Buffer
	switch format {
	case "jpeg":
		err = imaging.Encode(&out, img, imaging.JPEG, imaging.JPEGQuality(avatarJPEGQuality))
	case "gif":
		err = imaging.Encode(&out, img, imaging.GIF)
	default:
		err = imaging.Encode(&out, img, imaging.PNG)
	}
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(out.Bytes()), nil
}

func checkDecodeSize(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 || max(cfg.Width, cfg.Height) > maxDecodeEdge || cfg.Width > maxDecodePixels/cfg.Height {
		return fmt.Errorf("invalid or too-large image dimensions %dx%d", cfg.Width, cfg.Height)
	}
	return nil
}
