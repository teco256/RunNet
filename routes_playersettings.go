package main

// Port of routes/playersettings.py.

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const ps_category = "playersettings"
const ps_droppedKeyPrefix = "Growth.YIR."

var ps_droppedKeys = map[string]bool{
	"MakerPenSessionCount": true,
}

type ps_pair struct {
	Key   string
	Value string
}

var ps_defaultSettings = []ps_pair{
	{Key: "Recroom.OOBE", Value: "100"},
	{Key: "TUTORIAL_COMPLETE_MASK", Value: "0"},
	{Key: "FIRST_TIME_IN_FLAGS", Value: "0"},
}

func registerPlayersettings(r *Router) {
	r.Get("/", ps_getIndex)
	r.Get("/playersettings", ps_getPlayersettings)
	r.Put("/playersettings", ps_putPlayersettings)
	r.Delete("/playersettings", ps_deletePlayersettings)
}

// ps_stringify mirrors python _stringify: KV values are always strings.
func ps_stringify(v any) string {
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
	default:
		return AsStr(v)
	}
}

// ps_contentType mirrors python _content_type: (media, boundary) split on ";".
func ps_contentType(header string) (string, string) {
	mediaPart := header
	paramsPart := ""
	if idx := strings.Index(header, ";"); idx >= 0 {
		mediaPart = header[:idx]
		paramsPart = header[idx+1:]
	}
	media := Casefold(strings.TrimSpace(mediaPart))
	boundary := ""
	for _, parameter := range strings.Split(paramsPart, ";") {
		name := parameter
		value := ""
		hasSep := false
		if idx := strings.Index(parameter, "="); idx >= 0 {
			name = parameter[:idx]
			value = parameter[idx+1:]
			hasSep = true
		}
		if hasSep && Casefold(strings.TrimSpace(name)) == "boundary" {
			boundary = strings.Trim(strings.TrimSpace(value), "\"")
		}
	}
	return media, boundary
}

func ps_decodePart(data []byte, contentType string) string {
	if contentType != "" {
		if _, params, err := mime.ParseMediaType(contentType); err == nil {
			charset := strings.ToLower(strings.TrimSpace(params["charset"]))
			if strings.Contains(charset, "iso-8859") || strings.Contains(charset, "latin") || charset == "windows-1252" {
				runes := make([]rune, len(data))
				for i, b := range data {
					runes[i] = rune(b)
				}
				return string(runes)
			}
		}
	}
	return string(data)
}

// ps_multipartFields mirrors python _multipart_fields (email-parser based):
// empty map when there is no boundary, when the body is not multipart, or on
// any parse error.
func ps_multipartFields(raw []byte, boundary string) map[string][]string {
	fields := map[string][]string{}
	if boundary == "" {
		return fields
	}
	mr := multipart.NewReader(bytes.NewReader(raw), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return map[string][]string{}
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return map[string][]string{}
		}
		name := part.FormName()
		if name == "" {
			continue
		}
		fields[name] = append(fields[name], ps_decodePart(data, part.Header.Get("Content-Type")))
	}
	return fields
}

func ps_formFields(c *Ctx, raw []byte) map[string][]string {
	media, boundary := ps_contentType(c.R.Header.Get("Content-Type"))
	if media == "multipart/form-data" {
		return ps_multipartFields(raw, boundary)
	}
	return ParseQS(string(raw))
}

func ps_looksLikeJSON(raw []byte) bool {
	stripped := bytes.TrimLeft(raw, " \t\n\r\v\f")
	return len(stripped) > 0 && (stripped[0] == '{' || stripped[0] == '[' || stripped[0] == '"')
}

// ps_pick mirrors python _pick with the _MISSING sentinel as the found flag.
func ps_pick(item Obj, lower, upper string) (any, bool) {
	if v, ok := item[lower]; ok && v != nil {
		return v, true
	}
	if v, ok := item[upper]; ok && v != nil {
		return v, true
	}
	return nil, false
}

