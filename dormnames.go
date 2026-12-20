package main

import (
	"fmt"
	"strings"
)

// Mirrors dorm_names.py: a dorm is a room named "@<display name>'s
// Dorm", derived from its owner. The room record and any live match
// instance carrying the old name are rewritten when they drift.

const (
	dormCatAccounts  = "accounts"
	dormCatDorms     = "room_dorms"
	dormCatRooms     = "rooms"
	dormCatInstances = "match_instances"
)

// DormChange is one (kind, key, old, new) rename: kind "room" with an
// int room_id key, or kind "instance" with a string instance_id key.
type DormChange struct {
	Kind     string
	Key      any
	Old, New string
}

// AccountDormChanges is one account's pending dorm renames.
type AccountDormChanges struct {
	AccountID int
	Changes   []DormChange
}

// dormStrOrEmpty mirrors python str(value or "").
func dormStrOrEmpty(v any) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return ""
}

// DormName mirrors dorm_name.
func DormName(accountID int) string {
	account := ReadRecord(dormCatAccounts, accountID)
	if account == nil {
		account = Obj{}
	}
	label := ""
	if Truthy(account["displayName"]) {
		label = AsStr(account["displayName"])
	} else if Truthy(account["username"]) {
		label = AsStr(account["username"])
	} else {
		label = fmt.Sprintf("Player %d", accountID)
	}
	label = strings.TrimSpace(label)
	return "@" + label + "'s Dorm"
}

// SyncDormName mirrors sync_dorm_name. Nothing is written when apply
// is false.
func SyncDormName(accountID int, apply bool) []DormChange {
	changes := []DormChange{}
	dorm := ReadRecord(dormCatDorms, accountID)
	if dorm == nil {
		return changes
	}
	roomID := AsInt(dorm["RoomId"], 0)
	room := ReadRecord(dormCatRooms, roomID)
	if room == nil {
		return changes
	}

	name := DormName(accountID)
	if old := dormStrOrEmpty(room["Name"]); old != name {
		changes = append(changes, DormChange{Kind: "room", Key: roomID, Old: old, New: name})
		if apply {
			room["Name"] = name
			WriteRecord(dormCatRooms, roomID, room)
		}
	}

	instanceName := "^" + name
	for _, item := range IterRecordItems(dormCatInstances) {
		instance := item.Record
		if instance == nil || AsInt(instance["roomId"], 0) != roomID {
			continue
		}
		old := dormStrOrEmpty(instance["name"])
		if old == instanceName {
			continue
		}
		changes = append(changes, DormChange{Kind: "instance", Key: item.ID, Old: old, New: instanceName})
		if apply {
			instance["name"] = instanceName
			WriteRecord(dormCatInstances, item.ID, instance)
		}
	}
	return changes
}

// SyncAllDormNames mirrors sync_all_dorm_names: every dorm that needs
// a rename, as (account_id, changes).
func SyncAllDormNames(apply bool) []AccountDormChanges {
	results := []AccountDormChanges{}
	for _, item := range IterRecordItems(dormCatDorms) {
		dorm := item.Record
		if dorm == nil {
			continue
		}
		raw := any(item.ID)
		if Truthy(dorm["AccountId"]) {
			raw = dorm["AccountId"]
		}
		accountID := AsInt(raw, 0)
		changes := SyncDormName(accountID, apply)
		if len(changes) > 0 {
			results = append(results, AccountDormChanges{AccountID: accountID, Changes: changes})
		}
	}
	return results
}
