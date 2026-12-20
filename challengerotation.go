package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	chalRooms             = "rooms"
	chalSubrooms          = "room_subrooms"
	chalMapIDBase         = 1000
	chalPerRotation       = 5
	chalEventGameEnd      = 2
	chalEventEliminatedAI = 5
	chalFallbackGiftName  = "100 XP"
	chalTheme             = "Weekly Challenge"
)

const chalWeek time.Duration = 7 * 24 * time.Hour

var chalEpoch = time.Date(2020, time.January, 1, 21, 0, 0, 0, time.UTC)

var chalRoomKeyRE = regexp.MustCompile(`[^A-Za-z0-9]+`)

var chalKindOffsets = map[string]int{"games": 1, "win": 2, "ai": 3}

func chalMoment(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now
}

func chalFloorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// RotationIndex is python rotation_index: floor((now-epoch)/week).
func RotationIndex(now time.Time) int {
	moment := chalMoment(now)
	return int(chalFloorDiv(moment.Sub(chalEpoch).Nanoseconds(), int64(chalWeek)))
}

// RotationMapID is python rotation_map_id.
func RotationMapID(now time.Time) int {
	return chalMapIDBase + RotationIndex(now)
}

func chalWindow(index int) (time.Time, time.Time) {
	start := chalEpoch.Add(time.Duration(index) * chalWeek)
	return start, start.Add(chalWeek)
}

func chalRoomKey(name string) string {
	cleaned := chalRoomKeyRE.ReplaceAllString(name, "")
	if cleaned == "" {
		return "Room"
	}
	return cleaned
}

func chalCapitalize(s string) string {
	if s == "" {
		return s
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToTitle(r)) + strings.ToLower(s[size:])
}

