// SPDX-License-Identifier: AGPL-3.0-only

package photo

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestPhotoIsASquareOf256(t *testing.T) {
	var in bytes.Buffer
	if err := png.Encode(&in, image.NewRGBA(image.Rect(0, 0, 900, 400))); err != nil {
		t.Fatal(err)
	}
	url, err := FromBytes(in.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("photo %dx%d, %v", cfg.Width, cfg.Height, err)
	}
}

func TestPhotoRefusesWhatIsNotAPicture(t *testing.T) {
	if _, err := FromBytes([]byte("not a picture")); err == nil {
		t.Fatal("text was taken as a photo")
	}
}
