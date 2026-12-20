package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Port of room_import.py. Recflare URLs/try-order, upload collection and the
// import write order (subrooms+saves before blobs, room record last) follow
// the python module. roomimportRoomRecord/roomimportSubroomRecord replicate
// room_seeds._room_record/_subroom_record (defaults + ROOM_KEYS/SUBROOM_KEYS
// filtering) because roomseeds.go currently only carries the EnsureBuiltinRooms
// stub; the roomimport prefix avoids collisions with that file's helpers.

type BlobItem struct {
	Data        []byte
	ContentType string
}

type ImportFilePart struct {
	Name        string
	Data        []byte
	ContentType string
}

const (
	impRoomsCat      = "rooms"
	impSubroomsCat   = "room_subrooms"
	impSavesCat      = "room_saves"
	impCDN           = "cdn"
	impAccounts      = "accounts"
	impUnityCategory = "cdn_unity_asset"
	impRecflareRooms = "https://rooms.recflare.net"
	impRecflareAPI   = "https://api.recflare.net"
	impRecflareCDN   = "https://r2-cdn.recflare.net"
	impDefaultImage  = "DefaultRoomImage.jpg"
)

func imp_now() string { return IsoNoMicro(NowUTC()) }

// imp_int mirrors python int(str(value).strip()) with default 0
// (room_import._int / room_seeds._int): bools and "3.5" fail, unlike AsInt.
func imp_int(v any) int {
	switch t := v.(type) {
	case nil:
		return 0
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return int(n)
		}
		return 0
	case bool:
		return 0
	case int:
		return t
	case int64:
		return int(t)
	case uint64:
		return int(t)
	case float64:
		if n, err := strconv.ParseInt(strings.TrimSpace(AsStr(t)), 10, 64); err == nil {
			return int(n)
		}
		return 0
	case json.Number:
		if n, err := strconv.ParseInt(strings.TrimSpace(t.String()), 10, 64); err == nil {
			return int(n)
		}
		return 0
	default:
		return 0
	}
}

func imp_basename(name string) string {
	s := strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func imp_contentType(name, declared string) string {
	if declared != "" {
		return declared
	}
	if ext := filepath.Ext(name); ext != "" {
		if ct := mime.TypeByExtension(strings.ToLower(ext)); ct != "" {
			// python mimetypes returns the bare type, Go may append "; charset=...".
			if i := strings.Index(ct, ";"); i >= 0 {
				ct = strings.TrimSpace(ct[:i])
			}
			if ct != "" {
				return ct
			}
		}
	}
	return "application/octet-stream"
}

// imp_fetch is python _fetch (20s, 200-only); HTTPGet sets UAString
// ("RecRun/1.0 (+https://ns.rec.run)"), matching USER_AGENT.
func imp_fetch(url string) []byte {
	data, ok := HTTPGet(url, 20)
	if !ok {
		return nil
	}
	return data
}

// imp_quote mirrors urllib.parse.quote(query) with the default safe="/".
func imp_quote(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-' || c == '~' || c == '/' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// imp_list accepts []any (decoded JSON), []Obj and []string values.
func imp_list(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case []Obj:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out
	case []string:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out
	default:
		return nil
	}
}

func imp_objSlice(v any) []Obj {
	lst := imp_list(v)
	if lst == nil {
		return nil
	}
	out := make([]Obj, 0, len(lst))
	for _, e := range lst {
		if o := AsObj(e); o != nil {
			out = append(out, o)
		}
	}
	return out
}

func imp_containsStr(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// imp_strValue is AsStr guarded against containers (python str() of a
// dict/list would be its repr; AsStr recurses infinitely on those).
func imp_strValue(v any) string {
	switch v.(type) {
	case Obj, []any, []Obj, []string:
		return fmt.Sprintf("%v", v)
	default:
		return AsStr(v)
	}
}

func imp_pyStrSafe(v any) string {
	if v == nil {
		return "None"
	}
	return imp_strValue(v)
}

func imp_truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// ---------------------------------------------------------------------------
// Recflare
// ---------------------------------------------------------------------------

func FetchRecflareRoom(roomID int) Obj {
	urls := []string{
		fmt.Sprintf("%s/rooms/%d", impRecflareRooms, roomID),
		fmt.Sprintf("%s/%d", impRecflareRooms, roomID),
		fmt.Sprintf("%s/api/rooms/%d", impRecflareAPI, roomID),
	}
	for _, url := range urls {
		raw := imp_fetch(url)
		if len(raw) == 0 {
			continue
		}
		v, err := DecodeJSONBytes(raw)
		if err != nil {
			continue
		}
		obj := AsObj(v)
		if obj == nil {
			continue
		}
		// value.get("RoomId") is not None or value.get("Name")
		if rid, ok := obj["RoomId"]; ok && rid != nil {
			return obj
		}
		if Truthy(obj["Name"]) {
			return obj
		}
	}
	return nil
}

func SearchRecflareRooms(query string, skip, take int) ([]Obj, bool) {
	encoded := imp_quote(query)
	urls := []string{
		fmt.Sprintf("%s/rooms/search?query=%s&skip=%d&take=%d", impRecflareRooms, encoded, skip, take),
		fmt.Sprintf("%s/rooms/search/name?query=%s&take=%d", impRecflareRooms, encoded, take),
		fmt.Sprintf("%s/api/rooms/search?query=%s&skip=%d&take=%d", impRecflareAPI, encoded, skip, take),
	}
	for _, url := range urls {
		raw := imp_fetch(url)
		if len(raw) == 0 {
			continue
		}
		v, err := DecodeJSONBytes(raw)
		if err != nil {
			continue
		}
		var rowsRaw any
		if obj := AsObj(v); obj != nil {
			// value.get("Results", value.get("results"))
			if val, ok := obj["Results"]; ok {
				rowsRaw = val
			} else {
				rowsRaw = obj["results"]
			}
		} else if _, isList := v.([]any); isList {
			rowsRaw = v
		} else {
			rowsRaw = nil
		}
		if rows, isList := rowsRaw.([]any); isList {
			out := make([]Obj, 0, len(rows))
			for _, row := range rows {
				if o := AsObj(row); o != nil {
					out = append(out, o)
				}
			}
			return out, true
		}
	}
	return nil, false
}

func imp_assetKeys(room Obj) []string {
	keys := []string{}
	seen := map[string]bool{}
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" && !seen[s] {
			seen[s] = true
			keys = append(keys, s)
		}
	}
	add(room["ImageName"])
	add(room["DataBlob"])
	for _, subv := range imp_list(room["SubRooms"]) {
		sub := AsObj(subv)
		if sub == nil {
			continue
		}
		add(sub["DataBlob"])
		add(sub["RoomDataBlob"])
		if save := AsObj(sub["CurrentSave"]); save != nil {
			add(save["DataBlob"])
		}
	}
	return keys
}

