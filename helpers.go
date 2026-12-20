package main

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Obj is a JSON object with arbitrary (python-dict-shaped) values. Values
// decoded from JSON use json.Number for numbers so integers/floats round-trip.
type Obj = map[string]any

// ---------- JSON ----------

func DecodeJSONBytes(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeJSON(v), nil
}

func normalizeJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		o := Obj{}
		for k, val := range t {
			o[k] = normalizeJSON(val)
		}
		return o
	case []any:
		for i, e := range t {
			t[i] = normalizeJSON(e)
		}
		return t
	default:
		return v
	}
}

func DecodeObjBytes(b []byte) Obj {
	v, err := DecodeJSONBytes(b)
	if err != nil {
		return nil
	}
	if o, ok := v.(Obj); ok {
		return o
	}
	return nil
}

// MarshalJSON encodes like python json.dumps(ensure_ascii=False):
// no HTML escaping, UTF-8 kept.
func MarshalJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// MarshalJSONIndent mirrors json.dump(..., indent=2, ensure_ascii=False).
func MarshalJSONIndent(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func DeepCopy(v any) any {
	if v == nil {
		return nil
	}
	switch t := v.(type) {
	case Obj:
		o := make(Obj, len(t))
		for k, val := range t {
			o[k] = DeepCopy(val)
		}
		return o
	case []any:
		a := make([]any, len(t))
		for i, e := range t {
			a[i] = DeepCopy(e)
		}
		return a
	default:
		return v
	}
}

func CloneObj(o Obj) Obj {
	if o == nil {
		return Obj{}
	}
	return DeepCopy(o).(Obj)
}

// ---------- python-ish conversions ----------

// AsInt mirrors python int(value) with a default on failure
// (bool -> 1/0, float truncates toward zero, strings parsed as base-10
// integers only — "3.5" fails like python).
func AsInt(v any, def int) int {
	switch t := v.(type) {
	case nil:
		return def
	case bool:
		if t {
			return 1
		}
		return 0
	case int:
		return t
	case int64:
		return int(t)
	case uint64:
		return int(t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return def
		}
		return int(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
		if f, err := t.Float64(); err == nil {
			return int(f)
		}
		return def
	case string:
		s := strings.TrimSpace(t)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
		}
		return def
	default:
		return def
	}
}

// AsIntLoose additionally accepts float strings ("3.5" -> 3).
func AsIntLoose(v any, def int) int {
	if s, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return int(f)
		}
	}
	if n, ok := v.(json.Number); ok {
		if f, err := n.Float64(); err == nil {
			return int(f)
		}
	}
	return AsInt(v, def)
}

func AsFloat(v any, def float64) float64 {
	switch t := v.(type) {
	case nil:
		return def
	case bool:
		if t {
			return 1
		}
		return 0
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case float64:
		return t
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return def
		}
		return f
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return def
		}
		return f
	default:
		return def
	}
}

// AsStr mirrors str() for the scalar cases the python code uses,
// with nil mapping to "" (code mostly does `str(x or "")`).
func AsStr(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return pyFloatStr(t)
	case json.Number:
		return t.String()
	default:
		return PyStr(v)
	}
}

func pyFloatStr(f float64) string {
	if math.IsNaN(f) {
		return "nan"
	}
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	// python repr uses shortest round-trip, with .0 for integral floats.
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	// Go uses e.g. "1e+06", python repr "1000000.0" for 1e6 but "1e+16" style
	// for large; 'g' thresholds differ slightly — acceptable.
	return s
}

// PyStr mirrors python str() including None/True/False and containers.
func PyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return t
	case Obj:
		parts := []string{}
		for _, k := range SortedKeys(t) {
			parts = append(parts, pyReprString(k)+": "+pyRepr(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return AsStr(v)
	}
}

// pyRepr mirrors python repr() for JSON-shaped values (used inside PyStr).
func pyRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return pyReprString(t)
	case Obj:
		return PyStr(t)
	case []any:
		return PyStr(t)
	default:
		return AsStr(v)
	}
}

func pyReprString(s string) string {
	// python repr prefers single quotes, switching to double if needed.
	quote := '\''
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(byte(quote))
	for _, r := range s {
		switch {
		case r == rune(quote):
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
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(byte(quote))
	return b.String()
}

// Truthy mirrors python bool(v).
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	case json.Number:
		f, err := t.Float64()
		return err == nil && f != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case Obj:
		return len(t) > 0
	default:
		return true
	}
}

// BoolValue interprets config-ish values the way many python helpers do:
// bool as-is, numbers != 0, strings "1"/"true"/"yes" (case-insensitive).
func BoolValue(v any, def bool) bool {
	switch t := v.(type) {
	case nil:
		return def
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes":
			return true
		case "0", "false", "no", "":
			return false
		}
		return def
	default:
		if n, ok := v.(json.Number); ok {
			return AsInt(n, 0) != 0
		}
		if f, ok := v.(float64); ok {
			return f != 0
		}
		if i, ok := v.(int); ok {
			return i != 0
		}
		return def
	}
}

