package main

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Player events (routes/api.py chunk C, lines 4346-5134).
// registerAPI3 is called twice (root + "/api" alias) via registerAPI, so
// handlers are pure registrations and paths are verbatim from python.

const (
	apiPlayerevents     = "playerevents"
	apiEventAttendees   = "event_attendees"
	apiEventMessagesCat = "api_messages"
)

var apiEventTagChips = Obj{
	"PinnedFilters":   []any{"Featured", "Popular"},
	"PopularFilters":  []any{"Games", "Social", "Creativity", "Challenges"},
	"TrendingFilters": nil,
}

var apiAccessibilityNames = map[string]int{
	"private":     0,
	"public":      1,
	"unlisted":    2,
	"devonly":     3,
	"devunlisted": 4,
}

var apiEventVersionSepRE = regexp.MustCompile(`[._-]`)
var apiEventAccessibilityRE = regexp.MustCompile(`[\s_-]+`)

// ---------- local small helpers (unique apiEvent* names) ----------

func apiEventStrOrEmpty(v any) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return ""
}

func apiEventIsPythonInt(v any) bool {
	switch t := v.(type) {
	case bool:
		return true // python bool is a subclass of int
	case int, int64:
		return true
	case json.Number:
		_, err := t.Int64()
		return err == nil
	default:
		return false
	}
}

func apiEventIntOrNil(v any) any {
	if apiEventIsPythonInt(v) {
		return v
	}
	return nil
}

func apiEventRuneLen(s string) int { return utf8.RuneCountInString(s) }

func apiEventSliceObjs(rows []Obj, skip, take int) []Obj {
	if skip < 0 {
		skip = 0
	}
	if skip >= len(rows) {
		return []Obj{}
	}
	end := skip + take
	if end > len(rows) {
		end = len(rows)
	}
	if end < skip {
		end = skip
	}
	out := make([]Obj, end-skip)
	copy(out, rows[skip:end])
	return out
}

func apiEventBaseList(rows []Obj) []any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, apiEventBase(row))
	}
	return out
}

func apiEventStoredList(rows []Obj) []any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, apiEventStored(row))
	}
	return out
}

// apiEventClaimVersion mirrors _claim_version (chunk A helper kept local
// under a unique name to avoid assuming its exact signature).
func apiEventClaimVersion(claims Obj) string {
	if len(claims) == 0 {
		return ""
	}
	var value any
	if recRoom, ok := claims["rn"].(Obj); ok {
		value = recRoom["ver"]
	} else {
		if v, present := claims["rn.ver"]; present {
			value = v
		} else if s, ok := claims["rn"].(string); ok {
			value = s
		}
	}
	if value == nil {
		value = claims["ver"]
	} else if s, ok := value.(string); ok && s == "" {
		value = claims["ver"]
	}
	if value == nil {
		return ""
	}
	return strings.TrimSpace(AsStr(value))
}

func apiEventVersionTuple(s string) []int {
	parts := []int{}
	for _, part := range apiEventVersionSepRE.Split(strings.TrimSpace(s), -1) {
		if !IsDigitStr(part) {
			break
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			break
		}
		parts = append(parts, n)
	}
	return parts
}

func apiEventVersionLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// _first(fields, name) or query.get(name), as a plain string ("" if neither).
func apiEventFormOrQuery(c *Ctx, fields map[string][]string, name string) string {
	if v, ok := apiFirst(fields, name); ok && v != "" {
		return v
	}
	return c.Query(name)
}

// ---------- event helpers (python lines 4368-4625) ----------

func apiEventDatetime(value any) (time.Time, bool) {
	if value == nil {
		return time.Time{}, false
	}
	text := strings.TrimSpace(PyStr(value))
	if text == "" {
		return time.Time{}, false
	}
	candidate := strings.ReplaceAll(text, "Z", "+00:00")
	if t, ok := ParseISO(candidate); ok {
		return t.UTC().Truncate(time.Second), true
	}
	if t, ok := ParseISO(text); ok {
		return t.UTC().Truncate(time.Second), true
	}
	layouts := []string{
		"2006-01-02T15:04:05.999999999Z0700",
		"2006-01-02T15:04:05.999999999Z07",
		"2006-01-02 15:04:05.999999999Z0700",
		"2006-01-02 15:04:05.999999999Z07",
		"2006-01-02T15:04Z07:00",
		"2006-01-02T15:04Z0700",
	}
	for _, s := range []string{candidate, text} {
		for _, layout := range layouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC().Truncate(time.Second), true
			}
		}
	}
	ticks, ok := apiParseInt(text)
	if !ok {
		return time.Time{}, false
	}
	sec := float64(ticks)/10000000.0 - 62135596800
	if sec < -62135596800 || sec > 253402300799 {
		return time.Time{}, false
	}
	return time.Unix(int64(math.Floor(sec)), 0).UTC().Truncate(time.Second), true
}

// apiEventTime mirrors _event_time, returning "" for None.
func apiEventTime(value any) string {
	moment, ok := apiEventDatetime(value)
	if !ok {
		return ""
	}
	return IsoNoMicro(moment)
}

