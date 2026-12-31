package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	chatThreadsCat  = "chat_threads"
	chatMembersCat  = "chat_members"
	chatMessagesCat = "chat_messages"
	chatSettingsCat = "chat_settings"

	chatTypePlayer            = 0
	chatTypeParty             = 2
	chatSystemSenderID        = -5
	chatSuccess               = 0
	chatInvalidArgs           = 1
	chatThreadNotFound        = 2
	chatMembershipNotFound    = 3
	chatPlayerAlreadyOnThread = 4

	chatDefaultThreadCount  = 16
	chatDefaultMessageCount = 50
	chatMaxCount            = 100
	chatMinThreadMembers    = 2
	chatMaxThreadMembers    = 50
	chatInviteLifetimeMins  = 60
	chatFarFuture           = "9999-12-31T23:59:59Z"
)

var chatDataFieldRe = regexp.MustCompile(`("Data"\s*:\s*")((?:\\.|[^"\\])*)(")`)

// ---------- small parsing helpers (mirror python _parse_int/_as_int/... ) ----------

// chatPyStr mirrors python str() for the scalar values _fields/_parse_int see.
// json.Number is normalised like a python int/float (1e2 -> "100.0").
func chatPyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return AsStr(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return strconv.FormatInt(n, 10)
		}
		if f, err := t.Float64(); err == nil {
			return AsStr(f)
		}
		return t.String()
	case Obj, []any:
		return string(MarshalJSON(t))
	default:
		return AsStr(v)
	}
}

// chatParseInt mirrors python int(str(value).strip()): "3.5"/"True"/None fail,
// unlike AsInt. Underscores between digits are accepted like python int().
func chatParseInt(v any) (int, bool) {
	s := strings.TrimSpace(chatPyStr(v))
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, "_") {
		core := s
		if strings.HasPrefix(core, "+") || strings.HasPrefix(core, "-") {
			core = core[1:]
		}
		if core == "" || strings.HasPrefix(core, "_") || strings.HasSuffix(core, "_") || strings.Contains(core, "__") {
			return 0, false
		}
		s = strings.ReplaceAll(s, "_", "")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

func chatAsInt(v any) int {
	if n, ok := chatParseInt(v); ok {
		return n
	}
	return 0
}

func chatParseBool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	if v == nil {
		return def
	}
	switch Casefold(strings.TrimSpace(chatPyStr(v))) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return def
}

func chatNowIso() string { return IsoNoMicro(NowUTC()) }

func chatQueryUnescape(s string) string {
	if u, err := url.QueryUnescape(s); err == nil {
		return u
	}
	return s
}

// chatFields mirrors python _fields: JSON object when content-type says so,
// form fields when content-type contains "form", else the raw body parsed
// with parse_qs(..., keep_blank_values=True) (blanks kept here).
func chatFields(c *Ctx) map[string][]string {
	result := map[string][]string{}
	ct := strings.ToLower(c.R.Header.Get("Content-Type"))

	if strings.Contains(ct, "application/json") {
		if v, err := c.JSONBody(); err == nil {
			if obj, ok := v.(Obj); ok {
				for key, value := range obj {
					if arr, isArr := value.([]any); isArr {
						strs := make([]string, len(arr))
						for i, item := range arr {
							strs[i] = chatPyStr(item)
						}
						result[key] = strs
					} else if value != nil {
						result[key] = []string{chatPyStr(value)}
					}
				}
				return result
			}
		}
		// Non-object / unparsable JSON falls through like python.
	}

	if strings.Contains(ct, "form") {
		if strings.Contains(ct, "multipart/form-data") {
			for _, u := range c.AllUploads() {
				result[u.Name] = append(result[u.Name], string(u.Data))
			}
			return result
		}
		for key, vals := range c.PostForm() {
			result[key] = append(result[key], vals...)
		}
		return result
	}

	for key, vals := range ParseQS(string(c.Body())) {
		result[key] = append(result[key], vals...)
	}
	return result
}

func chatOne(fields map[string][]string, key string) string {
	if vals := fields[key]; len(vals) > 0 {
		return vals[0]
	}
	return ""
}

func chatHas(fields map[string][]string, key string) bool {
	return len(fields[key]) > 0
}

func chatIDs(fields map[string][]string, key string) []int {
	result := []int{}
	seen := map[int]bool{}
	for _, raw := range fields[key] {
		for _, piece := range strings.Split(raw, ",") {
			if value, ok := chatParseInt(piece); ok && !seen[value] {
				seen[value] = true
				result = append(result, value)
			}
		}
	}
	return result
}

