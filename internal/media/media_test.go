// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func mp4Box(kind string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, kind...), body...)
}

func u32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// tinyMP4 builds the boxes a player reads first: an audio track with no picture, then the video track, and the
// moov box after the media data, as cameras write it.
func tinyMP4(w, h uint32, rotated, v1, largeMdat bool) []byte {
	matrix := u32(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)
	if rotated {
		matrix = u32(0, 0x10000, 0, 0xffff0000, 0, 0, 0, 0, 0x40000000)
	}
	tkhd := func(w, h uint32) []byte {
		if v1 {
			return mp4Box("tkhd", u32(1<<24), u64(0), u64(0), u32(1, 0), u64(5000), make([]byte, 16), matrix, u32(w<<16, h<<16))
		}
		return mp4Box("tkhd", u32(0, 0, 0, 1, 0, 5000), make([]byte, 16), matrix, u32(w<<16, h<<16))
	}
	mvhd := mp4Box("mvhd", u32(0, 0, 0, 1000, 2500), make([]byte, 80))
	if v1 {
		mvhd = mp4Box("mvhd", u32(1<<24), u64(0), u64(0), u32(600), u64(1800), make([]byte, 80))
	}
	moov := mp4Box("moov", mvhd, mp4Box("trak", tkhd(0, 0)), mp4Box("trak", tkhd(w, h)))
	mdat := mp4Box("mdat", make([]byte, 100))
	if largeMdat {
		mdat = append(append(u32(1), "mdat"...), u64(16+100)...)
		mdat = append(mdat, make([]byte, 100)...)
	}
	return bytes.Join([][]byte{mp4Box("ftyp", []byte("isom\x00\x00\x02\x00isom")), mdat, moov}, nil)
}

func writeTemp(t *testing.T, name string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMediaInfoReadsMP4(t *testing.T) {
	for _, tc := range []struct {
		name               string
		rotated, v1, large bool
		width, height      int
		seconds            float64
	}{
		{"landscape", false, false, false, 1920, 1080, 2.5},
		{"phone video turned", true, false, false, 1080, 1920, 2.5},
		{"64-bit boxes", false, true, true, 1280, 720, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h := uint32(1920), uint32(1080)
			if tc.v1 {
				w, h = 1280, 720
			}
			path := writeTemp(t, "clip.mp4", tinyMP4(w, h, tc.rotated, tc.v1, tc.large))
			m, err := Info(path)
			if err != nil {
				t.Fatal(err)
			}
			if m.Kind != "video" || m.Type != "video/mp4" || m.Width != tc.width || m.Height != tc.height || math.Abs(m.Duration-tc.seconds) > 1e-9 {
				t.Fatalf("got %+v", m)
			}
		})
	}
}

func TestMediaInfoLeavesUnknownsEmpty(t *testing.T) {
	cut := tinyMP4(1920, 1080, false, false, false)
	m, err := Info(writeTemp(t, "cut.mov", cut[:60]))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != "video" || m.Type != "video/quicktime" || m.Width != 0 || m.Height != 0 || m.Duration != 0 {
		t.Fatalf("a cut file gave %+v", m)
	}
	webm := writeTemp(t, "a.webm", []byte{0x1a, 0x45, 0xdf, 0xa3, 0, 0, 0, 0})
	if m, err := Info(webm); err != nil || m.Type != "video/webm" || m.Duration != 0 {
		t.Fatalf("webm: %+v, %v", m, err)
	}
}

func TestMediaInfoReadsPictures(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 48)))
	m, err := Info(writeTemp(t, "frame.png", b.Bytes()))
	if err != nil || m.Kind != "image" || m.Type != "image/png" || m.Width != 64 || m.Height != 48 || m.Size != int64(b.Len()) {
		t.Fatalf("got %+v, %v", m, err)
	}
}

func TestMediaInfoNeedsNameAndBytesToAgree(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	for name, data := range map[string][]byte{
		"picture.mp4": b.Bytes(),
		"video.png":   tinyMP4(1, 1, false, false, false),
		"notes.txt":   []byte("hello"),
		"empty.mp4":   nil,
	} {
		if _, err := Info(writeTemp(t, name, data)); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := Info(t.TempDir()); err == nil {
		t.Error("a folder was taken")
	}
}