func apiWindowValid(start any, end any) bool {
	startDt, ok1 := apiEventDatetime(start)
	endDt, ok2 := apiEventDatetime(end)
	if !ok1 || !ok2 {
		return false
	}
	span := endDt.Sub(startDt).Seconds()
	return span > 0 && span <= 86400
}

func apiEvent(eventID int) Obj {
	return ReadRecord(apiPlayerevents, eventID)
}

func apiSaveEvent(row Obj) {
	WriteRecord(apiPlayerevents, apiAsInt(row["PlayerEventId"], 0), row)
}

func apiAllEvents() []Obj {
	return IterRecords(apiPlayerevents)
}

func apiEventTags(row Obj) []Obj {
	out := []Obj{}
	arr := AsArr(row["Tags"])
	if arr == nil {
		return out
	}
	for _, tag := range arr {
		if o, ok := tag.(Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

func apiTagLabel(tag Obj) string {
	return apiEventStrOrEmpty(tag["Tag"])
}

func apiEventBase(row Obj) Obj {
	image := ""
	if s, ok := row["ImageName"].(string); ok {
		image = s
	}
	return Obj{
		"PlayerEventId":                  apiAsInt(row["PlayerEventId"], 0),
		"CreatorPlayerId":                apiAsInt(row["CreatorPlayerId"], 0),
		"RoomId":                         apiAsInt(row["RoomId"], 0),
		"SubRoomId":                      apiEventIntOrNil(row["SubRoomId"]),
		"ClubId":                         apiEventIntOrNil(row["ClubId"]),
		"Name":                           apiEventStrOrEmpty(row["Name"]),
		"Description":                    apiEventStrOrEmpty(row["Description"]),
		"StartTime":                      apiEventStrOrEmpty(row["StartTime"]),
		"EndTime":                        apiEventStrOrEmpty(row["EndTime"]),
		"AttendeeCount":                  apiAsInt(row["AttendeeCount"], 0),
		"Accessibility":                  apiAsInt(row["Accessibility"], 0),
		"IsMultiInstance":                Truthy(row["IsMultiInstance"]),
		"SupportMultiInstanceRoomChat":   Truthy(row["SupportMultiInstanceRoomChat"]),
		"DefaultBroadcastPermissions":    apiAsInt(row["DefaultBroadcastPermissions"], 0),
		"CanRequestBroadcastPermissions": apiAsInt(row["CanRequestBroadcastPermissions"], 0),
		"ImageName":                      image,
		"BroadcastingRoomInstanceId":     nil,
	}
}

func apiEventStored(row Obj) Obj {
	var image any
	if s, ok := row["ImageName"].(string); ok {
		image = s
	}
	return Obj{
		"PlayerEventId":                  apiAsInt(row["PlayerEventId"], 0),
		"CreatorPlayerId":                apiAsInt(row["CreatorPlayerId"], 0),
		"ImageName":                      image,
		"RoomId":                         apiAsInt(row["RoomId"], 0),
		"SubRoomId":                      apiEventIntOrNil(row["SubRoomId"]),
		"ClubId":                         apiEventIntOrNil(row["ClubId"]),
		"Name":                           apiEventStrOrEmpty(row["Name"]),
		"Description":                    apiEventStrOrEmpty(row["Description"]),
		"StartTime":                      apiEventStrOrEmpty(row["StartTime"]),
		"EndTime":                        apiEventStrOrEmpty(row["EndTime"]),
		"AttendeeCount":                  apiAsInt(row["AttendeeCount"], 0),
		"State":                          apiAsInt(row["State"], 0),
		"Accessibility":                  apiAsInt(row["Accessibility"], 0),
		"IsMultiInstance":                Truthy(row["IsMultiInstance"]),
		"SupportMultiInstanceRoomChat":   Truthy(row["SupportMultiInstanceRoomChat"]),
		"DefaultBroadcastPermissions":    apiAsInt(row["DefaultBroadcastPermissions"], 0),
		"CanRequestBroadcastPermissions": apiAsInt(row["CanRequestBroadcastPermissions"], 0),
	}
}

func apiEventV2(row Obj, c *Ctx) Obj {
	result := apiEventBase(row)
	legacy := false
	if c != nil {
		build := apiEventVersionTuple(apiEventClaimVersion(apiBearerClaims(c)))
		if len(build) > 0 && apiEventVersionLess(build, []int{20230414}) {
			legacy = true
		}
	}
	tags := apiEventTags(row)
	if legacy {
		arr := make([]any, 0, len(tags))
		for _, tag := range tags {
			arr = append(arr, apiTagLabel(tag))
		}
		result["Tags"] = arr
	} else {
		arr := make([]any, 0, len(tags))
		for _, tag := range tags {
			arr = append(arr, Obj{"Tag": apiTagLabel(tag), "Type": apiAsInt(tag["Type"], 0)})
		}
		result["Tags"] = arr
	}
	return result
}

func apiEventEnvelope(row Obj, c *Ctx) Obj {
	tags := apiEventTags(row)
	labels := make([]any, 0, len(tags))
	for _, tag := range tags {
		labels = append(labels, apiTagLabel(tag))
	}
	return Obj{
		"PlayerEvent": apiEventV2(row, c),
		"Result":      0,
		"TagModifyResult": Obj{
			"Result": 0,
			"Tags":   labels,
		},
	}
}

func apiEventDeleteEnvelope() Obj {
	return Obj{"PlayerEvent": nil, "Result": 0, "TagModifyResult": nil}
}

func apiRsvpStore(eventID int) Obj {
	stored := ReadRecord(apiEventAttendees, eventID)
	if stored != nil {
		return stored
	}
	return Obj{"EventId": eventID, "responses": Obj{}}
}

func apiSaveRsvpStore(eventID int, store Obj) {
	WriteRecord(apiEventAttendees, eventID, store)
}

func apiNextRsvpId() int {
	largest := 0
	for _, store := range IterRecords(apiEventAttendees) {
		responses := AsObj(store["responses"])
		if responses == nil {
			continue
		}
		for _, response := range responses {
			if o, ok := response.(Obj); ok {
				if n := apiAsInt(o["PlayerEventResponseId"], 0); n > largest {
					largest = n
				}
			}
		}
	}
	return largest + 1
}

func apiRsvpResponses(eventID int) []Obj {
	out := []Obj{}
	responses := AsObj(apiRsvpStore(eventID)["responses"])
	if responses == nil {
		return out
	}
	for _, response := range responses {
		if o, ok := response.(Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

func apiPutRsvp(eventID int, playerID int, rsvpType int) Obj {
	store := apiRsvpStore(eventID)
	responses := Obj{}
	if existingResponses := AsObj(store["responses"]); existingResponses != nil {
		for k, v := range existingResponses {
			responses[k] = v
		}
	}
	key := strconv.Itoa(playerID)
	var responseID int
	if existingObj, ok := responses[key].(Obj); ok {
		responseID = apiAsInt(existingObj["PlayerEventResponseId"], 0)
	} else {
		responseID = apiNextRsvpId()
	}
	response := Obj{
		"PlayerEventResponseId": responseID,
		"PlayerEventId":         eventID,
		"PlayerId":              playerID,
		"CreatedAt":             apiNowIso(),
		"Type":                  rsvpType,
	}
	responses[key] = response
	store["responses"] = responses
	apiSaveRsvpStore(eventID, store)
	apiRecomputeAttendeeCount(eventID)
	return response
}

func apiRecomputeAttendeeCount(eventID int) {
	row := apiEvent(eventID)
	if row == nil {
		return
	}
	going := map[int]bool{}
	for _, response := range apiRsvpResponses(eventID) {
		if apiAsInt(response["Type"], 0) == 0 {
			going[apiAsInt(response["PlayerId"], 0)] = true
		}
	}
	row["AttendeeCount"] = len(going)
	apiSaveEvent(row)
}

func apiGoingPlayers(eventID int) []int {
	out := []int{}
	for _, response := range apiRsvpResponses(eventID) {
		if apiAsInt(response["Type"], 0) == 0 {
			out = append(out, apiAsInt(response["PlayerId"], 0))
		}
	}
	return out
}

func apiEventNotFinished(row Obj) bool {
	end, ok := apiEventDatetime(row["EndTime"])
	if !ok {
		return false
	}
	return float64(end.Unix()) >= float64(time.Now().UnixNano())/1e9
}

func apiEventStarted(row Obj) bool {
	start, ok := apiEventDatetime(row["StartTime"])
	if !ok {
		return false
	}
	return float64(start.Unix()) <= float64(time.Now().UnixNano())/1e9
}

func apiEventSoonest(rows []Obj) []Obj {
	out := make([]Obj, len(rows))
	copy(out, rows)
	sort.SliceStable(out, func(i, j int) bool {
		return apiEventStrOrEmpty(out[i]["StartTime"]) < apiEventStrOrEmpty(out[j]["StartTime"])
	})
	return out
}

func apiEventOwned(row Obj, accountID int) bool {
	return apiAsInt(row["CreatorPlayerId"], 0) == accountID
}

func apiEventFields(body Obj) Obj {
	values := Obj{}
	for k, v := range body {
		values[k] = v
	}
	if nested := AsObj(body["PlayerEvent"]); nested != nil {
		for k, v := range nested {
			values[k] = v
		}
	}
	return values
}

// apiNormalizeEventTag mirrors _normalize_event_tag; "" stands for None.
func apiNormalizeEventTag(value any) string {
	tag := ""
	if Truthy(value) {
		tag = AsStr(value)
	}
	tag = strings.TrimSpace(tag)
	tag = Casefold(tag)
	tag = strings.TrimLeft(tag, "#")
	return tag
}

func apiEventSetTags(row Obj, values any, _ *Ctx) bool {
	arr := AsArr(values)
	if arr == nil {
		return false
	}
	tags := make([]any, 0, len(arr))
	for _, value := range arr {
		var tag string
		var tagType int
		if obj := AsObj(value); obj != nil {
			tag = apiNormalizeEventTag(obj["Tag"])
			tagType = apiAsInt(obj["Type"], 0)
		} else {
			tag = apiNormalizeEventTag(value)
			tagType = 0
		}
		if tag == "" {
			return false
		}
		tags = append(tags, Obj{"Tag": tag, "Type": tagType})
	}
	row["Tags"] = tags
	return true
}

func apiNotifyEvent(kind string, row Obj, payload Obj) {
	recipients := apiGoingPlayers(apiAsInt(row["PlayerEventId"], 0))
	if len(payload) == 0 {
		payload = apiEventBase(row)
	}
	Notify(kind, recipients, payload)
}

func apiEventBulk(ids []int) []Obj {
	result := []Obj{}
	limit := len(ids)
	if limit > 50 {
		limit = 50
	}
	for _, eventID := range ids[:limit] {
		if row := apiEvent(eventID); row != nil {
			result = append(result, apiEventBase(row))
		}
	}
	return result
}

func apiDeleteEvent(eventID int, authID int, claims Obj) bool {
	_ = claims // python auth tuple; only its account id is used
	row := apiEvent(eventID)
	if row == nil || !apiEventOwned(row, authID) {
		return false
	}
	recipients := apiGoingPlayers(eventID)
	DeleteRecord(apiPlayerevents, eventID)
	DeleteRecord(apiEventAttendees, eventID)
	Notify("PlayerEventDeleted", recipients, Obj{"PlayerEventId": eventID})
	return true
}

// ---------- _store_message replication for bulkInvite (unique names) ----------

func apiEventMaxNotifications() int {
	v := os.Getenv("MAX_NOTIFICATIONS_PER_PLAYER")
	if v == "" {
		return 100
	}
	if n, ok := apiParseInt(v); ok {
		return n
	}
	return 100
}

func apiEventNextMessageID() int {
	largest := 0
	for _, record := range IterRecords(apiEventMessagesCat) {
		for _, message := range AsArr(record["messages"]) {
			if o, ok := message.(Obj); ok {
				if n := apiAsInt(o["Id"], 0); n > largest {
					largest = n
				}
			}
		}
	}
	return largest + 1
}

func apiEventInbox(accountID int) []Obj {
	out := []Obj{}
	stored := ReadRecord(apiEventMessagesCat, accountID)
	if stored == nil {
		return out
	}
	for _, item := range AsArr(stored["messages"]) {
		if o, ok := item.(Obj); ok {
			out = append(out, CloneObj(o))
		}
	}
	return out
}

func apiEventSaveInbox(accountID int, messages []Obj) {
	limit := apiEventMaxNotifications()
	if limit < 0 {
		limit = 0
	}
	trimmed := messages
	if limit < len(trimmed) {
		trimmed = trimmed[:limit]
	}
	if trimmed == nil {
		trimmed = []Obj{}
	}
	WriteRecord(apiEventMessagesCat, accountID, Obj{"messages": trimmed})
}

func apiEventStoreInviteMessage(toPlayerID int, fromPlayerID int, messageType int, data string, playerEventID any) Obj {
	message := Obj{
		"Id":            apiEventNextMessageID(),
		"FromPlayerId":  apiAsInt(fromPlayerID, 0),
		"ToPlayerId":    apiAsInt(toPlayerID, 0),
		"SentTime":      apiNowIso(),
		"Type":          apiAsInt(messageType, 0),
		"Data":          data,
		"RoomId":        nil,
		"PlayerEventId": playerEventID,
	}
	messages := append([]Obj{message}, apiEventInbox(toPlayerID)...)
	apiEventSaveInbox(toPlayerID, messages)
	Notify("MessageReceived", []int{toPlayerID}, message)
	return message
}

// ---------- handlers ----------

func apiHGetApiPlayereventsV1(c *Ctx) {
	skip := apiAsInt(c.Query("skip"), 0)
	if skip < 0 {
		skip = 0
	}
	take := apiAsInt(c.Query("take"), 50)
	if take < 0 {
		take = 0
	}
	if take > 200 {
		take = 200
	}
	filtered := []Obj{}
	for _, row := range apiAllEvents() {
		if apiEventNotFinished(row) {
			filtered = append(filtered, row)
		}
	}
	rows := apiEventSoonest(filtered)
	c.OK(apiEventBaseList(apiEventSliceObjs(rows, skip, take)))
}

func apiHGetApiPlayereventsV1All(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	createdRows := []Obj{}
	for _, row := range apiAllEvents() {
		if apiEventOwned(row, authID) {
			createdRows = append(createdRows, row)
		}
	}
	created := apiEventSoonest(createdRows)
	responses := []any{}
	for _, store := range IterRecords(apiEventAttendees) {
		var responseAny any
		if m := AsObj(store["responses"]); m != nil {
			responseAny = m[strconv.Itoa(authID)]
		}
		response, isObj := responseAny.(Obj)
		if !isObj {
			continue
		}
		// NOTE: python appends this entry twice (duplicate block); replicated.
		if row := apiEvent(apiAsInt(response["PlayerEventId"], 0)); row != nil {
			responses = append(responses, Obj{"PlayerEvent": apiEventStored(row), "PlayerEventResponse": response})
		}
		if row := apiEvent(apiAsInt(response["PlayerEventId"], 0)); row != nil {
			responses = append(responses, Obj{"PlayerEvent": apiEventStored(row), "PlayerEventResponse": response})
		}
	}
	sort.SliceStable(responses, func(i, j int) bool {
		ei := AsObj(responses[i])
		ej := AsObj(responses[j])
		si := ""
		sj := ""
		if pe := AsObj(ei["PlayerEvent"]); pe != nil {
			si = apiEventStrOrEmpty(pe["StartTime"])
		}
		if pe := AsObj(ej["PlayerEvent"]); pe != nil {
			sj = apiEventStrOrEmpty(pe["StartTime"])
		}
		return si < sj
	})
	c.OK(Obj{
		"Created":   apiEventStoredList(created),
		"Responses": responses,
	})
}

func apiHGetApiPlayereventsV1AllByPlayerId(c *Ctx) {
	player, ok := apiParseInt(c.Param("playerId"))
	if !ok {
		c.OK(Obj{"Created": []any{}, "Responses": []any{}})
		return
	}
	createdRows := []Obj{}
	for _, row := range apiAllEvents() {
		if apiEventOwned(row, player) && apiEventNotFinished(row) {
			createdRows = append(createdRows, row)
		}
	}
	created := apiEventSoonest(createdRows)
	responses := []any{}
	for _, store := range IterRecords(apiEventAttendees) {
		var responseAny any
		if m := AsObj(store["responses"]); m != nil {
			responseAny = m[strconv.Itoa(player)]
		}
		response, isObj := responseAny.(Obj)
		if !isObj || apiAsInt(response["Type"], 0) != 0 {
			continue
		}
		row := apiEvent(apiAsInt(response["PlayerEventId"], 0))
		if row != nil && apiEventNotFinished(row) {
			responses = append(responses, Obj{"PlayerEvent": apiEventBase(row), "PlayerEventResponse": response})
		}
	}
	sort.SliceStable(responses, func(i, j int) bool {
		ei := AsObj(responses[i])
		ej := AsObj(responses[j])
		si := ""
		sj := ""
		if pe := AsObj(ei["PlayerEvent"]); pe != nil {
			si = apiEventStrOrEmpty(pe["StartTime"])
		}
		if pe := AsObj(ej["PlayerEvent"]); pe != nil {
			sj = apiEventStrOrEmpty(pe["StartTime"])
		}
		return si < sj
	})
	c.OK(Obj{
		"Created":   apiEventBaseList(created),
		"Responses": responses,
	})
}

func apiHGetApiPlayereventsV1Tagfilters(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(apiEventTagChips)
}

func apiHGetApiPlayereventsV1Clubs(c *Ctx) {
	clubIDs := map[int]bool{}
	for _, id := range apiIdsFromValues(c.QueryAll("id")) {
		clubIDs[id] = true
	}
	if len(clubIDs) == 0 {
		c.OK([]any{})
		return
	}
	filtered := []Obj{}
	for _, row := range apiAllEvents() {
		clubID := apiAsInt(row["ClubId"], 0)
		if clubIDs[clubID] && clubID != 0 {
			filtered = append(filtered, row)
		}
	}
	c.OK(apiEventStoredList(apiEventSoonest(filtered)))
}

func apiHGetApiPlayereventsV1ClubByClubId(c *Ctx) {
	club, ok := apiParseInt(c.Param("clubId"))
	if !ok {
		c.OK(Obj{"ContinuationToken": "", "Events": []any{}})
		return
	}
	filtered := []Obj{}
	for _, row := range apiAllEvents() {
		if apiAsInt(row["ClubId"], 0) == club {
			filtered = append(filtered, row)
		}
	}
	c.OK(Obj{"ContinuationToken": "", "Events": apiEventStoredList(apiEventSoonest(filtered))})
}

func apiHGetApiPlayereventsV1RoomByRoomId(c *Ctx) {
	room, ok := apiParseInt(c.Param("roomId"))
	if !ok {
		c.OK([]any{})
		return
	}
	filtered := []Obj{}
	for _, row := range apiAllEvents() {
		if apiAsInt(row["RoomId"], 0) == room && apiEventNotFinished(row) {
			filtered = append(filtered, row)
		}
	}
	c.OK(apiEventBaseList(apiEventSoonest(filtered)))
}

func apiHGetApiPlayereventsV1Searchlive(c *Ctx) {
	filtered := []Obj{}
	for _, row := range apiAllEvents() {
		if apiEventStarted(row) && apiEventNotFinished(row) {
			filtered = append(filtered, row)
		}
	}
	c.OK(apiEventStoredList(apiEventSoonest(filtered)))
}

func apiHGetApiPlayereventsV1Search(c *Ctx) {
	skip := apiAsInt(c.Query("skip"), 0)
	if skip < 0 {
		skip = 0
	}
	take := apiAsInt(c.Query("take"), 50)
	if take < 0 {
		take = 0
	}
	if take > 200 {
		take = 200
	}
	type apiEventSearchTerm struct {
		tagOnly bool
		term    string
	}
	terms := []apiEventSearchTerm{}
	for _, term := range strings.Fields(c.Query("query")) {
		terms = append(terms, apiEventSearchTerm{
			tagOnly: strings.HasPrefix(term, "#"),
			term:    Casefold(strings.TrimLeft(term, "#")),
		})
	}
	rows := []Obj{}
	for _, row := range apiAllEvents() {
		if apiEventNotFinished(row) {
			rows = append(rows, row)
		}
	}
	for _, t := range terms {
		if t.term == "" {
			continue
		}
		filtered := []Obj{}
		if t.tagOnly {
			for _, row := range rows {
				labels := []string{}
				for _, tag := range apiEventTags(row) {
					labels = append(labels, apiTagLabel(tag))
				}
				found := false
				for _, label := range labels {
					if label == t.term {
						found = true
						break
					}
				}
				if found {
					filtered = append(filtered, row)
				}
			}
		} else {
			for _, row := range rows {
				if strings.Contains(Casefold(apiEventStrOrEmpty(row["Name"])), t.term) ||
					strings.Contains(Casefold(apiEventStrOrEmpty(row["Description"])), t.term) {
					filtered = append(filtered, row)
				}
			}
		}
		rows = filtered
	}
	if Casefold(c.Query("sort")) == "attendance" {
		sort.SliceStable(rows, func(i, j int) bool {
			ai := apiAsInt(rows[i]["AttendeeCount"], 0)
			aj := apiAsInt(rows[j]["AttendeeCount"], 0)
			if ai != aj {
				return ai > aj
			}
			return apiEventStrOrEmpty(rows[i]["StartTime"]) < apiEventStrOrEmpty(rows[j]["StartTime"])
		})
	} else {
		rows = apiEventSoonest(rows)
	}
	c.OK(apiEventStoredList(apiEventSliceObjs(rows, skip, take)))
}

func apiHPostApiPlayereventsV1Bulk(c *Ctx) {
	fields := apiFormFields(c)
	c.OK(apiEventBulk(apiIdsFromValues(fields["Ids"])))
}

func apiHGetApiPlayereventsV1Bulk(c *Ctx) {
	c.OK(apiEventBulk(apiIdsFromValues(c.QueryAll("id"))))
}

func apiHPostApiPlayereventsV1Respond(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := apiJsonObject(c)
	eventID, okEvent := apiParseInt(body["PlayerEventId"])
	responseType, okType := apiParseInt(body["Type"])
	if !okEvent || !okType || (responseType != 0 && responseType != 1 && responseType != 2) {
		c.Empty(400)
		return
	}
	row := apiEvent(eventID)
	if row == nil {
		c.Empty(404)
		return
	}
	rsvp := apiPutRsvp(eventID, authID, responseType)
	if fresh := apiEvent(eventID); fresh != nil {
		row = fresh
	}
	Notify("PlayerEventResponseChanged", []int{authID}, Obj{"PlayerEvent": apiEventBase(row), "PlayerEventResponse": rsvp})
	c.OK(apiEventEnvelope(row, c))
}

func apiHPostApiPlayereventsV1BulkInvite(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := apiJsonObject(c)
	eventID, okEvent := apiParseInt(body["PlayerEventId"])
	invited, isList := body["InvitedPlayerIds"].([]any)
	if !okEvent || !isList {
		c.Empty(400)
		return
	}
	row := apiEvent(eventID)
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		allowed := false
		for _, response := range apiRsvpResponses(eventID) {
			if apiAsInt(response["PlayerId"], 0) == authID {
				allowed = true
				break
			}
		}
		if !allowed {
			c.Empty(403)
			return
		}
	}
	existing := map[int]bool{}
	for _, response := range apiRsvpResponses(eventID) {
		existing[apiAsInt(response["PlayerId"], 0)] = true
	}
	for _, value := range invited {
		player, okPlayer := apiParseInt(value)
		if !okPlayer || player == authID || existing[player] {
			continue
		}
		store := apiRsvpStore(eventID)
		responses := Obj{}
		if existingResponses := AsObj(store["responses"]); existingResponses != nil {
			for k, v := range existingResponses {
				responses[k] = v
			}
		}
		responses[strconv.Itoa(player)] = Obj{
			"PlayerEventResponseId": apiNextRsvpId(),
			"PlayerEventId":         eventID,
			"PlayerId":              player,
			"CreatedAt":             apiNowIso(),
			"Type":                  3,
		}
		store["responses"] = responses
		apiSaveRsvpStore(eventID, store)
		existing[player] = true
		apiEventStoreInviteMessage(player, authID, 81, strconv.Itoa(eventID), eventID)
	}
	if fresh := apiEvent(eventID); fresh != nil {
		row = fresh
	}
	c.OK(apiEventEnvelope(row, c))
}

func apiHPostApiPlayereventsV2(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := apiEventFields(apiJsonObject(c))
	name := ""
	if Truthy(body["Name"]) {
		name = AsStr(body["Name"])
	} else {
		name = "Untitled Event"
	}
	description := ""
	if Truthy(body["Description"]) {
		description = AsStr(body["Description"])
	}
	if apiEventRuneLen(name) > 64 || apiEventRuneLen(description) > 512 {
		c.Empty(400)
		return
	}
	now := NowUTC().Truncate(time.Second)
	start := apiEventTime(body["StartTime"])
	if start == "" {
		start = IsoNoMicro(now)
	}
	end := apiEventTime(body["EndTime"])
	if end == "" {
		end = IsoNoMicro(now.Add(time.Hour))
	}
	if !apiWindowValid(start, end) {
		c.Empty(400)
		return
	}
	eventID := NextNumericID(apiPlayerevents, 1)
	roomID, okRoom := apiParseInt(body["RoomId"])
	subRoom, okSub := apiParseInt(body["SubRoomId"])
	clubID, okClub := apiParseInt(body["ClubId"])
	roomVal := 0
	if okRoom {
		roomVal = roomID
	}
	var subRoomVal any
	if okSub {
		subRoomVal = subRoom
	}
	var clubVal any
	if okClub {
		clubVal = clubID
	}
	var imageName any
	if s, okStr := body["ImageName"].(string); okStr {
		imageName = s
	}
	row := Obj{
		"PlayerEventId":                  eventID,
		"CreatorPlayerId":                authID,
		"CreatorAccountId":               authID,
		"RoomId":                         roomVal,
		"SubRoomId":                      subRoomVal,
		"ClubId":                         clubVal,
		"Name":                           name,
		"Description":                    description,
		"StartTime":                      start,
		"EndTime":                        end,
		"AttendeeCount":                  0,
		"State":                          apiAsInt(body["State"], 0),
		"Accessibility":                  apiAsInt(body["Accessibility"], 1),
		"IsMultiInstance":                Truthy(body["IsMultiInstance"]),
		"SupportMultiInstanceRoomChat":   Truthy(body["SupportMultiInstanceRoomChat"]),
		"DefaultBroadcastPermissions":    apiAsInt(body["DefaultBroadcastPermissions"], 0),
		"CanRequestBroadcastPermissions": apiAsInt(body["CanRequestBroadcastPermissions"], 0),
		"ImageName":                      imageName,
		"Tags":                           []any{},
	}
	apiSaveEvent(row)
	apiPutRsvp(eventID, authID, 0)
	if fresh := apiEvent(eventID); fresh != nil {
		row = fresh
	}
	Notify("PlayerEventCreated", []int{authID}, apiEventBase(row))
	c.OK(apiEventEnvelope(row, c))
}

func apiHPostApiPlayereventsV2DeleteByEventId(c *Ctx) {
	authID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	if !okEvent {
		c.Empty(400)
		return
	}
	if !apiDeleteEvent(eventID, authID, claims) {
		c.Empty(404)
		return
	}
	c.OK(apiEventDeleteEnvelope())
}

func apiHDeleteApiPlayereventsV2DeleteByEventId(c *Ctx) {
	apiHPostApiPlayereventsV2DeleteByEventId(c)
}

func apiHGetApiPlayereventsV2ByEventId(c *Ctx) {
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	c.OK(apiEventEnvelope(row, c))
}

func apiHPostApiPlayereventsV2ByEventId(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	body := apiEventFields(apiJsonObject(c))
	if _, present := body["Name"]; present {
		name := apiEventStrOrEmpty(body["Name"])
		if name == "" || apiEventRuneLen(name) > 64 {
			c.Empty(400)
			return
		}
		row["Name"] = name
	}
	if _, present := body["Description"]; present {
		description := apiEventStrOrEmpty(body["Description"])
		if apiEventRuneLen(description) > 512 {
			c.Empty(400)
			return
		}
		row["Description"] = description
	}
	for _, key := range []string{"RoomId", "SubRoomId", "ClubId"} {
		v, present := body[key]
		if !present {
			continue
		}
		value, okValue := apiParseInt(v)
		if key == "RoomId" {
			if okValue {
				row[key] = value
			} else {
				row[key] = 0
			}
		} else {
			if okValue {
				row[key] = value
			} else {
				row[key] = nil
			}
		}
	}
	for _, key := range []string{
		"ImageName",
		"State",
		"Accessibility",
		"IsMultiInstance",
		"SupportMultiInstanceRoomChat",
		"DefaultBroadcastPermissions",
		"CanRequestBroadcastPermissions",
	} {
		if v, present := body[key]; present {
			row[key] = v
		}
	}
	var start any = row["StartTime"]
	if s := apiEventTime(body["StartTime"]); s != "" {
		start = s
	}
	var end any = row["EndTime"]
	if s := apiEventTime(body["EndTime"]); s != "" {
		end = s
	}
	_, hasStart := body["StartTime"]
	_, hasEnd := body["EndTime"]
	if hasStart || hasEnd {
		if !apiWindowValid(start, end) {
			c.Empty(400)
			return
		}
		row["StartTime"] = start
		row["EndTime"] = end
	}
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHPutApiPlayereventsV2ByEventIdTime(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	fields := apiFormFields(c)
	var start any = row["StartTime"]
	if s := apiEventTime(apiEventFormOrQuery(c, fields, "startTime")); s != "" {
		start = s
	}
	var end any = row["EndTime"]
	if s := apiEventTime(apiEventFormOrQuery(c, fields, "endTime")); s != "" {
		end = s
	}
	if !apiWindowValid(start, end) {
		c.Empty(400)
		return
	}
	row["StartTime"] = start
	row["EndTime"] = end
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHPutApiPlayereventsV2ByEventIdAccessibility(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	fields := apiFormFields(c)
	raw := apiEventFormOrQuery(c, fields, "accessibility")
	normalized := Casefold(apiEventAccessibilityRE.ReplaceAllString(raw, ""))
	accessibility, inNames := apiAccessibilityNames[normalized]
	if !inNames && !StrArrContains([]string{"0", "1", "2", "3", "4"}, normalized) {
		c.Empty(400)
		return
	}
	if IsDigitStr(normalized) {
		n, err := strconv.Atoi(normalized)
		if err != nil {
			c.Empty(400)
			return
		}
		row["Accessibility"] = n
	} else {
		row["Accessibility"] = accessibility
	}
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHPutApiPlayereventsV2ByEventIdTags(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	body := apiJsonAny(c)
	if _, isList := body.([]any); !isList {
		c.Empty(400)
		return
	}
	if !apiEventSetTags(row, body, c) {
		c.Empty(400)
		return
	}
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHPutApiPlayereventsV2ByEventIdDescription(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	fields := apiFormFields(c)
	description, present := apiFirst(fields, "description")
	if !present {
		description = c.Query("description")
	}
	if apiEventRuneLen(description) > 512 {
		c.Empty(400)
		return
	}
	row["Description"] = description
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHPutApiPlayereventsV2ByEventIdName(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	if !apiEventOwned(row, authID) {
		c.Empty(403)
		return
	}
	fields := apiFormFields(c)
	name := strings.TrimSpace(apiEventFormOrQuery(c, fields, "name"))
	if name == "" || apiEventRuneLen(name) > 64 {
		c.Empty(400)
		return
	}
	row["Name"] = name
	apiSaveEvent(row)
	apiNotifyEvent("PlayerEventUpdated", row, nil)
	c.OK(apiEventEnvelope(row, c))
}

func apiHGetApiPlayereventsV1ByEventIdResponses(c *Ctx) {
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	if !okEvent {
		c.OK([]Obj{})
		return
	}
	c.OK(apiRsvpResponses(eventID))
}

func apiHGetApiPlayereventsV1ByEventId(c *Ctx) {
	eventID, okEvent := apiParseInt(c.Param("eventId"))
	var row Obj
	if okEvent {
		row = apiEvent(eventID)
	}
	if row == nil {
		c.Empty(404)
		return
	}
	result := apiEventStored(row)
	if apiAsBool(c.Query("includeDetails")) {
		result["tags"] = []any{}
	}
	c.OK(result)
}

func registerAPI3(r *Router) {
	r.Get("/api/playerevents/v1", apiHGetApiPlayereventsV1)
	r.Get("/api/playerevents/v1/all", apiHGetApiPlayereventsV1All)
	r.Get("/api/playerevents/v1/all/{playerId}", apiHGetApiPlayereventsV1AllByPlayerId)
	r.Get("/api/playerevents/v1/tagfilters", apiHGetApiPlayereventsV1Tagfilters)
	r.Get("/api/playerevents/v1/clubs", apiHGetApiPlayereventsV1Clubs)
	r.Get("/api/playerevents/v1/club/{clubId}", apiHGetApiPlayereventsV1ClubByClubId)
	r.Get("/api/playerevents/v1/room/{roomId}", apiHGetApiPlayereventsV1RoomByRoomId)
	r.Get("/api/playerevents/v1/searchlive", apiHGetApiPlayereventsV1Searchlive)
	r.Get("/api/playerevents/v1/search", apiHGetApiPlayereventsV1Search)
	r.Post("/api/playerevents/v1/bulk", apiHPostApiPlayereventsV1Bulk)
	r.Get("/api/playerevents/v1/bulk", apiHGetApiPlayereventsV1Bulk)
	r.Post("/api/playerevents/v1/respond", apiHPostApiPlayereventsV1Respond)
	r.Post("/api/playerevents/v1/bulkInvite", apiHPostApiPlayereventsV1BulkInvite)
	r.Post("/api/playerevents/v2", apiHPostApiPlayereventsV2)
	r.Post("/api/playerevents/v2/delete/{eventId}", apiHPostApiPlayereventsV2DeleteByEventId)
	r.Delete("/api/playerevents/v2/delete/{eventId}", apiHDeleteApiPlayereventsV2DeleteByEventId)
	r.Get("/api/playerevents/v2/{eventId}", apiHGetApiPlayereventsV2ByEventId)
	r.Post("/api/playerevents/v2/{eventId}", apiHPostApiPlayereventsV2ByEventId)
	r.Put("/api/playerevents/v2/{eventId}/time", apiHPutApiPlayereventsV2ByEventIdTime)
	r.Put("/api/playerevents/v2/{eventId}/accessibility", apiHPutApiPlayereventsV2ByEventIdAccessibility)
	r.Put("/api/playerevents/v2/{eventId}/tags", apiHPutApiPlayereventsV2ByEventIdTags)
	r.Put("/api/playerevents/v2/{eventId}/description", apiHPutApiPlayereventsV2ByEventIdDescription)
	r.Put("/api/playerevents/v2/{eventId}/name", apiHPutApiPlayereventsV2ByEventIdName)
	r.Get("/api/playerevents/v1/{eventId}/responses", apiHGetApiPlayereventsV1ByEventIdResponses)
	r.Get("/api/playerevents/v1/{eventId}", apiHGetApiPlayereventsV1ByEventId)
}