// chatCountFromRequest scans the raw query in order for the first
// case-insensitive "messagecount" (python request.query_params.items()).
func chatCountFromRequest(c *Ctx, def int) int {
	var raw any
	for _, part := range strings.Split(c.RawQuery(), "&") {
		namePart, valPart := part, ""
		if idx := strings.Index(part, "="); idx >= 0 {
			namePart, valPart = part[:idx], part[idx+1:]
		}
		if Casefold(chatQueryUnescape(namePart)) == "messagecount" {
			raw = chatQueryUnescape(valPart)
			break
		}
	}
	parsed, ok := chatParseInt(raw)
	if !ok || parsed <= 0 {
		return def
	}
	if parsed > chatMaxCount {
		return chatMaxCount
	}
	return parsed
}

func chatCountFromFields(fields map[string][]string, def int) int {
	var raw any
	for name, value := range fields {
		if Casefold(name) == "messagecount" && len(value) > 0 {
			raw = value[0]
			break
		}
	}
	parsed, ok := chatParseInt(raw)
	if !ok || parsed <= 0 {
		return def
	}
	if parsed > chatMaxCount {
		return chatMaxCount
	}
	return parsed
}

func chatPrivacyValue(value any) int {
	if s, ok := value.(string); ok {
		token := strings.ReplaceAll(Casefold(strings.TrimSpace(s)), " ", "")
		switch token {
		case "friends", "friend":
			return 0
		case "favorites", "favorite":
			return 1
		case "noone", "none":
			return 2
		}
	}
	if parsed, ok := chatParseInt(value); ok && parsed >= 0 && parsed <= 2 {
		return parsed
	}
	return 0
}

// chatParseOrderedDict parses a whole JSON object keeping top-level key
// order (python dicts preserve it; a Go map re-dump would not).
func chatParseOrderedDict(text string) ([]string, Obj, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, false
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil, false
	}
	keys := []string{}
	vals := Obj{}
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		key, ok := kt.(string)
		if !ok {
			return nil, nil, false
		}
		v, ok := chatDecodeOrderedValue(dec)
		if !ok {
			return nil, nil, false
		}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
		vals[key] = v
	}
	tok, err = dec.Token()
	if err != nil {
		return nil, nil, false
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return nil, nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, false
	}
	return keys, vals, true
}

func chatDecodeOrderedValue(dec *json.Decoder) (any, bool) {
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if delim, ok := tok.(json.Delim); ok {
		switch delim {
		case '{':
			obj := Obj{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, false
				}
				key, ok := kt.(string)
				if !ok {
					return nil, false
				}
				v, ok := chatDecodeOrderedValue(dec)
				if !ok {
					return nil, false
				}
				obj[key] = v
			}
			end, err := dec.Token()
			if err != nil {
				return nil, false
			}
			if d, ok := end.(json.Delim); !ok || d != '}' {
				return nil, false
			}
			return obj, true
		case '[':
			arr := []any{}
			for dec.More() {
				v, ok := chatDecodeOrderedValue(dec)
				if !ok {
					return nil, false
				}
				arr = append(arr, v)
			}
			end, err := dec.Token()
			if err != nil {
				return nil, false
			}
			if d, ok := end.(json.Delim); !ok || d != ']' {
				return nil, false
			}
			return arr, true
		}
		return nil, false
	}
	return tok, true
}

// chatSanitizeContents mirrors python _sanitize_contents: a JSON-object
// envelope has only its top-level "Data" string masked (re-dumped compact,
// key order kept); anything else goes through the "Data" regex substitution.
func chatSanitizeContents(raw string) string {
	text := raw
	if keys, vals, ok := chatParseOrderedDict(text); ok {
		dataStr, isStr := vals["Data"].(string)
		if !isStr {
			return text
		}
		sanitized := ProfanitySanitize(dataStr, "*", false)
		var b strings.Builder
		b.WriteString("{")
		for i, k := range keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(string(MarshalJSON(k)))
			b.WriteString(":")
			var v any = vals[k]
			if k == "Data" {
				v = sanitized
			}
			b.Write(MarshalJSON(v))
		}
		b.WriteString("}")
		return b.String()
	}
	return chatDataFieldRe.ReplaceAllStringFunc(text, func(match string) string {
		m := chatDataFieldRe.FindStringSubmatch(match)
		if len(m) < 4 {
			return match
		}
		encoded := m[2]
		original := encoded
		if decoded, err := DecodeJSONBytes([]byte(`"` + encoded + `"`)); err == nil {
			if s, ok := decoded.(string); ok {
				original = s
			}
		}
		masked := MarshalJSON(ProfanitySanitize(original, "*", false))
		inner := ""
		if len(masked) >= 2 {
			inner = string(masked[1 : len(masked)-1])
		}
		return m[1] + inner + m[3]
	})
}

