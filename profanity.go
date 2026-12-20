package main

import "strings"

// Mirrors profanity.py: word-boundary aware profanity policy with
// leetspeak normalisation. Masks replace every character of a matched
// swear so the shape of the original text survives.

// Profane words sorted by length descending (python stable sort), so
// longer alternatives are tried first at each position.
var profProfaneWordsSorted = []string{
	"asshole", "bastard", // 7
	"faggot", "nigger", // 6
	"bitch", "whore", // 5
	"cock", "cunt", "damn", "dick", "fuck", "piss", "shit", "slut", // 4
}

var profLeetTranslation = map[rune]rune{
	'0': 'o', '1': 'i', '3': 'e', '4': 'a',
	'5': 's', '7': 't', '@': 'a', '$': 's',
}

// profIsBlocked mirrors BLOCKED_CHARACTERS_RE:
// [\x00-\x1f\x7f\u200b-\u200f\u202a-\u202e\u2060\ufeff]
func profIsBlocked(r rune) bool {
	return r <= 0x1f || r == 0x7f ||
		(r >= 0x200b && r <= 0x200f) ||
		(r >= 0x202a && r <= 0x202e) ||
		r == 0x2060 || r == 0xfeff
}

// ProfanityStripBlocked mirrors strip_blocked_characters.
func ProfanityStripBlocked(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !profIsBlocked(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// profCasefoldChar mirrors python str.casefold() for one character.
// The shared Casefold helper covers the common expansions (ß -> ss,
// ligatures); the extra cases below are ones where python casefold
// produces a-z letters that Go's unicode.ToLower alone would miss.
func profCasefoldChar(r rune) string {
	switch r {
	case 'ſ': // long s: casefolds to "s"
		return "s"
	case 'İ': // capital I with dot: casefolds to i + combining dot
		return "i\u0307"
	case '\u212a': // Kelvin sign: casefolds to "k"
		return "k"
	}
	return Casefold(string(r))
}

// profNormalize mirrors _normalize: returns lowercase leet-normalized
// runes (a-z, everything else becomes a space for word boundaries) and,
// for each normalized rune, the source rune index it came from. Case
// folding can expand one source character into several normalized ones;
// all keep the same source index so masking covers the original.
func profNormalize(text string) ([]rune, []int) {
	runes := []rune(text)
	normalized := make([]rune, 0, len(runes))
	origins := make([]int, 0, len(runes))
	for index, char := range runes {
		for _, translated := range profCasefoldChar(char) {
			if mapped, ok := profLeetTranslation[translated]; ok {
				translated = mapped
			}
			origins = append(origins, index)
			if translated >= 'a' && translated <= 'z' {
				normalized = append(normalized, translated)
			} else {
				normalized = append(normalized, ' ')
			}
		}
	}
	return normalized, origins
}

// profFindSwears mirrors _SWEAR_RE.finditer over normalized text:
// (?<![a-z])(?:word|...)(?![a-z]) with words tried longest-first,
// non-overlapping, left to right. Go's regexp has no lookarounds, so
// this scans manually: a match must not be preceded or followed by a-z.
func profFindSwears(normalized []rune) [][2]int {
	spans := [][2]int{}
	n := len(normalized)
	for i := 0; i < n; {
		if i > 0 && normalized[i-1] >= 'a' && normalized[i-1] <= 'z' {
			i++
			continue
		}
		matched := false
		for _, word := range profProfaneWordsSorted {
			wlen := len(word) // words are ASCII, bytes == runes
			if i+wlen > n {
				continue
			}
			if i+wlen < n && normalized[i+wlen] >= 'a' && normalized[i+wlen] <= 'z' {
				continue // lookahead fails for this word; try next alternative
			}
			ok := true
			for j := 0; j < wlen; j++ {
				if normalized[i+j] != rune(word[j]) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			spans = append(spans, [2]int{i, i + wlen})
			i += wlen
			matched = true
			break
		}
		if !matched {
			i++
		}
	}
	return spans
}

// ProfanityIsPure mirrors is_pure.
func ProfanityIsPure(text string, preRemoveBlocked bool) bool {
	if text == "" {
		return true
	}
	checked := text
	if preRemoveBlocked {
		checked = ProfanityStripBlocked(text)
	}
	normalized, _ := profNormalize(checked)
	return len(profFindSwears(normalized)) == 0
}

// ProfanitySanitize mirrors sanitize. An empty replacement falls back
// to "*" (python: replacement or "*").
func ProfanitySanitize(text, replacement string, preRemoveBlocked bool) string {
	if text == "" {
		return text
	}
	cleaned := text
	if preRemoveBlocked {
		cleaned = ProfanityStripBlocked(text)
	}
	characters := []rune(cleaned)
	normalized, origins := profNormalize(cleaned)
	mask := replacement
	if mask == "" {
		mask = "*"
	}
	masked := map[int]bool{}
	for _, span := range profFindSwears(normalized) {
		for pos := span[0]; pos < span[1]; pos++ {
			masked[origins[pos]] = true
		}
	}
	out := make([]string, len(characters))
	for i, r := range characters {
		out[i] = string(r)
	}
	for index := range masked {
		if index >= 0 && index < len(out) {
			out[index] = mask
		}
	}
	return strings.Join(out, "")
}
