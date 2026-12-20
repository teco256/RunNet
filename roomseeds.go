package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mirrors room_seeds.py.

var seeds_seed_categories = []string{"rooms", "room_subrooms"}

const seeds_catalogue_key = "ImportRooms.json"

const seeds_global_edit_account_id = 1
const seeds_legacy_global_edit_account_id = 2

type seeds_seed_record struct {
	id     int
	record Obj
}

// seeds_int mirrors python _int: int(str(value).strip()) with default on
// failure. In particular float/bool values stringify to non-integer text
// ("3.0", "True") and therefore fall back to the default, unlike AsInt.
func seeds_int(value any, def int) int {
	switch t := value.(type) {
	case nil:
		return def
	case bool:
		return def
	case int:
		return t
	case int64:
		return int(t)
	case uint64:
		return int(t)
	case float64:
		return def
	case json.Number:
		s := strings.TrimSpace(t.String())
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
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

func seeds_strip_legacy_global_edit(room Obj) bool {
	if seeds_int(room["CreatorAccountId"], 0) != seeds_global_edit_account_id {
		return false
	}
	roles := AsArr(room["Roles"])
	if roles == nil {
		return false
	}
	kept := make([]any, 0, len(roles))
	changed := false
	for _, entry := range roles {
		if e := AsObj(entry); e != nil &&
			seeds_int(e["AccountId"], 0) == seeds_legacy_global_edit_account_id {
			switch seeds_int(e["Role"], 0) {
			case 10, 20, 30, 255:
				changed = true
				continue
			}
		}
		kept = append(kept, entry)
	}
	if changed {
		room["Roles"] = kept
	}
	return changed
}

func seeds_seed_records(category string) []seeds_seed_record {
	out := []seeds_seed_record{}
	for _, path := range StaticGlobJSON(category) {
		stem := strings.TrimSuffix(filepath.Base(path), ".json")
		if !IsDigitStr(stem) {
			continue
		}
		recordID, err := strconv.Atoi(stem)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		v, err := DecodeJSONBytes(data)
		if err != nil {
			continue
		}
		record := AsObj(v)
		if record == nil {
			continue
		}
		out = append(out, seeds_seed_record{id: recordID, record: record})
	}
	return out
}

func seeds_room_defaults() Obj {
	return Obj{
		"RoomId":               0,
		"Name":                 "",
		"Description":          "",
		"ImageName":            "",
		"WarningMask":          0,
		"CustomWarning":        nil,
		"CreatorAccountId":     1,
		"State":                0,
		"Accessibility":        1,
		"PublishState":         0,
		"SupportsLevelVoting":  false,
		"IsRRO":                false,
		"IsRecRoomApproved":    false,
		"ExcludeFromLists":     false,
		"ExcludeFromSearch":    false,
		"SupportsScreens":      true,
		"SupportsWalkVR":       true,
		"SupportsTeleportVR":   true,
		"SupportsVRLow":        true,
		"SupportsQuest2":       true,
		"SupportsMobile":       true,
		"SupportsJuniors":      true,
		"MinLevel":             0,
		"AgeRating":            0,
		"CreatedAt":            "",
		"PublishedAt":          "",
		"BecameRRStudioRoomAt": nil,
		"Stats": Obj{
			"CheerCount":    0,
			"FavoriteCount": 0,
			"VisitorCount":  0,
			"VisitCount":    0,
		},
		"DataBlob":                 "",
		"DataBlobHash":             nil,
		"BoostCount":               0,
		"CurrentSnapshotId":        nil,
		"CCU":                      nil,
		"RankingContext":           nil,
		"IsDorm":                   false,
		"IsPlacePlay":              false,
		"MaxPlayerCalculationMode": 0,
		"MaxPlayers":               16,
		"CloningAllowed":           true,
		"DisableMicAutoMute":       false,
		"DisableRoomComments":      false,
		"EncryptVoiceChat":         false,
		"ToxmodEnabled":            false,
		"LoadScreenLocked":         false,
		"UgcVersion":               0,
		"PersistenceVersion":       0,
		"UgcSubVersion":            nil,
		"MinUgcSubVersion":         nil,
		"AutoLocalizeRoom":         false,
		"LocalizationContext": Obj{
			"TargetLocale":    nil,
			"Scope":           nil,
			"LocalizedFields": []any{},
		},
		"IsDeveloperOwned":                 false,
		"RankedEntityId":                   "",
		"SubRooms":                         []any{},
		"Roles":                            []any{},
		"IsJuniorCreated":                  false,
		"Tags":                             []any{},
		"PromoImages":                      []any{},
		"PromoExternalContent":             []any{},
		"LoadScreens":                      []any{},
		"RestrictedCircuitsAllowListNames": []any{},
		"InventionUsage":                   "",
	}
}

func seeds_subroom_defaults() Obj {
	return Obj{
		"SubRoomId":                        0,
		"RoomId":                           0,
		"CreatorAccountId":                 nil,
		"UnitySceneId":                     DefaultSubroomSceneID,
		"Name":                             "Main Room",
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
}

func seeds_room_record(source Obj) Obj {
	defaults := seeds_room_defaults()
	for _, key := range RoomKeys {
		if value, ok := source[key]; ok {
			defaults[key] = DeepCopy(value)
		}
	}
	defaults["SubRooms"] = []any{}
	defaults["_progressionEnabled"] = Truthy(source["_progressionEnabled"])
	defaults["_progressionDailyLimit"] = seeds_int(source["_progressionDailyLimit"], 0)
	return defaults
}

func seeds_subroom_record(source Obj, room_id int, subroom_id int) Obj {
	defaults := seeds_subroom_defaults()
	for _, key := range SubroomKeys {
		if value, ok := source[key]; ok {
			defaults[key] = DeepCopy(value)
		}
	}
	defaults["RoomId"] = int(room_id)
	defaults["SubRoomId"] = int(subroom_id)
	defaults["UnitySceneId"] = NormalizeSceneID(source["UnitySceneId"])
	return defaults
}

func seeds_seed_from_catalogue() Obj {
	counts := Obj{"rooms": 0, "room_subrooms": 0, "skipped": 0, "cleaned": 0}
	raw, ok := ReadStatic(seeds_catalogue_key)
	if !ok {
		return counts
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return counts
	}
	catalogue := AsArr(v)
	if catalogue == nil {
		return counts
	}

	for _, sourceAny := range catalogue {
		source := AsObj(sourceAny)
		if source == nil || Truthy(source["IsDorm"]) {
			continue
		}
		room_id := seeds_int(source["RoomId"], 0)
		if room_id <= 0 {
			continue
		}
		existing := ReadRecord("rooms", room_id)
		if existing != nil {
			if seeds_strip_legacy_global_edit(existing) {
				WriteRecord("rooms", room_id, existing)
				counts["cleaned"] = AsInt(counts["cleaned"], 0) + 1
			} else {
				counts["skipped"] = AsInt(counts["skipped"], 0) + 1
			}
			continue
		}
		record := seeds_room_record(source)
		seeds_strip_legacy_global_edit(record)
		WriteRecord("rooms", room_id, record)
		counts["rooms"] = AsInt(counts["rooms"], 0) + 1
		for _, subSourceAny := range AsArr(source["SubRooms"]) {
			subSource := AsObj(subSourceAny)
			if subSource == nil {
				continue
			}
			subroom_id := seeds_int(subSource["SubRoomId"], 0)
			var subExisting Obj
			if subroom_id > 0 {
				subExisting = ReadRecord("room_subrooms", subroom_id)
			}
			if subExisting != nil {
				if seeds_int(subExisting["RoomId"], 0) == room_id {
					continue
				}
				subroom_id = NextNumericID1("room_subrooms")
			} else if subroom_id <= 0 {
				subroom_id = NextNumericID1("room_subrooms")
			}
			WriteRecord("room_subrooms", subroom_id, seeds_subroom_record(subSource, room_id, subroom_id))
			counts["room_subrooms"] = AsInt(counts["room_subrooms"], 0) + 1
		}
	}
	return counts
}

func EnsureBuiltinRooms() Obj {
	has_per_id_seeds := false
	for _, category := range seeds_seed_categories {
		if len(StaticGlobJSON(category)) > 0 {
			has_per_id_seeds = true
			break
		}
	}
	if !has_per_id_seeds {
		return seeds_seed_from_catalogue()
	}

	counts := Obj{"rooms": 0, "room_subrooms": 0, "skipped": 0, "cleaned": 0}
	for _, category := range seeds_seed_categories {
		for _, seed := range seeds_seed_records(category) {
			record_id := seed.id
			record := seed.record
			existing := ReadRecord(category, record_id)
			if existing != nil {
				if category == "rooms" && seeds_strip_legacy_global_edit(existing) {
					WriteRecord(category, record_id, existing)
					counts["cleaned"] = AsInt(counts["cleaned"], 0) + 1
				} else {
					counts["skipped"] = AsInt(counts["skipped"], 0) + 1
				}
				continue
			}
			if category == "rooms" {
				seeds_strip_legacy_global_edit(record)
			}
			WriteRecord(category, record_id, record)
			counts[category] = AsInt(counts[category], 0) + 1
		}
	}
	return counts
}
