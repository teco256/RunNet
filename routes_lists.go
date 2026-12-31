package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Port of routes/lists.py: curated lists (stored records in lists_curated,
// then static/curated-lists.json captures, then reserved/placeholder
// stand-ins) and algorithmic rows (room rankings, or the store catalog
// rows for entity types 4/5). Prefix lists_ avoids package collisions.

const (
	listsCuratedCategory  = "lists_curated"
	listsCaptureKey       = "curated-lists.json"
	listsRoomsCategory    = "rooms"
	listsSubroomsCategory = "room_subrooms"
	listsInteractions     = "room_interactions"
	listsPresenceCategory = "match_presence"
	listsDefaultType      = 1
	listsMaxEntityType    = 255
	listsStaffAccountID   = 1
	listsDefaultListImage = "DefaultRoomImage.jpg"
	listsPlaceholderImage = "DefaultListImage.jpg"
	listsPlaceholderAt    = "2026-08-24T18:44:52.438Z"
	listsEpochCreatedAt   = "1970-01-01T00:00:00.000Z"
	listsReservedPrefix   = "__"
	listsListSize         = 20
)

var listsReadKeys = []string{
	"ListId", "CreatorAccountId", "Name", "Description", "ImageName",
	"Type", "ItemIds", "Accessibility", "CreatedAt",
}

var listsCuratedRows = map[string]bool{
	"staffpicks": true,
}

var listsCategoryRowTags = map[string]string{
	"quests_algoendpoint":   "quest",
	"battle_algoendpoint":   "battle",
	"roleplay_algoendpoint": "roleplay",
	"horror_algoendpoint":   "horror",
	"hangout_algoendpoint":  "hangout",
	"casual_algoendpoint":   "casual",
	"explore_algoendpoint":  "explore",
}

// lists_cannedList is the single canned list served by
// /curatedlists/bulk regardless of the ids asked for.
func lists_cannedList() Obj {
	return Obj{
		"ListId":           17859340,
		"CreatorAccountId": 1,
		"Name":             "My List",
		"Description":      nil,
		"ImageName":        "",
		"Type":             1,
		"ItemIds":          []any{"123", "456"},
		"CreatedAt":        "2025-07-18T00:00:00Z",
	}
}

// lists_parseIntString mirrors python int(s.strip()) for a string:
// optional sign, digits, single underscores between digits. Unlike the
// helpers' AsInt, python int(str(True)) / int(str(3.0)) fail, so bools
// and floats never parse (see lists_parseInt).
func lists_parseIntString(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	idx := 0
	neg := false
	if s[0] == '+' {
		idx++
	} else if s[0] == '-' {
		neg = true
		idx++
	}
	if idx >= len(s) {
		return 0, false
	}
	digits := make([]byte, 0, len(s)-idx)
	prevDigit := false
	for i := idx; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
			prevDigit = true
			continue
		}
		if c == '_' {
			if !prevDigit || i+1 >= len(s) || s[i+1] < '0' || s[i+1] > '9' {
				return 0, false
			}
			prevDigit = false
			continue
		}
		return 0, false
	}
	if len(digits) == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(string(digits), 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	return int(n), true
}

// lists_parseInt mirrors python _parse_int: int(str(value).strip()) or
// failure. The second result reports success (python None on failure).
func lists_parseInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case string:
		return lists_parseIntString(t)
	case json.Number:
		return lists_parseIntString(t.String())
	default:
		// bool ("True"), floats ("3.0"), nil ("None"), containers: never
		// a plain integer string.
		return 0, false
	}
}

func lists_parseIntOr(v any, def int) int {
	if n, ok := lists_parseInt(v); ok {
		return n
	}
	return def
}

func lists_entityType(value any) int {
	parsed, ok := lists_parseInt(value)
	if !ok || parsed < 0 || parsed > listsMaxEntityType {
		return listsDefaultType
	}
	return parsed
}

