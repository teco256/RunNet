package main

import (
	"encoding/json"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Chunk A of routes/rooms.py (lines 1-1943), mounted under /rooms.
// Paths below are the python decorator paths verbatim (the /rooms group
// prefix is added by registerAll, exactly like the python mount).
//
// Envelope helpers write the response directly (status 200 unless noted):
// roomsOkLower/roomsFailLower, roomsOkUpper/roomsFailUpper (errID "" = nil),
// roomsOkMixed/roomsFailMixed, roomsBare (err "" = success/nil error),
// roomsUnauthorized(c, empty), roomsForbidden (bare 403), roomsNotFound
// (bare 404). Chunk B (routes_rooms2.go) shares these helpers.

const (
	roomsCatRooms        = "rooms"
	roomsCatSubrooms     = "room_subrooms"
	roomsCatInteractions = "room_interactions"
	roomsCatDorms        = "room_dorms"
	roomsCatBans         = "room_bans"
	roomsCatLeaderboards = "room_leaderboards"
	roomsCatPlayerdata   = "room_playerdata"
	roomsCatExperience   = "room_experience"
	roomsCatRoomXp       = "room_xp"
	roomsCatSaves        = "room_saves"
	roomsCatUnityAssets  = "room_unity_assets"
	roomsCatPermissions  = "room_permissions"
	roomsCatRoomBoosts   = "room_boosts"
	roomsCatPresence     = "match_presence"
)

const (
	roomsRoleNone      = 0
	roomsRoleHost      = 10
	roomsRoleModerator = 20
	roomsRoleCoowner   = 30
	roomsRoleCreator   = 255

	roomsGlobalEditAccountID = 1
	roomsBoostActiveDays     = 30
	roomsNewBuilds           = 20260323
	roomsDefaultRoomImage    = "DefaultRoomImage.jpg"
)

var roomsMainTags = map[string]bool{"pvp": true, "quest": true, "game": true, "hangout": true, "art": true}
var roomsSystemTags = map[string]bool{"beta": true, "limitsv2": true}

var roomsSaveKeys = []string{
	"UnitySubAssets", "ReferencedUnityAssets", "SubRoomDataSaveId", "SubRoomId",
	"DataBlob", "DataBlobHash", "ReferencedUnityAssetIds", "PersistenceVersion",
	"OMVersion", "UgcSubVersion", "SavedByAccountId", "SavedOnPlatform",
	"SavedOnDeviceClass", "Description", "Tags", "ModerationState", "CreatedAt",
	"UnityAssetId",
}

var roomsPermissionDefaults = map[string]map[int]string{
	"CAN_BUILD":         {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
	"CAN_INVITE":        {0: "False", 10: "True", 20: "True", 30: "True", 255: "True"},
	"CAN_DELETE_ALL":    {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
	"CAN_USE_MAKER_PEN": {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
}

var roomsRoleTiers = []int{0, roomsRoleHost, roomsRoleModerator, roomsRoleCoowner, roomsRoleCreator}

func roomsEnvInt(name string, def int) int {
	v, ok := os.LookupEnv(name)
	if !ok {
		return def
	}
	if v == "" {
		return 0
	}
	if n, ok2 := roomsParsePyIntStr(v); ok2 {
		return n
	}
	return def
}

func roomsEnvString(name, def string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return def
}

var roomsCoachAccountID = roomsEnvInt("COACH_ACCOUNT_ID", 0)
var roomsRoomCap = roomsEnvInt("MAX_ROOMS_PER_ACCOUNT", 50)
var roomsRoomCapPlus = roomsEnvInt("MAX_ROOMS_PER_ACCOUNT_PLUS", 100)
var roomsFeaturedBuild = roomsEnvString("FEATURED_ROOMS_BUILD", "20250718")

var roomsDevAccounts = func() map[int]bool {
	out := map[int]bool{}
	for _, item := range strings.Split(os.Getenv("ROOM_DEV_ACCOUNTS"), ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" && roomsIsDigitStr(trimmed) {
			if n, err := strconv.Atoi(trimmed); err == nil {
				out[n] = true
			}
		}
	}
	return out
}()

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

func roomsNow() string { return IsoNoMicro(NowUTC()) }

func roomsIso(moment time.Time) string { return IsoNoMicro(moment) }

func roomsParseIso(value any) (time.Time, bool) {
	s, ok := value.(string)
	if !ok || s == "" {
		return time.Time{}, false
	}
	return ParseISO(s)
}

// roomsParsePyIntStr mirrors python int(s) for a string.
func roomsParsePyIntStr(s string) (int, bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, false
	}
	sign := 1
	rest := t
	if rest[0] == '+' {
		rest = rest[1:]
	} else if rest[0] == '-' {
		sign = -1
		rest = rest[1:]
	}
	if rest == "" {
		return 0, false
	}
	var b strings.Builder
	prevUnderscore := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if ch == '_' {
			if i == 0 || i == len(rest)-1 || prevUnderscore {
				return 0, false
			}
			prevUnderscore = true
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, false
		}
		prevUnderscore = false
		b.WriteByte(ch)
	}
	if b.Len() == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(b.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return sign * int(n), true
}

// roomsPyIntValue mirrors python int(str(value).strip()): bools, floats and
// containers fail (their str() is not an integer literal).
func roomsPyIntValue(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case json.Number:
		return roomsParsePyIntStr(t.String())
	case string:
		return roomsParsePyIntStr(t)
	default:
		return 0, false
	}
}

func roomsInt(value any, def int) int {
	if n, ok := roomsPyIntValue(value); ok {
		return n
	}
	return def
}

func roomsBool(value any, def bool) bool {
	if value == nil {
		return def
	}
	if s, ok := value.(string); ok {
		if s == "" {
			return def
		}
		switch Casefold(strings.TrimSpace(s)) {
		case "true", "1", "yes", "on":
			return true
		}
		return false
	}
	if b, ok := value.(bool); ok {
		return b
	}
	switch Casefold(strings.TrimSpace(AsStr(value))) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}

func roomsNotify(kind string, recipients []int, payload Obj) {
	Notify(kind, recipients, payload)
}

// roomsForm mirrors python _form: form content types go through PostForm,
// anything else is parsed as a query string over the raw body.
func roomsForm(c *Ctx) url.Values {
	ct := strings.ToLower(c.R.Header.Get("Content-Type"))
	if strings.Contains(ct, "form") {
		return c.PostForm()
	}
	vals, err := url.ParseQuery(string(c.Body()))
	if err != nil {
		return url.Values{}
	}
	return vals
}

func roomsOne(fields url.Values, key string, def ...string) string {
	d := ""
	if len(def) > 0 {
		d = def[0]
	}
	if vals := fields[key]; len(vals) > 0 {
		return vals[0]
	}
	return d
}

func roomsMany(fields url.Values, key string) []string {
	vals := fields[key]
	out := make([]string, len(vals))
	copy(out, vals)
	return out
}

func roomsJSONTypeCategory(v any) string {
	switch v.(type) {
	case Obj:
		return "obj"
	case []any:
		return "list"
	case string:
		return "str"
	case bool:
		return "bool"
	case int, int64, float64, json.Number:
		return "num"
	case nil:
		return "none"
	default:
		return "other"
	}
}

// roomsJsonBody mirrors _json_body: decoded JSON when its type matches the
// default's type, else the default.
func roomsJsonBody(c *Ctx, def any) any {
	v, err := c.JSONBody()
	if err != nil {
		return def
	}
	if def == nil {
		return v
	}
	if roomsJSONTypeCategory(v) == roomsJSONTypeCategory(def) {
		return v
	}
	return def
}

func roomsOkLowerObj(value any) Obj {
	return Obj{"success": true, "error": "", "value": value}
}

func roomsFailLowerObj(err string, value any) Obj {
	return Obj{"success": false, "error": err, "value": value}
}

func roomsOkUpperObj(value any) Obj {
	return Obj{"Success": true, "Value": value, "Error": nil, "ErrorId": nil}
}

func roomsFailUpperObj(err string, errID any) Obj {
	return Obj{"Success": false, "Value": nil, "Error": err, "ErrorId": errID}
}

func roomsOkMixedObj(value any) Obj {
	return Obj{"Value": value, "Success": true, "Error": nil, "error_id": nil}
}

func roomsFailMixedObj(err string) Obj {
	return Obj{"Value": nil, "Success": false, "Error": err, "error_id": nil}
}

func roomsBareObj(err any) Obj {
	return Obj{"Success": err == nil, "Error": err, "error_id": nil}
}

func roomsUnauthorized(c *Ctx, empty bool) {
	if empty {
		c.Empty(401)
		return
	}
	c.JSON(401, Obj{"error": "Unauthorized"})
}

func roomsForbidden(c *Ctx) { c.Empty(403) }

func roomsNotFound(c *Ctx) { c.Empty(404) }

func roomsOkLower(c *Ctx, value any) { c.JSON(200, roomsOkLowerObj(value)) }

func roomsFailLower(c *Ctx, err string, value any) { c.JSON(200, roomsFailLowerObj(err, value)) }

func roomsOkUpper(c *Ctx, value any) { c.JSON(200, roomsOkUpperObj(value)) }

func roomsFailUpper(c *Ctx, err string, errID string) {
	var id any
	if errID != "" {
		id = errID
	}
	c.JSON(200, roomsFailUpperObj(err, id))
}

func roomsOkMixed(c *Ctx, value any) { c.JSON(200, roomsOkMixedObj(value)) }

func roomsFailMixed(c *Ctx, err string) { c.JSON(200, roomsFailMixedObj(err)) }

// roomsBare writes _bare: err "" means the python default None (success).
func roomsBare(c *Ctx, err string) {
	var e any
	if err != "" {
		e = err
	}
	c.JSON(200, roomsBareObj(e))
}

func roomsStaff(claims Obj) bool {
	return HasRole(claims, "developer") || HasRole(claims, "moderator")
}

func roomsClientBuildValue(claims Obj) (int, bool) {
	recRoom := claims["rn"]
	var version any
	if rn, ok := recRoom.(Obj); ok {
		version = rn["ver"]
	} else {
		version = claims["rn.ver"]
	}
	// gameBuild semantics: a point release like 20260323.14 compares as 20260323.
	if s, ok := version.(string); ok {
		s = strings.TrimSpace(s)
		if idx := strings.Index(s, "."); idx >= 0 {
			s = s[:idx]
		}
		return roomsParsePyIntStr(s)
	}
	return roomsPyIntValue(version)
}

// roomsClientBuild mirrors _client_build with None collapsed to 0 (callers
// in python do `_client_build(...) or 0`).
func roomsClientBuild(claims Obj) int {
	if n, ok := roomsClientBuildValue(claims); ok {
		return n
	}
	return 0
}

func roomsIsCoach(room Obj) bool {
	if Truthy(room["IsRRO"]) {
		return true
	}
	return roomsCoachAccountID > 0 && roomsInt(room["CreatorAccountId"], 0) == roomsCoachAccountID
}

// Small string/digit helpers mirroring python str()/isdigit() patterns.

func roomsStrGet(obj Obj, key string) string {
	v, present := obj[key]
	if !present {
		return ""
	}
	return PyStr(v)
}

func roomsStrOrEmpty(v any) string {
	if Truthy(v) {
		return PyStr(v)
	}
	return ""
}

func roomsStrOrDef(v any, def string) string {
	if Truthy(v) {
		return PyStr(v)
	}
	return def
}

func roomsIsDigitStr(s string) bool {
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

// python: s.strip().lstrip("-").isdigit()
func roomsIsIntDigitLoose(s string) bool {
	return roomsIsDigitStr(strings.TrimLeft(strings.TrimSpace(s), "-"))
}

func roomsObjEqual(a, b Obj) bool {
	return string(MarshalJSON(a)) == string(MarshalJSON(b))
}

func roomsQueryInt(c *Ctx, name string, def int) (int, bool) {
	if !c.HasQuery(name) {
		return def, true
	}
	raw := c.Query(name)
	n, ok := roomsParsePyIntStr(raw)
	if !ok {
		c.ValidationError([]string{"query", name}, "Input should be a valid integer, unable to parse string as an integer", "int_parsing", raw)
		return 0, false
	}
	return n, true
}

func roomsRequireAuth(c *Ctx) (int, Obj, bool) {
	id, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return 0, nil, false
	}
	return id, claims, true
}

func roomsOptionalClaims(c *Ctx) Obj {
	_, claims, ok := c.Auth()
	if !ok {
		return nil
	}
	return claims
}

func roomsIsManagerRole(role int) bool {
	switch role {
	case roomsRoleHost, roomsRoleModerator, roomsRoleCoowner, roomsRoleCreator:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Room, subroom and save records
// ---------------------------------------------------------------------------

// roomsUgcVersionFor is the UgcVersion a newly created room is stored
// with. Dorms provisioned with 2 (plus the OMVersion fill in roomsDto)
// broke empty-dorm loads on the 20250718 client (8702 after ~100%), so
// creation stays at the legacy 0 the Python server used; revisit only
// with client-side evidence from the decomp.
func roomsUgcVersionFor(dorm bool) int {
	return 0
}

func roomsNewRoom(roomID int, name string, owner int, dorm bool) Obj {
	now := roomsNow()
	return Obj{
		"RoomId":                           roomID,
		"Name":                             name,
		"Description":                      "",
		"ImageName":                        roomsDefaultRoomImage,
		"WarningMask":                      0,
		"CustomWarning":                    nil,
		"CreatorAccountId":                 owner,
		"State":                            1,
		"Accessibility":                    0,
		"PublishState":                     0,
		"SupportsLevelVoting":              false,
		"IsRRO":                            false,
		"IsRecRoomApproved":                false,
		"ExcludeFromLists":                 false,
		"ExcludeFromSearch":                false,
		"SupportsScreens":                  true,
		"SupportsWalkVR":                   true,
		"SupportsTeleportVR":               true,
		"SupportsVRLow":                    true,
		"SupportsQuest2":                   true,
		"SupportsMobile":                   true,
		"SupportsJuniors":                  true,
		"MinLevel":                         0,
		"AgeRating":                        0,
		"CreatedAt":                        now,
		"PublishedAt":                      now,
		"BecameRRStudioRoomAt":             nil,
		"Stats":                            Obj{"CheerCount": 0, "FavoriteCount": 0, "VisitorCount": 0, "VisitCount": 0},
		"DataBlob":                         "",
		"DataBlobHash":                     nil,
		"BoostCount":                       0,
		"CurrentSnapshotId":                nil,
		"CCU":                              nil,
		"RankingContext":                   nil,
		"IsDorm":                           dorm,
		"IsPlacePlay":                      false,
		"MaxPlayerCalculationMode":         0,
		"MaxPlayers":                       16,
		"CloningAllowed":                   true,
		"DisableMicAutoMute":               false,
		"DisableRoomComments":              false,
		"EncryptVoiceChat":                 false,
		"ToxmodEnabled":                    false,
		"LoadScreenLocked":                 false,
		"UgcVersion":                       roomsUgcVersionFor(dorm),
		"PersistenceVersion":               0,
		"UgcSubVersion":                    nil,
		"MinUgcSubVersion":                 nil,
		"AutoLocalizeRoom":                 false,
		"LocalizationContext":              Obj{"TargetLocale": nil, "Scope": nil, "LocalizedFields": []any{}},
		"IsDeveloperOwned":                 false,
		"RankedEntityId":                   "",
		"SubRooms":                         []any{},
		"Roles":                            []any{Obj{"AccountId": owner, "Role": roomsRoleCreator, "LastChangedByAccountId": nil, "InvitedRole": roomsRoleNone}},
		"IsJuniorCreated":                  false,
		"Tags":                             []any{},
		"PromoImages":                      []any{},
		"PromoExternalContent":             []any{},
		"LoadScreens":                      []any{},
		"RestrictedCircuitsAllowListNames": []any{},
		"InventionUsage":                   "",
		"_progressionEnabled":              false,
		"_progressionDailyLimit":           0,
	}
}

func roomsGetRoom(roomID any) Obj {
	if roomID == nil {
		return nil
	}
	record := ReadRecord(roomsCatRooms, strings.TrimSpace(IntIDString(roomID)))
	if record != nil {
		if _, present := record["RoomId"]; present {
			return record
		}
	}
	return nil
}

func roomsPutRoom(room Obj) {
	WriteRecord(roomsCatRooms, roomsInt(room["RoomId"], 0), room)
}

func roomsAllRooms() []Obj {
	out := []Obj{}
	for _, record := range IterRecords(roomsCatRooms) {
		if record == nil {
			continue
		}
		if _, present := record["RoomId"]; present {
			out = append(out, record)
		}
	}
	return out
}

func roomsNewSubroom(roomID int, name string, source Obj) Obj {
	subroomID := NextNumericID1(roomsCatSubrooms)
	if name == "" {
		name = "Main Room"
	}
	subroom := Obj{
		"SubRoomId":                        subroomID,
		"RoomId":                           roomID,
		"CreatorAccountId":                 nil,
		"UnitySceneId":                     DefaultSubroomSceneID,
		"Name":                             name,
		"LastModeratedSaveModerationState": 0,
		"IsSandbox":                        false,
		"MaxPlayers":                       16,
		"Accessibility":                    1,
		"ShouldAutoStageSaves":             true,
		"StagedSubRoomDataSaveId":          nil,
		"CurrentSave":                      nil,
		"DataBlob":                         "",
		"RoomDataBlob":                     "",
		"DataSavedAt":                      "",
		"PersistenceVersion":               0,
		"InventionUsage":                   "",
	}
	if len(source) > 0 {
		for _, key := range []string{"UnitySceneId", "MaxPlayers", "Accessibility", "IsSandbox"} {
			if v, present := source[key]; present {
				subroom[key] = DeepCopy(v)
			}
		}
	}
	return subroom
}

func roomsSubroomsFor(roomID any) []Obj {
	wanted := roomsInt(roomID, -1)
	out := []Obj{}
	for _, record := range IterRecords(roomsCatSubrooms) {
		if record != nil && roomsInt(record["RoomId"], 0) == wanted {
			out = append(out, record)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return roomsInt(out[i]["SubRoomId"], 0) < roomsInt(out[j]["SubRoomId"], 0)
	})
	return out
}

func roomsGetSubroom(subroomID any) Obj {
	if subroomID == nil {
		return nil
	}
	record := ReadRecord(roomsCatSubrooms, strings.TrimSpace(IntIDString(subroomID)))
	if record != nil {
		if _, present := record["SubRoomId"]; present {
			return record
		}
	}
	return nil
}

func roomsPutSubroom(subroom Obj) {
	WriteRecord(roomsCatSubrooms, roomsInt(subroom["SubRoomId"], 0), subroom)
}

func roomsFilterTarget(save any, target *int) any {
	obj := AsObj(save)
	if obj == nil {
		return DeepCopy(save)
	}
	result := CloneObj(obj)
	delete(result, "DataBlobHash")
	// UnityAssetId is a nullable Guid on the wire: a save that carried
	// none serves null (or the key at all), never "". An empty string
	// makes the client's Guid formatter throw during room load.
	if s, ok := result["UnityAssetId"].(string); ok && s == "" {
		result["UnityAssetId"] = nil
	}
	if target == nil {
		return result
	}
	if bundles := AsArr(result["UnitySubAssets"]); bundles != nil {
		filtered := []any{}
		for _, bundle := range bundles {
			if bo := AsObj(bundle); bo != nil && roomsInt(bo["Target"], 0) == *target {
				filtered = append(filtered, bundle)
			}
		}
		result["UnitySubAssets"] = filtered
	}
	return result
}

func roomsDtoSpecialNone(key string) bool {
	switch key {
	case "DataBlob", "DataBlobHash", "CustomWarning", "BecameRRStudioRoomAt",
		"CurrentSnapshotId", "CCU", "RankingContext", "UgcSubVersion", "MinUgcSubVersion":
		return true
	}
	return false
}

// roomsDto serves one room blob with exactly ROOM_KEYS and attached subrooms.
// The optional target (*int, nil = no filtering) filters UnitySubAssets.
func roomsDto(room Obj, target ...*int) Obj {
	var tgt *int
	if len(target) > 0 {
		tgt = target[0]
	}
	dto := Obj{}
	for _, key := range RoomKeys {
		value := room[key]
		if value == nil && roomsDtoSpecialNone(key) {
			if key == "DataBlob" {
				dto[key] = ""
			} else {
				dto[key] = nil
			}
		} else {
			dto[key] = DeepCopy(value)
		}
	}
	dto["ImageName"] = roomsStrOrDef(room["ImageName"], roomsDefaultRoomImage)
	stats := AsObj(room["Stats"])
	dto["Stats"] = Obj{
		"CheerCount":    roomsInt(stats["CheerCount"], 0),
		"FavoriteCount": roomsInt(stats["FavoriteCount"], 0),
		"VisitorCount":  roomsInt(stats["VisitorCount"], 0),
		"VisitCount":    roomsInt(stats["VisitCount"], 0),
	}
	roles := []any{}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil && roomsInt(eo["Role"], 0) != roomsRoleNone {
			roles = append(roles, DeepCopy(eo))
		}
	}
	dto["Roles"] = roles
	subrooms := []any{}
	for _, subroom := range roomsSubroomsFor(room["RoomId"]) {
		subrooms = append(subrooms, roomsSubroomDto(subroom, tgt))
	}
	dto["SubRooms"] = subrooms
	// The client sends OMVersion 0 for dorm saves; serve the template
	// OM version on the served copy so the load gate's non-zero check
	// passes if it ever applies. (Forcing UgcVersion=2 here broke
	// empty-dorm loads on 20250718 with 8702s and was reverted; the
	// stored UgcVersion is served as-is.)
	if Truthy(room["IsDorm"]) {
		for _, sv := range subrooms {
			so := AsObj(sv)
			if so == nil {
				continue
			}
			if cs := AsObj(so["CurrentSave"]); cs != nil && roomsInt(cs["OMVersion"], 0) == 0 {
				filled := CloneObj(cs)
				filled["OMVersion"] = 198
				so["CurrentSave"] = filled
			}
		}
	}
	return dto
}

func roomsSubroomDto(subroom Obj, target ...*int) Obj {
	var tgt *int
	if len(target) > 0 {
		tgt = target[0]
	}
	dto := Obj{}
	for _, key := range SubroomKeys {
		dto[key] = DeepCopy(subroom[key])
	}
	dto["UnitySceneId"] = NormalizeSceneID(subroom["UnitySceneId"])
	dto["CurrentSave"] = roomsFilterTarget(subroom["CurrentSave"], tgt)
	return dto
}

func roomsDtos(rooms []Obj, target ...*int) []any {
	out := make([]any, 0, len(rooms))
	for _, room := range rooms {
		out = append(out, roomsDto(room, target...))
	}
	return out
}

// roomsCreateRoom mirrors _create_room; source == nil means no source room.
func roomsCreateRoom(name string, owner int, dorm bool, source Obj) Obj {
	roomID := NextNumericID1(roomsCatRooms)
	var room Obj
	if source == nil {
		room = roomsNewRoom(roomID, name, owner, dorm)
	} else {
		room = CloneObj(source)
		tags := []any{}
		for _, entry := range AsArr(source["Tags"]) {
			if eo := AsObj(entry); eo != nil && roomsInt(eo["Type"], 0) == 1 && roomsSystemTags[Casefold(roomsStrGetObjDefault(eo))] {
				tags = append(tags, DeepCopy(eo))
			}
		}
		room["RoomId"] = roomID
		room["Name"] = name
		room["Description"] = ""
		room["CreatorAccountId"] = owner
		room["State"] = 1
		room["Accessibility"] = 0
		room["PublishState"] = 0
		room["Stats"] = Obj{"CheerCount": 0, "FavoriteCount": 0, "VisitorCount": 0, "VisitCount": 0}
		room["DataBlob"] = ""
		room["DataBlobHash"] = nil
		room["BoostCount"] = 0
		room["IsDorm"] = false
		room["IsRRO"] = false
		room["IsRecRoomApproved"] = false
		room["IsDeveloperOwned"] = false
		room["CloningAllowed"] = false
		room["ExcludeFromLists"] = false
		room["ExcludeFromSearch"] = false
		room["CreatedAt"] = roomsNow()
		room["PublishedAt"] = roomsNow()
		room["Tags"] = tags
		room["Roles"] = []any{Obj{"AccountId": owner, "Role": roomsRoleCreator, "LastChangedByAccountId": nil, "InvitedRole": roomsRoleNone}}
		room["_progressionEnabled"] = false
		room["_progressionDailyLimit"] = 0
	}
	roomsPutRoom(room)

	var sourceSubrooms []Obj
	if len(source) > 0 {
		sourceSubrooms = roomsSubroomsFor(source["RoomId"])
	}
	if len(sourceSubrooms) > 0 {
		for _, old := range sourceSubrooms {
			fresh := CloneObj(old)
			oldID := roomsInt(old["SubRoomId"], 0)
			fresh["SubRoomId"] = NextNumericID1(roomsCatSubrooms)
			fresh["RoomId"] = roomID
			fresh["CreatorAccountId"] = nil
			fresh["StagedSubRoomDataSaveId"] = nil
			fresh["CurrentSave"] = nil
			for _, save := range IterRecords(roomsCatSaves) {
				if save != nil && roomsInt(save["SubRoomId"], 0) == oldID {
					newID := NextNumericID1(roomsCatSaves)
					copied := CloneObj(save)
					copied["SubRoomDataSaveId"] = newID
					copied["SubRoomId"] = fresh["SubRoomId"]
					WriteRecord(roomsCatSaves, newID, copied)
					if roomsInt(old["CurrentSave"], 0) == roomsInt(save["SubRoomDataSaveId"], 0) {
						fresh["CurrentSave"] = roomsFilterTarget(copied, nil)
					}
				}
			}
			roomsPutSubroom(fresh)
		}
	} else {
		roomsPutSubroom(roomsNewSubroom(roomID, "Main Room", nil))
	}
	return room
}

// roomsStrGetObjDefault is str(tag.get("Tag", "")) for a tag entry.
func roomsStrGetObjDefault(tag Obj) string {
	return roomsStrGet(tag, "Tag")
}

func roomsCreateSave(subroomID int, body Obj, owner int, moderationState ...int) Obj {
	ms := 0
	if len(moderationState) > 0 {
		ms = moderationState[0]
	}
	subData := AsObj(body["SubRoomData"])
	if subData == nil {
		subData = Obj{}
	}
	roomData := AsObj(body["RoomData"])
	if roomData == nil {
		roomData = Obj{}
	}
	filename := roomsStrOrEmpty(subData["Filename"])
	assetRaw := body["UnityAssetId"]
	assetID := ""
	if Truthy(assetRaw) {
		assetID = PyStr(assetRaw)
	}
	var savedBy any
	if owner != 0 {
		savedBy = owner
	}
	var dataBlob any
	if filename != "" {
		dataBlob = filename
	}
	var dataBlobHash any
	if s, ok := roomData["Hash"].(string); ok {
		dataBlobHash = s
	}
	refs := []any{}
	for _, v := range AsArr(body["ReferencedUnityAssetIds"]) {
		if Truthy(v) {
			refs = append(refs, PyStr(v))
		}
	}
	saveID := NextNumericID1(roomsCatSaves)
	save := Obj{
		"UnitySubAssets":          []any{},
		"ReferencedUnityAssets":   []any{},
		"SubRoomDataSaveId":       saveID,
		"SubRoomId":               subroomID,
		"DataBlob":                dataBlob,
		"DataBlobHash":            dataBlobHash,
		"ReferencedUnityAssetIds": refs,
		"PersistenceVersion":      roomsInt(body["PersistenceVersion"], 0),
		"OMVersion":               roomsInt(body["OMVersion"], 0),
		"UgcSubVersion":           roomsInt(body["UgcSubVersion"], 0),
		"SavedByAccountId":        savedBy,
		"SavedOnPlatform":         0,
		"SavedOnDeviceClass":      0,
		"Description":             roomsStrOrEmpty(body["Description"]),
		"Tags":                    []any{},
		"ModerationState":         ms,
		"CreatedAt":               roomsNow(),
		"UnityAssetId":            assetID,
	}
	WriteRecord(roomsCatSaves, saveID, save)
	if assetID != "" {
		manifest := ReadRecord(roomsCatUnityAssets, assetID)
		if len(manifest) == 0 {
			var hashVal any = ""
			if dataBlobHash != nil {
				hashVal = dataBlobHash
			}
			manifest = Obj{
				"unityAssetId":       assetID,
				"createdByAccountId": owner,
				"filename":           filename,
				"hash":               hashVal,
				"bakedUnityAssets":   []any{},
			}
		}
		if _, present := manifest["createdByAccountId"]; !present {
			manifest["createdByAccountId"] = owner
		}
		WriteRecord(roomsCatUnityAssets, assetID, manifest)
	}
	return save
}

func roomsSaveDto(save Obj) Obj {
	out := Obj{}
	for _, key := range roomsSaveKeys {
		if key == "DataBlobHash" {
			continue
		}
		out[key] = DeepCopy(save[key])
	}
	if s, ok := out["UnityAssetId"].(string); ok && s == "" {
		out["UnityAssetId"] = nil
	}
	return out
}

func roomsCamelSave(save Obj) Obj {
	asset := roomsStrOrEmpty(save["UnityAssetId"])
	var assetVal any
	if asset != "" {
		assetVal = asset
	}
	refs := AsArr(save["ReferencedUnityAssetIds"])
	if refs == nil {
		refs = []any{}
	}
	return Obj{
		"subRoomDataSaveId":       roomsInt(save["SubRoomDataSaveId"], 0),
		"subRoomId":               roomsInt(save["SubRoomId"], 0),
		"unityAssetId":            assetVal,
		"referencedUnityAssetIds": DeepCopy(refs),
		"unityAsset":              assetVal,
		"unityAssetHash":          save["DataBlobHash"],
		"dataBlob":                save["DataBlob"],
		"dataBlobHash":            save["DataBlobHash"],
		"persistenceVersion":      roomsInt(save["PersistenceVersion"], 0),
		"omVersion":               roomsInt(save["OMVersion"], 0),
		"ugcSubVersion":           roomsInt(save["UgcSubVersion"], 0),
		"savedByAccountId":        save["SavedByAccountId"],
		"savedOnPlatform":         roomsInt(save["SavedOnPlatform"], 0),
		"savedOnDeviceClass":      roomsInt(save["SavedOnDeviceClass"], 0),
		"description":             save["Description"],
		"createdAt":               save["CreatedAt"],
	}
}

// ---------------------------------------------------------------------------
// Access checks
// ---------------------------------------------------------------------------

func roomsRoleOf(room Obj, accountID int) int {
	if roomsInt(room["CreatorAccountId"], 0) == accountID {
		return roomsRoleCreator
	}
	role := roomsRoleNone
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == accountID {
			if r := roomsInt(eo["Role"], 0); r > role {
				role = r
			}
		}
	}
	return role
}

func roomsCanManage(room Obj, claims Obj) bool {
	accountID := roomsInt(claims["sub"], 0)
	if accountID == roomsGlobalEditAccountID {
		return true
	}
	return roomsIsManagerRole(roomsRoleOf(room, accountID))
}

func roomsIsOwner(room Obj, claims Obj) bool {
	return roomsRoleOf(room, roomsInt(claims["sub"], 0)) == roomsRoleCreator
}

func roomsCanView(room Obj, claims Obj) bool {
	acc := roomsInt(room["Accessibility"], 0)
	if acc == 1 || acc == 2 {
		return true
	}
	if claims == nil {
		return false
	}
	accountID := roomsInt(claims["sub"], 0)
	if roomsRoleOf(room, accountID) != 0 {
		return true
	}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == accountID && roomsInt(eo["InvitedRole"], 0) != 0 {
			return true
		}
	}
	presence := ReadRecord(roomsCatPresence, accountID)
	if presence != nil && roomsInt(presence["RoomId"], 0) == roomsInt(room["RoomId"], 0) {
		return true
	}
	return false
}

