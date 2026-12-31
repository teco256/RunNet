package main

// Mirrors routes/ai.py: no model runs behind this worker. Game AI is refused
// in-band (HTTP 200 with success:false), Roomie and Maker AI spend checks are
// granted with static budgets, and the one call that would mint model
// credentials is refused. Small per-account audit records are kept under
// data/ai_* so checks can be replayed; none change the wire responses.
//
// Note: python floats 0.0 marshal as "0.0"; Go float64(0) marshals as "0".
// The JSON values are equal, only the literal spelling differs.

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const (
	aiCategoryAccess   = "ai_access"
	aiCategoryBalances = "ai_balances"
	aiCategorySessions = "ai_sessions"
	aiCategoryFacts    = "ai_facts"

	aiGameAIErrorID       = "AI.RoomDoesNotSupportGameAI"
	aiGameAIError         = "Game AI is not available in this room."
	aiRoomieNoCreditID    = "AI.InsufficientRoomieAICreditNoSub"
	aiRoomieNoCreditError = "AI conversation is disabled. Roomie companion mode is available."
	aiSessionErrorMsg     = "Realtime AI sessions are not available."

	aiCompanionBuild = 20260323
	aiInt32Max       = 2147483647
	aiDatetimeMin    = "0001-01-01T00:00:00"
)

var aiVersionHeaders = []string{"x-recroom-version", "x-client-version", "x-game-version"}

var aiDigitsRe = regexp.MustCompile(`\d+`)

func ai_nowISO() string {
	return IsoNoMicro(NowUTC())
}

// ai_asIntOpt mirrors python `_as_int`: int(str(value).strip()) or None.
// Returns an int, or nil for None. (Unlike AsInt: bool/float-strings fail,
// exactly like int(str(True)) / int(str(3.0)).)
func ai_asIntOpt(value any) any {
	if value == nil {
		return nil
	}
	s := strings.TrimSpace(PyStr(value))
	n, ok := parsePythonInt(s)
	if !ok {
		return nil
	}
	return n
}

