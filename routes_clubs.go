package main

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Clubs service ported from routes/clubs.py, mounted under /clubs.
// Storage categories: clubs_records, clubs_members, clubs_announcements,
// clubs_homes, clubs_subscriptions.

const (
	clubCatRecords       = "clubs_records"
	clubCatMembers       = "clubs_members"
	clubCatAnnouncements = "clubs_announcements"
	clubCatHomes         = "clubs_homes"
	clubCatSubscriptions = "clubs_subscriptions"
)

const (
	clubPrivate = 0
	clubPublic  = 1

	clubOpen       = 0
	clubInviteOnly = 1
	clubAskToJoin  = 2

	clubPendingRequest = 1
	clubPendingInvite  = 2
	clubDenied         = 3
	clubMemberTier     = 10
	clubModeratorTier  = 20
	clubCoOwnerTier    = 30
	clubCreatorTier    = 100
	clubBannedTier     = -1
)

const (
	clubDefaultCategory = "Social"
	clubDefaultImage    = "DefaultImgPurple"
)

var clubClubKeys = []string{
	"ClubId", "Name", "Description", "Category", "Visibility", "Joinability",
	"AllowJuniors", "MainImageName", "ClubType", "ClubhouseRoomId",
	"CreatorAccountId", "IsRRO", "MinLevel", "State", "MemberCount",
}

var clubImageKeys = []string{
	"Id", "Type", "Accessibility", "AccessibilityLocked", "ImageName",
	"Description", "PlayerId", "TaggedPlayerIds", "RoomId", "PlayerEventId",
	"CreatedAt", "CheerCount", "CommentCount",
}

var clubPermissionKeys = []string{
	"ClubId", "Type", "ApproveMember", "BanUnban", "CreateEvent",
	"EditDetails", "EditPermissionSettings", "PostAnnouncement",
}

var clubMemberKeys = []string{"ClubMemberId", "ClubId", "AccountId", "MembershipType", "CreatedAt"}

var clubAnnouncementKeys = []string{
	"AnnouncementId", "ClubId", "AccountId", "Title", "Body", "ImageName", "Meta", "CreatedAt",
}

var clubCategoryTags = []string{"Social", "Games", "Creation", "Roleplay", "Hangout", "Events", "Other"}

// ---------------------------------------------------------------------------
// Small parsing helpers (python-exact _int/_text/_bool/_enum semantics)
// ---------------------------------------------------------------------------

