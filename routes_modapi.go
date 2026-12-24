package main

// Real backend for the moderation panel served at /mod/ (static/modpanel/).
// Every endpoint requires the Discord moderator session issued by
// /modauth (modDiscordClaimsFromRequest) AND a live allowlist check, so
// removing a Discord ID from static/mod_discord_allowlist.json revokes
// panel access immediately. Actions write to data/mod_audit/ and reuse
// the game's own enforcement records:
//   - bans set banned/ban_expires on api_reports rows (what
//     apiActiveBan/moderationBlockDetails read) + revoke refresh tokens
//   - kicks go through apiKickFromSession
//   - warnings create api_warnings rows
//   - restrictions append to auth_accounts.restrictions (same shape the
//     legacy /admin UI writes)
//   - room unlist sets Accessibility=2; room delete sweeps RoomId records
//     exactly like adminPostRoomDelete; image/invention takedown deletes
//     the record like the game API delete handlers do.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const modAPIAuditCat = "mod_audit"

// ---------- session guard + audit ----------

type modapiSession struct {
	DiscordID string
	Username  string
	AccountID int // linked game account, 0 when not linked
	Record    Obj
}

func modapiRequire(c *Ctx) (*modapiSession, bool) {
	claims := modDiscordClaimsFromRequest(c)
	if claims == nil {
		c.JSON(401, Obj{"error": "unauthorized"})
		return nil, false
	}
	discordID := AsStr(claims["discordId"])
	if discordID == "" || !modDiscordIsAllowed(discordID) {
		c.JSON(401, Obj{"error": "not a moderator"})
		return nil, false
	}
	record := ReadRecord(modDiscordUsersCat, discordID)
	if record == nil {
		c.JSON(401, Obj{"error": "unauthorized"})
		return nil, false
	}
	username := AsStr(record["username"])
	if username == "" {
		username = discordID
	}
	return &modapiSession{
		DiscordID: discordID,
		Username:  username,
		AccountID: AsInt(record["accountId"], 0),
		Record:    record,
	}, true
}

func modapiAudit(s *modapiSession, action, target, details string) {
	id := NextNumericID1(modAPIAuditCat)
	WriteRecord(modAPIAuditCat, id, Obj{
		"Id":        id,
		"DiscordId": s.DiscordID,
		"Username":  s.Username,
		"Action":    action,
		"Target":    target,
		"Details":   details,
		"At":        IsoNoMicro(NowUTC()),
	})
}

func modapiFail(c *Ctx, status int, msg string) {
	c.JSON(status, Obj{"error": msg})
}

// ---------- small shared helpers ----------

func modapiAgeLabel(iso string) string {
	if iso == "" {
		return ""
	}
	t, ok := ParseISO(iso)
	if !ok {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/24/30))
	}
}

func modapiIsToday(iso string) bool {
	if len(iso) < 10 {
		return false
	}
	return iso[:10] == NowUTC().Format("2006-01-02")
}

