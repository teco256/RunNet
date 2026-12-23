package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Chunk B of routes/rooms.py (lines 1944-EOF), mounted under /rooms.
// Paths below are the python decorator paths verbatim (the /rooms group
// prefix is added by registerAll, exactly like the python mount).

const rooms2NewBuilds = 20260323

var rooms2PermissionNames = []string{"CAN_BUILD", "CAN_INVITE", "CAN_DELETE_ALL", "CAN_USE_MAKER_PEN"}

var rooms2PermissionDefaults = map[string]map[int]string{
	"CAN_BUILD":         {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
	"CAN_INVITE":        {0: "False", 10: "True", 20: "True", 30: "True", 255: "True"},
	"CAN_DELETE_ALL":    {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
	"CAN_USE_MAKER_PEN": {0: "False", 10: "False", 20: "False", 30: "True", 255: "True"},
}

var rooms2RoleTiers = []int{0, 10, 20, 30, 255}

var rooms2DevAccounts = func() map[int]bool {
	out := map[int]bool{}
	for _, item := range strings.Split(os.Getenv("ROOM_DEV_ACCOUNTS"), ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" && rooms2IsDigitStr(trimmed) {
			if n, err := strconv.Atoi(trimmed); err == nil {
				out[n] = true
			}
		}
	}
	return out
}()

func rooms2IsDigitStr(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// python: s.strip().lstrip("-").isdigit()
func rooms2IsDigitPart(s string) bool {
	return rooms2IsDigitStr(strings.TrimLeft(strings.TrimSpace(s), "-"))
}

func rooms2InteractionKey(roomID any, accountID int) string {
	return fmt.Sprintf("%d_%d", roomsInt(roomID, 0), accountID)
}

func rooms2StrOrEmpty(v any) string {
	if !Truthy(v) {
		return ""
	}
	return AsStr(v)
}

func rooms2StrOrNil(v any) any {
	s := rooms2StrOrEmpty(v)
	if s == "" {
		return nil
	}
	return s
}

// python: _filter_target(v, None) -- deepcopy with DataBlobHash removed.
func rooms2FilterNone(v any) any {
	if obj := AsObj(v); obj != nil {
		cp := AsObj(DeepCopy(obj))
		delete(cp, "DataBlobHash")
		return cp
	}
	return DeepCopy(v)
}

// python: _page(items, skip, take)
func rooms2PageObjs(items []Obj, skip, take int) []Obj {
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
	out := make([]Obj, 0, end-start)
	return append(out, items[start:end]...)
}

// python _ok_lower(None, msg): success stays True, error carries the message.
func rooms2OkLowerErr(c *Ctx, msg string) {
	c.OK(Obj{"success": true, "error": msg, "value": nil})
}

func rooms2BareObj(err string) Obj {
	var e any
	if err != "" {
		e = err
	}
	return Obj{"Success": err == "", "Error": e, "error_id": nil}
}

// Typed-int query param with a default (FastAPI 422 on bad input).
func rooms2QueryInt(c *Ctx, name string, def int) (int, bool) {
	if !c.HasQuery(name) {
		return def, true
	}
	raw := c.Query(name)
	s := strings.TrimSpace(raw)
	n, err := strconv.Atoi(s)
	if err != nil {
		c.ValidationError([]string{"query", name}, "Input should be a valid integer, unable to parse string as an integer", "int_parsing", raw)
		return 0, false
	}
	return n, true
}

// Permission records are JSON lists (python write_record of a list), which
// ReadRecord/WriteRecord (Obj-only) cannot carry; the file on disk is the
// same data/room_permissions/<id>.json either way, so go through blobs.
func rooms2ReadPermissions(subroomID int) []any {
	data, _, ok := ReadBlob("room_permissions", fmt.Sprintf("%d.json", subroomID))
	if !ok {
		return nil
	}
	v, err := DecodeJSONBytes(data)
	if err != nil {
		return nil
	}
	arr := AsArr(v)
	if arr == nil {
		return nil
	}
	out := make([]any, 0, len(arr))
	for _, item := range arr {
		if AsObj(item) != nil {
			out = append(out, item)
		}
	}
	return out
}

func rooms2WritePermissions(subroomID int, entries []any) {
	WriteBlob("room_permissions", fmt.Sprintf("%d.json", subroomID), MarshalJSONIndent(entries))
}

// python _new_subroom (chunk-A helper by origin; only chunk-B call sites here
// use the source-copying form, reproduced locally to avoid guessing its
// signature).
func rooms2NewSubroom(roomID int, name string, source Obj) Obj {
	subroom := Obj{
		"SubRoomId":                        NextNumericID1("room_subrooms"),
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
	if name == "" {
		subroom["Name"] = "Main Room"
	}
	if source != nil {
		for _, key := range []string{"UnitySceneId", "MaxPlayers", "Accessibility", "IsSandbox"} {
			if v, present := source[key]; present {
				subroom[key] = DeepCopy(v)
			}
		}
	}
	return subroom
}

func registerRooms2(r *Router) {
	r.Get("/Room_server/rooms/{roomId}/bans/{playerId}/isBanned", roomsHGetRoomServerRoomsByRoomIdBansByPlayerIdIsBanned)
	r.Get("/rooms/{roomId}/bans/{playerId}/isBanned", roomsHGetRoomsByRoomIdBansByPlayerIdIsBanned)
	r.Delete("/rooms/{roomId}/bans/bulk", roomsHDeleteRoomsByRoomIdBansBulk)
	r.Delete("/rooms/{roomId}/bans/{playerId}", roomsHDeleteRoomsByRoomIdBansByPlayerId)
	r.Post("/rooms/{roomId}/leaderboards/{leaderboardId}", roomsHPostRoomsByRoomIdLeaderboardsByLeaderboardId)
	r.Delete("/rooms/{roomId}/leaderboards/{leaderboardId}", roomsHDeleteRoomsByRoomIdLeaderboardsByLeaderboardId)
	r.Put("/rooms/{roomId}/warning", roomsHPutRoomsByRoomIdWarning)
	r.Put("/rooms/{roomId}/cloning", roomsHPutRoomsByRoomIdCloning)
	r.Put("/rooms/{roomId}/max_player_calculation_mode", roomsHPutRoomsByRoomIdMaxPlayerCalculationMode)
	r.Put("/rooms/{roomId}/restrictions", roomsHPutRoomsByRoomIdRestrictions)
	r.Put("/rooms/{roomId}/v2/restrictions", roomsHPutRoomsByRoomIdV2Restrictions)
	r.Put("/rooms/{roomId}/loadscreen", roomsHPutRoomsByRoomIdLoadscreen)
	r.Put("/rooms/{roomId}/accessibility", roomsHPutRoomsByRoomIdAccessibility)
	r.Put("/rooms/{roomId}/exclude", roomsHPutRoomsByRoomIdExclude)
	r.Get("/rooms/{roomId}/subrooms/{subRoomId}/saves", roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSaves)
	r.Get("/rooms/{roomId}/subrooms/{subRoomId}/saves/no_unity_assets", roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSavesNoUnityAssets)
	r.Get("/rooms/{roomId}/subrooms/{subRoomId}/saves/{saveId}", roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSavesBySaveId)
	r.Post("/rooms/{roomId}/subrooms/{subRoomId}/datasaves/{saveId}/requestAutomatedModeration", roomsHPostRoomsByRoomIdSubroomsBySubRoomIdDatasavesBySaveIdRequestAutomatedModeration)
	r.Get("/rooms/{roomId}/subrooms/{subRoomId}/unityasset", roomsHGetRoomsByRoomIdSubroomsBySubRoomIdUnityasset)
	r.Post("/rooms/{roomId}/subrooms/{subRoomId}/data", roomsHPostRoomsByRoomIdSubroomsBySubRoomIdData)
	r.Put("/rooms/{roomId}/subrooms/{subRoomId}/modify", roomsHPutRoomsByRoomIdSubroomsBySubRoomIdModify)
	r.Post("/rooms/{roomId}/subrooms/{subRoomId}/publish_save", roomsHPostRoomsByRoomIdSubroomsBySubRoomIdPublishSave)
	r.Put("/rooms/{roomId}/subrooms/{subRoomId}/accessibility", roomsHPutRoomsByRoomIdSubroomsBySubRoomIdAccessibility)
	r.Put("/rooms/{roomId}/subrooms/{subRoomId}/permissions", roomsHPutRoomsByRoomIdSubroomsBySubRoomIdPermissions)
	r.Post("/rooms/{roomId}/subrooms/{subRoomId}/clone", roomsHPostRoomsByRoomIdSubroomsBySubRoomIdClone)
	r.Post("/rooms/{roomId}/subrooms/{subRoomId}/move", roomsHPostRoomsByRoomIdSubroomsBySubRoomIdMove)
	r.Post("/rooms/{roomId}/subrooms", roomsHPostRoomsByRoomIdSubrooms)
	r.Delete("/rooms/{roomId}/subrooms/{subRoomId}", roomsHDeleteRoomsByRoomIdSubroomsBySubRoomId)
	r.Get("/rooms/{roomId}/similar", roomsHGetRoomsByRoomIdSimilar)
	r.Get("/rooms/{roomId}/playerdata/me", roomsHGetRoomsByRoomIdPlayerdataMe)
	r.Put("/rooms/{roomId}/playerdata/me", roomsHPutRoomsByRoomIdPlayerdataMe)
	r.Get("/rooms/{roomId}/experience", roomsHGetRoomsByRoomIdExperience)
	r.Post("/rooms/{roomId}/experience", roomsHPostRoomsByRoomIdExperience)
	r.Get("/rooms/{roomId}/experience/player", roomsHGetRoomsByRoomIdExperiencePlayer)
	r.Post("/rooms/{roomId}/experience/player", roomsHPostRoomsByRoomIdExperiencePlayer)
	r.Get("/publishState/configs", roomsHGetPublishStateConfigs)
	r.Post("/unity_assets/baked/bulk", roomsHPostUnityAssetsBakedBulk)
	r.Get("/photon_access_token", roomsHGetPhotonAccessToken)
}

// ---------------------------------------------------------------------------
// Bans (isBanned / bulk delete / single delete)
// ---------------------------------------------------------------------------

func roomsHGetRoomServerRoomsByRoomIdBansByPlayerIdIsBanned(c *Ctx) {
	_, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	c.OK(Obj{
		"success":  true,
		"error":    nil,
		"error_id": nil,
		"value":    roomsIsBanned(c.Param("roomId"), c.Param("playerId")),
	})
}

func roomsHGetRoomsByRoomIdBansByPlayerIdIsBanned(c *Ctx) {
	_, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomsOkMixed(c, roomsIsBanned(c.Param("roomId"), c.Param("playerId")))
}

func roomsHDeleteRoomsByRoomIdBansBulk(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	room := roomsGetRoom(roomID)
	if room != nil && !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	ids := []int{}
	for _, value := range roomsMany(fields, "id") {
		for _, part := range strings.Split(value, ",") {
			if rooms2IsDigitPart(part) && !rooms2ContainsInt(ids, roomsInt(part, 0)) {
				ids = append(ids, roomsInt(part, 0))
			}
		}
	}
	removed := []any{}
	for _, playerID := range ids {
		ban := roomsGetBan(roomID, playerID)
		if ban == nil {
			continue
		}
		key := rooms2InteractionKey(roomID, playerID)
		record := ReadRecord("room_bans", key)
		if record == nil {
			record = Obj{}
		}
		record["Active"] = false
		record["Status"] = 2
		record["UnbannedByAccountId"] = accountID
		banEnd := roomsNow()
		record["BanEndTime"] = banEnd
		history := AsArr(record["History"])
		if history == nil {
			history = []any{}
		}
		record["History"] = append(history, roomsHistoryRow(record, 2, accountID, banEnd))
		WriteRecord("room_bans", key, record)
		removed = append(removed, roomsBanValue(record))
	}
	if len(ids) == 0 {
		roomsFailLower(c, "No player ids supplied", nil)
		return
	}
	roomsOkLower(c, removed)
}

// python: str(item.get("Tag", ""))
func rooms2TagStr(tagObj Obj) string {
	if v, present := tagObj["Tag"]; present {
		return PyStr(v)
	}
	return ""
}

func rooms2ContainsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func roomsHDeleteRoomsByRoomIdBansByPlayerId(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	playerID := c.Param("playerId")
	room := roomsGetRoom(roomID)
	if room != nil && !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	pid := roomsInt(playerID, -1)
	record := ReadRecord("room_bans", rooms2InteractionKey(roomID, pid))
	ban := roomsGetBan(roomID, pid)
	if record == nil || ban == nil {
		roomsFailLower(c, "That player is not banned", nil)
		return
	}
	record["Active"] = false
	record["Status"] = 2
	record["UnbannedByAccountId"] = accountID
	banEnd := roomsNow()
	record["BanEndTime"] = banEnd
	history := AsArr(record["History"])
	if history == nil {
		history = []any{}
	}
	record["History"] = append(history, roomsHistoryRow(record, 2, accountID, banEnd))
	WriteRecord("room_bans", rooms2InteractionKey(roomID, pid), record)
	roomsOkLower(c, roomsBanValue(record))
}

// ---------------------------------------------------------------------------
// Leaderboards
// ---------------------------------------------------------------------------

func roomsHPostRoomsByRoomIdLeaderboardsByLeaderboardId(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil && roomsClientBuild(claims) >= rooms2NewBuilds {
		c.JSON(404, rooms2BareObj("Room does not exist"))
		return
	}
	if room == nil {
		roomsBare(c, "Room does not exist")
		return
	}
	if !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	slot := roomsInt(c.Param("leaderboardId"), -1)
	roomID := roomsInt(room["RoomId"], 0)
	WriteRecord("room_leaderboards", fmt.Sprintf("%d_%d", roomID, slot), Obj{
		"RoomId":        roomID,
		"LeaderboardId": slot,
		"Title":         roomsOne(fields, "leaderboardTitle", ""),
		"StatFormat":    roomsInt(roomsOne(fields, "statFormat", ""), 0),
		"SortAscending": roomsBool(roomsOne(fields, "sortAscending", ""), false),
	})
	roomsBare(c, "")
}

func roomsHDeleteRoomsByRoomIdLeaderboardsByLeaderboardId(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil && roomsClientBuild(claims) >= rooms2NewBuilds {
		c.JSON(404, rooms2BareObj("Room does not exist"))
		return
	}
	if room == nil {
		roomsBare(c, "Room does not exist")
		return
	}
	if !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	key := fmt.Sprintf("%d_%d", roomsInt(room["RoomId"], 0), roomsInt(c.Param("leaderboardId"), -1))
	if ReadRecord("room_leaderboards", key) == nil {
		roomsBare(c, "No such leaderboard")
		return
	}
	DeleteRecord("room_leaderboards", key)
	roomsBare(c, "")
}

// ---------------------------------------------------------------------------
// Remaining room settings
// ---------------------------------------------------------------------------

func roomsHPutRoomsByRoomIdWarning(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	room["WarningMask"] = roomsInt(roomsOne(fields, "warningMask", ""), 0)
	if _, present := fields["customWarning"]; present {
		if v := roomsOne(fields, "customWarning", ""); v != "" {
			room["CustomWarning"] = v
		} else {
			room["CustomWarning"] = nil
		}
	}
	roomsPutRoom(room)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPutRoomsByRoomIdCloning(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	room["CloningAllowed"] = roomsBool(roomsOne(fields, "cloningAllowed", ""), false)
	roomsPutRoom(room)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPutRoomsByRoomIdMaxPlayerCalculationMode(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsFailMixed(c, "You cannot change this room")
		return
	}
	if room == nil {
		roomsFailMixed(c, "Room does not exist")
		return
	}
	fields := roomsForm(c)
	raw := strings.TrimSpace(roomsOne(fields, "maxPlayerCalculationMode", ""))
	modes := map[string]int{"AllSubrooms": 0, "OnlyEntrySubrooms": 1}
	var mode int
	if v, found := modes[raw]; found {
		mode = v
	} else if raw == "0" || raw == "1" {
		mode = roomsInt(raw, 0)
	} else {
		roomsFailMixed(c, "Invalid max player calculation mode")
		return
	}
	room["MaxPlayerCalculationMode"] = mode
	roomsPutRoom(room)
	roomsOkMixed(c, roomsDto(room))
}

func roomsPutRestrictions(c *Ctx, roomID string) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(roomID)
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	if _, present := fields["ageRating"]; present {
		room["AgeRating"] = roomsInt(roomsOne(fields, "ageRating", ""), 0)
	}
	for _, key := range []string{
		"SupportsScreens", "SupportsWalkVR", "SupportsTeleportVR", "SupportsVRLow",
		"SupportsQuest2", "SupportsMobile", "SupportsJuniors",
	} {
		field := rooms2FieldCaseInsensitive(fields, key)
		if field != "" {
			room[key] = roomsBool(roomsOne(fields, field, ""), false)
		}
	}
	roomsPutRoom(room)
	roomsOkLower(c, roomsDto(room))
}

// First form field whose name casefolds to key (exact match preferred; the
// python version scans fields in submission order, which url.Values loses).
func rooms2FieldCaseInsensitive(fields map[string][]string, key string) string {
	if _, ok := fields[key]; ok {
		return key
	}
	for name := range fields {
		if Casefold(name) == Casefold(key) {
			return name
		}
	}
	return ""
}

func roomsHPutRoomsByRoomIdRestrictions(c *Ctx) {
	roomsPutRestrictions(c, c.Param("roomId"))
}

func roomsHPutRoomsByRoomIdV2Restrictions(c *Ctx) {
	roomsPutRestrictions(c, c.Param("roomId"))
}

func roomsHPutRoomsByRoomIdLoadscreen(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	room["LoadScreens"] = []any{Obj{
		"ImageName": roomsOne(fields, "imageName", ""),
		"Title":     roomsOne(fields, "title", ""),
		"Subtitle":  roomsOne(fields, "subtitle", ""),
	}}
	roomsPutRoom(room)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPutRoomsByRoomIdAccessibility(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	raw := strings.TrimSpace(roomsOne(fields, "accessibility", ""))
	names := map[string]int{"Private": 0, "Public": 1, "Unlisted": 2}
	var value int
	if v, found := names[raw]; found {
		value = v
	} else if raw == "0" || raw == "1" || raw == "2" {
		value = roomsInt(raw, 0)
	} else {
		roomsFailLower(c, "Invalid accessibility", nil)
		return
	}
	room["Accessibility"] = value
	roomsPutRoom(room)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPutRoomsByRoomIdExclude(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	if !roomsStaff(claims) {
		roomsForbidden(c)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		roomsOkLower(c, nil)
		return
	}
	fields := roomsForm(c)
	excluded := roomsBool(roomsOne(fields, "excluded", ""), false)
	room["ExcludeFromLists"] = excluded
	room["ExcludeFromSearch"] = excluded
	roomsPutRoom(room)
	excludedStr := "False"
	if excluded {
		excludedStr = "True"
	}
	fmt.Printf("[rooms:audit] exclude room=%v by=%d excluded=%s\n", room["RoomId"], accountID, excludedStr)
	roomsOkLower(c, roomsDto(room))
}

// ---------------------------------------------------------------------------
// Subrooms and saves
// ---------------------------------------------------------------------------

func roomsCanReadSaves(room Obj, claims Obj) bool {
	if roomsCanManage(room, claims) || roomsStaff(claims) {
		return true
	}
	presence := ReadRecord("match_presence", roomsInt(claims["sub"], 0))
	return presence != nil && roomsInt(presence["RoomId"], 0) == roomsInt(room["RoomId"], 0)
}

func roomsSavesFor(subroomID any) []Obj {
	wanted := roomsInt(subroomID, -1)
	saves := []Obj{}
	for _, save := range IterRecords("room_saves") {
		if save != nil && roomsInt(save["SubRoomId"], 0) == wanted {
			saves = append(saves, save)
		}
	}
	sort.SliceStable(saves, func(i, j int) bool {
		return roomsInt(saves[i]["SubRoomDataSaveId"], 0) > roomsInt(saves[j]["SubRoomDataSaveId"], 0)
	})
	return saves
}

func roomsSaveListRow(save Obj, target int, hasTarget bool) Obj {
	row := roomsSaveDto(save)
	bundles := []any{}
	for _, bv := range AsArr(save["UnitySubAssets"]) {
		bundle := AsObj(bv)
		if bundle == nil {
			continue
		}
		if hasTarget && roomsInt(bundle["Target"], 0) != target {
			continue
		}
		bundles = append(bundles, Obj{
			"UnityAssetId": rooms2StrOrEmpty(bundle["UnityAssetId"]),
			"Target":       roomsInt(bundle["Target"], 0),
			"Version":      roomsInt(bundle["Version"], 0),
			"Filename":     rooms2StrOrEmpty(bundle["Filename"]),
			"Hash":         rooms2StrOrEmpty(bundle["Hash"]),
		})
	}
	row["UnitySubAssets"] = bundles
	row["UnityAssetId"] = rooms2StrOrEmpty(save["UnityAssetId"])
	return row
}

func roomsLightSaveRow(save Obj) Obj {
	refs := AsArr(save["ReferencedUnityAssetIds"])
	refCopy := make([]any, 0, len(refs))
	refCopy = append(refCopy, refs...)
	return Obj{
		"SubRoomDataSaveId":       roomsInt(save["SubRoomDataSaveId"], 0),
		"SubRoomId":               roomsInt(save["SubRoomId"], 0),
		"UnityAssetId":            rooms2StrOrNil(save["UnityAssetId"]),
		"ReferencedUnityAssetIds": refCopy,
		"DataBlob":                save["DataBlob"],
		"DataBlobHash":            save["DataBlobHash"],
		"PersistenceVersion":      roomsInt(save["PersistenceVersion"], 0),
		"OMVersion":               roomsInt(save["OMVersion"], 0),
		"SavedByAccountId":        save["SavedByAccountId"],
		"SavedOnPlatform":         roomsInt(save["SavedOnPlatform"], 0),
		"SavedOnDeviceClass":      roomsInt(save["SavedOnDeviceClass"], 0),
		"Description":             rooms2StrOrEmpty(save["Description"]),
		"ModerationState":         roomsInt(save["ModerationState"], 0),
		"CreatedAt":               rooms2StrOrEmpty(save["CreatedAt"]),
		"UgcSubVersion":           roomsInt(save["UgcSubVersion"], 0),
	}
}

func roomsSingleSaveRow(save Obj, target int, hasTarget bool) Obj {
	bundles := []Obj{}
	for _, bv := range AsArr(save["UnitySubAssets"]) {
		bundle := AsObj(bv)
		if bundle == nil {
			continue
		}
		if hasTarget && roomsInt(bundle["Target"], 0) != target {
			continue
		}
		bundles = append(bundles, bundle)
	}
	assetID := rooms2StrOrNil(save["UnityAssetId"])
	var main Obj
	for _, bundle := range bundles {
		if roomsInt(bundle["Target"], 0) == 0 {
			main = bundle
			break
		}
	}
	if hasTarget && len(bundles) > 0 && main == nil {
		main = bundles[0]
	}
	var manifest Obj
	if assetID != nil {
		manifest = ReadRecord("room_unity_assets", assetID.(string))
	}
	if manifest == nil {
		manifest = Obj{}
	}
	subAssets := []any{}
	for _, bundle := range bundles {
		subAssets = append(subAssets, Obj{
			"UnityAssetId":   rooms2StrOrNil(bundle["UnityAssetId"]),
			"UnityAsset":     rooms2StrOrNil(bundle["Filename"]),
			"UnityAssetHash": rooms2StrOrNil(bundle["Hash"]),
		})
	}
	var refAssets any
	if Truthy(save["ReferencedUnityAssets"]) {
		refAssets = DeepCopy(save["ReferencedUnityAssets"])
	} else {
		refAssets = []any{}
	}
	var unityAsset, unityAssetHash any
	if main != nil {
		unityAsset = rooms2StrOrNil(main["Filename"])
		unityAssetHash = rooms2StrOrNil(main["Hash"])
	} else {
		unityAsset = rooms2StrOrNil(manifest["filename"])
		unityAssetHash = rooms2StrOrNil(manifest["hash"])
	}
	return Obj{
		"UnitySubAssets":        subAssets,
		"ReferencedUnityAssets": refAssets,
		"UnityAsset":            unityAsset,
		"UnityAssetHash":        unityAssetHash,
		"SubRoomDataSaveId":     roomsInt(save["SubRoomDataSaveId"], 0),
		"SubRoomId":             roomsInt(save["SubRoomId"], 0),
		"UnityAssetId":          assetID,
		"ReferencedUnityAssetIds": func() []any {
			refs := AsArr(save["ReferencedUnityAssetIds"])
			out := make([]any, 0, len(refs))
			return append(out, refs...)
		}(),
		"DataBlob":           save["DataBlob"],
		"DataBlobHash":       save["DataBlobHash"],
		"PersistenceVersion": roomsInt(save["PersistenceVersion"], 0),
		"OMVersion":          roomsInt(save["OMVersion"], 0),
		"SavedByAccountId":   save["SavedByAccountId"],
		"SavedOnPlatform":    roomsInt(save["SavedOnPlatform"], 0),
		"SavedOnDeviceClass": roomsInt(save["SavedOnDeviceClass"], 0),
		"Description":        rooms2StrOrEmpty(save["Description"]),
		"ModerationState":    roomsInt(save["ModerationState"], 0),
		"CreatedAt":          rooms2StrOrEmpty(save["CreatedAt"]),
		"UgcSubVersion":      roomsInt(save["UgcSubVersion"], 0),
	}
}

func roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSaves(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room == nil || subroom == nil || roomsInt(subroom["RoomId"], 0) != roomsInt(room["RoomId"], 0) {
		roomsForbidden(c)
		return
	}
	if !roomsCanReadSaves(room, claims) {
		roomsForbidden(c)
		return
	}
	unityAssetTarget := c.Query("unityAssetTarget")
	target := roomsInt(unityAssetTarget, -1)
	hasTarget := rooms2IsDigitPart(unityAssetTarget)
	saves := roomsSavesFor(subRoomID)
	rows := make([]Obj, 0, len(saves))
	for _, save := range saves {
		rows = append(rows, roomsSaveListRow(save, target, hasTarget))
	}
	take := roomsInt(c.Query("take"), 0)
	if take <= 0 {
		take = len(rows)
		if take == 0 {
			take = 1
		}
	}
	c.OK(Obj{
		"Results":      rooms2PageObjs(rows, roomsInt(c.Query("skip"), 0), take),
		"TotalResults": len(saves),
		"TotalCount":   len(saves),
	})
}

func roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSavesNoUnityAssets(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room == nil || subroom == nil || roomsInt(subroom["RoomId"], 0) != roomsInt(room["RoomId"], 0) {
		c.Empty(403)
		return
	}
	if !roomsCanReadSaves(room, claims) {
		roomsForbidden(c)
		return
	}
	saves := roomsSavesFor(subRoomID)
	rows := make([]Obj, 0, len(saves))
	for _, save := range saves {
		rows = append(rows, roomsLightSaveRow(save))
	}
	take := roomsInt(c.Query("take"), 0)
	if take <= 0 {
		take = len(rows)
		if take == 0 {
			take = 1
		}
	}
	c.OK(Obj{
		"Results":      rooms2PageObjs(rows, roomsInt(c.Query("skip"), 0), take),
		"TotalResults": len(saves),
		"TotalCount":   len(saves),
	})
}

func roomsHGetRoomsByRoomIdSubroomsBySubRoomIdSavesBySaveId(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room == nil || subroom == nil || roomsInt(subroom["RoomId"], 0) != roomsInt(room["RoomId"], 0) {
		roomsNotFound(c)
		return
	}
	if !roomsCanReadSaves(room, claims) {
		roomsForbidden(c)
		return
	}
	save := ReadRecord("room_saves", strings.TrimSpace(c.Param("saveId")))
	if save == nil || roomsInt(save["SubRoomId"], 0) != roomsInt(subRoomID, 0) {
		roomsNotFound(c)
		return
	}
	unityAssetTarget := c.Query("unityAssetTarget")
	target := roomsInt(unityAssetTarget, -1)
	hasTarget := rooms2IsDigitPart(unityAssetTarget)
	c.OK(roomsSingleSaveRow(save, target, hasTarget))
}

func roomsHPostRoomsByRoomIdSubroomsBySubRoomIdDatasavesBySaveIdRequestAutomatedModeration(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	if room == nil || !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	save := ReadRecord("room_saves", strings.TrimSpace(c.Param("saveId")))
	if save == nil || roomsInt(save["SubRoomId"], 0) != roomsInt(subRoomID, 0) {
		roomsNotFound(c)
		return
	}
	if state := roomsInt(save["ModerationState"], 0); state == 0 || state == 1 {
		save["ModerationState"] = 2
		WriteRecord("room_saves", save["SubRoomDataSaveId"], save)
		subroom := roomsGetSubroom(subRoomID)
		if subroom != nil {
			subroom["LastModeratedSaveModerationState"] = 2
			roomsPutSubroom(subroom)
		}
	}
	roomsOkLower(c, roomsDto(room))
}

func roomsHGetRoomsByRoomIdSubroomsBySubRoomIdUnityasset(c *Ctx) {
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room == nil || subroom == nil || roomsInt(subroom["RoomId"], 0) != roomsInt(room["RoomId"], 0) {
		roomsNotFound(c)
		return
	}
	_, claims, authOK := c.Auth()
	authorized := authOK && roomsCanReadSaves(room, claims)
	saves := roomsSavesFor(subRoomID)
	currentSave := subroom["CurrentSave"]
	publishedID := 0
	if cs := AsObj(currentSave); cs != nil {
		publishedID = roomsInt(cs["SubRoomDataSaveId"], 0)
	} else {
		publishedID = roomsInt(currentSave, 0)
	}
	unityAssetID := c.Query("unityAssetId")
	var selected Obj
	if unityAssetID != "" {
		for _, save := range saves {
			if rooms2StrOrEmpty(save["UnityAssetId"]) == unityAssetID {
				selected = save
				break
			}
		}
		if selected == nil {
			roomsNotFound(c)
			return
		}
		if !authorized && roomsInt(selected["SubRoomDataSaveId"], 0) != publishedID {
			roomsForbidden(c)
			return
		}
	} else if authorized {
		if len(saves) > 0 {
			selected = saves[0]
		}
	} else {
		for _, save := range saves {
			if roomsInt(save["SubRoomDataSaveId"], 0) == publishedID {
				selected = save
				break
			}
		}
	}
	if selected == nil {
		roomsNotFound(c)
		return
	}
	assetID := rooms2StrOrEmpty(selected["UnityAssetId"])
	var manifest Obj
	if assetID != "" {
		manifest = ReadRecord("room_unity_assets", assetID)
	}
	if manifest == nil {
		// No baked unity asset exists for this save. Answer 404 (as the
		// real server does) instead of naming the save blob as the
		// bundle: clients then loop downloading
		// /cdn/unityasset/<savekey> (which 404s) and room loads hang
		// at ~25% -- this broke every dorm save.
		roomsNotFound(c)
		return
	}
	filename := rooms2StrOrEmpty(manifest["filename"])
	if filename == "" {
		filename = rooms2StrOrEmpty(selected["DataBlob"])
	}
	if filename == "" {
		roomsNotFound(c)
		return
	}
	baked := []any{}
	for _, bv := range AsArr(manifest["bakedUnityAssets"]) {
		bundle := AsObj(bv)
		if bundle == nil || !Truthy(bundle["filename"]) {
			continue
		}
		bakedID := rooms2StrOrEmpty(bundle["unityAssetId"])
		if !Truthy(bundle["unityAssetId"]) {
			bakedID = assetID
		}
		baked = append(baked, Obj{
			"unityAssetId": bakedID,
			"target":       roomsInt(bundle["target"], 0),
			"version":      roomsInt(bundle["version"], 0),
			"filename":     rooms2StrOrEmpty(bundle["filename"]),
		})
	}
	hash := rooms2StrOrEmpty(manifest["hash"])
	if hash == "" {
		hash = rooms2StrOrEmpty(selected["DataBlobHash"])
	}
	c.OK(Obj{
		"unityAssetId":       assetID,
		"createdByAccountId": roomsInt(manifest["createdByAccountId"], 0),
		"bakedUnityAssets":   baked,
		"filename":           filename,
		"hash":               hash,
	})
}

func roomsHPostRoomsByRoomIdSubroomsBySubRoomIdData(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Empty(401)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room == nil || subroom == nil || roomsInt(subroom["RoomId"], 0) != roomsInt(room["RoomId"], 0) {
		c.Empty(401)
		return
	}
	if !(roomsCanManage(room, claims) || roomsStaff(claims)) {
		roomsForbidden(c)
		return
	}
	body := AsObj(roomsJsonBody(c, Obj{}))
	if body == nil {
		body = Obj{}
	}
	save := roomsCreateSave(roomsInt(subRoomID, 0), body, accountID)
	if !Truthy(subroom["CreatorAccountId"]) {
		subroom["CreatorAccountId"] = accountID
	}
	subroom["DataSavedAt"] = roomsNow()
	subroom["InventionUsage"] = rooms2StrOrEmpty(body["InventionUsage"])
	autoPublish, isBool := body["AutoPublish"].(bool)
	if Truthy(room["IsDorm"]) || (isBool && autoPublish) {
		subroom["CurrentSave"] = rooms2FilterNone(save)
		if roomsInt(subroom["StagedSubRoomDataSaveId"], 0) == roomsInt(save["SubRoomDataSaveId"], 0) {
			subroom["StagedSubRoomDataSaveId"] = nil
		}
	} else {
		subroom["StagedSubRoomDataSaveId"] = roomsInt(save["SubRoomDataSaveId"], 0)
	}
	roomsPutSubroom(subroom)
	roomsPutRoom(room)
	c.OK(Obj{
		"success": true,
		"error":   nil,
		"value": Obj{
			"room":            roomsDto(room),
			"subRoomDataSave": roomsCamelSave(save),
		},
	})
}

func roomsHPutRoomsByRoomIdSubroomsBySubRoomIdModify(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	subroom := roomsGetSubroom(c.Param("subRoomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	if room == nil || subroom == nil {
		roomsOkUpper(c, nil)
		return
	}
	fields := roomsForm(c)
	name := roomsOne(fields, "name", "")
	if name == "" {
		roomsOkUpper(c, nil)
		return
	}
	subroom["Name"] = name
	if _, present := fields["accessibility"]; present {
		subroom["Accessibility"] = roomsInt(roomsOne(fields, "accessibility", ""), roomsInt(subroom["Accessibility"], 0))
	}
	if _, present := fields["maxPlayers"]; present && roomsInt(roomsOne(fields, "maxPlayers", ""), 0) > 0 {
		subroom["MaxPlayers"] = roomsInt(roomsOne(fields, "maxPlayers", ""), 0)
	}
	roomsPutSubroom(subroom)
	roomsOkUpper(c, nil)
}

func roomsHPostRoomsByRoomIdSubroomsBySubRoomIdPublishSave(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		rooms2OkLowerErr(c, "Unauthorized")
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room != nil && !roomsCanManage(room, claims) {
		rooms2OkLowerErr(c, "You cannot change this room")
		return
	}
	if room == nil || subroom == nil {
		rooms2OkLowerErr(c, "Room does not exist")
		return
	}
	fields := roomsForm(c)
	saveID := roomsInt(roomsOne(fields, "subRoomDataSaveId", ""), -1)
	save := ReadRecord("room_saves", saveID)
	if save == nil || roomsInt(save["SubRoomId"], 0) != roomsInt(subRoomID, 0) {
		rooms2OkLowerErr(c, "No such save")
		return
	}
	subroom["CurrentSave"] = rooms2FilterNone(save)
	if roomsInt(subroom["StagedSubRoomDataSaveId"], 0) == saveID {
		subroom["StagedSubRoomDataSaveId"] = nil
	}
	roomsPutSubroom(subroom)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPutRoomsByRoomIdSubroomsBySubRoomIdAccessibility(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		rooms2OkLowerErr(c, "Unauthorized")
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	subroom := roomsGetSubroom(c.Param("subRoomId"))
	if room != nil && !roomsCanManage(room, claims) {
		rooms2OkLowerErr(c, "You cannot change this room")
		return
	}
	if room == nil || subroom == nil {
		rooms2OkLowerErr(c, "Room does not exist")
		return
	}
	fields := roomsForm(c)
	raw := strings.TrimSpace(roomsOne(fields, "accessibility", ""))
	names := map[string]int{"Private": 0, "Public": 1, "Unlisted": 2, "Dev_only": 3, "Dev_Unlisted": 4}
	var value int
	if v, found := names[raw]; found {
		value = v
	} else if rooms2IsDigitStr(raw) && rooms2IntInValues(names, roomsInt(raw, 0)) {
		value = roomsInt(raw, 0)
	} else {
		rooms2OkLowerErr(c, "Invalid accessibility")
		return
	}
	subroom["Accessibility"] = value
	roomsPutSubroom(subroom)
	roomsOkLower(c, roomsDto(room))
}

func rooms2IntInValues(m map[string]int, n int) bool {
	for _, v := range m {
		if v == n {
			return true
		}
	}
	return false
}

func roomsHPutRoomsByRoomIdSubroomsBySubRoomIdPermissions(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		c.Empty(401)
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	if room != nil && !roomsCanManage(room, claims) {
		roomsFailMixed(c, "You cannot change this room")
		return
	}
	if room == nil || roomsGetSubroom(subRoomID) == nil {
		roomsFailMixed(c, "Room does not exist")
		return
	}
	body := roomsJsonBody(c, []any{})
	entries := []Obj{}
	if arr := AsArr(body); arr != nil {
		for _, item := range arr {
			if entry := AsObj(item); entry != nil && Truthy(entry["Permission"]) {
				entries = append(entries, entry)
			}
		}
	}
	subroomIDInt := roomsInt(subRoomID, 0)
	current := rooms2ReadPermissions(subroomIDInt)
	if current == nil {
		current = []any{}
	}
	for _, entry := range entries {
		perm := AsStr(entry["Permission"])
		role := roomsInt(entry["Role"], 0)
		filtered := make([]any, 0, len(current))
		for _, item := range current {
			io := AsObj(item)
			if io != nil && AsStr(io["Permission"]) == perm && roomsInt(io["Role"], 0) == role {
				continue
			}
			filtered = append(filtered, item)
		}
		current = filtered
		if ov, isBool := entry["Override"].(bool); isBool && ov {
			current = append(current, Obj{
				"Permission": perm,
				"Role":       role,
				"Override":   true,
				"Type":       roomsInt(entry["Type"], 0),
				"Value":      rooms2StrOrEmpty(entry["Value"]),
			})
		}
	}
	rooms2WritePermissions(subroomIDInt, current)
	roomsOkMixed(c, roomsDto(room))
}

func roomsHPostRoomsByRoomIdSubroomsBySubRoomIdClone(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		rooms2OkLowerErr(c, "Unauthorized")
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	subroom := roomsGetSubroom(c.Param("subRoomId"))
	if room != nil && !roomsCanManage(room, claims) {
		rooms2OkLowerErr(c, "You cannot change this room")
		return
	}
	if room == nil || subroom == nil {
		rooms2OkLowerErr(c, "Room does not exist")
		return
	}
	fresh := CloneObj(subroom)
	fresh["SubRoomId"] = NextNumericID1("room_subrooms")
	fresh["RoomId"] = roomsInt(room["RoomId"], 0)
	fresh["CreatorAccountId"] = nil
	fresh["StagedSubRoomDataSaveId"] = nil
	fresh["CurrentSave"] = rooms2FilterNone(subroom["CurrentSave"])
	roomsPutSubroom(fresh)
	roomsOkLower(c, roomsDto(room))
}

func roomsHPostRoomsByRoomIdSubroomsBySubRoomIdMove(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		c.Empty(401)
		return
	}
	roomID := c.Param("roomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(c.Param("subRoomId"))
	if room != nil && !roomsCanManage(room, claims) {
		roomsFailMixed(c, "You cannot change this room")
		return
	}
	if room == nil || subroom == nil {
		roomsFailMixed(c, "Room does not exist")
		return
	}
	if len(roomsSubroomsFor(roomID)) <= 1 {
		roomsFailMixed(c, "A room needs at least one subroom")
		return
	}
	fields := roomsForm(c)
	newRoom := roomsGetRoom(roomsOne(fields, "newRoomId", ""))
	if newRoom == nil || roomsInt(newRoom["RoomId"], 0) == roomsInt(room["RoomId"], 0) {
		roomsFailMixed(c, "Invalid destination room")
		return
	}
	if !roomsCanManage(newRoom, claims) {
		roomsFailMixed(c, "You cannot manage the destination room")
		return
	}
	subroom["RoomId"] = roomsInt(newRoom["RoomId"], 0)
	roomsPutSubroom(subroom)
	roomsOkMixed(c, roomsDto(room))
}

func roomsHPostRoomsByRoomIdSubrooms(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		rooms2OkLowerErr(c, "Unauthorized")
		return
	}
	roomID := c.Param("roomId")
	room := roomsGetRoom(roomID)
	if room != nil && !roomsCanManage(room, claims) {
		rooms2OkLowerErr(c, "You cannot change this room")
		return
	}
	if room == nil {
		rooms2OkLowerErr(c, "Room does not exist")
		return
	}
	fields := roomsForm(c)
	existing := roomsSubroomsFor(roomID)
	var source Obj
	if len(existing) > 0 {
		source = existing[0]
	}
	subroom := rooms2NewSubroom(roomsInt(room["RoomId"], 0), roomsOne(fields, "name", ""), source)
	roomsPutSubroom(subroom)
	roomsOkLower(c, roomsDto(room))
}

func roomsHDeleteRoomsByRoomIdSubroomsBySubRoomId(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		rooms2OkLowerErr(c, "Unauthorized")
		return
	}
	roomID := c.Param("roomId")
	subRoomID := c.Param("subRoomId")
	room := roomsGetRoom(roomID)
	subroom := roomsGetSubroom(subRoomID)
	if room != nil && !roomsCanManage(room, claims) {
		rooms2OkLowerErr(c, "You cannot change this room")
		return
	}
	if room == nil || subroom == nil {
		rooms2OkLowerErr(c, "Room does not exist")
		return
	}
	if len(roomsSubroomsFor(roomID)) <= 1 {
		rooms2OkLowerErr(c, "A room needs at least one subroom")
		return
	}
	DeleteRecord("room_subrooms", roomsInt(subRoomID, 0))
	DeleteRecord("room_permissions", roomsInt(subRoomID, 0))
	roomsOkLower(c, roomsDto(room))
}

// ---------------------------------------------------------------------------
// Similar rooms, player data, XP, configs and session
// ---------------------------------------------------------------------------

func roomsHGetRoomsByRoomIdSimilar(c *Ctx) {
	skip, ok := rooms2QueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := rooms2QueryInt(c, "take", 50)
	if !ok {
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil {
		c.OK(Obj{"Results": []any{}, "TotalResults": 0})
		return
	}
	tags := map[string]bool{}
	for _, item := range AsArr(room["Tags"]) {
		tagObj := AsObj(item)
		if tagObj == nil {
			continue
		}
		tags[Casefold(rooms2TagStr(tagObj))] = true
	}
	if len(tags) == 0 {
		c.OK(Obj{"Results": []any{}, "TotalResults": 0})
		return
	}
	matches := []Obj{}
	for _, other := range roomsPublicRooms(false, true) {
		if roomsInt(other["RoomId"], 0) == roomsInt(room["RoomId"], 0) {
			continue
		}
		for _, item := range AsArr(other["Tags"]) {
			tagObj := AsObj(item)
			if tagObj != nil && tags[Casefold(rooms2TagStr(tagObj))] {
				matches = append(matches, other)
				break
			}
		}
	}
	ordered := roomsOrdered(matches)
	page := rooms2PageObjs(ordered, skip, take)
	results := make([]any, 0, len(page))
	for _, other := range page {
		results = append(results, roomsDto(other))
	}
	c.OK(Obj{"Results": results, "TotalResults": len(ordered)})
}

func roomsHGetRoomsByRoomIdPlayerdataMe(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	record := ReadRecord("room_playerdata", rooms2InteractionKey(c.Param("roomId"), accountID))
	data := ""
	if record != nil {
		data = rooms2StrOrEmpty(record["Data"])
	}
	c.OK(Obj{"Data": data})
}

func roomsHPutRoomsByRoomIdPlayerdataMe(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	if roomsGetRoom(roomID) == nil {
		roomsNotFound(c)
		return
	}
	fields := roomsForm(c)
	data := roomsOne(fields, "data", "")
	WriteRecord("room_playerdata", rooms2InteractionKey(roomID, accountID), Obj{
		"RoomId":    roomsInt(roomID, 0),
		"AccountId": accountID,
		"Data":      data,
	})
	c.OK(Obj{"Data": data})
}

func roomsExperience(roomID int) Obj {
	record := ReadRecord("room_experience", roomID)
	if record == nil {
		record = Obj{}
	}
	return Obj{
		"Enabled":    Truthy(record["Enabled"]),
		"DailyLimit": roomsInt(record["DailyLimit"], 0),
	}
}

func roomsHGetRoomsByRoomIdExperience(c *Ctx) {
	roomID := c.Param("roomId")
	if roomsGetRoom(roomID) == nil {
		roomsNotFound(c)
		return
	}
	c.OK(roomsExperience(roomsInt(roomID, 0)))
}

func roomsHPostRoomsByRoomIdExperience(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	room := roomsGetRoom(c.Param("roomId"))
	if room == nil && roomsClientBuild(claims) >= rooms2NewBuilds {
		c.JSON(404, rooms2BareObj("Room does not exist"))
		return
	}
	if room == nil {
		roomsBare(c, "Room does not exist")
		return
	}
	if !roomsCanManage(room, claims) {
		roomsForbidden(c)
		return
	}
	fields := roomsForm(c)
	roomID := roomsInt(room["RoomId"], 0)
	WriteRecord("room_experience", roomID, Obj{
		"RoomId":     roomID,
		"Enabled":    roomsBool(roomsOne(fields, "enabled", ""), false),
		"DailyLimit": roomsInt(roomsOne(fields, "dailyLimit", ""), 0),
	})
	roomsBare(c, "")
}

func roomsXpDto(roomID int, accountID int) Obj {
	record := ReadRecord("room_xp", rooms2InteractionKey(roomID, accountID))
	if record == nil {
		record = Obj{}
	}
	return Obj{
		"RoomExperienceEnabled": roomsExperience(roomID)["Enabled"],
		"Experience":            roomsInt(record["Experience"], 0),
		"ConcurrencyCode":       UUID4(),
	}
}

func roomsHGetRoomsByRoomIdExperiencePlayer(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	if roomsGetRoom(roomID) == nil {
		roomsNotFound(c)
		return
	}
	c.OK(roomsXpDto(roomsInt(roomID, 0), accountID))
}

func roomsHPostRoomsByRoomIdExperiencePlayer(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	roomID := c.Param("roomId")
	if roomsGetRoom(roomID) == nil {
		roomsNotFound(c)
		return
	}
	fields := roomsForm(c)
	key := rooms2InteractionKey(roomID, accountID)
	record := ReadRecord("room_xp", key)
	if len(record) == 0 {
		record = Obj{"RoomId": roomsInt(roomID, 0), "AccountId": accountID, "Experience": 0}
	}
	record["Experience"] = roomsInt(record["Experience"], 0) + roomsInt(roomsOne(fields, "increment", ""), 0)
	WriteRecord("room_xp", key, record)
	roomsOkMixed(c, roomsXpDto(roomsInt(roomID, 0), accountID))
}

func roomsHGetPublishStateConfigs(c *Ctx) {
	c.OK(Obj{
		"value": Obj{
			"UpdateMaxCount":            10,
			"UpdateRollingWindowInDays": 7,
			"UpdateExpirationInDays":    30,
			"UpdateCooldownInDays":      1,
		},
		"success":  true,
		"error_id": nil,
		"error":    nil,
	})
}

func roomsHPostUnityAssetsBakedBulk(c *Ctx) {
	fields := roomsForm(c)
	if !rooms2IsDigitPart(roomsOne(fields, "target", "")) {
		c.OK([]any{})
		return
	}
	target := roomsInt(roomsOne(fields, "target", ""), 0)
	version := roomsInt(roomsOne(fields, "version", ""), -1)
	result := []any{}
	for _, assetIDRaw := range roomsMany(fields, "id") {
		assetID := strings.TrimSpace(assetIDRaw)
		manifest := ReadRecord("room_unity_assets", assetID)
		if manifest == nil {
			continue
		}
		bundles := []Obj{}
		for _, bv := range AsArr(manifest["bakedUnityAssets"]) {
			bundle := AsObj(bv)
			if bundle != nil && roomsInt(bundle["target"], 0) == target && Truthy(bundle["filename"]) {
				bundles = append(bundles, bundle)
			}
		}
		if len(bundles) == 0 {
			continue
		}
		bundle := bundles[len(bundles)-1]
		for _, candidate := range bundles {
			if roomsInt(candidate["version"], 0) == version {
				bundle = candidate
				break
			}
		}
		hash := rooms2StrOrEmpty(bundle["hash"])
		if hash == "" {
			hash = rooms2StrOrEmpty(manifest["hash"])
		}
		result = append(result, Obj{
			"UnityAssetId": assetID,
			"Target":       target,
			"Version":      roomsInt(bundle["version"], 0),
			"Filename":     AsStr(bundle["filename"]),
			"Hash":         hash,
		})
	}
	c.OK(result)
}

func roomsHGetPhotonAccessToken(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		roomsUnauthorized(c, false)
		return
	}
	presence := ReadRecord("match_presence", accountID)
	roomID := 0
	if presence != nil {
		roomID = roomsInt(presence["RoomId"], 0)
	}
	var room Obj
	if roomID != 0 {
		room = roomsGetRoom(roomID)
	}
	subroomID := 0
	if presence != nil {
		subroomID = roomsInt(presence["SubRoomId"], 0)
	}
	overrides := rooms2ReadPermissions(subroomID)
	manager := room != nil && roomsCanManage(room, claims)
	role := 0
	if room != nil {
		role = roomsRoleOf(room, accountID)
	}

	valueFor := func(permission string, wantedRole int) string {
		var best Obj
		bestRole := 0
		found := false
		for _, item := range overrides {
			entry := AsObj(item)
			if entry == nil {
				continue
			}
			if AsStr(entry["Permission"]) == permission && roomsInt(entry["Role"], 0) <= wantedRole {
				r := roomsInt(entry["Role"], 0)
				if !found || r > bestRole {
					best = entry
					bestRole = r
					found = true
				}
			}
		}
		if found {
			return rooms2StrOrEmpty(best["Value"])
		}
		if byRole, ok := rooms2PermissionDefaults[permission]; ok {
			if v, ok := byRole[wantedRole]; ok {
				return v
			}
		}
		return "False"
	}

	names := append([]string{}, rooms2PermissionNames...)
	origNames := map[string]bool{}
	for _, n := range rooms2PermissionNames {
		origNames[n] = true
	}
	for _, item := range overrides {
		entry := AsObj(item)
		if entry == nil {
			continue
		}
		if name := AsStr(entry["Permission"]); !origNames[name] {
			names = append(names, name)
		}
	}

	permissions := []any{}
	if manager {
		for _, permission := range names {
			for _, tier := range rooms2RoleTiers {
				var exact Obj
				for _, item := range overrides {
					entry := AsObj(item)
					if entry != nil && AsStr(entry["Permission"]) == permission && roomsInt(entry["Role"], 0) == tier {
						exact = entry
						break
					}
				}
				typ := 0
				var value string
				if exact != nil {
					typ = roomsInt(exact["Type"], 0)
					value = PyStr(exact["Value"])
				} else {
					value = valueFor(permission, tier)
				}
				permissions = append(permissions, Obj{
					"Override":   exact != nil,
					"Permission": permission,
					"Role":       tier,
					"Type":       typ,
					"Value":      value,
				})
			}
		}
	} else {
		roles := []int{0}
		if role != 0 {
			roles = []int{0, role}
			sort.Ints(roles)
		}
		for _, permission := range names {
			for _, tier := range roles {
				value := valueFor(permission, tier)
				if permission == "CAN_USE_MAKER_PEN" && rooms2DevAccounts[accountID] {
					value = "True"
				}
				permissions = append(permissions, Obj{
					"Override":   true,
					"Permission": permission,
					"Role":       tier,
					"Type":       0,
					"Value":      value,
				})
			}
		}
	}

	var roomInstanceID any
	if presence != nil {
		if v := roomsInt(presence["RoomInstanceId"], 0); v != 0 {
			roomInstanceID = v
		}
	}
	c.OK(Obj{
		"Permissions":       permissions,
		"PhotonAccessToken": "",
		"RoomInstanceId":    roomInstanceID,
	})
}