// clubIntVal mirrors python int(str(value).strip()): bool -> 1/0, plain
// integer strings/ints parse, floats (3.0/3.5), float-strings, None and
// containers all fail. Second result is false on failure (python None).
func clubIntVal(v any) (int, bool) {
	switch t := v.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case float64:
		// str(3.0) == "3.0" and str(3.5) == "3.5" both fail int().
		return 0, false
	case json.Number:
		n, err := strconv.ParseInt(strings.TrimSpace(t.String()), 10, 64)
		if err != nil {
			return 0, false
		}
		return int(n), true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		if strings.Contains(s, "_") {
			// Python int() allows single underscores between digits.
			cleaned, ok := clubStripPyUnderscores(s)
			if !ok {
				return 0, false
			}
			s = cleaned
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

func clubStripPyUnderscores(s string) (string, bool) {
	start := 0
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		start = 1
	}
	if start >= len(s) {
		return "", false
	}
	prevDigit := false
	var b strings.Builder
	for i := start; i < len(s); i++ {
		ch := s[i]
		if ch == '_' {
			if !prevDigit || i+1 >= len(s) || s[i+1] < '0' || s[i+1] > '9' {
				return "", false
			}
			prevDigit = false
			continue
		}
		if ch < '0' || ch > '9' {
			return "", false
		}
		prevDigit = true
		b.WriteByte(ch)
	}
	if !prevDigit {
		return "", false
	}
	if start == 1 {
		return s[:1] + b.String(), true
	}
	return b.String(), true
}

func clubIntDef(v any, def int) int {
	if n, ok := clubIntVal(v); ok {
		return n
	}
	return def
}

// clubIntAny mirrors _int(value, default) returning the default object as-is.
func clubIntAny(v any, def any) any {
	if n, ok := clubIntVal(v); ok {
		return n
	}
	return def
}

func clubIntTruthy(v any) bool {
	n, ok := clubIntVal(v)
	return ok && n != 0
}

// clubPyStr mirrors python str() for scalars and containers (repr for elements).
func clubPyStr(v any) string {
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
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return AsStr(t)
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			if f, err := t.Float64(); err == nil {
				return AsStr(f)
			}
			return s
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return strconv.FormatInt(n, 10)
		}
		return s
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = clubPyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case Obj:
		parts := []string{}
		for _, k := range SortedKeys(t) {
			parts = append(parts, clubPyRepr(k)+": "+clubPyRepr(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return AsStr(v)
	}
}

func clubPyRepr(v any) string {
	if s, ok := v.(string); ok {
		if !strings.Contains(s, "'") {
			return "'" + s + "'"
		}
		if !strings.Contains(s, "\"") {
			return "\"" + s + "\""
		}
		return strconv.Quote(s)
	}
	return clubPyStr(v)
}

// clubText mirrors _text: default only when value is None/missing.
func clubText(v any, def string) string {
	if v == nil {
		return def
	}
	return clubPyStr(v)
}

func clubBool(v any) bool { return clubBoolDef(v, false) }

func clubBoolDef(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	text := Casefold(strings.TrimSpace(clubText(v, "")))
	switch text {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off", "":
		return false
	}
	return def
}

func clubEnum(v any, names map[string]int, def any) any {
	if n, ok := clubIntVal(v); ok {
		return n
	}
	key := Casefold(strings.TrimSpace(clubText(v, "")))
	if n, ok := names[key]; ok {
		return n
	}
	return def
}

func clubNowISO() string { return IsoNoMicro(NowUTC()) }

func clubTrunc40(s string) string {
	r := []rune(s)
	if len(r) > 40 {
		return string(r[:40])
	}
	return s
}

func clubReq(rec Obj, key string) any {
	v, ok := rec[key]
	if !ok {
		// Python club[key] raises KeyError -> 500 via panic recovery.
		panic("club KeyError: " + key)
	}
	return v
}

// ---------------------------------------------------------------------------
// Form handling (python _form: form/multipart, then parse_qs keep_blank,
// then defensive JSON — in that exact order)
// ---------------------------------------------------------------------------

func clubHexVal(ch byte) (byte, bool) {
	switch {
	case ch >= '0' && ch <= '9':
		return ch - '0', true
	case ch >= 'a' && ch <= 'f':
		return ch - 'a' + 10, true
	case ch >= 'A' && ch <= 'F':
		return ch - 'A' + 10, true
	}
	return 0, false
}

func clubUnquotePlus(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := clubHexVal(s[i+1])
			lo, ok2 := clubHexVal(s[i+2])
			if ok1 && ok2 {
				b = append(b, hi<<4|lo)
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return strings.ToValidUTF8(string(b), "�")
}

// clubParseQSKeepBlank mirrors urllib.parse.parse_qs(text, keep_blank_values=True):
// split on '&' only, empty segments skipped, name without '=' kept with "".
func clubParseQSKeepBlank(text string) map[string][]string {
	out := map[string][]string{}
	if text == "" {
		return out
	}
	for _, part := range strings.Split(text, "&") {
		if part == "" {
			continue
		}
		name, val, _ := strings.Cut(part, "=")
		name = clubUnquotePlus(name)
		val = clubUnquotePlus(val)
		out[name] = append(out[name], val)
	}
	return out
}

func clubFormFields(c *Ctx) map[string][]string {
	fields := map[string][]string{}
	ct := c.R.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		for _, u := range c.AllUploads() {
			val := string(u.Data)
			if u.Filename != "" {
				val = u.Filename
			}
			fields[u.Name] = append(fields[u.Name], val)
		}
		if len(fields) > 0 {
			return fields
		}
	} else if strings.Contains(ct, "application/x-www-form-urlencoded") {
		text := strings.ToValidUTF8(string(c.Body()), "�")
		parsed := clubParseQSKeepBlank(text)
		if len(parsed) > 0 {
			return parsed
		}
	}

	raw := c.Body()
	text := strings.ToValidUTF8(string(raw), "�")
	if strings.TrimSpace(text) == "" {
		return fields
	}
	parsed := clubParseQSKeepBlank(text)
	if len(parsed) > 0 {
		return parsed
	}
	// Defensive JSON branch (python: only reached when parse_qs is empty).
	v, err := DecodeJSONBytes([]byte(text))
	if err != nil {
		return fields
	}
	if obj, ok := v.(Obj); ok {
		for key, value := range obj {
			if arr, isArr := value.([]any); isArr {
				items := make([]string, len(arr))
				for i, item := range arr {
					items[i] = clubText(item, "")
				}
				fields[key] = items
			} else {
				fields[key] = []string{clubText(value, "")}
			}
		}
	}
	return fields
}

func clubFormValues(fields map[string][]string, name string) []string {
	if direct, ok := fields[name]; ok {
		return direct
	}
	target := Casefold(name)
	for key, values := range fields {
		if Casefold(key) == target {
			return values
		}
	}
	return []string{}
}

func clubFormField(fields map[string][]string, names ...string) (string, bool) {
	for _, name := range names {
		values := clubFormValues(fields, name)
		if len(values) > 0 {
			return values[0], true
		}
	}
	return "", false
}

func clubFormFieldAny(fields map[string][]string, names ...string) any {
	if s, ok := clubFormField(fields, names...); ok {
		return s
	}
	return nil
}

func clubFormOne(fields map[string][]string, names ...string) string {
	return clubFormOneDef(fields, "", names...)
}

func clubFormOneDef(fields map[string][]string, def string, names ...string) string {
	if s, ok := clubFormField(fields, names...); ok {
		return s
	}
	return def
}

func clubAccountExists(accountID int) bool {
	return ReadRecord("accounts", accountID) != nil
}

func clubAccountName(accountID int) string {
	account := ReadRecord("accounts", accountID)
	if account == nil {
		account = Obj{}
	}
	for _, key := range []string{"displayName", "username", "display_name"} {
		if name, ok := account[key].(string); ok && strings.TrimSpace(name) != "" {
			return clubTrunc40(name)
		}
	}
	return clubTrunc40("Player " + strconv.Itoa(accountID))
}

// ---------------------------------------------------------------------------
// Record helpers
// ---------------------------------------------------------------------------

func clubIsPyInt(v any) bool {
	switch t := v.(type) {
	case bool:
		return true // isinstance(True, int) is True in python
	case int, int64, uint64:
		return true
	case float64:
		return false
	case json.Number:
		_, err := strconv.ParseInt(t.String(), 10, 64)
		return err == nil
	default:
		return false
	}
}

func clubRecord(clubID int) Obj {
	rec := ReadRecord(clubCatRecords, clubID)
	if rec == nil {
		return nil
	}
	return rec
}

func clubSaveClub(club Obj) {
	WriteRecord(clubCatRecords, club["ClubId"], club)
}

func clubAllClubs() []Obj {
	out := []Obj{}
	for _, rec := range IterRecords(clubCatRecords) {
		if clubIsPyInt(rec["ClubId"]) {
			out = append(out, rec)
		}
	}
	return out
}

func clubMembersList(clubID int) []Obj {
	out := []Obj{}
	for _, rec := range IterRecords(clubCatMembers) {
		if n, ok := clubIntVal(rec["ClubId"]); ok && n == clubID {
			out = append(out, rec)
		}
	}
	return out
}

func clubMemberKey(clubID int, second int) string {
	return strconv.Itoa(clubID) + "__" + strconv.Itoa(second)
}

func clubMembership(clubID int, accountID int) Obj {
	rec := ReadRecord(clubCatMembers, clubMemberKey(clubID, accountID))
	if rec == nil {
		return nil
	}
	return rec
}

func clubNextMemberID() int {
	rows := IterRecords(clubCatMembers)
	if len(rows) == 0 {
		return 1
	}
	maxID := clubIntDef(rows[0]["ClubMemberId"], 0)
	for _, row := range rows[1:] {
		if v := clubIntDef(row["ClubMemberId"], 0); v > maxID {
			maxID = v
		}
	}
	return maxID + 1
}

func clubSetMembership(clubID int, accountID int, membershipType int) Obj {
	key := clubMemberKey(clubID, accountID)
	if existing := clubMembership(clubID, accountID); existing != nil {
		existing["MembershipType"] = membershipType
		WriteRecord(clubCatMembers, key, existing)
		return existing
	}
	row := Obj{
		"ClubMemberId":   clubNextMemberID(),
		"ClubId":         clubID,
		"AccountId":      accountID,
		"MembershipType": membershipType,
		"CreatedAt":      clubNowISO(),
	}
	WriteRecord(clubCatMembers, key, row)
	return row
}

func clubRemoveMembership(clubID int, accountID int) {
	if row := clubMembership(clubID, accountID); row != nil {
		if n, ok := clubIntVal(row["MembershipType"]); ok && n == clubBannedTier {
			return // leaving never clears a ban
		}
	}
	DeleteRecord(clubCatMembers, clubMemberKey(clubID, accountID))
}

func clubMemberType(club Obj, accountID *int) int {
	if accountID == nil {
		return 0
	}
	row := clubMembership(clubIntDef(club["ClubId"], 0), *accountID)
	if row != nil {
		return clubIntDef(row["MembershipType"], 0)
	}
	if n, ok := clubIntVal(club["CreatorAccountId"]); ok && n == *accountID {
		return clubCreatorTier
	}
	return 0
}

func clubMemberCount(clubID int) int {
	count := 0
	for _, row := range clubMembersList(clubID) {
		if clubIntDef(row["MembershipType"], 0) >= clubMemberTier {
			count++
		}
	}
	return count
}

func clubCanEdit(club Obj, accountID int) bool {
	return clubMemberType(club, &accountID) >= clubCoOwnerTier
}

func clubIsCreator(club Obj, accountID int) bool {
	n, ok := clubIntVal(club["CreatorAccountId"])
	return ok && n == accountID
}

// ---------------------------------------------------------------------------
// Response projections
// ---------------------------------------------------------------------------

func clubDTO(club Obj) Obj {
	clubID := clubIntDef(club["ClubId"], 0)
	var visibility any = clubPublic
	if n, ok := clubIntVal(club["Visibility"]); ok {
		visibility = n
	}
	var joinability any = clubOpen
	if n, ok := clubIntVal(club["Joinability"]); ok {
		joinability = n
	}
	var clubhouse any
	if n, ok := clubIntVal(club["ClubhouseRoomId"]); ok {
		clubhouse = n
	}
	return Obj{
		"ClubId":           clubID,
		"Name":             clubText(club["Name"], ""),
		"Description":      clubText(club["Description"], ""),
		"Category":         clubText(club["Category"], clubDefaultCategory),
		"Visibility":       visibility,
		"Joinability":      joinability,
		"AllowJuniors":     clubBool(club["AllowJuniors"]),
		"MainImageName":    clubText(club["MainImageName"], clubDefaultImage),
		"ClubType":         clubIntDef(club["ClubType"], 0),
		"ClubhouseRoomId":  clubhouse,
		"CreatorAccountId": clubIntDef(club["CreatorAccountId"], 0),
		"IsRRO":            clubBool(club["IsRRO"]),
		"MinLevel":         clubIntDef(club["MinLevel"], 0),
		"State":            clubIntDef(club["State"], 0),
		"MemberCount":      clubMemberCount(clubID),
	}
}

func clubImageDTO(image Obj) Obj {
	tags := []any{}
	if arr, ok := image["TaggedPlayerIds"].([]any); ok {
		for _, tag := range arr {
			tags = append(tags, clubIntDef(tag, 0))
		}
	}
	var description any
	if s, ok := image["Description"].(string); ok {
		description = s
	}
	var roomID any
	if n, ok := clubIntVal(image["RoomId"]); ok {
		roomID = n
	}
	var eventID any
	if n, ok := clubIntVal(image["PlayerEventId"]); ok {
		eventID = n
	}
	return Obj{
		"Id":                  clubIntDef(image["Id"], 0),
		"Type":                clubIntDef(image["Type"], 0),
		"Accessibility":       clubIntDef(image["Accessibility"], 0),
		"AccessibilityLocked": clubBool(image["AccessibilityLocked"]),
		"ImageName":           clubText(image["ImageName"], ""),
		"Description":         description,
		"PlayerId":            clubIntDef(image["PlayerId"], 0),
		"TaggedPlayerIds":     tags,
		"RoomId":              roomID,
		"PlayerEventId":       eventID,
		"CreatedAt":           clubText(image["CreatedAt"], ""),
		"CheerCount":          clubIntDef(image["CheerCount"], 0),
		"CommentCount":        clubIntDef(image["CommentCount"], 0),
	}
}

func clubPermissions(clubID int, tier int) Obj {
	return Obj{
		"ClubId":                 clubID,
		"Type":                   tier,
		"ApproveMember":          tier >= clubCoOwnerTier,
		"BanUnban":               tier >= clubCoOwnerTier,
		"CreateEvent":            tier >= clubMemberTier,
		"EditDetails":            tier >= clubCoOwnerTier,
		"EditPermissionSettings": tier >= clubCoOwnerTier,
		"PostAnnouncement":       tier >= clubModeratorTier,
	}
}

func clubDetails(club Obj, accountID *int) Obj {
	clubID := clubIntDef(club["ClubId"], 0)
	images := []any{}
	if arr, ok := club["AdditionalImages"].([]any); ok {
		for _, image := range arr {
			if img, isObj := image.(Obj); isObj {
				images = append(images, clubImageDTO(img))
			}
		}
	}
	tags := []any{}
	if arr, ok := club["CustomTags"].([]any); ok {
		for _, tag := range arr {
			tags = append(tags, clubText(tag, ""))
		}
	}
	return Obj{
		"AdditionalImages":     images,
		"Club":                 clubDTO(club),
		"ClubId":               clubID,
		"CoownerPermissions":   clubPermissions(clubID, clubCoOwnerTier),
		"CustomTags":           tags,
		"MemberPermissions":    clubPermissions(clubID, clubMemberTier),
		"ModeratorPermissions": clubPermissions(clubID, clubModeratorTier),
		"MyMembershipType":     clubMemberType(club, accountID),
	}
}

func clubEnvelope(value any, success bool, errStr string) Obj {
	return Obj{"error": errStr, "success": success, "value": value}
}

func clubWriteFailed(c *Ctx, errStr string) {
	c.JSON(403, clubEnvelope(nil, false, errStr))
}

func clubWriteBadRequest(c *Ctx, errStr string) {
	c.JSON(400, clubEnvelope(nil, false, errStr))
}

func clubWriteNotFound(c *Ctx) { c.Empty(404) }

func clubMemberDTO(row Obj) Obj {
	out := Obj{}
	for _, key := range clubMemberKeys {
		out[key] = row[key]
	}
	return out
}

func clubAnnouncementDTO(row Obj) Obj {
	out := Obj{}
	for _, key := range clubAnnouncementKeys {
		out[key] = row[key]
	}
	return out
}

func clubAnnouncementsList(clubID int) []Obj {
	rows := []Obj{}
	for _, row := range IterRecords(clubCatAnnouncements) {
		if n, ok := clubIntVal(row["ClubId"]); ok && n == clubID {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return clubIntDef(rows[i]["AnnouncementId"], 0) > clubIntDef(rows[j]["AnnouncementId"], 0)
	})
	return rows
}

func clubBoard(clubID int) Obj {
	rows := clubAnnouncementsList(clubID)
	announcements := []any{}
	for _, row := range rows {
		announcements = append(announcements, clubAnnouncementDTO(row))
	}
	var lastID any
	if len(rows) > 0 {
		if n, ok := clubIntVal(rows[0]["AnnouncementId"]); ok {
			lastID = n
		}
	}
	return Obj{
		"Announcements":          announcements,
		"ClubId":                 clubID,
		"LastAnnouncementId":     lastID,
		"LastReadAnnouncementId": 0,
	}
}

func clubAnnouncementResult(success bool, errVal any) Obj {
	return Obj{"Success": success, "Error": errVal, "error_id": nil}
}

// ---------------------------------------------------------------------------
// Subscriptions
// ---------------------------------------------------------------------------

func clubSubscriptionRecord(creatorID int) Obj {
	rec := ReadRecord(clubCatSubscriptions, creatorID)
	if rec == nil {
		return nil
	}
	return rec
}

func clubSubscription(creatorID int) Obj {
	if existing := clubSubscriptionRecord(creatorID); existing != nil {
		return existing
	}
	if !clubAccountExists(creatorID) {
		return nil
	}
	clubID := NextNumericID1(clubCatRecords)
	club := Obj{
		"ClubId":           clubID,
		"Name":             clubAccountName(creatorID),
		"Description":      "",
		"Category":         clubDefaultCategory,
		"Visibility":       clubPrivate,
		"Joinability":      clubInviteOnly,
		"AllowJuniors":     false,
		"MainImageName":    clubDefaultImage,
		"ClubType":         1,
		"ClubhouseRoomId":  nil,
		"CreatorAccountId": creatorID,
		"IsRRO":            false,
		"MinLevel":         0,
		"State":            0,
		"MemberCount":      1,
		"CustomTags":       []any{},
		"AdditionalImages": []any{},
		"CreatedAt":        clubNowISO(),
	}
	clubSaveClub(club)
	clubSetMembership(clubID, creatorID, clubCreatorTier)
	record := Obj{"AccountId": creatorID, "ClubId": clubID, "CreatedAt": clubNowISO()}
	WriteRecord(clubCatSubscriptions, creatorID, record)
	return record
}

func clubSubscriberCount(clubID int, creatorID int) int {
	count := 0
	for _, row := range clubMembersList(clubID) {
		if n, ok := clubIntVal(row["AccountId"]); ok && n == creatorID {
			continue
		}
		if clubIntDef(row["MembershipType"], 0) >= clubMemberTier {
			count++
		}
	}
	return count
}

// ---------------------------------------------------------------------------
// Registration (python definition order)
// ---------------------------------------------------------------------------

func registerClubs(r *Router) {
	r.Get("/subscription/mine/member", clubGetSubscriptionMineMember)
	r.Get("/subscription/details/{accountId:int}", clubGetSubscriptionDetailsByAccountId)
	r.Get("/subscription/details/{subscription}", clubGetSubscriptionDetailsBySubscription)
	r.Get("/subscription/subscriberCount/{accountId:int}", clubGetSubscriptionSubscriberCountByAccountId)
	r.Post("/subscription/{accountId:int}", clubPostSubscriptionByAccountId)
	r.Get("/announcements/v2/mine/unread", clubGetAnnouncementsV2MineUnread)
	r.Get("/announcements/v2/subscription/mine/unread", clubGetAnnouncementsV2SubscriptionMineUnread)
	r.Get("/announcements/club/{clubId:int}", clubGetAnnouncementsClubByClubId)
	r.Post("/announcements/club/{clubId:int}", clubPostAnnouncementsClubByClubId)
	r.Delete("/announcements/club/{clubId:int}/{announcementId:int}", clubDeleteAnnouncementsClubByClubIdByAnnouncementId)
	r.Get("/club/home/me", clubGetClubHomeMe)
	r.Put("/club/home/me", clubPutClubHomeMe)
	r.Delete("/club/home/me", clubDeleteClubHomeMe)
	r.Get("/club/mine/member", clubGetClubMineMember)
	r.Get("/club/mine/created", clubGetClubMineCreated)
	r.Get("/account/{accountId:int}/clubs", clubGetAccountByAccountIdClubs)
	r.Get("/club/account/{accountId:int}/created", clubGetClubAccountByAccountIdCreated)
	r.Get("/club/search", clubGetClubSearch)
	r.Get("/club/categoryTags", clubGetClubCategoryTags)
	r.Post("/club/create", clubPostClubCreate)
	r.Put("/club/{clubId:int}/modifydetails", clubPutClubByClubIdModifydetails)
	r.Put("/club/{clubId:int}/modify", clubPutClubByClubIdModify)
	r.Get("/club/{clubId:int}/details", clubGetClubByClubIdDetails)
	r.Get("/club/{clubId:int}/hasDisabledClubChat", clubGetClubByClubIdHasDisabledClubChat)
	r.Get("/club/{clubId:int}/members", clubGetClubByClubIdMembers)
	r.Put("/club/{clubId:int}/minlevel", clubPutClubByClubIdMinlevel)
	r.Put("/club/{clubId:int}/clubhouse", clubPutClubByClubIdClubhouse)
	r.Delete("/club/{clubId:int}/clubhouse", clubDeleteClubByClubIdClubhouse)
	r.Get("/club/{clubId:int}/mainimage", clubGetClubByClubIdMainimage)
	r.Put("/club/{clubId:int}/mainimage", clubPutClubByClubIdMainimage)
	r.Put("/club/{clubId:int}/additionalimage/{index:int}", clubPutClubByClubIdAdditionalimageByIndex)
	r.Delete("/club/{clubId:int}/additionalimage/{index:int}", clubDeleteClubByClubIdAdditionalimageByIndex)
	r.Get("/club/{clubId:int}", clubGetClubByClubId)
	r.Delete("/club/{clubId:int}", clubDeleteClubByClubId)
	r.Put("/club/{clubId:int}/members/requesttojoin", clubPutClubByClubIdMembersRequesttojoin)
	r.Put("/club/{clubId:int}/members/invite", clubPutClubByClubIdMembersInvite)
	r.Post("/club/{clubId:int}/members/leave", clubPostClubByClubIdMembersLeave)
	r.Post("/club/{clubId:int}/join", clubPostClubByClubIdJoin)
	r.Post("/club/{clubId:int}/leave", clubPostClubByClubIdLeave)
}

// ---------------------------------------------------------------------------
// Subscription handlers
// ---------------------------------------------------------------------------

func clubGetSubscriptionMineMember(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.OK([]any{})
		return
	}
	rows := IterRecords(clubCatMembers)
	sort.SliceStable(rows, func(i, j int) bool {
		return clubText(rows[i]["CreatedAt"], "") < clubText(rows[j]["CreatedAt"], "")
	})
	result := []any{}
	for _, row := range rows {
		clubID, okClub := clubIntVal(row["ClubId"])
		if !okClub {
			continue
		}
		if n, okAcc := clubIntVal(row["AccountId"]); !okAcc || n != accountID {
			continue
		}
		if clubIntDef(row["MembershipType"], 0) < clubMemberTier {
			continue
		}
		club := clubRecord(clubID)
		if club == nil {
			continue
		}
		if n, okType := clubIntVal(club["ClubType"]); !okType || n != 1 {
			continue
		}
		creator := clubIntDef(club["CreatorAccountId"], 0)
		result = append(result, Obj{
			"AccountId":       creator,
			"ClubId":          clubID,
			"SubscriberCount": clubSubscriberCount(clubID, creator),
		})
	}
	c.OK(result)
}

func clubGetSubscriptionDetailsByAccountId(c *Ctx) {
	accountID := c.ParamInt("accountId")
	subscription := clubSubscription(accountID)
	if subscription == nil {
		c.OK(Obj{"accountId": accountID, "clubId": 0, "subscriberCount": 0})
		return
	}
	clubID := clubIntDef(subscription["ClubId"], 0)
	c.OK(Obj{
		"accountId":       accountID,
		"clubId":          clubID,
		"subscriberCount": clubSubscriberCount(clubID, accountID),
	})
}

func clubGetSubscriptionDetailsBySubscription(c *Ctx) {
	c.OK(Obj{})
}

func clubGetSubscriptionSubscriberCountByAccountId(c *Ctx) {
	accountID := c.ParamInt("accountId")
	subscription := clubSubscriptionRecord(accountID)
	if subscription == nil {
		c.OK(0)
		return
	}
	c.OK(clubSubscriberCount(clubIntDef(subscription["ClubId"], 0), accountID))
}

func clubPostSubscriptionByAccountId(c *Ctx) {
	caller, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	accountID := c.ParamInt("accountId")
	if caller == accountID {
		c.JSON(400, Obj{"value": nil, "success": false, "errorId": nil, "error": "Own subscription"})
		return
	}
	if !clubAccountExists(accountID) {
		clubWriteNotFound(c)
		return
	}
	subscription := clubSubscription(accountID)
	if subscription == nil {
		clubWriteNotFound(c)
		return
	}
	clubID := clubIntDef(subscription["ClubId"], 0)
	existing := clubMembership(clubID, caller)
	if existing != nil {
		if n, parsed := clubIntVal(existing["MembershipType"]); parsed && n == clubBannedTier {
			c.JSON(400, Obj{"value": nil, "success": false, "errorId": nil, "error": "Banned"})
			return
		}
	}
	if existing == nil {
		existing = clubSetMembership(clubID, caller, clubMemberTier)
	}
	Notify("ClubSubscribed", []int{caller}, Obj{"ClubId": clubID, "AccountId": accountID})
	c.OK(Obj{
		"value":   clubIntDef(existing["ClubMemberId"], 0),
		"success": true,
		"errorId": nil,
		"error":   nil,
	})
}

// ---------------------------------------------------------------------------
// Announcement handlers
// ---------------------------------------------------------------------------

func clubGetAnnouncementsV2MineUnread(c *Ctx) {
	c.OK([]any{})
}

func clubGetAnnouncementsV2SubscriptionMineUnread(c *Ctx) {
	// sendAnnouncements query param is optional and ignored in python.
	c.OK([]any{})
}

func clubGetAnnouncementsClubByClubId(c *Ctx) {
	c.OK(clubEnvelope(clubBoard(c.ParamInt("clubId")), true, ""))
}

func clubPostAnnouncementsClubByClubId(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to post announcements")
		return
	}
	fields := clubFormFields(c)
	nextID := 1
	if rows := IterRecords(clubCatAnnouncements); len(rows) > 0 {
		maxID := clubIntDef(rows[0]["AnnouncementId"], 0)
		for _, row := range rows[1:] {
			if v := clubIntDef(row["AnnouncementId"], 0); v > maxID {
				maxID = v
			}
		}
		nextID = maxID + 1
	}
	row := Obj{
		"AnnouncementId": nextID,
		"ClubId":         clubID,
		"AccountId":      accountID,
		"Title":          clubFormOne(fields, "title", "Title"),
		"Body":           clubFormOne(fields, "body", "Body"),
		"ImageName":      clubFormOne(fields, "imageName", "ImageName"),
		"Meta":           clubFormOne(fields, "meta", "Meta"),
		"CreatedAt":      clubNowISO(),
	}
	WriteRecord(clubCatAnnouncements, clubMemberKey(clubID, nextID), row)
	recipients := []int{}
	for _, member := range clubMembersList(clubID) {
		if clubIntDef(member["MembershipType"], 0) >= clubMemberTier {
			recipients = append(recipients, clubIntDef(member["AccountId"], 0))
		}
	}
	Notify("ClubAnnouncement", recipients, Obj{"ClubId": clubID, "AnnouncementId": nextID})
	c.OK(clubEnvelope(nextID, true, ""))
}