func ps_jsonPutPairs(raw []byte) []ps_pair {
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return []ps_pair{}
	}
	var items []any
	if arr, ok := v.([]any); ok {
		items = arr
	} else {
		items = []any{v}
	}
	pairs := []ps_pair{}
	for _, item := range items {
		obj, ok := item.(Obj)
		if !ok {
			continue
		}
		key, keyFound := ps_pick(obj, "key", "Key")
		value, valueFound := ps_pick(obj, "value", "Value")
		keyStr, keyIsStr := key.(string)
		if !keyFound || !keyIsStr || !valueFound {
			continue
		}
		pairs = append(pairs, ps_pair{Key: keyStr, Value: ps_stringify(value)})
	}
	return pairs
}

func ps_jsonDeleteKeys(raw []byte) []string {
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return []string{}
	}
	var items []any
	if arr, ok := v.([]any); ok {
		items = arr
	} else {
		items = []any{v}
	}
	keys := []string{}
	for _, item := range items {
		var key any
		var keyFound bool
		switch t := item.(type) {
		case string:
			key = t
			keyFound = true
		case Obj:
			key, keyFound = ps_pick(t, "key", "Key")
		default:
			continue
		}
		if keyFound {
			if ks, ok := key.(string); ok && ks != "" {
				keys = append(keys, ks)
			}
		}
	}
	return keys
}

func ps_putPairs(c *Ctx) []ps_pair {
	raw := c.Body()
	if len(bytes.TrimSpace(raw)) == 0 {
		return []ps_pair{}
	}
	media, _ := ps_contentType(c.R.Header.Get("Content-Type"))
	if media == "application/json" || ps_looksLikeJSON(raw) {
		return ps_jsonPutPairs(raw)
	}
	fields := ps_formFields(c, raw)
	keys := append(append([]string{}, fields["key"]...), fields["Key"]...)
	values := append(append([]string{}, fields["value"]...), fields["Value"]...)
	pairs := []ps_pair{}
	for index, key := range keys {
		value := ""
		if index < len(values) {
			value = values[index]
		}
		pairs = append(pairs, ps_pair{Key: key, Value: value})
	}
	return pairs
}

func ps_deleteKeys(c *Ctx) []string {
	raw := c.Body()
	media, _ := ps_contentType(c.R.Header.Get("Content-Type"))
	keys := []string{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if media == "application/json" || ps_looksLikeJSON(raw) {
			keys = append(keys, ps_jsonDeleteKeys(raw)...)
		} else {
			fields := ps_formFields(c, raw)
			keys = append(keys, fields["key"]...)
			keys = append(keys, fields["Key"]...)
		}
	}
	keys = append(keys, c.QueryAll("key")...)
	keys = append(keys, c.QueryAll("Key")...)
	filtered := []string{}
	for _, key := range keys {
		if key != "" {
			filtered = append(filtered, key)
		}
	}
	return filtered
}

// ps_orderedSettingsKeys returns the Settings keys in raw-file order, or nil
// when the file cannot be scanned that way (caller falls back to sorted keys).
func ps_orderedSettingsKeys(data []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil {
		return nil
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil
		}
		ks, ok := kt.(string)
		if !ok {
			return nil
		}
		if ks != "Settings" {
			var discard any
			if err := dec.Decode(&discard); err != nil {
				return nil
			}
			continue
		}
		t2, err := dec.Token()
		if err != nil {
			return nil
		}
		if d, ok := t2.(json.Delim); !ok || d != '{' {
			return nil
		}
		keys := []string{}
		seen := map[string]bool{}
		for dec.More() {
			kt2, err := dec.Token()
			if err != nil {
				return nil
			}
			k2, ok := kt2.(string)
			if !ok {
				return nil
			}
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil
			}
			if !seen[k2] {
				seen[k2] = true
				keys = append(keys, k2)
			}
		}
		return keys
	}
	return nil
}