func chatEnvelope(text string) string {
	return `{"Type":0,"Version":1,"Data":` + string(MarshalJSON(text)) + `}`
}

func chatStrOrEmpty(v any) string {
	if !Truthy(v) {
		return ""
	}
	return chatPyStr(v)
}

func chatTruncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return s
}

func chatSortedUniqueInts(ids []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

func chatIntsToAny(ids []int) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, id)
	}
	return out
}

func chatIntContains(ids []int, target int) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

// ---------- storage helpers ----------

func chatThreadRecord(id any) Obj {
	parsed, ok := chatParseInt(id)
	if !ok {
		return nil
	}
	return ReadRecord(chatThreadsCat, parsed)
}

func chatPlayerIDs(thread Obj) []int {
	set := map[int]bool{}
	for _, value := range AsArr(thread["PlayerIds"]) {
		if parsed, ok := chatParseInt(value); ok {
			set[parsed] = true
		}
	}
	out := make([]int, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func chatMember(threadID, playerID int) Obj {
	return ReadRecord(chatMembersCat, fmt.Sprintf("%d__%d", threadID, playerID))
}

func chatIsMember(thread Obj, playerID int) bool {
	return chatIntContains(chatPlayerIDs(thread), playerID) &&
		chatMember(chatAsInt(thread["ChatThreadId"]), playerID) != nil
}

func chatSaveMember(threadID, playerID int, updates Obj) Obj {
	record := chatMember(threadID, playerID)
	if record == nil {
		record = Obj{
			"ChatThreadId":      threadID,
			"PlayerId":          playerID,
			"LastReadMessageId": 0,
			"SnoozedUntil":      nil,
			"IsFavorited":       false,
		}
	}
	for k, v := range updates {
		record[k] = v
	}
	WriteRecord(chatMembersCat, fmt.Sprintf("%d__%d", threadID, playerID), record)
	return record
}

func chatDiscardMember(threadID, playerID int) {
	DeleteRecord(chatMembersCat, fmt.Sprintf("%d__%d", threadID, playerID))
}

func chatMessageRecords(threadID int) []Obj {
	records := []Obj{}
	for _, record := range IterRecords(chatMessagesCat) {
		if parsed, ok := chatParseInt(record["chatThreadId"]); ok && parsed == threadID {
			records = append(records, record)
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		return chatAsInt(records[i]["chatMessageId"]) > chatAsInt(records[j]["chatMessageId"])
	})
	return records
}

// chatFirstMessages mirrors python messages[:limit] (incl. negative limit).
func chatFirstMessages(records []Obj, limit int) []Obj {
	if limit >= 0 {
		if limit < len(records) {
			return records[:limit]
		}
		return records
	}
	end := len(records) + limit
	if end < 0 {
		end = 0
	}
	return records[:end]
}

func chatNextMessageID() int {
	largest := 0
	for _, record := range IterRecords(chatMessagesCat) {
		if v := chatAsInt(record["chatMessageId"]); v > largest {
			largest = v
		}
	}
	return largest + 1
}

func chatPostMessage(thread Obj, senderID int, contents string) Obj {
	threadID := chatAsInt(thread["ChatThreadId"])
	mid := chatNextMessageID()
	message := Obj{
		"chatMessageId":   mid,
		"chatThreadId":    threadID,
		"senderPlayerId":  senderID,
		"timeSent":        chatNowIso(),
		"contents":        contents,
		"moderationState": 0,
	}
	WriteRecord(chatMessagesCat, fmt.Sprintf("%d__%d", threadID, mid), message)
	Notify("chat-message-received", chatPlayerIDs(thread), Obj{
		"Id":             strconv.Itoa(mid),
		"ChatThreadId":   threadID,
		"ChatMessageId":  strconv.Itoa(mid),
		"SenderPlayerId": senderID,
		"TimeSent":       message["timeSent"],
		"Contents":       contents,
	})
	return message
}

func chatSystemNotice(thread Obj, text string) Obj {
	return chatPostMessage(thread, chatSystemSenderID, chatEnvelope(text))
}

func chatStartedChatContents(playerID int) string {
	return chatEnvelope(fmt.Sprintf("Player <@U%d> started a chat", playerID))
}

func chatCreateThread(memberIDs []int, threadType int, name string, startedBy *int) Obj {
	threadID := NextNumericID1(chatThreadsCat)
	sortedIDs := chatSortedUniqueInts(memberIDs)
	thread := Obj{
		"ChatThreadId":   threadID,
		"ChatThreadType": threadType,
		"ChatThreadName": name,
		"PlayerIds":      chatIntsToAny(sortedIDs),
		"CreatedAt":      chatNowIso(),
		"ClubId":         nil,
	}
	WriteRecord(chatThreadsCat, threadID, thread)
	for _, playerID := range sortedIDs {
		chatSaveMember(threadID, playerID, nil)
	}
	if startedBy != nil {
		chatPostMessage(thread, chatSystemSenderID, chatStartedChatContents(*startedBy))
	}
	return thread
}

func chatFindThread(memberIDs []int, threadType int) Obj {
	wanted := map[int]bool{}
	for _, id := range memberIDs {
		wanted[id] = true
	}
	for _, thread := range IterRecords(chatThreadsCat) {
		if chatAsInt(thread["ChatThreadType"]) != threadType {
			continue
		}
		ids := chatPlayerIDs(thread)
		if len(ids) != len(wanted) {
			continue
		}
		match := true
		for _, id := range ids {
			if !wanted[id] {
				match = false
				break
			}
		}
		if match {
			return thread
		}
	}
	return nil
}

func chatAddMember(thread Obj, playerID int) bool {
	threadID := chatAsInt(thread["ChatThreadId"])
	players := chatPlayerIDs(thread)
	if chatIntContains(players, playerID) {
		return false
	}
	players = append(players, playerID)
	sort.Ints(players)
	thread["PlayerIds"] = chatIntsToAny(players)
	WriteRecord(chatThreadsCat, threadID, thread)
	chatSaveMember(threadID, playerID, nil)
	return true
}

func chatRemoveMember(thread Obj, playerID int) {
	threadID := chatAsInt(thread["ChatThreadId"])
	filtered := []int{}
	for _, item := range chatPlayerIDs(thread) {
		if item != playerID {
			filtered = append(filtered, item)
		}
	}
	thread["PlayerIds"] = chatIntsToAny(filtered)
	WriteRecord(chatThreadsCat, threadID, thread)
	chatDiscardMember(threadID, playerID)
}

func chatSettings(playerID int) Obj {
	if rec := ReadRecord(chatSettingsCat, playerID); rec != nil {
		return rec
	}
	return Obj{}
}

func chatSaveSettings(playerID int, updates Obj) Obj {
	record := chatSettings(playerID)
	for k, v := range updates {
		record[k] = v
	}
	WriteRecord(chatSettingsCat, playerID, record)
	return record
}

func chatPrivacyDTO(playerID int) Obj {
	record := chatSettings(playerID)
	return Obj{
		"playerId":                    playerID,
		"directMessagePrivacySetting": chatPrivacyValue(record["DirectMessagePrivacySetting"]),
		"groupChatPrivacySetting":     chatPrivacyValue(record["GroupChatPrivacySetting"]),
	}
}

func chatPartyAgeOK(thread Obj) bool {
	s := ""
	if v := thread["CreatedAt"]; v != nil {
		s = strings.ReplaceAll(chatPyStr(v), "Z", "+00:00")
	}
	created, ok := ParseISO(s)
	if !ok {
		return false
	}
	return NowUTC().Sub(created) <= time.Duration(chatInviteLifetimeMins)*time.Minute
}

// ---------- DTOs ----------

func chatMessageDTO(message Obj, pascal bool) any {
	if message == nil {
		return nil
	}
	if pascal {
		return Obj{
			"ChatMessageId":   chatAsInt(message["chatMessageId"]),
			"ChatThreadId":    chatAsInt(message["chatThreadId"]),
			"SenderPlayerId":  chatAsInt(message["senderPlayerId"]),
			"TimeSent":        chatStrOrEmpty(message["timeSent"]),
			"Contents":        chatStrOrEmpty(message["contents"]),
			"ModerationState": chatAsInt(message["moderationState"]),
		}
	}
	return Obj{
		"chatMessageId":   chatAsInt(message["chatMessageId"]),
		"chatThreadId":    chatAsInt(message["chatThreadId"]),
		"senderPlayerId":  chatAsInt(message["senderPlayerId"]),
		"timeSent":        chatStrOrEmpty(message["timeSent"]),
		"contents":        chatStrOrEmpty(message["contents"]),
		"moderationState": chatAsInt(message["moderationState"]),
	}
}

func chatBaseThread(thread Obj, playerID int) Obj {
	threadID := chatAsInt(thread["ChatThreadId"])
	var membership Obj
	if chatIsMember(thread, playerID) {
		membership = chatMember(threadID, playerID)
	}
	lastRead := 0
	var snoozed any
	favorited := false
	if membership != nil {
		lastRead = chatAsInt(membership["LastReadMessageId"])
		snoozed = membership["SnoozedUntil"]
		favorited = Truthy(membership["IsFavorited"])
	}
	return Obj{
		"chatThreadId":      threadID,
		"playerIds":         chatPlayerIDs(thread),
		"lastReadMessageId": lastRead,
		"chatThreadName":    chatStrOrEmpty(thread["ChatThreadName"]),
		"chatThreadType":    chatAsInt(thread["ChatThreadType"]),
		"snoozedUntil":      snoozed,
		"isFavorited":       favorited,
	}
}

func chatThreadListItem(thread Obj, playerID int) Obj {
	result := chatBaseThread(thread, playerID)
	messages := chatMessageRecords(chatAsInt(thread["ChatThreadId"]))
	var latest any
	if len(messages) > 0 {
		latest = chatMessageDTO(messages[0], false)
	}
	result["latestMessage"] = latest
	return result
}

func chatThreadWithMessages(thread Obj, playerID int, limit int) Obj {
	result := chatBaseThread(thread, playerID)
	messages := chatFirstMessages(chatMessageRecords(chatAsInt(thread["ChatThreadId"])), limit)
	arr := make([]any, 0, len(messages))
	for _, message := range messages {
		arr = append(arr, chatMessageDTO(message, false))
	}
	result["messages"] = arr
	return result
}

func chatPartyThread(thread Obj, playerID int) Obj {
	threadID := chatAsInt(thread["ChatThreadId"])
	var membership Obj
	if chatIsMember(thread, playerID) {
		membership = chatMember(threadID, playerID)
	}
	messages := chatMessageRecords(threadID)
	msgArr := make([]any, 0, len(messages))
	for _, message := range messages {
		msgArr = append(msgArr, chatMessageDTO(message, true))
	}
	var latest any
	if len(messages) > 0 {
		latest = chatMessageDTO(messages[0], true)
	}
	lastRead := 0
	var snoozed any
	favorited := false
	if membership != nil {
		lastRead = chatAsInt(membership["LastReadMessageId"])
		snoozed = membership["SnoozedUntil"]
		favorited = Truthy(membership["IsFavorited"])
	}
	var nameVal any
	if Truthy(thread["ChatThreadName"]) {
		nameVal = chatPyStr(thread["ChatThreadName"])
	}
	return Obj{
		"ChatThreadId":      threadID,
		"ChatThreadType":    chatAsInt(thread["ChatThreadType"]),
		"LastReadMessageId": lastRead,
		"Messages":          msgArr,
		"LatestMessage":     latest,
		"PlayerIds":         chatPlayerIDs(thread),
		"ChatThreadName":    nameVal,
		"SnoozedUntil":      snoozed,
		"IsFavorited":       favorited,
		"ClubId":            nil,
	}
}

func chatReadUpTo(thread Obj, playerID int, target *int) {
	threadID := chatAsInt(thread["ChatThreadId"])
	messages := chatMessageRecords(threadID)
	latest := 0
	if len(messages) > 0 {
		latest = chatAsInt(messages[0]["chatMessageId"])
	}
	targetVal := latest
	if target != nil && *target < latest {
		targetVal = *target
	}
	membership := chatMember(threadID, playerID)
	if membership == nil {
		return
	}
	if targetVal > chatAsInt(membership["LastReadMessageId"]) {
		chatSaveMember(threadID, playerID, Obj{"LastReadMessageId": targetVal})
	}
}

// ---------- routes (python definition order) ----------

func registerChat(r *Router) {
	r.Get("/", chatGetIndex)
	r.Get("/thread", chatGetThread)
	r.Post("/thread", chatPostThread)
	r.Get("/settings/partyinvite", chatGetSettingsPartyInvite)
	r.Get("/thread/party", chatGetThreadParty)
	r.Post("/thread/party", chatPostThreadParty)
	r.Get("/thread/chatPrivacySetting", chatGetThreadChatPrivacySetting)
	r.Put("/thread/chatPrivacySetting", chatPutThreadChatPrivacySetting)
	r.Get("/thread/checkCanSendDirectMessageWithPrivacySetting", chatGetThreadCheckCanSendDirectMessageWithPrivacySetting)
	r.Post("/thread/withmembers", chatPostThreadWithmembers)
	r.Get("/thread/{id}", chatGetThreadByID)
	r.Post("/thread/{id}", chatPostThreadByID)
	r.Get("/thread/{id}/message", chatGetThreadByIDMessage)
	r.Post("/thread/{id}/message", chatPostThreadByIDMessage)
	r.Post("/thread/{id}/rename", chatPostThreadByIDRename)
	r.Put("/thread/{id}/rename", chatPutThreadByIDRename)
	r.Post("/thread/{id}/leave", chatPostThreadByIDLeave)
	r.Delete("/thread/{id}/leave", chatDeleteThreadByIDLeave)
	r.Post("/thread/{id}/snooze", chatPostThreadByIDSnooze)
	r.Put("/thread/{id}/snooze", chatPutThreadByIDSnooze)
	r.Put("/thread/{id}/favorite", chatPutThreadByIDFavorite)
	r.Post("/thread/{id}/favorite", chatPostThreadByIDFavorite)
	r.Post("/thread/{id}/member/{playerId}", chatPostThreadByIDMemberByPlayerID)
	r.Put("/thread/{id}/read", chatPutThreadByIDRead)
	r.Post("/thread/{id}/read", chatPostThreadByIDRead)
	r.Put("/thread/{id}/message/{messageId}/read", chatPutThreadByIDMessageByMessageIDRead)
	r.Post("/thread/{id}/message/{messageId}/read", chatPostThreadByIDMessageByMessageIDRead)
}

func chatGetIndex(c *Ctx) {
	c.OK(Obj{"service": "chat", "status": "ok"})
}

func chatGetThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	limit := chatCountFromRequest(c, chatDefaultThreadCount)
	type chatThreadSortItem struct {
		latest int
		tid    int
		thread Obj
	}
	items := []chatThreadSortItem{}
	for _, thread := range IterRecords(chatThreadsCat) {
		if !chatIsMember(thread, playerID) {
			continue
		}
		messages := chatMessageRecords(chatAsInt(thread["ChatThreadId"]))
		latest := 0
		if len(messages) > 0 {
			latest = chatAsInt(messages[0]["chatMessageId"])
		}
		items = append(items, chatThreadSortItem{
			latest: latest,
			tid:    chatAsInt(thread["ChatThreadId"]),
			thread: thread,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].latest != items[j].latest {
			return items[i].latest > items[j].latest
		}
		return items[i].tid > items[j].tid
	})
	if limit < len(items) {
		items = items[:limit]
	}
	result := make([]any, 0, len(items))
	for _, item := range items {
		result = append(result, chatThreadListItem(item.thread, playerID))
	}
	c.OK(result)
}

func chatPostThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := chatFields(c)
	members := chatIDs(fields, "ids")
	if !chatIntContains(members, playerID) {
		members = append(members, playerID)
	}
	if len(members) < chatMinThreadMembers || len(members) > chatMaxThreadMembers {
		c.Empty(400)
		return
	}
	thread := chatFindThread(members, chatTypePlayer)
	if thread == nil {
		startedBy := playerID
		thread = chatCreateThread(members, chatTypePlayer, "", &startedBy)
	}
	contents := chatOne(fields, "messageContents")
	result := chatInvalidArgs
	if strings.TrimSpace(contents) != "" {
		message := chatPostMessage(thread, playerID, chatSanitizeContents(contents))
		mid := chatAsInt(message["chatMessageId"])
		chatReadUpTo(thread, playerID, &mid)
		result = chatSuccess
	}
	c.OK(Obj{
		"chatThread": chatThreadListItem(thread, playerID),
		"chatResult": result,
	})
}