func roomsVisibleRoom(room Obj, claims Obj) Obj {
	if room != nil && roomsCanView(room, claims) {
		return room
	}
	return nil
}

func roomsAtCap(accountID int, claims Obj) bool {
	created := 0
	for _, room := range roomsAllRooms() {
		if roomsInt(room["CreatorAccountId"], 0) == accountID && !Truthy(room["IsDorm"]) {
			created++
		}
	}
	cap := roomsRoomCap
	if IsPlus(claims) {
		cap = roomsRoomCapPlus
	}
	return cap != 0 && created >= cap
}

// roomsLookupRooms mirrors _lookup_rooms; name == nil means no name lookup.
func roomsLookupRooms(ids []string, name *string, claims Obj) []Obj {
	found := []Obj{}
	for _, value := range ids {
		for _, part := range strings.Split(value, ",") {
			if room := roomsGetRoom(strings.TrimSpace(part)); room != nil {
				found = append(found, room)
			}
		}
	}
	if name != nil && *name != "" {
		wanted := Casefold(strings.TrimSpace(*name))
		for _, room := range roomsAllRooms() {
			if Casefold(strings.TrimSpace(roomsStrGet(room, "Name"))) == wanted {
				if roomsCanView(room, claims) {
					found = append(found, room)
				}
				break
			}
		}
	}
	result := []Obj{}
	for _, room := range found {
		dup := false
		for _, kept := range result {
			if roomsObjEqual(room, kept) {
				dup = true
				break
			}
		}
		if !dup {
			result = append(result, room)
		}
	}
	return result
}

