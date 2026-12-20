package main

import "strings"

// Mirrors constants.py.

const DefaultSubroomSceneID = "76d98498-60a1-430c-ab76-b54a29b7a163"

var RoomKeys = []string{
	"RoomId", "Name", "Description", "ImageName", "WarningMask", "CustomWarning",
	"CreatorAccountId", "State", "Accessibility", "PublishState", "SupportsLevelVoting",
	"IsRRO", "IsRecRoomApproved", "ExcludeFromLists", "ExcludeFromSearch",
	"SupportsScreens", "SupportsWalkVR", "SupportsTeleportVR", "SupportsVRLow",
	"SupportsQuest2", "SupportsMobile", "SupportsJuniors", "MinLevel", "AgeRating",
	"CreatedAt", "PublishedAt", "BecameRRStudioRoomAt", "Stats", "DataBlob",
	"DataBlobHash", "BoostCount", "CurrentSnapshotId", "CCU", "RankingContext",
	"IsDorm", "IsPlacePlay", "MaxPlayerCalculationMode", "MaxPlayers", "CloningAllowed",
	"DisableMicAutoMute", "DisableRoomComments", "EncryptVoiceChat", "ToxmodEnabled",
	"LoadScreenLocked", "UgcVersion", "PersistenceVersion", "UgcSubVersion",
	"MinUgcSubVersion", "AutoLocalizeRoom", "LocalizationContext", "IsDeveloperOwned",
	"RankedEntityId", "SubRooms", "Roles", "IsJuniorCreated", "Tags", "PromoImages",
	"PromoExternalContent", "LoadScreens", "RestrictedCircuitsAllowListNames",
	"InventionUsage",
}

var SubroomKeys = []string{
	"SubRoomId", "RoomId", "CreatorAccountId", "UnitySceneId", "Name",
	"LastModeratedSaveModerationState", "IsSandbox", "MaxPlayers", "Accessibility",
	"ShouldAutoStageSaves", "StagedSubRoomDataSaveId", "CurrentSave", "DataBlob",
	"RoomDataBlob", "DataSavedAt", "PersistenceVersion", "InventionUsage",
}

func NormalizeSceneID(value any) string {
	if s, ok := value.(string); ok {
		candidate := strings.TrimSpace(s)
		parts := strings.Split(candidate, "-")
		if len(parts) == 5 {
			lengths := []int{8, 4, 4, 4, 12}
			valid := true
			for i, part := range parts {
				if len(part) != lengths[i] {
					valid = false
					break
				}
				for _, char := range part {
					if !isHexDigit(rune(char)) {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
			}
			if valid {
				return candidate
			}
		}
	}
	return DefaultSubroomSceneID
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

const DefaultPhotonRegion = "us"

var PhotonRegions = map[string]bool{
	"us": true, "usw": true, "eu": true, "asia": true, "jp": true, "au": true,
	"ca": true, "in": true, "tr": true, "mx": true, "br": true, "kr": true,
	"tw": true, "sa": true, "ru": true, "cae": true, "cn": true,
}

var QosToPhotonRegion = map[string]string{
	"us-east1": "us", "us-central1": "us", "us-west1": "usw",
	"northamerica-northeast1": "ca", "europe-west1": "eu", "asia-northeast1": "asia",
}

func NormalizePhotonRegion(value any) string {
	if s, ok := value.(string); ok {
		candidate := strings.ToLower(strings.TrimSpace(s))
		if PhotonRegions[candidate] {
			return candidate
		}
		if mapped, ok := QosToPhotonRegion[candidate]; ok {
			return mapped
		}
	}
	return DefaultPhotonRegion
}