func lists_nowISO() string {
	return IsoNoMicro(NowUTC())
}

func lists_stringList(value any) []string {
	if s, ok := value.(string); ok {
		if s != "" {
			return []string{s}
		}
		return []string{}
	}
	switch t := value.(type) {
	case []any:
		out := make([]string, len(t))
		for i, item := range t {
			out[i] = PyStr(item)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	case []Obj:
		out := make([]string, len(t))
		for i, item := range t {
			out[i] = PyStr(item)
		}
		return out
	default:
		return []string{}
	}
}

func lists_strsToAny(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

func lists_coachAccountID() int {
	raw, present := os.LookupEnv("COACH_ACCOUNT_ID")
	if !present {
		raw = "1"
	}
	if raw == "" {
		return 1
	}
	n, ok := lists_parseIntString(raw)
	if !ok {
		// python int(raw) raises ValueError, which surfaces as a 500.
		panic(fmt.Sprintf("invalid literal for int() with base 10: %q", raw))
	}
	return n
}

// lists_cascadeGet mirrors python obj.get(key, obj.get(fallback)): the
// first key present wins, even when its value is nil.
func lists_cascadeGet(rec Obj, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := rec[k]; ok {
			return v, true
		}
	}
	return nil, false
}

func lists_readDTO(record Obj) Obj {
	out := Obj{}
	for _, key := range listsReadKeys {
		if v, ok := record[key]; ok {
			out[key] = v
		}
	}
	return out
}

func lists_saveDTO(record Obj) Obj {
	out := Obj{}
	for _, key := range listsReadKeys {
		if key == "Accessibility" {
			continue
		}
		if v, ok := record[key]; ok {
			out[key] = v
		}
	}
	return out
}

func lists_wrapped(record Obj) Obj {
	return Obj{
		"Value":    lists_saveDTO(record),
		"Success":  true,
		"Error":    nil,
		"error_id": nil,
	}
}

func lists_creatorOr0(creator *int) int {
	if creator != nil && *creator != 0 {
		return *creator
	}
	return 0
}

// ---------------------------------------------------------------------------
// Curated lists
// ---------------------------------------------------------------------------

func lists_storedLists() []Obj {
	out := []Obj{}
	for _, record := range IterRecords(listsCuratedCategory) {
		if _, isStr := record["Name"].(string); isStr {
			out = append(out, record)
		}
	}
	return out
}

func lists_findStored(name string, entityType int, creator *int) Obj {
	if name == "" || creator == nil {
		return nil
	}
	wanted := Casefold(name)
	for _, record := range lists_storedLists() {
		recordName, _ := record["Name"].(string)
		if Casefold(recordName) != wanted {
			continue
		}
		if lists_parseIntOr(record["Type"], listsDefaultType) != entityType {
			continue
		}
		creatorVal, ok := lists_parseInt(record["CreatorAccountId"])
		if !ok || creatorVal != *creator {
			continue
		}
		return record
	}
	return nil
}

func lists_normalizeCapture(item Obj) Obj {
	nameRaw, _ := lists_cascadeGet(item, "Name", "name")
	name, isStr := nameRaw.(string)
	if !isStr || name == "" {
		return nil
	}
	creatorRaw, _ := lists_cascadeGet(item, "CreatorAccountId", "creatorAccountId")
	creator, creatorOK := lists_parseInt(creatorRaw)
	typeRaw, _ := lists_cascadeGet(item, "Type", "type")
	entityType, typeOK := lists_parseInt(typeRaw)
	accessibilityRaw, _ := lists_cascadeGet(item, "Accessibility", "accessibility")
	accessibility, accessibilityOK := lists_parseInt(accessibilityRaw)
	description, _ := lists_cascadeGet(item, "Description", "description")
	imageName, _ := lists_cascadeGet(item, "ImageName", "imageName")
	createdAtRaw, _ := lists_cascadeGet(item, "CreatedAt", "createdAt")
	listIDRaw, _ := lists_cascadeGet(item, "ListId", "listId")
	listID := lists_parseIntOr(listIDRaw, 0)
	itemIDsRaw, _ := lists_cascadeGet(item, "ItemIds", "itemIds")

	normalizedCreator := 0
	if creatorOK {
		normalizedCreator = creator
	}
	normalizedType := listsDefaultType
	if typeOK {
		normalizedType = entityType
	}
	var normalizedDescription any
	if description != nil {
		normalizedDescription = PyStr(description)
	}
	var normalizedImage any
	if imageName != nil {
		normalizedImage = PyStr(imageName)
	}
	createdAt := lists_nowISO()
	if Truthy(createdAtRaw) {
		createdAt = PyStr(createdAtRaw)
	}

	normalized := Obj{
		"ListId":           listID,
		"CreatorAccountId": normalizedCreator,
		"Name":             name,
		"Description":      normalizedDescription,
		"ImageName":        normalizedImage,
		"Type":             normalizedType,
		"ItemIds":          lists_strsToAny(lists_stringList(itemIDsRaw)),
		"CreatedAt":        createdAt,
	}
	if accessibilityOK {
		normalized["Accessibility"] = accessibility
	}
	return normalized
}

// lists_flattenCaptureDict rebuilds python's dict-capture flattening in
// file order (Go maps lose insertion order, so re-tokenise the raw JSON).
func lists_flattenCaptureDict(raw []byte) []any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil
	}
	flattened := []any{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil
		}
		var val any
		if err := dec.Decode(&val); err != nil {
			return nil
		}
		val = normalizeJSON(val)
		if valueObj := AsObj(val); valueObj != nil {
			copied := Obj{}
			for k, v := range valueObj {
				copied[k] = v
			}
			if _, present := copied["Name"]; !present {
				copied["Name"] = key
			}
			flattened = append(flattened, copied)
		} else {
			flattened = append(flattened, Obj{"Name": key, "ItemIds": val})
		}
	}
	return flattened
}