func roomsTagMatch(room Obj, wanted string) bool {
	tag := strings.TrimLeft(Casefold(wanted), "#")
	if tag == "new" {
		return !roomsIsCoach(room)
	}
	if tag == "community" {
		return !roomsIsCoach(room)
	}
	for _, item := range AsArr(room["Tags"]) {
		if io := AsObj(item); io != nil && Casefold(roomsStrGet(io, "Tag")) == tag {
			return true
		}
	}
	return false
}

func roomsPublicRooms(searchable bool, listable bool) []Obj {
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if roomsInt(room["Accessibility"], 0) == 1 && !Truthy(room["IsDorm"]) {
			rooms = append(rooms, room)
		}
	}
	if searchable {
		filtered := []Obj{}
		for _, room := range rooms {
			if !Truthy(room["ExcludeFromSearch"]) {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	if listable {
		filtered := []Obj{}
		for _, room := range rooms {
			if !Truthy(room["ExcludeFromLists"]) {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	return rooms
}

func roomsEngagement(room Obj) (int, int) {
	stats := AsObj(room["Stats"])
	score := roomsInt(stats["VisitCount"], 0) + 2*roomsInt(stats["FavoriteCount"], 0) + 3*roomsInt(stats["CheerCount"], 0)
	return score, roomsInt(room["RoomId"], 0)
}

func roomsOrdered(rooms []Obj) []Obj {
	out := make([]Obj, len(rooms))
	copy(out, rooms)
	sort.SliceStable(out, func(i, j int) bool {
		si, idi := roomsEngagement(out[i])
		sj, idj := roomsEngagement(out[j])
		if si != sj {
			return si > sj
		}
		return idi > idj
	})
	return out
}

func roomsPage[T any](items []T, skip int, take int) []T {
	start := skip
	if start < 0 {
		start = 0
	}
	if start > len(items) {
		start = len(items)
	}
	n := take
	if n < 0 {
		n = 0
	}
	end := start + n
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}

func roomsPresenceRoom(accountID int) Obj {
	presence := ReadRecord(roomsCatPresence, accountID)
	if presence == nil {
		return nil
	}
	return roomsGetRoom(presence["RoomId"])
}

func roomsDormFor(accountID int) (int, bool) {
	for _, record := range IterRecords(roomsCatDorms) {
		if record == nil || roomsInt(record["AccountId"], 0) != accountID {
			continue
		}
		room := roomsGetRoom(record["RoomId"])
		if room == nil || !Truthy(room["IsDorm"]) {
			continue
		}
		if Truthy(record["selected"]) || Truthy(record["provisioned"]) {
			if roomsInt(room["CreatorAccountId"], 0) == accountID {
				return roomsInt(room["RoomId"], 0), true
			}
			for _, entry := range AsArr(room["Roles"]) {
				if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == accountID && roomsIsManagerRole(roomsInt(eo["Role"], 0)) {
					return roomsInt(room["RoomId"], 0), true
				}
			}
		}
	}
	return 0, false
}

func roomsProvisionDorm(accountID int) int {
	SyncDormName(accountID, true)
	if existing, ok := roomsDormFor(accountID); ok {
		return existing
	}
	room := roomsCreateRoom(DormName(accountID), accountID, true, nil)
	roomID := roomsInt(room["RoomId"], 0)
	WriteRecord(roomsCatDorms, accountID, Obj{
		"AccountId":   accountID,
		"RoomId":      roomID,
		"selected":    true,
		"provisioned": true,
	})
	return roomID
}

// ---------------------------------------------------------------------------
// Routes (python definition order)
// ---------------------------------------------------------------------------

func registerRooms(r *Router) {
	r.Get("/", roomsGetIndex)
	r.Get("/rooms/search", roomsGetSearch)
	r.Get("/rooms/search/name", roomsGetSearchName)
	r.Get("/rooms/autocomplete_search", roomsGetAutocompleteSearch)
	r.Get("/rooms/hot", roomsGetHot)
	r.Get("/rooms/curated_playlists", roomsGetCuratedPlaylists)
	r.Get("/rooms/carousel/rising", roomsGetCarouselRising)
	r.Get("/rooms/base", roomsGetRoomsBase)
	r.Get("/rooms/recommendations", roomsGetRecommendations)
	r.Get("/featuredrooms/current", roomsGetFeaturedRoomsCurrent)
	r.Get("/rooms/bulk", roomsGetBulk)
	r.Post("/rooms/bulk", roomsPostBulk)
	r.Post("/rooms/create", roomsPostCreate)
	r.Get("/rooms", roomsGetRooms)
	r.Get("/roomserver/rooms/createdby/me", roomsGetRoomserverCreatedByMe)
	r.Get("/rooms/ownedby/me", roomsGetOwnedByMe)
	r.Get("/rooms/createdby/me", roomsGetCreatedByMe)
	r.Get("/rooms/contributedby/me", roomsGetContributedByMe)
	r.Get("/dormroom/me", roomsGetDormRoomMe)
	r.Put("/dormroom/me", roomsPutDormRoomMe)
	r.Get("/rooms/ownedby/{accountId}", roomsGetOwnedByAccount)
	r.Get("/rooms/fromcreators", roomsGetFromCreators)
	r.Get("/showcase/{playerId}", roomsGetShowcase)
	r.Get("/rooms/favoritedby/me", roomsGetFavoritedByMe)
	r.Get("/rooms/visitedby/me", roomsGetVisitedByMe)
	r.Get("/rooms/visitedby/me/count", roomsGetVisitedByMeCount)
	r.Get("/rooms/visitedby/{playerId}", roomsGetVisitedByPlayer)
	r.Get("/rooms/{roomId}/boosts/count", roomsGetBoostsCount)
	r.Get("/rooms/{roomId}/boosts/{playerId}/count", roomsGetBoostsByPlayerCount)
	r.Post("/rooms/{roomId}/boosts/counts", roomsPostBoostsCounts)
	r.Get("/rooms/{roomId}/interactionby/me", roomsGetInteractionByMe)
	r.Put("/rooms/{roomId}/interactionby/me/cheer", roomsPutInteractionCheer)
	r.Delete("/rooms/{roomId}/interactionby/me/cheer", roomsDeleteInteractionCheer)
	r.Put("/rooms/{roomId}/interactionby/me/favorite", roomsPutInteractionFavorite)
	r.Delete("/rooms/{roomId}/interactionby/me/favorite", roomsDeleteInteractionFavorite)
	r.Post("/rooms/{roomId}/clone", roomsPostClone)
	r.Put("/rooms/{roomId}/description", roomsPutDescription)
	r.Put("/rooms/{roomId}/name", roomsPutName)
	r.Put("/rooms/{roomId}/tags", roomsPutTags)
	r.Put("/rooms/{roomId}/image", roomsPutImage)
	r.Delete("/rooms/{roomId}", roomsDeleteRoom)
	r.Get("/rooms/{roomId}", roomsGetRoomByID)
	r.Get("/rooms/{roomId}/roles", roomsGetRoles)
	r.Put("/rooms/{roomId}/roles/{accountId}", roomsPutRoleByAccount)
	r.Put("/rooms/{roomId}/creator", roomsPutCreator)
	r.Put("/rooms/{roomId}/roles/{accountId}/invite", roomsPutRoleInvite)
	r.Get("/rooms/{roomId}/bans", roomsGetBans)
	r.Post("/rooms/{roomId}/bans", roomsPostBans)
	r.Get("/rooms/{roomId}/bans/history", roomsGetBansHistory)
}

func roomsGetIndex(c *Ctx) {
	c.OK(Obj{"service": "rooms", "status": "ok"})
}

func roomsGetSearch(c *Ctx) {
	query := c.Query("query")
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	terms := []string{}
	for _, term := range strings.Fields(strings.ReplaceAll(query, "+", " ")) {
		terms = append(terms, Casefold(term))
	}
	matches := []Obj{}
	for _, room := range roomsPublicRooms(true, false) {
		tags := []string{}
		for _, item := range AsArr(room["Tags"]) {
			if io := AsObj(item); io != nil {
				tags = append(tags, Casefold(roomsStrGet(io, "Tag")))
			}
		}
		name := Casefold(roomsStrGet(room, "Name"))
		all := true
		for _, term := range terms {
			if strings.HasPrefix(term, "#") {
				needle := strings.TrimLeft(term, "#")
				found := false
				for _, t := range tags {
					if t == needle {
						found = true
						break
					}
				}
				if !found {
					all = false
					break
				}
			} else if !strings.Contains(name, term) {
				all = false
				break
			}
		}
		if all {
			matches = append(matches, room)
		}
	}
	ordered := roomsOrdered(matches)
	c.OK(Obj{
		"Results":      roomsDtos(roomsPage(ordered, skip, take)),
		"TotalResults": len(ordered),
	})
}

func roomsGetSearchName(c *Ctx) {
	query := c.Query("query")
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	prefix := Casefold(query)
	matches := []Obj{}
	for _, room := range roomsPublicRooms(true, false) {
		if strings.HasPrefix(Casefold(roomsStrGet(room, "Name")), prefix) {
			matches = append(matches, room)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return Casefold(roomsStrGet(matches[i], "Name")) < Casefold(roomsStrGet(matches[j], "Name"))
	})
	result := []any{}
	for _, room := range roomsPage(matches, 0, take) {
		dto := roomsDto(room)
		dto["SubRooms"] = []any{}
		dto["Tags"] = []any{}
		result = append(result, dto)
	}
	c.OK(result)
}

func roomsGetAutocompleteSearch(c *Ctx) {
	query := c.Query("query")
	take, ok := roomsQueryInt(c, "take", 4)
	if !ok {
		return
	}
	needle := Casefold(query)
	if needle == "" {
		c.OK([]string{})
		return
	}
	suggestions := map[string]bool{}
	for _, room := range roomsPublicRooms(true, false) {
		name := roomsStrGet(room, "Name")
		if strings.Contains(Casefold(name), needle) {
			suggestions[name] = true
		}
		for _, item := range AsArr(room["Tags"]) {
			if io := AsObj(item); io != nil {
				tag := roomsStrGet(io, "Tag")
				if strings.Contains(Casefold(tag), strings.TrimLeft(needle, "#")) {
					if strings.HasPrefix(needle, "#") {
						suggestions["#"+tag] = true
					} else {
						suggestions[tag] = true
					}
				}
			}
		}
	}
	values := make([]string, 0, len(suggestions))
	for v := range suggestions {
		values = append(values, v)
	}
	trimmedNeedle := strings.TrimLeft(needle, "#")
	sort.SliceStable(values, func(i, j int) bool {
		ri, rj := 1, 1
		if strings.HasPrefix(Casefold(values[i]), trimmedNeedle) {
			ri = 0
		}
		if strings.HasPrefix(Casefold(values[j]), trimmedNeedle) {
			rj = 0
		}
		if ri != rj {
			return ri < rj
		}
		return Casefold(values[i]) < Casefold(values[j])
	})
	n := take
	if n < 0 {
		n = 0
	}
	if n > len(values) {
		n = len(values)
	}
	c.OK(values[:n])
}

func roomsGetHot(c *Ctx) {
	tag := c.Query("tag")
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	rooms := roomsPublicRooms(false, true)
	if tag != "" {
		wanted := strings.TrimLeft(Casefold(tag), "#")
		filtered := []Obj{}
		for _, room := range rooms {
			if roomsTagMatch(room, wanted) {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	var ordered []Obj
	if strings.TrimLeft(Casefold(tag), "#") == "new" {
		ordered = make([]Obj, len(rooms))
		copy(ordered, rooms)
		sort.SliceStable(ordered, func(i, j int) bool {
			return roomsInt(ordered[i]["RoomId"], 0) > roomsInt(ordered[j]["RoomId"], 0)
		})
	} else {
		ordered = roomsOrdered(rooms)
	}
	c.OK(Obj{
		"Results":      roomsDtos(roomsPage(ordered, skip, take)),
		"TotalResults": len(ordered),
	})
}

func roomsGetCuratedPlaylists(c *Ctx) {
	c.OK([]any{})
}

func roomsGetCarouselRising(c *Ctx) {
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	present := map[int]bool{}
	for _, record := range IterRecords(roomsCatPresence) {
		if record != nil && Truthy(record["RoomId"]) {
			present[roomsInt(record["RoomId"], 0)] = true
		}
	}
	rooms := []Obj{}
	for _, room := range roomsPublicRooms(false, true) {
		if present[roomsInt(room["RoomId"], 0)] {
			rooms = append(rooms, room)
		}
	}
	ordered := roomsOrdered(rooms)
	c.OK(Obj{
		"Results":      roomsDtos(roomsPage(ordered, skip, take)),
		"TotalResults": len(ordered),
	})
}

func roomsGetRoomsBase(c *Ctx) {
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if Truthy(room["IsDorm"]) {
			continue
		}
		for _, item := range AsArr(room["Tags"]) {
			if io := AsObj(item); io != nil && Casefold(roomsStrGet(io, "Tag")) == "base" {
				rooms = append(rooms, room)
				break
			}
		}
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		return roomsInt(rooms[i]["RoomId"], 0) < roomsInt(rooms[j]["RoomId"], 0)
	})
	c.OK(roomsDtos(roomsPage(rooms, skip, take)))
}

func roomsGetRecommendations(c *Ctx) {
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	ordered := roomsOrdered(roomsPublicRooms(false, true))
	c.OK(roomsDtos(roomsPage(ordered, skip, take)))
}

func roomsGetFeaturedRoomsCurrent(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	build, hasBuild := roomsClientBuildValue(claims)
	if !hasBuild || build != roomsInt(roomsFeaturedBuild, -1) {
		roomsNotFound(c)
		return
	}
	eligible := []Obj{}
	for _, room := range roomsPublicRooms(false, true) {
		if !roomsIsCoach(room) {
			eligible = append(eligible, room)
		}
	}
	NewPyRandom(NowUTC().UnixNano()).ShuffleObjs(eligible)
	now := NowUTC()
	roomsOut := []any{}
	n := 10
	if n > len(eligible) {
		n = len(eligible)
	}
	for _, room := range eligible[:n] {
		roomsOut = append(roomsOut, Obj{
			"RoomId":            roomsInt(room["RoomId"], 0),
			"RoomName":          roomsStrGet(room, "Name"),
			"ImageName":         roomsStrOrDef(room["ImageName"], roomsDefaultRoomImage),
			"IsRecRoomApproved": Truthy(room["IsRecRoomApproved"]),
			"ExcludeFromLists":  Truthy(room["ExcludeFromLists"]),
			"ExcludeFromSearch": Truthy(room["ExcludeFromSearch"]),
		})
	}
	c.OK(Obj{
		"FeaturedRoomGroupId": 1,
		"name":                "Featured Rooms",
		"StartAt":             roomsIso(now),
		"EndAt":               roomsIso(now.Add(7 * 24 * time.Hour)),
		"Rooms":               roomsOut,
	})
}

func roomsNameQueryPtr(c *Ctx) *string {
	if !c.HasQuery("name") {
		return nil
	}
	v := c.Query("name")
	return &v
}

func roomsGetBulk(c *Ctx) {
	claims := roomsOptionalClaims(c)
	rooms := roomsLookupRooms(c.QueryAll("id"), roomsNameQueryPtr(c), claims)
	if roomsBool(c.Query("excludePrivateRooms"), false) {
		filtered := []Obj{}
		for _, room := range rooms {
			if roomsInt(room["Accessibility"], 0) == 1 {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	c.OK(roomsDtos(rooms))
}

func roomsPostBulk(c *Ctx) {
	fields := roomsForm(c)
	ids := roomsMany(fields, "id")
	if len(ids) > 100 {
		c.JSON(400, "Too many room ids")
		return
	}
	rooms := roomsLookupRooms(ids, nil, nil)
	if roomsBool(roomsOne(fields, "excludePrivateRooms", ""), false) {
		filtered := []Obj{}
		for _, room := range rooms {
			if roomsInt(room["Accessibility"], 0) == 1 {
				filtered = append(filtered, room)
			}
		}
		rooms = filtered
	}
	c.OK(roomsDtos(rooms))
}

func roomsPostCreate(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	fields := roomsForm(c)
	name := strings.TrimSpace(roomsOne(fields, "name", ""))
	if name == "" {
		name = "Untitled Room"
	}
	room := roomsCreateRoom(name, authID, false, nil)
	c.OK(roomsDto(room))
}

func roomsGetRooms(c *Ctx) {
	ids := c.QueryAll("id")
	namePtr := roomsNameQueryPtr(c)
	if len(ids) == 0 && (namePtr == nil || *namePtr == "") {
		c.JSON(400, "An id or name is required")
		return
	}
	claims := roomsOptionalClaims(c)
	rooms := roomsLookupRooms(ids, namePtr, claims)
	if len(rooms) == 0 {
		c.OK(Obj{})
		return
	}
	if namePtr != nil && *namePtr != "" && len(ids) == 0 {
		c.OK(roomsDto(rooms[0]))
		return
	}
	var first Obj
	for _, room := range rooms {
		found := false
		for _, value := range ids {
			for _, part := range strings.Split(value, ",") {
				candidate := roomsGetRoom(strings.TrimSpace(part))
				if candidate != nil && roomsInt(candidate["RoomId"], 0) == roomsInt(room["RoomId"], 0) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if found {
			first = room
			break
		}
	}
	if first == nil {
		first = rooms[0]
	}
	c.OK(roomsDto(first))
}

func roomsGetRoomserverCreatedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if roomsInt(room["CreatorAccountId"], 0) == authID {
			rooms = append(rooms, room)
		}
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		return roomsInt(rooms[i]["RoomId"], 0) < roomsInt(rooms[j]["RoomId"], 0)
	})
	c.OK(roomsDtos(rooms))
}

func roomsGetOwnedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if Truthy(room["IsDorm"]) {
			continue
		}
		owned := roomsInt(room["CreatorAccountId"], 0) == authID
		if !owned {
			for _, entry := range AsArr(room["Roles"]) {
				if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == authID && roomsInt(eo["Role"], 0) == roomsRoleCoowner && roomsInt(eo["InvitedRole"], 0) == 0 {
					owned = true
					break
				}
			}
		}
		if owned {
			rooms = append(rooms, room)
		}
	}
	c.OK(roomsDtos(rooms))
}

func roomsGetCreatedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if roomsInt(room["CreatorAccountId"], 0) == authID {
			rooms = append(rooms, room)
		}
	}
	c.OK(roomsDtos(rooms))
}

func roomsGetContributedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if roomsInt(room["CreatorAccountId"], 0) == authID || roomsIsManagerRole(roomsRoleOf(room, authID)) {
			rooms = append(rooms, room)
		}
	}
	c.OK(roomsDtos(rooms))
}

func roomsGetDormRoomMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	c.OK(roomsProvisionDorm(authID))
}

func roomsPutDormRoomMe(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	fields := roomsForm(c)
	raw := roomsOne(fields, "roomId", "")
	if !roomsIsIntDigitLoose(raw) {
		c.JSON(400, roomsFailMixedObj("Invalid roomId"))
		return
	}
	room := roomsGetRoom(raw)
	if room == nil {
		c.JSON(404, roomsFailMixedObj("Room does not exist"))
		return
	}
	if !Truthy(room["IsDorm"]) || !roomsCanManage(room, claims) {
		c.JSON(403, roomsFailMixedObj("Not a dorm you own"))
		return
	}
	roomID := roomsInt(room["RoomId"], 0)
	WriteRecord(roomsCatDorms, authID, Obj{"AccountId": authID, "RoomId": roomID, "selected": true})
	roomsOkMixed(c, roomID)
}

func roomsGetOwnedByAccount(c *Ctx) {
	wanted := roomsInt(c.Param("accountId"), -1)
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if roomsInt(room["CreatorAccountId"], 0) == wanted && roomsInt(room["Accessibility"], 0) == 1 && !Truthy(room["IsDorm"]) {
			rooms = append(rooms, room)
		}
	}
	c.OK(roomsDtos(rooms))
}