func clubDeleteAnnouncementsClubByClubIdByAnnouncementId(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	announcementID := c.ParamInt("announcementId")
	club := clubRecord(clubID)
	if club == nil {
		c.JSON(404, clubAnnouncementResult(false, "No club"))
		return
	}
	if !clubIsCreator(club, accountID) {
		c.JSON(403, clubAnnouncementResult(false, "Not owner"))
		return
	}
	key := clubMemberKey(clubID, announcementID)
	if ReadRecord(clubCatAnnouncements, key) == nil {
		c.JSON(404, clubAnnouncementResult(false, "No announcement"))
		return
	}
	DeleteRecord(clubCatAnnouncements, key)
	c.OK(clubAnnouncementResult(true, nil))
}

// ---------------------------------------------------------------------------
// Home club handlers
// ---------------------------------------------------------------------------

func clubGetClubHomeMe(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	home := ReadRecord(clubCatHomes, accountID)
	if home == nil {
		clubWriteNotFound(c)
		return
	}
	clubID, okClub := clubIntVal(home["ClubId"])
	if !okClub {
		clubWriteNotFound(c)
		return
	}
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if _, okHouse := clubIntVal(club["ClubhouseRoomId"]); !okHouse {
		clubWriteNotFound(c)
		return
	}
	c.OK(clubDTO(club))
}