func chatGetSettingsPartyInvite(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(Obj{"InviteLinkLifetimeInMinutes": chatInviteLifetimeMins})
}

func chatGetThreadParty(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	var thread Obj
	for _, candidate := range IterRecords(chatThreadsCat) {
		if chatAsInt(candidate["ChatThreadType"]) != chatTypeParty {
			continue
		}
		if chatIsMember(candidate, playerID) {
			if thread == nil || chatAsInt(candidate["ChatThreadId"]) > chatAsInt(thread["ChatThreadId"]) {
				thread = candidate
			}
		}
	}
	if thread == nil {
		if partyID, parsedOK := chatParseInt(chatSettings(playerID)["LatestPartyChat"]); parsedOK {
			if candidate := chatThreadRecord(partyID); candidate != nil &&
				chatAsInt(candidate["ChatThreadType"]) == chatTypeParty &&
				!chatIsMember(candidate, playerID) &&
				chatPartyAgeOK(candidate) {
				if chatAddMember(candidate, playerID) {
					chatSystemNotice(candidate, fmt.Sprintf("Player <@U%d> joined", playerID))
					thread = candidate
				}
			}
		}
	}
	listResponse := false
	if build, ok := apiGameBuild(apiClaimVersion(apiBearerClaims(c))); ok && build >= "20260323" {
		listResponse = true
	}
	if thread != nil {
		party := chatPartyThread(thread, playerID)
		if listResponse {
			c.OK([]any{party})
		} else {
			c.OK(party)
		}
	} else if listResponse {
		c.OK([]any{})
	} else {
		c.OK(Obj{})
	}
}