func lists_captures() []Obj {
	raw, ok := ReadStatic(listsCaptureKey)
	if !ok {
		return []Obj{}
	}
	data, err := DecodeJSONBytes(raw)
	if err != nil {
		return []Obj{}
	}
	if obj := AsObj(data); obj != nil {
		foundList := false
		for _, key := range []string{"lists", "Lists", "curatedLists", "curatedlists"} {
			if val, present := obj[key]; present {
				if arr := AsArr(val); arr != nil {
					data = arr
					foundList = true
					break
				}
			}
		}
		if !foundList {
			flattened := lists_flattenCaptureDict(raw)
			if flattened == nil {
				// Fallback (unreachable for a decoded object): sorted keys.
				flattened = []any{}
				for _, key := range SortedKeys(obj) {
					value := obj[key]
					if valueObj := AsObj(value); valueObj != nil {
						copied := Obj{}
						for k, v := range valueObj {
							copied[k] = v
						}
						if _, present := copied["Name"]; !present {
							copied["Name"] = key
						}
						flattened = append(flattened, copied)
					} else {
						flattened = append(flattened, Obj{"Name": key, "ItemIds": value})
					}
				}
			}
			data = flattened
		}
	}
	arr := AsArr(data)
	if arr == nil {
		return []Obj{}
	}
	out := []Obj{}
	for _, item := range arr {
		obj := AsObj(item)
		if obj == nil {
			continue
		}
		if result := lists_normalizeCapture(obj); result != nil {
			out = append(out, result)
		}
	}
	return out
}

