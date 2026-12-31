package main

// Port of routes/api.py lines 1-2273 (chunk A): config/versioncheck,
// sanitize, relationships, messages, reputation/cheer, progression,
// outfits, PlayerReporting/votes/kicks, warnings, cross-reports, avatar
// gift + roomkey/quickplay/filters helpers, iam channels, photo tagging.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- constants (api.py 53-67, 523-553, 1566-1575, 2221, 2269-2271) ----------

const apiVersionsAsset = "versions.json"

var apiDefaultSupportedBuilds = []string{"20230414", "20250718", "20230616", "20231207", "20250424", "20260323"}

var apiDefaultRolloutBuilds = []string{"20260323"}

const apiMinPlayerItemPrice = 100
const apiMaxPlayerItemPrice = 1000
const apiMaxInventionPrice = 1000

const apiCategoryRelationships = "api_relationships"
const apiCategoryMessages = "api_messages"
const apiCategoryReputation = "api_reputation"
const apiCategoryProgression = "api_progression"
const apiCategoryOutfits = "outfits"
const apiCategoryReports = "api_reports"
const apiCategoryWarnings = "api_warnings"
const apiCategoryRoomVotes = "api_room_votes"
const apiCategoryVoteThrottle = "api_room_vote_throttle"
const apiCategoryPresence = "match_presence"
const apiCategoryRooms = "rooms"
const apiCategoryDorms = "room_dorms"

var apiMaxNotifications = func() int {
	v := os.Getenv("MAX_NOTIFICATIONS_PER_PLAYER")
	if v == "" {
		return 100
	}
	return AsInt(v, 100)
}()

var apiAllowedMessageTypes = map[int]bool{1: true, 2: true, 10: true, 11: true, 30: true, 41: true}

var apiCheerCategories = map[int]string{
	0:  "CheerGeneral",
	10: "CheerHelpful",
	20: "CheerSportsman",
	30: "CheerGreatHost",
	40: "CheerCreative",
}

const apiRoleModerator = 20
const apiRoleCoowner = 30
const apiRoleCreator = 255
const apiVoteWindowSeconds = 60
const apiVoteCallCooldownSeconds = 300
const apiCheerWindowSeconds = 86400
const apiPermanentBanSeconds = 2147483647

var apiChatCategoryNames = map[string]int{
	"Discriminatory": 102,
	"Hate":           102,
	"SexualContent":  101,
	"Sexual content": 101,
	"Griefing":       103,
	"GameConduct":    6,
	"Game conduct":   6,
}

const apiVoteKickCategory = 10

const apiPhotoTagSettingKey = "PlayerPhotoTaggingSetting"

const apiCustomItems = "customavataritems"
const apiCustomItemOutfitType = 105
const apiMaxImageBytes = 10 * 1024 * 1024

// ---------- request helpers (api.py 75-218) ----------

func apiBearerClaims(c *Ctx) Obj {
	header := c.R.Header.Get("Authorization")
	idx := strings.Index(header, " ")
	if idx < 0 {
		return nil
	}
	scheme := header[:idx]
	token := strings.TrimSpace(header[idx+1:])
	if !strings.EqualFold(scheme, "bearer") || token == "" {
		return nil
	}
	return DecodeJWT(token)
}

func apiClaimVersion(claims Obj) string {
	if len(claims) == 0 {
		return ""
	}
	var value any
	if recRoom, ok := claims["rn"].(Obj); ok {
		value = recRoom["ver"]
	} else if v, present := claims["rn.ver"]; present {
		value = v
	} else if s, ok := claims["rn"].(string); ok {
		value = s
	}
	if value == nil || value == "" {
		value = claims["ver"]
	}
	if value == nil {
		return ""
	}
	return strings.TrimSpace(PyStr(value))
}

func apiAccountId(claims Obj) int {
	if claims == nil {
		return 0
	}
	v, present := claims["sub"]
	if !present {
		return 0
	}
	return AsInt(v, 0)
}

func apiStudioCredential(claims Obj) bool {
	if claims == nil {
		return false
	}
	if recRoom, ok := claims["rn"].(Obj); ok {
		if b, ok := recRoom["studio"].(bool); ok && b {
			return true
		}
	}
	var candidates []string
	for _, key := range []string{"client_id", "clientId", "cid", "aud", "azp", "scope"} {
		v, present := claims[key]
		if !present || v == nil {
			continue
		}
		switch t := v.(type) {
		case []any:
			for _, item := range t {
				candidates = append(candidates, PyStr(item))
			}
		case []string:
			candidates = append(candidates, t...)
		default:
			candidates = append(candidates, PyStr(v))
		}
	}
	for _, item := range candidates {
		if strings.Contains(Casefold(item), "recroom.studio") || strings.Contains(Casefold(item), "studio") {
			return true
		}
	}
	return false
}

func apiJsonObject(c *Ctx) Obj {
	v, err := c.JSONBody()
	if err != nil {
		return Obj{}
	}
	if o, ok := v.(Obj); ok {
		return o
	}
	return Obj{}
}

func apiContentType(header string) (string, string) {
	parts := strings.Split(header, ";")
	media := ""
	if len(parts) > 0 {
		media = parts[0]
	}
	boundary := ""
	for _, parameter := range parts[1:] {
		eq := strings.Index(parameter, "=")
		if eq < 0 {
			continue
		}
		name := strings.TrimSpace(parameter[:eq])
		value := parameter[eq+1:]
		if Casefold(name) == "boundary" {
			boundary = strings.Trim(strings.TrimSpace(value), "\"")
		}
	}
	return Casefold(strings.TrimSpace(media)), boundary
}

func apiMultipartFields(raw []byte, boundary string) map[string][]string {
	fields := map[string][]string{}
	if boundary == "" {
		return fields
	}
	mr := multipart.NewReader(bytes.NewReader(raw), boundary)
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		name := part.FormName()
		if name == "" {
			part.Close()
			continue
		}
		payload, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			break
		}
		fields[name] = append(fields[name], string(payload))
	}
	return fields
}

func apiFormFields(c *Ctx) map[string][]string {
	raw := c.Body()
	media, boundary := apiContentType(c.R.Header.Get("Content-Type"))
	if media == "multipart/form-data" {
		return apiMultipartFields(raw, boundary)
	}
	vals, _ := url.ParseQuery(string(raw))
	out := make(map[string][]string, len(vals))
	for k, v := range vals {
		out[k] = v
	}
	return out
}

func apiMultipartParts(raw []byte, boundary string) map[string][][]byte {
	parts := map[string][][]byte{}
	if boundary == "" {
		return parts
	}
	mr := multipart.NewReader(bytes.NewReader(raw), boundary)
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		name := part.FormName()
		if name == "" {
			part.Close()
			continue
		}
		payload, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			break
		}
		parts[name] = append(parts[name], payload)
	}
	return parts
}

func apiRequestParts(c *Ctx) map[string][][]byte {
	raw := c.Body()
	media, boundary := apiContentType(c.R.Header.Get("Content-Type"))
	if media == "multipart/form-data" {
		return apiMultipartParts(raw, boundary)
	}
	out := map[string][][]byte{}
	for key, values := range apiFormFields(c) {
		for _, v := range values {
			out[key] = append(out[key], []byte(v))
		}
	}
	return out
}

func apiImageExtension(payload []byte) (string, bool) {
	if bytes.HasPrefix(payload, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "png", true
	}
	if bytes.HasPrefix(payload, []byte{0xff, 0xd8, 0xff}) {
		return "jpeg", true
	}
	return "", false
}

// ---------- static assets and version selection (api.py 226-321) ----------

func apiStaticJson(name string, defValue any) any {
	raw, ok := ReadStatic("api/" + name)
	if !ok {
		return defValue
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return defValue
	}
	return v
}

func apiShareBaseUrl() string {
	configured := ""
	for _, key := range []string{"BASE_URL", "PUBLIC_BASE_URL", "WWW_BASE_URL", "BASE_DOMAIN"} {
		if v := os.Getenv(key); v != "" {
			configured = v
			break
		}
	}
	if configured == "" {
		configured = "http://localhost:8000"
	}
	configured = strings.TrimSpace(configured)
	if !strings.Contains(configured, "://") {
		configured = "https://" + configured
	}
	return strings.TrimRight(configured, "/") + "/share"
}

func apiGameBuild(value any) (string, bool) {
	if value == nil {
		return "", false
	}
	text := strings.TrimSpace(PyStr(value))
	if text == "" {
		return "", false
	}
	return strings.SplitN(text, ".", 2)[0], true
}

func apiVersionsConfig() Obj {
	raw, ok := ReadStatic(apiVersionsAsset)
	if ok && len(raw) > 0 {
		v, err := DecodeJSONBytes(raw)
		if err == nil {
			if o, isObj := v.(Obj); isObj {
				return o
			}
		}
	}
	return Obj{}
}

func apiConfiguredBuilds(key string, def []string) []string {
	configured := apiVersionsConfig()[key]
	arr, isList := configured.([]any)
	if !isList {
		return def
	}
	if len(arr) == 1 && (Casefold(strings.TrimSpace(PyStr(arr[0]))) == "off" || Casefold(strings.TrimSpace(PyStr(arr[0]))) == "none") {
		return []string{}
	}
	builds := []string{}
	for _, item := range arr {
		build, ok := apiGameBuild(item)
		if !ok {
			continue
		}
		found := false
		for _, b := range builds {
			if b == build {
				found = true
				break
			}
		}
		if !found {
			builds = append(builds, build)
		}
	}
	return builds
}

func apiRolloutBuilds() []string {
	return apiConfiguredBuilds("rollout", apiDefaultRolloutBuilds)
}

func apiSupportedBuilds() []string {
	supported := []string{}
	supported = append(supported, apiConfiguredBuilds("supported", apiDefaultSupportedBuilds)...)
	for _, build := range apiRolloutBuilds() {
		found := false
		for _, b := range supported {
			if b == build {
				found = true
				break
			}
		}
		if !found {
			supported = append(supported, build)
		}
	}
	return supported
}

func apiIsSupportedVersion(value any) bool {
	build, ok := apiGameBuild(value)
	if !ok {
		return false
	}
	for _, b := range apiSupportedBuilds() {
		if b == build {
			return true
		}
	}
	return false
}

func apiVersionTuple(value string) []int {
	parts := []int{}
	re := regexp.MustCompile(`[._-]`)
	for _, part := range re.Split(strings.TrimSpace(value), -1) {
		if !IsDigitStr(part) {
			break
		}
		n, _ := strconv.Atoi(part)
		parts = append(parts, n)
	}
	return parts
}

func apiBulkEnvelope(values []any, errVal any, success bool) Obj {
	var val any
	if values != nil {
		val = Obj{"ArePure": values}
	}
	return Obj{"Success": success, "Error": errVal, "Value": val}
}

// ---------- shared state helpers (api.py 556-1020) ----------

func apiAsInt(value any, def int) int {
	return AsInt(value, def)
}