func modapiFormatInt(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func modapiLimit(c *Ctx, def int) int {
	n := c.QueryInt("limit", def)
	if n <= 0 {
		return def
	}
	if n > 200 {
		return 200
	}
	return n
}

func modapiAccount(id int) Obj {
	if id <= 0 {
		return nil
	}
	return ReadRecord("accounts", id)
}

func modapiDisplayName(id int) string {
	acc := modapiAccount(id)
	if acc != nil {
		if dn := AsStr(acc["displayName"]); dn != "" {
			return dn
		}
		if un := AsStr(acc["username"]); un != "" {
			return un
		}
	}
	return fmt.Sprintf("account #%d", id)
}

func modapiUsername(id int) string {
	acc := modapiAccount(id)
	if acc != nil {
		return AsStr(acc["username"])
	}
	return ""
}

// modapiHandle is "@username" when known, else the display name.
func modapiHandle(id int) string {
	if un := modapiUsername(id); un != "" {
		return un
	}
	return modapiDisplayName(id)
}

func modapiPresenceAccountID(rec Obj) int {
	for _, key := range []string{"AccountId", "accountId", "PlayerId"} {
		if v := AsInt(rec[key], 0); v > 0 {
			return v
		}
	}
	return 0
}

func modapiPresenceByAccount() map[int]Obj {
	out := map[int]Obj{}
	for _, rec := range IterRecords(apiCategoryPresence) {
		if rec == nil || !apiPresenceLive(rec) {
			continue
		}
		if id := modapiPresenceAccountID(rec); id > 0 {
			out[id] = rec
		}
	}
	return out
}

func modapiRoomName(id int) string {
	if id <= 0 {
		return ""
	}
	rec := ReadRecord("rooms", id)
	if rec != nil {
		if n := AsStr(rec["Name"]); n != "" {
			return n
		}
	}
	return fmt.Sprintf("Room #%d", id)
}

func modapiRestrictionCount(accountID int) int {
	rec := ReadRecord("auth_accounts", accountID)
	if rec == nil {
		return 0
	}
	if arr, ok := rec["restrictions"].([]any); ok {
		return len(arr)
	}
	return 0
}

// ---------- reports ----------

var modapiCategoryLabels = map[int]string{
	-1: "Moderator", 0: "Unknown", 1: "Microphone abuse", 2: "Harassment",
	3: "Cheating", 4: "Immature behavior", 5: "AFK", 6: "Misc",
	7: "Underage", 10: "Vote kick", 11: "Misleading purchases",
	100: "Underage (CoC)", 101: "Sexual content", 102: "Discrimination",
	103: "Trolling", 104: "Name/profile", 200: "Inappropriate clothing",
	1000: "Inaccurate reports", 1100: "Room inventory items",
	1101: "Inappropriate rooms", 1102: "Inappropriate inventions",
	1103: "Room offers", 1200: "Spam",
}

func modapiCategoryLabel(cat int) string {
	if label, ok := modapiCategoryLabels[cat]; ok {
		return label
	}
	return fmt.Sprintf("Category %d", cat)
}

func modapiSeverity(cat int) string {
	switch cat {
	case 100, 101, 102, 7:
		return "high"
	case 0, 5, 6, 10, -1:
		return "low"
	default:
		return "medium"
	}
}

// modapiReportKind derives the panel kind from the target-id field the
// creating handler stored (see apiCrossReport / chat / player reports).
func modapiReportKind(rec Obj) (string, int) {
	for _, check := range []struct{ kind, key string }{
		{"chat", "chat_message_id"},
		{"image", "image_id"},
		{"invention", "invention_id"},
		{"avatar", "custom_avatar_item_id"},
		{"event", "event_id"},
	} {
		if v, present := rec[check.key]; present && v != nil {
			return check.kind, AsInt(v, 0)
		}
	}
	return "player", 0
}

func modapiKindLabel(kind string) string {
	switch kind {
	case "chat":
		return "Chat"
	case "image":
		return "Image"
	case "invention":
		return "Invention"
	case "avatar":
		return "Avatar item"
	case "event":
		return "Event"
	default:
		return "Player"
	}
}

func modapiReportStatus(rec Obj) string {
	if s := strings.ToLower(AsStr(rec["modStatus"])); s != "" {
		return s
	}
	if Truthy(rec["banned"]) {
		return "actioned"
	}
	return "open"
}

func modapiTargetLabel(kind string, refID, targetID int, rec Obj) string {
	switch kind {
	case "image":
		owner := targetID
		if img := ReadRecord(apiImagesCategory, refID); img != nil {
			if v := AsInt(img["PlayerId"], 0); v > 0 {
				owner = v
			}
		}
		return fmt.Sprintf("Image #%d by @%s", refID, modapiHandle(owner))
	case "invention":
		if inv := ReadRecord(apiInventionsCategory, refID); inv != nil {
			owner := AsInt(inv["CreatorPlayerId"], 0)
			if owner == 0 {
				owner = AsInt(inv["CreatorAccountId"], 0)
			}
			if owner == 0 {
				owner = targetID
			}
			if name := AsStr(inv["Name"]); name != "" {
				return fmt.Sprintf("%s by @%s", name, modapiHandle(owner))
			}
		}
		return fmt.Sprintf("Invention #%d by @%s", refID, modapiHandle(targetID))
	case "avatar":
		if item := ReadRecord(apiCustomItems, refID); item != nil {
			if name := AsStr(item["Name"]); name != "" {
				return fmt.Sprintf("%s by @%s", name, modapiHandle(targetID))
			}
		}
		return fmt.Sprintf("Avatar item #%d by @%s", refID, modapiHandle(targetID))
	case "event":
		if ev := ReadRecord(apiPlayerevents, refID); ev != nil {
			if name := AsStr(ev["Name"]); name != "" {
				return fmt.Sprintf("%s by @%s", name, modapiHandle(targetID))
			}
		}
		return fmt.Sprintf("Event #%d by @%s", refID, modapiHandle(targetID))
	default: // player, chat
		return modapiDisplayName(targetID)
	}
}

func modapiDetailsString(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(PyStr(v))
	if s == "None" || s == "null" {
		return ""
	}
	return s
}

func modapiReportExcerpt(rec Obj, kind string, refID int) string {
	parts := []string{}
	if details := modapiDetailsString(rec["details"]); details != "" {
		parts = append(parts, "Report details: "+details)
	}
	if kind == "chat" && refID > 0 {
		if msg := ReadRecord("chat_messages", refID); msg != nil {
			sender := AsInt(msg["senderPlayerId"], 0)
			if contents := AsStr(msg["contents"]); contents != "" {
				parts = append(parts, fmt.Sprintf("Message from @%s: %s", modapiHandle(sender), contents))
			}
		}
	}
	if note := AsStr(rec["modNote"]); note != "" {
		parts = append(parts, "Moderator note: "+note)
	}
	if len(parts) == 0 {
		return "(no details provided)"
	}
	return strings.Join(parts, "\n\n")
}

func modapiReportDTO(rec Obj, priors map[int]int) Obj {
	id := AsInt(rec["id"], 0)
	kind, refID := modapiReportKind(rec)
	cat := apiReportCategory(rec)
	catLabel := modapiCategoryLabel(cat)
	targetID := AsInt(rec["reported_player_id"], 0)
	reporterID := AsInt(rec["reporter_player_id"], 0)
	status := modapiReportStatus(rec)

	title := ""
	switch kind {
	case "chat":
		title = "Chat report"
		if catLabel != "Unknown" {
			title = "Chat report — " + catLabel
		}
	case "image":
		title = "Image report"
	case "invention":
		title = "Invention report"
	case "avatar":
		title = "Avatar item report"
	case "event":
		title = "Event report"
	default:
		if catLabel != "Unknown" {
			title = catLabel + " report"
		} else {
			title = "Player report"
		}
	}

	roomID := AsInt(rec["room_id"], 0)
	if roomID == 0 {
		roomID = AsInt(rec["RoomId"], 0)
	}
	roomName := modapiRoomName(roomID)
	if roomName == "" {
		roomName = "—"
	}

	createdAt := AsStr(rec["createdAt"])
	if createdAt == "" {
		createdAt = AsStr(rec["CreatedAt"])
	}

	reporter := "System"
	if reporterID > 0 {
		reporter = modapiHandle(reporterID)
	}

	return Obj{
		"id":          id,
		"cat":         kind,
		"label":       modapiKindLabel(kind),
		"sev":         modapiSeverity(cat),
		"title":       title,
		"category":    catLabel,
		"categoryId":  cat,
		"reporter":    reporter,
		"reporterId":  reporterID,
		"target":      modapiTargetLabel(kind, refID, targetID, rec),
		"targetId":    targetID,
		"targetKind":  kind,
		"targetRefId": refID,
		"room":        roomName,
		"roomId":      roomID,
		"age":         modapiAgeLabel(createdAt),
		"createdAt":   createdAt,
		"status":      status,
		"excerpt":     modapiReportExcerpt(rec, kind, refID),
		"priors":      priors[targetID],
		"banned":      Truthy(rec["banned"]),
		"banExpires":  rec["ban_expires"],
		"modAction":   AsStr(rec["modAction"]),
		"modBy":       AsStr(rec["modBy"]),
		"modNote":     AsStr(rec["modNote"]),
		"modAt":       AsStr(rec["modAt"]),
	}
}

func modapiReportCounts(reports []Obj) map[int]int {
	out := map[int]int{}
	for _, rec := range reports {
		if modapiReportStatus(rec) == "dismissed" {
			continue
		}
		if id := AsInt(rec["reported_player_id"], 0); id > 0 {
			out[id]++
		}
	}
	return out
}

func modapiBannedAccounts(reports []Obj) map[int]bool {
	out := map[int]bool{}
	now := float64(NowUnix())
	for _, rec := range reports {
		if !Truthy(rec["banned"]) {
			continue
		}
		id := AsInt(rec["reported_player_id"], 0)
		if id <= 0 {
			continue
		}
		expiry := apiPermanentBanSeconds
		if v := rec["ban_expires"]; v != nil {
			expiry = AsInt(v, 0)
		}
		if expiry > 0 && float64(expiry) > now {
			out[id] = true
		}
	}
	return out
}

func modapiWarningsByPlayer() map[int]int {
	out := map[int]int{}
	for _, rec := range IterRecords(apiCategoryWarnings) {
		if id := AsInt(rec["warned_player_id"], 0); id > 0 {
			out[id]++
		}
	}
	return out
}

func modapiTouchReport(rec Obj, s *modapiSession, action, note string) {
	rec["modAction"] = action
	rec["modBy"] = s.Username
	rec["modNote"] = note
	rec["modAt"] = IsoNoMicro(NowUTC())
}

func modapiBanExpiry(durationMinutes int) int {
	if durationMinutes > 0 {
		return int(NowUnix()) + durationMinutes*60
	}
	return apiPermanentBanSeconds
}

// modapiApplyBan revokes refresh tokens and kicks the player if online,
// so a ban takes effect immediately, not just at next login.
func modapiApplyBan(s *modapiSession, accountID int, reason string, category int) {
	for _, it := range IterRecordItems("auth_refresh") {
		row := it.Record
		if AsInt(row["accountId"], 0) == accountID && !Truthy(row["used"]) {
			row["used"] = true
			WriteRecord("auth_refresh", it.ID, row)
		}
	}
	pres := ReadRecord(apiCategoryPresence, accountID)
	if pres != nil && apiPresenceLive(pres) {
		if sess := AsInt(pres["RoomInstanceId"], 0); sess > 0 {
			apiKickFromSession(accountID, sess, s.AccountID, reason, category, false)
		}
	}
}

func modapiCreateWarning(s *modapiSession, targetID int, category any, reason, note string) int {
	warningID := NextNumericID1(apiCategoryWarnings)
	var catVal any = category
	if catVal == nil {
		catVal = -1
	}
	WriteRecord(apiCategoryWarnings, warningID, Obj{
		"id":                  warningID,
		"moderator_player_id": s.AccountID,
		"warned_player_id":    targetID,
		"ReportCategory":      catVal,
		"DisplayReason":       reason,
		"ModeratorNote":       note,
	})
	return warningID
}

func modapiDeleteReportContent(kind string, refID int) bool {
	if refID <= 0 {
		return false
	}
	switch kind {
	case "chat":
		return DeleteRecord("chat_messages", refID)
	case "image":
		return DeleteRecord(apiImagesCategory, refID)
	case "invention":
		return DeleteRecord(apiInventionsCategory, refID)
	case "avatar":
		return DeleteRecord(apiCustomItems, refID)
	case "event":
		return DeleteRecord(apiPlayerevents, refID)
	}
	return false
}

func modapiHandleReportAction(c *Ctx) {
	s, ok := modapiRequire(c)
	if !ok {
		return
	}
	reportID := c.ParamInt("id")
	rec := ReadRecord(apiCategoryReports, reportID)
	if rec == nil {
		modapiFail(c, 404, "report not found")
		return
	}
	body := c.ObjBody()
	action := strings.ToLower(strings.TrimSpace(AsStr(body["action"])))
	note := adminTrunc(strings.TrimSpace(AsStr(body["note"])), 500)
	duration := AsInt(body["durationMinutes"], 0)

	kind, refID := modapiReportKind(rec)
	targetID := AsInt(rec["reported_player_id"], 0)
	targetLabel := modapiTargetLabel(kind, refID, targetID, rec)
	cat := apiReportCategory(rec)

	auditText := ""
	switch action {
	case "dismiss":
		rec["modStatus"] = "dismissed"
		auditText = fmt.Sprintf("Dismissed report #%d", reportID)
	case "warn":
		if targetID <= 0 {
			modapiFail(c, 400, "this report has no reported player to warn")
			return
		}
		reason := note
		if reason == "" {
			reason = fmt.Sprintf("Warning for report #%d", reportID)
		}
		modapiCreateWarning(s, targetID, cat, reason, note)
		rec["modStatus"] = "actioned"
		auditText = fmt.Sprintf("Warned %s (report #%d)", modapiDisplayName(targetID), reportID)
	case "delete-content":
		if !modapiDeleteReportContent(kind, refID) {
			modapiFail(c, 400, "nothing to delete for this report type")
			return
		}
		rec["modStatus"] = "actioned"
		auditText = fmt.Sprintf("Deleted content (report #%d)", reportID)
	case "ban":
		if targetID <= 0 {
			modapiFail(c, 400, "this report has no reported player to ban")
			return
		}
		rec["banned"] = true
		rec["ban_expires"] = modapiBanExpiry(duration)
		rec["modStatus"] = "actioned"
		auditText = fmt.Sprintf("Banned %s (report #%d)", modapiDisplayName(targetID), reportID)
	default:
		modapiFail(c, 400, "unknown action")
		return
	}

	modapiTouchReport(rec, s, action, note)
	WriteRecord(apiCategoryReports, reportID, rec)

	if action == "delete-content" && refID > 0 {
		for _, it := range IterRecordItems(apiCategoryReports) {
			if AsInt(it.Record["id"], 0) == reportID {
				continue
			}
			k2, r2 := modapiReportKind(it.Record)
			if k2 == kind && r2 == refID && modapiReportStatus(it.Record) == "open" {
				it.Record["modStatus"] = "actioned"
				modapiTouchReport(it.Record, s, action, note)
				WriteRecord(apiCategoryReports, it.ID, it.Record)
			}
		}
	}
	if action == "ban" {
		reason := note
		if reason == "" {
			reason = "Banned by a moderator"
		}
		modapiApplyBan(s, targetID, reason, cat)
	}
	modapiAudit(s, auditText, targetLabel, note)

	priors := modapiReportCounts(IterRecords(apiCategoryReports))
	c.OK(Obj{"ok": true, "message": auditText + ".", "report": modapiReportDTO(rec, priors)})
}

func modapiListReports(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	kindFilter := strings.ToLower(strings.TrimSpace(c.Query("kind")))
	statusFilter := strings.ToLower(strings.TrimSpace(c.Query("status")))
	if statusFilter == "" {
		statusFilter = "open"
	}
	items := IterRecordItems(apiCategoryReports)
	sort.SliceStable(items, func(i, j int) bool {
		return AsInt(items[i].Record["id"], 0) > AsInt(items[j].Record["id"], 0)
	})
	priors := modapiReportCounts(IterRecords(apiCategoryReports))
	out := []any{}
	for _, it := range items {
		rec := it.Record
		kind, _ := modapiReportKind(rec)
		if kindFilter != "" && kindFilter != "all" && kind != kindFilter {
			continue
		}
		if statusFilter != "all" && modapiReportStatus(rec) != statusFilter {
			continue
		}
		out = append(out, modapiReportDTO(rec, priors))
		if len(out) >= 200 {
			break
		}
	}
	c.OK(Obj{"reports": out, "count": len(out)})
}

// ---------- players ----------

func modapiPlayerDTO(acc Obj, priors, warnings map[int]int, banned map[int]bool, presenceBy map[int]Obj) Obj {
	id := AsInt(acc["accountId"], 0)
	username := AsStr(acc["username"])
	displayName := AsStr(acc["displayName"])
	name := displayName
	if name == "" {
		name = username
	}
	if name == "" {
		name = fmt.Sprintf("account #%d", id)
	}
	pres, online := presenceBy[id]
	meta := "Offline"
	if online {
		meta = "Online — in menus"
		if roomName := modapiRoomName(AsInt(pres["RoomId"], 0)); roomName != "" {
			meta = "Online in " + roomName
		}
	}
	extras := []string{}
	if banned[id] {
		extras = append(extras, "Banned")
	}
	if n := modapiRestrictionCount(id); n > 0 {
		extras = append(extras, fmt.Sprintf("%d restriction(s)", n))
	}
	if warnings[id] > 0 {
		extras = append(extras, fmt.Sprintf("%d warning(s)", warnings[id]))
	}
	if Truthy(acc["isDeleted"]) {
		extras = append(extras, "Deleted")
	}
	extra := strings.Join(extras, " · ")
	if extra == "" && priors[id] == 0 {
		extra = "No prior reports"
	}
	return Obj{
		"id":           id,
		"name":         name,
		"username":     username,
		"profileImage": accProfileImage(acc),
		"online":       online,
		"meta":         meta,
		"extra":        extra,
		"priors":       priors[id],
		"banned":       banned[id],
		"warnings":     warnings[id],
		"restrictions": modapiRestrictionCount(id),
		"createdAt":    AsStr(acc["createdAt"]),
		"isJunior":     Truthy(acc["isJunior"]),
		"isDeleted":    Truthy(acc["isDeleted"]),
		"platforms":    AsInt(acc["platforms"], 0),
		"bio":          AsStr(acc["bio"]),
	}
}

func modapiListPlayers(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	q := Casefold(strings.TrimSpace(c.Query("q")))
	limit := modapiLimit(c, 60)
	reports := IterRecords(apiCategoryReports)
	priors := modapiReportCounts(reports)
	banned := modapiBannedAccounts(reports)
	warnings := modapiWarningsByPlayer()
	presenceBy := modapiPresenceByAccount()

	type scored struct {
		dto Obj
		id  int
	}
	found := []scored{}
	for _, it := range IterRecordItems("accounts") {
		rec := it.Record
		id := AsInt(rec["accountId"], 0)
		if id == 0 {
			id = AsInt(it.ID, 0)
		}
		if id <= 0 {
			continue
		}
		if q != "" {
			hay := Casefold(fmt.Sprintf("%s %s %d", AsStr(rec["displayName"]), AsStr(rec["username"]), id))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		acc := accNormalize(rec, id)
		found = append(found, scored{dto: modapiPlayerDTO(acc, priors, warnings, banned, presenceBy), id: id})
	}
	sort.SliceStable(found, func(i, j int) bool {
		oi, oj := Truthy(found[i].dto["online"]), Truthy(found[j].dto["online"])
		if oi != oj {
			return oi
		}
		pi, pj := AsInt(found[i].dto["priors"], 0), AsInt(found[j].dto["priors"], 0)
		if pi != pj {
			return pi > pj
		}
		return found[i].id > found[j].id
	})
	out := []any{}
	for _, f := range found {
		out = append(out, f.dto)
		if len(out) >= limit {
			break
		}
	}
	c.OK(Obj{"players": out, "count": len(out)})
}

func modapiGetPlayer(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	id := c.ParamInt("id")
	stored := ReadRecord("accounts", id)
	if stored == nil {
		modapiFail(c, 404, "player not found")
		return
	}
	acc := accNormalize(stored, id)
	reports := IterRecords(apiCategoryReports)
	priors := modapiReportCounts(reports)
	banned := modapiBannedAccounts(reports)
	warnings := modapiWarningsByPlayer()
	presenceBy := modapiPresenceByAccount()

	reportRows := []any{}
	for _, rec := range reports {
		if AsInt(rec["reported_player_id"], 0) == id {
			reportRows = append(reportRows, modapiReportDTO(rec, priors))
		}
	}
	sort.SliceStable(reportRows, func(i, j int) bool {
		return AsInt(AsObj(reportRows[i])["id"], 0) > AsInt(AsObj(reportRows[j])["id"], 0)
	})
	if len(reportRows) > 50 {
		reportRows = reportRows[:50]
	}

	warningRows := []any{}
	for _, rec := range IterRecords(apiCategoryWarnings) {
		if AsInt(rec["warned_player_id"], 0) != id {
			continue
		}
		warningRows = append(warningRows, Obj{
			"id":        AsInt(rec["id"], 0),
			"reason":    AsStr(rec["DisplayReason"]),
			"note":      AsStr(rec["ModeratorNote"]),
			"category":  rec["ReportCategory"],
			"moderator": AsInt(rec["moderator_player_id"], 0),
		})
	}
	sort.SliceStable(warningRows, func(i, j int) bool {
		return AsInt(AsObj(warningRows[i])["id"], 0) > AsInt(AsObj(warningRows[j])["id"], 0)
	})
	if len(warningRows) > 20 {
		warningRows = warningRows[:20]
	}

	restrictionRows := []any{}
	if auth := ReadRecord("auth_accounts", id); auth != nil {
		if arr, ok := auth["restrictions"].([]any); ok {
			for _, entry := range arr {
				if eo := AsObj(entry); eo != nil {
					restrictionRows = append(restrictionRows, Obj{
						"name":        AsStr(eo["Name"]),
						"description": AsStr(eo["Description"]),
						"endDate":     eo["EndDate"],
					})
				}
			}
		}
	}

	c.OK(Obj{
		"player":       modapiPlayerDTO(acc, priors, warnings, banned, presenceBy),
		"reports":      reportRows,
		"warnings":     warningRows,
		"restrictions": restrictionRows,
	})
}

func modapiPlayerAction(c *Ctx) {
	s, ok := modapiRequire(c)
	if !ok {
		return
	}
	id := c.ParamInt("id")
	if ReadRecord("accounts", id) == nil {
		modapiFail(c, 404, "player not found")
		return
	}
	body := c.ObjBody()
	action := strings.ToLower(strings.TrimSpace(AsStr(body["action"])))
	note := adminTrunc(strings.TrimSpace(AsStr(body["note"])), 500)
	duration := AsInt(body["durationMinutes"], 0)
	name := modapiDisplayName(id)

	message := ""
	switch action {
	case "kick":
		pres := ReadRecord(apiCategoryPresence, id)
		if pres == nil || !apiPresenceLive(pres) || AsInt(pres["RoomInstanceId"], 0) <= 0 {
			modapiFail(c, 400, name+" is not in a room right now")
			return
		}
		roomName := modapiRoomName(AsInt(pres["RoomId"], 0))
		reason := note
		if reason == "" {
			reason = "Kicked by a moderator"
		}
		apiKickFromSession(id, AsInt(pres["RoomInstanceId"], 0), s.AccountID, reason, -1, false)
		message = fmt.Sprintf("Kicked %s from %s.", name, roomName)
	case "restrict":
		auth := ReadRecord("auth_accounts", id)
		if auth == nil {
			auth = Obj{"accountId": id}
		}
		restrictions, isList := auth["restrictions"].([]any)
		if !isList {
			restrictions = []any{}
		}
		var endDate any
		if duration > 0 {
			endDate = IsoNoMicro(time.Unix(NowUnix()+int64(duration)*60, 0).UTC())
		}
		var associatedID any
		if s.AccountID != 0 {
			associatedID = s.AccountID
		}
		restrictions = append(restrictions, Obj{
			"AccountId":                 id,
			"Name":                      "Moderator restriction",
			"Description":               note,
			"EndDate":                   endDate,
			"AssociatedAccountId":       associatedID,
			"AssociatedAccountUsername": s.Username,
			"ReportCategory":            nil,
			"DisplayReason":             nil,
		})
		auth["restrictions"] = restrictions
		WriteRecord("auth_accounts", id, auth)
		message = fmt.Sprintf("Restricted %s.", name)
	case "warn":
		reason := note
		if reason == "" {
			reason = "Warning issued by a moderator"
		}
		modapiCreateWarning(s, id, -1, reason, note)
		message = fmt.Sprintf("Warned %s.", name)
	case "ban":
		cat := -1
		if v, present := body["reportCategory"]; present && v != nil {
			cat = AsInt(v, -1)
		}
		details := note
		if details == "" {
			details = "Banned by a moderator"
		}
		apiCreateReport(Obj{
			"reporter_player_id": s.AccountID,
			"reported_player_id": id,
			"ReportCategory":     cat,
			"details":            details,
			"banned":             true,
			"ban_expires":        modapiBanExpiry(duration),
			"modStatus":          "actioned",
			"modAction":          "ban",
			"modBy":              s.Username,
			"modNote":            note,
			"modAt":              IsoNoMicro(NowUTC()),
		})
		modapiApplyBan(s, id, details, cat)
		message = fmt.Sprintf("Banned %s.", name)
	case "unban":
		cleared := 0
		for _, it := range IterRecordItems(apiCategoryReports) {
			rec := it.Record
			if AsInt(rec["reported_player_id"], 0) == id && Truthy(rec["banned"]) {
				rec["banned"] = false
				rec["ban_expires"] = nil
				WriteRecord(apiCategoryReports, it.ID, rec)
				cleared++
			}
		}
		if cleared == 0 {
			modapiFail(c, 400, name+" is not banned")
			return
		}
		message = fmt.Sprintf("Unbanned %s.", name)
	default:
		modapiFail(c, 400, "unknown action")
		return
	}

	modapiAudit(s, message[:len(message)-1], name, note)
	c.OK(Obj{"ok": true, "message": message})
}

// ---------- rooms ----------

func modapiAccessLabel(acc int) string {
	switch acc {
	case 1:
		return "Public"
	case 2:
		return "Unlisted"
	case 0:
		return "Private"
	default:
		return fmt.Sprintf("Access %d", acc)
	}
}

func modapiRoomDTO(rec Obj, fallbackID, playing, reports int) Obj {
	id := AsInt(rec["RoomId"], 0)
	if id == 0 {
		id = fallbackID
	}
	stats := AsObj(rec["Stats"])
	visits := AsInt(stats["VisitorCount"], 0)
	if visits == 0 {
		visits = AsInt(stats["VisitCount"], 0)
	}
	image := AsStr(rec["ImageName"])
	if image == "" {
		image = roomsDefaultRoomImage
	}
	creatorID := AsInt(rec["CreatorAccountId"], 0)
	acc := AsInt(rec["Accessibility"], 0)
	return Obj{
		"id":            id,
		"name":          AsStr(rec["Name"]),
		"creator":       modapiHandle(creatorID),
		"creatorId":     creatorID,
		"access":        modapiAccessLabel(acc),
		"accessibility": acc,
		"image":         image,
		"visits":        visits,
		"playing":       playing,
		"reports":       reports,
		"description":   AsStr(rec["Description"]),
		"createdAt":     AsStr(rec["CreatedAt"]),
		"isDorm":        Truthy(rec["IsDorm"]),
		"publishState":  AsInt(rec["PublishState"], 0),
		"state":         AsInt(rec["State"], 0),
	}
}

func modapiListRooms(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	q := Casefold(strings.TrimSpace(c.Query("q")))
	limit := modapiLimit(c, 60)
	playingByRoom := map[int]int{}
	for _, rec := range IterRecords(apiCategoryPresence) {
		if rec != nil && apiPresenceLive(rec) {
			playingByRoom[AsInt(rec["RoomId"], 0)]++
		}
	}
	reportsByRoom := map[int]int{}
	for _, rec := range IterRecords(apiCategoryReports) {
		if modapiReportStatus(rec) == "dismissed" {
			continue
		}
		roomID := AsInt(rec["room_id"], 0)
		if roomID == 0 {
			roomID = AsInt(rec["RoomId"], 0)
		}
		if roomID > 0 {
			reportsByRoom[roomID]++
		}
	}
	type scored struct {
		dto     Obj
		id      int
		reports int
	}
	found := []scored{}
	for _, it := range IterRecordItems("rooms") {
		rec := it.Record
		id := AsInt(rec["RoomId"], 0)
		if id == 0 {
			id = AsInt(it.ID, 0)
		}
		if id <= 0 {
			continue
		}
		creatorID := AsInt(rec["CreatorAccountId"], 0)
		if q != "" {
			hay := Casefold(fmt.Sprintf("%s %s %s %d", AsStr(rec["Name"]), modapiHandle(creatorID), modapiDisplayName(creatorID), id))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		dto := modapiRoomDTO(rec, id, playingByRoom[id], reportsByRoom[id])
		found = append(found, scored{dto: dto, id: id, reports: reportsByRoom[id]})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].reports != found[j].reports {
			return found[i].reports > found[j].reports
		}
		pi, pj := AsInt(found[i].dto["playing"], 0), AsInt(found[j].dto["playing"], 0)
		if pi != pj {
			return pi > pj
		}
		return AsInt(found[i].dto["visits"], 0) > AsInt(found[j].dto["visits"], 0)
	})
	out := []any{}
	for _, f := range found {
		out = append(out, f.dto)
		if len(out) >= limit {
			break
		}
	}
	c.OK(Obj{"rooms": out, "count": len(out)})
}

func modapiRoomAction(c *Ctx) {
	s, ok := modapiRequire(c)
	if !ok {
		return
	}
	id := c.ParamInt("id")
	rec := ReadRecord("rooms", id)
	if rec == nil {
		modapiFail(c, 404, "room not found")
		return
	}
	body := c.ObjBody()
	action := strings.ToLower(strings.TrimSpace(AsStr(body["action"])))
	note := adminTrunc(strings.TrimSpace(AsStr(body["note"])), 500)
	name := AsStr(rec["Name"])
	if name == "" {
		name = fmt.Sprintf("Room #%d", id)
	}

	message := ""
	switch action {
	case "unlist":
		if Truthy(rec["IsDorm"]) {
			modapiFail(c, 400, "a dorm can't be unlisted")
			return
		}
		rec["Accessibility"] = 2
		WriteRecord("rooms", id, rec)
		message = fmt.Sprintf("Unlisted %s.", name)
	case "list":
		if Truthy(rec["IsDorm"]) {
			modapiFail(c, 400, "a dorm can't be made public from here")
			return
		}
		rec["Accessibility"] = 1
		WriteRecord("rooms", id, rec)
		message = fmt.Sprintf("Made %s public.", name)
	case "delete":
		if !Truthy(body["confirm"]) {
			modapiFail(c, 400, "deletion needs confirm: true")
			return
		}
		deleted := 0
		for _, category := range RecordCategories() {
			for _, it := range IterRecordItems(category) {
				var ownerVal any
				if v, present := it.Record["RoomId"]; present {
					ownerVal = v
				} else {
					ownerVal = it.Record["roomId"]
				}
				if AsInt(ownerVal, -1) == id || (category == "rooms" && it.ID == strconv.Itoa(id)) {
					DeleteRecord(category, it.ID)
					deleted++
				}
			}
		}
		message = fmt.Sprintf("Deleted %s and %d related record(s).", name, deleted)
		modapiAudit(s, fmt.Sprintf("Deleted room %s", name), name, note)
		c.OK(Obj{"ok": true, "message": message, "deleted": true})
		return
	default:
		modapiFail(c, 400, "unknown action")
		return
	}

	modapiAudit(s, message[:len(message)-1], name, note)
	playing := 0
	for _, pres := range IterRecords(apiCategoryPresence) {
		if pres != nil && apiPresenceLive(pres) && AsInt(pres["RoomId"], 0) == id {
			playing++
		}
	}
	c.OK(Obj{"ok": true, "message": message, "room": modapiRoomDTO(rec, id, playing, 0)})
}

// ---------- images ----------

func modapiReportsByRef(kind string) map[int][]Obj {
	out := map[int][]Obj{}
	items := IterRecordItems(apiCategoryReports)
	sort.SliceStable(items, func(i, j int) bool {
		return AsInt(items[i].Record["id"], 0) > AsInt(items[j].Record["id"], 0)
	})
	for _, it := range items {
		k, ref := modapiReportKind(it.Record)
		if k == kind && ref > 0 {
			out[ref] = append(out[ref], it.Record)
		}
	}
	return out
}

func modapiImageDTO(rec Obj, related []Obj) Obj {
	id := AsInt(rec["Id"], 0)
	authorID := AsInt(rec["PlayerId"], 0)
	if authorID == 0 {
		authorID = AsInt(rec["CreatorAccountId"], 0)
	}
	roomID := AsInt(rec["RoomId"], 0)
	status := "clear"
	reason := AsStr(rec["Description"])
	if reason == "" {
		reason = "No reports"
	}
	for _, rep := range related {
		if modapiReportStatus(rep) == "open" {
			status = "open"
			details := modapiDetailsString(rep["details"])
			if details == "" {
				details = modapiCategoryLabel(apiReportCategory(rep))
			}
			reason = fmt.Sprintf("Reported (#%d): %s", AsInt(rep["id"], 0), details)
			break
		}
	}
	if status != "open" && len(related) > 0 {
		status = modapiReportStatus(related[0])
		reason = fmt.Sprintf("Report #%d: %s", AsInt(related[0]["id"], 0), modapiReportStatus(related[0]))
	}
	roomName := modapiRoomName(roomID)
	if roomName == "" {
		roomName = "—"
	}
	return Obj{
		"id":          id,
		"src":         AsStr(rec["ImageName"]),
		"author":      modapiHandle(authorID),
		"authorId":    authorID,
		"room":        roomName,
		"roomId":      roomID,
		"age":         modapiAgeLabel(AsStr(rec["CreatedAt"])),
		"createdAt":   AsStr(rec["CreatedAt"]),
		"description": AsStr(rec["Description"]),
		"reason":      reason,
		"status":      status,
		"reports":     len(related),
		"cheers":      AsInt(rec["CheerCount"], 0),
	}
}

func modapiListImages(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	q := Casefold(strings.TrimSpace(c.Query("q")))
	limit := modapiLimit(c, 60)
	byImage := modapiReportsByRef("image")
	type scored struct {
		dto      Obj
		id       int
		reported bool
	}
	found := []scored{}
	for _, it := range IterRecordItems(apiImagesCategory) {
		rec := it.Record
		id := AsInt(rec["Id"], 0)
		if id == 0 {
			id = AsInt(it.ID, 0)
		}
		if id <= 0 {
			continue
		}
		dto := modapiImageDTO(rec, byImage[id])
		if q != "" {
			hay := Casefold(fmt.Sprintf("%s %s %s %d", AsStr(dto["author"]), AsStr(dto["room"]), AsStr(rec["ImageName"]), id))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		found = append(found, scored{dto: dto, id: id, reported: AsStr(dto["status"]) == "open"})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].reported != found[j].reported {
			return found[i].reported
		}
		return found[i].id > found[j].id
	})
	out := []any{}
	for _, f := range found {
		out = append(out, f.dto)
		if len(out) >= limit {
			break
		}
	}
	c.OK(Obj{"images": out, "count": len(out)})
}

