package main

import (
	"reflect"
	"testing"
	"time"
)

func TestModDiscordParseAllowlist(t *testing.T) {
	got := modDiscordParseAllowlist([]byte(`{"discordIds":["111"," 222 ",""]}`))
	if !reflect.DeepEqual(got, []string{"111", "222"}) {
		t.Fatalf("object form = %v, want [111 222]", got)
	}
	got = modDiscordParseAllowlist([]byte(`["333","444"]`))
	if !reflect.DeepEqual(got, []string{"333", "444"}) {
		t.Fatalf("bare array = %v, want [333 444]", got)
	}
	// Hand-edited files often omit the quotes around the ID.
	got = modDiscordParseAllowlist([]byte(`{"discordIds": [1150501401198346330]}`))
	if !reflect.DeepEqual(got, []string{"1150501401198346330"}) {
		t.Fatalf("numeric object form = %v, want [1150501401198346330]", got)
	}
	got = modDiscordParseAllowlist([]byte(`[555, "666"]`))
	if !reflect.DeepEqual(got, []string{"555", "666"}) {
		t.Fatalf("mixed bare array = %v, want [555 666]", got)
	}
	if got := modDiscordParseAllowlist(nil); len(got) != 0 {
		t.Fatalf("empty input = %v, want none", got)
	}
	if got := modDiscordParseAllowlist([]byte(`not json`)); len(got) != 0 {
		t.Fatalf("garbage = %v, want none", got)
	}
}

func TestModDiscordSessionTokenRoundtrip(t *testing.T) {
	claims := Obj{
		"sub":             "0",
		"discordId":       "123456789012345678",
		"discordUsername": "teco",
		"iat":             NowUnix(),
		"exp":             NowUnix() + 3600,
	}
	token := EncodeJWT(claims)
	if token == "" {
		t.Fatal("EncodeJWT returned empty token")
	}
	decoded := DecodeJWT(token)
	if decoded == nil {
		t.Fatal("DecodeJWT rejected a freshly minted token")
	}
	if got := AsStr(decoded["discordId"]); got != "123456789012345678" {
		t.Fatalf("discordId claim = %q, want 123456789012345678", got)
	}
	if got := AsStr(decoded["discordUsername"]); got != "teco" {
		t.Fatalf("discordUsername claim = %q, want teco", got)
	}
	// Expired tokens are rejected.
	expired := EncodeJWT(Obj{
		"sub": "0", "discordId": "123456789012345678",
		"exp": time.Now().Add(-time.Hour).Unix(),
	})
	if DecodeJWT(expired) != nil {
		t.Fatal("DecodeJWT accepted an expired token")
	}
}
