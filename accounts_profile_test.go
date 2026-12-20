package main

import "testing"

// Accounts without a custom profile image serve their identicon
// (/img/identicon2/{accountId}.png) instead of the legacy placeholder.
func TestDefaultProfileImageIsIdenticon(t *testing.T) {
	if got := accDefaultAccount(42)["profileImage"]; got != "identicon2/42.png" {
		t.Fatalf("default account profileImage = %v, want identicon2/42.png", got)
	}
	cases := []struct {
		record Obj
		want   string
	}{
		{Obj{"accountId": 7}, "identicon2/7.png"},
		{Obj{"accountId": 7, "profileImage": ""}, "identicon2/7.png"},
		{Obj{"accountId": 7, "profileImage": "DefaultProfileImage.jpg"}, "identicon2/7.png"},
		{Obj{"accountId": 7, "profileImage": "identicon/7.png"}, "identicon2/7.png"},
		{Obj{"accountId": 7, "profileImage": "sharecamera/abc.jpg"}, "sharecamera/abc.jpg"},
		{Obj{"accountId": 7, "profileImage": "identicon2/7.png"}, "identicon2/7.png"},
	}
	for _, tc := range cases {
		if got := accProfileImage(tc.record); got != tc.want {
			t.Fatalf("accProfileImage(%v) = %q, want %q", tc.record, got, tc.want)
		}
		if got := accPublicDTO(tc.record)["profileImage"]; got != tc.want {
			t.Fatalf("accPublicDTO(%v).profileImage = %v, want %q", tc.record, got, tc.want)
		}
	}
	if got := authsvcDefaultAccount(9)["profileImage"]; got != "identicon2/9.png" {
		t.Fatalf("auth default account profileImage = %v, want identicon2/9.png", got)
	}
}