func chatPostThreadParty(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatCreateThread([]int{playerID}, chatTypeParty, "", nil)
	chatSaveSettings(playerID, Obj{"LatestPartyChat": chatAsInt(thread["ChatThreadId"])})
	c.OK(Obj{
		"ChatThread": chatPartyThread(thread, playerID),
		"ChatResult": chatSuccess,
	})
}

func chatGetThreadChatPrivacySetting(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(chatPrivacyDTO(playerID))
}

func chatPutThreadChatPrivacySetting(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := chatFields(c)
	updates := Obj{}
	for _, pair := range [][2]string{
		{"directMessagePrivacySetting", "DirectMessagePrivacySetting"},
		{"groupChatPrivacySetting", "GroupChatPrivacySetting"},
	} {
		if chatHas(fields, pair[0]) {
			updates[pair[1]] = chatPrivacyValue(chatOne(fields, pair[0]))
		}
	}
	if len(updates) > 0 {
		chatSaveSettings(playerID, updates)
	}
	c.OK(chatPrivacyDTO(playerID))
}

func chatGetThreadCheckCanSendDirectMessageWithPrivacySetting(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(chatSuccess)
}

func chatPostThreadWithmembers(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := chatFields(c)
	members := chatIDs(fields, "ids")
	if !chatIntContains(members, playerID) {
		members = append(members, playerID)
	}
	if len(members) < chatMinThreadMembers || len(members) > chatMaxThreadMembers {
		c.Empty(400)
		return
	}
	thread := chatFindThread(members, chatTypePlayer)
	if thread == nil {
		startedBy := playerID
		thread = chatCreateThread(members, chatTypePlayer, "", &startedBy)
	}
	limit := chatCountFromFields(fields, chatDefaultMessageCount)
	c.OK(chatThreadWithMessages(thread, playerID, limit))
}

