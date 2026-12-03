package main

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
)

func TestH264DecoderOpens(t *testing.T) {
	dec, err := newH264Decoder(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	img, err := dec.Decode(nil)
	if err != nil || img != nil {
		t.Fatalf("empty packet img=%v err=%v", img, err)
	}
	if _, err := dec.Decode([]byte{0, 0, 0, 1, 9}); err == nil {
		t.Fatal("garbage packet was accepted")
	}
	dec.Close()
}

func TestFFmpegErrorString(t *testing.T) {
	err := ffmpegError(-22)
	if err == nil || err.Error() == "ffmpeg: " {
		t.Fatal(err)
	}
}

func TestDecoderFromCodecs(t *testing.T) {
	dec, idx, err := decoderFromCodecs(nil)
	if dec != nil || idx != 0 || err != nil {
		t.Fatalf("empty %#v %d %v", dec, idx, err)
	}
	audio := av.MakeAudioCodecType(1)
	_, _, err = decoderFromCodecs([]av.CodecData{nil, audioCodec{audio}})
	if err != errNoVideo {
		t.Fatal(err)
	}
	_, _, err = decoderFromCodecs([]av.CodecData{audioCodec{av.H264}})
	if err != errUnsupported {
		t.Fatal(err)
	}
}

func TestRealH264FrameBecomesAnImage(t *testing.T) {
	raw, err := os.ReadFile("testdata/red.h264")
	if err != nil {
		t.Fatal(err)
	}
	nals := splitAnnexB(raw)
	var sps, pps []byte
	var units [][][]byte
	var cur [][]byte
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		kind := nal[0] & 0x1f
		if kind == 7 && len(cur) > 0 {
			units = append(units, cur)
			cur = nil
		}
		if kind == 7 && sps == nil {
			sps = nal
		}
		if kind == 8 && pps == nil {
			pps = nal
		}
		cur = append(cur, nal)
	}
	if len(cur) > 0 {
		units = append(units, cur)
	}
	if len(sps) < 4 || len(pps) == 0 || len(units) < 2 {
		t.Fatalf("fixture sps %d pps %d units %d", len(sps), len(pps), len(units))
	}
	codec, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		t.Fatal(err)
	}
	dec, idx, err := decoderFromCodecs([]av.CodecData{audioCodec{av.MakeAudioCodecType(1)}, codec})
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	if idx != 1 {
		t.Fatalf("video index %d", idx)
	}
	var lastW, lastH int
	for i, unit := range units {
		img, err := dec.Decode(avccPacket(unit...))
		if err != nil {
			t.Fatalf("unit %d: %v", i, err)
		}
		if img == nil {
			t.Fatalf("unit %d produced no picture", i)
		}
		lastW, lastH = img.Rect.Dx(), img.Rect.Dy()
	}
	if lastW != 64 || lastH != 64 {
		t.Fatalf("picture %dx%d", lastW, lastH)
	}
}

func avccPacket(nals ...[]byte) []byte {
	var out []byte
	for _, nal := range nals {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(nal)))
		out = append(out, size[:]...)
		out = append(out, nal...)
	}
	return out
}

func splitAnnexB(b []byte) [][]byte {
	var starts []int
	for i := 0; i+3 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			starts = append(starts, i)
			continue
		}
		if i+3 < len(b) && b[i] == 0 && b[i+1] == 0 && b[i+2] == 0 && b[i+3] == 1 {
			starts = append(starts, i)
		}
	}
	var nals [][]byte
	for i, start := range starts {
		payload := start + 3
		if start+3 < len(b) && b[start+2] == 0 {
			payload = start + 4
		}
		end := len(b)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if payload < end {
			nals = append(nals, b[payload:end])
		}
	}
	return nals
}

type audioCodec struct{ t av.CodecType }

func (a audioCodec) Type() av.CodecType { return a.t }
