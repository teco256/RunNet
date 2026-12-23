package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The subrooms unityasset endpoint must 404 when the save has no baked
// unity asset/manifest, instead of naming the save blob as the bundle
// filename (clients then loop on /cdn/unityasset/<savekey> downloads
// and room loads hang at ~25%).
func TestUnityassetEndpointRequiresManifest(t *testing.T) {
	roomID, subID, saveID := 999001, 999002, 999003
	WriteRecord("rooms", roomID, Obj{"RoomId": roomID, "CreatorAccountId": 1})
	WriteRecord("room_subrooms", subID, Obj{
		"SubRoomId": subID, "RoomId": roomID,
		"CurrentSave": Obj{"SubRoomDataSaveId": saveID, "DataBlob": "2026-01-01/test.room", "UnityAssetId": ""},
	})
	WriteRecord("room_saves", saveID, Obj{
		"SubRoomDataSaveId": saveID, "SubRoomId": subID,
		"DataBlob": "2026-01-01/test.room", "UnityAssetId": "",
	})
	t.Cleanup(func() {
		DeleteRecord("rooms", roomID)
		DeleteRecord("room_subrooms", subID)
		DeleteRecord("room_saves", saveID)
		DeleteRecord("room_unity_assets", "asset-test-1")
	})

	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/rooms/rooms/999001/subrooms/999002/unityasset", nil)
		rec := httptest.NewRecorder()
		ctx := &Ctx{W: rec, R: req, Params: map[string]string{"roomId": "999001", "subRoomId": "999002"}}
		roomsHGetRoomsByRoomIdSubroomsBySubRoomIdUnityasset(ctx)
		return rec
	}

	if rec := call(); rec.Code != 404 {
		t.Fatalf("no manifest: status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}

	// With a manifest record the endpoint serves the baked bundle info.
	WriteRecord("room_saves", saveID, Obj{
		"SubRoomDataSaveId": saveID, "SubRoomId": subID,
		"DataBlob": "2026-01-01/test.room", "UnityAssetId": "asset-test-1",
	})
	WriteRecord("room_unity_assets", "asset-test-1", Obj{
		"unityAssetId": "asset-test-1", "filename": "bundle1.bundle",
		"hash": "abc123", "createdByAccountId": 1, "bakedUnityAssets": []any{},
	})
	rec := call()
	if rec.Code != 200 {
		t.Fatalf("with manifest: status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "bundle1.bundle") {
		t.Fatalf("with manifest: body = %s, want bundle1.bundle filename", body)
	}
}