func imp_unityFilenames(subrooms []Obj) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, sub := range subrooms {
		if sub == nil {
			continue
		}
		save := AsObj(sub["CurrentSave"])
		if save == nil {
			continue
		}
		for _, field := range []string{"UnitySubAssets", "ReferencedUnityAssets"} {
			for _, entry := range imp_list(save[field]) {
				var nameVal any
				if eo := AsObj(entry); eo != nil {
					nameVal = eo["Filename"]
				} else {
					nameVal = entry
				}
				if s, ok := nameVal.(string); ok && s != "" && !seen[s] {
					seen[s] = true
					names = append(names, s)
				}
			}
		}
	}
	return names
}

func FetchRecflareAssets(room Obj, progress func(done, total int)) map[string]BlobItem {
	blobs := map[string]BlobItem{}
	for _, key := range imp_assetKeys(room) {
		payload := imp_fetch(fmt.Sprintf("%s/room/%s", impRecflareCDN, key))
		if len(payload) > 0 {
			blobs["room/"+key] = BlobItem{Data: payload, ContentType: imp_contentType(key, "")}
		}
	}
	names := imp_unityFilenames(imp_objSlice(room["SubRooms"]))
	for index, name := range names {
		if progress != nil {
			progress(index, len(names))
		}
		payload := imp_fetch(fmt.Sprintf("%s/room/%s", impRecflareCDN, name))
		if len(payload) > 0 {
			blobs["unityasset-ref/"+name] = BlobItem{Data: payload, ContentType: "application/octet-stream"}
		}
	}
	if progress != nil {
		progress(len(names), len(names))
	}
	return blobs
}

// ---------------------------------------------------------------------------
// Uploads
// ---------------------------------------------------------------------------