func roomsGetFromCreators(c *Ctx) {
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 20)
	if !ok {
		return
	}
	wanted := map[int]bool{}
	for _, value := range c.QueryAll("id") {
		wanted[roomsInt(value, -1)] = true
	}
	rooms := []Obj{}
	for _, room := range roomsAllRooms() {
		if wanted[roomsInt(room["CreatorAccountId"], 0)] && roomsInt(room["Accessibility"], 0) == 1 && !Truthy(room["IsDorm"]) {
			rooms = append(rooms, room)
		}
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		return roomsInt(rooms[i]["RoomId"], 0) < roomsInt(rooms[j]["RoomId"], 0)
	})
	c.OK(roomsDtos(roomsPage(rooms, skip, take)))
}

func roomsGetShowcase(c *Ctx) {
	c.OK([]any{})
}

func roomsGetFavoritedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, record := range IterRecords(roomsCatInteractions) {
		if record != nil && roomsInt(record["AccountId"], 0) == authID && Truthy(record["Favorited"]) {
			if room := roomsGetRoom(record["RoomId"]); room != nil {
				rooms = append(rooms, room)
			}
		}
	}
	c.OK(roomsDtos(roomsPage(rooms, skip, take)))
}

func roomsGetVisitedByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	rooms := []Obj{}
	for _, record := range IterRecords(roomsCatInteractions) {
		if record != nil && roomsInt(record["AccountId"], 0) == authID && Truthy(record["LastVisitedAt"]) {
			if room := roomsGetRoom(record["RoomId"]); room != nil {
				rooms = append(rooms, room)
			}
		}
	}
	c.OK(roomsDtos(roomsPage(rooms, skip, take)))
}

