package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Mirrors routes/match.py: presence, room instances and game invites.
// r is already prefixed "/match".

const (
	matchPresenceCat       = "match_presence"
	matchInstancesCat      = "match_instances"
	matchInvitesCat        = "match_invites"
	matchSettingsCat       = "match_playersettings"
	matchSharedSettingsCat = "playersettings"
	matchRoomsCat          = "rooms"
	matchSubroomsCat       = "room_subrooms"
	matchDormsCat          = "room_dorms"
	matchBansCat           = "room_bans"
	matchRelationshipsCat  = "api_relationships"
	matchAuthRefreshCat    = "auth_refresh"
	matchInteractionsCat   = "room_interactions"
	matchPlayerEventsCat   = "playerevents"
	matchEventAttendeesCat = "event_attendees"
	matchClubsCat          = "clubs"
	matchClubMembersCat    = "club_members"

	matchTTLSeconds       = 300
	matchTTLRefreshWindow = 60
	matchDefaultRegion    = DefaultPhotonRegion
	matchPhotonAsset      = "photon.json"

	matchRoleCoowner = 30
	matchRoleCreator = 255
	matchFriendType  = 3

	matchErrorNone              = 0
	matchErrorNotFound          = 20
	matchErrorNotAdmitted       = 25
	matchErrorNotOnline         = 2
	matchErrorInsufficientSpace = 3
	matchErrorEventPrivate      = 35
	matchErrorInviteExpired     = 40
	matchErrorBanned            = 55
	matchErrorAlreadyThere      = 17
	matchErrorJoinNotPermitted  = 76

	matchEmptyCorrelationID = "00000000-0000-0000-0000-000000000000"
)

var matchPhotonKeys = [][2]string{
	{"photonRealtimeAppId", "PHOTON_REALTIME_APP_ID"},
	{"photonVoiceAppId", "PHOTON_VOICE_APP_ID"},
	{"photonChatAppId", "PHOTON_CHAT_APP_ID"},
	{"photonRegion", "PHOTON_REGION"},
}

var matchInstanceKeys = []string{
	"roomInstanceId", "roomId", "subRoomId", "roomInstanceType", "location",
	"dataBlob", "eventId", "clubId", "roomCode", "photonRegion",
	"photonRegionId", "photonRoomId", "name", "maxCapacity", "isFull",
	"isPrivate", "isInProgress", "EncryptVoiceChat",
}

var matchPlayerKeys = []string{
	"playerId", "isOnline", "errorCode", "roomInstance", "appVersion",
	"deviceClass", "statusVisibility", "vrMovementMode", "platform",
	"photonAuthToken", "photonRealtimeAppId", "photonVoiceAppId",
	"photonChatAppId", "photonRegion", "photonRoomId", "voiceConnectionInfo",
	"voiceServerId", "experiments",
}

func matchPhotonConfig() Obj {
	config := Obj{
		"photonRealtimeAppId": "",
		"photonVoiceAppId":    "",
		"photonChatAppId":     "",
		"photonRegion":        matchDefaultRegion,
	}
	if raw, ok := ReadStatic(matchPhotonAsset); ok && len(raw) > 0 {
		if parsedAny, err := DecodeJSONBytes(raw); err == nil {
			if parsed := AsObj(parsedAny); parsed != nil {
				for key := range config {
					if value, isStr := parsed[key].(string); isStr && strings.TrimSpace(value) != "" {
						config[key] = strings.TrimSpace(value)
					}
				}
			}
		}
	}
	for _, pair := range matchPhotonKeys {
		if value := os.Getenv(pair[1]); value != "" && strings.TrimSpace(value) != "" {
			config[pair[0]] = strings.TrimSpace(value)
		}
	}
	config["photonRegion"] = NormalizePhotonRegion(config["photonRegion"])
	return config
}

func matchPhotonRegion() string {
	v, _ := matchPhotonConfig()["photonRegion"].(string)
	return v
}

func matchNow() time.Time {
	return NowUTC()
}

func matchIso(moment time.Time) string {
	return IsoNoMicro(moment)
}

func matchIsoNow() string {
	return matchIso(matchNow())
}

func matchParseIntString(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	start := 0
	if s[0] == '+' || s[0] == '-' {
		start = 1
		if len(s) == 1 {
			return 0, false
		}
	}
	part := s[start:]
	for i := 0; i < len(part); i++ {
		ch := part[i]
		if ch == '_' {
			if i == 0 || i == len(part)-1 || part[i-1] == '_' {
				return 0, false
			}
		} else if ch < '0' || ch > '9' {
			return 0, false
		}
	}
	clean := s[:start] + strings.ReplaceAll(part, "_", "")
	n, err := strconv.Atoi(clean)
	if err != nil {
		return 0, false
	}
	return n, true
}

// matchParseInt mirrors python _parse_int: int(str(value).strip()) or None.
func matchParseInt(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	if _, isBool := value.(bool); isBool {
		return 0, false
	}
	return matchParseIntString(strings.TrimSpace(AsStr(value)))
}

func matchInt(value any, def int) int {
	if parsed, ok := matchParseInt(value); ok {
		return parsed
	}
	return def
}