func CollectUploads(files []ImportFilePart) (Obj, []Obj, map[string]BlobItem) {
	var room Obj
	subrooms := []Obj{}
	blobs := map[string]BlobItem{}

	take := func(name string, payload []byte, declared string) {
		if strings.HasSuffix(strings.ToLower(name), ".json") {
			data := payload
			// utf-8-sig: strip a leading BOM if present.
			if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
				data = data[3:]
			}
			if !utf8.Valid(data) {
				return
			}
			v, err := DecodeJSONBytes(data)
			if err != nil {
				return
			}
			var items []any
			if arr, ok := v.([]any); ok {
				items = arr
			} else {
				items = []any{v}
			}
			for _, item := range items {
				obj := AsObj(item)
				if obj == nil {
					continue
				}
				if _, ok := obj["SubRoomId"]; ok {
					subrooms = append(subrooms, obj)
				} else if room == nil {
					_, hasRoom := obj["RoomId"]
					_, hasName := obj["Name"]
					if hasRoom || hasName {
						room = obj
					}
				}
			}
			return
		}
		blobs[name] = BlobItem{Data: payload, ContentType: imp_contentType(name, declared)}
	}

	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f.Name), ".zip") {
			zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
			if err != nil {
				continue
			}
			for _, zf := range zr.File {
				if strings.HasSuffix(zf.Name, "/") || zf.FileInfo().IsDir() {
					continue
				}
				rc, err := zf.Open()
				if err != nil {
					break
				}
				data, err := io.ReadAll(rc)
				_ = rc.Close()
				if err != nil {
					break
				}
				take(zf.Name, data, "")
			}
			continue
		}
		take(f.Name, f.Data, f.ContentType)
	}
	return room, subrooms, blobs
}

// ---------------------------------------------------------------------------
// Room/subroom records (room_seeds._room_record/_subroom_record equivalents)
// ---------------------------------------------------------------------------

func roomimportRoomDefaults() Obj {
	return Obj{
		"RoomId": 0, "Name": "", "Description": "", "ImageName": "",
		"WarningMask": 0, "CustomWarning": nil, "CreatorAccountId": 1,
		"State": 0, "Accessibility": 1, "PublishState": 0,
		"SupportsLevelVoting": false, "IsRRO": false, "IsRecRoomApproved": false,
		"ExcludeFromLists": false, "ExcludeFromSearch": false,
		"SupportsScreens": true, "SupportsWalkVR": true, "SupportsTeleportVR": true,
		"SupportsVRLow": true, "SupportsQuest2": true, "SupportsMobile": true,
		"SupportsJuniors": true, "MinLevel": 0, "AgeRating": 0,
		"CreatedAt": "", "PublishedAt": "", "BecameRRStudioRoomAt": nil,
		"Stats":    Obj{"CheerCount": 0, "FavoriteCount": 0, "VisitorCount": 0, "VisitCount": 0},
		"DataBlob": "", "DataBlobHash": nil, "BoostCount": 0,
		"CurrentSnapshotId": nil, "CCU": nil, "RankingContext": nil,
		"IsDorm": false, "IsPlacePlay": false, "MaxPlayerCalculationMode": 0,
		"MaxPlayers": 16, "CloningAllowed": true, "DisableMicAutoMute": false,
		"DisableRoomComments": false, "EncryptVoiceChat": false,
		"ToxmodEnabled": false, "LoadScreenLocked": false, "UgcVersion": 0,
		"PersistenceVersion": 0, "UgcSubVersion": nil, "MinUgcSubVersion": nil,
		"AutoLocalizeRoom":    false,
		"LocalizationContext": Obj{"TargetLocale": nil, "Scope": nil, "LocalizedFields": []any{}},
		"IsDeveloperOwned":    false, "RankedEntityId": "", "SubRooms": []any{}, "Roles": []any{},
		"IsJuniorCreated": false, "Tags": []any{}, "PromoImages": []any{},
		"PromoExternalContent": []any{}, "LoadScreens": []any{},
		"RestrictedCircuitsAllowListNames": []any{}, "InventionUsage": "",
	}
}

func roomimportSubroomDefaults() Obj {
	return Obj{
		"SubRoomId": 0, "RoomId": 0, "CreatorAccountId": nil,
		"UnitySceneId": DefaultSubroomSceneID, "Name": "Main Room",
		"LastModeratedSaveModerationState": 0, "IsSandbox": false, "MaxPlayers": 16,
		"Accessibility": 1, "ShouldAutoStageSaves": true,
		"StagedSubRoomDataSaveId": nil, "CurrentSave": nil, "DataBlob": "",
		"RoomDataBlob": "", "DataSavedAt": "", "PersistenceVersion": 0,
		"InventionUsage": "",
	}
}

