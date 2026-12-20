package main

import (
	"bytes"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIdenticonDeterministicAndMirrored(t *testing.T) {
	a := imgIdenticonPNG("teco", 200)
	b := imgIdenticonPNG("teco", 200)
	if !bytes.Equal(a, b) {
		t.Fatal("same seed must render identical bytes")
	}
	// Must be colour type 6 (RGBA): the client's Photon loader rejects
	// the colour-type-2 RGB PNGs Go's encoder emits for opaque images.
	if len(a) < 26 || a[25] != 6 {
		t.Fatalf("PNG colour type byte = %d, want 6 (RGBA)", a[25])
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

// Clients fetch profile images with ?sig=p1 and require the
// Content-Signature header imgGetByKey sends; the identicon handler
// must do the same or the image won't render in-game.
func TestIdenticonContentSignature(t *testing.T) {
	req := httptest.NewRequest("GET", "/img/identicon/1.png?sig=p1", nil)
	rec := httptest.NewRecorder()
	imgGetIdenticon(&Ctx{W: rec, R: req, Params: map[string]string{"seed": "1.png"}})
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	sig := rec.Header().Get("Content-Signature")
	if !strings.HasPrefix(sig, "key-id=KEY:RSA:p1.rec.net; data=") {
		t.Fatalf("Content-Signature = %q, want key-id prefix", sig)
	}
	// Without sig=p1 there is no signature header (mirrors imgGetByKey).
	req2 := httptest.NewRequest("GET", "/img/identicon/1.png", nil)
	rec2 := httptest.NewRecorder()
	imgGetIdenticon(&Ctx{W: rec2, R: req2, Params: map[string]string{"seed": "1.png"}})
	if got := rec2.Header().Get("Content-Signature"); got != "" {
		t.Fatalf("unexpected Content-Signature without sig: %q", got)
	}
}

// Clients request profile images at exact sizes (?width=512); the
// handler must generate at the requested dimensions.
func TestIdenticonWidthHeightParams(t *testing.T) {
	cases := []struct {
		query string
		w, h  int
	}{
		{"width=512", 512, 512},
		{"width=200&height=100", 200, 100},
		{"height=256", 256, 256},
		{"size=100", 100, 100},
		{"width=bogus", 420, 420},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/img/identicon/9.png?"+tc.query, nil)
		rec := httptest.NewRecorder()
		imgGetIdenticon(&Ctx{W: rec, R: req, Params: map[string]string{"seed": "9.png"}})
		if rec.Code != 200 {
			t.Fatalf("%s: status = %d, want 200", tc.query, rec.Code)
		}
		decoded, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("%s: decode: %v", tc.query, err)
		}
		if decoded.Bounds().Dx() != tc.w || decoded.Bounds().Dy() != tc.h {
			t.Fatalf("%s: bounds = %v, want %dx%d", tc.query, decoded.Bounds(), tc.w, tc.h)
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