// matchBool mirrors python _bool.
func matchBool(value any, def bool) bool {
	if value == nil {
		return def
	}
	if s, ok := value.(string); ok && s == "" {
		return def
	}
	if b, ok := value.(bool); ok {
		return b
	}
	switch Casefold(strings.TrimSpace(AsStr(value))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func matchStrOrEmpty(value any) string {
	if Truthy(value) {
		return AsStr(value)
	}
	return ""
}

func matchField(fields url.Values, names ...string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lowered := map[string][]string{}
	for _, k := range keys {
		lowered[Casefold(k)] = fields[k]
	}
	for _, name := range names {
		if values, ok := lowered[Casefold(name)]; ok && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

// matchForm mirrors python _form: urlencoded or multipart fields.
func matchForm(c *Ctx) url.Values {
	fields := c.PostForm()
	if strings.Contains(Casefold(c.R.Header.Get("Content-Type")), "multipart/form-data") {
		out := url.Values{}
		for k, vs := range fields {
			cp := make([]string, len(vs))
			copy(cp, vs)
			out[k] = cp
		}
		for _, up := range c.AllUploads() {
			if up.Filename == "" {
				out[up.Name] = append(out[up.Name], string(up.Data))
			}
		}
		return out
	}
	if len(fields) == 0 {
		// Python _form falls back to parse_qs on the raw body when the
		// content type is not a form type (or form parsing fails).
		if vals, _ := url.ParseQuery(string(c.Body())); len(vals) > 0 {
			return vals
		}
	}
	return fields
}

// matchBodyValue mirrors python _body_value: JSON object body only when the
// content type mentions json; malformed / non-object bodies are empty.
func matchBodyValue(c *Ctx) Obj {
	if !strings.Contains(Casefold(c.R.Header.Get("Content-Type")), "json") {
		return Obj{}
	}
	v, err := c.JSONBody()
	if err != nil {
		return Obj{}
	}
	if o, ok := v.(Obj); ok && o != nil {
		return o
	}
	return Obj{}
}

func matchJSONField(body Obj, names ...string) any {
	if body == nil {
		return nil
	}
	lowered := map[string]any{}
	for _, k := range SortedKeys(body) {
		lowered[Casefold(k)] = body[k]
	}
	for _, name := range names {
		if v, ok := lowered[Casefold(name)]; ok {
			return v
		}
	}
	return nil
}

func matchAuth(c *Ctx) (int, Obj, bool) {
	return c.Auth()
}

func matchEmpty(c *Ctx) {
	c.Empty(200)
}

func matchExpiry() string {
	return matchIso(matchNow().Add(time.Duration(matchTTLSeconds) * time.Second))
}

func matchSetDefault(rec Obj, key string, value any) {
	if _, ok := rec[key]; !ok {
		rec[key] = value
	}
}

func matchGetOr(rec Obj, key string, def any) any {
	if rec == nil {
		return def
	}
	if v, ok := rec[key]; ok {
		return v
	}
	return def
}

func matchIsPublicAccess(v int) bool {
	return v == 1 || v == 2
}

// ---------------------------------------------------------------------------
// Presence
// ---------------------------------------------------------------------------

func matchPresence(accountID int) Obj {
	return ReadRecord(matchPresenceCat, accountID)
}

func matchLive(record Obj) bool {
	if record == nil {
		return false
	}
	var expires any
	if v, ok := record["ExpiresAt"]; ok {
		expires = v
	} else if v2, ok2 := record["expiresAt"]; ok2 {
		expires = v2
	}
	if expires == nil {
		return true
	}
	switch expires.(type) {
	case bool:
		f := 0.0
		if expires.(bool) {
			f = 1
		}
		return f > float64(time.Now().UnixNano())/1e9
	case int, int64, uint64, float64, json.Number:
		return AsFloat(expires, 0) > float64(time.Now().UnixNano())/1e9
	}
	if t, ok := ParseISO(AsStr(expires)); ok {
		return t.After(matchNow())
	}
	return true
}

func matchWritePresence(accountID int, record Obj) {
	record["AccountId"] = accountID
	matchSetDefault(record, "ExpiresAt", matchExpiry())
	WriteRecord(matchPresenceCat, accountID, record)
}

func matchRefreshPresence(record Obj) {
	expires, present := record["ExpiresAt"]
	s, isStr := expires.(string)
	if !present || !isStr {
		record["ExpiresAt"] = matchExpiry()
		return
	}
	moment, ok := ParseISO(s)
	if !ok {
		record["ExpiresAt"] = matchExpiry()
		return
	}
	if moment.Sub(matchNow()).Seconds() < float64(matchTTLRefreshWindow) {
		record["ExpiresAt"] = matchExpiry()
	}
}

func matchInstanceFor(record Obj) Obj {
	if record == nil {
		return nil
	}
	instanceID, ok := matchParseInt(record["RoomInstanceId"])
	if !ok || instanceID == 0 {
		return nil
	}
	if stored := ReadRecord(matchInstancesCat, instanceID); stored != nil {
		return stored
	}
	region := matchPhotonRegion()
	return Obj{
		"roomInstanceId":    instanceID,
		"roomId":            matchInt(record["RoomId"], 0),
		"subRoomId":         matchInt(record["SubRoomId"], 0),
		"roomInstanceType":  0,
		"location":          DefaultSubroomSceneID,
		"dataBlob":          "",
		"eventId":           0,
		"clubId":            0,
		"roomCode":          "",
		"photonRegion":      region,
		"photonRegionId":    region,
		"photonRoomId":      "",
		"name":              "",
		"maxCapacity":       16,
		"isPrivate":         false,
		"isInProgress":      false,
		"matchmakingPolicy": 0,
		"createdAt":         "",
		"EncryptVoiceChat":  false,
	}
}

func matchPlayersIn(instanceID int) []int {
	found := []int{}
	for _, record := range IterRecords(matchPresenceCat) {
		if !matchLive(record) || matchInt(record["RoomInstanceId"], 0) != instanceID {
			continue
		}
		if account, ok := matchParseInt(record["AccountId"]); ok {
			found = append(found, account)
		}
	}
	sort.Ints(found)
	out := make([]int, 0, len(found))
	for i, v := range found {
		if i == 0 || v != found[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func matchIsFull(instance Obj) bool {
	if instance == nil {
		return false
	}
	capacity := matchInt(instance["maxCapacity"], 16)
	if capacity <= 0 {
		return false
	}
	return len(matchPlayersIn(matchInt(instance["roomInstanceId"], 0))) >= capacity
}

func matchInstanceDTO(instance Obj) Obj {
	if instance == nil {
		return nil
	}
	result := Obj{}
	for _, key := range matchInstanceKeys {
		value := instance[key]
		switch key {
		case "isFull":
			result[key] = matchIsFull(instance)
		case "isPrivate", "isInProgress", "EncryptVoiceChat":
			result[key] = Truthy(value)
		case "location":
			result[key] = NormalizeSceneID(value)
		case "photonRegion", "photonRegionId":
			result[key] = NormalizePhotonRegion(value)
		case "name", "dataBlob", "roomCode", "photonRoomId":
			if s, ok := value.(string); ok {
				result[key] = s
			} else {
				result[key] = ""
			}
		case "roomInstanceId", "roomId", "subRoomId", "roomInstanceType", "eventId", "clubId", "maxCapacity":
			result[key] = matchInt(value, 0)
		default:
			result[key] = value
		}
	}
	return result
}

func matchInstanceDTOV2(instance Obj) Obj {
	if instance == nil {
		return nil
	}
	return Obj{
		"RoomInstanceId":    matchInt(instance["roomInstanceId"], 0),
		"RoomId":            matchInt(instance["roomId"], 0),
		"SubRoomId":         matchInt(instance["subRoomId"], 0),
		"Location":          NormalizeSceneID(instance["location"]),
		"EventId":           matchInt(instance["eventId"], 0),
		"ClubId":            matchInt(instance["clubId"], 0),
		"RoomCode":          matchStrOrEmpty(instance["roomCode"]),
		"Name":              matchStrOrEmpty(instance["name"]),
		"MaxCapacity":       matchInt(instance["maxCapacity"], 0),
		"IsFull":            matchIsFull(instance),
		"IsPrivate":         Truthy(instance["isPrivate"]),
		"IsInProgress":      Truthy(instance["isInProgress"]),
		"EncryptVoiceChat":  Truthy(instance["EncryptVoiceChat"]),
		"RoomInstanceType":  matchInt(instance["roomInstanceType"], 0),
		"MatchmakingPolicy": matchInt(instance["matchmakingPolicy"], 0),
	}
}

func matchCallerVersion(claims Obj) string {
	if claims == nil {
		return ""
	}
	value := claims["ver"]
	if value == nil {
	} else if s, ok := value.(string); ok && s == "" {
	} else {
		return matchStrOrEmpty(value)
	}
	if recRoom := AsObj(claims["rn"]); recRoom != nil {
		value = recRoom["ver"]
	} else {
		value = claims["rn.ver"]
	}
	return matchStrOrEmpty(value)
}

func matchLatestAccountVersion(accountID int) string {
	bestAt := -1
	best := ""
	for _, record := range IterRecords(matchAuthRefreshCat) {
		if record == nil || matchInt(record["accountId"], 0) != accountID {
			continue
		}
		version := matchStrOrEmpty(record["ver"])
		if version == "" {
			continue
		}
		if issued := matchInt(record["issuedAt"], 0); issued > bestAt {
			bestAt = issued
			best = version
		}
	}
	return best
}

func matchPlayerDTO(accountID int, callerVersion string) Obj {
	record := matchPresence(accountID)
	online := matchLive(record)
	var storedVersion string
	var deviceClass, statusVisibility, vrMovementMode, platform any
	if record != nil {
		storedVersion = matchStrOrEmpty(record["appVersion"])
		deviceClass = record["deviceClass"]
		statusVisibility = record["statusVisibility"]
		vrMovementMode = record["vrMovementMode"]
		platform = record["platform"]
	}
	var roomInstance any
	if online {
		if dto := matchInstanceDTO(matchInstanceFor(record)); dto != nil {
			roomInstance = dto
		}
	}
	appVersion := storedVersion
	if appVersion == "" {
		appVersion = callerVersion
	}
	if appVersion == "" {
		appVersion = matchLatestAccountVersion(accountID)
	}
	return Obj{
		"playerId":            accountID,
		"isOnline":            online,
		"errorCode":           matchErrorNone,
		"roomInstance":        roomInstance,
		"appVersion":          appVersion,
		"deviceClass":         matchInt(deviceClass, 0),
		"statusVisibility":    matchInt(statusVisibility, 0),
		"vrMovementMode":      matchInt(vrMovementMode, 0),
		"platform":            matchInt(platform, 0),
		"photonAuthToken":     nil,
		"photonRealtimeAppId": nil,
		"photonVoiceAppId":    nil,
		"photonChatAppId":     nil,
		"photonRegion":        nil,
		"photonRoomId":        nil,
		"voiceConnectionInfo": nil,
		"voiceServerId":       nil,
		"experiments":         nil,
	}
}

func matchUpdatePresence(accountID int, changes Obj) {
	record := matchPresence(accountID)
	if !matchLive(record) {
		return
	}
	if record == nil {
		record = Obj{}
	}
	for k, v := range changes {
		record[k] = v
	}
	matchWritePresence(accountID, record)
}

// ---------------------------------------------------------------------------
// Rooms, bans, friends, events and clubs (read-only projections)
// ---------------------------------------------------------------------------

func matchRoom(roomKey any) Obj {
	if parsed, ok := matchParseInt(roomKey); ok {
		record := ReadRecord(matchRoomsCat, parsed)
		if record != nil && record["RoomId"] != nil {
			return record
		}
	}
	if roomKey == nil {
		return nil
	}
	wanted := Casefold(strings.TrimSpace(AsStr(roomKey)))
	if wanted == "" {
		return nil
	}
	for _, record := range IterRecords(matchRoomsCat) {
		if record == nil || record["RoomId"] == nil {
			continue
		}
		var nameStr string
		if v, present := record["Name"]; present {
			if v == nil {
				nameStr = "None"
			} else {
				nameStr = AsStr(v)
			}
		}
		if Casefold(strings.TrimSpace(nameStr)) == wanted {
			return record
		}
	}
	return nil
}

func matchRoleOf(room Obj, accountID int) int {
	if matchInt(room["CreatorAccountId"], 0) == accountID {
		return matchRoleCreator
	}
	role := 0
	for _, entryAny := range AsArr(room["Roles"]) {
		if entry := AsObj(entryAny); entry != nil && matchInt(entry["AccountId"], 0) == accountID {
			if r := matchInt(entry["Role"], 0); r > role {
				role = r
			}
		}
	}
	return role
}

func matchIsManager(room Obj, claims Obj, accountID int) bool {
	role := matchRoleOf(room, accountID)
	return role == matchRoleCreator || role == matchRoleCoowner ||
		HasRole(claims, "moderator") || HasRole(claims, "developer")
}

func matchCanEnterRoom(room Obj, claims Obj, accountID int) bool {
	if matchIsPublicAccess(matchInt(room["Accessibility"], 0)) {
		return true
	}
	if HasRole(claims, "moderator") || HasRole(claims, "developer") {
		return true
	}
	if matchRoleOf(room, accountID) != 0 {
		return true
	}
	roomID := matchInt(room["RoomId"], 0)
	if presence := ReadRecord(matchPresenceCat, accountID); presence != nil && matchInt(presence["RoomId"], 0) == roomID {
		return true
	}
	for _, invite := range IterRecords(matchInvitesCat) {
		if invite == nil || !matchBool(invite["Active"], true) {
			continue
		}
		if matchInt(invite["ToPlayerId"], 0) == accountID && matchInt(invite["RoomId"], 0) == roomID {
			return true
		}
	}
	return false
}

func matchIsBanned(roomID int, accountID int) bool {
	for _, record := range IterRecords(matchBansCat) {
		if record == nil || !Truthy(record["Active"]) {
			continue
		}
		if matchInt(record["RoomId"], 0) != roomID || matchInt(record["BannedPlayerId"], 0) != accountID {
			continue
		}
		expired := false
		if expires, ok := record["ExpiresAt"].(string); ok && expires != "" {
			if t, parsed := ParseISO(expires); parsed && !t.After(matchNow()) {
				expired = true
			}
		}
		if expired {
			continue
		}
		return true
	}
	return false
}

func matchMutualFriend(accountID int, targetID int) bool {
	if accountID == targetID || targetID <= 0 {
		return false
	}
	own := ReadRecord(matchRelationshipsCat, accountID)
	if own == nil {
		own = Obj{}
	}
	theirs := ReadRecord(matchRelationshipsCat, targetID)
	if theirs == nil {
		theirs = Obj{}
	}
	ownRow := AsObj(own[strconv.Itoa(targetID)])
	theirRow := AsObj(theirs[strconv.Itoa(accountID)])
	return ownRow != nil && matchInt(ownRow["RelationshipType"], 0) == matchFriendType &&
		theirRow != nil && matchInt(theirRow["RelationshipType"], 0) == matchFriendType
}

func matchEvent(eventID any) Obj {
	parsed, ok := matchParseInt(eventID)
	if !ok {
		return nil
	}
	return ReadRecord(matchPlayerEventsCat, parsed)
}

func matchEventInvited(eventID int, accountID int) bool {
	store := ReadRecord(matchEventAttendeesCat, eventID)
	if store == nil {
		return false
	}
	responses := AsObj(store["responses"])
	if responses == nil {
		return false
	}
	_, ok := responses[strconv.Itoa(accountID)]
	return ok
}

func matchClub(clubID any) Obj {
	parsed, ok := matchParseInt(clubID)
	if !ok {
		return nil
	}
	if direct := ReadRecord(matchClubsCat, parsed); direct != nil {
		return direct
	}
	for _, record := range IterRecords(matchClubsCat) {
		if record != nil && matchInt(record["ClubId"], 0) == parsed {
			return record
		}
	}
	return nil
}

func matchClubhouseRoomID(club Obj) int {
	for _, key := range []string{"ClubhouseRoomId", "RoomId", "clubhouseRoomId", "roomId"} {
		if value, ok := matchParseInt(club[key]); ok && value != 0 {
			return value
		}
	}
	return 0
}

func matchIsTrue(value any) bool {
	b, ok := value.(bool)
	return ok && b
}

func matchClubPublic(club Obj) bool {
	accessibility := matchInt(club["Accessibility"], 1)
	if matchIsTrue(club["IsPrivate"]) || matchIsTrue(club["SubscriptionRequired"]) {
		return false
	}
	if matchIsTrue(club["IsPlus"]) || matchIsTrue(club["IsRRPlus"]) {
		return false
	}
	return matchIsPublicAccess(accessibility) || accessibility == 0
}

func matchClubMember(clubID int, accountID int) bool {
	direct := ReadRecord(matchClubMembersCat, fmt.Sprintf("%d_%d", clubID, accountID))
	if direct != nil {
		return matchBool(direct["IsMember"], true) && !matchBool(direct["Banned"], false)
	}
	for _, record := range IterRecords(matchClubMembersCat) {
		if record == nil || matchInt(record["ClubId"], 0) != clubID {
			continue
		}
		var memberVal any
		if v, present := record["AccountId"]; present {
			memberVal = v
		} else {
			memberVal = record["PlayerId"]
		}
		if member, ok := matchParseInt(memberVal); ok && member == accountID {
			return !matchBool(record["Banned"], false)
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Room instances and matchmaking
// ---------------------------------------------------------------------------

func matchSubroom(roomID int, subRoomID int) Obj {
	if subRoomID > 0 {
		record := ReadRecord(matchSubroomsCat, subRoomID)
		if record != nil && matchInt(record["RoomId"], 0) == roomID {
			return record
		}
	}
	for _, record := range IterRecords(matchSubroomsCat) {
		if record != nil && matchInt(record["RoomId"], 0) == roomID {
			return record
		}
	}
	return nil
}

func matchDormRoomID(accountID int) int {
	for _, record := range IterRecords(matchDormsCat) {
		if record != nil && matchInt(record["AccountId"], 0) == accountID {
			if roomID, ok := matchParseInt(record["RoomId"]); ok && roomID != 0 {
				return roomID
			}
		}
	}
	return 0
}

func matchCreateInstance(roomID int, subRoomID int, eventID int, clubID int, private bool) Obj {
	instanceID := NextNumericID1(matchInstancesCat)
	room := matchRoom(roomID)
	if room == nil {
		room = Obj{}
	}
	subroom := matchSubroom(roomID, subRoomID)
	if subroom == nil {
		subroom = Obj{}
	}
	actualSubRoom := matchInt(subroom["SubRoomId"], subRoomID)
	capacity := matchInt(subroom["MaxPlayers"], matchInt(room["MaxPlayers"], 16))
	name := matchStrOrEmpty(room["Name"])
	roomInstanceType := 0
	if Truthy(room["IsDorm"]) {
		roomInstanceType = 1
	}
	dataBlob := ""
	if Truthy(subroom["RoomDataBlob"]) {
		dataBlob = AsStr(subroom["RoomDataBlob"])
	} else if Truthy(subroom["DataBlob"]) {
		dataBlob = AsStr(subroom["DataBlob"])
	}
	regionVal := room["PhotonRegion"]
	if !Truthy(regionVal) {
		regionVal = matchPhotonRegion()
	}
	regionIDVal := room["PhotonRegionId"]
	if !Truthy(regionIDVal) {
		regionIDVal = matchPhotonRegion()
	}
	instanceName := ""
	if name != "" {
		instanceName = "^" + name
	}
	record := Obj{
		"roomInstanceId":    instanceID,
		"roomId":            roomID,
		"subRoomId":         actualSubRoom,
		"roomInstanceType":  roomInstanceType,
		"location":          NormalizeSceneID(subroom["UnitySceneId"]),
		"dataBlob":          dataBlob,
		"eventId":           eventID,
		"clubId":            clubID,
		"roomCode":          matchStrOrEmpty(room["RoomCode"]),
		"photonRegion":      NormalizePhotonRegion(regionVal),
		"photonRegionId":    NormalizePhotonRegion(regionIDVal),
		"photonRoomId":      UUID4(),
		"name":              instanceName,
		"maxCapacity":       capacity,
		"isPrivate":         private,
		"isInProgress":      false,
		"matchmakingPolicy": 0,
		"createdAt":         matchIsoNow(),
		"EncryptVoiceChat":  Truthy(matchGetOr(room, "EncryptVoiceChat", false)),
	}
	WriteRecord(matchInstancesCat, instanceID, record)
	return record
}

func matchJoinableInstance(roomID int, subRoomID int, eventID int, clubID int, excludeInstanceID int, private bool) Obj {
	subroom := matchSubroom(roomID, subRoomID)
	wantedSubRoom := subRoomID
	if subroom != nil {
		wantedSubRoom = matchInt(subroom["SubRoomId"], subRoomID)
	}
	for _, record := range IterRecords(matchInstancesCat) {
		if record == nil {
			continue
		}
		if matchInt(record["roomId"], 0) != roomID {
			continue
		}
		if matchInt(record["subRoomId"], 0) != wantedSubRoom {
			continue
		}
		if matchInt(record["eventId"], 0) != eventID || matchInt(record["clubId"], 0) != clubID {
			continue
		}
		if excludeInstanceID != 0 && matchInt(record["roomInstanceId"], 0) == excludeInstanceID {
			continue
		}
		if matchBool(record["isPrivate"], false) != private {
			continue
		}
		if matchInt(record["matchmakingPolicy"], 0) == 2 {
			continue
		}
		if matchIsFull(record) {
			continue
		}
		return record
	}
	return matchCreateInstance(roomID, subRoomID, eventID, clubID, private)
}

func matchRoomStats(room Obj) Obj {
	raw := AsObj(room["Stats"])
	if raw == nil {
		raw = Obj{}
	}
	return Obj{
		"CheerCount":    matchInt(raw["CheerCount"], 0),
		"FavoriteCount": matchInt(raw["FavoriteCount"], 0),
		"VisitorCount":  matchInt(raw["VisitorCount"], 0),
		"VisitCount":    matchInt(raw["VisitCount"], 0),
	}
}

func matchRecordRoomVisit(roomID int, accountID int) {
	if roomID <= 0 {
		return
	}
	room := ReadRecord(matchRoomsCat, roomID)
	if room == nil || Truthy(room["IsDorm"]) {
		return
	}
	stats := matchRoomStats(room)
	stats["VisitCount"] = AsInt(stats["VisitCount"], 0) + 1
	interactionKey := fmt.Sprintf("%d_%d", roomID, accountID)
	if ReadRecord(matchInteractionsCat, interactionKey) == nil {
		stats["VisitorCount"] = AsInt(stats["VisitorCount"], 0) + 1
		WriteRecord(matchInteractionsCat, interactionKey, Obj{
			"AccountId":     accountID,
			"RoomId":        roomID,
			"Cheered":       false,
			"Favorited":     false,
			"LastVisitedAt": matchIsoNow(),
		})
	}
	room["Stats"] = stats
	WriteRecord(matchRoomsCat, roomID, room)
}

func matchFriendIDs(accountID int) []int {
	store := ReadRecord(matchRelationshipsCat, accountID)
	if store == nil {
		store = Obj{}
	}
	found := []int{}
	for _, raw := range SortedKeys(store) {
		row := AsObj(store[raw])
		if row != nil && matchInt(row["RelationshipType"], 0) == matchFriendType {
			if parsed, ok := matchParseInt(raw); ok && parsed > 0 {
				found = append(found, parsed)
			}
		}
	}
	return found
}

func matchPresenceInstancePayload(instance Obj) Obj {
	dto := matchInstanceDTO(instance)
	if dto == nil {
		return nil
	}
	dto["dataBlob"] = ""
	dto["photonRoomId"] = ""
	delete(dto, "photonRegion")
	return dto
}

func matchNotifyFriendsPresence(accountID int) {
	friends := matchFriendIDs(accountID)
	if len(friends) == 0 {
		return
	}
	record := matchPresence(accountID)
	if record == nil {
		record = Obj{}
	}
	var instance Obj
	if matchLive(record) {
		instance = matchInstanceFor(record)
	}
	var instancePayload any
	if payload := matchPresenceInstancePayload(instance); payload != nil {
		instancePayload = payload
	}
	appVersion := matchStrOrEmpty(record["appVersion"])
	if appVersion == "" {
		appVersion = matchLatestAccountVersion(accountID)
	}
	Notify("PresenceUpdate", friends, Obj{
		"playerId":         accountID,
		"statusVisibility": matchInt(record["statusVisibility"], 0),
		"deviceClass":      matchInt(record["deviceClass"], 0),
		"vrMovementMode":   matchInt(record["vrMovementMode"], 0),
		"roomInstance":     instancePayload,
		"isOnline":         instance != nil,
		"appVersion":       appVersion,
	})
}

func matchIntOrNil(value any) any {
	n := matchInt(value, 0)
	if n == 0 {
		return nil
	}
	return n
}

func matchCommitPresence(accountID int, instance Obj, loginLock *string, claims Obj) {
	current := matchPresence(accountID)
	if current == nil {
		current = Obj{}
	}
	previousInstanceID := matchInt(current["RoomInstanceId"], 0)
	record := make(Obj, len(current))
	for k, v := range current {
		record[k] = v
	}
	var instRoomInstance, instRoomID, instSubRoomID any
	if instance != nil {
		instRoomInstance = instance["roomInstanceId"]
		instRoomID = instance["roomId"]
		instSubRoomID = instance["subRoomId"]
	}
	record["RoomInstanceId"] = matchIntOrNil(instRoomInstance)
	record["RoomId"] = matchIntOrNil(instRoomID)
	record["SubRoomId"] = matchIntOrNil(instSubRoomID)
	if loginLock != nil && *loginLock != "" {
		record["LoginLock"] = *loginLock
	}
	if claims != nil {
		if version := matchCallerVersion(claims); version != "" {
			record["appVersion"] = version
		}
		matchSetDefault(record, "platform", matchInt(claims["platform"], 0))
		matchSetDefault(record, "deviceClass", matchInt(claims["deviceClass"], 0))
	}
	matchWritePresence(accountID, record)
	if matchInt(record["RoomInstanceId"], 0) != previousInstanceID {
		if instance != nil {
			matchRecordRoomVisit(matchInt(instance["roomId"], 0), accountID)
		}
		matchNotifyFriendsPresence(accountID)
	}
}

func matchJoinResponse(instance Obj, errorCode int, correlationID string, v2 bool) Obj {
	if v2 {
		corr := correlationID
		if corr == "" {
			corr = matchEmptyCorrelationID
		}
		var roomInstance any
		if errorCode == matchErrorNone {
			if dto := matchInstanceDTOV2(instance); dto != nil {
				roomInstance = dto
			}
		}
		return Obj{
			"ErrorCode":     errorCode,
			"CorrelationId": corr,
			"RoomInstance":  roomInstance,
		}
	}
	result := 1
	if errorCode == matchErrorNone {
		result = 0
	}
	var roomInstance any
	if errorCode == matchErrorNone {
		if dto := matchInstanceDTO(instance); dto != nil {
			roomInstance = dto
		}
	}
	return Obj{
		"result":        result,
		"errorCode":     errorCode,
		"roomInstance":  roomInstance,
		"correlationId": correlationID,
	}
}

func matchJoinRoom(accountID int, claims Obj, roomKey any, subRoomID int, correlationID string, v2 bool, eventID int, clubID int, gateAccessibility bool, joinMode int) Obj {
	room := matchRoom(roomKey)
	if room == nil {
		return matchJoinResponse(nil, matchErrorNotFound, correlationID, v2)
	}
	roomID := matchInt(room["RoomId"], 0)
	if matchIsBanned(roomID, accountID) {
		return matchJoinResponse(nil, matchErrorBanned, correlationID, v2)
	}
	if gateAccessibility && !matchCanEnterRoom(room, claims, accountID) {
		return matchJoinResponse(nil, matchErrorNotAdmitted, correlationID, v2)
	}
	published := matchIsPublicAccess(matchInt(room["Accessibility"], 0))
	privateInstance := joinMode == 2 || !published
	currentID := 0
	if presence := matchPresence(accountID); presence != nil {
		currentID = matchInt(presence["RoomInstanceId"], 0)
	}
	var instance Obj
	if !published {
		instance = matchJoinableInstance(roomID, subRoomID, eventID, clubID, currentID, true)
	} else if privateInstance {
		instance = matchCreateInstance(roomID, subRoomID, eventID, clubID, true)
	} else {
		instance = matchJoinableInstance(roomID, subRoomID, eventID, clubID, currentID, false)
	}
	matchCommitPresence(accountID, instance, nil, claims)
	return matchJoinResponse(instance, matchErrorNone, correlationID, v2)
}

func matchTargetInstance(targetID int) Obj {
	record := matchPresence(targetID)
	if !matchLive(record) {
		return nil
	}
	return matchInstanceFor(record)
}

func matchJoinTarget(accountID int, claims Obj, targetID int, correlationID string, invite Obj, v2 bool) Obj {
	instance := matchTargetInstance(targetID)
	if instance == nil {
		return matchJoinResponse(nil, matchErrorNotOnline, correlationID, v2)
	}
	instanceID := matchInt(instance["roomInstanceId"], 0)
	currentID := 0
	if presence := matchPresence(accountID); presence != nil {
		currentID = matchInt(presence["RoomInstanceId"], 0)
	}
	if instanceID == currentID {
		return matchJoinResponse(nil, matchErrorAlreadyThere, correlationID, v2)
	}
	roomID := matchInt(instance["roomId"], 0)
	if matchIsBanned(roomID, accountID) {
		return matchJoinResponse(nil, matchErrorBanned, correlationID, v2)
	}
	if matchIsFull(instance) {
		return matchJoinResponse(nil, matchErrorInsufficientSpace, correlationID, v2)
	}
	matchCommitPresence(accountID, instance, nil, claims)
	if invite != nil {
		DeleteRecord(matchInvitesCat, matchInt(invite["RoomInviteId"], 0))
	}
	return matchJoinResponse(instance, matchErrorNone, correlationID, v2)
}

func matchInviteFrom(targetID int, accountID int) Obj {
	for _, record := range IterRecords(matchInvitesCat) {
		if record == nil || !matchBool(record["Active"], true) {
			continue
		}
		if matchInt(record["FromPlayerId"], 0) == targetID && matchInt(record["ToPlayerId"], 0) == accountID {
			return record
		}
	}
	return nil
}

func matchJoinMode(fields url.Values, body Obj) int {
	if value := matchField(fields, "JoinMode"); value != "" {
		return matchInt(value, 0)
	}
	return matchInt(matchJSONField(body, "JoinMode"), 0)
}

func matchResponseInstanceID(response Obj, v2 bool) int {
	var instanceAny any
	var idKey string
	if v2 {
		instanceAny = response["RoomInstance"]
		idKey = "RoomInstanceId"
	} else {
		instanceAny = response["roomInstance"]
		idKey = "roomInstanceId"
	}
	instance := AsObj(instanceAny)
	if instance == nil {
		return 0
	}
	return matchInt(instance[idKey], 0)
}

func matchCorrelation(fields url.Values, body Obj) string {
	if value := matchField(fields, "CorrelationId", "correlationId"); value != "" {
		return value
	}
	posted := matchJSONField(body, "CorrelationId", "correlationId")
	if posted == nil {
		return ""
	}
	return AsStr(posted)
}

func matchAdditionalPlayers(fields url.Values, body Obj) []int {
	value := matchField(fields, "AdditionalPlayerIds", "additionalPlayerIds")
	if value == "" {
		posted := matchJSONField(body, "AdditionalPlayerIds", "additionalPlayerIds")
		if arr := AsArr(posted); arr != nil {
			out := []int{}
			for _, item := range arr {
				if parsed, ok := matchParseInt(item); ok && parsed != 0 {
					out = append(out, matchInt(item, 0))
				}
			}
			return out
		}
		value = matchStrOrEmpty(posted)
	}
	out := []int{}
	for _, part := range strings.Split(value, ",") {
		if parsed, ok := matchParseInt(part); ok && parsed != 0 {
			out = append(out, parsed)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Player settings
// ---------------------------------------------------------------------------

func matchSetting(accountID int) bool {
	for _, category := range []string{matchSettingsCat, matchSharedSettingsCat} {
		record := ReadRecord(category, accountID)
		if record == nil {
			continue
		}
		stored := AsObj(record["Settings"])
		if stored != nil {
			if v, present := stored["avoidJuniors"]; present {
				return matchBool(v, false)
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Connection info and QoS
// ---------------------------------------------------------------------------

func matchHostPool(name string) []string {
	out := []string{}
	for _, item := range strings.Split(os.Getenv(name), ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func matchVoiceTarget(instanceID int, sandbox bool, rollout bool) (string, string) {
	live := matchHostPool("TACHYON_HOST_PORT")
	var pool []string
	var prefix string
	if sandbox {
		pool = matchHostPool("TACHYON_HOST_PORT_SANDBOX")
		if len(pool) == 0 {
			pool = live
		}
		prefix = "dev"
	} else if rollout {
		pool = matchHostPool("TACHYON_HOST_PORT_ROLLOUT")
		if len(pool) == 0 {
			pool = live
		}
		prefix = "rollout"
	} else {
		pool = live
		prefix = "tachyon"
	}
	if len(pool) == 0 || instanceID == 0 {
		return "", ""
	}
	idx := instanceID
	if idx < 0 {
		idx = -idx
	}
	index := idx % len(pool)
	return pool[index], fmt.Sprintf("%s-%d", prefix, index+1)
}

func matchRolloutBuild(claims Obj) bool {
	builds := os.Getenv("TACHYON_ROLLOUT_GAME_VERSIONS")
	if builds == "" {
		builds = os.Getenv("ROLLOUT_GAME_VERSIONS")
	}
	if builds == "" {
		builds = "20260323"
	}
	var version any
	if recRoom := AsObj(claims["rn"]); recRoom != nil {
		if v, present := recRoom["ver"]; present {
			version = v
		} else {
			version = recRoom["version"]
		}
	} else if v, present := claims["rn.ver"]; present {
		version = v
	} else if v2, present2 := claims["ver"]; present2 {
		version = v2
	} else {
		version = claims["appVersion"]
	}
	if version == nil {
		return false
	}
	versionStr := AsStr(version)
	for _, item := range strings.Split(builds, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" && trimmed == versionStr {
			return true
		}
	}
	return false
}

func matchEncodeToken(accountID int, claims Obj) (token string) {
	defer func() {
		if recover() != nil {
			token = ""
		}
	}()
	now := NowUnix()
	return EncodeJWT(Obj{
		"sub": strconv.Itoa(accountID),
		"rn":  Obj{"playerId": accountID},
		"iat": now,
		"exp": now + matchTTLSeconds,
	})
}

func matchTryWriteRecord(cat string, id any, rec Obj) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	WriteRecord(cat, id, rec)
	return true
}

func matchNotifySafe(kind string, recipients []int, payload Obj) {
	defer func() { _ = recover() }()
	Notify(kind, recipients, payload)
}

func matchOrChain(values ...any) any {
	for _, v := range values {
		if Truthy(v) {
			return v
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values[len(values)-1]
}

// ---------------------------------------------------------------------------
// Registration (python decorator order)
// ---------------------------------------------------------------------------

func registerMatch(r *Router) {
	r.Post("/player/login", matchPostPlayerLogin)
	r.Post("/player/exclusivelogin", matchPostPlayerExclusivelogin)
	r.Post("/player/verifylock", matchPostPlayerVerifylock)
	r.Post("/player/logout", matchPostPlayerLogout)
	r.Post("/player/notifydisconnect", matchPostPlayerNotifydisconnect)
	r.Get("/tachyon", matchGetTachyon)
	r.Get("/clubhousesearch/mostactivenow", matchGetClubhousesearchMostactivenow)
	r.Get("/player", matchGetPlayer)
	r.Post("/player", matchPostPlayer)
	r.Post("/player/heartbeat", matchPostPlayerHeartbeat)
	r.Put("/player/statusvisibility", matchPutPlayerStatusvisibility)
	r.Put("/player/vrmovementmode", matchPutPlayerVrMovementMode)
	r.Get("/player/avoidjuniors", matchGetPlayerAvoidjuniors)
	r.Put("/player/avoidjuniors", matchPutPlayerAvoidjuniors)
	r.Post("/matchmake/none", matchPostMatchmakeNone)
	r.Post("/matchmake/dorm", matchPostMatchmakeDorm)
	r.Post("/matchmake/club/{clubId}", matchPostMatchmakeClubByClubID)
	r.Post("/matchmake/event/{eventId}", matchPostMatchmakeEventByEventID)
	r.Post("/matchmake/player/{playerId}", matchPostMatchmakePlayerByPlayerID)
	r.Post("/matchmake/v2/player/{playerId}", matchPostMatchmakeV2PlayerByPlayerID)
	r.Post("/matchmake/invite/{inviteId}", matchPostMatchmakeInviteByInviteID)
	r.Post("/matchmake/instance/{instanceId}", matchPostMatchmakeInstanceByInstanceID)
	r.Post("/matchmake/room/{roomId}/{subRoomId}", matchPostMatchmakeRoomByRoomIDBySubRoomID)
	r.Post("/matchmake/room/{roomId}", matchPostMatchmakeRoomByRoomID)
	r.Post("/matchmake/v2/room/{roomId}/{subRoomId}", matchPostMatchmakeV2RoomByRoomIDBySubRoomID)
	r.Post("/matchmake/v2/room/{roomId}", matchPostMatchmakeV2RoomByRoomID)
	r.Get("/player/connection-info", matchGetPlayerConnectionInfo)
	r.Get("/player/qos", matchGetPlayerQos)
	r.Put("/player/photonregionpings", matchPutPlayerPhotonregionpings)
	r.Put("/player/gameserverregionpings", matchPutPlayerGameserverregionpings)
	r.Post("/invite", matchPostInvite)
	r.Post("/roominstance/{id}/reportjoinresult", matchPostRoominstanceByIDReportjoinresult)
	r.Put("/roominstance/{id}/inprogress", matchPutRoominstanceByIDInprogress)
	r.Put("/roominstance/{id}/matchpolicy", matchPutRoominstanceByIDMatchpolicy)
	r.Post("/roominstance/{id}/markprivate", matchPostRoominstanceByIDMarkprivate)
	r.Get("/room/{roomId}/instances", matchGetRoomByRoomIDInstances)
	r.Get("/rooms/requiring/developer", matchGetRoomsRequiringDeveloper)
	r.Get("/rooms/requiring/rrplus", matchGetRoomsRequiringRrplus)
}

// ---------------------------------------------------------------------------
// Presence lifecycle (public)
// ---------------------------------------------------------------------------

func matchPostPlayerLogin(c *Ctx) {
	fields := matchForm(c)
	lock := matchField(fields, "LoginLock", "loginLock")
	if accountID, claims, ok := matchAuth(c); ok {
		record := matchPresence(accountID)
		if record == nil {
			record = Obj{}
		}
		if !matchLive(record) {
			record = Obj{}
		}
		record["LoginLock"] = lock
		if version := matchCallerVersion(claims); version != "" {
			record["appVersion"] = version
		}
		matchSetDefault(record, "statusVisibility", matchInt(record["statusVisibility"], 0))
		matchSetDefault(record, "vrMovementMode", matchInt(record["vrMovementMode"], 0))
		matchSetDefault(record, "deviceClass", matchInt(claims["deviceClass"], 0))
		matchSetDefault(record, "platform", matchInt(claims["platform"], 0))
		if !Truthy(record["RoomInstanceId"]) {
			record["RoomInstanceId"] = nil
			record["RoomId"] = nil
			record["SubRoomId"] = nil
		}
		matchWritePresence(accountID, record)
	}
	matchEmpty(c)
}

func matchPostPlayerExclusivelogin(c *Ctx) {
	_ = matchForm(c)
	c.OK(Obj{"errorCode": matchErrorNone})
}

func matchPostPlayerVerifylock(c *Ctx) {
	_ = matchForm(c)
	matchEmpty(c)
}

func matchPostPlayerLogout(c *Ctx) {
	_ = matchForm(c)
	if accountID, _, ok := matchAuth(c); ok {
		record := matchPresence(accountID)
		if record != nil && matchInt(record["RoomInstanceId"], 0) != -2 {
			DeleteRecord(matchPresenceCat, accountID)
		}
		matchNotifyFriendsPresence(accountID)
	}
	matchEmpty(c)
}

func matchPostPlayerNotifydisconnect(c *Ctx) {
	fields := matchForm(c)
	player := matchInt(matchField(fields, "PlayerId", "playerId"), 0)
	instance := matchInt(matchField(fields, "RoomInstanceId", "roomInstanceId"), 0)
	if player != 0 || instance != 0 {
		Notify("PlayerDisconnected", []int{player}, Obj{"PlayerId": player, "RoomInstanceId": instance})
	}
	matchEmpty(c)
}

func matchGetTachyon(c *Ctx) {
	accountID, ok := matchParseInt(c.Query("id"))
	if !ok {
		c.OK(0)
		return
	}
	record := matchPresence(accountID)
	if !matchLive(record) {
		c.OK(0)
		return
	}
	c.OK(matchInt(record["RoomInstanceId"], 0))
}

func matchGetClubhousesearchMostactivenow(c *Ctx) {
	counts := map[[2]int]int{}
	order := [][2]int{}
	for _, instance := range IterRecords(matchInstancesCat) {
		if instance == nil {
			continue
		}
		clubID := matchInt(instance["clubId"], 0)
		roomID := matchInt(instance["roomId"], 0)
		if clubID <= 0 || roomID <= 0 {
			continue
		}
		club := matchClub(clubID)
		if club == nil || !matchClubPublic(club) || matchClubhouseRoomID(club) != roomID {
			continue
		}
		players := len(matchPlayersIn(matchInt(instance["roomInstanceId"], 0)))
		if players <= 0 {
			continue
		}
		key := [2]int{roomID, clubID}
		if _, seen := counts[key]; !seen {
			order = append(order, key)
		}
		counts[key] += players
	}
	rows := []any{}
	for _, key := range order {
		rows = append(rows, Obj{"RoomId": key[0], "ClubId": key[1], "PlayerCount": counts[key]})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ri := rows[i].(Obj)
		rj := rows[j].(Obj)
		if ri["PlayerCount"].(int) != rj["PlayerCount"].(int) {
			return ri["PlayerCount"].(int) > rj["PlayerCount"].(int)
		}
		return ri["ClubId"].(int) < rj["ClubId"].(int)
	})
	if len(rows) > 50 {
		rows = rows[:50]
	}
	c.OK(rows)
}

func matchParsePlayerIDs(ids []string) []string {
	parsed := []string{}
	for _, value := range ids {
		for _, item := range strings.Split(value, ",") {
			if strings.TrimSpace(item) != "" {
				parsed = append(parsed, item)
			}
		}
	}
	return parsed
}

func matchGetPlayer(c *Ctx) {
	ids := c.QueryAll("id")
	if len(ids) == 0 {
		fields := matchForm(c)
		ids = fields["id"]
	}
	parsed := matchParsePlayerIDs(ids)
	callerVersion := ""
	if _, claims, ok := matchAuth(c); ok {
		callerVersion = matchCallerVersion(claims)
	}
	if len(parsed) == 0 {
		dto := matchPlayerDTO(0, callerVersion)
		dto["isOnline"] = true
		c.OK([]any{dto})
		return
	}
	out := []any{}
	for _, value := range parsed {
		out = append(out, matchPlayerDTO(matchInt(value, 0), callerVersion))
	}
	c.OK(out)
}

func matchPostPlayer(c *Ctx) {
	fields := matchForm(c)
	ids := fields["id"]
	if len(ids) == 0 {
		ids = c.QueryAll("id")
	}
	parsed := matchParsePlayerIDs(ids)
	callerVersion := ""
	if _, claims, ok := matchAuth(c); ok {
		callerVersion = matchCallerVersion(claims)
	}
	if len(parsed) == 0 {
		dto := matchPlayerDTO(0, callerVersion)
		dto["isOnline"] = true
		c.OK([]any{dto})
		return
	}
	out := []any{}
	for _, value := range parsed {
		out = append(out, matchPlayerDTO(matchInt(value, 0), callerVersion))
	}
	c.OK(out)
}

func matchPostPlayerHeartbeat(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	lock := matchField(fields, "LoginLock", "loginLock")
	callerVersion := matchCallerVersion(claims)
	record := matchPresence(accountID)
	if !matchLive(record) {
		dto := matchPlayerDTO(accountID, callerVersion)
		dto["isOnline"] = false
		c.OK(dto)
		return
	}
	if lock != "" && Truthy(record["LoginLock"]) && lock != AsStr(record["LoginLock"]) {
		matchEmpty(c)
		return
	}
	matchRefreshPresence(record)
	WriteRecord(matchPresenceCat, accountID, record)
	c.OK(matchPlayerDTO(accountID, callerVersion))
}

func matchPutPlayerStatusvisibility(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		matchEmpty(c)
		return
	}
	fields := matchForm(c)
	if value, parsed := matchParseInt(matchField(fields, "statusVisibility", "StatusVisibility")); parsed {
		matchUpdatePresence(accountID, Obj{"statusVisibility": value})
	}
	matchEmpty(c)
}

func matchPutPlayerVrMovementMode(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		matchEmpty(c)
		return
	}
	fields := matchForm(c)
	if value, parsed := matchParseInt(matchField(fields, "vrMovementMode", "VRMovementMode")); parsed && value >= 0 {
		matchUpdatePresence(accountID, Obj{"vrMovementMode": value})
	}
	matchEmpty(c)
}

func matchGetPlayerAvoidjuniors(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(matchSetting(accountID))
}

func matchPutPlayerAvoidjuniors(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	raw := matchField(fields, "avoidJuniors", "AvoidJuniors")
	if raw == "" {
		raw = matchStrOrEmpty(matchJSONField(matchBodyValue(c), "avoidJuniors", "AvoidJuniors"))
	}
	if raw != "" {
		record := ReadRecord(matchSettingsCat, accountID)
		if record == nil || len(record) == 0 {
			record = Obj{"PlayerId": accountID, "Settings": Obj{}}
		}
		stored := Obj{}
		if existing := AsObj(record["Settings"]); existing != nil {
			for k, v := range existing {
				stored[k] = v
			}
		}
		stored["avoidJuniors"] = matchBool(raw, false)
		record["PlayerId"] = accountID
		record["Settings"] = stored
		WriteRecord(matchSettingsCat, accountID, record)
	}
	c.OK(matchSetting(accountID))
}

// ---------------------------------------------------------------------------
// Navigation / matchmaking
// ---------------------------------------------------------------------------

func matchPostMatchmakeNone(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	record := matchPresence(accountID)
	var instance Obj
	if matchLive(record) {
		instance = matchInstanceFor(record)
	}
	if instance == nil {
		if roomID := matchDormRoomID(accountID); roomID != 0 && matchRoom(roomID) != nil {
			instance = matchJoinableInstance(roomID, 0, 0, 0, 0, false)
		}
	}
	matchCommitPresence(accountID, instance, nil, claims)
	c.OK(matchJoinResponse(instance, matchErrorNone, correlation, false))
}

func matchPostMatchmakeDorm(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	roomID := matchDormRoomID(accountID)
	room := matchRoom(roomID)
	if room == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	if matchIsBanned(roomID, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorBanned, correlation, false))
		return
	}
	instance := matchJoinableInstance(roomID, 0, 0, 0, 0, false)
	matchCommitPresence(accountID, instance, nil, claims)
	c.OK(matchJoinResponse(instance, matchErrorNone, correlation, false))
}

func matchPostMatchmakeClubByClubID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	clubIDStr := c.Param("clubId")
	club := matchClub(clubIDStr)
	clubID := matchInt(clubIDStr, -1)
	if club == nil || !matchClubMember(clubID, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	roomID := matchClubhouseRoomID(club)
	if roomID == 0 || matchRoom(roomID) == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	if matchIsBanned(roomID, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorBanned, correlation, false))
		return
	}
	c.OK(matchJoinRoom(accountID, claims, roomID, 0, correlation, false, 0, clubID, false, 0))
}

func matchPostMatchmakeEventByEventID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	eventIDStr := c.Param("eventId")
	event := matchEvent(eventIDStr)
	if event == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	eventID := matchInt(event["PlayerEventId"], matchInt(eventIDStr, 0))
	if !matchIsPublicAccess(matchInt(event["Accessibility"], 0)) &&
		matchInt(event["CreatorPlayerId"], 0) != accountID &&
		!matchEventInvited(eventID, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorEventPrivate, correlation, false))
		return
	}
	roomID := matchInt(event["RoomId"], 0)
	if roomID == 0 || matchRoom(roomID) == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	if matchIsBanned(roomID, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorBanned, correlation, false))
		return
	}
	c.OK(matchJoinRoom(accountID, claims, roomID, matchInt(event["SubRoomId"], 0), correlation, false, eventID, 0, false, 0))
}

func matchPostMatchmakePlayerByPlayerID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	targetID := matchInt(c.Param("playerId"), -1)
	if !matchMutualFriend(accountID, targetID) {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	c.OK(matchJoinTarget(accountID, claims, targetID, correlation, nil, false))
}

func matchPostMatchmakeV2PlayerByPlayerID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	targetID := matchInt(c.Param("playerId"), -1)
	invite := matchInviteFrom(targetID, accountID)
	target := matchTargetInstance(targetID)
	if target == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotOnline, correlation, true))
		return
	}
	public := !matchBool(target["isPrivate"], false) && matchInt(target["matchmakingPolicy"], 0) != 2
	if invite == nil && !(matchMutualFriend(accountID, targetID) && public) {
		c.OK(matchJoinResponse(nil, matchErrorInviteExpired, correlation, true))
		return
	}
	c.OK(matchJoinTarget(accountID, claims, targetID, correlation, invite, true))
}

func matchPostMatchmakeInviteByInviteID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	invite := ReadRecord(matchInvitesCat, matchInt(c.Param("inviteId"), -1))
	if invite == nil || !matchBool(invite["Active"], true) {
		c.OK(matchJoinResponse(nil, matchErrorInviteExpired, correlation, true))
		return
	}
	if matchInt(invite["ToPlayerId"], 0) != accountID {
		c.OK(matchJoinResponse(nil, matchErrorJoinNotPermitted, correlation, true))
		return
	}
	c.OK(matchJoinTarget(accountID, claims, matchInt(invite["FromPlayerId"], 0), correlation, invite, true))
}

func matchPostMatchmakeInstanceByInstanceID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	instance := ReadRecord(matchInstancesCat, matchInt(c.Param("instanceId"), -1))
	if instance == nil {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	room := matchRoom(instance["roomId"])
	if room == nil || !matchIsManager(room, claims, accountID) {
		c.OK(matchJoinResponse(nil, matchErrorNotFound, correlation, false))
		return
	}
	if matchIsBanned(matchInt(instance["roomId"], 0), accountID) {
		c.OK(matchJoinResponse(nil, matchErrorBanned, correlation, false))
		return
	}
	matchCommitPresence(accountID, instance, nil, claims)
	c.OK(matchJoinResponse(instance, matchErrorNone, correlation, false))
}

func matchMatchmakeRoom(c *Ctx, accountID int, claims Obj, roomIDStr string, subRoomID int, correlation string, fields url.Values, body Obj, v2 bool) {
	response := matchJoinRoom(accountID, claims, roomIDStr, subRoomID, correlation, v2, 0, 0, true, matchJoinMode(fields, body))
	if joinedID := matchResponseInstanceID(response, v2); joinedID != 0 {
		joined := ReadRecord(matchInstancesCat, joinedID)
		for _, player := range matchAdditionalPlayers(fields, body) {
			matchCommitPresence(player, joined, nil, claims)
		}
	}
	c.OK(response)
}

func matchPostMatchmakeRoomByRoomIDBySubRoomID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	matchMatchmakeRoom(c, accountID, claims, c.Param("roomId"), matchInt(c.Param("subRoomId"), 0), correlation, fields, body, false)
}

func matchPostMatchmakeRoomByRoomID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	matchMatchmakeRoom(c, accountID, claims, c.Param("roomId"), 0, correlation, fields, body, false)
}