func lists_findCapture(name string, entityType *int, creator *int) Obj {
	captures := lists_captures()
	wanted := Casefold(name)
	byName := []Obj{}
	for _, item := range captures {
		itemName, _ := item["Name"].(string)
		if Casefold(itemName) == wanted {
			byName = append(byName, item)
		}
	}
	if entityType != nil && creator != nil {
		for _, item := range byName {
			if lists_parseIntOr(item["Type"], listsDefaultType) == *entityType &&
				lists_parseIntOr(item["CreatorAccountId"], 0) == *creator {
				return item
			}
		}
	}
	if entityType != nil {
		for _, item := range byName {
			if lists_parseIntOr(item["Type"], listsDefaultType) == *entityType {
				return item
			}
		}
	}
	if len(byName) > 0 {
		return byName[0]
	}
	return nil
}

func lists_defaultCapture(entityType int) Obj {
	for _, item := range lists_captures() {
		if lists_parseIntOr(item["Type"], listsDefaultType) == entityType {
			return item
		}
	}
	return nil
}

func lists_emptyReservedList(name string, entityType int, creator *int) Obj {
	return Obj{
		"ListId":           0,
		"CreatorAccountId": lists_creatorOr0(creator),
		"Name":             name,
		"Description":      nil,
		"ImageName":        listsDefaultListImage,
		"Type":             entityType,
		"ItemIds":          []any{},
		"Accessibility":    1,
		"CreatedAt":        listsEpochCreatedAt,
	}
}

func lists_placeholderList(name string, entityType int, creator *int) Obj {
	return Obj{
		"ListId":           1,
		"CreatorAccountId": lists_creatorOr0(creator),
		"Name":             name,
		"Description":      nil,
		"ImageName":        listsPlaceholderImage,
		"Type":             entityType,
		"ItemIds":          []any{},
		"Accessibility":    0,
		"CreatedAt":        listsPlaceholderAt,
	}
}

func lists_isReserved(name string) bool {
	return strings.HasPrefix(name, listsReservedPrefix)
}

// lists_formFields mirrors _form_fields: urlencoded/multipart form fields
// when the media type says "form", else a lenient JSON object, else
// parse_qs on the raw body. Values are python str() of the raw values.
func lists_formFields(c *Ctx) map[string]string {
	raw := c.Body()
	media := strings.ToLower(c.R.Header.Get("Content-Type"))
	fields := map[string]string{}
	if strings.Contains(media, "form") {
		// Starlette FormData.items() yields unique keys with the first
		// value, so the first occurrence of a field wins here.
		if strings.Contains(media, "multipart/form-data") {
			for _, u := range c.AllUploads() {
				if _, seen := fields[u.Name]; seen {
					continue
				}
				if u.Filename == "" {
					fields[u.Name] = string(u.Data)
				} else {
					// python str(UploadFile) is a repr, never a plain
					// integer/value the caller parses successfully.
					fields[u.Name] = "<starlette.datastructures.UploadFile>"
				}
			}
		} else {
			vals, _ := url.ParseQuery(string(raw))
			for key, vs := range vals {
				if len(vs) > 0 {
					fields[key] = vs[0]
				}
			}
		}
	}
	if len(fields) == 0 && len(bytes.TrimSpace(raw)) > 0 {
		trimmed := bytes.TrimSpace(raw)
		if strings.Contains(media, "json") || trimmed[0] == '{' || trimmed[0] == '[' {
			if v, err := DecodeJSONBytes(raw); err == nil {
				if obj := AsObj(v); obj != nil {
					for key, value := range obj {
						if value != nil {
							fields[key] = PyStr(value)
						}
					}
				}
			}
		}
		if len(fields) == 0 {
			vals, _ := url.ParseQuery(string(raw))
			for key, vs := range vals {
				if len(vs) > 0 {
					fields[key] = vs[0]
				}
			}
		}
	}
	return fields
}

// ---------------------------------------------------------------------------
// Algorithmic rows: room feeds (read-only views of the room service)
// ---------------------------------------------------------------------------

func lists_roomRecords() []Obj {
	out := []Obj{}
	for _, record := range IterRecords(listsRoomsCategory) {
		if _, present := record["RoomId"]; present {
			out = append(out, record)
		}
	}
	return out
}

