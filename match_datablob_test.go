package main

import "testing"

// The matchmake instance's dataBlob must be the published CurrentSave's
// blob, recomputed per response — never the stale value captured on the
// instance record at creation (which is "" for every saved subroom,
// because the flat subroom DataBlob field is only a legacy fallback).
// An empty dataBlob on a saved dorm made clients hang at load (~25%).
func TestMatchSubRoomDataBlob(t *testing.T) {
	if got := matchSubRoomDataBlob(nil); got != "" {
		t.Fatalf("nil subroom = %q, want empty", got)
	}
	if got := matchSubRoomDataBlob(Obj{}); got != "" {
		t.Fatalf("empty subroom = %q, want empty", got)
	}
	withSave := Obj{"CurrentSave": Obj{"DataBlob": "2026-01-01/save.room"}, "DataBlob": "legacy-fallback"}
	if got := matchSubRoomDataBlob(withSave); got != "2026-01-01/save.room" {
		t.Fatalf("published save = %q, want save blob", got)
	}
	legacyOnly := Obj{"DataBlob": "legacy-fallback"}
	if got := matchSubRoomDataBlob(legacyOnly); got != "legacy-fallback" {
		t.Fatalf("legacy flat field = %q, want legacy-fallback", got)
	}
	roomDataOnly := Obj{"RoomDataBlob": "room-meta.blob"}
	if got := matchSubRoomDataBlob(roomDataOnly); got != "room-meta.blob" {
		t.Fatalf("RoomDataBlob fallback = %q, want room-meta.blob", got)
	}
}

func TestMatchInstanceDTODataBlobFromPublishedSave(t *testing.T) {
	const roomID, subID = 999101, 999102
	WriteRecord("rooms", roomID, Obj{"RoomId": roomID})
	WriteRecord("room_subrooms", subID, Obj{
		"SubRoomId": subID, "RoomId": roomID, "DataBlob": "",
		"CurrentSave": Obj{"SubRoomDataSaveId": 999103, "DataBlob": "2026-01-01/published.room"},
	})
	t.Cleanup(func() {
		DeleteRecord("rooms", roomID)
		DeleteRecord("room_subrooms", subID)
	})
	// Instance record as created before the fix: dataBlob captured stale/empty.
	instance := Obj{
		"roomInstanceId": 999100, "roomId": roomID, "subRoomId": subID,
		"dataBlob": "", "location": DefaultSubroomSceneID, "name": "^Dorm",
	}
	dto := matchInstanceDTO(instance)
	if got := dto["dataBlob"]; got != "2026-01-01/published.room" {
		t.Fatalf("DTO dataBlob = %v, want published save blob", got)
	}
}

// Dorm DTOs serve the stored UgcVersion (forcing 2 broke empty-dorm
// loads with 8702s), but a served dorm CurrentSave with OMVersion 0
// gets the template OM version filled in.
func TestDormDtoUgcVersionAndOMVersion(t *testing.T) {
	const roomID, subID = 999201, 999202
	WriteRecord("rooms", roomID, Obj{
		"RoomId": roomID, "Name": "@teco's Dorm", "IsDorm": true, "UgcVersion": 0,
		"CreatorAccountId": 1, "Roles": []any{},
	})
	WriteRecord("room_subrooms", subID, Obj{
		"SubRoomId": subID, "RoomId": roomID, "DataBlob": "",
		"CurrentSave": Obj{"SubRoomDataSaveId": 999203, "DataBlob": "2026-01-01/dorm.room", "OMVersion": 0},
	})
	t.Cleanup(func() {
		DeleteRecord("rooms", roomID)
		DeleteRecord("room_subrooms", subID)
	})
	dto := roomsDto(ReadRecord("rooms", roomID))
	if got := roomsInt(dto["UgcVersion"], -1); got != 0 {
		t.Fatalf("dorm DTO UgcVersion = %v, want stored 0 passthrough", dto["UgcVersion"])
	}
	subs := AsArr(dto["SubRooms"])
	if len(subs) != 1 {
		t.Fatalf("DTO SubRooms = %v, want 1 entry", dto["SubRooms"])
	}
	cs := AsObj(AsObj(subs[0])["CurrentSave"])
	if cs == nil || cs["OMVersion"] != 198 {
		t.Fatalf("served CurrentSave OMVersion = %v, want 198 (cs=%v)", cs["OMVersion"], cs)
	}
	// Non-dorm rooms keep their stored UgcVersion and OMVersion.
	WriteRecord("rooms", roomID+10, Obj{
		"RoomId": roomID + 10, "Name": "MakerRoom", "IsDorm": false, "UgcVersion": 1,
		"CreatorAccountId": 1, "Roles": []any{},
	})
	t.Cleanup(func() { DeleteRecord("rooms", roomID+10) })
	dto2 := roomsDto(ReadRecord("rooms", roomID+10))
	if got := roomsInt(dto2["UgcVersion"], -1); got != 1 {
		t.Fatalf("non-dorm DTO UgcVersion = %v, want 1", dto2["UgcVersion"])
	}
}

// UnityAssetId is a nullable Guid on the wire: saves that never carried
// one must serve null, not "". The client's Guid formatter throws on ""
// during room load (FailedToSpawnPlayer).
func TestSaveDtoUnityAssetIdNullWhenEmpty(t *testing.T) {
	save := Obj{"UnityAssetId": "", "SubRoomDataSaveId": 5}
	if got := roomsSaveDto(save)["UnityAssetId"]; got != nil {
		t.Fatalf("roomsSaveDto UnityAssetId = %v, want nil", got)
	}
	filtered := AsObj(roomsFilterTarget(save, nil))
	if got := filtered["UnityAssetId"]; got != nil {
		t.Fatalf("roomsFilterTarget UnityAssetId = %v, want nil", got)
	}
	withAsset := Obj{"UnityAssetId": "abc-123"}
	if got := roomsSaveDto(withAsset)["UnityAssetId"]; got != "abc-123" {
		t.Fatalf("roomsSaveDto UnityAssetId = %v, want abc-123 preserved", got)
	}
}

// Instance names are served verbatim (including the ^@ dorm form the
// Python server always sent; stripping it broke dorm loads on the
// 20250718 client with 8702s).
func TestMatchInstanceNameNormalization(t *testing.T) {
	if got := matchInstanceName("^@teco's Dorm"); got != "^@teco's Dorm" {
		t.Fatalf("dorm name = %q, want ^@teco's Dorm passthrough", got)
	}
	if got := matchInstanceName("^Soccer"); got != "^Soccer" {
		t.Fatalf("normal name = %q, want ^Soccer", got)
	}
	if got := matchInstanceName("@teco's Dorm"); got != "@teco's Dorm" {
		t.Fatalf("already-normal name = %q", got)
	}
	if got := matchInstanceName(""); got != "" {
		t.Fatalf("empty name = %q, want empty", got)
	}
}