func chatGetThreadByID(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.Empty(404)
		return
	}
	c.OK(chatThreadWithMessages(thread, playerID, chatCountFromRequest(c, chatDefaultMessageCount)))
}

func chatSendMessage(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.Empty(404)
		return
	}
	fields := chatFields(c)
	contents := chatOne(fields, "messageContents")
	result := chatInvalidArgs
	var message Obj
	if strings.TrimSpace(contents) != "" {
		message = chatPostMessage(thread, playerID, chatSanitizeContents(contents))
		mid := chatAsInt(message["chatMessageId"])
		chatReadUpTo(thread, playerID, &mid)
		result = chatSuccess
	}
	c.OK(Obj{
		"ChatMessage": chatMessageDTO(message, true),
		"ChatResult":  result,
		"chatResult":  result,
		"chatThread": chatThreadWithMessages(thread, playerID,
			chatCountFromFields(fields, chatDefaultMessageCount)),
	})
}

func chatPostThreadByID(c *Ctx) { chatSendMessage(c) }

func chatGetThreadByIDMessage(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.Empty(404)
		return
	}
	limit := chatCountFromRequest(c, chatDefaultThreadCount)
	messages := chatFirstMessages(chatMessageRecords(chatAsInt(thread["ChatThreadId"])), limit)
	result := make([]any, 0, len(messages))
	for _, message := range messages {
		result = append(result, chatMessageDTO(message, false))
	}
	c.OK(result)
}