func roomimportRoomRecord(source Obj) Obj {
	defaults := roomimportRoomDefaults()
	for k, v := range source {
		if imp_containsStr(RoomKeys, k) {
			defaults[k] = DeepCopy(v)
		}
	}
	defaults["SubRooms"] = []any{}
	prog := false
	if Truthy(source["_progressionEnabled"]) {
		prog = true
	}
	defaults["_progressionEnabled"] = prog
	defaults["_progressionDailyLimit"] = imp_int(source["_progressionDailyLimit"])
	return defaults
}

func roomimportSubroomRecord(source Obj, roomID, subroomID int) Obj {
	defaults := roomimportSubroomDefaults()
	for k, v := range source {
		if imp_containsStr(SubroomKeys, k) {
			defaults[k] = DeepCopy(v)
		}
	}
	defaults["RoomId"] = roomID
	defaults["SubRoomId"] = subroomID
	defaults["UnitySceneId"] = NormalizeSceneID(source["UnitySceneId"])
	return defaults
}

// ---------------------------------------------------------------------------
// Import
// ---------------------------------------------------------------------------

func imp_referencedKeys(room Obj, subrooms []Obj) map[string]string {
	index := map[string]string{}
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" {
			base := imp_basename(s)
			if _, exists := index[base]; !exists {
				index[base] = s
			}
		}
	}
	add(room["ImageName"])
	add(room["DataBlob"])
	for _, sub := range subrooms {
		if sub == nil {
			continue
		}
		add(sub["DataBlob"])
		add(sub["RoomDataBlob"])
		if save := AsObj(sub["CurrentSave"]); save != nil {
			add(save["DataBlob"])
		}
		for _, name := range imp_unityFilenames([]Obj{sub}) {
			add(name)
		}
	}
	return index
}

var impUnityIDRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func imp_storeUnityAsset(ownerID int, filename string, payload []byte) {
	WriteBlob(impCDN, "room/"+filename, payload)
	recordID := impUnityIDRE.ReplaceAllString(filename, "_")
	recordID = strings.Trim(recordID, "._")
	if recordID == "" {
		recordID = "asset"
	}
	WriteRecord(impUnityCategory, recordID, Obj{
		"filename":  filename,
		"key":       "room/" + filename,
		"sha256":    Sha256Hex(payload),
		"accountId": ownerID,
		"createdAt": imp_now(),
	})
}

// imp_downgradeSafe mirrors python's try/except around downgrade_scene:
// a (hypothetical) panic from the real implementation must not fail the import.
func imp_downgradeSafe(payload []byte) (out []byte, stats Obj) {
	defer func() {
		if recover() != nil {
			out = payload
			stats = Obj{}
		}
	}()
	out, stats = DowngradeScene(payload)
	if stats == nil {
		stats = Obj{}
	}
	return out, stats
}

