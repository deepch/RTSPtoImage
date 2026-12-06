package decode

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/deepch/RTSPtoImage/internal/fixture"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		hevc bool
	}{{"h264", "test.h264", false}, {"h265", "test.h265", true}} {
		t.Run(tc.name, func(t *testing.T) {
			cd, pkts := fixture.Video(t, tc.file, tc.hevc)
			d, err := New(cd)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			n := 0
			for _, p := range pkts {
				img, err := d.Decode(p.Data, p.IsKeyFrame)
				if err != nil {
					t.Fatalf("frame %d: %v", n, err)
				}
				if img != nil {
					n++
					if b := img.Bounds(); b.Dx() < 16 || b.Dy() < 16 || b.Dx()%2 != 0 {
						t.Fatalf("size %v", b)
					}
				}
			}
			if n < len(pkts)-2 {
				t.Fatalf("%d pictures from %d frames", n, len(pkts))
			}
		})
	}
}

// Cameras send length-prefixed frames too, and a stream may start at any
// key frame without its parameter sets in band.
func TestLengthPrefixed(t *testing.T) {
	cd, pkts := fixture.Video(t, "test.h264", false)
	d, err := New(cd)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	start := 0
	for i, p := range pkts {
		if p.IsKeyFrame && i > 0 {
			start = i
			break
		}
	}
	got := 0
	for _, p := range pkts[start : start+5] {
		nalus, _ := h264parser.SplitNALUs(p.Data)
		var avcc []byte
		for _, n := range nalus {
			avcc = binary.BigEndian.AppendUint32(avcc, uint32(len(n)))
			avcc = append(avcc, n...)
		}
		img, err := d.Decode(avcc, p.IsKeyFrame)
		if err != nil {
			t.Fatal(err)
		}
		if img != nil {
			got++
		}
	}
	if got == 0 {
		t.Fatal("no picture")
	}
}

func TestNotVideo(t *testing.T) {
	cd, err := aacparser.NewCodecDataFromMPEG4AudioConfigBytes([]byte{0x11, 0x90})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(cd); !errors.Is(err, ErrCodec) {
		t.Fatalf("err = %v", err)
	}
}

func TestGarbage(t *testing.T) {
	cd, _ := fixture.Video(t, "test.h264", false)
	d, err := New(cd)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if img, _ := d.Decode([]byte{0, 0, 0, 1, 0x65, 1, 2, 3}, true); img != nil {
		t.Fatal("picture from garbage")
	}
	if img, err := d.Decode(nil, false); img != nil || err != nil {
		t.Fatal(img, err)
	}
}