// ai_asBoolOpt mirrors python `_as_bool`: bool or None.
func ai_asBoolOpt(value any) any {
	switch t := value.(type) {
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	case json.Number:
		f, err := t.Float64()
		if err == nil {
			return f != 0
		}
		return nil
	case string:
		lowered := Casefold(strings.TrimSpace(t))
		switch lowered {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
		return nil
	default:
		return nil
	}
}

// ai_versionParts mirrors `_version_parts`: leading (at most two) numeric
// components of a .NET-style build string. Empty means no parts.
func ai_versionParts(value any) []int {
	if value == nil {
		return nil
	}
	if _, isBool := value.(bool); isBool {
		return nil
	}
	matches := aiDigitsRe.FindAllString(PyStr(value), -1)
	if len(matches) == 0 {
		return nil
	}
	if len(matches) > 2 {
		matches = matches[:2]
	}
	out := make([]int, len(matches))
	for i, m := range matches {
		n, _ := strconv.Atoi(m)
		out[i] = n
	}
	return out
}

func ai_claimVersion(claims Obj) []int {
	if claims == nil {
		claims = Obj{}
	}
	recRoom := claims["rn"]
	var candidates []any
	if obj, ok := recRoom.(Obj); ok {
		candidates = []any{
			obj["ver"],
			obj["version"],
			claims["rn.ver"],
			claims["ver"],
		}
	} else {
		candidates = []any{claims["rn.ver"], claims["ver"], recRoom}
	}
	for _, cand := range candidates {
		if parts := ai_versionParts(cand); len(parts) > 0 {
			return parts
		}
	}
	return nil
}

func ai_requestVersion(c *Ctx) []int {
	for _, name := range aiVersionHeaders {
		if parts := ai_versionParts(c.R.Header.Get(name)); len(parts) > 0 {
			return parts
		}
	}
	return nil
}

func ai_claimBuild(claims Obj) string {
	if len(claims) == 0 {
		return ""
	}
	build, ok := apiGameBuild(apiClaimVersion(claims))
	if !ok {
		return ""
	}
	return build
}

func ai_requestBuild(c *Ctx) string {
	for _, name := range aiVersionHeaders {
		value := strings.TrimSpace(c.R.Header.Get(name))
		if value == "" {
			continue
		}
		if build, ok := apiGameBuild(value); ok {
			return build
		}
	}
	return ""
}

func ai_isCompanionBuild(claims Obj, c *Ctx) bool {
	build := ai_claimBuild(claims)
	if build == "" {
		build = ai_requestBuild(c)
	}
	return build == "20260323"
}

func ai_touchAccess(accountID int, fields Obj) Obj {
	record := ReadRecord(aiCategoryAccess, accountID)
	if record == nil {
		record = Obj{}
	}
	record["AccountId"] = accountID
	for k, v := range fields {
		record[k] = v
	}
	record["UpdatedAt"] = ai_nowISO()
	WriteRecord(aiCategoryAccess, accountID, record)
	return record
}

func ai_balances() Obj {
	return Obj{
		"UsageDollars":               float64(0),
		"UsersMaxUsageDollars":       float64(0),
		"RRPlusUsageDollars":         float64(0),
		"UsersMaxRRPlusUsageDollars": float64(0),
		"TimeBalanceStatus":          "Empty",
		"TimeExpiresAt":              aiDatetimeMin,
		"UsageBalanceStatus":         "Good",
		"UsagePercent":               float64(0),
		"RRPlusUsageBalanceStatus":   "Good",
		"RRPlusUsagePercent":         float64(0),
	}
}

func ai_facts() Obj {
	return Obj{"UserContext": "", "UserFacts": []any{}}
}

// ai_readAIType mirrors `_ai_type`: JSON first, then form fields.
func ai_readAIType(c *Ctx) string {
	if v, err := c.JSONBody(); err == nil {
		if body, ok := v.(Obj); ok {
			for _, name := range []string{"AIType", "aiType", "type"} {
				if value, exists := body[name]; exists && value != nil {
					if s, ok := value.(string); ok {
						return s
					}
					return PyStr(value)
				}
			}
		}
	}
	raw := c.Body()
	if len(raw) > 0 {
		decoded := strings.ToValidUTF8(string(raw), "\uFFFD")
		fields := ParseQS(decoded)
		for _, name := range []string{"AIType", "aiType", "type"} {
			if values, ok := fields[name]; ok && len(values) > 0 {
				return values[0]
			}
		}
	}
	return ""
}

func ai_logRefusedSession(accountID int, aiType string, claims Obj, c *Ctx) {
	record := ReadRecord(aiCategorySessions, accountID)
	var attempts []any
	if record != nil {
		if arr, ok := record["Attempts"].([]any); ok {
			attempts = arr
		}
	}
	if attempts == nil {
		attempts = []any{}
	}
	attempts = append(attempts, Obj{
		"AttemptId":      len(attempts) + 1,
		"AIType":         aiType,
		"CompanionBuild": ai_isCompanionBuild(claims, c),
		"Success":        false,
		"error_id":       "",
		"CreatedAt":      ai_nowISO(),
	})
	WriteRecord(aiCategorySessions, accountID, Obj{
		"AccountId":      accountID,
		"SessionCreated": false,
		"LastAIType":     aiType,
		"Attempts":       attempts,
	})
}

func ai_roomieValue(companion bool) Obj {
	if companion {
		return Obj{
			"MaxEnergyFromSubscriptions": 0,
			"EnergyLeft":                 0,
			"OutputAudioEnabled":         false,
		}
	}
	return Obj{
		"MaxEnergyFromSubscriptions":       aiInt32Max,
		"EnergyLeft":                       aiInt32Max,
		"NextSubscriptionEnergyRechargeAt": nil,
		"OutputAudioEnabled":               true,
	}
}

func ai_aiRefusal(message string) Obj {
	return Obj{"Value": nil, "Success": false, "Error": message, "error_id": nil}
}

func registerAI(r *Router) {
	r.Get("/", aiGetIndex)
	r.Get("/gameai/user/access", aiGetGameaiUserAccess)
	r.Get("/gameai/room/{roomId}/spendsummary", aiGetGameaiRoomSpendsummary)
	r.Get("/roomieai/user/access", aiGetRoomieaiUserAccess)
	r.Put("/roomieai/session/spend", aiPutRoomieaiSessionSpend)
	r.Get("/roomieai/key", aiGetRoomieaiKey)
	r.Put("/roomieai/key", aiPutRoomieaiKey)
	r.Post("/roomieai/chat", aiPostRoomieaiChat)
	r.Post("/roomieai/describeimagefile", aiPostRoomieaiDescribeimagefile)
	r.Post("/roomieai/user/processconversation", aiPostRoomieaiUserProcessconversation)
	r.Post("/realtime-session/logs", aiPostRealtimeSessionLogs)
	r.Get("/roomieai/user/facts", aiGetRoomieaiUserFacts)
	r.Get("/makerai/user/access", aiGetMakeraiUserAccess)
	r.Get("/makerai/user/balances", aiGetMakeraiUserBalances)
	r.Post("/realtime-session/create", aiPostRealtimeSessionCreate)
}

func aiGetIndex(c *Ctx) {
	c.OK(Obj{"service": "ai", "status": "ok"})
}

func ai_gameAIStatusGranted() Obj {
	return Obj{"Success": true, "Error": nil, "error_id": nil}
}

func aiGetGameaiUserAccess(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	roomID := c.Query("roomId")
	granted := ai_isCompanionBuild(claims, c)
	if granted {
		ai_touchAccess(accountID, Obj{
			"GameAiAccess":     true,
			"LastGameAiRoomId": ai_asIntOpt(roomID),
			"GameAiErrorId":    nil,
		})
		c.OK(ai_gameAIStatusGranted())
		return
	}
	ai_touchAccess(accountID, Obj{
		"GameAiAccess":     false,
		"LastGameAiRoomId": ai_asIntOpt(roomID),
		"GameAiErrorId":    aiGameAIErrorID,
	})
	c.OK(Obj{"success": false, "error_id": aiGameAIErrorID, "error": aiGameAIError})
}

func aiGetGameaiRoomSpendsummary(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	granted := ai_isCompanionBuild(claims, c)
	if granted {
		ai_touchAccess(accountID, Obj{
			"GameAiSpendSummary":    true,
			"LastGameAiSpendRoomId": ai_asIntOpt(c.Param("roomId")),
			"GameAiErrorId":         nil,
		})
		c.OK(Obj{
			"Success":  true,
			"Error":    nil,
			"error_id": nil,
			"Value": Obj{
				"GameAIStatus":       ai_gameAIStatusGranted(),
				"PromoBalanceStatus": 2,
				"AmountSpent":        0,
				"AmountSpentSince":   nil,
				"AvailableBalance":   1000,
			},
		})
		return
	}
	ai_touchAccess(accountID, Obj{
		"GameAiSpendSummary":    false,
		"LastGameAiSpendRoomId": ai_asIntOpt(c.Param("roomId")),
		"GameAiErrorId":         aiGameAIErrorID,
	})
	c.OK(Obj{
		"success":  false,
		"error_id": aiGameAIErrorID,
		"error":    aiGameAIError,
		"value":    nil,
	})
}

func aiGetRoomieaiUserAccess(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	companion := ai_isCompanionBuild(claims, c)
	var body Obj
	if companion {
		body = Obj{
			"success":  false,
			"error_id": aiRoomieNoCreditID,
			"error":    aiRoomieNoCreditError,
			"value":    ai_roomieValue(true),
		}
	} else {
		body = Obj{
			"success":  true,
			"error_id": nil,
			"error":    nil,
			"value":    ai_roomieValue(false),
		}
	}
	ai_touchAccess(accountID, Obj{
		"RoomieAiAccess":       body["success"],
		"RoomieCompanionBuild": companion,
	})
	c.OK(body)
}

func aiPutRoomieaiSessionSpend(c *Ctx) {
	_, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	// python awaits request.body() here; the router has already read it.
	companion := ai_isCompanionBuild(claims, c)
	c.OK(Obj{
		"success":  true,
		"error_id": nil,
		"error":    nil,
		"value":    ai_roomieValue(companion),
	})
}

func aiGetRoomieaiKey(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	// No key storage: the key is never available, saved or readable.
	c.OK(Obj{"available": false, "configured": false, "updatedAt": nil})
}

func aiPutRoomieaiKey(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.JSON(503, Obj{"error": "Keyed Roomie is switched off on this server"})
}

func aiPostRoomieaiChat(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(ai_aiRefusal("Roomie chat is not available on this server"))
}

func aiPostRoomieaiDescribeimagefile(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(ai_aiRefusal("Roomie cannot look at images on this server"))
}

func aiPostRoomieaiUserProcessconversation(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	// RecFlare's temporary placeholder: one canned fact and profile.
	c.OK(Obj{
		"UserFacts": []any{Obj{
			"Id":        UUID4(),
			"Predicate": "likes",
			"Object":    "recflare",
			"Emotion":   "excited",
			"CreatedAt": "2026-12-01T00:00:00Z",
		}},
		"UserContext": "Plays most days; prefers co-op.",
	})
}

func aiPostRealtimeSessionLogs(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(Obj{"success": true, "error_id": nil, "error": nil})
}

func aiGetRoomieaiUserFacts(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := ai_facts()
	ai_touchAccess(accountID, Obj{"RoomieFactsRead": true})
	record := Obj{"AccountId": accountID}
	for k, v := range body {
		record[k] = v
	}
	record["UpdatedAt"] = ai_nowISO()
	WriteRecord(aiCategoryFacts, accountID, record)
	c.OK(body)
}

func aiGetMakeraiUserAccess(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	instanceCheck := ai_asBoolOpt(c.Query("roomInstanceSpecificCheck"))
	ai_touchAccess(accountID, Obj{
		"MakerAiAccess":        true,
		"MakerAiInstanceCheck": instanceCheck,
	})
	c.OK(Obj{"Success": true, "Error": nil, "error_id": nil})
}

func aiGetMakeraiUserBalances(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := ai_balances()
	record := Obj{"AccountId": accountID}
	for k, v := range body {
		record[k] = v
	}
	record["UpdatedAt"] = ai_nowISO()
	WriteRecord(aiCategoryBalances, accountID, record)
	c.OK(body)
}

func aiPostRealtimeSessionCreate(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	aiType := ai_readAIType(c)
	ai_logRefusedSession(accountID, aiType, claims, c)
	Notify("ai.realtime_session_refused", []int{accountID}, Obj{
		"AIType":   aiType,
		"Success":  false,
		"error_id": "",
	})
	c.OK(Obj{
		"success":  false,
		"error":    aiSessionErrorMsg,
		"error_id": "",
		"value":    nil,
	})
}