func matchPostMatchmakeV2RoomByRoomIDBySubRoomID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	matchMatchmakeRoom(c, accountID, claims, c.Param("roomId"), matchInt(c.Param("subRoomId"), 0), correlation, fields, body, true)
}

func matchPostMatchmakeV2RoomByRoomID(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	body := matchBodyValue(c)
	correlation := matchCorrelation(fields, body)
	matchMatchmakeRoom(c, accountID, claims, c.Param("roomId"), 0, correlation, fields, body, true)
}

// ---------------------------------------------------------------------------
// Connection info and QoS
// ---------------------------------------------------------------------------

func matchGetPlayerConnectionInfo(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	record := matchPresence(accountID)
	var instance Obj
	if matchLive(record) {
		instance = matchInstanceFor(record)
	}
	instanceID := 0
	if instance != nil {
		instanceID = matchInt(instance["roomInstanceId"], 0)
	}
	if instanceID == 0 {
		instanceID = matchInt(c.Query("roomInstanceId"), 0)
	}
	photonRoom := ""
	region := matchPhotonRegion()
	if instance != nil {
		photonRoom = matchStrOrEmpty(instance["photonRoomId"])
		regionVal := instance["photonRegion"]
		if !Truthy(regionVal) {
			regionVal = matchPhotonRegion()
		}
		region = NormalizePhotonRegion(regionVal)
	} else if instanceID != 0 {
		photonRoom = strconv.Itoa(instanceID)
	}
	claimsObj := claims
	if claimsObj == nil {
		claimsObj = Obj{}
	}
	flags := AsObj(claimsObj["rn"])
	if flags == nil {
		flags = Obj{}
	}
	sandbox := matchBool(matchOrChain(flags["sandbox"], flags["isSandbox"], claimsObj["sandbox"]), false)
	voice, voiceID := matchVoiceTarget(instanceID, sandbox, matchRolloutBuild(claimsObj))
	token := matchEncodeToken(accountID, claimsObj)
	photon := matchPhotonConfig()
	c.OK(Obj{
		"success": true,
		"value": Obj{
			"photonAuthToken":     token,
			"photonRealtimeAppId": photon["photonRealtimeAppId"],
			"photonVoiceAppId":    photon["photonVoiceAppId"],
			"photonChatAppId":     photon["photonChatAppId"],
			"photonRegion":        region,
			"photonRoomId":        photonRoom,
			"voiceConnectionInfo": voice,
			"voiceServerId":       voiceID,
			"experiments": Obj{
				"networkTransformSyncInterval":           0.05,
				"shouldUseUnreliableOnChange":            true,
				"shouldAvoidDiscontinuityRPCs":           true,
				"shouldAvoidRedundantDiscontinuity":      true,
				"r2RuntimeStaticBaking":                  false,
				"r2AutoEmbodiment":                       false,
				"r2RuntimeStaticBakingMinShapeThreshold": 0,
				"r2UseCheapReplicas":                     false,
				"shouldUseGameServerNetworking":          false,
			},
		},
		"error": nil,
	})
}