func modapiMarkRelatedReports(kind string, refID int, s *modapiSession, action, status, note string) {
	for _, it := range IterRecordItems(apiCategoryReports) {
		k, r := modapiReportKind(it.Record)
		if k == kind && r == refID && modapiReportStatus(it.Record) == "open" {
			it.Record["modStatus"] = status
			modapiTouchReport(it.Record, s, action, note)
			WriteRecord(apiCategoryReports, it.ID, it.Record)
		}
	}
}

func modapiImageAction(c *Ctx) {
	s, ok := modapiRequire(c)
	if !ok {
		return
	}
	id := c.ParamInt("id")
	rec := ReadRecord(apiImagesCategory, id)
	if rec == nil {
		modapiFail(c, 404, "image not found")
		return
	}
	body := c.ObjBody()
	action := strings.ToLower(strings.TrimSpace(AsStr(body["action"])))
	note := adminTrunc(strings.TrimSpace(AsStr(body["note"])), 500)
	authorID := AsInt(rec["PlayerId"], 0)
	target := fmt.Sprintf("Image #%d by @%s", id, modapiHandle(authorID))

	message := ""
	switch action {
	case "remove":
		DeleteRecord(apiImagesCategory, id)
		modapiMarkRelatedReports("image", id, s, "delete-content", "actioned", note)
		message = fmt.Sprintf("Removed image #%d.", id)
	case "dismiss-reports":
		modapiMarkRelatedReports("image", id, s, "dismiss", "dismissed", note)
		message = fmt.Sprintf("Dismissed reports on image #%d.", id)
	default:
		modapiFail(c, 400, "unknown action")
		return
	}
	modapiAudit(s, message[:len(message)-1], target, note)
	c.OK(Obj{"ok": true, "message": message})
}

