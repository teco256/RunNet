package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	lbScoresCategory        = "leaderboard_scores"
	lbRelationshipsCategory = "api_relationships"
	lbFriendRelationship    = 3
	lbUnrankedRank          = 99999
	lbDefaultWindow         = 10
	lbMaxWindow             = 10
)

// lbJSONBody mirrors _json_body: unreadable/non-object bodies -> {}.
func lbJSONBody(c *Ctx) Obj {
	v, err := c.JSONBody()
	if err != nil {
		return Obj{}
	}
	if obj, ok := v.(Obj); ok {
		return obj
	}
	return Obj{}
}

// lbInt mirrors _int: None/bool -> def, int(str) else int(float) else def.
func lbInt(value any, def int) int {
	if value == nil {
		return def
	}
	if _, isBool := value.(bool); isBool {
		return def
	}
	switch t := value.(type) {
	case string:
		s := strings.TrimSpace(t)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f)
		}
		return def
	case json.Number:
		s := strings.TrimSpace(t.String())
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
		}
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f)
		}
		return def
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return def
		}
		return int(t)
	default:
		return def
	}
}

func lbOptionalInt(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	if _, isBool := value.(bool); isBool {
		return 0, false
	}
	switch t := value.(type) {
	case string:
		s := strings.TrimSpace(t)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n), true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f), true
		}
		return 0, false
	case json.Number:
		s := strings.TrimSpace(t.String())
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n), true
		}
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f), true
		}
		return 0, false
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return int(t), true
	default:
		return 0, false
	}
}