func roomsGetVisitedByMeCount(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	count := 0
	for _, record := range IterRecords(roomsCatInteractions) {
		if record != nil && roomsInt(record["AccountId"], 0) == authID && Truthy(record["LastVisitedAt"]) && roomsGetRoom(record["RoomId"]) != nil {
			count++
		}
	}
	c.OK(count)
}

func roomsGetVisitedByPlayer(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	skip, ok := roomsQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := roomsQueryInt(c, "take", 50)
	if !ok {
		return
	}
	wanted := roomsInt(c.Param("playerId"), -1)
	rooms := []Obj{}
	for _, record := range IterRecords(roomsCatInteractions) {
		if record == nil || roomsInt(record["AccountId"], 0) != wanted {
			continue
		}
		if !Truthy(record["LastVisitedAt"]) {
			continue
		}
		room := roomsGetRoom(record["RoomId"])
		if room == nil {
			continue
		}
		if wanted != authID && !(roomsInt(room["Accessibility"], 0) == 1 && !Truthy(room["IsDorm"]) && !Truthy(room["ExcludeFromLists"])) {
			continue
		}
		rooms = append(rooms, room)
	}
	c.OK(roomsDtos(roomsPage(rooms, skip, take)))
}

// ---------------------------------------------------------------------------
// Per-player interaction
// ---------------------------------------------------------------------------