func matchGetPlayerQos(c *Ctx) {
	c.OK([]any{
		Obj{"id": "us-east1", "address": "us-east1.qos.recroom.com:5050"},
		Obj{"id": "us-west1", "address": "us-west1.qos.recroom.com:5050"},
		Obj{"id": "eu-west1", "address": "eu-west1.qos.recroom.com:5050"},
	})
}

func matchPutPlayerPhotonregionpings(c *Ctx) {
	_ = c.Body()
	matchEmpty(c)
}

func matchPutPlayerGameserverregionpings(c *Ctx) {
	_ = c.Body()
	matchEmpty(c)
}

// ---------------------------------------------------------------------------
// Invites
// ---------------------------------------------------------------------------

func matchPostInvite(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	fields := matchForm(c)
	targetID, targetOK := matchParseInt(matchField(fields, "playerId", "playerID", "PlayerId"))
	if !targetOK || targetID == 0 {
		c.Empty(400)
		return
	}
	instanceIDParsed, instanceOK := matchParseInt(matchField(fields, "roomInstanceId", "roomInstanceID", "RoomInstanceId"))
	var instance Obj
	if instanceOK && instanceIDParsed != 0 {
		instance = ReadRecord(matchInstancesCat, instanceIDParsed)
	}
	var roomIDVal any
	if instance != nil {
		roomIDVal = matchInt(instance["roomId"], 0)
	}
	var instanceIDAny any
	inviteInstanceID := 0
	if instanceOK {
		inviteInstanceID = instanceIDParsed
		instanceIDAny = instanceIDParsed
		if instanceIDParsed == 0 {
			instanceIDAny = nil
		}
	}
	inviteID := NextNumericID1(matchInvitesCat)
	invite := Obj{
		"RoomInviteId":   inviteID,
		"FromPlayerId":   accountID,
		"ToPlayerId":     targetID,
		"RoomId":         roomIDVal,
		"RoomInstanceId": instanceIDAny,
		"Active":         true,
		"CreatedAt":      matchIsoNow(),
	}
	if !matchTryWriteRecord(matchInvitesCat, inviteID, invite) {
		c.Empty(500)
		return
	}
	var notifyInstanceID any
	if instanceOK {
		notifyInstanceID = inviteInstanceID
	}
	matchNotifySafe("MessageReceived", []int{targetID}, Obj{
		"Message": Obj{
			"Type":           "GameInvite",
			"FromPlayerId":   accountID,
			"RoomId":         roomIDVal,
			"RoomInstanceId": notifyInstanceID,
			"RoomInviteId":   inviteID,
		},
	})
	c.OK(Obj{
		"RoomInviteId": invite["RoomInviteId"],
		"FromPlayerId": invite["FromPlayerId"],
		"ToPlayerId":   invite["ToPlayerId"],
		"RoomId":       invite["RoomId"],
	})
}