func clubPutClubHomeMe(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := clubFormFields(c)
	clubID, okClub := clubIntVal(clubFormOne(fields, "clubId", "ClubId"))
	if !okClub {
		clubWriteBadRequest(c, "Invalid club id")
		return
	}
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if clubMemberType(club, &accountID) < clubMemberTier {
		clubWriteFailed(c, "Not a member")
		return
	}
	WriteRecord(clubCatHomes, accountID, Obj{"AccountId": accountID, "ClubId": clubID})
	c.OK(clubEnvelope(clubDTO(club), true, ""))
}

func clubDeleteClubHomeMe(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	DeleteRecord(clubCatHomes, accountID)
	c.OK(clubEnvelope(nil, true, ""))
}

// ---------------------------------------------------------------------------
// My clubs / lists / search handlers
// ---------------------------------------------------------------------------

func clubGetClubMineMember(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.OK([]any{})
		return
	}
	rows := []Obj{}
	for _, row := range IterRecords(clubCatMembers) {
		if n, parsed := clubIntVal(row["AccountId"]); !parsed || n != accountID {
			continue
		}
		if clubIntDef(row["MembershipType"], 0) < clubMemberTier {
			continue
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ti := clubText(rows[i]["CreatedAt"], "")
		tj := clubText(rows[j]["CreatedAt"], "")
		if ti != tj {
			return ti < tj
		}
		return clubIntDef(rows[i]["ClubMemberId"], 0) < clubIntDef(rows[j]["ClubMemberId"], 0)
	})
	result := []any{}
	for _, row := range rows {
		if club := clubRecord(clubIntDef(row["ClubId"], 0)); club != nil {
			result = append(result, clubDTO(club))
		}
	}
	c.OK(result)
}

