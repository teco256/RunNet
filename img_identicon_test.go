package main

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIdenticonDeterministicAndMirrored(t *testing.T) {
	a := imgIdenticonPNG("teco", 200)
	b := imgIdenticonPNG("teco", 200)
	if !bytes.Equal(a, b) {
		t.Fatal("same seed must render identical bytes")
	}
	decoded, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Bounds().Dx() != 200 || decoded.Bounds().Dy() != 200 {
		t.Fatalf("bounds = %v, want 200x200", decoded.Bounds())
	}
	// Horizontally mirrored: pixel (x, y) equals pixel (199-x, y).
	for y := 0; y < 200; y += 7 {
		for x := 0; x < 200; x += 7 {
			r1, g1, b1, _ := decoded.At(x, y).RGBA()
			r2, g2, b2, _ := decoded.At(199-x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				t.Fatalf("not mirrored at (%d,%d)", x, y)
			}
		}
	}
	// Not blank: both foreground and background present for typical seeds.
	colors := map[[3]uint32]bool{}
	for y := 0; y < 200; y += 5 {
		for x := 0; x < 200; x += 5 {
			r, g, bb, _ := decoded.At(x, y).RGBA()
			colors[[3]uint32{r, g, bb}] = true
		}
	}
	if len(colors) < 2 {
		t.Fatalf("identicon appears blank/monochrome: %v", colors)
	}
}

func TestIdenticonSeedsDiffer(t *testing.T) {
	base := imgIdenticonPNG("teco", 100)
	for _, seed := range []string{"alice", "bob", "900001", "RecrunPlayer1234", ""} {
		if bytes.Equal(base, imgIdenticonPNG(seed, 100)) {
			t.Fatalf("seed %q unexpectedly matches seed %q", seed, "teco")
		}
	}
}

func TestIdenticonSize(t *testing.T) {
	out := imgIdenticonPNG("seed", 420)
	decoded, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Bounds().Dx() != 420 {
		t.Fatalf("default size bounds = %v, want width 420", decoded.Bounds())
	}
}