// ---------------------------------------------------------------------------
// Room instances
// ---------------------------------------------------------------------------

func matchPostRoominstanceByIDReportjoinresult(c *Ctx) {
	_ = c.Body()
	matchEmpty(c)
}

func matchInstanceByParam(c *Ctx) (int, Obj) {
	instanceID, ok := matchParseInt(c.Param("id"))
	if !ok {
		return 0, nil
	}
	return instanceID, ReadRecord(matchInstancesCat, instanceID)
}

func matchPutRoominstanceByIDInprogress(c *Ctx) {
	_, _, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	instanceID, instance := matchInstanceByParam(c)
	if instance == nil {
		c.Empty(404)
		return
	}
	fields := matchForm(c)
	raw := matchField(fields, "inProgress", "InProgress", "inprogress")
	if raw == "" {
		raw = matchStrOrEmpty(matchJSONField(matchBodyValue(c), "inProgress", "InProgress"))
	}
	instance["isInProgress"] = matchBool(raw, false)
	WriteRecord(matchInstancesCat, instanceID, instance)
	matchEmpty(c)
}

func matchPutRoominstanceByIDMatchpolicy(c *Ctx) {
	accountID, _, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	instanceID, instance := matchInstanceByParam(c)
	if instance == nil {
		c.Empty(404)
		return
	}
	fields := matchForm(c)
	raw := matchField(fields, "policy", "Policy", "matchmakingPolicy")
	if raw == "" {
		raw = matchStrOrEmpty(matchJSONField(matchBodyValue(c), "policy", "Policy"))
	}
	policy, policyOK := matchParseInt(raw)
	if !policyOK || (policy != 0 && policy != 1 && policy != 2) {
		c.Empty(400)
		return
	}
	record := matchPresence(accountID)
	if !matchLive(record) || matchInt(record["RoomInstanceId"], 0) != instanceID {
		c.Empty(403)
		return
	}
	instance["matchmakingPolicy"] = policy
	WriteRecord(matchInstancesCat, instanceID, instance)
	matchEmpty(c)
}