func clubGetClubMineCreated(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.OK([]any{})
		return
	}
	clubs := []Obj{}
	for _, club := range clubAllClubs() {
		if n, parsed := clubIntVal(club["CreatorAccountId"]); parsed && n == accountID {
			clubs = append(clubs, club)
		}
	}
	sort.SliceStable(clubs, func(i, j int) bool {
		ti := clubText(clubs[i]["CreatedAt"], "")
		tj := clubText(clubs[j]["CreatedAt"], "")
		if ti != tj {
			return ti < tj
		}
		return clubIntDef(clubs[i]["ClubId"], 0) < clubIntDef(clubs[j]["ClubId"], 0)
	})
	result := []any{}
	for _, club := range clubs {
		result = append(result, clubDTO(club))
	}
	c.OK(result)
}

func clubGetAccountByAccountIdClubs(c *Ctx) {
	accountID := c.ParamInt("accountId")
	visible := []Obj{}
	for _, row := range IterRecords(clubCatMembers) {
		if n, parsed := clubIntVal(row["AccountId"]); !parsed || n != accountID {
			continue
		}
		if clubIntDef(row["MembershipType"], 0) < clubMemberTier {
			continue
		}
		club := clubRecord(clubIntDef(row["ClubId"], 0))
		if club == nil {
			continue
		}
		if n, parsed := clubIntVal(club["Visibility"]); !parsed || n != clubPublic {
			continue
		}
		if clubIntTruthy(club["ClubType"]) {
			continue
		}
		visible = append(visible, club)
	}
	sort.SliceStable(visible, func(i, j int) bool {
		ti := clubText(visible[i]["CreatedAt"], "")
		tj := clubText(visible[j]["CreatedAt"], "")
		if ti != tj {
			return ti < tj
		}
		return clubIntDef(visible[i]["ClubId"], 0) < clubIntDef(visible[j]["ClubId"], 0)
	})
	result := []any{}
	for _, club := range visible {
		result = append(result, clubDTO(club))
	}
	c.OK(result)
}