func apiParseInt(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	s := strings.TrimSpace(PyStr(value))
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

func apiAsBool(value any) bool {
	if b, ok := value.(bool); ok {
		return b
	}
	s := ""
	if Truthy(value) {
		s = PyStr(value)
	}
	switch Casefold(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func apiNowIso() string {
	return IsoNoMicro(NowUTC())
}

func apiJsonAny(c *Ctx) any {
	v, err := c.JSONBody()
	if err != nil {
		return nil
	}
	return v
}

func apiFirst(fields map[string][]string, names ...string) (string, bool) {
	for _, name := range names {
		values, present := fields[name]
		if present && len(values) > 0 {
			return values[0], true
		}
	}
	return "", false
}

// apiFirstAny is a local helper: first present form value as any, nil when absent.
func apiFirstAny(fields map[string][]string, names ...string) any {
	for _, name := range names {
		values, present := fields[name]
		if present && len(values) > 0 {
			return values[0]
		}
	}
	return nil
}

func apiIdsFromValues(values []string) []int {
	result := []int{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if parsed, ok := apiParseInt(part); ok {
				result = append(result, parsed)
			}
		}
	}
	return result
}

func apiQueryTarget(c *Ctx) (int, bool) {
	for _, name := range []string{"id", "playerId"} {
		if parsed, ok := apiParseInt(c.Query(name)); ok {
			return parsed, true
		}
	}
	return 0, false
}

func apiHubFailure() bool {
	switch Casefold(strings.TrimSpace(os.Getenv("API_NOTIFICATION_HUB_FAILURE"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func apiLowerEnvelope(success bool, errStr string) Obj {
	return Obj{"success": success, "error": errStr}
}

func apiUpperEnvelope(success bool, message any) Obj {
	return Obj{"Success": success, "Message": message}
}

func apiStaff(claims Obj) bool {
	return HasRole(claims, "moderator") || HasRole(claims, "developer")
}

// apiSortedNumericKeys is a local helper: Obj keys sorted by _as_int(key).
func apiSortedNumericKeys(o Obj) []string {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ai := apiAsInt(keys[i], 0)
		aj := apiAsInt(keys[j], 0)
		if ai != aj {
			return ai < aj
		}
		return keys[i] < keys[j]
	})
	return keys
}

func apiNormalizeRelationshipRecord(stored any) Obj {
	if arr, ok := stored.([]any); ok {
		rows := Obj{}
		for _, elem := range arr {
			row, isObj := elem.(Obj)
			if !isObj {
				continue
			}
			var pidVal any
			if v, present := row["PlayerID"]; present {
				pidVal = v
			} else {
				pidVal = row["PlayerId"]
			}
			if pid, ok := apiParseInt(pidVal); ok {
				rows[strconv.Itoa(pid)] = CloneObj(row)
			}
		}
		return rows
	}
	storedObj, ok := stored.(Obj)
	if !ok {
		return Obj{}
	}
	for _, wrapper := range []string{"Relationships", "relationships"} {
		inner, present := storedObj[wrapper]
		if !present {
			continue
		}
		if _, isObj := inner.(Obj); isObj {
			return apiNormalizeRelationshipRecord(inner)
		}
		if _, isArr := inner.([]any); isArr {
			return apiNormalizeRelationshipRecord(inner)
		}
	}
	result := Obj{}
	for key, row := range storedObj {
		if o, isObj := row.(Obj); isObj {
			result[key] = CloneObj(o)
		}
	}
	return result
}

func apiRelationshipStore(accountID int) Obj {
	return apiNormalizeRelationshipRecord(ReadRecord(apiCategoryRelationships, accountID))
}

func apiRelationshipView(accountID int) Obj {
	merged := Obj{}
	for key, row := range apiRelationshipStore(accountID) {
		if o, ok := row.(Obj); ok {
			merged[key] = CloneObj(o)
		}
	}
	mirrored := map[int]int{1: 2, 2: 1, 3: 3}
	for _, item := range IterRecordItems(apiCategoryRelationships) {
		otherID, ok := apiParseInt(item.ID)
		if !ok || otherID == accountID {
			continue
		}
		rowRaw, present := apiNormalizeRelationshipRecord(item.Record)[strconv.Itoa(accountID)]
		if !present {
			continue
		}
		row, isObj := rowRaw.(Obj)
		if !isObj {
			continue
		}
		mirrorType, found := mirrored[apiAsInt(row["RelationshipType"], 0)]
		if !found {
			continue
		}
		existing, _ := merged[strconv.Itoa(otherID)].(Obj)
		if apiAsInt(existing["RelationshipType"], 0) != 0 {
			continue
		}
		merged[strconv.Itoa(otherID)] = Obj{
			"PlayerID":         otherID,
			"RelationshipType": mirrorType,
			"Favorited":        apiAsInt(existing["Favorited"], 0),
			"Ignored":          apiAsInt(existing["Ignored"], 0),
			"Muted":            apiAsInt(existing["Muted"], 0),
		}
	}
	return merged
}

func apiSaveRelationshipStore(accountID int, store Obj) {
	WriteRecord(apiCategoryRelationships, accountID, store)
}

func apiRelationshipProjection(store Obj, targetID int) Obj {
	row, _ := store[strconv.Itoa(targetID)].(Obj)
	return Obj{
		"PlayerID":         apiAsInt(targetID, 0),
		"RelationshipType": apiAsInt(row["RelationshipType"], 0),
		"Favorited":        apiAsInt(row["Favorited"], 0),
		"Ignored":          apiAsInt(row["Ignored"], 0),
		"Muted":            apiAsInt(row["Muted"], 0),
	}
}

func apiPutRelationship(store Obj, projection Obj) {
	store[strconv.Itoa(apiAsInt(projection["PlayerID"], 0))] = CloneObj(projection)
}

func apiNotifyRelationship(accountID int, projection Obj) {
	Notify("RelationshipChanged", []int{accountID}, CloneObj(projection))
}

func apiInbox(accountID int) []Obj {
	stored := ReadRecord(apiCategoryMessages, accountID)
	if stored == nil {
		return []Obj{}
	}
	arr, ok := stored["messages"].([]any)
	if !ok {
		return []Obj{}
	}
	out := make([]Obj, 0, len(arr))
	for _, item := range arr {
		if o, isObj := item.(Obj); isObj {
			out = append(out, CloneObj(o))
		}
	}
	return out
}

func apiSaveInbox(accountID int, messages []Obj) {
	msgs := messages
	if msgs == nil {
		msgs = []Obj{}
	}
	if apiMaxNotifications >= 0 && len(msgs) > apiMaxNotifications {
		msgs = msgs[:apiMaxNotifications]
	}
	WriteRecord(apiCategoryMessages, accountID, Obj{"messages": msgs})
}

func apiNextMessageId() int {
	largest := 0
	for _, record := range IterRecords(apiCategoryMessages) {
		arr, ok := record["messages"].([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			if o, isObj := item.(Obj); isObj {
				if v := apiAsInt(o["Id"], 0); v > largest {
					largest = v
				}
			}
		}
	}
	return largest + 1
}

func apiStoreMessage(toPlayerID int, fromPlayerID int, messageType int, data string, roomID any, playerEventID any, notifyHub bool) Obj {
	message := Obj{
		"Id":            apiNextMessageId(),
		"FromPlayerId":  apiAsInt(fromPlayerID, 0),
		"ToPlayerId":    apiAsInt(toPlayerID, 0),
		"SentTime":      apiNowIso(),
		"Type":          apiAsInt(messageType, 0),
		"Data":          data,
		"RoomId":        roomID,
		"PlayerEventId": playerEventID,
	}
	messages := apiInbox(toPlayerID)
	messages = append([]Obj{message}, messages...)
	apiSaveInbox(toPlayerID, messages)
	if notifyHub {
		Notify("MessageReceived", []int{toPlayerID}, message)
	}
	return message
}

func apiDefaultReputation(accountID int) Obj {
	return Obj{
		"AccountId":          apiAsInt(accountID, 0),
		"IsCheerful":         false,
		"Noteriety":          0,
		"SelectedCheer":      0,
		"CheerCredit":        20,
		"CheerGeneral":       0,
		"CheerHelpful":       0,
		"CheerCreative":      0,
		"CheerGreatHost":     0,
		"CheerSportsman":     0,
		"SubscriberCount":    0,
		"SubscribedCount":    0,
		"cheer_window_start": 0,
	}
}

func apiReputation(accountID int) Obj {
	record := apiDefaultReputation(accountID)
	stored := ReadRecord(apiCategoryReputation, accountID)
	if stored != nil {
		for k, v := range stored {
			record[k] = v
		}
	}
	record["AccountId"] = apiAsInt(accountID, 0)
	return record
}

func apiPublicReputation(record Obj) Obj {
	return Obj{
		"AccountId":       apiAsInt(record["AccountId"], 0),
		"IsCheerful":      Truthy(record["IsCheerful"]),
		"Noteriety":       apiAsInt(record["Noteriety"], 0),
		"SelectedCheer":   apiAsInt(record["SelectedCheer"], 0),
		"CheerCredit":     apiAsInt(record["CheerCredit"], 20),
		"CheerGeneral":    apiAsInt(record["CheerGeneral"], 0),
		"CheerHelpful":    apiAsInt(record["CheerHelpful"], 0),
		"CheerCreative":   apiAsInt(record["CheerCreative"], 0),
		"CheerGreatHost":  apiAsInt(record["CheerGreatHost"], 0),
		"CheerSportsman":  apiAsInt(record["CheerSportsman"], 0),
		"SubscriberCount": apiAsInt(record["SubscriberCount"], 0),
		"SubscribedCount": apiAsInt(record["SubscribedCount"], 0),
	}
}

func apiSaveReputation(record Obj) {
	WriteRecord(apiCategoryReputation, apiAsInt(record["AccountId"], 0), record)
}

func apiProgression(accountID int) Obj {
	return GetProgression(accountID)
}

func apiCreateReport(fields Obj) Obj {
	reportID := NextNumericID1(apiCategoryReports)
	row := Obj{"id": reportID}
	for k, v := range fields {
		row[k] = v
	}
	WriteRecord(apiCategoryReports, reportID, row)
	return row
}

func apiPresence(accountID int) Obj {
	stored := ReadRecord(apiCategoryPresence, accountID)
	if stored == nil {
		return nil
	}
	return stored
}

func apiPresenceLive(record Obj) bool {
	var expires any
	if v, present := record["ExpiresAt"]; present {
		expires = v
	} else if v, present := record["expiresAt"]; present {
		expires = v
	} else {
		expires = record["Expires"]
	}
	if expires == nil {
		return true
	}
	switch expires.(type) {
	case bool, int, int64, float64, json.Number:
		return AsFloat(expires, 0) > float64(time.Now().UnixNano())/1e9
	}
	s := strings.ReplaceAll(AsStr(expires), "Z", "+00:00")
	parsed, ok := ParseISO(s)
	if !ok {
		return true
	}
	return float64(parsed.UnixNano())/1e9 > float64(time.Now().UnixNano())/1e9
}

func apiPresentIn(accountID int, sessionID int) bool {
	record := apiPresence(accountID)
	return record != nil && apiPresenceLive(record) && apiAsInt(record["RoomInstanceId"], 0) == sessionID
}

type apiPresenceEntry struct {
	AccountID int
	Record    Obj
}

func apiSessionPresence(sessionID int) []apiPresenceEntry {
	found := []apiPresenceEntry{}
	for _, record := range IterRecords(apiCategoryPresence) {
		if record == nil || !apiPresenceLive(record) {
			continue
		}
		if apiAsInt(record["RoomInstanceId"], 0) != sessionID {
			continue
		}
		var raw any
		if v, present := record["AccountId"]; present {
			raw = v
		} else if v, present := record["accountId"]; present {
			raw = v
		} else {
			raw = record["PlayerId"]
		}
		accountID, ok := apiParseInt(raw)
		if !ok {
			continue
		}
		found = append(found, apiPresenceEntry{AccountID: accountID, Record: record})
	}
	return found
}

func apiSessionRoom(sessionID int) Obj {
	for _, entry := range apiSessionPresence(sessionID) {
		roomID := entry.Record["RoomId"]
		if roomID == nil {
			continue
		}
		room := ReadRecord(apiCategoryRooms, roomID)
		if room != nil {
			return room
		}
	}
	return nil
}

func apiRoomAudience(accountID int) []int {
	record := apiPresence(accountID)
	if record == nil || !apiPresenceLive(record) {
		return []int{}
	}
	sessionID, ok := apiParseInt(record["RoomInstanceId"])
	if !ok {
		return []int{}
	}
	out := []int{}
	for _, entry := range apiSessionPresence(sessionID) {
		out = append(out, entry.AccountID)
	}
	return out
}

func apiRoleOf(room Obj, accountID int) int {
	if apiAsInt(room["CreatorAccountId"], 0) == accountID {
		return apiRoleCreator
	}
	role := 0
	var entries []any
	switch t := room["Roles"].(type) {
	case []any:
		entries = t
	case []Obj:
		for _, o := range t {
			entries = append(entries, o)
		}
	}
	for _, elem := range entries {
		if entry, ok := elem.(Obj); ok && apiAsInt(entry["AccountId"], 0) == accountID {
			if r := apiAsInt(entry["Role"], 0); r > role {
				role = r
			}
		}
	}
	return role
}

func apiDormRoomId(accountID int) (int, bool) {
	for _, record := range IterRecords(apiCategoryDorms) {
		if record != nil && apiAsInt(record["AccountId"], 0) == accountID {
			if roomID, ok := apiParseInt(record["RoomId"]); ok {
				return roomID, true
			}
		}
	}
	return 0, false
}

func apiKickFromSession(accountID int, sessionID int, reporter int, reason string, reportCategory int, isHostKick bool) {
	record := apiPresence(accountID)
	if record != nil {
		record["RoomInstanceId"] = nil
		dorm := 0
		if d, ok := apiDormRoomId(accountID); ok {
			dorm = d
		}
		record["RoomId"] = dorm
		WriteRecord(apiCategoryPresence, accountID, record)
	}
	Notify("ModerationKick", []int{accountID}, Obj{
		"Id":               22,
		"GameSessionId":    sessionID,
		"PlayerIdReporter": reporter,
		"ReportCategory":   reportCategory,
		"VoteKickReason":   reason,
		"IsBan":            false,
		"IsHostKick":       isHostKick,
	})
}

func apiVoteState(sessionID int) Obj {
	stored := ReadRecord(apiCategoryRoomVotes, sessionID)
	if stored == nil {
		return Obj{}
	}
	return stored
}

func apiSaveVoteState(sessionID int, state Obj) {
	WriteRecord(apiCategoryRoomVotes, sessionID, state)
}

func apiOpenVote(state Obj, targetID int, now int) (Obj, bool) {
	raw, present := state[strconv.Itoa(targetID)]
	if !present {
		return nil, false
	}
	entry, ok := raw.(Obj)
	if !ok {
		return nil, false
	}
	if now-apiAsInt(entry["init"], 0) > apiVoteWindowSeconds {
		return nil, false
	}
	return entry, true
}

func apiLastVoteCall(accountID int) int {
	stored := ReadRecord(apiCategoryVoteThrottle, accountID)
	if stored == nil {
		return 0
	}
	return apiAsInt(stored["last_init"], 0)
}

func apiNoteVoteCall(accountID int, now int) {
	WriteRecord(apiCategoryVoteThrottle, accountID, Obj{"last_init": now})
}

func apiReportedOwner(record Obj) (int, bool) {
	for _, key := range []string{"CreatorAccountId", "reported_player_id", "AccountId", "PlayerId", "CreatorId"} {
		if parsed, ok := apiParseInt(record[key]); ok && parsed > 0 {
			return parsed, true
		}
	}
	return 0, false
}

func apiOutfitSlots(accountID int) Obj {
	stored := ReadRecord(apiCategoryOutfits, accountID)
	if stored == nil {
		return Obj{}
	}
	slots, ok := stored["slots"].(Obj)
	if !ok {
		return Obj{}
	}
	return CloneObj(slots)
}

func apiSaveOutfitSlots(accountID int, slots Obj) {
	WriteRecord(apiCategoryOutfits, accountID, Obj{"slots": slots})
}

func apiCustomization(body Obj) Obj {
	v := body["CustomizationSettings"]
	if s, ok := v.(string); ok {
		parsed, err := DecodeJSONBytes([]byte(s))
		if err != nil {
			return Obj{}
		}
		v = parsed
	}
	if o, ok := v.(Obj); ok {
		return o
	}
	return Obj{}
}

func apiWearsPlusPerk(body Obj) bool {
	custom := apiCustomization(body)
	var auraID any
	if aura, ok := custom["AuraData"].(Obj); ok {
		auraID = aura["Id"]
	}
	auraUsed := false
	if auraID != nil {
		s := strings.TrimSpace(PyStr(auraID))
		auraUsed = s != "" && s != "0" && s != "None"
	}
	return auraUsed || Truthy(custom["BodyPaint"])
}

func apiOutfitEnvelope(success bool) Obj {
	return Obj{"Success": success, "Error": nil, "error_id": nil}
}

// ---------- moderation helpers (api.py 1578-1650) ----------

func apiReportCategory(record Obj) int {
	for _, key := range []string{"ReportCategory", "report_category"} {
		if v, present := record[key]; present && v != nil {
			return apiAsInt(v, -1)
		}
	}
	return -1
}

func apiReportedRoom(record Obj) (int, bool) {
	for _, key := range []string{"RoomId", "room_id"} {
		if parsed, ok := apiParseInt(record[key]); ok && parsed > 0 {
			return parsed, true
		}
	}
	return 0, false
}

func apiActiveBan(accountID int) Obj {
	now := float64(time.Now().UnixNano()) / 1e9
	var best Obj
	bestExpiry := 0
	found := false
	for _, record := range IterRecords(apiCategoryReports) {
		if record == nil {
			continue
		}
		if apiAsInt(record["reported_player_id"], 0) != accountID || !Truthy(record["banned"]) {
			continue
		}
		rawExpiry := record["ban_expires"]
		expiry := apiPermanentBanSeconds
		if rawExpiry != nil {
			expiry = apiAsInt(rawExpiry, 0)
		}
		if float64(expiry) <= now {
			continue
		}
		if !found || expiry > bestExpiry {
			best, bestExpiry, found = record, expiry, true
		}
	}
	if !found {
		return nil
	}
	return best
}

func apiBlockDetails(accountID int) Obj {
	ban := apiActiveBan(accountID)
	if ban == nil {
		return Obj{
			"ReportCategory":            -1,
			"Duration":                  0,
			"GameSessionId":             0,
			"IsHostKick":                false,
			"Message":                   nil,
			"PlayerIdReporter":          nil,
			"IsBan":                     false,
			"IsVoiceModAutoban":         false,
			"IsDeviceBan":               false,
			"IsWarning":                 false,
			"VoteKickReason":            nil,
			"TimeoutStartedAt":          nil,
			"AssociatedAccountUsername": nil,
			"ShowCreatorCodeOfConduct":  false,
			"TopMessageOverride":        nil,
			"BottomMessageOverride":     nil,
		}
	}
	rawExpiry := ban["ban_expires"]
	expiry := apiPermanentBanSeconds
	if rawExpiry != nil {
		expiry = apiAsInt(rawExpiry, 0)
	}
	duration := int(math.Ceil(float64(expiry) - float64(time.Now().UnixNano())/1e9))
	if duration < 0 {
		duration = 0
	}
	return Obj{
		"ReportCategory":            apiReportCategory(ban),
		"Duration":                  duration,
		"GameSessionId":             0,
		"IsHostKick":                false,
		"Message":                   "Rule violation",
		"PlayerIdReporter":          nil,
		"IsBan":                     true,
		"IsVoiceModAutoban":         false,
		"IsDeviceBan":               false,
		"IsWarning":                 false,
		"VoteKickReason":            nil,
		"TimeoutStartedAt":          nil,
		"AssociatedAccountUsername": nil,
		"ShowCreatorCodeOfConduct":  false,
		"TopMessageOverride":        nil,
		"BottomMessageOverride":     nil,
	}
}

// ---------- relationship action + cross report (api.py 1129-1203, 1966-1988) ----------

func apiRelationshipAction(c *Ctx, action string) {
	callerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	targetID, targetOk := apiQueryTarget(c)
	if !targetOk || targetID <= 0 || targetID == callerID {
		c.JSON(400, Obj{"error": "Invalid target player"})
		return
	}
	callerStore := apiRelationshipStore(callerID)
	targetStore := apiRelationshipStore(targetID)
	callerRow := apiRelationshipProjection(callerStore, targetID)
	targetRow := apiRelationshipProjection(targetStore, callerID)

	switch action {
	case "sendfriendrequest":
		if apiAsInt(callerRow["RelationshipType"], 0) == 0 {
			callerRow["RelationshipType"] = 1
			targetRow["RelationshipType"] = 2
			apiPutRelationship(callerStore, callerRow)
			apiPutRelationship(targetStore, targetRow)
			apiSaveRelationshipStore(callerID, callerStore)
			apiSaveRelationshipStore(targetID, targetStore)
			apiNotifyRelationship(callerID, callerRow)
			apiNotifyRelationship(targetID, targetRow)
			apiStoreMessage(targetID, callerID, 4, "", nil, nil, true)
		}
		c.OK(callerRow)
		return
	case "acceptfriendrequest":
		if apiAsInt(callerRow["RelationshipType"], 0) == 2 {
			callerRow["RelationshipType"] = 3
			targetRow["RelationshipType"] = 3
			apiPutRelationship(callerStore, callerRow)
			apiPutRelationship(targetStore, targetRow)
			apiSaveRelationshipStore(callerID, callerStore)
			apiSaveRelationshipStore(targetID, targetStore)
			apiNotifyRelationship(callerID, callerRow)
			apiNotifyRelationship(targetID, targetRow)
			apiStoreMessage(targetID, callerID, 40, "", nil, nil, true)
		}
		c.OK(callerRow)
		return
	case "removefriend":
		callerRow["RelationshipType"] = 0
		targetRow["RelationshipType"] = 0
		apiPutRelationship(callerStore, callerRow)
		apiPutRelationship(targetStore, targetRow)
		apiSaveRelationshipStore(callerID, callerStore)
		apiSaveRelationshipStore(targetID, targetStore)
		apiNotifyRelationship(callerID, callerRow)
		apiNotifyRelationship(targetID, targetRow)
		c.OK(callerRow)
		return
	case "addfriend":
		callerRow["RelationshipType"] = 3
		targetRow["RelationshipType"] = 3
		apiPutRelationship(callerStore, callerRow)
		apiPutRelationship(targetStore, targetRow)
		apiSaveRelationshipStore(callerID, callerStore)
		apiSaveRelationshipStore(targetID, targetStore)
		apiNotifyRelationship(callerID, callerRow)
		apiNotifyRelationship(targetID, targetRow)
		c.OK(callerRow)
		return
	}

	var flag string
	var value int
	switch action {
	case "ignore":
		flag, value = "Ignored", 1
	case "unignore":
		flag, value = "Ignored", 0
	case "mute":
		flag, value = "Muted", 1
	case "unmute":
		flag, value = "Muted", 0
	case "favorite":
		flag, value = "Favorited", 1
	case "unfavorite":
		flag, value = "Favorited", 0
	default:
		panic("unknown relationship action")
	}
	callerRow[flag] = value
	apiPutRelationship(callerStore, callerRow)
	apiSaveRelationshipStore(callerID, callerStore)
	apiNotifyRelationship(callerID, callerRow)
	c.OK(apiUpperEnvelope(true, ""))
}

func apiCrossReport(category string, targetID any, reporter int, reportedPlayerID int, reportCategory any, details any, roomID any, hasRoom bool) (Obj, Obj) {
	fields := Obj{
		category:             targetID,
		"reporter_player_id": reporter,
		"reported_player_id": reportedPlayerID,
		"details":            details,
		"report_category":    reportCategory,
		"banned":             false,
		"ban_expires":        nil,
	}
	if hasRoom {
		fields["room_id"] = roomID
	}
	row := apiCreateReport(fields)
	return apiLowerEnvelope(true, ""), row
}

// ---------- photo tagging setting (api.py 2224-2237) ----------

func apiPhotoTagSetting(accountID int) int {
	record := ReadRecord("playersettings", accountID)
	if record == nil {
		return 0
	}
	settings, ok := record["Settings"].(Obj)
	if !ok {
		return 0
	}
	return apiAsInt(settings[apiPhotoTagSettingKey], 0)
}

func apiSavePhotoTagSetting(accountID int, value int) {
	record := ReadRecord("playersettings", accountID)
	settings := Obj{}
	if record != nil {
		if s, ok := record["Settings"].(Obj); ok {
			settings = CloneObj(s)
		}
	}
	settings[apiPhotoTagSettingKey] = strconv.Itoa(value)
	WriteRecord("playersettings", accountID, Obj{"PlayerId": accountID, "Settings": settings})
}

// ---------- handlers: config / version / gameplay (api.py 329-516) ----------

func apiHGetApiConfigV1Amplitude(c *Ctx) {
	c.OK(Obj{
		"AmplitudeKey":       "",
		"UseRudderStack":     false,
		"RudderStackKey":     "",
		"UseStatSig":         false,
		"StatSigKey":         "",
		"StatSigEnvironment": 0,
	})
}

func apiHGetApiConfigV1Azurespeech(c *Ctx) {
	c.OK(Obj{"Key": "", "Region": "", "Enabled": false})
}

func apiHGetApiConfigV1Backtrace(c *Ctx) {
	c.OK(Obj{
		"ReportBudget":         0,
		"FilterType":           0,
		"SampleRate":           0,
		"LogLineCount":         0,
		"CaptureNativeCrashes": 0,
		"ANRThresholdMs":       0,
		"MessageCount":         0,
		"MessageRegex":         "",
		"VersionRegex":         "",
	})
}

func apiHGetApiConfigV2(c *Ctx) {
	config := apiStaticJson("config-v2.json", Obj{})
	result := Obj{}
	if o, ok := config.(Obj); ok {
		result = CloneObj(o)
	}
	result["ShareBaseUrl"] = apiShareBaseUrl()
	c.OK(result)
}

func apiHGetApiVersioncheckV4(c *Ctx) {
	clientVersion := c.Query("v")
	if clientVersion == "" {
		clientVersion = c.Query("version")
	}
	versionStatus := 1
	if apiIsSupportedVersion(clientVersion) {
		versionStatus = 0
	}
	c.OK(Obj{
		"VersionStatus":           versionStatus,
		"UpdateNotificationStage": 0,
		"IsVersionIslanded":       false,
		"IsCrossPlayDisabled":     false,
	})
}

func apiHGetApiVersioncheckIslandedversions(c *Ctx) {
	c.OK([]any{})
}

func apiGameConfigEntry(key, value string) Obj {
	return Obj{
		"Key":               key,
		"Value":             value,
		"ActiveExperiments": nil,
		"StartTime":         nil,
		"EndTime":           nil,
	}
}

func apiStaticGameConfigs(name string) []any {
	catalog := apiStaticJson(name, []any{})
	if arr, ok := catalog.([]any); ok {
		return arr
	}
	return []any{}
}

// apiGameConfigs2026Base mirrors RecFlare's gameConfigs2026: the 2025
// catalog with the DormRoom exit pointed at the RecCenter, plus the two
// LiveOps override entries the 2026 client reads.
func apiGameConfigs2026Base() []any {
	entries := apiStaticGameConfigs("gameconfig-2025.json")
	out := make([]any, 0, len(entries)+2)
	for _, raw := range entries {
		e := AsObj(raw)
		if e == nil {
			continue
		}
		copy := CloneObj(e)
		key := PyStr(e["Key"])
		if key == "Door.Dormroom.Query" || key == "Door.Dormroom.Title" {
			copy["Value"] = "^RecCenter"
		}
		out = append(out, copy)
	}
	out = append(out,
		apiGameConfigEntry("LiveOps.DormExit.CustomDisplayName", "^RecCenter"),
		apiGameConfigEntry("LiveOps.DormExit.CustomInteractionLabel", "^RecCenter"),
	)
	return out
}

// apiGameConfigsRoomie enables the three Roomie gates when the player
// turned Roomie on (the Recflare.Roomie.Enabled player setting).
func apiGameConfigsRoomie(entries []any, enabled bool) []any {
	if !enabled {
		return entries
	}
	for _, raw := range entries {
		e := AsObj(raw)
		if e == nil {
			continue
		}
		switch PyStr(e["Key"]) {
		case "RoomieAI.System.Enabled", "RoomieAI.SupportNoAIMode", "RoomieAI.SupportLowEnergyMode":
			e["Value"] = "true"
		}
	}
	return entries
}

func apiPlayerRoomieEnabled(accountID int) bool {
	if accountID == 0 {
		return false
	}
	record := ReadRecord("playersettings", accountID)
	settings := AsObj(record["Settings"])
	if settings == nil {
		return false
	}
	value, present := settings["Recflare.Roomie.Enabled"]
	return present && PyStr(value) == "true"
}

func apiHGetApiGameconfigsV1All(c *Ctx) {
	claims := apiBearerClaims(c)
	build, ok := apiGameBuild(apiClaimVersion(claims))
	if !ok {
		bootstrap := apiStaticGameConfigs("gameconfig-2023.json")
		for _, raw := range apiGameConfigs2026Base() {
			e := AsObj(raw)
			if e != nil && strings.HasPrefix(PyStr(e["Key"]), "LiveOps.DormExit.") {
				bootstrap = append(bootstrap, e)
			}
		}
		c.OK(bootstrap)
		return
	}
	if build == "20260323" {
		entries := apiGameConfigs2026Base()
		c.OK(apiGameConfigsRoomie(entries, apiPlayerRoomieEnabled(apiAccountId(claims))))
		return
	}
	if build > "20230414" {
		c.OK(apiStaticGameConfigs("gameconfig-2025.json"))
		return
	}
	c.OK(apiStaticGameConfigs("gameconfig-2023.json"))
}

func apiHPostStatsigUserProperties(c *Ctx) {
	c.OK(Obj{"success": true})
}

func apiHGetVoiceConfig(c *Ctx) {
	c.OK(Obj{})
}

func apiHPostApiSanitizeV1(c *Ctx) {
	body := apiJsonObject(c)
	value := ""
	if s, ok := body["Value"].(string); ok {
		value = s
	}
	replacement := "*"
	if s, ok := body["ReplacementChar"].(string); ok && s != "" {
		replacement = s
	}
	preRemove := false
	if b, ok := body["PreRemoveBlockedCharacters"].(bool); ok {
		preRemove = b
	}
	c.OK(ProfanitySanitize(value, replacement, preRemove))
}

func apiHPostApiSanitizeV1IsPure(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	body := apiJsonObject(c)
	value := ""
	if s, ok := body["Value"].(string); ok {
		value = s
	}
	preRemove := false
	if b, ok := body["PreRemoveBlockedCharacters"].(bool); ok {
		preRemove = b
	}
	c.OK(Obj{"IsPure": ProfanityIsPure(value, preRemove)})
}

func apiHPostApiSanitizeV2IsAllowedBulk(c *Ctx) {
	claims := apiBearerClaims(c)
	if claims == nil || (apiAccountId(claims) == 0 && !apiStudioCredential(claims)) {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	values, present := fields["Values"]
	if !present {
		values = fields["values"]
	}
	if len(values) == 0 {
		c.JSON(400, apiBulkEnvelope(nil, "Invalid form values", false))
		return
	}
	pure := make([]any, 0, len(values))
	for _, v := range values {
		pure = append(pure, ProfanityIsPure(v, false))
	}
	c.OK(apiBulkEnvelope(pure, nil, true))
}

func apiHGetApiActivitiesCharadesV1WordsByActivity(c *Ctx) {
	now := NowUTC()
	name := "charades-words.json"
	if now.Month() == time.April && now.Day() == 1 {
		name = "charades-words-april-fools.json"
	}
	words := apiStaticJson(name, []any{})
	ua := c.R.Header.Get("User-Agent")
	if len(ua) > 80 {
		ua = ua[:80]
	}
	fmt.Printf("[charades-words] %s activity=%q file=%s ua=%q\n", c.R.Method, c.Param("activity"), name, ua)
	if arr, ok := words.([]any); ok {
		c.OK(arr)
		return
	}
	c.OK([]any{})
}

func apiHGetApiKeepsakesGlobalconfig(c *Ctx) {
	c.OK(Obj{
		"KeepsakeFeatureEnabled": true,
		"KeepsakeRoomLimit":      0,
		"SocialXpBoostEnabled":   false,
	})
}

func apiHGetApiKeepsakesCategories(c *Ctx) {
	c.OK(Obj{"Results": []any{}, "TotalResults": 0})
}

func apiHGetApiKeepsakesRoomsByRoomId(c *Ctx) {
	c.Empty(204)
}

// The reference API has no keepsake event route, so an unknown event is a 404.
// Returning the catch-all 200 {} makes the client fail while parsing the event.
func apiHGetApiKeepsakesEventsByEventId(c *Ctx) {
	c.Empty(404)
}

func apiHGetApiCommunityboardV2Current(c *Ctx) {
	board := apiStaticJson("communityboard-v2-current.json", Obj{})
	if o, ok := board.(Obj); ok {
		c.OK(o)
		return
	}
	c.OK(Obj{})
}

func apiHGetApiCircuitChipListsByList(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiAnnouncementV1Get(c *Ctx) {
	c.OK([]any{})
}

func apiHPostApiGamesightEvent(c *Ctx) {
	c.Empty(200)
}

// ---------- handlers: social (api.py 1028-1316) ----------

func apiHGetApiRelationshipsV2Get(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	store := apiRelationshipView(authID)
	out := make([]Obj, 0, len(store))
	for _, key := range apiSortedNumericKeys(store) {
		out = append(out, apiRelationshipProjection(store, apiAsInt(key, 0)))
	}
	c.OK(out)
}

func apiHGetApiRelationshipsMutualfriends(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	targetID, targetOk := apiQueryTarget(c)
	if !targetOk || targetID <= 0 || targetID == authID {
		c.OK([]Obj{})
		return
	}
	callerStore := apiRelationshipView(authID)
	targetStore := apiRelationshipView(targetID)
	mutual := []Obj{}
	for key, rowAny := range callerStore {
		row, _ := rowAny.(Obj)
		if apiAsInt(row["RelationshipType"], 0) != 3 {
			continue
		}
		other, isObj := targetStore[key].(Obj)
		if !isObj || apiAsInt(other["RelationshipType"], 0) != 3 {
			continue
		}
		account := ReadRecord("accounts", key)
		if account == nil {
			continue
		}
		username := ""
		if v := account["username"]; Truthy(v) {
			username = AsStr(v)
		}
		displayName := ""
		if v := account["displayName"]; Truthy(v) {
			displayName = AsStr(v)
		}
		profileImage := ""
		if v := account["profileImage"]; Truthy(v) {
			profileImage = AsStr(v)
		}
		if profileImage == "" || profileImage == "DefaultProfileImage.jpg" || strings.HasPrefix(profileImage, "identicon/") {
			profileImage = fmt.Sprintf("identicon2/%d.png", apiAsInt(key, 0))
		}
		mutual = append(mutual, Obj{
			"AccountId":    apiAsInt(key, 0),
			"Username":     username,
			"DisplayName":  displayName,
			"ProfileImage": profileImage,
		})
	}
	sort.Slice(mutual, func(i, j int) bool {
		return apiAsInt(mutual[i]["AccountId"], 0) < apiAsInt(mutual[j]["AccountId"], 0)
	})
	if len(mutual) > 100 {
		mutual = mutual[:100]
	}
	c.OK(mutual)
}

func apiHPostApiMessagesV2Send(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	toRaw, _ := apiFirst(fields, "ToPlayerId")
	targetID, targetOk := apiParseInt(toRaw)
	typeRaw, _ := apiFirst(fields, "Type")
	messageType, typeOk := apiParseInt(typeRaw)
	if !targetOk || targetID <= 0 || !typeOk || !apiAllowedMessageTypes[messageType] {
		c.JSON(400, apiLowerEnvelope(false, "Invalid recipient or message type"))
		return
	}
	dataRaw, _ := apiFirst(fields, "Data")
	apiStoreMessage(targetID, authID, messageType, dataRaw, nil, nil, true)
	if apiHubFailure() {
		c.JSON(500, apiLowerEnvelope(false, "Notification hub unavailable"))
		return
	}
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiMessagesV1SendMultiple(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.JSON(400, apiLowerEnvelope(false, "Invalid body"))
		return
	}
	messageType, typeOk := apiParseInt(body["Type"])
	recipients := []int{}
	if arr, isArr := body["ToPlayerIds"].([]any); isArr {
		for _, v := range arr {
			if parsed, ok := apiParseInt(v); ok {
				found := false
				for _, r := range recipients {
					if r == parsed {
						found = true
						break
					}
				}
				if !found {
					recipients = append(recipients, parsed)
				}
			}
		}
	}
	if !typeOk || !apiAllowedMessageTypes[messageType] || len(recipients) == 0 {
		c.JSON(400, apiLowerEnvelope(false, "Invalid recipients or message type"))
		return
	}
	data := ""
	if s, isStr := body["Data"].(string); isStr {
		data = s
	}
	for _, recipient := range recipients {
		apiStoreMessage(recipient, authID, messageType, data, nil, nil, true)
	}
	if apiHubFailure() {
		c.JSON(500, apiLowerEnvelope(false, "Notification hub unavailable"))
		return
	}
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHRelationshipSendfriendrequest(c *Ctx)   { apiRelationshipAction(c, "sendfriendrequest") }
func apiHRelationshipAcceptfriendrequest(c *Ctx) { apiRelationshipAction(c, "acceptfriendrequest") }
func apiHRelationshipRemovefriend(c *Ctx)        { apiRelationshipAction(c, "removefriend") }
func apiHRelationshipAddfriend(c *Ctx)           { apiRelationshipAction(c, "addfriend") }
func apiHRelationshipIgnore(c *Ctx)              { apiRelationshipAction(c, "ignore") }
func apiHRelationshipUnignore(c *Ctx)            { apiRelationshipAction(c, "unignore") }
func apiHRelationshipMute(c *Ctx)                { apiRelationshipAction(c, "mute") }
func apiHRelationshipUnmute(c *Ctx)              { apiRelationshipAction(c, "unmute") }
func apiHRelationshipFavorite(c *Ctx)            { apiRelationshipAction(c, "favorite") }
func apiHRelationshipUnfavorite(c *Ctx)          { apiRelationshipAction(c, "unfavorite") }

func apiHGetApiMessagesV2Get(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(apiInbox(authID))
}

func apiHPostApiMessagesV3Delete(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := apiJsonAny(c)
	ids := map[int]bool{}
	if arr, isArr := body.([]any); isArr {
		for _, v := range arr {
			if parsed, ok := apiParseInt(v); ok {
				ids[parsed] = true
			}
		}
	} else if o, isObj := body.(Obj); isObj {
		if arr, isArr := o["MessageIds"].([]any); isArr {
			for _, v := range arr {
				if parsed, ok := apiParseInt(v); ok {
					ids[parsed] = true
				}
			}
		}
	}
	if len(ids) > 0 {
		remaining := []Obj{}
		for _, item := range apiInbox(authID) {
			if !ids[apiAsInt(item["Id"], 0)] {
				remaining = append(remaining, item)
			}
		}
		apiSaveInbox(authID, remaining)
	}
	c.Empty(200)
}

func apiHPostApiMessagesV1FriendOnlineStatus(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	store := apiRelationshipView(authID)
	count := 0
	for key, rowAny := range store {
		row, _ := rowAny.(Obj)
		if apiAsInt(row["RelationshipType"], 0) != 3 {
			continue
		}
		record := apiPresence(apiAsInt(key, 0))
		if record != nil && apiPresenceLive(record) {
			count++
		}
	}
	c.OK(Obj{"success": true, "value": Obj{"FriendsOnlineCount": count}})
}

func apiHGetApiMessagesV1FavoriteFriendOnlineStatus(c *Ctx) {
	c.OK([]any{})
}

// ---------- handlers: reputation / cheer / progression (api.py 1324-1485) ----------

func apiHGetApiPlayerReputationV2Bulk(c *Ctx) {
	out := []Obj{}
	for _, v := range apiIdsFromValues(c.QueryAll("id")) {
		out = append(out, apiPublicReputation(apiReputation(v)))
	}
	c.OK(out)
}

func apiHPostApiPlayerReputationV1Bulk(c *Ctx) {
	apiFormFields(c)
	c.OK([]any{})
}

func apiHPostApiPlayerReputationV2Bulk(c *Ctx) {
	fields := apiFormFields(c)
	out := []Obj{}
	for _, v := range apiIdsFromValues(fields["Ids"]) {
		out = append(out, apiPublicReputation(apiReputation(v)))
	}
	c.OK(out)
}

func apiHPostApiPlayerCheerV1Create(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	toRaw, _ := apiFirst(fields, "PlayerIdTo")
	targetID, targetOk := apiParseInt(toRaw)
	catRaw, _ := apiFirst(fields, "CheerCategory")
	category, catOk := apiParseInt(catRaw)
	anonRaw, _ := apiFirst(fields, "Anonymous")
	anonymous := apiAsBool(anonRaw)

	now := int(time.Now().Unix())
	giver := apiReputation(authID)
	windowStart := apiAsInt(giver["cheer_window_start"], 0)
	if windowStart <= 0 || now-windowStart >= apiCheerWindowSeconds {
		giver["CheerCredit"] = 20
		giver["cheer_window_start"] = now
	} else {
		credit := apiAsInt(giver["CheerCredit"], 20)
		if credit < 0 {
			credit = 0
		}
		giver["CheerCredit"] = credit
	}

	if !targetOk || targetID <= 0 || targetID == authID {
		c.OK(apiUpperEnvelope(false, "Invalid player"))
		return
	}
	catName, catInMap := apiCheerCategories[category]
	if !catOk || !catInMap {
		c.OK(apiUpperEnvelope(false, "Invalid cheer category"))
		return
	}
	if apiAsInt(giver["CheerCredit"], 20) <= 0 {
		c.OK(apiUpperEnvelope(false, "No cheers left today"))
		return
	}

	giver["CheerCredit"] = apiAsInt(giver["CheerCredit"], 20) - 1
	apiSaveReputation(giver)

	target := apiReputation(targetID)
	target[catName] = apiAsInt(target[catName], 0) + 1
	apiSaveReputation(target)

	fromID := authID
	msgType := 50
	if anonymous {
		fromID = 0
		msgType = 51
	}
	apiStoreMessage(targetID, fromID, msgType, strconv.Itoa(category), nil, nil, true)

	audience := apiRoomAudience(authID)
	for _, pid := range []int{targetID, authID} {
		found := false
		for _, a := range audience {
			if a == pid {
				found = true
				break
			}
		}
		if !found {
			audience = append(audience, pid)
		}
	}
	Notify("ReputationUpdate", audience, apiPublicReputation(target))
	Notify("ReputationUpdate", []int{authID}, apiPublicReputation(giver))
	c.OK(apiUpperEnvelope(true, nil))
}

func apiHPostApiPlayerCheerV1SetSelectedCheer(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	catRaw, _ := apiFirst(fields, "CheerCategory")
	category, catOk := apiParseInt(catRaw)
	if catOk && category == -1 {
		category = 0
	}
	if _, inMap := apiCheerCategories[category]; !catOk || !inMap {
		c.OK(apiUpperEnvelope(false, "Invalid cheer category"))
		return
	}
	record := apiReputation(authID)
	record["SelectedCheer"] = category
	apiSaveReputation(record)
	Notify("ReputationUpdate", []int{authID}, apiPublicReputation(record))
	c.OK(apiUpperEnvelope(true, nil))
}

func apiHGetApiPlayersV1ProgressionXpEarnedToday(c *Ctx) {
	authID, _, ok := c.Auth()
	n := 0
	if ok {
		n = XpEarnedToday(authID)
	}
	c.OK(n)
}

func apiHPostApiPlayersV1ProgressionBulk(c *Ctx) {
	fields := apiFormFields(c)
	c.OK(GetProgressions(apiIdsFromValues(fields["id"])))
}

func apiHPostApiPlayersV2ProgressionBulk(c *Ctx) {
	fields := apiFormFields(c)
	c.OK(GetProgressions(apiIdsFromValues(fields["id"])))
}

func apiHGetApiPlayersV2ProgressionBulk(c *Ctx) {
	out := []Obj{}
	for _, v := range apiIdsFromValues(c.QueryAll("id")) {
		out = append(out, apiProgression(v))
	}
	c.OK(out)
}

func apiHPostApiV1ProgressionBulk(c *Ctx) {
	fields := apiFormFields(c)
	c.OK(GetProgressions(apiIdsFromValues(fields["id"])))
}

func apiHGetApiProgressionEventsActive(c *Ctx) {
	c.OK(18)
}

func apiHGetApiPurchasableXpBoostsActivations(c *Ctx) {
	c.OK(Obj{"Results": []any{}, "TotalResults": 0})
}

func apiHGetApiPlayerReputationV1ById(c *Ctx) {
	n, _ := apiParseInt(c.Param("id"))
	c.OK(apiPublicReputation(apiReputation(n)))
}

func apiHGetApiPlayersV1ProgressionById(c *Ctx) {
	n, _ := apiParseInt(c.Param("id"))
	c.OK(apiProgression(n))
}

func apiHGetApiProgressionEventsEventById(c *Ctx) {
	id, ok := apiParseInt(c.Param("id"))
	if !ok || id != 18 {
		c.Empty(404)
		return
	}
	event := apiStaticJson("progression-event-18.json", nil)
	if o, isObj := event.(Obj); isObj && len(o) > 0 {
		c.OK(o)
		return
	}
	c.Empty(404)
}

func apiHGetApiProgressionEventsRecordById(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	n, _ := apiParseInt(c.Param("id"))
	c.OK(Obj{
		"AccountId":                    authID,
		"ProgressionEventId":           apiAsInt(n, 0),
		"Xp":                           0,
		"GameMinutesToday":             0,
		"RewardsCollected":             0,
		"BonusRewardsCollected":        0,
		"XpBoostLastPurchasedAt":       nil,
		"PremiumRewardsCollected":      0,
		"LimitedRewardCollectionState": 0,
	})
}

// ---------- handlers: outfits (api.py 1497-1559) ----------

func apiHGetOutfitsMe(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	slots := apiOutfitSlots(authID)
	if v, present := slots["0"]; present {
		c.OK(v)
		return
	}
	empty := apiStaticJson("outfit-empty.json", Obj{})
	if o, isObj := empty.(Obj); isObj {
		c.OK(o)
		return
	}
	c.OK(Obj{})
}

func apiHPutOutfitsMe(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.JSON(400, Obj{"error": "Unparseable body"})
		return
	}
	if apiWearsPlusPerk(body) && !IsPlus(authClaims) {
		c.JSON(403, apiOutfitEnvelope(false))
		return
	}
	slot, slotOk := apiParseInt(body["Slot"])
	if !slotOk {
		slot = 0
	}
	slots := apiOutfitSlots(authID)
	slots[strconv.Itoa(slot)] = body
	apiSaveOutfitSlots(authID, slots)
	c.OK(apiOutfitEnvelope(true))
}

func apiHPostOutfitsBulk(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	var arr []any
	arrOk := false
	if isObj {
		arr, arrOk = body["AccountIds"].([]any)
	}
	if !isObj || !arrOk {
		c.JSON(400, Obj{"error": "Unparseable body"})
		return
	}
	accountIDs := []int{}
	for _, v := range arr {
		if parsed, ok := apiParseInt(v); ok {
			found := false
			for _, existing := range accountIDs {
				if existing == parsed {
					found = true
					break
				}
			}
			if !found {
				accountIDs = append(accountIDs, parsed)
			}
		}
	}
	if len(accountIDs) > 99 {
		c.JSON(400, Obj{"error": "Too many accounts"})
		return
	}
	outfits := Obj{}
	for _, accountID := range accountIDs {
		slots := apiOutfitSlots(accountID)
		if v, present := slots["0"]; present {
			outfits[strconv.Itoa(accountID)] = v
		}
	}
	c.OK(Obj{"OutfitsByAccountId": outfits})
}

func apiHGetOutfitsMeSaved(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	slots := apiOutfitSlots(authID)
	out := make([]any, 0, len(slots))
	for _, key := range apiSortedNumericKeys(slots) {
		out = append(out, slots[key])
	}
	c.OK(out)
}

// ---------- handlers: moderation (api.py 1653-1963) ----------

func apiHGetApiPlayerReportingV1ModerationBlockDetails(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(apiBlockDetails(authID))
}

func apiHGetApiPlayerReportingV1VoteToKickReasons(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	reasons := apiStaticJson("vote-to-kick-reasons.json", []any{})
	if arr, ok := reasons.([]any); ok {
		c.OK(arr)
		return
	}
	c.OK([]any{})
}

func apiHPostApiPlayerReportingV1Referee(c *Ctx) {
	c.OK(false)
}

func apiHGetApiRefereeFiles(c *Ctx) {
	c.OK([]any{})
}

func apiHPostApiPlayerReportingV1Hile(c *Ctx) {
	c.OK(false)
}

func apiHPostApiPlayerReportingV3Create(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	repRaw, _ := apiFirst(fields, "PlayerIdReported")
	reported, repOk := apiParseInt(repRaw)
	if !repOk {
		c.JSON(400, apiLowerEnvelope(false, "No reported player"))
		return
	}
	roomRaw, _ := apiFirst(fields, "RoomId")
	roomID, roomOk := apiParseInt(roomRaw)
	var roomVal any
	if roomOk && roomID > 0 {
		roomVal = roomID
	}
	report := apiCreateReport(Obj{
		"reporter_player_id": authID,
		"reported_player_id": reported,
		"ReportCategory":     apiFirstAny(fields, "ReportCategory"),
		"details":            apiFirstAny(fields, "Details"),
		"height_reporter":    apiFirstAny(fields, "HeightReporter"),
		"height_reported":    apiFirstAny(fields, "HeightReported"),
		"room_id":            roomVal,
		"room_instance_type": apiFirstAny(fields, "RoomInstanceType"),
		"banned":             false,
		"ban_expires":        nil,
	})
	c.OK(Obj{"success": true, "error": "", "value": report})
}

func apiHPostApiChatreportCreateChatReport(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	msgRaw, _ := apiFirst(fields, "ChatMessageId")
	chatMessageID, msgOk := apiParseInt(msgRaw)
	if !msgOk {
		c.JSON(400, apiLowerEnvelope(false, "No chat message"))
		return
	}
	message := ReadRecord("chat_messages", chatMessageID)
	if message == nil {
		c.JSON(404, apiLowerEnvelope(false, "No such message"))
		return
	}
	var members any
	if v, present := message["Members"]; present {
		members = v
	} else {
		members = message["ThreadMembers"]
	}
	memberIDs := map[int]bool{}
	if arr, isArr := members.([]any); isArr {
		for _, member := range arr {
			var raw any
			if o, isObj := member.(Obj); isObj {
				raw = o["AccountId"]
			} else {
				raw = member
			}
			if parsed, ok := apiParseInt(raw); ok {
				memberIDs[parsed] = true
			}
		}
	}
	if len(memberIDs) == 0 || !memberIDs[authID] {
		c.JSON(404, apiLowerEnvelope(false, "No such message"))
		return
	}
	var senderRaw any
	if v, present := message["FromPlayerId"]; present {
		senderRaw = v
	} else if v, present := message["SenderAccountId"]; present {
		senderRaw = v
	} else {
		senderRaw = message["AccountId"]
	}
	sender, senderOk := apiParseInt(senderRaw)
	if !senderOk {
		c.JSON(400, apiLowerEnvelope(false, "System message"))
		return
	}
	rawCategory, _ := apiFirst(fields, "ReportCategory")
	detailsRaw, _ := apiFirst(fields, "ReportDescription")
	details := detailsRaw
	var category any
	if numericCategory, ok := apiParseInt(rawCategory); ok {
		category = numericCategory
	} else {
		catInt := apiChatCategoryNames[rawCategory]
		category = catInt
		if catInt == 0 && rawCategory != "" {
			details = rawCategory + ": " + details
		}
	}
	apiCreateReport(Obj{
		"chat_message_id":    chatMessageID,
		"reported_player_id": sender,
		"reporter_player_id": authID,
		"report_category":    category,
		"details":            details,
		"banned":             false,
		"ban_expires":        nil,
	})
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiPlayerReportingV3VoteToKick(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	targetRaw, _ := apiFirst(fields, "PlayerId")
	targetID, targetOk := apiParseInt(targetRaw)
	sessRaw, _ := apiFirst(fields, "GameSessionId")
	sessionID, sessOk := apiParseInt(sessRaw)
	if !targetOk || !sessOk {
		c.JSON(400, apiLowerEnvelope(false, "Missing vote fields"))
		return
	}
	if !apiPresentIn(authID, sessionID) || !apiPresentIn(targetID, sessionID) {
		c.JSON(403, apiLowerEnvelope(false, "Not in session"))
		return
	}
	if targetID == authID {
		c.JSON(403, apiLowerEnvelope(false, "Not in session"))
		return
	}
	respRaw, _ := apiFirst(fields, "Response")
	yes := apiAsBool(respRaw)
	reasonRaw, _ := apiFirst(fields, "Reason")
	reason := reasonRaw
	now := int(time.Now().Unix())
	state := apiVoteState(sessionID)
	entry, entryOk := apiOpenVote(state, targetID, now)

	if !entryOk {
		if !yes {
			c.JSON(409, apiLowerEnvelope(false, "No vote to answer"))
			return
		}
		if now-apiLastVoteCall(authID) < apiVoteCallCooldownSeconds {
			c.JSON(429, apiLowerEnvelope(false, "Vote throttled"))
			return
		}
		newEntry := Obj{
			"init":      now,
			"initiator": authID,
			"ballots": Obj{
				strconv.Itoa(authID): Obj{"response": true, "reason": reason, "at": now, "init": 1},
			},
		}
		state[strconv.Itoa(targetID)] = newEntry
		apiSaveVoteState(sessionID, state)
		apiNoteVoteCall(authID, now)
		if apiHubFailure() {
			c.JSON(500, apiLowerEnvelope(false, "Notification hub unavailable"))
			return
		}
		recipients := []int{}
		for _, entry2 := range apiSessionPresence(sessionID) {
			if entry2.AccountID != authID {
				recipients = append(recipients, entry2.AccountID)
			}
		}
		Notify("MessageReceived", recipients, Obj{
			"Id":            apiNextMessageId(),
			"FromPlayerId":  targetID,
			"ToPlayerId":    0,
			"SentTime":      apiNowIso(),
			"Type":          5,
			"Data":          reason,
			"RoomId":        nil,
			"PlayerEventId": nil,
		})
		c.OK(apiLowerEnvelope(true, ""))
		return
	}

	ballots, ballotsOk := entry["ballots"].(Obj)
	if !ballotsOk {
		ballots = Obj{}
		entry["ballots"] = ballots
	}
	ballots[strconv.Itoa(authID)] = Obj{"response": yes, "reason": reason, "at": now}
	state[strconv.Itoa(targetID)] = entry
	apiSaveVoteState(sessionID, state)

	presentList := apiSessionPresence(sessionID)
	presentSet := map[int]bool{}
	for _, e := range presentList {
		presentSet[e.AccountID] = true
	}
	yesVotes := 0
	for voter, ballotRaw := range ballots {
		ballot, isObj := ballotRaw.(Obj)
		if isObj && presentSet[apiAsInt(voter, 0)] && Truthy(ballot["response"]) {
			yesVotes++
		}
	}
	if yesVotes*2 > len(presentList) {
		delete(state, strconv.Itoa(targetID))
		apiSaveVoteState(sessionID, state)
		if apiHubFailure() {
			c.JSON(500, apiLowerEnvelope(false, "Notification hub unavailable"))
			return
		}
		apiKickFromSession(targetID, sessionID, authID, reason, apiVoteKickCategory, false)
	}
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiPlayerReportingV1InstantKick(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.JSON(400, apiLowerEnvelope(false, "Invalid body"))
		return
	}
	sessionID, sessOk := apiParseInt(body["GameSessionId"])
	players := []int{}
	if arr, isArr := body["PlayerIds"].([]any); isArr {
		for _, v := range arr {
			if parsed, ok := apiParseInt(v); ok {
				players = append(players, parsed)
			}
		}
	}
	if !sessOk || len(players) == 0 {
		c.JSON(400, apiLowerEnvelope(false, "Missing kick fields"))
		return
	}
	present := apiSessionPresence(sessionID)
	if len(present) == 0 {
		c.JSON(404, apiLowerEnvelope(false, "No such session"))
		return
	}
	room := apiSessionRoom(sessionID)
	if room == nil {
		room = Obj{}
	}
	role := apiRoleOf(room, authID)
	if role != apiRoleCreator && role < apiRoleModerator && !apiStaff(authClaims) {
		c.JSON(403, apiLowerEnvelope(false, "Not allowed"))
		return
	}
	for _, playerID := range players {
		if playerID == authID || !apiPresentIn(playerID, sessionID) {
			continue
		}
		if len(room) > 0 && apiRoleOf(room, playerID) >= apiRoleModerator {
			continue
		}
		apiKickFromSession(playerID, sessionID, authID, "", 0, false)
	}
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiPlayerReportingV1RoomModKick(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	pRaw, _ := apiFirst(fields, "PlayerId")
	playerID, pOk := apiParseInt(pRaw)
	sRaw, _ := apiFirst(fields, "GameSessionId")
	sessionID, sOk := apiParseInt(sRaw)
	reasonRaw, _ := apiFirst(fields, "Reason")
	reason := reasonRaw
	if !pOk || !sOk {
		c.JSON(400, apiLowerEnvelope(false, "Missing kick fields"))
		return
	}
	if len(apiSessionPresence(sessionID)) == 0 {
		c.JSON(404, apiLowerEnvelope(false, "No such session"))
		return
	}
	room := apiSessionRoom(sessionID)
	if room == nil {
		room = Obj{}
	}
	role := apiRoleOf(room, authID)
	isCreatorOrCoowner := role == apiRoleCreator || role == apiRoleCoowner
	if !isCreatorOrCoowner && !apiStaff(authClaims) {
		c.JSON(403, apiLowerEnvelope(false, "Not allowed"))
		return
	}
	if playerID == authID || !apiPresentIn(playerID, sessionID) {
		c.OK(apiLowerEnvelope(false, ""))
		return
	}
	if len(room) > 0 {
		targetRole := apiRoleOf(room, playerID)
		if targetRole == apiRoleCreator || targetRole == apiRoleCoowner {
			c.OK(apiLowerEnvelope(false, ""))
			return
		}
	}
	apiKickFromSession(playerID, sessionID, authID, reason, 0, isCreatorOrCoowner)
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiPlayerwarnings(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	if !apiStaff(authClaims) {
		c.JSON(403, apiLowerEnvelope(false, "Staff only"))
		return
	}
	fields := apiFormFields(c)
	wRaw, _ := apiFirst(fields, "WarnedPlayerId")
	warned, wOk := apiParseInt(wRaw)
	if !wOk {
		c.JSON(400, apiLowerEnvelope(false, "No warned player"))
		return
	}
	warningID := NextNumericID1(apiCategoryWarnings)
	WriteRecord(apiCategoryWarnings, warningID, Obj{
		"id":                  warningID,
		"moderator_player_id": authID,
		"warned_player_id":    warned,
		"ReportCategory":      apiFirstAny(fields, "ReportCategory"),
		"DisplayReason":       apiFirstAny(fields, "DisplayReason"),
		"ModeratorNote":       apiFirstAny(fields, "ModeratorNote"),
	})
	c.OK(apiLowerEnvelope(true, ""))
}

func apiHPostApiPlayerReportingV1DeviceId(c *Ctx) {
	apiFormFields(c)
	c.OK([]any{})
}

// ---------- handlers: cross reports (api.py 1991-2079) ----------

func apiHPostApiCustomAvatarItemsV1ByIdReport(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	id := c.Param("id")
	item := ReadRecord(apiCustomItems, id)
	var owner int
	var ownerOk bool
	if item != nil {
		owner, ownerOk = apiReportedOwner(item)
	}
	if !ownerOk {
		c.JSON(404, apiLowerEnvelope(false, "No such item"))
		return
	}
	bodyAny := apiJsonAny(c)
	body, _ := bodyAny.(Obj)
	if body == nil {
		body = Obj{}
	}
	var detailsAny any
	if s, isStr := body["Details"].(string); isStr {
		detailsAny = s
	}
	parsedID, _ := apiParseInt(id)
	response, _ := apiCrossReport("custom_avatar_item_id", apiAsInt(parsedID, 0), authID, owner, body["ReportCategory"], detailsAny, nil, false)
	c.OK(response)
}

func apiHPostApiInventionsV1Report(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	var inventionID int
	var invOk bool
	if isObj {
		inventionID, invOk = apiParseInt(body["InventionId"])
	}
	if !invOk {
		c.JSON(400, apiLowerEnvelope(false, "No invention id"))
		return
	}
	invention := ReadRecord("inventions", inventionID)
	var owner int
	var ownerOk bool
	if invention != nil {
		owner, ownerOk = apiReportedOwner(invention)
	}
	if !ownerOk {
		c.JSON(404, apiLowerEnvelope(false, "No such invention"))
		return
	}
	var detailsAny any
	if s, isStr := body["Details"].(string); isStr {
		detailsAny = s
	}
	response, _ := apiCrossReport("invention_id", inventionID, authID, owner, body["ReportCategory"], detailsAny, nil, false)
	c.OK(response)
}

func apiHPostApiPlayereventsV1Report(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	body, isObj := bodyAny.(Obj)
	var eventID int
	var evOk bool
	if isObj {
		eventID, evOk = apiParseInt(body["PlayerEventId"])
	}
	if !evOk {
		c.JSON(400, apiLowerEnvelope(false, "No event id"))
		return
	}
	event := ReadRecord("playerevents", eventID)
	var owner int
	var ownerOk bool
	if event != nil {
		owner, ownerOk = apiReportedOwner(event)
	}
	if !ownerOk {
		c.JSON(404, apiLowerEnvelope(false, "No such event"))
		return
	}
	var detailsAny any
	if s, isStr := body["Details"].(string); isStr {
		detailsAny = s
	}
	roomID, roomOk := apiReportedRoom(event)
	response, _ := apiCrossReport("event_id", eventID, authID, owner, body["ReportCategory"], detailsAny, roomID, roomOk)
	c.OK(response)
}

func apiHPostApiImagesV1ByIdReport(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	id := c.Param("id")
	image := ReadRecord("images", id)
	var owner int
	var ownerOk bool
	if image != nil {
		owner, ownerOk = apiReportedOwner(image)
	}
	if !ownerOk {
		c.JSON(404, apiLowerEnvelope(false, "No such image"))
		return
	}
	parsedID, _ := apiParseInt(id)
	response, _ := apiCrossReport("image_id", apiAsInt(parsedID, 0), authID, owner, nil, nil, nil, false)
	c.OK(response)
}

// ---------- handlers: avatar / inventory / rooms / iam / photo (api.py 2087-2262) ----------

func apiHPostApiAvatarV2GiftsGenerate(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := apiFormFields(c)
	xpRaw, _ := apiFirst(fields, "Xp")
	xp, xpOk := apiParseInt(xpRaw)
	if !xpOk {
		xp = 0
	}
	giftCtxRaw, _ := apiFirst(fields, "GiftContext")
	giftCtx, giftOk := apiParseInt(giftCtxRaw)
	if !giftOk {
		giftCtx = 0
	}
	msgRaw, _ := apiFirst(fields, "Message")
	c.OK(Obj{
		"Id":                        0,
		"FromPlayerId":              authID,
		"ConsumableItemDesc":        "",
		"AvatarItemDesc":            "",
		"FriendlyName":              "Token gift",
		"AvatarItemType":            nil,
		"EquipmentPrefabName":       "",
		"EquipmentModificationGuid": "",
		"CurrencyType":              0,
		"Currency":                  int(time.Now().Unix())%1000 + 1,
		"Xp":                        xp,
		"Level":                     0,
		"Platform":                  0,
		"PlatformsToSpawnOn":        0,
		"BalanceType":               0,
		"GiftContext":               giftCtx,
		"GiftRarity":                0,
		"Message":                   msgRaw,
	})
}

func apiHPostApiAvatarV1LockeditemsBulk(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiCustomAvatarItemsV1IsCreationAllowedForAccount(c *Ctx) {
	c.OK(Obj{"success": true, "value": nil})
}

func apiHGetApiCustomAvatarItemsV1IsCreationEnabled(c *Ctx) {
	c.OK(true)
}

func apiHGetApiCustomAvatarItemsV1IsRenderingEnabled(c *Ctx) {
	c.OK(true)
}

func apiHGetApiCustomAvatarItemsV1MinPriceForPublicItem(c *Ctx) {
	c.OK(apiMinPlayerItemPrice)
}

func apiHPostApiCustomAvatarItemsGetCustomAvatarItemCurrentSavesForLegacyAvatarItems(c *Ctx) {
	c.OK(Obj{"customAvatarItemSavesByAvatarItemDesc": Obj{}})
}

func apiHGetApiEquipmentV2GetUnlocked(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiConsumablesV2GetUnlocked(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK([]any{})
}

func apiHGetApiRoomkeysV1Mine(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiRoomkeysV1Room(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiQuickPlayV1Getandclear(c *Ctx) {
	c.OK(Obj{"RoomName": nil, "ActionCode": nil, "TargetPlayerId": nil})
}

func apiHGetApiRoomsV1Filters(c *Ctx) {
	c.OK(apiStaticJson("rooms-v1-filters.json", Obj{
		"PinnedFilters": []any{
			"recroomoriginal", "community", "featured", "quest", "pvp",
			"hangout", "game", "art", "store", "tutorial", "fandom",
			"performance", "action", "horror",
		},
		"PopularFilters": []any{"pvp", "quest", "game", "hangout", "art"},
		"TrendingFilters": []any{
			"roleplay", "nomp", "rp", "casual", "fun", "action", "military", "sports",
		},
	}))
}

func apiHPostApiRoomsV1VerifyRole(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.OK(false)
		return
	}
	fields := apiFormFields(c)
	roomRaw, _ := apiFirst(fields, "roomId")
	if roomRaw == "" {
		roomRaw = c.Query("roomId")
	}
	roleRaw, _ := apiFirst(fields, "role")
	if roleRaw == "" {
		roleRaw = c.Query("role")
	}
	roomID, roomOk := apiParseInt(roomRaw)
	requiredRole, roleOk := apiParseInt(roleRaw)
	if !roomOk || !roleOk {
		c.OK(false)
		return
	}
	room := ReadRecord("rooms", roomID)
	if room == nil {
		c.OK(false)
		return
	}
	if apiAsInt(room["CreatorAccountId"], 0) == authID {
		c.OK(true)
		return
	}
	var entries []any
	switch t := room["Roles"].(type) {
	case []any:
		entries = t
	case []Obj:
		for _, o := range t {
			entries = append(entries, o)
		}
	}
	if entries != nil {
		for _, elem := range entries {
			entry, isObj := elem.(Obj)
			if !isObj {
				continue
			}
			if apiAsInt(entry["AccountId"], 0) != authID {
				continue
			}
			if apiAsInt(entry["Role"], 0) >= requiredRole {
				c.OK(true)
				return
			}
		}
	}
	c.OK(false)
}

func apiHGetIamMeChannelsByType(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiPlayersV1PlayerPhotoTaggingSetting(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(apiPhotoTagSetting(authID))
}

func apiHPutApiPlayersV1PlayerPhotoTaggingSetting(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := apiJsonAny(c)
	var value any
	if o, isObj := bodyAny.(Obj); isObj {
		value = o["Setting"]
	}
	if value == nil {
		fields := apiFormFields(c)
		if s, present := apiFirst(fields, "Setting", "setting"); present {
			value = s
		}
	}
	parsed := 0
	parsedOk := false
	switch t := value.(type) {
	case string:
		parsed, parsedOk = apiParseInt(t)
	case int:
		parsed, parsedOk = apiParseInt(t)
	case int64:
		parsed, parsedOk = apiParseInt(t)
	case json.Number:
		if !strings.ContainsAny(t.String(), ".eE") {
			parsed, parsedOk = apiParseInt(t)
		}
	}
	if !parsedOk {
		c.OK(apiPhotoTagSetting(authID))
		return
	}
	apiSavePhotoTagSetting(authID, parsed)
	c.OK(parsed)
}

// ---------- registration (python definition order) ----------

func registerAPI1(r *Router) {
	r.Get("/api/config/v1/amplitude", apiHGetApiConfigV1Amplitude)
	r.Get("/api/config/v1/azurespeech", apiHGetApiConfigV1Azurespeech)
	r.Get("/api/config/v1/backtrace", apiHGetApiConfigV1Backtrace)
	r.Get("/api/config/v2", apiHGetApiConfigV2)
	r.Get("/api/versioncheck/v4", apiHGetApiVersioncheckV4)
	r.Get("/api/versioncheck/islandedversions", apiHGetApiVersioncheckIslandedversions)
	r.Get("/api/gameconfigs/v1/all", apiHGetApiGameconfigsV1All)
	r.Post("/statsigUserProperties", apiHPostStatsigUserProperties)
	r.Get("/voice/config", apiHGetVoiceConfig)
	r.Post("/api/sanitize/v1", apiHPostApiSanitizeV1)
	r.Post("/api/sanitize/v1/isPure", apiHPostApiSanitizeV1IsPure)
	r.Post("/api/sanitize/v2/isAllowed/bulk", apiHPostApiSanitizeV2IsAllowedBulk)
	r.Get("/api/activities/charades/v1/words/{activity}", apiHGetApiActivitiesCharadesV1WordsByActivity)
	r.Get("/api/keepsakes/globalconfig", apiHGetApiKeepsakesGlobalconfig)
	r.Get("/api/keepsakes/categories", apiHGetApiKeepsakesCategories)
	r.Get("/api/keepsakes/rooms/{roomId}", apiHGetApiKeepsakesRoomsByRoomId)
	r.Get("/api/keepsakes/events/{eventId}", apiHGetApiKeepsakesEventsByEventId)
	r.Get("/api/communityboard/v2/current", apiHGetApiCommunityboardV2Current)
	r.Get("/api/CircuitChipLists/{list}", apiHGetApiCircuitChipListsByList)
	r.Get("/api/announcement/v1/get", apiHGetApiAnnouncementV1Get)
	r.Post("/api/gamesight/event", apiHPostApiGamesightEvent)

	r.Get("/api/relationships/v2/get", apiHGetApiRelationshipsV2Get)
	r.Get("/api/relationships/mutualfriends", apiHGetApiRelationshipsMutualfriends)
	r.Post("/api/messages/v2/send", apiHPostApiMessagesV2Send)
	r.Post("/api/messages/v1/sendMultiple", apiHPostApiMessagesV1SendMultiple)
	r.Get("/api/relationships/v2/sendfriendrequest", apiHRelationshipSendfriendrequest)
	r.Post("/api/relationships/v2/sendfriendrequest", apiHRelationshipSendfriendrequest)
	r.Get("/api/relationships/v2/acceptfriendrequest", apiHRelationshipAcceptfriendrequest)
	r.Post("/api/relationships/v2/acceptfriendrequest", apiHRelationshipAcceptfriendrequest)
	r.Get("/api/relationships/v2/removefriend", apiHRelationshipRemovefriend)
	r.Post("/api/relationships/v2/removefriend", apiHRelationshipRemovefriend)
	r.Get("/api/relationships/v2/addfriend", apiHRelationshipAddfriend)
	r.Post("/api/relationships/v2/addfriend", apiHRelationshipAddfriend)
	r.Get("/api/relationships/v1/ignore", apiHRelationshipIgnore)
	r.Post("/api/relationships/v1/ignore", apiHRelationshipIgnore)
	r.Get("/api/relationships/v1/unignore", apiHRelationshipUnignore)
	r.Post("/api/relationships/v1/unignore", apiHRelationshipUnignore)
	r.Get("/api/relationships/v1/mute", apiHRelationshipMute)
	r.Post("/api/relationships/v1/mute", apiHRelationshipMute)
	r.Get("/api/relationships/v1/unmute", apiHRelationshipUnmute)
	r.Post("/api/relationships/v1/unmute", apiHRelationshipUnmute)
	r.Get("/api/relationships/v1/favorite", apiHRelationshipFavorite)
	r.Post("/api/relationships/v1/favorite", apiHRelationshipFavorite)
	r.Get("/api/relationships/v1/unfavorite", apiHRelationshipUnfavorite)
	r.Post("/api/relationships/v1/unfavorite", apiHRelationshipUnfavorite)
	r.Get("/api/messages/v2/get", apiHGetApiMessagesV2Get)
	r.Post("/api/messages/v3/delete", apiHPostApiMessagesV3Delete)
	r.Post("/api/messages/v1/friendOnlineStatus", apiHPostApiMessagesV1FriendOnlineStatus)
	r.Get("/api/messages/v1/favoriteFriendOnlineStatus", apiHGetApiMessagesV1FavoriteFriendOnlineStatus)

	r.Get("/api/playerReputation/v2/bulk", apiHGetApiPlayerReputationV2Bulk)
	r.Post("/api/playerReputation/v1/bulk", apiHPostApiPlayerReputationV1Bulk)
	r.Post("/api/playerReputation/v2/bulk", apiHPostApiPlayerReputationV2Bulk)
	r.Post("/api/PlayerCheer/v1/create", apiHPostApiPlayerCheerV1Create)
	r.Post("/api/PlayerCheer/v1/SetSelectedCheer", apiHPostApiPlayerCheerV1SetSelectedCheer)
	r.Get("/api/players/v1/progression/xpEarnedToday", apiHGetApiPlayersV1ProgressionXpEarnedToday)
	r.Post("/api/players/v1/progression/bulk", apiHPostApiPlayersV1ProgressionBulk)
	r.Post("/api/players/v2/progression/bulk", apiHPostApiPlayersV2ProgressionBulk)
	r.Get("/api/players/v2/progression/bulk", apiHGetApiPlayersV2ProgressionBulk)
	r.Post("/api/v1/progression/bulk", apiHPostApiV1ProgressionBulk)
	r.Get("/api/progressionEvents/active", apiHGetApiProgressionEventsActive)
	r.Get("/api/purchasableXpBoosts/activations", apiHGetApiPurchasableXpBoostsActivations)
	r.Get("/api/playerReputation/v1/{id}", apiHGetApiPlayerReputationV1ById)
	r.Get("/api/players/v1/progression/{id}", apiHGetApiPlayersV1ProgressionById)
	r.Get("/api/progressionEvents/event/{id}", apiHGetApiProgressionEventsEventById)
	r.Get("/api/progressionEvents/record/{id}", apiHGetApiProgressionEventsRecordById)

	r.Get("/outfits/me", apiHGetOutfitsMe)
	r.Put("/outfits/me", apiHPutOutfitsMe)
	r.Post("/outfits/bulk", apiHPostOutfitsBulk)
	r.Get("/outfits/me/saved", apiHGetOutfitsMeSaved)

	r.Get("/api/PlayerReporting/v1/moderationBlockDetails", apiHGetApiPlayerReportingV1ModerationBlockDetails)
	r.Post("/api/PlayerReporting/v1/moderationBlockDetails", apiHGetApiPlayerReportingV1ModerationBlockDetails)
	r.Get("/api/PlayerReporting/v1/voteToKickReasons", apiHGetApiPlayerReportingV1VoteToKickReasons)
	r.Post("/api/PlayerReporting/v1/referee", apiHPostApiPlayerReportingV1Referee)
	r.Get("/api/referee/files", apiHGetApiRefereeFiles)
	r.Post("/api/PlayerReporting/v1/hile", apiHPostApiPlayerReportingV1Hile)
	r.Post("/api/PlayerReporting/v3/create", apiHPostApiPlayerReportingV3Create)
	r.Post("/api/chatreport/createChatReport", apiHPostApiChatreportCreateChatReport)
	r.Post("/api/PlayerReporting/v3/voteToKick", apiHPostApiPlayerReportingV3VoteToKick)
	r.Post("/api/PlayerReporting/v1/instantKick", apiHPostApiPlayerReportingV1InstantKick)
	r.Post("/api/PlayerReporting/v1/roomModKick", apiHPostApiPlayerReportingV1RoomModKick)
	r.Post("/api/playerwarnings", apiHPostApiPlayerwarnings)
	r.Post("/api/PlayerReporting/v1/deviceId", apiHPostApiPlayerReportingV1DeviceId)
	r.Post("/api/customAvatarItems/v1/{id}/report", apiHPostApiCustomAvatarItemsV1ByIdReport)
	r.Post("/api/inventions/v1/report", apiHPostApiInventionsV1Report)
	r.Post("/api/playerevents/v1/report", apiHPostApiPlayereventsV1Report)
	r.Post("/api/images/v1/{id}/report", apiHPostApiImagesV1ByIdReport)

	r.Post("/api/avatar/v2/gifts/generate", apiHPostApiAvatarV2GiftsGenerate)
	r.Post("/api/avatar/v1/lockeditems/bulk", apiHPostApiAvatarV1LockeditemsBulk)
	r.Get("/api/customAvatarItems/v1/isCreationAllowedForAccount", apiHGetApiCustomAvatarItemsV1IsCreationAllowedForAccount)
	r.Get("/api/customAvatarItems/v1/isCreationEnabled", apiHGetApiCustomAvatarItemsV1IsCreationEnabled)
	r.Get("/api/customAvatarItems/v1/isRenderingEnabled", apiHGetApiCustomAvatarItemsV1IsRenderingEnabled)
	r.Get("/api/customAvatarItems/v1/minPriceForPublicItem", apiHGetApiCustomAvatarItemsV1MinPriceForPublicItem)
	r.Post("/api/customAvatarItems/GetCustomAvatarItemCurrentSavesForLegacyAvatarItems", apiHPostApiCustomAvatarItemsGetCustomAvatarItemCurrentSavesForLegacyAvatarItems)
	r.Get("/api/equipment/v2/getUnlocked", apiHGetApiEquipmentV2GetUnlocked)
	r.Get("/api/consumables/v2/getUnlocked", apiHGetApiConsumablesV2GetUnlocked)
	r.Get("/api/roomkeys/v1/mine", apiHGetApiRoomkeysV1Mine)
	r.Get("/api/roomkeys/v1/room", apiHGetApiRoomkeysV1Room)
	r.Get("/api/quickPlay/v1/getandclear", apiHGetApiQuickPlayV1Getandclear)
	r.Get("/api/rooms/v1/filters", apiHGetApiRoomsV1Filters)
	r.Post("/api/rooms/v1/verifyRole", apiHPostApiRoomsV1VerifyRole)
	r.Get("/iam/me/channels/{type}", apiHGetIamMeChannelsByType)
	r.Get("/api/players/v1/playerPhotoTaggingSetting", apiHGetApiPlayersV1PlayerPhotoTaggingSetting)
	r.Put("/api/players/v1/playerPhotoTaggingSetting", apiHPutApiPlayersV1PlayerPhotoTaggingSetting)
}