func matchPostRoominstanceByIDMarkprivate(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	instanceID, instance := matchInstanceByParam(c)
	if instance == nil {
		c.Empty(404)
		return
	}
	room := matchRoom(instance["roomId"])
	if room == nil || !matchIsManager(room, claims, accountID) {
		c.Empty(403)
		return
	}
	instance["isPrivate"] = true
	WriteRecord(matchInstancesCat, instanceID, instance)
	matchEmpty(c)
}

func matchGetRoomByRoomIDInstances(c *Ctx) {
	accountID, claims, ok := matchAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	room := matchRoom(c.Param("roomId"))
	if room == nil {
		c.Empty(404)
		return
	}
	if !matchIsManager(room, claims, accountID) {
		c.Empty(403)
		return
	}
	roomID := matchInt(room["RoomId"], 0)
	result := []any{}
	for _, instance := range IterRecords(matchInstancesCat) {
		if instance == nil || matchInt(instance["roomId"], 0) != roomID {
			continue
		}
		instanceID := matchInt(instance["roomInstanceId"], 0)
		result = append(result, Obj{
			"roomInstanceId": instanceID,
			"roomId":         roomID,
			"subRoomId":      matchInt(instance["subRoomId"], 0),
			"isFull":         matchIsFull(instance),
			"createdAt":      matchStrOrEmpty(instance["createdAt"]),
			"playerIds":      matchPlayersIn(instanceID),
		})
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].(Obj)["roomInstanceId"].(int) < result[j].(Obj)["roomInstanceId"].(int)
	})
	c.OK(result)
}

func matchGetRoomsRequiringDeveloper(c *Ctx) {
	c.OK([]any{})
}

func matchGetRoomsRequiringRrplus(c *Ctx) {
	c.OK([]any{})
}