// ---------- inventions ----------

func modapiInventionDTO(rec Obj, related []Obj, fallbackID int) Obj {
	id := AsInt(rec["InventionId"], 0)
	if id == 0 {
		id = fallbackID
	}
	creatorID := AsInt(rec["CreatorPlayerId"], 0)
	if creatorID == 0 {
		creatorID = AsInt(rec["CreatorAccountId"], 0)
	}
	reason := ""
	for _, rep := range related {
		if modapiReportStatus(rep) == "open" {
			details := modapiDetailsString(rep["details"])
			if details == "" {
				details = modapiCategoryLabel(apiReportCategory(rep))
			}
			reason = "Flagged: " + details
			break
		}
	}
	price := AsInt(rec["Price"], 0)
	cheers := AsInt(rec["CheerCount"], 0)
	return Obj{
		"id":            id,
		"name":          AsStr(rec["Name"]),
		"creator":       modapiHandle(creatorID),
		"creatorId":     creatorID,
		"price":         price,
		"priceLabel":    fmt.Sprintf("%s tokens", modapiFormatInt(price)),
		"cheers":        cheers,
		"cheersLabel":   fmt.Sprintf("%s cheers", modapiFormatInt(cheers)),
		"image":         AsStr(rec["ImageName"]),
		"description":   AsStr(rec["Description"]),
		"reports":       len(related),
		"reason":        reason,
		"published":     Truthy(rec["IsPublished"]),
		"accessibility": AsInt(rec["Accessibility"], 0),
		"createdAt":     AsStr(rec["CreatedAt"]),
	}
}

