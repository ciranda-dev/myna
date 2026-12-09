// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"encoding/binary"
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