// chalPyReprString renders a string like python repr() (used only when a
// name/scene/tag value is a container, where python uses str(container)).
func chalPyReprString(s string) string {
	delim := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		delim = '"'
	}
	var b strings.Builder
	b.WriteByte(delim)
	for _, r := range s {
		switch {
		case r == rune(delim):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\\':
			b.WriteString("\\\\")
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		case r == '\a':
			b.WriteString("\\a")
		case r == '\b':
			b.WriteString("\\b")
		case r == '\f':
			b.WriteString("\\f")
		case r == '\v':
			b.WriteString("\\v")
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 256:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r < 65536:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteByte(delim)
	return b.String()
}

// chalPyStr mirrors python str(v) for scalars (via AsStr, nil -> "None") and
// gives containers a python-repr rendering instead of recursing in AsStr.
func chalPyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case Obj:
		keys := SortedKeys(t)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, chalPyReprString(k)+": "+chalPyStr(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, chalPyStr(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return AsStr(v)
}

// chalStrOrEmpty mirrors python str(v or "").
func chalStrOrEmpty(v any) string {
	if !Truthy(v) {
		return ""
	}
	return chalPyStr(v)
}

// chalPyInt mirrors python int(v) with an ok flag (AsInt semantics, plus
// python's underscore-between-digits string form).
func chalPyInt(v any) (int, bool) {
	switch t := v.(type) {
	case nil:
		return 0, false
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case float32:
		f := float64(t)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return int(f), true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return int(t), true
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
		if f, err := t.Float64(); err == nil {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return 0, false
			}
			return int(f), true
		}
		return 0, false
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		digits := s
		sign := ""
		if digits[0] == '+' || digits[0] == '-' {
			sign = digits[:1]
			digits = digits[1:]
		}
		if digits == "" {
			return 0, false
		}
		for i := 0; i < len(digits); i++ {
			c := digits[i]
			if c >= '0' && c <= '9' {
				continue
			}
			if c == '_' && i > 0 && i+1 < len(digits) &&
				digits[i-1] >= '0' && digits[i-1] <= '9' &&
				digits[i+1] >= '0' && digits[i+1] <= '9' {
				continue
			}
			return 0, false
		}
		n, err := strconv.ParseInt(sign+strings.ReplaceAll(digits, "_", ""), 10, 64)
		if err != nil {
			return 0, false
		}
		return int(n), true
	}
	return 0, false
}

func chalSceneMap() map[int][]string {
	scenes := make(map[int][]string)
	for _, sub := range IterRecords(chalSubrooms) {
		if sub == nil {
			continue
		}
		scene := strings.TrimSpace(chalStrOrEmpty(sub["UnitySceneId"]))
		roomID, ok := chalPyInt(sub["RoomId"])
		if !ok {
			continue
		}
		if scene != "" {
			scenes[roomID] = append(scenes[roomID], scene)
		}
	}
	return scenes
}

func chalKinds(room Obj) []string {
	tags := make(map[string]bool)
	if Truthy(room["Tags"]) {
		for _, e := range AsArr(room["Tags"]) {
			obj := AsObj(e)
			if obj == nil {
				continue
			}
			s := ""
			if tv, ok := obj["Tag"]; ok {
				s = chalPyStr(tv)
			}
			tags[Casefold(s)] = true
		}
	}
	kinds := []string{"games"}
	if Truthy(room["IsRRO"]) || tags["pvp"] || tags["quest"] || tags["game"] || tags["sports"] {
		kinds = append(kinds, "win")
	}
	if tags["quest"] {
		kinds = append(kinds, "ai")
	}
	return kinds
}

func chalAnyStrings(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func chalCandidates() []Obj {
	scenes := chalSceneMap()
	found := make([]Obj, 0)
	for _, room := range IterRecords(chalRooms) {
		if room == nil {
			continue
		}
		roomID, ok := chalPyInt(room["RoomId"])
		if !ok {
			continue
		}
		if !Truthy(room["Name"]) || Truthy(room["IsDorm"]) {
			continue
		}
		sceneIDs := scenes[roomID]
		if len(sceneIDs) == 0 {
			continue
		}
		found = append(found, Obj{
			"roomId": roomID,
			"name":   chalPyStr(room["Name"]),
			"scenes": chalAnyStrings(sceneIDs),
			"kinds":  chalAnyStrings(chalKinds(room)),
		})
	}
	sort.SliceStable(found, func(i, j int) bool {
		return AsInt(found[i]["roomId"], 0) < AsInt(found[j]["roomId"], 0)
	})
	return found
}

// Ordered structs for the Config trees: Go maps marshal with sorted keys,
// structs marshal in field order, matching python dict insertion order in
// json.dumps(..., separators=(",", ":")) via MarshalJSON.

type chalSceneVS struct {
	L string `json:"l"`
}

type chalSceneNode struct {
	Ct int           `json:"ct"`
	Vs []chalSceneVS `json:"vs"`
}

type chalEventNode struct {
	Ct int   `json:"ct"`
	Vs []any `json:"vs"`
}

type chalWonNode struct {
	Ct int    `json:"ct"`
	Vs []any  `json:"vs"`
	V  string `json:"v"`
}

type chalCountInner struct {
	Ct  int   `json:"ct"`
	Ipc bool  `json:"ipc"`
	Wc  []any `json:"wc"`
}

type chalWinConfig struct {
	Ct  int   `json:"ct"`
	Ipc bool  `json:"ipc"`
	Wc  []any `json:"wc"`
}

type chalCountConfig struct {
	Ct  int              `json:"ct"`
	Ipc bool             `json:"ipc"`
	Ctc []chalCountInner `json:"ctc"`
	T   int              `json:"t"`
}

func chalSceneNodeFor(scenes []string) chalSceneNode {
	vs := make([]chalSceneVS, 0, len(scenes))
	for _, scene := range scenes {
		vs = append(vs, chalSceneVS{L: scene})
	}
	return chalSceneNode{Ct: 7, Vs: vs}
}

func chalConfigFor(kind string, scenes []string, target int) any {
	scene := chalSceneNodeFor(scenes)
	if kind == "win" {
		return chalWinConfig{
			Ct:  0,
			Ipc: false,
			Wc: []any{
				chalEventNode{Ct: 6, Vs: []any{chalEventGameEnd}},
				chalWonNode{Ct: 9, Vs: []any{true}, V: "won"},
				scene,
			},
		}
	}
	event := chalEventGameEnd
	if kind == "ai" {
		event = chalEventEliminatedAI
	}
	return chalCountConfig{
		Ct:  1,
		Ipc: false,
		Ctc: []chalCountInner{
			{
				Ct:  0,
				Ipc: false,
				Wc: []any{
					chalEventNode{Ct: 6, Vs: []any{event}},
					scene,
				},
			},
		},
		T: target,
	}
}

func chalChallenge(rng *PyRandom, candidate Obj) Obj {
	kinds := AsStrArr(candidate["kinds"])
	kind := kinds[rng.ChoiceIndex(len(kinds))]
	name := AsStr(candidate["name"])

	var target int
	var description, tooltip string
	switch kind {
	case "win":
		target = 1
		description = fmt.Sprintf("Win a game in %s", name)
		tooltip = fmt.Sprintf("Come out on top of a game of %s.", name)
	case "ai":
		targets := []int{5, 10}
		target = targets[rng.ChoiceIndex(len(targets))]
		description = fmt.Sprintf("Defeat %d enemies in %s", target, name)
		tooltip = fmt.Sprintf("Take out %d enemies in %s. They don't have to be in one run.", target, name)
	default:
		targets := []int{3, 5}
		target = targets[rng.ChoiceIndex(len(targets))]
		description = fmt.Sprintf("Complete %d games in %s", target, name)
		tooltip = fmt.Sprintf("Play %d games of %s through to the end. Winning is optional.", target, name)
	}

	scenes := AsStrArr(candidate["scenes"])
	return Obj{
		"ChallengeId": AsInt(candidate["roomId"], 0)*10 + chalKindOffsets[kind],
		"Name":        fmt.Sprintf("%s%d%s", chalCapitalize(kind), target, chalRoomKey(name)),
		"Config":      string(MarshalJSON(chalConfigFor(kind, scenes, target))),
		"Description": description,
		"Tooltip":     tooltip,
		"Complete":    false,
	}
}

func chalGift() Obj {
	return Obj{
		"GiftDropId":                0,
		"AvatarItemDesc":            "",
		"AvatarItemType":            0,
		"ConsumableItemDesc":        "",
		"EquipmentPrefabName":       "",
		"EquipmentModificationGuid": "",
		"StorefrontType":            0,
		"Xp":                        100,
		"Level":                     0,
		"GiftContext":               0,
		"GiftRarity":                0,
	}
}

// CurrentRotation is python current_rotation() at the current time.
func CurrentRotation() Obj {
	return CurrentRotationAt(time.Time{})
}

// CurrentRotationAt is python current_rotation(now); zero time means now.
func CurrentRotationAt(now time.Time) Obj {
	moment := chalMoment(now)
	index := RotationIndex(moment)
	start, end := chalWindow(index)
	rng := NewPyRandom(int64(chalMapIDBase + index))

	candidates := chalCandidates()
	rng.ShuffleObjs(candidates)

	picked := make([]Obj, 0, chalPerRotation)
	seen := make(map[int]bool)
	for _, candidate := range candidates {
		if len(picked) == chalPerRotation {
			break
		}
		roomID := AsInt(candidate["roomId"], 0)
		if seen[roomID] {
			continue
		}
		picked = append(picked, candidate)
		seen[roomID] = true
	}

	challenges := make([]any, 0, len(picked))
	for _, candidate := range picked {
		challenges = append(challenges, chalChallenge(rng, candidate))
	}

	return Obj{
		"ChallengeMapId":       chalMapIDBase + index,
		"CompletedRequired":    false,
		"StartAt":              LocalIso(start),
		"EndAt":                LocalIso(end),
		"ServerTime":           DotnetIso(moment),
		"Challenges":           challenges,
		"Gift":                 chalGift(),
		"FallbackGiftName":     chalFallbackGiftName,
		"ChallengeThemeString": chalTheme,
	}
}