func modapiListInventions(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	q := Casefold(strings.TrimSpace(c.Query("q")))
	limit := modapiLimit(c, 60)
	byInvention := modapiReportsByRef("invention")
	type scored struct {
		dto Obj
		id  int
	}
	found := []scored{}
	for _, it := range IterRecordItems(apiInventionsCategory) {
		rec := it.Record
		id := AsInt(rec["InventionId"], 0)
		if id == 0 {
			id = AsInt(it.ID, 0)
		}
		if id <= 0 {
			continue
		}
		dto := modapiInventionDTO(rec, byInvention[id], id)
		if q != "" {
			hay := Casefold(fmt.Sprintf("%s %s %d", AsStr(dto["name"]), AsStr(dto["creator"]), id))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		found = append(found, scored{dto: dto, id: id})
	}
	sort.SliceStable(found, func(i, j int) bool {
		ri, rj := AsInt(found[i].dto["reports"], 0), AsInt(found[j].dto["reports"], 0)
		if ri != rj {
			return ri > rj
		}
		return AsInt(found[i].dto["cheers"], 0) > AsInt(found[j].dto["cheers"], 0)
	})
	out := []any{}
	for _, f := range found {
		out = append(out, f.dto)
		if len(out) >= limit {
			break
		}
	}
	c.OK(Obj{"inventions": out, "count": len(out)})
}

func modapiInventionAction(c *Ctx) {
	s, ok := modapiRequire(c)
	if !ok {
		return
	}
	id := c.ParamInt("id")
	rec := ReadRecord(apiInventionsCategory, id)
	if rec == nil {
		modapiFail(c, 404, "invention not found")
		return
	}
	body := c.ObjBody()
	action := strings.ToLower(strings.TrimSpace(AsStr(body["action"])))
	note := adminTrunc(strings.TrimSpace(AsStr(body["note"])), 500)
	name := AsStr(rec["Name"])
	if name == "" {
		name = fmt.Sprintf("Invention #%d", id)
	}
	creatorID := AsInt(rec["CreatorPlayerId"], 0)
	if creatorID == 0 {
		creatorID = AsInt(rec["CreatorAccountId"], 0)
	}
	target := fmt.Sprintf("%s by @%s", name, modapiHandle(creatorID))

	message := ""
	switch action {
	case "takedown":
		DeleteRecord(apiInventionsCategory, id)
		modapiMarkRelatedReports("invention", id, s, "takedown", "actioned", note)
		message = fmt.Sprintf("Took down %s.", name)
	case "dismiss-reports":
		modapiMarkRelatedReports("invention", id, s, "dismiss", "dismissed", note)
		message = fmt.Sprintf("Dismissed reports on %s.", name)
	default:
		modapiFail(c, 400, "unknown action")
		return
	}
	modapiAudit(s, message[:len(message)-1], target, note)
	c.OK(Obj{"ok": true, "message": message})
}

// ---------- online + audit ----------

func modapiListOnline(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	reports := IterRecords(apiCategoryReports)
	priors := modapiReportCounts(reports)
	banned := modapiBannedAccounts(reports)
	presenceBy := modapiPresenceByAccount()

	out := []any{}
	for id, pres := range presenceBy {
		acc := modapiAccount(id)
		name := modapiDisplayName(id)
		handle := "@" + modapiHandle(id)
		roomName := modapiRoomName(AsInt(pres["RoomId"], 0))
		if roomName == "" {
			roomName = "Online — in menus"
		} else if AsInt(pres["RoomInstanceId"], 0) <= 0 {
			roomName = "Watch — browsing"
		}
		badge := ""
		switch {
		case banned[id]:
			badge = "BANNED"
		case priors[id] > 0:
			badge = fmt.Sprintf("%d report(s)", priors[id])
		case modapiRestrictionCount(id) > 0:
			badge = "restricted"
		}
		profileImage := fmt.Sprintf("identicon2/%d.png", id)
		if acc != nil {
			profileImage = accProfileImage(acc)
		}
		out = append(out, Obj{
			"accountId":    id,
			"name":         name,
			"handle":       handle,
			"room":         roomName,
			"badge":        badge,
			"profileImage": profileImage,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return AsStr(AsObj(out[i])["name"]) < AsStr(AsObj(out[j])["name"])
	})
	c.OK(Obj{"players": out, "count": len(out)})
}

func modapiListAudit(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	type row struct {
		t   time.Time
		dto Obj
	}
	rows := []row{}
	add := func(mod, action, target, details, at string) {
		t, _ := ParseISO(at)
		when := modapiAgeLabel(at)
		if when == "" {
			when = at
		}
		rows = append(rows, row{t: t, dto: Obj{
			"mod":     mod,
			"action":  action,
			"target":  target,
			"when":    when,
			"at":      at,
			"details": details,
		}})
	}
	for _, rec := range IterRecords(modAPIAuditCat) {
		mod := AsStr(rec["Username"])
		if mod == "" {
			mod = AsStr(rec["DiscordId"])
		}
		add(mod, AsStr(rec["Action"]), AsStr(rec["Target"]), AsStr(rec["Details"]), AsStr(rec["At"]))
	}
	// Include legacy /admin actions so history from before the panel
	// existed stays visible in one place.
	for _, rec := range IterRecords(adminAuditCategory) {
		mod := AsStr(rec["Username"])
		if mod == "" {
			if id := AsInt(rec["AccountId"], 0); id > 0 {
				mod = fmt.Sprintf("admin #%d", id)
			}
		}
		add(mod, AsStr(rec["Action"]), AsStr(rec["Details"]), "", AsStr(rec["At"]))
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].t.After(rows[j].t) })
	out := []any{}
	for _, r := range rows {
		out = append(out, r.dto)
		if len(out) >= 100 {
			break
		}
	}
	c.OK(Obj{"audit": out, "count": len(out)})
}

