package main

import "testing"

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
}
