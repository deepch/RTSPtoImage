package main

import (
	"os"
	"testing"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
)

func TestToImageIgnoresATinyFrame(t *testing.T) {
	dec := &h264Decoder{}
	img, err := dec.toImageProbe(1, 64, false)
	if img != nil || err != nil {
		t.Fatalf("img=%v err=%v", img, err)
	}
}

func TestScalerIsRebuiltWhenThePictureSizeChanges(t *testing.T) {
	dec := decodedRedFrame(t)
	defer dec.Close()
	if dec.sws == nil || dec.dstW != 64 {
		t.Fatalf("scaler %v size %d", dec.sws, dec.dstW)
	}
	img, err := dec.toImageProbe(48, 48, true)
	if err != nil {
		t.Fatal(err)
	}
	if img == nil || img.Rect.Dx() != 48 || img.Rect.Dy() != 48 {
		t.Fatalf("img %#v", img)
	}
	if dec.dstW != 48 || dec.sws == nil {
		t.Fatal("scaler was not rebuilt for the new size")
	}
}

func TestGarbageDoesNotBecomeAPicture(t *testing.T) {
	dec, err := newH264Decoder(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	packets := [][]byte{
		{0, 0, 0, 4, 0xff, 0xff, 0xff, 0xff},
		{0, 0, 0, 8, 0x65, 0x88, 0x84, 0x00, 0x00, 0x00, 0x00, 0x00},
		{0, 0, 1, 0x09, 0xf0},
	}
	for i, packet := range packets {
		img, err := dec.Decode(packet)
		if img != nil {
			t.Fatalf("packet %d became a picture", i)
		}
		if err == nil {
			t.Fatalf("packet %d was accepted", i)
		}
	}
}

func decodedRedFrame(t *testing.T) *h264Decoder {
	t.Helper()
	raw, err := os.ReadFile("testdata/red.h264")
	if err != nil {
		t.Fatal(err)
	}
	nals := splitAnnexB(raw)
	var sps, pps []byte
	var unit [][]byte
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		kind := nal[0] & 0x1f
		if kind == 7 {
			if sps == nil {
				sps = nal
			}
			if len(unit) > 0 {
				break
			}
		}
		if kind == 8 && pps == nil {
			pps = nal
		}
		unit = append(unit, nal)
	}
	codec, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		t.Fatal(err)
	}
	dec, _, err := decoderFromCodecs([]av.CodecData{codec})
	if err != nil {
		t.Fatal(err)
	}
	img, err := dec.Decode(avccPacket(unit...))
	if err != nil || img == nil {
		t.Fatalf("fixture img=%v err=%v", img, err)
	}
	got, ok := dec.(*h264Decoder)
	if !ok {
		t.Fatalf("%T", dec)
	}
	return got
}