func chatPostThreadByIDMessage(c *Ctx) { chatSendMessage(c) }

func chatRenameThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.OK(chatMembershipNotFound)
		return
	}
	fields := chatFields(c)
	thread["ChatThreadName"] = chatTruncateRunes(chatOne(fields, "name"), 128)
	WriteRecord(chatThreadsCat, chatAsInt(thread["ChatThreadId"]), thread)
	c.OK(chatSuccess)
}

func chatPostThreadByIDRename(c *Ctx) { chatRenameThread(c) }

func chatPutThreadByIDRename(c *Ctx) { chatRenameThread(c) }

func chatLeaveThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.OK(chatMembershipNotFound)
		return
	}
	chatSystemNotice(thread, fmt.Sprintf("Player <@U%d> left", playerID))
	chatRemoveMember(thread, playerID)
	c.OK(chatSuccess)
}

func chatPostThreadByIDLeave(c *Ctx) { chatLeaveThread(c) }

func chatDeleteThreadByIDLeave(c *Ctx) { chatLeaveThread(c) }

func chatSnoozeThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.OK(chatMembershipNotFound)
		return
	}
	fields := chatFields(c)
	if chatHas(fields, "snooze") {
		var until any
		if chatParseBool(chatOne(fields, "snooze"), false) {
			until = chatFarFuture
		}
		chatSaveMember(chatAsInt(thread["ChatThreadId"]), playerID, Obj{"SnoozedUntil": until})
	}
	c.OK(chatSuccess)
}