func roomsInteractionKey(roomID any, accountID int) string {
	return strconv.Itoa(roomsInt(roomID, 0)) + "_" + strconv.Itoa(accountID)
}

func roomsGetInteraction(roomID any, accountID int) Obj {
	record := ReadRecord(roomsCatInteractions, roomsInteractionKey(roomID, accountID))
	if record == nil {
		record = Obj{}
	}
	var lastVisited any = ""
	if v := record["LastVisitedAt"]; Truthy(v) {
		lastVisited = v
	}
	return Obj{
		"AccountId":     accountID,
		"RoomId":        roomsInt(roomID, 0),
		"Cheered":       Truthy(record["Cheered"]),
		"Favorited":     Truthy(record["Favorited"]),
		"LastVisitedAt": lastVisited,
	}
}

func roomsPutInteraction(record Obj) {
	WriteRecord(roomsCatInteractions, roomsInteractionKey(record["RoomId"], roomsInt(record["AccountId"], 0)), record)
}

func roomsInteractionDto(record Obj) Obj {
	return Obj{
		"Cheered":       Truthy(record["Cheered"]),
		"Favorited":     Truthy(record["Favorited"]),
		"LastVisitedAt": roomsNow(),
	}
}

func roomsAdjustRoomStat(roomID any, field string, delta int) {
	if delta == 0 {
		return
	}
	room := roomsGetRoom(roomID)
	if room == nil {
		return
	}
	raw := AsObj(room["Stats"])
	stats := Obj{}
	for _, key := range []string{"CheerCount", "FavoriteCount", "VisitorCount", "VisitCount"} {
		stats[key] = roomsInt(raw[key], 0)
	}
	next := roomsInt(stats[field], 0) + delta
	if next < 0 {
		next = 0
	}
	stats[field] = next
	room["Stats"] = stats
	roomsPutRoom(room)
}

func roomsActiveBoostUnits(roomID int, accountID *int) int {
	cutoff := NowUTC().Add(-roomsBoostActiveDays * 24 * time.Hour)
	total := 0
	for _, record := range IterRecords(roomsCatRoomBoosts) {
		if record == nil || roomsInt(record["RoomId"], 0) != roomID {
			continue
		}
		if accountID != nil && roomsInt(record["AccountId"], 0) != *accountID {
			continue
		}
		created, ok := roomsParseIso(record["CreatedAt"])
		if !ok || created.Before(cutoff) {
			continue
		}
		amt := roomsInt(record["Amount"], 1)
		if amt < 0 {
			amt = 0
		}
		total += amt
	}
	return total
}

func roomsGetBoostsCount(c *Ctx) {
	c.OK(roomsActiveBoostUnits(roomsInt(c.Param("roomId"), 0), nil))
}

func roomsGetBoostsByPlayerCount(c *Ctx) {
	playerID := roomsInt(c.Param("playerId"), 0)
	c.OK(roomsActiveBoostUnits(roomsInt(c.Param("roomId"), 0), &playerID))
}

func roomsPostBoostsCounts(c *Ctx) {
	fields := roomsForm(c)
	wanted := []int{}
	raws := append(roomsMany(fields, "id"), c.QueryAll("id")...)
	for _, raw := range raws {
		for _, piece := range strings.Split(raw, ",") {
			value := 0
			if roomsIsIntDigitLoose(piece) {
				value = roomsInt(strings.TrimSpace(piece), 0)
			}
			if value > 0 {
				seen := false
				for _, w := range wanted {
					if w == value {
						seen = true
						break
					}
				}
				if !seen {
					wanted = append(wanted, value)
				}
			}
		}
	}
	roomID := roomsInt(c.Param("roomId"), 0)
	out := Obj{}
	n := 200
	if n > len(wanted) {
		n = len(wanted)
	}
	for _, player := range wanted[:n] {
		p := player
		out[strconv.Itoa(player)] = roomsActiveBoostUnits(roomID, &p)
	}
	c.OK(out)
}

func roomsGetInteractionByMe(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	record := roomsGetInteraction(c.Param("roomId"), authID)
	record["LastVisitedAt"] = roomsNow()
	roomsPutInteraction(record)
	c.OK(roomsInteractionDto(record))
}

func roomsPutInteractionCheer(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	record := roomsGetInteraction(roomID, authID)
	record["Cheered"] = !Truthy(record["Cheered"])
	record["LastVisitedAt"] = roomsNow()
	roomsPutInteraction(record)
	delta := -1
	if Truthy(record["Cheered"]) {
		delta = 1
	}
	roomsAdjustRoomStat(roomID, "CheerCount", delta)
	c.OK(roomsInteractionDto(record))
}

func roomsDeleteInteractionCheer(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	record := roomsGetInteraction(roomID, authID)
	removed := Truthy(record["Cheered"])
	record["Cheered"] = false
	record["LastVisitedAt"] = roomsNow()
	roomsPutInteraction(record)
	if removed {
		roomsAdjustRoomStat(roomID, "CheerCount", -1)
	}
	c.OK(roomsInteractionDto(record))
}

func roomsPutInteractionFavorite(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	record := roomsGetInteraction(roomID, authID)
	record["Favorited"] = !Truthy(record["Favorited"])
	record["LastVisitedAt"] = roomsNow()
	roomsPutInteraction(record)
	delta := -1
	if Truthy(record["Favorited"]) {
		delta = 1
	}
	roomsAdjustRoomStat(roomID, "FavoriteCount", delta)
	c.OK(roomsInteractionDto(record))
}

func roomsDeleteInteractionFavorite(c *Ctx) {
	authID, _, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	record := roomsGetInteraction(roomID, authID)
	removed := Truthy(record["Favorited"])
	record["Favorited"] = false
	record["LastVisitedAt"] = roomsNow()
	roomsPutInteraction(record)
	if removed {
		roomsAdjustRoomStat(roomID, "FavoriteCount", -1)
	}
	c.OK(roomsInteractionDto(record))
}

// ---------------------------------------------------------------------------
// Room settings
// ---------------------------------------------------------------------------

func roomsPostClone(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	fields := roomsForm(c)
	name := strings.TrimSpace(roomsOne(fields, "name", ""))
	source := roomsGetRoom(c.Param("roomId"))
	if source == nil {
		roomsFailLower(c, "Room does not exist", nil)
		return
	}
	if !roomsCanView(source, claims) {
		roomsFailLower(c, "Room does not exist", nil)
		return
	}
	if name == "" {
		roomsFailLower(c, "A room name is required", nil)
		return
	}
	for _, room := range roomsAllRooms() {
		if Casefold(roomsStrGet(room, "Name")) == Casefold(name) {
			roomsFailLower(c, "A room with that name already exists", nil)
			return
		}
	}
	if roomsAtCap(authID, claims) {
		roomsFailLower(c, "You have reached the room limit", nil)
		return
	}
	cloningAllowed := true
	if v, present := source["CloningAllowed"]; present {
		cloningAllowed = Truthy(v)
	}
	if !cloningAllowed && !roomsIsOwner(source, claims) {
		roomsFailLower(c, "This room cannot be cloned", nil)
		return
	}
	room := roomsCreateRoom(name, authID, false, source)
	roomsOkLower(c, roomsDto(room))
}

func roomsPutDescription(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsFailUpper(c, "Room does not exist", "Rooms.DoesntExist")
		return
	}
	if !roomsCanManage(room, claims) {
		roomsFailUpper(c, "You cannot change this room", "Rooms.NotAuthorized")
		return
	}
	fields := roomsForm(c)
	room["Description"] = roomsOne(fields, "description", "")
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{roomsInt(room["CreatorAccountId"], 0)}, Obj{"RoomId": room["RoomId"], "Owner": room["CreatorAccountId"]})
	roomsOkUpper(c, nil)
}

func roomsPutName(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsFailUpper(c, "Room does not exist", "Rooms.DoesntExist")
		return
	}
	if !roomsCanManage(room, claims) {
		roomsFailUpper(c, "You cannot change this room", "Rooms.NotAuthorized")
		return
	}
	fields := roomsForm(c)
	name := strings.TrimSpace(roomsOne(fields, "name", ""))
	if name == "" {
		roomsFailUpper(c, "A room name is required", "Rooms.InvalidName")
		return
	}
	for _, other := range roomsAllRooms() {
		if roomsInt(other["RoomId"], 0) != roomsInt(room["RoomId"], 0) && Casefold(roomsStrGet(other, "Name")) == Casefold(name) {
			roomsFailUpper(c, "A room with that name already exists", "Rooms.NameTaken")
			return
		}
	}
	room["Name"] = name
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{roomsInt(room["CreatorAccountId"], 0)}, Obj{"RoomId": room["RoomId"], "Owner": room["CreatorAccountId"]})
	roomsOkUpper(c, nil)
}

