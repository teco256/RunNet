package main

import "sync"

// Mirrors progression.py: one JSON record per account under
// api_progression. XP is progress into the current level; levelling up
// spends the tier's cost out of it.

const progCategory = "api_progression"

// XP to leave each level, indexed BY LEVEL (index 0 is the client's
// unreachable level-0 entry). Tiers step 10 -> 20 -> 45 -> 115 -> 360
// -> 1080 every ten levels.
var LevelRequiredXP = []int{
	0,
	10, 10, 10,
	20, 20, 20, 20, 20, 20, 20,
	45, 45, 45, 45, 45, 45, 45, 45, 45, 45,
	115, 115, 115, 115, 115, 115, 115, 115, 115, 115,
	360, 360, 360, 360, 360, 360, 360, 360, 360, 360,
	1080, 1080, 1080, 1080, 1080, 1080, 1080, 1080, 1080, 1080,
}

// MaxLevel is len(LevelRequiredXP)-1 (a const cannot be len() of a var
// slice, so the value is spelled out).
const MaxLevel = 50

var progLock sync.Mutex

// ApplyLevelUps mirrors apply_level_ups: spend XP on levels; the
// remainder is progress into the next one.
func ApplyLevelUps(level, xp int) (int, int) {
	current := max(1, level)
	remaining := max(0, xp)
	for current < MaxLevel {
		cost := 0
		if current < len(LevelRequiredXP) {
			cost = LevelRequiredXP[current]
		}
		if cost <= 0 || remaining < cost {
			break
		}
		remaining -= cost
		current++
	}
	return current, remaining
}

// DefaultProgression mirrors default_progression.
func DefaultProgression(accountID int) Obj {
	return Obj{"PlayerId": accountID, "Level": 1, "XP": 0}
}

// progLoad mirrors _load: stored record (or {}) with PlayerId forced,
// Level>=1, XP>=0, and the daily XpDay rollover reset.
func progLoad(accountID int) Obj {
	record := ReadRecord(progCategory, accountID)
	if record == nil {
		record = Obj{}
	}
	record["PlayerId"] = accountID
	record["Level"] = max(1, AsInt(record["Level"], 1))
	record["XP"] = max(0, AsInt(record["XP"], 0))
	today := Strftime(NowUTC(), "%Y-%m-%d")
	if day, ok := record["XpDay"].(string); !ok || day != today {
		record["XpDay"] = today
		record["XpEarnedToday"] = 0
	}
	record["XpEarnedToday"] = max(0, AsInt(record["XpEarnedToday"], 0))
	return record
}

// GetProgression mirrors get_progression.
func GetProgression(accountID int) Obj {
	record := progLoad(accountID)
	return Obj{"PlayerId": record["PlayerId"], "Level": record["Level"], "XP": record["XP"]}
}

// GetProgressions mirrors get_progressions: one entry per asked id, in
// order, defaulting when nothing was earned.
func GetProgressions(ids []int) []Obj {
	out := make([]Obj, 0, len(ids))
	for _, id := range ids {
		out = append(out, GetProgression(id))
	}
	return out
}

// XpEarnedToday mirrors xp_earned_today.
func XpEarnedToday(accountID int) int {
	return AsInt(progLoad(accountID)["XpEarnedToday"], 0)
}

// AddXP mirrors add_xp: add XP, spend it on levels, persist, and
// announce any level reached. Returns (progression, levelsGained).
// Non-positive amounts do nothing and write nothing. The
// read-modify-write is serialized with progLock (python _LOCK); the
// notification fires after the lock is released, as in python.
func AddXP(accountID, amount int) (Obj, int) {
	if amount <= 0 {
		return GetProgression(accountID), 0
	}
	var progression Obj
	gained := 0
	func() {
		progLock.Lock()
		defer progLock.Unlock()
		record := progLoad(accountID)
		before := AsInt(record["Level"], 1)
		record["XP"] = AsInt(record["XP"], 0) + amount
		record["XpEarnedToday"] = AsInt(record["XpEarnedToday"], 0) + amount
		newLevel, newXP := ApplyLevelUps(before, AsInt(record["XP"], 0))
		record["Level"] = newLevel
		record["XP"] = newXP
		record["UpdatedAt"] = IsoNoMicro(NowUTC())
		WriteRecord(progCategory, accountID, record)
		gained = newLevel - before
		progression = Obj{"PlayerId": accountID, "Level": record["Level"], "XP": record["XP"]}
	}()
	if gained > 0 {
		Notify("PlayerProgressionLevelUpdate", []int{accountID}, progression)
	}
	return progression, gained
}