func lists_intField(record Obj, key string) int {
	return lists_parseIntOr(record[key], 0)
}

func lists_isCoach(room Obj) bool {
	if Truthy(room["IsRRO"]) {
		return true
	}
	coach := lists_coachAccountID()
	return coach > 0 && lists_intField(room, "CreatorAccountId") == coach
}

func lists_roomListable(room Obj) bool {
	return lists_intField(room, "Accessibility") == 1 &&
		!Truthy(room["IsDorm"]) &&
		!Truthy(room["ExcludeFromLists"])
}

// lists_iterAny mimics python iteration over a record field for the
// shapes room records carry (list of tags/objects, string, mapping).
func lists_iterAny(value any) []any {
	if !Truthy(value) {
		return nil
	}
	switch t := value.(type) {
	case []any:
		return t
	case []string:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out
	case []Obj:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out
	case Obj:
		keys := SortedKeys(t)
		out := make([]any, len(keys))
		for i, k := range keys {
			out[i] = k
		}
		return out
	case string:
		out := make([]any, 0, len(t))
		for _, r := range t {
			out = append(out, string(r))
		}
		return out
	default:
		return nil
	}
}

func lists_roomTagged(room Obj, wanted string) bool {
	want := strings.TrimLeft(Casefold(wanted), "#")
	for _, item := range lists_iterAny(room["Tags"]) {
		var tagRaw any
		if obj := AsObj(item); obj != nil {
			tagRaw = obj["Tag"]
		} else {
			tagRaw = item
		}
		tagStr := ""
		if Truthy(tagRaw) {
			tagStr = PyStr(tagRaw)
		}
		if strings.TrimLeft(Casefold(tagStr), "#") == want {
			return true
		}
	}
	return false
}

func lists_hotScore(room Obj) int {
	statsRaw := room["Stats"]
	if !Truthy(statsRaw) {
		return 0
	}
	stats := AsObj(statsRaw)
	if stats == nil {
		return 0
	}
	return lists_intField(stats, "VisitCount") +
		2*lists_intField(stats, "FavoriteCount") +
		3*lists_intField(stats, "CheerCount")
}

func lists_live(record Obj) bool {
	expires, _ := lists_cascadeGet(record, "ExpiresAt", "expiresAt")
	if expires == nil {
		return true
	}
	switch expires.(type) {
	case int, int64, uint64, float64, json.Number, bool:
		return AsFloat(expires, 0) > float64(NowUTC().UnixNano())/1e9
	}
	s := strings.ReplaceAll(PyStr(expires), "Z", "+00:00")
	if moment, ok := ParseISO(s); ok {
		return moment.After(NowUTC())
	}
	return true
}

func lists_playersByRoom() map[int]int {
	counts := map[int]int{}
	for _, record := range IterRecords(listsPresenceCategory) {
		if !lists_live(record) {
			continue
		}
		if record["RoomInstanceId"] == nil || record["RoomId"] == nil {
			continue
		}
		roomID, ok := lists_parseInt(record["RoomId"])
		if !ok {
			continue
		}
		counts[roomID]++
	}
	return counts
}

func lists_createdAt(room Obj) float64 {
	value, _ := lists_cascadeGet(room, "CreatedAt", "createdAt")
	s, isStr := value.(string)
	if !isStr {
		return 0
	}
	moment, ok := ParseISO(strings.ReplaceAll(s, "Z", "+00:00"))
	if !ok {
		return 0
	}
	return float64(moment.Unix()) + float64(moment.Nanosecond())/1e9
}