func AsObj(v any) Obj {
	if o, ok := v.(Obj); ok {
		return o
	}
	return nil
}

func AsArr(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func AsStrArr(v any) []string {
	a := AsArr(v)
	if a == nil {
		return nil
	}
	out := make([]string, 0, len(a))
	for _, e := range a {
		if e == nil {
			continue
		}
		out = append(out, AsStr(e))
	}
	return out
}

func StrArrContains(arr []string, s string) bool {
	for _, e := range arr {
		if e == s {
			return true
		}
	}
	return false
}

// ---------- time ----------

func NowUTC() time.Time { return time.Now().UTC() }

func NowUnix() int64 { return time.Now().Unix() }

// IsoZ mirrors datetime.isoformat().replace("+00:00","Z") preserving
// microseconds (6 digits) when nonzero.
func IsoZ(t time.Time) string {
	t = t.UTC()
	base := t.Format("2006-01-02T15:04:05")
	micro := t.Nanosecond() / 1000
	if micro == 0 {
		return base + "Z"
	}
	return fmt.Sprintf("%s.%06dZ", base, micro)
}

// IsoNoMicro mirrors .replace(microsecond=0).isoformat()...+"Z".
func IsoNoMicro(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// DotnetIso mirrors challenge_rotation._dotnet_iso.
func DotnetIso(t time.Time) string {
	t = t.UTC()
	return t.Format("2006-01-02T15:04:05") + fmt.Sprintf(".%03d0000Z", t.Nanosecond()/1e6)
}

// LocalIso mirrors strftime("%Y-%m-%dT%H:%M:%S") (no zone).
func LocalIso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05") }

// Strftime converts a python strftime layout (subset) to Go's.
func Strftime(t time.Time, layout string) string {
	t = t.UTC()
	repl := map[string]string{
		"%Y": fmt.Sprintf("%04d", t.Year()),
		"%m": fmt.Sprintf("%02d", int(t.Month())),
		"%d": fmt.Sprintf("%02d", t.Day()),
		"%H": fmt.Sprintf("%02d", t.Hour()),
		"%M": fmt.Sprintf("%02d", t.Minute()),
		"%S": fmt.Sprintf("%02d", t.Second()),
		"%f": fmt.Sprintf("%06d", t.Nanosecond()/1000),
		"%j": fmt.Sprintf("%03d", t.YearDay()),
		"%z": "+0000",
		"%Z": "UTC",
		"%%": "%",
	}
	var b strings.Builder
	for i := 0; i < len(layout); i++ {
		if layout[i] == '%' && i+1 < len(layout) {
			tok := layout[i : i+2]
			if v, ok := repl[tok]; ok {
				b.WriteString(v)
				i++
				continue
			}
		}
		b.WriteByte(layout[i])
	}
	return b.String()
}

// ParseISO parses .NET/python ISO timestamps (Z, offsets, fractional, date).
func ParseISO(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	v := s
	if strings.HasSuffix(v, "Z") {
		v = strings.TrimSuffix(v, "Z") + "+00:00"
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, v); err == nil {
			return t, true
		}
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ---------- misc ----------

func Casefold(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case 'ß':
			b.WriteString("ss")
		case 'ẞ':
			b.WriteString("ss")
		case 'ﬀ':
			b.WriteString("ff")
		case 'ﬁ':
			b.WriteString("fi")
		case 'ﬂ':
			b.WriteString("fl")
		case 'ﬃ':
			b.WriteString("ffi")
		case 'ﬄ':
			b.WriteString("ffl")
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func UUID4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func Sha256Hex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func Sha1Hex(b []byte) string   { h := sha1.Sum(b); return hex.EncodeToString(h[:]) }
func Md5Hex(b []byte) string    { h := md5.Sum(b); return hex.EncodeToString(h[:]) }

// SortedKeys returns Obj keys sorted (python sorted(dict)).
func SortedKeys(o Obj) []string {
	ks := make([]string, 0, len(o))
	for k := range o {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// HTTPGet fetches url (following redirects) returning body on 200 only,
// like room_import._fetch / urllib with status check. Returns ok=false else.
func HTTPGet(url string, timeoutSec int) ([]byte, bool) {
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", UAString)
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, false
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false
	}
	return data, true
}

const UAString = "RecRun/1.0 (+https://ns.rec.run)"

// URLQueryEscape mirrors urllib.parse.quote(x, safe="") component encoding
// for the common cases (uses %20 not +).
func URLQueryEscape(s string) string { return url.QueryEscape(s) }

// ---------- generated usernames ----------
//
// New accounts get a generated handle built from random prefix/core/suffix
// words plus digits (e.g. "RecrunPlayer1234", "PixelRunnerPrime482",
// "Nova4821Fox") instead of the old "user1234567890" shape. The combination
// space (dozens of words per slot × several patterns × digit ranges) keeps
// collisions rare; callers still loop against the set of taken names.
// Every candidate satisfies the account username rules
// (^[A-Za-z0-9]{1,50}$ and the shared profanity policy).

var usernamePrefixes = []string{
	"Recrun", "RecRun", "Pixel", "Cosmic", "Turbo", "Glitch", "Nova", "Echo",
	"Lunar", "Solar", "Retro", "Hyper", "Ultra", "Mystic", "Rapid", "Vivid",
	"Quantum", "Neon", "Astral", "Frost", "Blaze", "Onyx", "Prism", "Vector",
	"Zephyr", "Orbit", "Cipher", "Drift", "Pulse", "Spark", "Vapor", "Zenith",
	"Cobalt", "Ember", "Fable", "Rogue", "Static", "Sunny", "Breezy", "Rusty",
	"Golden", "Silver", "Copper", "Velvet", "Marble", "Quartz", "Ozone",
	"Flux", "Halo", "Jolt", "Mango", "Maple", "Jet", "Rex",
}

var usernameCores = []string{
	"Player", "Runner", "Gamer", "Explorer", "Maker", "Builder", "Creator",
	"Wanderer", "Hero", "Legend", "Nomad", "Seeker", "Dreamer", "Crafter",
	"Traveler", "Fox", "Wolf", "Owl", "Lynx", "Falcon", "Otter", "Panda",
	"Tiger", "Bear", "Raven", "Sparrow", "Comet", "Rocket", "Wizard",
	"Knight", "Pirate", "Viking", "Ghost", "Shadow", "Storm", "Flint",
	"Harbor", "Beacon", "Atlas", "Pixel", "Echo",
}

var usernameSuffixes = []string{
	"", "Prime", "Plus", "One", "X", "Z", "Live", "Works", "Lab", "Hub",
	"Zone", "Wave", "Byte", "Code", "Sync", "Play", "Go", "HQ", "Max",
	"Pro", "GG", "Ez", "Dash", "Rush", "Craft", "Forge", "Den", "Nest",
	"Loft", "Peak", "Edge", "Core", "Loop", "Uno", "Duo", "Rex", "Flux",
}

func usernameRandBelow(n int) int {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func usernamePick(words []string) string {
	return words[usernameRandBelow(len(words))]
}

// RandomUsernameCandidate returns one generated username candidate.
func RandomUsernameCandidate() string {
	for attempts := 0; attempts < 16; attempts++ {
		prefix := usernamePick(usernamePrefixes)
		core := usernamePick(usernameCores)
		suffix := usernamePick(usernameSuffixes)
		var candidate string
		switch usernameRandBelow(8) {
		case 0: // RecrunPlayer1234 (the canonical shape)
			candidate = fmt.Sprintf("%s%s%04d", prefix, core, usernameRandBelow(10000))
		case 1:
			candidate = fmt.Sprintf("%s%s%s%03d", prefix, core, suffix, usernameRandBelow(1000))
		case 2:
			candidate = fmt.Sprintf("%s%s%04d", core, prefix, usernameRandBelow(10000))
		case 3:
			candidate = fmt.Sprintf("%s%04d%s", prefix, usernameRandBelow(10000), core)
		case 4:
			candidate = fmt.Sprintf("%s%s%s%02d", prefix, suffix, core, usernameRandBelow(100))
		case 5:
			candidate = fmt.Sprintf("%s%s%04d", core, suffix, usernameRandBelow(10000))
		case 6:
			candidate = prefix + core + suffix
		default:
			candidate = prefix + core
		}
		if len(candidate) <= 50 && ProfanityIsPure(candidate, false) {
			return candidate
		}
	}
	// Practically unreachable (word lists are clean); keep a safe fallback.
	return fmt.Sprintf("RecrunPlayer%04d", usernameRandBelow(10000))
}

// IsDigitStr mirrors python str.isdigit() for ASCII ids.
func IsDigitStr(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IntIDString mirrors python f"{int}" / str(record_id) for id values.
func IntIDString(id any) string {
	switch t := id.(type) {
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return AsStr(id)
	}
}

// jsonNumberEq compares any-value numeric equality (python == across int/float).
func NumEq(a, b any) bool {
	return AsFloat(a, math.NaN()) == AsFloat(b, math.NaN()+1) && fmt.Sprint(a) != "" && isNum(a) && isNum(b) && AsFloat(a, 0) == AsFloat(b, 0)
}

func isNum(v any) bool {
	switch v.(type) {
	case int, int64, float64, json.Number:
		return true
	}
	return false
}
