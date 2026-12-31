package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const discCatalogueKey = "sections.json"

// The captured section metadata carries internal ids where the client shows a
// title ("Rooms_HotRooms" on the watch tabs). The ids stay in `id` /
// `sectionSubType`; only the human-facing DisplayTitle is rewritten.
var discSectionTitles = map[string]string{
	"Rooms_HotRooms":        "Hot Rooms",
	"Rooms_New":             "New",
	"Rooms_RRO":             "Rec Room Originals",
	"Rooms_ContinuePlaying": "Continue Playing",
	"Rooms_MyFavorites":     "My Favorites",
	"Rooms_FriendsPlaying":  "Friends are Playing",
	"Rooms_TopEarning":      "Top Earning",
	"Rooms_MySubscriptions": "My Subscriptions",
	"Rooms_InkShowcase":     "Ink Showcase",
	"Rooms_Featured":        "Featured",
}

// discPair / discOrderedObj preserve JSON object key order (python dicts do),
// which both the catalogue iteration and the page-source re-serialisation
// rely on.
type discPair struct {
	Key   string
	Value any
}

type discOrderedObj []discPair

func (o discOrderedObj) get(key string) (any, bool) {
	for _, p := range o {
		if p.Key == key {
			return p.Value, true
		}
	}
	return nil, false
}

func (o discOrderedObj) set(key string, value any) discOrderedObj {
	out := make(discOrderedObj, len(o))
	copy(out, o)
	for i, p := range out {
		if p.Key == key {
			out[i].Value = value
			return out
		}
	}
	return append(out, discPair{Key: key, Value: value})
}

func discParseJSON(b []byte) (any, error) {
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("invalid utf-8")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := discParseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing data")
		}
		return nil, err
	}
	return v, nil
}

func discParseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := discOrderedObj{}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyTok.(string)
				if !ok {
					return nil, fmt.Errorf("object key is not a string")
				}
				val, err := discParseValue(dec)
				if err != nil {
					return nil, err
				}
				obj = append(obj, discPair{Key: key, Value: val})
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := discParseValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected delimiter")
	default:
		return tok, nil
	}
}

// discJSONString mirrors json.dumps(..., ensure_ascii=False) string escaping.
func discJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// discEncodeJSON mirrors json.dumps(..., ensure_ascii=False,
// separators=(",", ":")) for ordered values (numbers keep their parsed
// literal; mapped titles are plain strings).
func discEncodeJSON(v any) []byte {
	var b strings.Builder
	discEncodeValue(&b, v)
	return []byte(b.String())
}

func discEncodeValue(b *strings.Builder, v any) {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		b.WriteString(discJSONString(t))
	case json.Number:
		b.WriteString(t.String())
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			discEncodeValue(b, e)
		}
		b.WriteByte(']')
	case discOrderedObj:
		b.WriteByte('{')
		for i, p := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(discJSONString(p.Key))
			b.WriteByte(':')
			discEncodeValue(b, p.Value)
		}
		b.WriteByte('}')
	case Obj:
		keys := SortedKeys(t)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(discJSONString(k))
			b.WriteByte(':')
			discEncodeValue(b, t[k])
		}
		b.WriteByte('}')
	default:
		b.Write(MarshalJSON(v))
	}
}

// discToPlain converts ordered objects to Obj (for map-shaped responses).
func discToPlain(v any) any {
	switch t := v.(type) {
	case discOrderedObj:
		o := Obj{}
		for _, p := range t {
			o[p.Key] = discToPlain(p.Value)
		}
		return o
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = discToPlain(e)
		}
		return out
	default:
		return v
	}
}

func discValuesEqual(a, b any) bool {
	switch ta := a.(type) {
	case discOrderedObj:
		tb, ok := b.(discOrderedObj)
		if !ok || len(ta) != len(tb) {
			return false
		}
		for _, p := range ta {
			bv, ok := tb.get(p.Key)
			if !ok || !discValuesEqual(p.Value, bv) {
				return false
			}
		}
		return true
	case Obj:
		tb, ok := b.(Obj)
		if !ok || len(ta) != len(tb) {
			return false
		}
		for k, va := range ta {
			vb, ok := tb[k]
			if !ok || !discValuesEqual(va, vb) {
				return false
			}
		}
		return true
	case []any:
		tb, ok := b.([]any)
		if !ok || len(ta) != len(tb) {
			return false
		}
		for i := range ta {
			if !discValuesEqual(ta[i], tb[i]) {
				return false
			}
		}
		return true
	case json.Number:
		if nb, ok := b.(json.Number); ok {
			if ta.String() == nb.String() {
				return true
			}
			fa, errA := ta.Float64()
			fb, errB := nb.Float64()
			return errA == nil && errB == nil && fa == fb
		}
		return false
	default:
		return a == b
	}
}

func discFriendlyRowOrdered(row discOrderedObj) any {
	metadata, has := row.get("displayMetadata")
	if !has {
		return row
	}
	metaStr, isStr := metadata.(string)
	if !isStr {
		return row
	}
	parsed, err := discParseJSON([]byte(metaStr))
	if err != nil {
		return row
	}
	parsedObj, isObj := parsed.(discOrderedObj)
	if !isObj {
		return row
	}
	titleVal, _ := parsedObj.get("DisplayTitle")
	title, isTitleStr := titleVal.(string)
	if !isTitleStr {
		return row
	}
	friendly, ok := discSectionTitles[title]
	if !ok || friendly == title {
		return row
	}
	updatedParsed := parsedObj.set("DisplayTitle", friendly)
	return row.set("displayMetadata", string(discEncodeJSON(updatedParsed)))
}

