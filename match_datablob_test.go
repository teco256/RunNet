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

// Dorm instance names must not carry the ^ prefix: "@teco's Dorm", not
// "^@teco's Dorm" (the client fails to resolve the scene otherwise).
func TestMatchInstanceNameNormalization(t *testing.T) {
	if got := matchInstanceName("^@teco's Dorm"); got != "@teco's Dorm" {
		t.Fatalf("dorm name = %q, want @teco's Dorm", got)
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