// ps_settingsPairs mirrors python _settings, preserving stored key order.
func ps_settingsPairs(accountID int) []ps_pair {
	record := ReadRecord(ps_category, accountID)
	if record == nil {
		return []ps_pair{}
	}
	stored, ok := record["Settings"].(Obj)
	if !ok {
		return []ps_pair{}
	}
	keys := []string(nil)
	data, err := os.ReadFile(filepath.Join(DataDir, ps_category, strconv.Itoa(accountID)+".json"))
	if err == nil {
		keys = ps_orderedSettingsKeys(data)
	}
	if keys == nil {
		keys = SortedKeys(stored)
	}
	pairs := []ps_pair{}
	for _, key := range keys {
		if value, exists := stored[key]; exists {
			pairs = append(pairs, ps_pair{Key: key, Value: ps_stringify(value)})
		}
	}
	return pairs
}

// ps_persist mirrors python _persist, writing Settings keys in pair order
// (python dicts preserve insertion order; a plain Obj would sort them).
func ps_persist(accountID int, pairs []ps_pair) {
	var buf bytes.Buffer
	buf.WriteString("{\n  \"PlayerId\": ")
	buf.WriteString(strconv.Itoa(accountID))
	buf.WriteString(",\n  \"Settings\": ")
	if len(pairs) == 0 {
		buf.WriteString("{}")
	} else {
		buf.WriteString("{\n")
		for i, p := range pairs {
			if i > 0 {
				buf.WriteString(",\n")
			}
			buf.WriteString("    ")
			buf.Write(MarshalJSON(p.Key))
			buf.WriteString(": ")
			buf.Write(MarshalJSON(p.Value))
		}
		buf.WriteString("\n  }")
	}
	buf.WriteString("\n}")

	dir := filepath.Join(DataDir, ps_category)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	path := filepath.Join(dir, strconv.Itoa(accountID)+".json")
	tmp, err := os.CreateTemp(dir, "."+strconv.Itoa(accountID)+".")
	if err != nil {
		panic(err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		panic(err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		panic(err)
	}
	if err := tmp.Close(); err != nil {
		panic(err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		panic(err)
	}
}

func ps_storeable(key string) bool {
	if key == "" || strings.HasPrefix(key, ps_droppedKeyPrefix) {
		return false
	}
	return !ps_droppedKeys[key]
}

func ps_getIndex(c *Ctx) {
	c.OK(Obj{"service": "playersettings", "status": "ok"})
}

func ps_getPlayersettings(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	pairs := ps_settingsPairs(accountID)
	if len(pairs) == 0 {
		pairs = append([]ps_pair{}, ps_defaultSettings...)
		ps_persist(accountID, pairs)
	}
	out := []any{}
	for _, p := range pairs {
		out = append(out, Obj{"PlayerId": accountID, "Key": p.Key, "Value": p.Value})
	}
	c.OK(out)
}

func ps_putPlayersettings(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	updates := []ps_pair{}
	for _, p := range ps_putPairs(c) {
		if ps_storeable(p.Key) {
			updates = append(updates, p)
		}
	}
	if len(updates) == 0 {
		c.Empty(200)
		return
	}
	pairs := ps_settingsPairs(accountID)
	index := map[string]int{}
	for i, p := range pairs {
		index[p.Key] = i
	}
	changed := false
	for _, update := range updates {
		if i, exists := index[update.Key]; exists {
			if pairs[i].Value != update.Value {
				pairs[i].Value = update.Value
				changed = true
			}
		} else {
			index[update.Key] = len(pairs)
			pairs = append(pairs, update)
			changed = true
		}
	}
	if changed {
		ps_persist(accountID, pairs)
	}
	c.Empty(200)
}

func ps_deletePlayersettings(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	keys := ps_deleteKeys(c)
	pairs := ps_settingsPairs(accountID)
	keySet := map[string]bool{}
	for _, key := range keys {
		keySet[key] = true
	}
	found := false
	remaining := []ps_pair{}
	for _, p := range pairs {
		if keySet[p.Key] {
			found = true
			continue
		}
		remaining = append(remaining, p)
	}
	if !found {
		c.Empty(200)
		return
	}
	if len(remaining) > 0 {
		ps_persist(accountID, remaining)
	} else {
		DeleteRecord(ps_category, accountID)
	}
	c.Empty(200)
}