func ImportRoom(source Obj, subrooms []Obj, blobs map[string]BlobItem, ownerID int) (Obj, error) {
	if ReadRecord(impAccounts, ownerID) == nil {
		return nil, fmt.Errorf("Account %d does not exist", ownerID)
	}

	filtered := make([]Obj, 0, len(subrooms))
	for _, s := range subrooms {
		if s != nil {
			filtered = append(filtered, s)
		}
	}
	subrooms = filtered

	blobsCopy := make(map[string]BlobItem, len(blobs))
	for k, v := range blobs {
		blobsCopy[k] = v
	}
	blobs = blobsCopy

	referenced := imp_referencedKeys(source, subrooms)

	roomID := NextNumericID1(impRoomsCat)
	record := roomimportRoomRecord(source)
	record["RoomId"] = roomID
	name := "Imported Room"
	if v := source["Name"]; Truthy(v) {
		name = imp_strValue(v)
	}
	record["Name"] = imp_truncateRunes(name, 80)
	record["CreatorAccountId"] = ownerID
	record["IsDorm"] = false
	record["IsRRO"] = false
	record["IsRecRoomApproved"] = false
	record["State"] = 1
	record["SubRooms"] = []any{}
	record["Stats"] = Obj{"CheerCount": 0, "FavoriteCount": 0, "VisitorCount": 0, "VisitCount": 0}
	record["BoostCount"] = 0
	record["CreatedAt"] = imp_now()
	record["PublishedAt"] = imp_now()
	record["Roles"] = []any{
		Obj{
			"AccountId":              ownerID,
			"Role":                   255,
			"LastChangedByAccountId": nil,
			"InvitedRole":            0,
		},
	}
	if _, ok := record["Tags"]; !ok {
		record["Tags"] = []any{}
	}

	writtenSubrooms := []Obj{}
	for _, sourceSub := range subrooms {
		subroomID := NextNumericID1(impSubroomsCat)
		sub := roomimportSubroomRecord(sourceSub, roomID, subroomID)
		sub["CreatorAccountId"] = ownerID
		sub["StagedSubRoomDataSaveId"] = nil
		if saveSrc := AsObj(sourceSub["CurrentSave"]); saveSrc != nil {
			// dict(save): shallow copy, then stamp fresh ids.
			save := make(Obj, len(saveSrc))
			for k, v := range saveSrc {
				save[k] = v
			}
			saveID := NextNumericID1(impSavesCat)
			save["SubRoomDataSaveId"] = saveID
			save["SubRoomId"] = subroomID
			WriteRecord(impSavesCat, saveID, save)
			sub["CurrentSave"] = save
		} else {
			sub["CurrentSave"] = nil
		}
		WriteRecord(impSubroomsCat, subroomID, sub)
		writtenSubrooms = append(writtenSubrooms, sub)
	}

	if len(writtenSubrooms) == 0 {
		subroomID := NextNumericID1(impSubroomsCat)
		sub := roomimportSubroomRecord(Obj{}, roomID, subroomID)
		sub["CreatorAccountId"] = ownerID
		WriteRecord(impSubroomsCat, subroomID, sub)
		writtenSubrooms = append(writtenSubrooms, sub)
	}

	// Scene saves may come from a newer client than this server targets; only
	// those blobs are downgraded (from the input subrooms, like python).
	sceneKeys := map[string]bool{}
	for _, sub := range subrooms {
		if cs := AsObj(sub["CurrentSave"]); cs != nil {
			if v, ok := cs["DataBlob"]; ok && Truthy(v) {
				sceneKeys[imp_strValue(v)] = true
			}
		}
	}

	unityNamesList := imp_unityFilenames(subrooms)
	unityNames := map[string]bool{}
	unityBasenames := map[string]bool{}
	for _, n := range unityNamesList {
		unityNames[n] = true
		unityBasenames[imp_basename(n)] = true
	}

	imageName := ""
	if v := record["ImageName"]; Truthy(v) {
		imageName = imp_strValue(v)
	}
	// NOTE: python iterates blobs.items() in insertion order; a Go map has no
	// order, so image/scene selection among competing blobs is nondeterministic.
	for name, item := range blobs {
		payload := item.Data
		contentType := item.ContentType
		if strings.HasPrefix(name, "unityasset-ref/") {
			imp_storeUnityAsset(ownerID, name[len("unityasset-ref/"):], payload)
			continue
		}
		if strings.HasPrefix(name, "unityasset/") {
			imp_storeUnityAsset(ownerID, name[len("unityasset/"):], payload)
			continue
		}
		rawName := name
		if strings.HasPrefix(name, "room/") {
			rawName = name[len("room/"):]
		}
		target, ok := referenced[imp_basename(rawName)]
		if !ok {
			target = rawName
		}
		if unityNames[target] || unityBasenames[imp_basename(target)] {
			imp_storeUnityAsset(ownerID, target, payload)
			continue
		}
		if strings.HasPrefix(contentType, "image/") &&
			(target == imageName || imageName == "" || imageName == impDefaultImage) {
			base := imp_basename(name)
			extension := base
			if i := strings.LastIndex(base, "."); i >= 0 {
				extension = base[i+1:]
			}
			extension = strings.ToLower(extension)
			if extension != "png" && extension != "jpg" && extension != "jpeg" &&
				extension != "gif" && extension != "webp" {
				if contentType == "image/png" {
					extension = "png"
				} else {
					extension = "jpg"
				}
			}
			imageKey := fmt.Sprintf("imported/room-%d.%s", roomID, extension)
			WriteBlob("img", imageKey, payload)
			imageName = imageKey
			record["ImageName"] = imageKey
		} else {
			if sceneKeys[target] {
				downgraded, stats := imp_downgradeSafe(payload)
				if Truthy(stats["versionPatched"]) || Truthy(stats["circuitFieldsRemoved"]) ||
					Truthy(stats["fn100Removed"]) || Truthy(stats["fn5Removed"]) {
					fmt.Printf("Downgraded imported scene %s: %d -> %d bytes (version %s)\n",
						target, len(payload), len(downgraded), imp_pyStrSafe(stats["originalVersion"]))
					payload = downgraded
				}
			}
			WriteBlob(impCDN, "room/"+target, payload)
		}
	}

	if !Truthy(record["ImageName"]) {
		record["ImageName"] = impDefaultImage
	}
	WriteRecord(impRoomsCat, roomID, record)
	return record, nil
}
