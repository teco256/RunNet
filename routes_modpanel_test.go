package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModpanelServe(t *testing.T) {
	call := func(file string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/mod/"+file, nil)
		rec := httptest.NewRecorder()
		ctx := &Ctx{W: rec, R: req, Params: map[string]string{"file": file}}
		modpanelServe(ctx, file)
		return rec
	}

	rec := call("")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Mod") {
		t.Fatalf("index: status=%d body starts %q", rec.Code, rec.Body.String()[:min(60, rec.Body.Len())])
	}
	rec = call("mod.html")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "modGate") {
		t.Fatalf("mod.html: status=%d, want 200 with session gate", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("mod.html content-type = %q", ct)
	}
	rec = call("site.css")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("site.css: status=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, bad := range []string{"../mod_discord_allowlist.json", "nope.html", "/etc/passwd"} {
		if rec := call(bad); rec.Code != 404 {
			t.Fatalf("serve %q: status=%d, want 404", bad, rec.Code)
		}
	}
}