func clubGetClubAccountByAccountIdCreated(c *Ctx) {
	accountID := c.ParamInt("accountId")
	clubs := []Obj{}
	for _, club := range clubAllClubs() {
		if n, parsed := clubIntVal(club["CreatorAccountId"]); !parsed || n != accountID {
			continue
		}
		if n, parsed := clubIntVal(club["Visibility"]); !parsed || n != clubPublic {
			continue
		}
		if clubIntTruthy(club["ClubType"]) {
			continue
		}
		clubs = append(clubs, club)
	}
	sort.SliceStable(clubs, func(i, j int) bool {
		ti := clubText(clubs[i]["CreatedAt"], "")
		tj := clubText(clubs[j]["CreatedAt"], "")
		if ti != tj {
			return ti < tj
		}
		return clubIntDef(clubs[i]["ClubId"], 0) < clubIntDef(clubs[j]["ClubId"], 0)
	})
	result := []any{}
	for _, club := range clubs {
		dto := clubDTO(club)
		dto["ClubChatEnabled"] = true
		result = append(result, dto)
	}
	c.OK(result)
}

func clubGetClubSearch(c *Ctx) {
	category := c.Query("category")
	query := c.Query("query")
	sortParam := Casefold(clubText(c.Query("sort"), ""))
	// _text(None) == "" in python; Query returns "" when absent, same result.
	count := clubIntDef(c.Query("count"), 50)
	if count < 1 {
		count = 50
	}
	if count > 100 {
		count = 100
	}

	matches := []Obj{}
	for _, club := range clubAllClubs() {
		if clubIntTruthy(club["ClubType"]) {
			continue
		}
		if category != "" && !strings.Contains(Casefold(clubText(club["Category"], "")), Casefold(category)) {
			continue
		}
		if query != "" {
			haystack := Casefold(strings.Join([]string{
				clubText(club["Name"], ""),
				clubText(club["Description"], ""),
				clubText(club["Category"], ""),
			}, " "))
			if !strings.Contains(haystack, Casefold(query)) {
				continue
			}
		}
		matches = append(matches, club)
	}

	if strings.Contains(sortParam, "member") {
		sort.SliceStable(matches, func(i, j int) bool {
			return clubMemberCount(clubIntDef(matches[i]["ClubId"], 0)) > clubMemberCount(clubIntDef(matches[j]["ClubId"], 0))
		})
	} else if strings.Contains(sortParam, "name") || strings.Contains(sortParam, "alpha") {
		sort.SliceStable(matches, func(i, j int) bool {
			return Casefold(clubText(matches[i]["Name"], "")) < Casefold(clubText(matches[j]["Name"], ""))
		})
	} else if strings.Contains(sortParam, "new") || strings.Contains(sortParam, "recent") {
		sort.SliceStable(matches, func(i, j int) bool {
			return clubIntDef(matches[i]["ClubId"], 0) > clubIntDef(matches[j]["ClubId"], 0)
		})
	} else {
		sort.SliceStable(matches, func(i, j int) bool {
			return clubIntDef(matches[i]["ClubId"], 0) < clubIntDef(matches[j]["ClubId"], 0)
		})
	}

	clubs := []any{}
	showCount := count
	if showCount > len(matches) {
		showCount = len(matches)
	}
	for _, club := range matches[:showCount] {
		clubs = append(clubs, clubDTO(club))
	}
	c.OK(Obj{
		"Clubs":             clubs,
		"ContinuationToken": nil,
		"TotalClubs":        len(matches),
	})
}

func clubGetClubCategoryTags(c *Ctx) {
	result := make([]any, len(clubCategoryTags))
	for i, tag := range clubCategoryTags {
		result[i] = tag
	}
	c.OK(result)
}

// ---------------------------------------------------------------------------
// Club create / edits
// ---------------------------------------------------------------------------

