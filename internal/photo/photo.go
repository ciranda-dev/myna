// SPDX-License-Identifier: AGPL-3.0-only

package photo

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	photoSize     = 256
	maxPhotoBytes = 20 << 20
	MaxPixels     = 50_000_000
)

// FromFile crops the picture to a centered square of 256 px and returns it as a PNG data URL.
func FromFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPhotoBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxPhotoBytes {
		return "", errors.New("myna: the photo is over 20 MB")
	}
	return FromBytes(b)
}

func FromBytes(b []byte) (string, error) {
	bad := errors.New("myna: choose a PNG, JPEG or WebP picture")
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return "", bad
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > MaxPixels {
		return "", errors.New("myna: the photo is too large")
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return "", bad
	}
	r := src.Bounds()
	side := min(r.Dx(), r.Dy())
	crop := image.Rect(0, 0, side, side).Add(image.Pt(r.Min.X+(r.Dx()-side)/2, r.Min.Y+(r.Dy()-side)/2))
	dst := image.NewRGBA(image.Rect(0, 0, photoSize, photoSize))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