func lists_latestPublished() map[int]float64 {
	latest := map[int]float64{}
	for _, subroom := range IterRecords(listsSubroomsCategory) {
		save := AsObj(subroom["CurrentSave"])
		if save == nil {
			continue
		}
		createdRaw, _ := lists_cascadeGet(save, "CreatedAt", "createdAt")
		created, isStr := createdRaw.(string)
		if !isStr {
			continue
		}
		moment, ok := ParseISO(strings.ReplaceAll(created, "Z", "+00:00"))
		if !ok {
			continue
		}
		stamp := float64(moment.Unix()) + float64(moment.Nanosecond())/1e9
		roomID, ok := lists_parseInt(subroom["RoomId"])
		if !ok {
			continue
		}
		current := latest[roomID]
		if stamp > current {
			latest[roomID] = stamp
		}
	}
	return latest
}

func lists_limitRooms(rooms []Obj, limit int) []Obj {
	if limit < 0 {
		limit = 0
	}
	if len(rooms) > limit {
		return rooms[:limit]
	}
	return rooms
}

func lists_hotRooms(tag string, limit int) []Obj {
	want := Casefold(strings.TrimSpace(tag))
	rooms := []Obj{}
	for _, room := range lists_roomRecords() {
		if lists_roomListable(room) {
			rooms = append(rooms, room)
		}
	}
	if want == "community" {
		filtered := []Obj{}
		for _, room := range rooms {
			if !lists_isCoach(room) {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	} else if want != "" {
		filtered := []Obj{}
		for _, room := range rooms {
			if lists_roomTagged(room, want) {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	players := lists_playersByRoom()
	sort.SliceStable(rooms, func(i, j int) bool {
		ri := lists_intField(rooms[i], "RoomId")
		rj := lists_intField(rooms[j], "RoomId")
		if players[ri] != players[rj] {
			return players[ri] > players[rj]
		}
		hi := lists_hotScore(rooms[i])
		hj := lists_hotScore(rooms[j])
		if hi != hj {
			return hi > hj
		}
		return ri < rj
	})
	return lists_limitRooms(rooms, limit)
}

func lists_trendingRooms(limit int) []Obj {
	rooms := []Obj{}
	players := lists_playersByRoom()
	for _, room := range lists_roomRecords() {
		if lists_roomListable(room) && players[lists_intField(room, "RoomId")] > 0 {
			rooms = append(rooms, room)
		}
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		ri := lists_intField(rooms[i], "RoomId")
		rj := lists_intField(rooms[j], "RoomId")
		if players[ri] != players[rj] {
			return players[ri] > players[rj]
		}
		hi := lists_hotScore(rooms[i])
		hj := lists_hotScore(rooms[j])
		if hi != hj {
			return hi > hj
		}
		return ri < rj
	})
	return lists_limitRooms(rooms, limit)
}

func lists_recentlyUpdatedRooms(limit int) []Obj {
	rooms := []Obj{}
	for _, room := range lists_roomRecords() {
		if lists_roomListable(room) && !lists_isCoach(room) {
			rooms = append(rooms, room)
		}
	}
	published := lists_latestPublished()
	stampOf := func(room Obj) float64 {
		if stamp, ok := published[lists_intField(room, "RoomId")]; ok && stamp != 0 {
			return stamp
		}
		return lists_createdAt(room)
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		si := stampOf(rooms[i])
		sj := stampOf(rooms[j])
		if si != sj {
			return si > sj
		}
		return lists_intField(rooms[i], "RoomId") > lists_intField(rooms[j], "RoomId")
	})
	return lists_limitRooms(rooms, limit)
}

func lists_newRooms(limit int) []Obj {
	rooms := []Obj{}
	for _, room := range lists_roomRecords() {
		if lists_roomListable(room) && !lists_isCoach(room) {
			rooms = append(rooms, room)
		}
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		ci := lists_createdAt(rooms[i])
		cj := lists_createdAt(rooms[j])
		if ci != cj {
			return ci > cj
		}
		return lists_intField(rooms[i], "RoomId") > lists_intField(rooms[j], "RoomId")
	})
	return lists_limitRooms(rooms, limit)
}

func lists_byID(roomID any) Obj {
	wanted, ok := lists_parseInt(roomID)
	if !ok {
		return nil
	}
	for _, room := range lists_roomRecords() {
		if lists_intField(room, "RoomId") == wanted {
			return room
		}
	}
	return nil
}

func lists_recentlyVisitedRooms(accountID int, limit int) []Obj {
	type entry struct {
		visited string
		room    Obj
	}
	entries := []entry{}
	for _, record := range IterRecords(listsInteractions) {
		visitedAccount, ok := lists_parseInt(record["AccountId"])
		if !ok || visitedAccount != accountID {
			continue
		}
		visited := record["LastVisitedAt"]
		if !Truthy(visited) {
			continue
		}
		if room := lists_byID(record["RoomId"]); room != nil {
			entries = append(entries, entry{visited: PyStr(visited), room: room})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].visited > entries[j].visited
	})
	rooms := make([]Obj, 0, len(entries))
	for _, e := range entries {
		rooms = append(rooms, e.room)
	}
	return lists_limitRooms(rooms, limit)
}

func lists_roomIDs(rooms []Obj) []string {
	out := make([]string, len(rooms))
	for i, room := range rooms {
		out[i] = PyStr(room["RoomId"])
	}
	return out
}

func lists_rowIDs(key string, entityType int, c *Ctx) []string {
	if entityType == 5 {
		return CustomItemRow(key)
	}
	if entityType == 4 {
		return PurchasableRow(key)
	}

	if key == "recentlyvisited" {
		accountID, _, ok := c.Auth()
		if !ok {
			return []string{}
		}
		return lists_roomIDs(lists_recentlyVisitedRooms(accountID, listsListSize))
	}

	if listsCuratedRows[key] {
		staffID := listsStaffAccountID
		coachList := lists_findStored(key, entityType, &staffID)
		if coachList != nil {
			return lists_stringList(coachList["ItemIds"])
		}
		if key == "staffpicks" {
			return lists_roomIDs(lists_hotRooms("", listsListSize))
		}
		return []string{}
	}

	if key == "foryou" || key == "newforyou" {
		return lists_roomIDs(lists_hotRooms("", listsListSize))
	}
	if key == "rising" {
		return lists_roomIDs(lists_trendingRooms(listsListSize))
	}
	if key == "hotlist" {
		return lists_roomIDs(lists_hotRooms("community", listsListSize))
	}
	if key == "activenow" {
		return lists_roomIDs(lists_trendingRooms(listsListSize))
	}
	if key == "recentlyupdated" {
		return lists_roomIDs(lists_recentlyUpdatedRooms(listsListSize))
	}
	if key == "new" {
		return lists_roomIDs(lists_newRooms(listsListSize))
	}
	if tag, ok := listsCategoryRowTags[key]; ok {
		return lists_roomIDs(lists_hotRooms(tag, listsListSize))
	}

	return []string{}
}

// ---------------------------------------------------------------------------
// Routes (static paths first)
// ---------------------------------------------------------------------------

func registerLists(r *Router) {
	r.Get("/", listsGetIndex)
	r.Get("/curatedlists/bulk", listsGetCuratedlistsBulk)
	r.Get("/curatedlists", listsGetCuratedlists)
	r.Put("/curatedlists/{name}/items/{itemId}/createlistifneeded", listsPutCuratedlistItem)
	r.Delete("/curatedlists/{listId}/items/{itemId}", listsDeleteCuratedlistItem)
	r.Get("/algorithmiclists/{list}", listsGetAlgorithmiclists)
	r.Post("/contextualfeatures", listsPostContextualfeatures)
}

func listsGetIndex(c *Ctx) {
	c.Text(200, "hello, world!")
}

func listsGetCuratedlistsBulk(c *Ctx) {
	c.OK([]any{lists_cannedList()})
}

func listsGetCuratedlists(c *Ctx) {
	creatorVal, creatorOK := lists_parseInt(c.Query("creatorAccountId"))
	var creator *int
	if creatorOK {
		v := creatorVal
		creator = &v
	}
	parsedType, hasType := lists_parseInt(c.Query("type"))
	lookupType := listsDefaultType
	if hasType {
		lookupType = parsedType
	}
	echoType := 0
	if hasType {
		echoType = parsedType
	}
	listName := c.Query("name")

	var listRecord Obj
	if listName != "" {
		if hasType {
			listRecord = lists_findStored(listName, lookupType, creator)
		}
		if listRecord == nil {
			var typePtr *int
			if hasType {
				v := parsedType
				typePtr = &v
			}
			listRecord = lists_findCapture(listName, typePtr, creator)
		}
		if listRecord == nil && lists_isReserved(listName) {
			c.OK(lists_emptyReservedList(listName, echoType, creator))
			return
		}
		if listRecord == nil && !lists_isReserved(listName) {
			c.OK(lists_placeholderList(listName, echoType, creator))
			return
		}
	} else if hasType {
		listRecord = lists_defaultCapture(parsedType)
	}

	if listRecord != nil {
		c.OK(lists_readDTO(listRecord))
	} else {
		c.OK(lists_placeholderList("", echoType, creator))
	}
}

func listsPutCuratedlistItem(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	name := c.Param("name")
	itemID := c.Param("itemId")

	fields := lists_formFields(c)
	entityType := listsDefaultType
	if parsed, parsedOK := lists_parseInt(fields["type"]); parsedOK {
		entityType = parsed
	}
	accessibility := 0
	if parsed, parsedOK := lists_parseInt(fields["accessibility"]); parsedOK {
		accessibility = parsed
	}

	record := lists_findStored(name, entityType, &accountID)
	if record == nil {
		record = Obj{
			"ListId":           NextNumericID1(listsCuratedCategory),
			"CreatorAccountId": accountID,
			"Name":             name,
			"Description":      nil,
			"ImageName":        listsDefaultListImage,
			"Type":             entityType,
			"ItemIds":          []any{},
			"Accessibility":    accessibility,
			"CreatedAt":        lists_nowISO(),
		}
	}
	itemIDs := lists_stringList(record["ItemIds"])
	if !StrArrContains(itemIDs, itemID) {
		itemIDs = append(itemIDs, itemID)
	}
	record["ItemIds"] = lists_strsToAny(itemIDs)
	WriteRecord(listsCuratedCategory, record["ListId"], record)
	c.OK(lists_wrapped(record))
}

func listsDeleteCuratedlistItem(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	listID, parseOK := lists_parseInt(c.Param("listId"))
	if !parseOK {
		c.Empty(404)
		return
	}
	record := ReadRecord(listsCuratedCategory, listID)
	if record == nil {
		c.Empty(404)
		return
	}
	creatorVal, creatorOK := lists_parseInt(record["CreatorAccountId"])
	if !creatorOK || creatorVal != accountID {
		c.Empty(403)
		return
	}
	itemID := c.Param("itemId")
	itemIDs := []string{}
	for _, item := range lists_stringList(record["ItemIds"]) {
		if item != itemID {
			itemIDs = append(itemIDs, item)
		}
	}
	record["ItemIds"] = lists_strsToAny(itemIDs)
	WriteRecord(listsCuratedCategory, listID, record)
	c.OK(lists_wrapped(record))
}

func listsGetAlgorithmiclists(c *Ctx) {
	entityType := lists_entityType(c.Query("type"))
	slug := Casefold(c.Param("list"))
	ids := lists_rowIDs(slug, entityType, c)
	entities := make([]any, 0, len(ids))
	for _, value := range ids {
		entities = append(entities, Obj{"Id": PyStr(value), "Context": nil})
	}
	c.OK(Obj{"Type": entityType, "Entities": entities})
}

func listsPostContextualfeatures(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	_ = c.Body() // acknowledgement only; the context is not stored
	c.OK(Obj{"success": true, "error_id": nil, "error": nil})
}