func clubNewClub(creatorID int, fields map[string][]string, clubType int) Obj {
	clubID := NextNumericID1(clubCatRecords)
	category := clubFormOneDef(fields, clubDefaultCategory, "category", "Category")
	if category == "" {
		category = clubDefaultCategory
	}
	mainImage := clubFormOneDef(fields, clubDefaultImage, "mainImageName", "MainImageName")
	if mainImage == "" {
		mainImage = clubDefaultImage
	}
	visibilityNames := map[string]int{"private": clubPrivate, "public": clubPublic}
	joinabilityNames := map[string]int{
		"open": clubOpen, "inviteonly": clubInviteOnly,
		"invite": clubInviteOnly, "asktojoin": clubAskToJoin,
	}
	customTags := []any{}
	for _, tag := range clubFormValues(fields, "customTags") {
		if tag != "" {
			customTags = append(customTags, tag)
		}
	}
	club := Obj{
		"ClubId":           clubID,
		"Name":             clubTrunc40(clubFormOneDef(fields, "My Club", "name", "Name")),
		"Description":      clubFormOne(fields, "description", "Description"),
		"Category":         category,
		"Visibility":       clubEnum(clubFormFieldAny(fields, "visibility", "Visibility"), visibilityNames, clubPublic),
		"Joinability":      clubEnum(clubFormFieldAny(fields, "joinability", "Joinability"), joinabilityNames, clubOpen),
		"AllowJuniors":     clubBool(clubFormFieldAny(fields, "allowJuniors", "AllowJuniors")),
		"MainImageName":    mainImage,
		"ClubType":         clubType,
		"ClubhouseRoomId":  nil,
		"CreatorAccountId": creatorID,
		"IsRRO":            false,
		"MinLevel":         clubIntDef(clubFormFieldAny(fields, "minLevel", "MinLevel"), 0),
		"State":            0,
		"MemberCount":      1,
		"CustomTags":       customTags,
		"AdditionalImages": []any{},
		"CreatedAt":        clubNowISO(),
	}
	clubSaveClub(club)
	clubSetMembership(clubID, creatorID, clubCreatorTier)
	return club
}

func clubPostClubCreate(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := clubFormFields(c)
	club := clubNewClub(accountID, fields, 0)
	Notify("ClubCreated", []int{accountID}, Obj{"ClubId": club["ClubId"]})
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubApplyChanges(club Obj, fields map[string][]string) Obj {
	textPairs := []struct{ name, key string }{
		{"name", "Name"},
		{"description", "Description"},
		{"category", "Category"},
		{"mainImageName", "MainImageName"},
	}
	for _, pair := range textPairs {
		if value, found := clubFormField(fields, pair.name, pair.key); found && value != "" {
			if pair.key == "Name" {
				club[pair.key] = clubTrunc40(value)
			} else {
				club[pair.key] = value
			}
		}
	}
	if value, found := clubFormField(fields, "visibility", "Visibility"); found {
		club["Visibility"] = clubEnum(value, map[string]int{"private": clubPrivate, "public": clubPublic}, clubReq(club, "Visibility"))
	}
	if value, found := clubFormField(fields, "joinability", "Joinability"); found {
		names := map[string]int{
			"open": clubOpen, "inviteonly": clubInviteOnly,
			"invite": clubInviteOnly, "asktojoin": clubAskToJoin,
		}
		club["Joinability"] = clubEnum(value, names, clubReq(club, "Joinability"))
	}
	if value, found := clubFormField(fields, "allowJuniors", "AllowJuniors"); found {
		club["AllowJuniors"] = clubBool(value)
	}
	if value, found := clubFormField(fields, "minLevel", "MinLevel"); found {
		res := clubIntAny(value, clubReq(club, "MinLevel"))
		if !Truthy(res) {
			res = 0
		}
		club["MinLevel"] = res
	}
	if tags := clubFormValues(fields, "customTags"); len(tags) > 0 {
		filtered := []any{}
		for _, tag := range tags {
			if tag != "" {
				filtered = append(filtered, tag)
			}
		}
		club["CustomTags"] = filtered
	}
	return club
}

func clubEditClub(c *Ctx, clubID int, detailsOnly bool) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to edit club")
		return
	}
	fields := clubFormFields(c)
	if detailsOnly {
		club = clubApplyChanges(club, fields)
	} else {
		club["MinLevel"] = clubIntDef(clubFormFieldAny(fields, "minLevel", "MinLevel"), 0)
	}
	clubSaveClub(club)
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubPutClubByClubIdModifydetails(c *Ctx) {
	clubEditClub(c, c.ParamInt("clubId"), true)
}

func clubPutClubByClubIdModify(c *Ctx) {
	clubEditClub(c, c.ParamInt("clubId"), true)
}

func clubGetClubByClubIdDetails(c *Ctx) {
	club := clubRecord(c.ParamInt("clubId"))
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	var accountPtr *int
	if accountID, _, ok := c.Auth(); ok {
		accountPtr = &accountID
	}
	c.OK(clubDetails(club, accountPtr))
}

func clubGetClubByClubIdHasDisabledClubChat(c *Ctx) {
	c.OK(false)
}