func roomsFindTagIndex(tagsList []any, folded string, typ *int) int {
	for i, entry := range tagsList {
		eo := AsObj(entry)
		if eo == nil {
			continue
		}
		if typ != nil && roomsInt(eo["Type"], 0) != *typ {
			continue
		}
		if Casefold(roomsStrGet(eo, "Tag")) == folded {
			return i
		}
	}
	return -1
}

func roomsRemoveAt(list []any, idx int) []any {
	return append(list[:idx], list[idx+1:]...)
}

func roomsPutTags(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	if !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	tags := []string{}
	for _, t := range roomsMany(fields, "tag") {
		if t != "" {
			tags = append(tags, t)
		}
	}
	autoTags := []string{}
	for _, t := range roomsMany(fields, "autoTag") {
		if t != "" {
			autoTags = append(autoTags, t)
		}
	}
	primary := strings.TrimSpace(roomsOne(fields, "primaryGenreTag", ""))
	tagsList := []any{}
	for _, entry := range AsArr(room["Tags"]) {
		if eo := AsObj(entry); eo != nil {
			tagsList = append(tagsList, eo)
		}
	}

	if len(fields) == 1 && fields["tag"] != nil && len(tags) == 1 {
		wanted := Casefold(tags[0])
		if idx := roomsFindTagIndex(tagsList, wanted, nil); idx >= 0 {
			tagsList = roomsRemoveAt(tagsList, idx)
		} else {
			if roomsMainTags[wanted] {
				filtered := []any{}
				for _, entry := range tagsList {
					eo := AsObj(entry)
					if eo == nil || roomsInt(eo["Type"], 0) != 0 || !roomsMainTags[Casefold(roomsStrGet(eo, "Tag"))] {
						filtered = append(filtered, entry)
					}
				}
				tagsList = filtered
			}
			tagsList = append(tagsList, Obj{"Tag": tags[0], "Type": 0})
		}
	} else {
		filtered := []any{}
		for _, entry := range tagsList {
			if eo := AsObj(entry); eo != nil && roomsInt(eo["Type"], 0) != 0 {
				filtered = append(filtered, entry)
			}
		}
		tagsList = filtered
		zero := 0
		one := 1
		for _, tag := range tags {
			folded := Casefold(tag)
			if roomsFindTagIndex(tagsList, folded, &zero) < 0 {
				tagsList = append(tagsList, Obj{"Tag": tag, "Type": 0})
			}
		}
		for _, tag := range autoTags {
			folded := Casefold(tag)
			idx := roomsFindTagIndex(tagsList, folded, &one)
			if idx >= 0 {
				if uidx := roomsFindTagIndex(tagsList, folded, &zero); uidx >= 0 {
					tagsList = roomsRemoveAt(tagsList, uidx)
					if uidx < idx {
						idx--
					}
				}
				if existing := AsObj(tagsList[idx]); existing != nil {
					existing["Tag"] = tag
				}
			} else {
				tagsList = append(tagsList, Obj{"Tag": tag, "Type": 1})
			}
		}
		if primary != "" {
			folded := Casefold(primary)
			idx := roomsFindTagIndex(tagsList, folded, nil)
			var entry Obj
			if idx >= 0 {
				entry = AsObj(tagsList[idx])
			}
			if entry == nil {
				entry = Obj{"Tag": primary, "Type": 0}
				tagsList = append(tagsList, entry)
			}
			entry["IsPrimaryGenre"] = true
		}
	}
	if primary != "" {
		folded := Casefold(primary)
		for _, entry := range tagsList {
			if eo := AsObj(entry); eo != nil && Casefold(roomsStrGet(eo, "Tag")) != folded {
				delete(eo, "IsPrimaryGenre")
			}
		}
	}
	room["Tags"] = tagsList
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{roomsInt(room["CreatorAccountId"], 0)}, Obj{"RoomId": room["RoomId"], "Owner": room["CreatorAccountId"]})
	roomsOkLower(c, roomsDto(room))
}

func roomsPutImage(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsFailUpper(c, "This room does not exist!", "Rooms.DoesntExist")
		return
	}
	if !roomsCanManage(room, claims) && !roomsStaff(claims) {
		roomsFailUpper(c, "You are not the owner of this room!", "Rooms.NotOwner")
		return
	}
	fields := roomsForm(c)
	imageName := strings.TrimSpace(roomsOne(fields, "imageName", ""))
	if imageName == "" {
		roomsFailUpper(c, "You must provide an image!", "Rooms.InvalidImage")
		return
	}
	room["ImageName"] = imageName
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{roomsInt(room["CreatorAccountId"], 0)}, Obj{"RoomId": room["RoomId"], "Owner": room["CreatorAccountId"]})
	roomsOkUpper(c, nil)
}

func roomsDeleteRecordSafe(category string, key any) {
	if key == nil {
		return
	}
	if IntIDString(key) == "" {
		return
	}
	DeleteRecord(category, key)
}

func roomsDeleteRoom(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsOkUpper(c, nil)
		return
	}
	if !roomsIsOwner(room, claims) && !HasRole(claims, "developer") {
		roomsForbidden(c)
		return
	}
	roomID := roomsInt(room["RoomId"], 0)
	subroomIDs := []int{}
	for _, item := range roomsSubroomsFor(roomID) {
		subroomIDs = append(subroomIDs, roomsInt(item["SubRoomId"], 0))
	}
	for _, subroomID := range subroomIDs {
		roomsDeleteRecordSafe(roomsCatPermissions, subroomID)
		for _, save := range IterRecords(roomsCatSaves) {
			if save != nil && roomsInt(save["SubRoomId"], 0) == subroomID {
				roomsDeleteRecordSafe(roomsCatSaves, save["SubRoomDataSaveId"])
			}
		}
	}
	for _, subroom := range roomsSubroomsFor(roomID) {
		roomsDeleteRecordSafe(roomsCatSubrooms, subroom["SubRoomId"])
	}
	for _, category := range []string{roomsCatInteractions, roomsCatBans, roomsCatLeaderboards, roomsCatPlayerdata, roomsCatExperience, roomsCatRoomXp} {
		for _, record := range IterRecords(category) {
			if record == nil || roomsInt(record["RoomId"], 0) != roomID {
				continue
			}
			var key any
			if v := record["SubRoomDataSaveId"]; Truthy(v) {
				key = v
			} else if v := record["AccountId"]; Truthy(v) {
				key = v
			} else {
				key = record["RoomId"]
			}
			roomsDeleteRecordSafe(category, key)
		}
	}
	for _, record := range IterRecords(roomsCatDorms) {
		if record != nil && roomsInt(record["RoomId"], 0) == roomID {
			roomsDeleteRecordSafe(roomsCatDorms, record["AccountId"])
		}
	}
	imageName := roomsStrOrEmpty(room["ImageName"])
	if imageName != "" && imageName != roomsDefaultRoomImage {
		for _, key := range []string{imageName, "image/" + imageName, "room/" + imageName} {
			DeleteBlob("cdn", key)
		}
	}
	roomsDeleteRecordSafe(roomsCatRooms, roomID)
	roomsOkUpper(c, nil)
}

func roomsGetRoomByID(c *Ctx) {
	room := roomsGetRoom(c.Param("roomId"))
	claims := roomsOptionalClaims(c)
	room = roomsVisibleRoom(room, claims)
	if room == nil {
		roomsNotFound(c)
		return
	}
	unityAssetTarget := c.Query("unityAssetTarget")
	var target *int
	if roomsIsIntDigitLoose(unityAssetTarget) {
		t := roomsInt(unityAssetTarget, 0)
		target = &t
	}
	c.OK(roomsDto(room, target))
}

func roomsGetRoles(c *Ctx) {
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		c.OK([]any{})
		return
	}
	out := []any{}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil {
			out = append(out, DeepCopy(eo))
		}
	}
	c.OK(out)
}

func roomsFindRoleIndex(roles []any, targetID int) int {
	for i, entry := range roles {
		if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == targetID {
			return i
		}
	}
	return -1
}

func roomsPutRoleByAccount(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsFailLower(c, "Room does not exist", nil)
		return
	}
	fields := roomsForm(c)
	rawRole := roomsOne(fields, "role", "")
	targetID := roomsInt(c.Param("accountId"), -1)
	roles := []any{}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil {
			roles = append(roles, eo)
		}
	}
	entryIdx := roomsFindRoleIndex(roles, targetID)
	var entry Obj
	if entryIdx >= 0 {
		entry = AsObj(roles[entryIdx])
	}

	if targetID == authID {
		invited := roomsRoleNone
		if entry != nil {
			invited = roomsInt(entry["InvitedRole"], 0)
		}
		if invited == 0 {
			roomsFailLower(c, "No matching invitation", nil)
			return
		}
		if strings.TrimSpace(rawRole) == "0" {
			roles = roomsRemoveAt(roles, entryIdx)
		} else if roomsInt(rawRole, -1) == invited {
			entry["Role"] = invited
			entry["InvitedRole"] = roomsRoleNone
			entry["LastChangedByAccountId"] = authID
		} else {
			roomsFailLower(c, "No matching invitation", nil)
			return
		}
	} else {
		if !roomsCanManage(room, claims) {
			roomsForbidden(c)
			return
		}
		if rawRole == "" || strings.TrimSpace(rawRole) == "0" {
			if entry == nil {
				roomsOkLower(c, roomsDto(room))
				return
			}
			if roomsInt(entry["Role"], 0) == roomsRoleCreator || (roomsInt(entry["Role"], 0) == roomsRoleCoowner && !roomsIsOwner(room, claims)) {
				roomsFailLower(c, "This role cannot be revoked", nil)
				return
			}
			roles = roomsRemoveAt(roles, entryIdx)
		} else {
			if !roomsIsIntDigitLoose(rawRole) {
				roomsFailLower(c, "Invalid role", nil)
				return
			}
			role := roomsInt(strings.TrimSpace(rawRole), 0)
			if role == roomsRoleCoowner || role == roomsRoleCreator {
				roomsFailLower(c, "That role requires an invitation", nil)
				return
			}
			if entry == nil {
				roles = append(roles, Obj{
					"AccountId":              targetID,
					"Role":                   role,
					"LastChangedByAccountId": authID,
					"InvitedRole":            roomsRoleNone,
				})
			} else {
				entry["Role"] = role
				entry["LastChangedByAccountId"] = authID
			}
		}
	}
	room["Roles"] = roles
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{targetID}, Obj{"RoomId": room["RoomId"], "RoomInstanceId": nil, "Affected": targetID})
	roomsOkLower(c, roomsDto(room))
}