func lbNumber(value any) (float64, bool) {
	if value == nil {
		return 0, false
	}
	if _, isBool := value.(bool); isBool {
		return 0, false
	}
	switch t := value.(type) {
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case float64:
		return t, true
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func lbBoardKey(body Obj) (string, bool) {
	if _, has := body["PrimaryKey"]; has {
		return lbBoardKey2026(body)
	}
	if _, has := body["SecondaryKey"]; has {
		return lbBoardKey2026(body)
	}
	room, roomOK := lbOptionalInt(body["RoomId"])
	channel, channelOK := lbOptionalInt(body["StatChannel"])
	if !roomOK || !channelOK {
		return "", false
	}
	return fmt.Sprintf("%d__%d", room, channel), true
}

func lbBoardKey2026(body Obj) (string, bool) {
	primary, primaryOK := lbOptionalInt(body["PrimaryKey"])
	secondary, secondaryOK := lbOptionalInt(body["SecondaryKey"])
	leaderboardType, typeOK := lbOptionalInt(body["LeaderboardType"])
	if !primaryOK || !secondaryOK || (typeOK && leaderboardType != 0) {
		return "", false
	}
	return fmt.Sprintf("%d__%d", primary, secondary), true
}

func lbBoardRecords(board string, hasBoard bool) []Obj {
	if !hasBoard {
		return []Obj{}
	}
	out := []Obj{}
	for _, record := range IterRecords(lbScoresCategory) {
		if boardKey, ok := record["BoardKey"].(string); ok && boardKey == board {
			out = append(out, CloneObj(record))
		}
	}
	return out
}

func lbVisibleAccounts(records []Obj, playerID int, filterType any) map[int]bool {
	ids := map[int]bool{}
	for _, record := range records {
		ids[lbInt(record["AccountId"], 0)] = true
	}
	if lbInt(filterType, 0) != 1 {
		return ids
	}
	allowed := map[int]bool{playerID: true}
	if store := ReadRecord(lbRelationshipsCategory, playerID); store != nil {
		for key, row := range store {
			if rowObj, ok := row.(Obj); ok && lbInt(rowObj["RelationshipType"], 0) == lbFriendRelationship {
				allowed[lbInt(key, 0)] = true
			}
		}
	}
	visible := map[int]bool{}
	for id := range ids {
		if allowed[id] {
			visible[id] = true
		}
	}
	return visible
}

func lbRankedRows(body Obj) []Obj {
	board, hasBoard := lbBoardKey(body)
	records := lbBoardRecords(board, hasBoard)
	allowed := lbVisibleAccounts(records, lbInt(body["PlayerId"], 0), body["FilterType"])
	visible := []Obj{}
	for _, record := range records {
		if allowed[lbInt(record["AccountId"], 0)] {
			visible = append(visible, record)
		}
	}
	// Stable sorts: lower player id wins ties in either sort direction.
	sort.SliceStable(visible, func(i, j int) bool {
		return lbInt(visible[i]["AccountId"], 0) < lbInt(visible[j]["AccountId"], 0)
	})
	ascending := Truthy(body["SortAscending"])
	sort.SliceStable(visible, func(i, j int) bool {
		si := lbInt(visible[i]["Score"], 0)
		sj := lbInt(visible[j]["Score"], 0)
		if ascending {
			return si < sj
		}
		return si > sj
	})
	rows := make([]Obj, len(visible))
	for rank, record := range visible {
		rows[rank] = Obj{
			"PlayerId": lbInt(record["AccountId"], 0),
			"Score":    lbInt(record["Score"], 0),
			"Rank":     rank,
		}
	}
	return rows
}

func lbGetIndex(c *Ctx) {
	c.Text(200, "ok")
}

func lbPostGetNearbyScores(c *Ctx) {
	body := lbJSONBody(c)
	rows := lbRankedRows(body)
	playerID := lbInt(body["PlayerId"], 0)
	window := lbInt(body["WindowSize"], lbDefaultWindow)
	if window < 0 {
		window = 0
	}
	if window > lbMaxWindow {
		window = lbMaxWindow
	}

	centre := -1
	for i, row := range rows {
		if pid, ok := row["PlayerId"].(int); ok && pid == playerID {
			centre = i
			break
		}
	}
	var out []Obj
	if centre < 0 {
		n := 2*window + 1
		if n < 1 {
			n = 1
		}
		if n > len(rows) {
			n = len(rows)
		}
		out = rows[:n]
	} else {
		start := centre - window
		if start < 0 {
			start = 0
		}
		end := centre + window + 1
		if end > len(rows) {
			end = len(rows)
		}
		out = rows[start:end]
	}
	if out == nil {
		out = []Obj{}
	}
	c.OK(Obj{"Rows": out})
}

func lbPostGetRanks(c *Ctx) {
	body := lbJSONBody(c)
	rows := lbRankedRows(body)
	start := lbInt(body["RankStart"], 0)
	if start < 0 {
		start = 0
	}
	end := lbInt(body["RankEnd"], -1)
	if end < start {
		c.OK(Obj{"Rows": []Obj{}})
		return
	}
	out := []Obj{}
	if start < len(rows) {
		endInc := end + 1
		if endInc > len(rows) {
			endInc = len(rows)
		}
		out = rows[start:endInc]
	}
	c.OK(Obj{"Rows": out})
}

func lbPostGetPlayerRank(c *Ctx) {
	body := lbJSONBody(c)
	playerID := lbInt(body["PlayerId"], 0)
	for _, row := range lbRankedRows(body) {
		if pid, ok := row["PlayerId"].(int); ok && pid == playerID {
			c.OK(Obj{"PlayerId": playerID, "Score": row["Score"], "Rank": row["Rank"]})
			return
		}
	}
	c.OK(Obj{"PlayerId": playerID, "Score": 0, "Rank": lbUnrankedRank})
}

func lbPostCheckAndSetStat(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := lbJSONBody(c)
	room, roomOK := lbOptionalInt(body["RoomId"])
	channel, channelOK := lbOptionalInt(body["StatChannel"])
	value, valueOK := lbNumber(body["StatValue"])
	if !roomOK || !channelOK || !valueOK {
		c.OK(0)
		return
	}

	board := fmt.Sprintf("%d__%d", room, channel)
	recordID := fmt.Sprintf("%s__%d", board, authID)
	existing := ReadRecord(lbScoresCategory, recordID)
	if current, has := body["CurrentStatValue"]; has && current != nil {
		expected, expectedOK := lbNumber(current)
		stored, storedOK := 0, false
		if existing != nil {
			stored, storedOK = lbOptionalInt(existing["Score"])
		}
		if !expectedOK || !storedOK || int(expected) != stored {
			c.OK(0)
			return
		}
	}

	WriteRecord(lbScoresCategory, recordID, Obj{
		"BoardKey":    board,
		"RoomId":      room,
		"StatChannel": channel,
		"AccountId":   authID,
		"Score":       int(value),
	})
	c.OK(0)
}

func registerLeaderboard(r *Router) {
	r.Get("/", lbGetIndex)
	r.Post("/leaderboard/GetNearbyScores", lbPostGetNearbyScores)
	r.Post("/leaderboard/GetRanks", lbPostGetRanks)
	r.Post("/leaderboard/GetPlayerRank", lbPostGetPlayerRank)
	r.Post("/leaderboard/CheckAndSetStat", lbPostCheckAndSetStat)
}