// discFriendlyRow is _friendly_row over a plain (map) row, used by the
// sections catalogue; the inner displayMetadata rewrite keeps key order.
func discFriendlyRow(row any) any {
	obj, isObj := row.(Obj)
	if !isObj {
		return row
	}
	metadata, has := obj["displayMetadata"]
	if !has {
		return row
	}
	metaStr, isStr := metadata.(string)
	if !isStr {
		return row
	}
	parsed, err := discParseJSON([]byte(metaStr))
	if err != nil {
		return row
	}
	parsedObj, isParsedObj := parsed.(discOrderedObj)
	if !isParsedObj {
		return row
	}
	titleVal, _ := parsedObj.get("DisplayTitle")
	title, isTitleStr := titleVal.(string)
	if !isTitleStr {
		return row
	}
	friendly, ok := discSectionTitles[title]
	if !ok || friendly == title {
		return row
	}
	updatedParsed := parsedObj.set("DisplayTitle", friendly)
	updated := CloneObj(obj)
	updated["displayMetadata"] = string(discEncodeJSON(updatedParsed))
	return updated
}

func discFriendlyRows(value any) any {
	switch t := value.(type) {
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = discFriendlyRows(item)
		}
		return out
	case discOrderedObj:
		if _, has := t.get("displayMetadata"); has {
			return discFriendlyRowOrdered(t)
		}
		out := make(discOrderedObj, len(t))
		for i, p := range t {
			out[i] = discPair{Key: p.Key, Value: discFriendlyRows(p.Value)}
		}
		return out
	default:
		return value
	}
}

func discEtag(payload []byte) string {
	return "\"" + Sha256Hex(payload) + "\""
}

func discEtagMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	normalized := etag
	if strings.HasPrefix(normalized, "W/") {
		normalized = discSliceFrom7(normalized)
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if strings.HasPrefix(candidate, "W/") {
			candidate = discSliceFrom7(candidate)
		}
		if candidate == normalized {
			return true
		}
	}
	return false
}

// discSliceFrom7 mirrors python's s[7:] (including short-string behaviour).
func discSliceFrom7(s string) string {
	if len(s) > 7 {
		return s[7:]
	}
	return ""
}

func discGetIndex(c *Ctx) {
	c.OK(Obj{"service": "discovery", "status": "ok"})
}

func discGetSectionsBulk(c *Ctx) {
	c.Header("Cache-Control", "no-cache")
	requested := map[string]bool{}
	for _, value := range c.QueryAll("id") {
		for _, part := range strings.Split(value, ",") {
			if p := strings.TrimSpace(part); p != "" {
				requested[p] = true
			}
		}
	}
	if len(requested) == 0 {
		c.OK([]any{})
		return
	}

	raw, ok := ReadStatic(discCatalogueKey)
	if !ok {
		c.Empty(404)
		return
	}
	catalogue, err := discParseJSON(raw)
	if err != nil {
		c.Empty(404)
		return
	}

	var rows []any
	switch cat := catalogue.(type) {
	case discOrderedObj:
		rows = []any{}
		for _, pair := range cat {
			if _, isObj := pair.Value.(discOrderedObj); isObj {
				row := discToPlain(pair.Value).(Obj)
				if _, hasID := row["id"]; !hasID {
					row["id"] = pair.Key
				}
				rows = append(rows, row)
			} else if arr, isArr := pair.Value.([]any); isArr {
				for _, item := range arr {
					rows = append(rows, discToPlain(item))
				}
			}
		}
	case []any:
		rows = make([]any, len(cat))
		for i, item := range cat {
			rows[i] = discToPlain(item)
		}
	default:
		c.Empty(404)
		return
	}

	result := []any{}
	for _, row := range rows {
		obj, isObj := row.(Obj)
		if !isObj {
			continue
		}
		if requested[PyStr(obj["id"])] {
			result = append(result, discFriendlyRow(row))
		}
	}
	c.OK(result)
}

func discGetSectionsPagesourceByType(c *Ctx) {
	typ := c.Param("type")
	if typ == "" || strings.Contains(typ, "..") || strings.Contains(typ, "/") || strings.Contains(typ, `\`) {
		c.Empty(404)
		return
	}

	payload, ok := ReadStatic(typ + ".json")
	if !ok {
		c.Empty(404)
		return
	}

	parsed, err := discParseJSON(payload)
	if err == nil && parsed != nil {
		friendly := discFriendlyRows(parsed)
		if !discValuesEqual(friendly, parsed) {
			payload = discEncodeJSON(friendly)
		}
	}

	tag := discEtag(payload)
	c.Header("Cache-Control", "no-cache")
	c.Header("ETag", tag)
	if ifNoneMatch := c.R.Header.Get("if-none-match"); ifNoneMatch != "" && discEtagMatches(ifNoneMatch, tag) {
		c.Empty(304)
		return
	}
	c.Data(200, payload, "application/json")
}

func registerDiscovery(r *Router) {
	r.Get("/", discGetIndex)
	r.Get("/sections/bulk", discGetSectionsBulk)
	r.Get("/sections/pagesource/{type}", discGetSectionsPagesourceByType)
}