func chatPostThreadByIDSnooze(c *Ctx) { chatSnoozeThread(c) }

func chatPutThreadByIDSnooze(c *Ctx) { chatSnoozeThread(c) }

func chatFavoriteThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.OK(Obj{"ChatResult": chatMembershipNotFound, "IsFavorited": false})
		return
	}
	fields := chatFields(c)
	favorite := false
	if membership := chatMember(chatAsInt(thread["ChatThreadId"]), playerID); membership != nil {
		favorite = Truthy(membership["IsFavorited"])
	}
	if chatHas(fields, "favorite") {
		favorite = chatParseBool(chatOne(fields, "favorite"), favorite)
		chatSaveMember(chatAsInt(thread["ChatThreadId"]), playerID, Obj{"IsFavorited": favorite})
	}
	c.OK(Obj{"ChatResult": chatSuccess, "IsFavorited": favorite})
}

func chatPutThreadByIDFavorite(c *Ctx) { chatFavoriteThread(c) }

func chatPostThreadByIDFavorite(c *Ctx) { chatFavoriteThread(c) }

func chatPostThreadByIDMemberByPlayerID(c *Ctx) {
	callerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, callerID) {
		c.OK(chatMembershipNotFound)
		return
	}
	targetID, parsedOK := chatParseInt(c.Param("playerId"))
	if !parsedOK {
		c.OK(chatInvalidArgs)
		return
	}
	if chatIntContains(chatPlayerIDs(thread), targetID) {
		c.OK(chatPlayerAlreadyOnThread)
		return
	}
	if chatAddMember(thread, targetID) {
		chatSystemNotice(thread, fmt.Sprintf("Player <@U%d> joined", targetID))
	}
	c.OK(chatSuccess)
}

func chatReadThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.Empty(404)
		return
	}
	chatReadUpTo(thread, playerID, nil)
	c.OK(chatSuccess)
}

func chatPutThreadByIDRead(c *Ctx) { chatReadThread(c) }

func chatPostThreadByIDRead(c *Ctx) { chatReadThread(c) }

func chatReadMessageThread(c *Ctx) {
	playerID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	thread := chatThreadRecord(c.Param("id"))
	if thread == nil || !chatIsMember(thread, playerID) {
		c.Empty(404)
		return
	}
	var target *int
	if parsed, parsedOK := chatParseInt(c.Param("messageId")); parsedOK {
		target = &parsed
	}
	chatReadUpTo(thread, playerID, target)
	c.OK(chatSuccess)
}

func chatPutThreadByIDMessageByMessageIDRead(c *Ctx) { chatReadMessageThread(c) }

func chatPostThreadByIDMessageByMessageIDRead(c *Ctx) { chatReadMessageThread(c) }
