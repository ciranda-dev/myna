// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
)

// Media is a file on the disk of the device that created the post. Width, Height and Duration (seconds) stay
// empty when the file does not say them.
type Media struct {
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Type     string  `json:"type"`
	Size     int64   `json:"size"`
	Width    int     `json:"width,omitempty"`
	Height   int     `json:"height,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

var errMediaKind = errors.New("myna: Myna takes MP4, MOV and WebM videos and JPEG, PNG and WebP pictures")

// Info reads what a file is from its extension and its first bytes, which must agree.
func Info(path string) (Media, error) {
	f, err := os.Open(path)
	if err != nil {
		return Media{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Media{}, err
	}
	if !fi.Mode().IsRegular() {
		return Media{}, errors.New("myna: " + filepath.Base(path) + " is not a file")
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	m := Media{Path: path, Name: filepath.Base(path), Size: fi.Size()}
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case n >= 12 && string(head[4:8]) == "ftyp" && (ext == ".mp4" || ext == ".m4v"):
		m.Kind, m.Type = "video", "video/mp4"
	case n >= 12 && string(head[4:8]) == "ftyp" && ext == ".mov":
		m.Kind, m.Type = "video", "video/quicktime"
	case bytes.HasPrefix(head, []byte{0x1a, 0x45, 0xdf, 0xa3}) && ext == ".webm":
		m.Kind, m.Type = "video", "video/webm"
	case bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}) && (ext == ".jpg" || ext == ".jpeg"):
		m.Kind, m.Type = "image", "image/jpeg"
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")) && ext == ".png":
		m.Kind, m.Type = "image", "image/png"
	case n >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" && ext == ".webp":
		m.Kind, m.Type = "image", "image/webp"
	default:
		return Media{}, errMediaKind
	}
	switch m.Type {
	case "video/mp4", "video/quicktime":
		m.Width, m.Height, m.Duration = probeMP4(f, m.Size)
	case "image/jpeg", "image/png", "image/webp":
		if cfg, _, err := image.DecodeConfig(io.NewSectionReader(f, 0, m.Size)); err == nil {
			m.Width, m.Height = cfg.Width, cfg.Height
		}
	}
	return m, nil
}

type box struct {
	kind       string
	start, end int64
}

// boxes lists the ISO BMFF boxes between start and end, stopping at the first one that does not fit.
func boxes(r io.ReaderAt, start, end int64) []box {
	var out []box
	for off := start; off+8 <= end; {
		var h [16]byte
		if _, err := r.ReadAt(h[:8], off); err != nil {
			return out
		}
		size, head := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch size {
		case 0:
			size = end - off
		case 1:
			if _, err := r.ReadAt(h[8:16], off+8); err != nil {
				return out
			}
			size, head = int64(binary.BigEndian.Uint64(h[8:16])), 16
		}
		if size < head || size > end-off {
			return out
		}
		out = append(out, box{string(h[4:8]), off + head, off + size})
		off += size
	}
	return out
}

func child(r io.ReaderAt, parent box, kind string) (box, bool) {
	for _, b := range boxes(r, parent.start, parent.end) {
		if b.kind == kind {
			return b, true
		}
	}
	return box{}, false
}

// probeMP4 reads the duration from mvhd and the picture size from the first video track's tkhd, turned when
// its matrix rotates it a quarter turn.
func probeMP4(r io.ReaderAt, size int64) (width, height int, seconds float64) {
	moov, ok := child(r, box{start: 0, end: size}, "moov")
	if !ok {
		return 0, 0, 0
	}
	if mvhd, ok := child(r, moov, "mvhd"); ok {
		b := make([]byte, min(mvhd.end-mvhd.start, 32))
		if n, _ := r.ReadAt(b, mvhd.start); n == len(b) {
			var scale, dur uint64
			switch {
			case b[0] == 0 && n >= 20:
				scale, dur = uint64(binary.BigEndian.Uint32(b[12:16])), uint64(binary.BigEndian.Uint32(b[16:20]))
			case b[0] == 1 && n >= 32:
				scale, dur = uint64(binary.BigEndian.Uint32(b[20:24])), binary.BigEndian.Uint64(b[24:32])
			}
			if scale > 0 {
				seconds = float64(dur) / float64(scale)
			}
		}
	}
	for _, trak := range boxes(r, moov.start, moov.end) {
		if trak.kind != "trak" {
			continue
		}
		tkhd, ok := child(r, trak, "tkhd")
		if !ok {
			continue
		}
		b := make([]byte, min(tkhd.end-tkhd.start, 96))
		n, _ := r.ReadAt(b, tkhd.start)
		matrix := 40
		if n > 0 && b[0] == 1 {
			matrix = 52
		}
		if n < matrix+44 {
			continue
		}
		m := b[matrix : matrix+36]
		w := int(binary.BigEndian.Uint32(b[matrix+36:]) >> 16)
		h := int(binary.BigEndian.Uint32(b[matrix+40:]) >> 16)
		if w == 0 || h == 0 {
			continue
		}
		if binary.BigEndian.Uint32(m[0:4]) == 0 && binary.BigEndian.Uint32(m[16:20]) == 0 {
			w, h = h, w
		}
		return w, h, seconds
	}
	return 0, 0, seconds
}