func modapiSummary(c *Ctx) {
	if _, ok := modapiRequire(c); !ok {
		return
	}
	reports := IterRecords(apiCategoryReports)
	open := 0
	for _, rec := range reports {
		if modapiReportStatus(rec) == "open" {
			open++
		}
	}
	actionedToday := 0
	for _, rec := range IterRecords(modAPIAuditCat) {
		if modapiIsToday(AsStr(rec["At"])) {
			actionedToday++
		}
	}
	c.OK(Obj{
		"openReports":   open,
		"actionedToday": actionedToday,
		"onlinePlayers": len(modapiPresenceByAccount()),
		"activeBans":    len(modapiBannedAccounts(reports)),
	})
}

func registerModapi(r *Router) {
	r.Get("/summary", modapiSummary)
	r.Get("/reports", modapiListReports)
	r.Post("/reports/{id:int}/action", modapiHandleReportAction)
	r.Get("/players", modapiListPlayers)
	r.Get("/players/{id:int}", modapiGetPlayer)
	r.Post("/players/{id:int}/action", modapiPlayerAction)
	r.Get("/rooms", modapiListRooms)
	r.Post("/rooms/{id:int}/action", modapiRoomAction)
	r.Get("/images", modapiListImages)
	r.Post("/images/{id:int}/action", modapiImageAction)
	r.Get("/inventions", modapiListInventions)
	r.Post("/inventions/{id:int}/action", modapiInventionAction)
	r.Get("/online", modapiListOnline)
	r.Get("/audit", modapiListAudit)
}
