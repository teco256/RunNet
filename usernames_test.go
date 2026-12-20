package main

import (
	"regexp"
	"strings"
	"testing"
)

// Generated usernames must satisfy the account username rules
// (^[A-Za-z0-9]{1,50}$ + profanity policy) and be varied.
func TestRandomUsernameCandidate(t *testing.T) {
	re := regexp.MustCompile(`^[A-Za-z0-9]{1,50}$`)
	seen := map[string]bool{}
	prefixes := map[string]bool{}
	for i := 0; i < 2000; i++ {
		name := RandomUsernameCandidate()
		if !re.MatchString(name) {
			t.Fatalf("candidate %q violates username charset/length", name)
		}
		if !ProfanityIsPure(name, false) {
			t.Fatalf("candidate %q fails profanity policy", name)
		}
		if strings.HasPrefix(name, "user") && len(name) > 4 && name[4] >= '0' && name[4] <= '9' {
			t.Fatalf("legacy-shaped candidate %q", name)
		}
		seen[name] = true
		// Track which known prefix the name starts with (either slot order).
		for _, p := range usernamePrefixes {
			if strings.HasPrefix(name, p) {
				prefixes[p] = true
			}
		}
	}
	if len(seen) < 1800 {
		t.Fatalf("too repetitive: only %d distinct of 2000", len(seen))
	}
	if len(prefixes) < 20 {
		t.Fatalf("too few distinct prefixes: %d", len(prefixes))
	}
}