func roomsPutCreator(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsFailLower(c, "Room does not exist", nil)
		return
	}
	if !roomsIsOwner(room, claims) {
		roomsForbidden(c)
		return
	}
	if Truthy(room["IsDorm"]) {
		roomsFailLower(c, "A dorm cannot be transferred", nil)
		return
	}
	fields := roomsForm(c)
	newOwner := roomsInt(roomsOne(fields, "accountId", ""), -1)
	if newOwner <= 0 {
		roomsFailLower(c, "Invalid accountId", nil)
		return
	}
	roles := []any{}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil {
			roles = append(roles, eo)
		}
	}
	oldOwner := roomsInt(room["CreatorAccountId"], 0)
	for _, entry := range roles {
		if eo := AsObj(entry); eo != nil && roomsInt(eo["AccountId"], 0) == oldOwner {
			eo["Role"] = roomsRoleCoowner
			eo["LastChangedByAccountId"] = authID
		}
	}
	entryIdx := roomsFindRoleIndex(roles, newOwner)
	if entryIdx < 0 {
		roles = append(roles, Obj{
			"AccountId":              newOwner,
			"Role":                   roomsRoleCreator,
			"LastChangedByAccountId": authID,
			"InvitedRole":            roomsRoleNone,
		})
	} else if entry := AsObj(roles[entryIdx]); entry != nil {
		entry["Role"] = roomsRoleCreator
		entry["InvitedRole"] = roomsRoleNone
		entry["LastChangedByAccountId"] = authID
	}
	room["Roles"] = roles
	room["CreatorAccountId"] = newOwner
	roomsPutRoom(room)
	roomsNotify("RoomUpdate", []int{newOwner}, Obj{"RoomId": room["RoomId"], "Affected": newOwner})
	roomsOkLower(c, roomsDto(room))
}

func roomsPutRoleInvite(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		c.OK(Obj{"success": false})
		return
	}
	if !roomsIsOwner(room, claims) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	role := roomsInt(roomsOne(fields, "role", ""), -1)
	if role <= 0 {
		c.OK(Obj{"success": false})
		return
	}
	targetID := roomsInt(c.Param("accountId"), -1)
	roles := []any{}
	for _, entry := range AsArr(room["Roles"]) {
		if eo := AsObj(entry); eo != nil {
			roles = append(roles, eo)
		}
	}
	entryIdx := roomsFindRoleIndex(roles, targetID)
	if entryIdx < 0 {
		roles = append(roles, Obj{
			"AccountId":              targetID,
			"Role":                   roomsRoleNone,
			"LastChangedByAccountId": authID,
			"InvitedRole":            role,
		})
	} else if entry := AsObj(roles[entryIdx]); entry != nil {
		entry["InvitedRole"] = role
		entry["LastChangedByAccountId"] = authID
	}
	room["Roles"] = roles
	roomsPutRoom(room)
	roomsNotify("MessageReceived", []int{targetID}, Obj{
		"Type":      62,
		"AccountId": targetID,
		"Inviter":   authID,
		"RoomId":    room["RoomId"],
		"Role":      role,
	})
	c.OK(Obj{"success": true})
}

// ---------------------------------------------------------------------------
// Bans
// ---------------------------------------------------------------------------

func roomsBanValue(record Obj) Obj {
	var reason any
	if v := record["Reason"]; Truthy(v) {
		reason = v
	}
	var expires any
	if v := record["ExpiresAt"]; Truthy(v) {
		expires = v
	}
	return Obj{
		"RoomId":            roomsInt(record["RoomId"], 0),
		"BannedPlayerId":    roomsInt(record["BannedPlayerId"], 0),
		"BanMask":           roomsInt(record["BanMask"], 0),
		"BannedByAccountId": roomsInt(record["BannedByAccountId"], 0),
		"CreatedAt":         roomsStrOrEmpty(record["CreatedAt"]),
		"Reason":            reason,
		"ExpiresAt":         expires,
	}
}

func roomsHistoryRow(record Obj, status int, unbannedBy any, endTime any) Obj {
	var bannedBy any
	if record["BannedByAccountId"] != nil {
		bannedBy = roomsInt(record["BannedByAccountId"], 0)
	}
	banStart := ""
	if v := record["BanStartTime"]; Truthy(v) {
		banStart = PyStr(v)
	} else if v := record["CreatedAt"]; Truthy(v) {
		banStart = PyStr(v)
	}
	return Obj{
		"Status":              status,
		"UnbannedByAccountId": unbannedBy,
		"BanEndTime":          endTime,
		"Reason":              roomsStrOrEmpty(record["Reason"]),
		"AccountId":           roomsInt(record["BannedPlayerId"], 0),
		"BannedByAccountId":   bannedBy,
		"BanStartTime":        banStart,
	}
}

func roomsGetBan(roomID any, playerID any) Obj {
	pid := roomsInt(playerID, -1)
	key := roomsInteractionKey(roomID, pid)
	record := ReadRecord(roomsCatBans, key)
	if record == nil || !Truthy(record["Active"]) {
		return nil
	}
	expires, ok := roomsParseIso(record["ExpiresAt"])
	if ok && !expires.After(NowUTC()) {
		record["Active"] = false
		record["Status"] = 1
		record["BanEndTime"] = record["ExpiresAt"]
		history := AsArr(record["History"])
		if history == nil {
			history = []any{}
		}
		history = append(history, roomsHistoryRow(record, 1, nil, record["BanEndTime"]))
		record["History"] = history
		WriteRecord(roomsCatBans, key, record)
		return nil
	}
	return record
}

func roomsAllBans(roomID any) []Obj {
	result := []Obj{}
	wanted := roomsInt(roomID, -1)
	for _, record := range IterRecords(roomsCatBans) {
		if record != nil && roomsInt(record["RoomId"], 0) == wanted {
			if ban := roomsGetBan(record["RoomId"], record["BannedPlayerId"]); ban != nil {
				result = append(result, ban)
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return roomsStrOrEmpty(result[i]["CreatedAt"]) > roomsStrOrEmpty(result[j]["CreatedAt"])
	})
	return result
}

func roomsGetBans(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	out := []any{}
	for _, ban := range roomsAllBans(c.Param("roomId")) {
		banStart := ""
		if v := ban["BanStartTime"]; Truthy(v) {
			banStart = PyStr(v)
		} else if v := ban["CreatedAt"]; Truthy(v) {
			banStart = PyStr(v)
		}
		out = append(out, Obj{
			"accountId":         roomsInt(ban["BannedPlayerId"], 0),
			"bannedByAccountId": roomsInt(ban["BannedByAccountId"], 0),
			"banStartTime":      banStart,
		})
	}
	c.OK(out)
}

func roomsPostBans(c *Ctx) {
	authID, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	room := roomsGetRoom(roomID)
	if room != nil && !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	playerID := roomsInt(roomsOne(fields, "id", ""), -1)
	if playerID <= 0 {
		roomsFailLower(c, "Invalid player id", nil)
		return
	}
	if playerID == authID || (room != nil && roomsIsManagerRole(roomsRoleOf(room, playerID))) {
		roomsFailLower(c, "That player cannot be banned", nil)
		return
	}
	rawDuration := roomsOne(fields, "durationMinutes", "")
	if rawDuration != "" && (!roomsIsDigitStr(strings.TrimLeft(rawDuration, "-")) || roomsInt(rawDuration, 0) < 0) {
		roomsFailLower(c, "Invalid ban duration", nil)
		return
	}
	now := NowUTC()
	var expires any
	if rawDuration != "" && roomsInt(rawDuration, 0) != 0 {
		expires = roomsIso(now.Add(time.Duration(roomsInt(rawDuration, 0)) * time.Minute))
	}
	existing := ReadRecord(roomsCatBans, roomsInteractionKey(roomID, playerID))
	history := []any{}
	if existing != nil {
		if h := AsArr(existing["History"]); h != nil {
			for _, entry := range h {
				history = append(history, DeepCopy(entry))
			}
		}
	}
	var reason any
	if v := roomsOne(fields, "reason", ""); v != "" {
		reason = v
	}
	record := Obj{
		"RoomId":              roomsInt(roomID, 0),
		"BannedPlayerId":      playerID,
		"BanMask":             roomsInt(roomsOne(fields, "banMask", ""), 0),
		"BannedByAccountId":   authID,
		"CreatedAt":           roomsNow(),
		"BanStartTime":        roomsNow(),
		"Reason":              reason,
		"ExpiresAt":           expires,
		"BanEndTime":          expires,
		"Status":              0,
		"UnbannedByAccountId": nil,
		"Active":              true,
		"History":             history,
	}
	WriteRecord(roomsCatBans, roomsInteractionKey(roomID, playerID), record)
	presence := ReadRecord(roomsCatPresence, playerID)
	if presence != nil && roomsInt(presence["RoomId"], 0) == roomsInt(roomID, 0) {
		roomOrEmpty := room
		if roomOrEmpty == nil {
			roomOrEmpty = Obj{}
		}
		roomsNotify("ModerationKick", []int{playerID}, Obj{
			"PlayerId":         playerID,
			"GameSessionId":    presence["RoomInstanceId"],
			"IsBan":            false,
			"Duration":         0,
			"IsHostKick":       !roomsStaff(claims) || roomsCanManage(roomOrEmpty, claims),
			"PlayerIdReporter": authID,
		})
		presence["RoomId"] = roomsProvisionDorm(playerID)
		presence["SubRoomId"] = nil
		WriteRecord(roomsCatPresence, playerID, presence)
	}
	roomsOkLower(c, roomsBanValue(record))
}

func roomsGetBansHistory(c *Ctx) {
	_, claims, ok := roomsRequireAuth(c)
	if !ok {
		return
	}
	roomID := c.Param("roomId")
	room := roomsGetRoom(roomID)
	if room != nil && !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	idStr := c.Query("id")
	if !roomsIsIntDigitLoose(idStr) {
		roomsFailMixed(c, "Invalid player id")
		return
	}
	playerID := roomsInt(idStr, 0)
	record := ReadRecord(roomsCatBans, roomsInteractionKey(roomID, playerID))
	if record == nil {
		roomsOkMixed(c, Obj{"ActiveBan": nil, "PreviousBans": []any{}})
		return
	}
	active := roomsGetBan(roomID, playerID)
	var activeBan any
	if active != nil {
		activeBan = roomsHistoryRow(active, 0, nil, active["ExpiresAt"])
	}
	history := AsArr(record["History"])
	previous := make([]any, 0, len(history))
	for i := len(history) - 1; i >= 0; i-- {
		previous = append(previous, history[i])
	}
	roomsOkMixed(c, Obj{"ActiveBan": activeBan, "PreviousBans": previous})
}

func roomsIsBanned(roomID string, playerID string) bool {
	return roomsGetBan(roomID, roomsInt(playerID, -1)) != nil
}