func clubGetClubByClubIdMembers(c *Ctx) {
	clubID := c.ParamInt("clubId")
	rows := clubMembersList(clubID)
	if membershipType, parsed := clubIntVal(c.Query("membershipType")); parsed {
		// _int(query) is None when absent/invalid; Query("...")=="" fails to parse.
		filtered := []Obj{}
		for _, row := range rows {
			if n, okRow := clubIntVal(row["MembershipType"]); okRow && n == membershipType {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	sortBy := clubText(c.Query("sortBy"), "")
	if sortBy == "1" {
		sort.SliceStable(rows, func(i, j int) bool {
			return clubIntDef(rows[i]["AccountId"], 0) < clubIntDef(rows[j]["AccountId"], 0)
		})
	} else if sortBy == "2" {
		sort.SliceStable(rows, func(i, j int) bool {
			return clubText(rows[i]["CreatedAt"], "") < clubText(rows[j]["CreatedAt"], "")
		})
	} else {
		sort.SliceStable(rows, func(i, j int) bool {
			return clubIntDef(rows[i]["MembershipType"], 0) > clubIntDef(rows[j]["MembershipType"], 0)
		})
	}
	result := []any{}
	for _, row := range rows {
		result = append(result, clubMemberDTO(row))
	}
	c.OK(clubEnvelope(result, true, ""))
}

func clubPutClubByClubIdMinlevel(c *Ctx) {
	clubEditClub(c, c.ParamInt("clubId"), true)
}

func clubSetClubhouse(c *Ctx, clubID int, accountID int, fields map[string][]string, clear bool) {
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to edit club")
		return
	}
	if clear {
		club["ClubhouseRoomId"] = nil
	} else {
		if n, parsed := clubIntVal(clubFormOne(fields, "roomId", "RoomId")); parsed {
			club["ClubhouseRoomId"] = n
		} else {
			club["ClubhouseRoomId"] = nil
		}
	}
	clubSaveClub(club)
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubPutClubByClubIdClubhouse(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubSetClubhouse(c, c.ParamInt("clubId"), accountID, clubFormFields(c), false)
}

func clubDeleteClubByClubIdClubhouse(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubSetClubhouse(c, c.ParamInt("clubId"), accountID, map[string][]string{}, true)
}

func clubGetClubByClubIdMainimage(c *Ctx) {
	club := clubRecord(c.ParamInt("clubId"))
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	var accountPtr *int
	if accountID, _, ok := c.Auth(); ok {
		accountPtr = &accountID
	}
	c.OK(clubEnvelope(clubDetails(club, accountPtr), true, ""))
}

func clubPutClubByClubIdMainimage(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to edit club")
		return
	}
	fields := clubFormFields(c)
	imageName := clubFormOne(fields, "imageName", "ImageName")
	if imageName == "" {
		clubWriteBadRequest(c, "Missing imageName")
		return
	}
	club["MainImageName"] = imageName
	clubSaveClub(club)
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubImagesList(club Obj) []any {
	out := []any{}
	if arr, ok := club["AdditionalImages"].([]any); ok {
		for _, image := range arr {
			if img, isObj := image.(Obj); isObj {
				out = append(out, CloneObj(img))
			}
		}
	}
	return out
}

func clubPutClubByClubIdAdditionalimageByIndex(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	index := c.ParamInt("index")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to edit club")
		return
	}
	if index < 0 {
		clubWriteBadRequest(c, "Invalid image index")
		return
	}
	fields := clubFormFields(c)
	imageName := clubFormOne(fields, "imageName", "ImageName")
	if imageName == "" {
		clubWriteBadRequest(c, "Missing imageName")
		return
	}
	images := clubImagesList(club)
	nextID := 1
	if len(images) > 0 {
		maxID := 0
		first := true
		for _, item := range images {
			img, _ := item.(Obj)
			v := clubIntDef(img["Id"], 0)
			if first || v > maxID {
				maxID = v
				first = false
			}
		}
		nextID = maxID + 1
	}
	image := Obj{
		"Id":                  nextID,
		"Type":                1,
		"Accessibility":       0,
		"AccessibilityLocked": false,
		"ImageName":           imageName,
		"Description":         nil,
		"PlayerId":            accountID,
		"TaggedPlayerIds":     []any{},
		"RoomId":              nil,
		"PlayerEventId":       nil,
		"CreatedAt":           clubNowISO(),
		"CheerCount":          0,
		"CommentCount":        0,
	}
	if index < len(images) {
		images[index] = image
	} else {
		images = append(images, image)
	}
	club["AdditionalImages"] = images
	clubSaveClub(club)
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubDeleteClubByClubIdAdditionalimageByIndex(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	index := c.ParamInt("index")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to edit club")
		return
	}
	images := clubImagesList(club)
	if index >= 0 && index < len(images) {
		images = append(images[:index], images[index+1:]...)
		club["AdditionalImages"] = images
		clubSaveClub(club)
	}
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

// ---------------------------------------------------------------------------
// Bare club routes and membership writes
// ---------------------------------------------------------------------------

func clubGetClubByClubId(c *Ctx) {
	club := clubRecord(c.ParamInt("clubId"))
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	c.OK(clubDTO(club))
}

func clubDeleteClubByClubId(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubIsCreator(club, accountID) {
		clubWriteFailed(c, "Only the creator can delete a club")
		return
	}
	for _, row := range clubMembersList(clubID) {
		DeleteRecord(clubCatMembers, clubMemberKey(clubID, clubIntDef(row["AccountId"], 0)))
	}
	for _, row := range clubAnnouncementsList(clubID) {
		DeleteRecord(clubCatAnnouncements, clubMemberKey(clubID, clubIntDef(row["AnnouncementId"], 0)))
	}
	for _, home := range IterRecords(clubCatHomes) {
		if n, parsed := clubIntVal(home["ClubId"]); parsed && n == clubID {
			DeleteRecord(clubCatHomes, clubIntDef(home["AccountId"], 0))
		}
	}
	if n, parsed := clubIntVal(club["ClubType"]); parsed && n == 1 {
		DeleteRecord(clubCatSubscriptions, clubIntDef(club["CreatorAccountId"], 0))
	}
	DeleteRecord(clubCatRecords, clubID)
	Notify("ClubDeleted", []int{accountID}, Obj{"ClubId": clubID})
	c.OK(clubEnvelope(nil, true, ""))
}

func clubPutClubByClubIdMembersRequesttojoin(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	existing := clubMembership(clubID, accountID)
	if existing != nil {
		if n, parsed := clubIntVal(existing["MembershipType"]); parsed && n == clubBannedTier {
			clubWriteFailed(c, "Banned from club")
			return
		}
	}
	if clubIsCreator(club, accountID) ||
		(existing != nil && clubIntDef(existing["MembershipType"], 0) >= clubMemberTier) {
		c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
		return
	}
	joinability := clubIntDef(club["Joinability"], clubOpen)
	if joinability == clubInviteOnly {
		clubWriteBadRequest(c, "Invite only club")
		return
	}
	if joinability == clubAskToJoin {
		clubSetMembership(clubID, accountID, clubPendingRequest)
	} else {
		clubSetMembership(clubID, accountID, clubMemberTier)
	}
	Notify("ClubJoinRequested", []int{accountID}, Obj{"ClubId": clubID})
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubPutClubByClubIdMembersInvite(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if !clubCanEdit(club, accountID) {
		clubWriteFailed(c, "Not allowed to invite members")
		return
	}
	fields := clubFormFields(c)
	invitedID, parsed := clubIntVal(clubFormOne(fields, "accountId", "AccountId"))
	if !parsed {
		clubWriteBadRequest(c, "Missing accountId")
		return
	}
	if clubIsCreator(club, invitedID) {
		clubWriteBadRequest(c, "Cannot change the creator")
		return
	}
	tier := clubIntDef(clubFormOne(fields, "membershipType", "MembershipType"), clubMemberTier)
	if tier != clubMemberTier && tier != clubModeratorTier && tier != clubCoOwnerTier {
		tier = clubMemberTier
	}
	clubSetMembership(clubID, invitedID, tier)
	Notify("ClubInvited", []int{invitedID}, Obj{"ClubId": clubID, "MembershipType": tier})
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubPostClubByClubIdMembersLeave(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if clubIsCreator(club, accountID) {
		clubWriteFailed(c, "Creator cannot leave")
		return
	}
	clubRemoveMembership(clubID, accountID)
	c.OK(clubEnvelope(clubDetails(club, &accountID), true, ""))
}

func clubPostClubByClubIdJoin(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	existing := clubMembership(clubID, accountID)
	if existing != nil {
		if n, parsed := clubIntVal(existing["MembershipType"]); parsed && n == clubBannedTier {
			c.OK(clubDTO(club))
			return
		}
	}
	if existing == nil {
		tier := clubPendingRequest
		if clubIntDef(club["Joinability"], clubOpen) == clubOpen {
			tier = clubMemberTier
		}
		clubSetMembership(clubID, accountID, tier)
		Notify("ClubJoined", []int{accountID}, Obj{"ClubId": clubID})
	}
	c.OK(clubDTO(club))
}

func clubPostClubByClubIdLeave(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	clubID := c.ParamInt("clubId")
	club := clubRecord(clubID)
	if club == nil {
		clubWriteNotFound(c)
		return
	}
	if clubIsCreator(club, accountID) {
		clubWriteFailed(c, "Creator cannot leave")
		return
	}
	clubRemoveMembership(clubID, accountID)
	c.OK(clubDTO(club))
}
