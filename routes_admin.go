package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Admin browser panel, mounted under /admin (python routes/admin.py).
// HTML, redirects, cookie and audit/session records mirror the python code.

const (
	adminConfigFile       = "admin.json"
	adminCSSFile          = "admin.css"
	adminCookieName       = "recadmin_session"
	adminSessionsCategory = "admin_sessions"
	adminAuditCategory    = "admin_audit"
)

var (
	adminTokenRE     = regexp.MustCompile(`^[A-Za-z0-9_-]{20,200}$`)
	adminRecordKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	adminNav         = [][2]string{
		{"Dashboard", "/admin/"},
		{"Accounts", "/admin/accounts"},
		{"Rooms", "/admin/rooms"},
		{"Moderation", "/admin/moderation"},
		{"Economy", "/admin/economy"},
		{"Live", "/admin/live"},
		{"Clubs", "/admin/clubs"},
		{"AI", "/admin/ai"},
		{"Data", "/admin/data"},
		{"Audit", "/admin/audit"},
		{"Config", "/admin/config"},
	}
	adminManageableRoles = []string{"admin", "developer", "moderator", "screenshare", "betastudio"}
)

// adminRaw is an HTML fragment that must not be escaped again (python Raw).
type adminRaw string

type adminSession struct {
	token     string
	accountID int
	account   Obj
}

// adminText mirrors python _text: "" for None, else str(value).
func adminText(v any) string { return AsStr(v) }

// adminEscape mirrors html.escape(str, quote=True).
func adminEscape(v any) string {
	s := adminText(v)
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"\"", "&quot;",
		"'", "&#x27;",
	)
	return r.Replace(s)
}

// adminParsePyIntString mirrors python int(s) for a string (underscores ok).
func adminParsePyIntString(s string) (int, bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, false
	}
	start := 0
	if t[0] == '+' || t[0] == '-' {
		start = 1
		if len(t) == 1 {
			return 0, false
		}
	}
	digits := 0
	for i := start; i < len(t); i++ {
		ch := t[i]
		if ch >= '0' && ch <= '9' {
			digits++
			continue
		}
		if ch == '_' {
			if i == start || i == len(t)-1 {
				return 0, false
			}
			prev, next := t[i-1], t[i+1]
			if !(prev >= '0' && prev <= '9' && next >= '0' && next <= '9') {
				return 0, false
			}
			continue
		}
		return 0, false
	}
	if digits == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(t, "_", ""))
	if err != nil {
		return 0, false
	}
	return n, true
}

// adminAsInt mirrors python _as_int: int(str(value).strip()), else default.
func adminAsInt(v any, def int) int {
	switch t := v.(type) {
	case nil:
		return def
	case bool:
		return def
	case int:
		return t
	case int64:
		return int(t)
	case uint64:
		return int(t)
	case float64:
		// str(float) is "3.0"/"1e+16"/"inf"/"nan": python int() always fails.
		_ = t
		return def
	case json.Number:
		if n, ok := adminParsePyIntString(t.String()); ok {
			return n
		}
		return def
	case string:
		if n, ok := adminParsePyIntString(t); ok {
			return n
		}
		return def
	default:
		if n, ok := adminParsePyIntString(PyStr(v)); ok {
			return n
		}
		return def
	}
}

// adminAsBool mirrors python _as_bool.
func adminAsBool(v any) bool {
	if b, ok := v.(bool); ok && b {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(PyStr(v))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func adminPyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func adminNowISO() string { return IsoNoMicro(NowUTC()) }

// adminTrunc truncates by unicode code points (python slicing).
func adminTrunc(s string, n int) string {
	if n < 0 {
		n = 0
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// adminQuote mirrors urllib.parse.quote(s) with the default safe="/".
func adminQuote(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
			ch == '_' || ch == '.' || ch == '-' || ch == '~' || ch == '/' {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func adminHasTZ(s string) bool {
	t := strings.TrimSpace(s)
	idx := strings.IndexAny(t, "T ")
	if idx < 0 {
		return false
	}
	return strings.ContainsAny(t[idx+1:], "+-")
}

// adminExpired mirrors python _expired (missing lease = live).
func adminExpired(row Obj) bool {
	var expires any
	if v, ok := row["ExpiresAt"]; ok {
		expires = v
	} else {
		expires = row["expiresAt"]
	}
	nowF := float64(time.Now().UnixNano()) / 1e9
	switch t := expires.(type) {
	case bool: // python bool is an int subclass here
		f := 0.0
		if t {
			f = 1
		}
		return f <= nowF
	case int:
		return float64(t) <= nowF
	case int64:
		return float64(t) <= nowF
	case uint64:
		return float64(t) <= nowF
	case float64:
		return t <= nowF
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f <= nowF
		}
		return false
	}
	if !Truthy(expires) {
		return false
	}
	text := strings.ReplaceAll(adminText(expires), "Z", "+00:00")
	parsed, ok := ParseISO(text)
	if !ok {
		return false
	}
	if !adminHasTZ(text) {
		// python: naive datetime <= aware datetime raises TypeError (500).
		panic("can't compare offset-naive and offset-aware datetimes")
	}
	return !parsed.After(NowUTC())
}

func adminCell(v any) string {
	if r, ok := v.(adminRaw); ok {
		return string(r)
	}
	return adminEscape(v)
}

func adminTable(headers []string, rows [][]any, empty ...string) string {
	emptyText := "No records."
	if len(empty) > 0 {
		emptyText = empty[0]
	}
	if len(rows) == 0 {
		return "<p>" + adminEscape(emptyText) + "</p>"
	}
	var b strings.Builder
	b.WriteString("<table><tr>")
	for _, h := range headers {
		b.WriteString("<th>" + adminEscape(h) + "</th>")
	}
	b.WriteString("</tr>")
	for _, row := range rows {
		b.WriteString("<tr>")
		for _, cell := range row {
			b.WriteString("<td>" + adminCell(cell) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String()
}

func adminLink(url string, label any) adminRaw {
	return adminRaw(fmt.Sprintf("<a href=\"%s\">%s</a>", adminEscape(url), adminEscape(label)))
}

func adminInput(name, label string, value any, typ ...string) string {
	t := "text"
	if len(typ) > 0 {
		t = typ[0]
	}
	return fmt.Sprintf("<label>%s<input type=\"%s\" name=\"%s\" value=\"%s\"></label>",
		adminEscape(label), adminEscape(t), adminEscape(name), adminEscape(value))
}

func adminHidden(name string, value any) string {
	return fmt.Sprintf("<input type=\"hidden\" name=\"%s\" value=\"%s\">", adminEscape(name), adminEscape(value))
}

func adminTextarea(name, label string, value any) string {
	return fmt.Sprintf("<label>%s<textarea name=\"%s\">%s</textarea></label>",
		adminEscape(label), adminEscape(name), adminEscape(value))
}

func adminCheckbox(name, label string, checked bool) string {
	mark := ""
	if checked {
		mark = " checked"
	}
	return fmt.Sprintf("<label><input type=\"checkbox\" name=\"%s\" value=\"1\"%s> %s</label>",
		adminEscape(name), mark, adminEscape(label))
}

func adminForm(action, inner string, labelMethod ...string) adminRaw {
	label := "Save"
	method := "post"
	if len(labelMethod) > 0 {
		label = labelMethod[0]
	}
	if len(labelMethod) > 1 {
		method = labelMethod[1]
	}
	return adminRaw(fmt.Sprintf("<form method=\"%s\" action=\"%s\">%s<p><button type=\"submit\">%s</button></p></form>",
		adminEscape(method), adminEscape(action), inner, adminEscape(label)))
}

func adminButtonForm(action string, labelInner ...string) adminRaw {
	label := "Delete"
	inner := ""
	if len(labelInner) > 0 {
		label = labelInner[0]
	}
	if len(labelInner) > 1 {
		inner = labelInner[1]
	}
	return adminRaw(fmt.Sprintf("<form method=\"post\" action=\"%s\">%s<p><button type=\"submit\">%s</button></p></form>",
		adminEscape(action), inner, adminEscape(label)))
}

func adminJSONString(s string) string { return string(MarshalJSON(s)) }

// adminJSONValue mirrors json.dumps(v, ensure_ascii=False, default=str),
// compact (", "/": ") or indent=2. Go maps lose insertion order, so object
// keys are emitted sorted (see report caveat).
func adminJSONValue(v any, indent bool, level int) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return adminJSONString(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return pyFloatStr(t)
	case json.Number:
		return t.String()
	case Obj:
		keys := SortedKeys(t)
		if len(keys) == 0 {
			return "{}"
		}
		if indent {
			pad := strings.Repeat("  ", level+1)
			lines := make([]string, 0, len(keys))
			for _, k := range keys {
				lines = append(lines, pad+adminJSONString(k)+": "+adminJSONValue(t[k], indent, level+1))
			}
			return "{\n" + strings.Join(lines, ",\n") + "\n" + strings.Repeat("  ", level) + "}"
		}
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, adminJSONString(k)+": "+adminJSONValue(t[k], indent, level))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		if len(t) == 0 {
			return "[]"
		}
		if indent {
			pad := strings.Repeat("  ", level+1)
			lines := make([]string, 0, len(t))
			for _, e := range t {
				lines = append(lines, pad+adminJSONValue(e, indent, level+1))
			}
			return "[\n" + strings.Join(lines, ",\n") + "\n" + strings.Repeat("  ", level) + "]"
		}
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, adminJSONValue(e, indent, level))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []Obj:
		arr := make([]any, len(t))
		for i, e := range t {
			arr[i] = e
		}
		return adminJSONValue(arr, indent, level)
	case []string:
		arr := make([]any, len(t))
		for i, e := range t {
			arr[i] = e
		}
		return adminJSONValue(arr, indent, level)
	default:
		return adminJSONString(adminText(v))
	}
}

func adminJSONBlock(v any) string {
	return "<pre>" + adminEscape(adminJSONValue(v, true, 0)) + "</pre>"
}

func adminBack(c *Ctx, url string, message string, ok ...bool) {
	okFlag := true
	if len(ok) > 0 {
		okFlag = ok[0]
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	okInt := 0
	if okFlag {
		okInt = 1
	}
	c.Redirect(fmt.Sprintf("%s%smsg=%s&ok=%d", url, sep, adminQuote(message), okInt), 303)
}

func adminLoginRedirect(c *Ctx) { c.Redirect("/admin/login", 303) }

func adminPage(c *Ctx, title, body string, session *adminSession) {
	message := c.Query("msg")
	ok := c.Query("ok") != "0" // python default "1" when absent
	if !c.HasQuery("ok") {
		ok = true
	}
	messageHTML := ""
	if message != "" {
		cls := "ok"
		if !ok {
			cls = "error"
		}
		messageHTML = fmt.Sprintf("<p class=\"msg %s\">%s</p>", cls, adminEscape(message))
	}
	navParts := make([]string, 0, len(adminNav))
	for _, item := range adminNav {
		navParts = append(navParts, fmt.Sprintf("<a href=\"%s\">%s</a>", item[1], adminEscape(item[0])))
	}
	nav := strings.Join(navParts, " ")
	who := ""
	logout := ""
	if session == nil {
		who = "Not signed in."
	} else {
		username := ""
		if session.account != nil {
			username = adminText(session.account["username"])
		}
		if username == "" {
			username = "?"
		}
		who = fmt.Sprintf("Signed in as %s (#%d).", adminEscape(username), session.accountID)
		logout = "<form class=\"inline\" method=\"post\" action=\"/admin/logout\"><button type=\"submit\">Log out</button></form>"
	}
	htmlStr := "<!doctype html>\n" +
		"<html lang=\"en\"><head><meta charset=\"utf-8\">" +
		"<title>rec.run admin pannel</title>" +
		"<link rel=\"stylesheet\" href=\"/admin/style.css\"></head><body>\n" +
		"<h1>rec.run admin pannel</h1>\n" +
		"<div class=\"nav\">" + nav + "</div>\n" +
		"<p class=\"small\">" + who + " " + logout + "</p>\n" +
		messageHTML + "\n" +
		"<h2>" + adminEscape(title) + "</h2>\n" +
		body + "\n" +
		"</body></html>"
	c.Data(200, []byte(htmlStr), "text/html; charset=utf-8")
}

func adminNotFound(c *Ctx, session *adminSession, what string) {
	adminPage(c, "Not found", "<p>"+adminEscape(what)+"</p>", session)
}

// adminStaticJSON parses a bundled JSON file, {} when malformed (not dict/list).
func adminStaticJSON(name string) any {
	raw, ok := ReadStatic(name)
	if !ok || len(raw) == 0 {
		return Obj{}
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return Obj{}
	}
	switch v.(type) {
	case Obj, []any:
		return v
	default:
		return Obj{}
	}
}

func adminConfigJSON() Obj {
	data := adminStaticJSON(adminConfigFile)
	if o, ok := data.(Obj); ok {
		return o
	}
	if arr, ok := data.([]any); ok {
		return Obj{"accountIds": arr}
	}
	return Obj{}
}

// adminAllowedIDs reads static/admin.json on every call (no caching).
func adminAllowedIDs() map[int]bool {
	cfg := adminConfigJSON()
	var values any
	if v, ok := cfg["accountIds"]; ok {
		values = v
	} else if v2, ok2 := cfg["admins"]; ok2 {
		values = v2
	} else {
		values = []any{}
	}
	switch values.(type) {
	case string, int, int64, bool, json.Number:
		values = []any{values}
	}
	arr, ok := values.([]any)
	if !ok {
		return map[int]bool{}
	}
	allowed := map[int]bool{}
	for _, item := range arr {
		if id := adminAsInt(item, -1); id > 0 {
			allowed[id] = true
		}
	}
	return allowed
}

func adminSessionSeconds() int {
	hours := 12
	if s, ok := os.LookupEnv("ADMIN_SESSION_HOURS"); ok {
		if n, ok2 := adminParsePyIntString(s); ok2 {
			hours = n
		} else {
			hours = 12
		}
	}
	if hours < 60 {
		hours = 60
	}
	if hours > 720 {
		hours = 720
	}
	return hours * 3600
}

func adminSessionFromRequest(c *Ctx) *adminSession {
	cookie, err := c.R.Cookie(adminCookieName)
	if err != nil || cookie == nil {
		return nil
	}
	token := cookie.Value
	if !adminTokenRE.MatchString(token) {
		return nil
	}
	record := ReadRecord(adminSessionsCategory, token)
	if record == nil {
		return nil
	}
	if adminAsInt(record["expiresAt"], 0) <= int(NowUnix()) {
		DeleteRecord(adminSessionsCategory, token)
		return nil
	}
	accountID := adminAsInt(record["accountId"], 0)
	if accountID <= 0 || !adminAllowedIDs()[accountID] {
		return nil
	}
	account := ReadRecord("accounts", accountID)
	if account == nil {
		account = Obj{"accountId": accountID}
	}
	return &adminSession{token: token, accountID: accountID, account: account}
}

func adminRequireSession(c *Ctx) (*adminSession, bool) {
	s := adminSessionFromRequest(c)
	if s == nil {
		adminLoginRedirect(c)
		return nil, false
	}
	return s, true
}

func adminAudit(session *adminSession, action string, details ...string) {
	accountID := 0
	username := ""
	if session != nil {
		accountID = session.accountID
		if session.account != nil {
			username = adminText(session.account["username"])
		}
	}
	det := ""
	if len(details) > 0 {
		det = details[0]
	}
	entryID := NextNumericID(adminAuditCategory, 1)
	WriteRecord(adminAuditCategory, entryID, Obj{
		"Id":        entryID,
		"AccountId": accountID,
		"Username":  username,
		"Action":    action,
		"Details":   det,
		"At":        adminNowISO(),
	})
}

func adminStartSession(c *Ctx, accountID int, method string) {
	account := ReadRecord("accounts", accountID)
	if account == nil {
		account = Obj{"accountId": accountID}
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b) // secrets.token_urlsafe(32)
	lifetime := adminSessionSeconds()
	issuedAt := int(NowUnix())
	WriteRecord(adminSessionsCategory, token, Obj{
		"token":     token,
		"accountId": accountID,
		"username":  adminText(account["username"]),
		"issuedAt":  issuedAt,
		"expiresAt": issuedAt + lifetime,
		"method":    method,
	})
	adminAudit(&adminSession{accountID: accountID, account: account}, "login", method)
	http.SetCookie(c.W, &http.Cookie{
		Name:     adminCookieName,
		Value:    token,
		Path:     "/admin",
		MaxAge:   lifetime,
		Expires:  time.Unix(int64(issuedAt+lifetime), 0).UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	c.Redirect("/admin/", 303)
}

// adminFindLoginAccount resolves a login name: numeric id first, then username.
func adminFindLoginAccount(value any) Obj {
	raw := strings.TrimSpace(adminText(value))
	if raw == "" {
		return nil
	}
	if stripped := strings.TrimLeft(raw, "-"); stripped != "" && IsDigitStr(stripped) {
		n, ok := adminParsePyIntString(raw)
		if !ok {
			panic("invalid literal for int() with base 10: '" + raw + "'")
		}
		if byID := ReadRecord("accounts", n); byID != nil {
			return byID
		}
	}
	nameRaw := raw
	if strings.HasPrefix(raw, "@") {
		nameRaw = strings.TrimSpace(raw[1:])
	}
	name := Casefold(nameRaw)
	var matches []Obj
	for _, it := range IterRecordItems("accounts") {
		if Casefold(strings.TrimSpace(adminText(it.Record["username"]))) == name {
			matches = append(matches, it.Record)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return adminAsInt(matches[i]["accountId"], 0) < adminAsInt(matches[j]["accountId"], 0)
	})
	if len(matches) > 0 {
		return matches[0]
	}
	return nil
}

func adminGetOr(obj Obj, key string, def any) any {
	if v, ok := obj[key]; ok {
		return v
	}
	return def
}

func adminOrDash(v any) string {
	s := adminText(v)
	if s == "" {
		return "-"
	}
	return s
}

// adminFirstTruthy mirrors python `row.get(a) or row.get(b)`.
func adminFirstTruthy(row Obj, a, b string) any {
	if v := row[a]; Truthy(v) {
		return v
	}
	return row[b]
}

// adminRolesList mirrors [r for r in (v or []) if isinstance(r, str)].
func adminRolesList(v any) []string {
	if !Truthy(v) {
		return nil
	}
	switch t := v.(type) {
	case []any:
		out := []string{}
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		out := []string{}
		for _, r := range t {
			out = append(out, string(r))
		}
		return out
	}
	return nil
}

func adminFormHas(f url.Values, name string) bool {
	_, ok := f[name]
	return ok
}

func adminContainsString(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

func adminDeleteNamed(c *Ctx, category, key, back, label string) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	if !adminRecordKeyRE.MatchString(key) || !DeleteRecord(category, key) {
		adminBack(c, back, fmt.Sprintf("%s not found.", label), false)
		return
	}
	adminAudit(session, strings.ToLower(label)+" deleted", fmt.Sprintf("%s/%s", category, key))
	adminBack(c, back, fmt.Sprintf("%s deleted.", label))
}

func registerAdmin(r *Router) {
	r.Get("/style.css", adminGetStyle)
	r.Get("/login", adminGetLogin)
	r.Post("/login", adminPostLogin)
	r.Post("/login/password", adminPostLoginPassword)
	r.Post("/logout", adminPostLogout)
	r.Get("/", adminGetDashboard)
	r.Get("/accounts", adminGetAccounts)
	r.Get("/accounts/{account_id:int}", adminGetAccount)
	r.Post("/accounts/{account_id:int}/profile", adminPostAccountProfile)
	r.Post("/accounts/{account_id:int}/roles", adminPostAccountRoles)
	r.Post("/accounts/{account_id:int}/password", adminPostAccountPassword)
	r.Post("/accounts/{account_id:int}/restrictions", adminPostAccountRestriction)
	r.Post("/accounts/{account_id:int}/restrictions/{index:int}/delete", adminDeleteAccountRestriction)
	r.Post("/accounts/{account_id:int}/revoke", adminPostAccountRevoke)
	r.Post("/accounts/{account_id:int}/delete", adminPostAccountDelete)
	r.Get("/accounts/{account_id:int}/settings", adminGetPlayerSettings)
	r.Post("/accounts/{account_id:int}/settings", adminPostPlayerSetting)
	r.Post("/accounts/{account_id:int}/settings/delete", adminDeletePlayerSetting)
	r.Get("/rooms", adminGetRooms)
	r.Get("/rooms/{room_id:int}", adminGetRoom)
	r.Post("/rooms/{room_id:int}/edit", adminPostRoomEdit)
	r.Post("/rooms/{room_id:int}/delete", adminPostRoomDelete)
	r.Get("/moderation", adminGetModeration)
	r.Post("/moderation/reports/{key}/delete", adminDeleteReport)
	r.Post("/moderation/messages/{key}/delete", adminDeleteMessage)
	r.Post("/moderation/bans/{key}/delete", adminDeleteBan)
	r.Post("/moderation/ban", adminPostBan)
	r.Get("/economy", adminGetEconomy)
	r.Post("/economy/balances", adminPostBalance)
	r.Post("/economy/balances/delete", adminDeleteBalance)
	r.Get("/live", adminGetLive)
	r.Post("/live/instances/{key}/delete", adminDeleteInstance)
	r.Post("/live/presence/{key}/delete", adminDeletePresence)
	r.Post("/live/presence/clear", adminClearPresence)
	r.Get("/clubs", adminGetClubs)
	r.Get("/clubs/{club_id:int}", adminGetClub)
	r.Post("/clubs/{club_id:int}/edit", adminPostClubEdit)
	r.Post("/clubs/{club_id:int}/delete", adminPostClubDelete)
	r.Get("/ai", adminGetAI)
	r.Post("/ai/{account_id:int}", adminPostAI)
	r.Get("/data", adminGetData)
	r.Post("/data/delete", adminPostDataDelete)
	r.Get("/audit", adminGetAudit)
	r.Get("/config", adminGetConfig)
}

func adminGetStyle(c *Ctx) {
	css, ok := ReadStatic(adminCSSFile)
	if !ok {
		css = []byte{}
	}
	text := strings.ToValidUTF8(string(css), "�")
	c.Data(200, []byte(text), "text/css; charset=utf-8")
}

func adminGetLogin(c *Ctx) {
	passwordBox := "<div class=\"box\"><h3>Sign in with your in-game password</h3>" +
		string(adminForm("/admin/login/password",
			adminInput("username", "Username or account ID", "")+
				adminInput("password", "Password", "", "password"),
			"Sign in")) +
		"<p class=\"small\">If your account has no password yet, sign in with an " +
		"access token and use <code>Accounts → Manage → Set password</code>.</p></div>"
	tokenBox := "<div class=\"box\"><h3>Or sign in with an access token</h3>" +
		string(adminForm("/admin/login",
			adminInput("access_token", "In-game access token", "", "password"),
			"Sign in")) +
		"<p class=\"small\">Paste the <code>access_token</code> your game client received " +
		"from <code>/auth/connect/token</code> (with or without a <code>Bearer </code> prefix).</p></div>"
	body := passwordBox + tokenBox +
		"<p class=\"small\">Your account ID must be listed in <code>static/admin.json</code>.</p>"
	adminPage(c, "Sign in", body, nil)
}

func adminPostLogin(c *Ctx) {
	form := c.PostForm()
	token := strings.TrimSpace(form.Get("access_token"))
	if len(token) >= 7 && strings.EqualFold(token[:7], "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	var claims Obj
	if token != "" {
		claims = DecodeJWT(token)
	}
	accountID := 0
	if claims != nil {
		accountID = adminAsInt(claims["sub"], 0)
	}
	if accountID <= 0 {
		adminBack(c, "/admin/login", "Invalid or expired access token.", false)
		return
	}
	if !adminAllowedIDs()[accountID] {
		adminBack(c, "/admin/login", fmt.Sprintf("Account %d is not listed in static/admin.json.", accountID), false)
		return
	}
	adminStartSession(c, accountID, "Signed in with in-game access token")
}

func adminPostLoginPassword(c *Ctx) {
	form := c.PostForm()
	account := adminFindLoginAccount(form.Get("username"))
	accountID := 0
	if account != nil {
		accountID = adminAsInt(account["accountId"], 0)
	}
	var auth Obj
	if accountID > 0 {
		auth = ReadRecord("auth_accounts", accountID)
	}
	password := form.Get("password")
	hashHex, _ := auth["passwordHash"].(string)
	saltHex, _ := auth["passwordSalt"].(string)
	// auth may be nil: indexing a nil map is fine in Go, values are nil.
	if auth == nil || !VerifyPassword(password, hashHex, saltHex) {
		adminBack(c, "/admin/login", "Invalid username or password.", false)
		return
	}
	if !adminAllowedIDs()[accountID] {
		adminBack(c, "/admin/login", fmt.Sprintf("Account %d is not listed in static/admin.json.", accountID), false)
		return
	}
	adminStartSession(c, accountID, "Signed in with password")
}

func adminPostLogout(c *Ctx) {
	if session := adminSessionFromRequest(c); session != nil {
		adminAudit(session, "logout", "Signed out")
		DeleteRecord(adminSessionsCategory, session.token)
	}
	http.SetCookie(c.W, &http.Cookie{
		Name:    adminCookieName,
		Value:   "",
		Path:    "/admin",
		Expires: time.Unix(0, 0).UTC(),
		MaxAge:  -1,
	})
	c.Redirect("/admin/login", 303)
}

func adminGetDashboard(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	counts := map[string]int{}
	for _, category := range RecordCategories() {
		counts[category] = len(IterRecords(category))
	}
	presenceRows := IterRecordItems("match_presence")
	livePlayers := 0
	for _, it := range presenceRows {
		if !adminExpired(it.Record) {
			livePlayers++
		}
	}
	highlights := []struct {
		label string
		value int
	}{
		{"Accounts", counts["accounts"]},
		{"Rooms", counts["rooms"]},
		{"Room instances", counts["match_instances"]},
		{"Players online", livePlayers},
		{"Stored presence records", len(presenceRows)},
		{"Clubs", counts["clubs_records"]},
		{"Chat threads", counts["chat_threads"]},
		{"Chat messages", counts["chat_messages"]},
		{"Reports", counts["api_reports"]},
		{"Admin sessions", counts[adminSessionsCategory]},
	}
	var cards strings.Builder
	for _, h := range highlights {
		fmt.Fprintf(&cards, "<div class=\"box\"><b>%s</b>: %d</div>", adminEscape(h.label), h.value)
	}
	allowedIDs := []int{}
	for id := range adminAllowedIDs() {
		allowedIDs = append(allowedIDs, id)
	}
	sort.Ints(allowedIDs)
	allowedRows := [][]any{}
	for _, accountID := range allowedIDs {
		account := ReadRecord("accounts", accountID)
		if account == nil {
			account = Obj{}
		}
		mark := ""
		if accountID == session.accountID {
			mark = "you"
		}
		allowedRows = append(allowedRows, []any{
			accountID,
			adminOrDash(account["username"]),
			adminOrDash(account["displayName"]),
			mark,
		})
	}
	auditEntries := IterRecords(adminAuditCategory)
	sort.SliceStable(auditEntries, func(i, j int) bool {
		return adminAsInt(auditEntries[i]["Id"], 0) > adminAsInt(auditEntries[j]["Id"], 0)
	})
	if len(auditEntries) > 5 {
		auditEntries = auditEntries[:5]
	}
	auditRows := [][]any{}
	for _, entry := range auditEntries {
		auditRows = append(auditRows, []any{
			entry["At"],
			entry["Username"],
			entry["Action"],
			adminTrunc(adminText(entry["Details"]), 120),
		})
	}
	body := "<p>Server time: " + adminNowISO() + "</p>" +
		cards.String() +
		"<h3>Accounts allowed in the panel</h3>" +
		adminTable([]string{"ID", "Username", "Display name", ""}, allowedRows, "No allowed accounts.") +
		"<p class=\"small\">Edit <code>static/admin.json</code> to change this list.</p>" +
		"<h3>Recent admin activity</h3>" +
		adminTable([]string{"At", "By", "Action", "Details"}, auditRows, "No activity yet.")
	adminPage(c, "Dashboard", body, session)
}

func adminGetAccounts(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	query := Casefold(strings.TrimSpace(c.Query("q")))
	rows := [][]any{}
	for _, it := range IterRecordItems("accounts") {
		record := it.Record
		haystack := Casefold(strings.Join([]string{
			it.ID,
			adminText(record["username"]),
			adminText(record["displayName"]),
			adminText(record["email"]),
		}, " "))
		if query != "" && !strings.Contains(haystack, query) {
			continue
		}
		auth := ReadRecord("auth_accounts", it.ID)
		if auth == nil {
			auth = Obj{}
		}
		roles := strings.Join(adminRolesList(auth["roles"]), ", ")
		if roles == "" {
			roles = "-"
		}
		rows = append(rows, []any{
			it.ID,
			adminOrDash(record["username"]),
			adminOrDash(record["displayName"]),
			adminOrDash(record["email"]),
			roles,
			adminLink(fmt.Sprintf("/admin/accounts/%s", it.ID), "Manage"),
		})
	}
	search := adminForm("/admin/accounts", adminInput("q", "Search username, ID or email", query), "Search", "get")
	body := string(search) + adminTable(
		[]string{"ID", "Username", "Display name", "Email", "Roles", ""}, rows, "No accounts found.")
	adminPage(c, "Accounts", body, session)
}

func adminGetAccount(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	account := ReadRecord("accounts", accountID)
	if account == nil {
		adminNotFound(c, session, "Account not found.")
		return
	}
	auth := ReadRecord("auth_accounts", accountID)
	if auth == nil {
		auth = Obj{}
	}
	roles := adminRolesList(auth["roles"])
	var restrictions []any
	if arr, isList := auth["restrictions"].([]any); isList {
		restrictions = arr
	}
	refreshCount := 0
	for _, row := range IterRecords("auth_refresh") {
		if adminAsInt(row["accountId"], 0) == accountID && !Truthy(row["used"]) {
			refreshCount++
		}
	}
	balances := []Obj{}
	for _, row := range IterRecords("econ_balances") {
		if adminAsInt(row["AccountId"], 0) == accountID {
			balances = append(balances, row)
		}
	}
	ownedRooms := []Obj{}
	for _, row := range IterRecords("rooms") {
		if adminAsInt(row["CreatorAccountId"], 0) == accountID {
			ownedRooms = append(ownedRooms, row)
		}
	}
	presence := ReadRecord("match_presence", accountID)
	settings := ReadRecord("playersettings", accountID)
	if settings == nil {
		settings = Obj{}
	}
	settingsKeys := 0
	if sv := settings["Settings"]; Truthy(sv) {
		switch t := sv.(type) {
		case Obj:
			settingsKeys = len(t)
		case []any:
			settingsKeys = len(t)
		case string:
			settingsKeys = len([]rune(t))
		default:
			panic(fmt.Sprintf("object of type '%T' has no len()", sv))
		}
	}
	passwordSet := "no"
	if Truthy(auth["passwordHash"]) {
		passwordSet = "yes"
	}
	rolesText := strings.Join(roles, ", ")
	if rolesText == "" {
		rolesText = "-"
	}
	details := [][]any{
		{"Account ID", accountID},
		{"Username", adminText(account["username"])},
		{"Display name", adminText(account["displayName"])},
		{"Email", adminText(account["email"])},
		{"Bio", adminText(account["bio"])},
		{"Birthday", adminText(account["birthday"])},
		{"Created", adminText(account["createdAt"])},
		{"Junior / Deleted / Plus", adminPyBool(Truthy(account["isJunior"])) + " / " +
			adminPyBool(Truthy(account["isDeleted"])) + " / " + adminPyBool(Truthy(account["hasPlus"]))},
		{"Profile / banner image", adminText(account["profileImage"]) + " / " + adminText(account["bannerImage"])},
		{"Display emoji", adminText(account["displayEmoji"])},
		{"Identity / pronoun flags", fmt.Sprintf("%d / %d", adminAsInt(account["identityFlags"], 0), adminAsInt(account["personalPronouns"], 0))},
		{"Username changes left", adminAsInt(account["availableUsernameChanges"], 0)},
		{"Password set", passwordSet},
		{"Roles", rolesText},
		{"Active refresh tokens", refreshCount},
		{"Player settings keys", settingsKeys},
	}

	profileFields := [][2]string{
		{"username", "Username"},
		{"displayName", "Display name"},
		{"email", "Email"},
		{"birthday", "Birthday"},
		{"profileImage", "Profile image"},
		{"bannerImage", "Banner image"},
		{"displayEmoji", "Display emoji"},
		{"identityFlags", "Identity flags"},
		{"personalPronouns", "Pronoun flags"},
		{"availableUsernameChanges", "Username changes left"},
	}
	var profileInputs strings.Builder
	for _, f := range profileFields {
		profileInputs.WriteString(adminInput(f[0], f[1], account[f[0]]))
	}
	profileInputs.WriteString(adminTextarea("bio", "Bio", account["bio"]))
	profileInputs.WriteString(adminCheckbox("isJunior", "Junior", Truthy(account["isJunior"])))
	profileInputs.WriteString(adminCheckbox("isDeleted", "Deleted", Truthy(account["isDeleted"])))
	profileInputs.WriteString(adminCheckbox("hasPlus", "Plus", Truthy(account["hasPlus"])))

	restrictionRows := [][]any{}
	for index, rowAny := range restrictions {
		row := AsObj(rowAny)
		rowText := func(key string) string {
			if row == nil {
				return ""
			}
			return adminText(row[key])
		}
		restrictionRows = append(restrictionRows, []any{
			index,
			rowText("Name"),
			rowText("Description"),
			adminOrDash(adminRowValue(row, "EndDate")),
			adminButtonForm(fmt.Sprintf("/admin/accounts/%d/restrictions/%d/delete", accountID, index), "Remove"),
		})
	}
	balanceRows := [][]any{}
	for _, row := range balances {
		balanceRows = append(balanceRows, []any{
			adminAsInt(row["CurrencyType"], 0),
			adminAsInt(row["Platform"], 0),
			adminAsInt(row["Balance"], 0),
			adminText(row["ModifiedAt"]),
		})
	}
	roomRows := [][]any{}
	for _, row := range ownedRooms {
		if len(roomRows) >= 20 {
			break
		}
		roomRows = append(roomRows, []any{
			adminAsInt(row["RoomId"], 0),
			adminText(row["Name"]),
			adminText(row["PublishState"]),
		})
	}
	presenceText := "offline"
	if Truthy(presence) {
		presenceText = adminJSONBlock(presence)
	}
	body := adminTable([]string{"Field", "Value"}, details) +
		"<h3>Profile</h3>" +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/profile", accountID), profileInputs.String(), "Save profile")) +
		"<h3>Roles</h3>" +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/roles", accountID),
			adminInput("roles", "Roles (comma separated)", strings.Join(roles, ", "))+
				"<p class=\"small\">Known roles: "+strings.Join(adminManageableRoles, ", ")+"</p>",
			"Save roles")) +
		"<h3>Restrictions</h3>" +
		adminTable([]string{"#", "Name", "Description", "Ends", ""}, restrictionRows, "No restrictions.") +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/restrictions", accountID),
			adminInput("name", "Name", "Manual restriction")+
				adminInput("description", "Description", "")+
				adminInput("endDate", "End date (ISO, optional)", "")+
				adminInput("reportCategory", "Report category (optional)", ""),
			"Add restriction")) +
		"<h3>Related records</h3>" +
		adminTable([]string{"Currency", "Platform", "Balance", "Modified"}, balanceRows, "No balances.") +
		adminTable([]string{"Room ID", "Name", "Publish state"}, roomRows, "No rooms created.") +
		"<p>Presence: " + presenceText + "</p>" +
		"<p>" + string(adminLink(fmt.Sprintf("/admin/accounts/%d/settings", accountID), "Edit player settings")) + "</p>" +
		"<h3>Set or reset password</h3>" +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/password", accountID),
			adminInput("password", "New password", "", "password")+
				"<p class=\"small\">Stored with the same PBKDF2 hash as the game service. Existing refresh tokens are revoked.</p>",
			"Save password")) +
		"<h3>Sessions and account deletion</h3>" +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/revoke", accountID), "",
			fmt.Sprintf("Revoke %d refresh token(s) and admin sessions", refreshCount))) +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/delete", accountID),
			adminInput("confirm", fmt.Sprintf("Type the account ID (%d) to confirm", accountID), "", "number")+
				"<p class=\"small\">Deletes the account, auth record, settings, presence and tokens. Rooms and other content are kept.</p>",
			"Delete account"))
	adminPage(c, fmt.Sprintf("Account %d", accountID), body, session)
}

func adminRowValue(row Obj, key string) any {
	if row == nil {
		return nil
	}
	return row[key]
}

func adminPostAccountProfile(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	account := ReadRecord("accounts", accountID)
	if account == nil {
		adminBack(c, "/admin/accounts", "Account not found.", false)
		return
	}
	form := c.PostForm()
	changed := []string{}
	for _, name := range []string{"username", "displayName", "email", "birthday", "bio", "profileImage", "bannerImage", "displayEmoji"} {
		if adminFormHas(form, name) {
			account[name] = adminTrunc(strings.TrimSpace(form.Get(name)), 255)
			changed = append(changed, name)
		}
	}
	for _, name := range []string{"identityFlags", "personalPronouns", "availableUsernameChanges"} {
		if adminFormHas(form, name) {
			account[name] = adminAsInt(form.Get(name), 0)
			changed = append(changed, name)
		}
	}
	for _, name := range []string{"isJunior", "isDeleted", "hasPlus"} {
		account[name] = adminFormHas(form, name)
		changed = append(changed, name)
	}
	WriteRecord("accounts", accountID, account)
	adminAudit(session, "account profile", fmt.Sprintf("Account %d: %s", accountID, strings.Join(changed, ", ")))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Profile saved.")
}

func adminPostAccountRoles(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	auth := ReadRecord("auth_accounts", accountID)
	if len(auth) == 0 { // python `or {"accountId": ...}` (also empty dict)
		auth = Obj{"accountId": accountID}
	}
	form := c.PostForm()
	roles := []any{}
	seen := []string{}
	for _, part := range strings.Split(form.Get("roles"), ",") {
		role := strings.ToLower(strings.TrimSpace(part))
		if role != "" && !adminContainsString(seen, role) {
			seen = append(seen, role)
			roles = append(roles, role)
		}
	}
	auth["roles"] = roles
	WriteRecord("auth_accounts", accountID, auth)
	rolesText := strings.Join(seen, ", ")
	if rolesText == "" {
		rolesText = "none"
	}
	adminAudit(session, "account roles", fmt.Sprintf("Account %d: %s", accountID, rolesText))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Roles saved. They apply on next token issue.")
}

func adminPostAccountPassword(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	if ReadRecord("accounts", accountID) == nil {
		adminBack(c, "/admin/accounts", "Account not found.", false)
		return
	}
	form := c.PostForm()
	password := form.Get("password")
	if strings.TrimSpace(password) == "" {
		adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Password cannot be empty.", false)
		return
	}
	digest, salt := HashPassword(password)
	auth := ReadRecord("auth_accounts", accountID)
	if len(auth) == 0 {
		auth = Obj{"accountId": accountID}
	}
	auth["passwordHash"] = digest
	auth["passwordSalt"] = salt
	WriteRecord("auth_accounts", accountID, auth)
	for _, it := range IterRecordItems("auth_refresh") {
		row := it.Record
		if adminAsInt(row["accountId"], 0) == accountID && !Truthy(row["used"]) {
			row["used"] = true
			WriteRecord("auth_refresh", it.ID, row)
		}
	}
	adminAudit(session, "password changed", fmt.Sprintf("Account %d", accountID))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Password saved. Existing refresh tokens were revoked.")
}

func adminPostAccountRestriction(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	auth := ReadRecord("auth_accounts", accountID)
	if len(auth) == 0 {
		auth = Obj{"accountId": accountID}
	}
	form := c.PostForm()
	restrictions, isList := auth["restrictions"].([]any)
	if !isList {
		restrictions = []any{}
	}
	name := adminTrunc(strings.TrimSpace(form.Get("name")), 120)
	if name == "" {
		name = "Manual restriction"
	}
	var endDate any
	if v := strings.TrimSpace(form.Get("endDate")); v != "" {
		endDate = v
	}
	var associatedID any
	if session.accountID != 0 {
		associatedID = session.accountID
	}
	var associatedUsername any
	if session.account != nil {
		if v := adminText(session.account["username"]); v != "" {
			associatedUsername = v
		}
	}
	var reportCategory any
	if v := strings.TrimSpace(form.Get("reportCategory")); v != "" {
		reportCategory = v
	}
	restrictions = append(restrictions, Obj{
		"AccountId":                 accountID,
		"Name":                      name,
		"Description":               adminTrunc(strings.TrimSpace(form.Get("description")), 500),
		"EndDate":                   endDate,
		"AssociatedAccountId":       associatedID,
		"AssociatedAccountUsername": associatedUsername,
		"ReportCategory":            reportCategory,
		"DisplayReason":             nil,
	})
	auth["restrictions"] = restrictions
	WriteRecord("auth_accounts", accountID, auth)
	adminAudit(session, "restriction added", fmt.Sprintf("Account %d", accountID))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Restriction added.")
}

func adminDeleteAccountRestriction(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	index := c.ParamInt("index")
	auth := ReadRecord("auth_accounts", accountID)
	var restrictions []any
	isList := false
	if auth != nil {
		restrictions, isList = auth["restrictions"].([]any)
	}
	if !isList || index < 0 || index >= len(restrictions) {
		adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Restriction not found.", false)
		return
	}
	removed := restrictions[index]
	restrictions = append(restrictions[:index], restrictions[index+1:]...)
	auth["restrictions"] = restrictions
	WriteRecord("auth_accounts", accountID, auth)
	adminAudit(session, "restriction removed", fmt.Sprintf("Account %d: %s", accountID, PyStr(removed)))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Restriction removed.")
}

func adminPostAccountRevoke(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	count := 0
	for _, it := range IterRecordItems("auth_refresh") {
		row := it.Record
		if adminAsInt(row["accountId"], 0) == accountID && !Truthy(row["used"]) {
			row["used"] = true
			WriteRecord("auth_refresh", it.ID, row)
			count++
		}
	}
	for _, it := range IterRecordItems(adminSessionsCategory) {
		if adminAsInt(it.Record["accountId"], 0) == accountID && it.ID != session.token {
			DeleteRecord(adminSessionsCategory, it.ID)
		}
	}
	adminAudit(session, "tokens revoked", fmt.Sprintf("Account %d: %d refresh token(s)", accountID, count))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), fmt.Sprintf("Revoked %d refresh token(s).", count))
}

func adminPostAccountDelete(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	form := c.PostForm()
	if adminAsInt(form.Get("confirm"), -1) != accountID {
		adminBack(c, fmt.Sprintf("/admin/accounts/%d", accountID), "Confirmation ID does not match.", false)
		return
	}
	adminAudit(session, "account deleted", fmt.Sprintf("Account %d (%s)", accountID, adminText(adminGetOr(ReadRecord("accounts", accountID), "username", nil))))
	for _, category := range []string{"accounts", "auth_accounts", "playersettings", "match_presence", "presence"} {
		DeleteRecord(category, accountID)
	}
	for _, it := range IterRecordItems("auth_refresh") {
		if adminAsInt(it.Record["accountId"], 0) == accountID {
			DeleteRecord("auth_refresh", it.ID)
		}
	}
	for _, it := range IterRecordItems(adminSessionsCategory) {
		if adminAsInt(it.Record["accountId"], 0) == accountID {
			DeleteRecord(adminSessionsCategory, it.ID)
		}
	}
	adminBack(c, "/admin/accounts", fmt.Sprintf("Account %d deleted.", accountID))
}

func adminGetPlayerSettings(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	record := ReadRecord("playersettings", accountID)
	if record == nil {
		record = Obj{}
	}
	settings := AsObj(record["Settings"])
	if settings == nil {
		settings = Obj{}
	}
	rows := [][]any{}
	for _, key := range SortedKeys(settings) {
		rows = append(rows, []any{
			key,
			adminText(settings[key]),
			adminButtonForm(fmt.Sprintf("/admin/accounts/%d/settings/delete", accountID), "Delete", adminHidden("key", key)),
		})
	}
	body := "<p class=\"small\">" + string(adminLink(fmt.Sprintf("/admin/accounts/%d", accountID), "Back to account")) + "</p>" +
		adminTable([]string{"Key", "Value", ""}, rows, "No player settings stored.") +
		"<h3>Add or update a setting</h3>" +
		string(adminForm(fmt.Sprintf("/admin/accounts/%d/settings", accountID),
			adminInput("key", "Key", "")+adminInput("value", "Value", ""), "Save setting"))
	adminPage(c, fmt.Sprintf("Player settings #%d", accountID), body, session)
}

func adminPostPlayerSetting(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	form := c.PostForm()
	key := adminTrunc(strings.TrimSpace(form.Get("key")), 200)
	if key == "" {
		adminBack(c, fmt.Sprintf("/admin/accounts/%d/settings", accountID), "Key is required.", false)
		return
	}
	record := ReadRecord("playersettings", accountID)
	if len(record) == 0 {
		record = Obj{"PlayerId": accountID, "Settings": Obj{}}
	}
	settings := AsObj(record["Settings"])
	if settings == nil {
		settings = Obj{}
		record["Settings"] = settings
	}
	record["PlayerId"] = accountID
	settings[key] = form.Get("value")
	record["Settings"] = settings
	WriteRecord("playersettings", accountID, record)
	adminAudit(session, "player setting", fmt.Sprintf("Account %d: %s", accountID, key))
	adminBack(c, fmt.Sprintf("/admin/accounts/%d/settings", accountID), "Setting saved.")
}

func adminDeletePlayerSetting(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	form := c.PostForm()
	key := form.Get("key")
	record := ReadRecord("playersettings", accountID)
	if record == nil {
		record = Obj{}
	}
	if settings := AsObj(record["Settings"]); settings != nil {
		if _, present := settings[key]; present {
			delete(settings, key)
			record["Settings"] = settings
			WriteRecord("playersettings", accountID, record)
			adminAudit(session, "player setting removed", fmt.Sprintf("Account %d: %s", accountID, key))
		}
	}
	adminBack(c, fmt.Sprintf("/admin/accounts/%d/settings", accountID), "Setting deleted.")
}

func adminGetRooms(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	query := Casefold(strings.TrimSpace(c.Query("q")))
	rows := [][]any{}
	for _, it := range IterRecordItems("rooms") {
		room := it.Record
		nameForSearch := ""
		if v, present := room["Name"]; present {
			nameForSearch = PyStr(v)
		}
		haystack := Casefold(fmt.Sprintf("%s %s", it.ID, nameForSearch))
		if query != "" && !strings.Contains(haystack, query) {
			continue
		}
		rows = append(rows, []any{
			it.ID,
			adminText(room["Name"]),
			adminAsInt(room["CreatorAccountId"], 0),
			adminAsInt(room["PublishState"], 0),
			adminAsInt(room["State"], 0),
			adminLink(fmt.Sprintf("/admin/rooms/%s", it.ID), "Manage"),
		})
	}
	search := adminForm("/admin/rooms", adminInput("q", "Search room ID or name", query), "Search", "get")
	body := string(search) + adminTable(
		[]string{"ID", "Name", "Creator", "Publish", "State", ""}, rows, "No rooms found.")
	adminPage(c, "Rooms", body, session)
}

func adminGetRoom(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	roomID := c.ParamInt("room_id")
	room := ReadRecord("rooms", roomID)
	if room == nil {
		adminNotFound(c, session, "Room not found.")
		return
	}
	subrooms := [][]any{}
	for _, row := range IterRecords("room_subrooms") {
		if adminAsInt(row["RoomId"], 0) == roomID {
			subrooms = append(subrooms, []any{
				adminAsInt(row["SubRoomId"], 0),
				adminText(row["Name"]),
				adminAsInt(row["MaxPlayers"], 0),
			})
		}
	}
	instances := [][]any{}
	for _, row := range IterRecords("match_instances") {
		if adminAsInt(row["roomId"], 0) == roomID {
			instances = append(instances, []any{
				adminAsInt(row["roomInstanceId"], 0),
				adminText(row["name"]),
				adminText(row["photonRegion"]),
				adminAsInt(row["maxCapacity"], 0),
			})
		}
	}
	intFields := [][2]string{
		{"warningMask", "Warning mask"},
		{"state", "State"},
		{"publishState", "Publish state"},
		{"minLevel", "Min level"},
		{"ageRating", "Age rating"},
	}
	boolFields := [][2]string{
		{"excludeFromLists", "Exclude from lists"},
		{"excludeFromSearch", "Exclude from search"},
		{"supportsScreens", "Screens"},
		{"supportsJuniors", "Juniors"},
		{"supportsWalkVR", "Walk VR"},
		{"supportsTeleportVR", "Teleport VR"},
		{"supportsVRLow", "Low VR"},
		{"supportsQuest2", "Quest 2"},
		{"supportsMobile", "Mobile"},
		{"supportsLevelVoting", "Level voting"},
		{"isRRO", "RRO"},
		{"isRecRoomApproved", "Rec Room approved"},
	}
	keyMap := map[string]string{}
	for _, f := range append(append([][2]string{}, intFields...), boolFields...) {
		keyMap[f[0]] = strings.ToUpper(f[0][:1]) + f[0][1:]
	}
	var edit strings.Builder
	edit.WriteString(adminInput("name", "Name", adminGetOr(room, "Name", "")))
	edit.WriteString(adminInput("description", "Description", adminGetOr(room, "Description", "")))
	edit.WriteString(adminInput("imageName", "Image name", adminGetOr(room, "ImageName", "")))
	for _, f := range intFields {
		edit.WriteString(adminInput(f[0], f[1], adminGetOr(room, keyMap[f[0]], "")))
	}
	for _, f := range boolFields {
		edit.WriteString(adminCheckbox(f[0], f[1], adminAsBool(room[keyMap[f[0]]])))
	}
	body := adminJSONBlock(room) +
		"<h3>Subrooms</h3>" +
		adminTable([]string{"ID", "Name", "Max players"}, subrooms, "No subrooms.") +
		"<h3>Instances</h3>" +
		adminTable([]string{"Instance", "Name", "Region", "Capacity"}, instances, "No instances.") +
		"<h3>Edit room</h3>" +
		string(adminForm(fmt.Sprintf("/admin/rooms/%d/edit", roomID), edit.String(), "Save room")) +
		"<h3>Delete room</h3>" +
		string(adminForm(fmt.Sprintf("/admin/rooms/%d/delete", roomID),
			adminCheckbox("confirm", "I understand this deletes the room and its related records", false),
			"Delete room"))
	adminPage(c, fmt.Sprintf("Room %d", roomID), body, session)
}

func adminPostRoomEdit(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	roomID := c.ParamInt("room_id")
	room := ReadRecord("rooms", roomID)
	if room == nil {
		adminBack(c, "/admin/rooms", "Room not found.", false)
		return
	}
	form := c.PostForm()
	for _, pair := range [][2]string{{"name", "Name"}, {"description", "Description"}, {"imageName", "ImageName"}} {
		if adminFormHas(form, pair[0]) {
			room[pair[1]] = adminTrunc(strings.TrimSpace(form.Get(pair[0])), 500)
		}
	}
	for _, name := range []string{"warningMask", "state", "publishState", "minLevel", "ageRating"} {
		if adminFormHas(form, name) {
			room[strings.ToUpper(name[:1])+name[1:]] = adminAsInt(form.Get(name), 0)
		}
	}
	for _, name := range []string{
		"excludeFromLists", "excludeFromSearch", "supportsScreens", "supportsJuniors",
		"supportsWalkVR", "supportsTeleportVR", "supportsVRLow", "supportsQuest2",
		"supportsMobile", "supportsLevelVoting", "isRRO", "isRecRoomApproved",
	} {
		room[strings.ToUpper(name[:1])+name[1:]] = adminFormHas(form, name)
	}
	WriteRecord("rooms", roomID, room)
	adminAudit(session, "room edited", fmt.Sprintf("Room %d", roomID))
	adminBack(c, fmt.Sprintf("/admin/rooms/%d", roomID), "Room saved.")
}

func adminPostRoomDelete(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	roomID := c.ParamInt("room_id")
	form := c.PostForm()
	if !adminFormHas(form, "confirm") {
		adminBack(c, fmt.Sprintf("/admin/rooms/%d", roomID), "Confirm the deletion first.", false)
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
			owner := adminAsInt(ownerVal, -1)
			if owner == roomID || (category == "rooms" && it.ID == strconv.Itoa(roomID)) {
				DeleteRecord(category, it.ID)
				deleted++
			}
		}
	}
	adminAudit(session, "room deleted", fmt.Sprintf("Room %d: %d record(s)", roomID, deleted))
	adminBack(c, "/admin/rooms", fmt.Sprintf("Deleted room %d and %d related record(s).", roomID, deleted))
}

func adminGetModeration(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	reports := [][]any{}
	for _, it := range IterRecordItems("api_reports") {
		row := it.Record
		reports = append(reports, []any{
			it.ID,
			adminText(adminFirstTruthy(row, "Category", "category")),
			adminText(adminFirstTruthy(row, "ReporterAccountId", "AccountId")),
			adminText(adminFirstTruthy(row, "ReportedAccountId", "TargetAccountId")),
			adminButtonForm(fmt.Sprintf("/admin/moderation/reports/%s/delete", adminQuote(it.ID)), "Delete"),
		})
	}
	messageItems := IterRecordItems("chat_messages")
	sort.SliceStable(messageItems, func(i, j int) bool { return messageItems[i].ID > messageItems[j].ID })
	if len(messageItems) > 100 {
		messageItems = messageItems[:100]
	}
	messages := [][]any{}
	for _, it := range messageItems {
		row := it.Record
		messages = append(messages, []any{
			it.ID,
			adminAsInt(row["chatThreadId"], 0),
			adminAsInt(row["senderPlayerId"], 0),
			adminTrunc(adminText(row["contents"]), 160),
			adminButtonForm(fmt.Sprintf("/admin/moderation/messages/%s/delete", adminQuote(it.ID)), "Delete"),
		})
	}
	bans := [][]any{}
	for _, it := range IterRecordItems("room_bans") {
		row := it.Record
		bans = append(bans, []any{
			it.ID,
			adminAsInt(row["RoomId"], 0),
			adminAsInt(row["BannedPlayerId"], 0),
			adminOrDash(row["Reason"]),
			adminButtonForm(fmt.Sprintf("/admin/moderation/bans/%s/delete", adminQuote(it.ID)), "Unban"),
		})
	}
	restricted := [][]any{}
	for _, it := range IterRecordItems("auth_accounts") {
		arr, isList := it.Record["restrictions"].([]any)
		if !isList || len(arr) == 0 {
			continue
		}
		account := ReadRecord("accounts", it.ID)
		username := ""
		if account != nil {
			username = adminText(account["username"])
		}
		if username == "" {
			username = "-"
		}
		restricted = append(restricted, []any{
			it.ID,
			username,
			len(arr),
			adminLink(fmt.Sprintf("/admin/accounts/%s", it.ID), "Manage"),
		})
	}
	banForm := adminForm("/admin/moderation/ban",
		adminInput("roomId", "Room ID", "", "number")+
			adminInput("accountId", "Account ID", "", "number")+
			adminInput("reason", "Reason", "")+
			adminInput("durationMinutes", "Duration in minutes (0 = permanent)", "0", "number")+
			adminInput("banMask", "Ban mask", "0", "number"),
		"Ban player from room")
	body := "<h3>Reports</h3>" +
		adminTable([]string{"ID", "Category", "Reporter", "Reported", ""}, reports, "No reports.") +
		"<h3>Chat messages</h3>" +
		adminTable([]string{"ID", "Thread", "Sender", "Contents", ""}, messages, "No chat messages.") +
		"<h3>Room bans</h3>" +
		adminTable([]string{"ID", "Room", "Account", "Reason", ""}, bans, "No room bans.") +
		string(banForm) +
		"<h3>Accounts with restrictions</h3>" +
		adminTable([]string{"ID", "Username", "Count", ""}, restricted, "No restricted accounts.")
	adminPage(c, "Moderation", body, session)
}

func adminDeleteReport(c *Ctx) {
	adminDeleteNamed(c, "api_reports", c.Param("key"), "/admin/moderation", "Report")
}

func adminDeleteMessage(c *Ctx) {
	adminDeleteNamed(c, "chat_messages", c.Param("key"), "/admin/moderation", "Message")
}

func adminDeleteBan(c *Ctx) {
	adminDeleteNamed(c, "room_bans", c.Param("key"), "/admin/moderation", "Ban")
}

func adminPostBan(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	form := c.PostForm()
	roomID := adminAsInt(form.Get("roomId"), -1)
	accountID := adminAsInt(form.Get("accountId"), -1)
	if roomID <= 0 || accountID <= 0 {
		adminBack(c, "/admin/moderation", "A valid room ID and account ID are required.", false)
		return
	}
	duration := adminAsInt(form.Get("durationMinutes"), 0)
	if duration < 0 {
		duration = 0
	}
	var expires any
	if duration != 0 {
		expires = IsoNoMicro(time.Unix(NowUnix()+int64(duration)*60, 0).UTC())
	}
	key := fmt.Sprintf("%d_%d", roomID, accountID)
	reason := adminTrunc(strings.TrimSpace(form.Get("reason")), 500)
	var reasonVal any
	if reason != "" {
		reasonVal = reason
	}
	WriteRecord("room_bans", key, Obj{
		"RoomId":              roomID,
		"BannedPlayerId":      accountID,
		"BanMask":             adminAsInt(form.Get("banMask"), 0),
		"BannedByAccountId":   session.accountID,
		"CreatedAt":           adminNowISO(),
		"BanStartTime":        adminNowISO(),
		"Reason":              reasonVal,
		"ExpiresAt":           expires,
		"BanEndTime":          expires,
		"Status":              0,
		"UnbannedByAccountId": nil,
		"Active":              true,
		"History":             []any{},
	})
	adminAudit(session, "room ban added", fmt.Sprintf("Room %d, account %d", roomID, accountID))
	adminBack(c, "/admin/moderation", "Player banned from room.")
}

func adminGetEconomy(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	balances := [][]any{}
	for _, it := range IterRecordItems("econ_balances") {
		row := it.Record
		balances = append(balances, []any{
			it.ID,
			adminAsInt(row["AccountId"], 0),
			adminAsInt(row["CurrencyType"], 0),
			adminAsInt(row["Platform"], 0),
			adminAsInt(row["Balance"], 0),
			adminButtonForm("/admin/economy/balances/delete", "Delete", adminHidden("key", it.ID)),
		})
	}
	economyCategories := []string{}
	for _, name := range RecordCategories() {
		if strings.HasPrefix(name, "econ_") {
			economyCategories = append(economyCategories, name)
		}
	}
	counts := [][]any{}
	for _, name := range economyCategories {
		counts = append(counts, []any{name, len(IterRecords(name))})
	}
	setForm := adminForm("/admin/economy/balances",
		adminInput("accountId", "Account ID", "", "number")+
			adminInput("currencyType", "Currency type", "2", "number")+
			adminInput("platform", "Platform", "-2", "number")+
			adminInput("amount", "Amount", "0", "number")+
			adminInput("mode", "Mode (set or add)", "set"),
		"Save balance")
	body := adminTable([]string{"Category", "Records"}, counts, "No economy records.") +
		"<h3>Balances</h3>" +
		adminTable([]string{"Key", "Account", "Currency", "Platform", "Balance", ""}, balances, "No balances.") +
		"<h3>Set or adjust a balance</h3>" +
		string(setForm)
	adminPage(c, "Economy", body, session)
}

func adminPostBalance(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	form := c.PostForm()
	accountID := adminAsInt(form.Get("accountId"), -1)
	currency := adminAsInt(form.Get("currencyType"), 0)
	platform := adminAsInt(form.Get("platform"), -2)
	if accountID <= 0 {
		adminBack(c, "/admin/economy", "A valid account ID is required.", false)
		return
	}
	key := fmt.Sprintf("%d__%d__%d", accountID, currency, platform)
	existing := ReadRecord("econ_balances", key)
	if existing == nil {
		existing = Obj{}
	}
	current := adminAsInt(existing["Balance"], 0)
	amount := adminAsInt(form.Get("amount"), 0)
	balance := amount
	if strings.ToLower(strings.TrimSpace(form.Get("mode"))) == "add" {
		balance = current + amount
	}
	WriteRecord("econ_balances", key, Obj{
		"AccountId":    accountID,
		"CurrencyType": currency,
		"Platform":     platform,
		"Balance":      balance,
		"ModifiedAt":   adminNowISO(),
	})
	adminAudit(session, "balance changed", fmt.Sprintf("Account %d, currency %d: %d", accountID, currency, balance))
	adminBack(c, "/admin/economy", "Balance saved.")
}

func adminDeleteBalance(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	form := c.PostForm()
	key := form.Get("key")
	if !DeleteRecord("econ_balances", key) {
		adminBack(c, "/admin/economy", "Balance not found.", false)
		return
	}
	adminAudit(session, "balance deleted", key)
	adminBack(c, "/admin/economy", "Balance deleted.")
}

func adminGetLive(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	instances := [][]any{}
	for _, it := range IterRecordItems("match_instances") {
		row := it.Record
		instances = append(instances, []any{
			it.ID,
			adminText(row["name"]),
			adminAsInt(row["roomId"], 0),
			adminText(row["photonRegion"]),
			adminAsInt(row["maxCapacity"], 0),
			adminButtonForm(fmt.Sprintf("/admin/live/instances/%s/delete", adminQuote(it.ID)), "Delete"),
		})
	}
	showExpired := c.Query("show") == "all"
	presenceRows := [][]any{}
	liveCount := 0
	expiredCount := 0
	for _, it := range IterRecordItems("match_presence") {
		row := it.Record
		state := "live"
		if adminExpired(row) {
			state = "expired"
		}
		if state == "live" {
			liveCount++
		} else {
			expiredCount++
			if !showExpired {
				continue
			}
		}
		username := ""
		if account := ReadRecord("accounts", adminAsInt(row["AccountId"], 0)); account != nil {
			username = adminText(account["username"])
		}
		if username == "" {
			username = "-"
		}
		presenceRows = append(presenceRows, []any{
			it.ID,
			adminAsInt(row["AccountId"], 0),
			username,
			adminAsInt(row["RoomId"], 0),
			adminAsInt(row["RoomInstanceId"], 0),
			adminText(row["ExpiresAt"]),
			state,
			adminButtonForm(fmt.Sprintf("/admin/live/presence/%s/delete", adminQuote(it.ID)), "Kick"),
		})
	}
	summary := fmt.Sprintf("%d live, %d expired. ", liveCount, expiredCount)
	if expiredCount != 0 {
		toggle := "/admin/live?show=all"
		label := "Show expired"
		if showExpired {
			toggle = "/admin/live"
			label = "Hide expired"
		}
		summary += string(adminLink(toggle, label))
	}
	body := "<h3>Room instances</h3>" +
		adminTable([]string{"ID", "Name", "Room", "Region", "Capacity", ""}, instances, "No instances.") +
		"<h3>Player presence</h3>" +
		"<p>" + summary + "</p>" +
		adminTable(
			[]string{"Account", "ID", "Username", "Room", "Instance", "Expires", "State", ""},
			presenceRows,
			"Nobody is online.",
		) +
		string(adminForm("/admin/live/presence/clear", "",
			fmt.Sprintf("Clear %d expired presence record(s)", expiredCount)))
	adminPage(c, "Live", body, session)
}

func adminDeleteInstance(c *Ctx) {
	adminDeleteNamed(c, "match_instances", c.Param("key"), "/admin/live", "Instance")
}

func adminDeletePresence(c *Ctx) {
	adminDeleteNamed(c, "match_presence", c.Param("key"), "/admin/live", "Presence")
}

func adminClearPresence(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	count := 0
	for _, it := range IterRecordItems("match_presence") {
		if adminExpired(it.Record) {
			DeleteRecord("match_presence", it.ID)
			count++
		}
	}
	adminAudit(session, "presence cleared", fmt.Sprintf("%d expired record(s)", count))
	adminBack(c, "/admin/live", fmt.Sprintf("Cleared %d expired presence record(s).", count))
}

func adminGetClubs(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	query := Casefold(strings.TrimSpace(c.Query("q")))
	rows := [][]any{}
	for _, it := range IterRecordItems("clubs_records") {
		club := it.Record
		nameForSearch := ""
		if v, present := club["Name"]; present {
			nameForSearch = PyStr(v)
		}
		if query != "" && !strings.Contains(Casefold(fmt.Sprintf("%s %s", it.ID, nameForSearch)), query) {
			continue
		}
		rows = append(rows, []any{
			it.ID,
			adminText(club["Name"]),
			adminAsInt(club["CreatorAccountId"], 0),
			adminText(club["Category"]),
			adminAsInt(club["Visibility"], 0),
			adminLink(fmt.Sprintf("/admin/clubs/%s", it.ID), "Manage"),
		})
	}
	search := adminForm("/admin/clubs", adminInput("q", "Search club ID or name", query), "Search", "get")
	body := string(search) + adminTable(
		[]string{"ID", "Name", "Creator", "Category", "Visibility", ""}, rows, "No clubs found.")
	adminPage(c, "Clubs", body, session)
}

func adminGetClub(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	clubID := c.ParamInt("club_id")
	club := ReadRecord("clubs_records", clubID)
	if club == nil {
		adminNotFound(c, session, "Club not found.")
		return
	}
	members := [][]any{}
	for _, row := range IterRecords("clubs_members") {
		if adminAsInt(row["ClubId"], 0) == clubID {
			members = append(members, []any{
				adminText(row["AccountId"]),
				adminText(row["Role"]),
				adminText(row["JoinedAt"]),
			})
		}
	}
	var edit strings.Builder
	edit.WriteString(adminInput("name", "Name", adminGetOr(club, "Name", "")))
	edit.WriteString(adminTextarea("description", "Description", adminGetOr(club, "Description", "")))
	edit.WriteString(adminInput("category", "Category", adminGetOr(club, "Category", "")))
	edit.WriteString(adminInput("visibility", "Visibility", adminGetOr(club, "Visibility", 0), "number"))
	edit.WriteString(adminInput("joinability", "Joinability", adminGetOr(club, "Joinability", 1), "number"))
	edit.WriteString(adminInput("minLevel", "Min level", adminGetOr(club, "MinLevel", 0), "number"))
	edit.WriteString(adminInput("state", "State", adminGetOr(club, "State", 0), "number"))
	edit.WriteString(adminInput("mainImageName", "Main image", adminGetOr(club, "MainImageName", "")))
	edit.WriteString(adminCheckbox("allowJuniors", "Allow juniors", adminAsBool(club["AllowJuniors"])))
	edit.WriteString(adminCheckbox("isRRO", "RRO", adminAsBool(club["IsRRO"])))
	body := adminJSONBlock(club) +
		"<h3>Members</h3>" +
		adminTable([]string{"Account", "Role", "Joined"}, members, "No members.") +
		"<h3>Edit club</h3>" +
		string(adminForm(fmt.Sprintf("/admin/clubs/%d/edit", clubID), edit.String(), "Save club")) +
		"<h3>Delete club</h3>" +
		string(adminForm(fmt.Sprintf("/admin/clubs/%d/delete", clubID),
			adminCheckbox("confirm", "I understand this deletes the club and its related records", false),
			"Delete club"))
	adminPage(c, fmt.Sprintf("Club %d", clubID), body, session)
}

func adminPostClubEdit(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	clubID := c.ParamInt("club_id")
	club := ReadRecord("clubs_records", clubID)
	if club == nil {
		adminBack(c, "/admin/clubs", "Club not found.", false)
		return
	}
	form := c.PostForm()
	for _, pair := range [][2]string{
		{"name", "Name"}, {"description", "Description"},
		{"category", "Category"}, {"mainImageName", "MainImageName"},
	} {
		if adminFormHas(form, pair[0]) {
			club[pair[1]] = adminTrunc(strings.TrimSpace(form.Get(pair[0])), 500)
		}
	}
	for _, pair := range [][2]string{
		{"visibility", "Visibility"}, {"joinability", "Joinability"},
		{"minLevel", "MinLevel"}, {"state", "State"},
	} {
		if adminFormHas(form, pair[0]) {
			club[pair[1]] = adminAsInt(form.Get(pair[0]), 0)
		}
	}
	club["AllowJuniors"] = adminFormHas(form, "allowJuniors")
	club["IsRRO"] = adminFormHas(form, "isRRO")
	WriteRecord("clubs_records", clubID, club)
	adminAudit(session, "club edited", fmt.Sprintf("Club %d", clubID))
	adminBack(c, fmt.Sprintf("/admin/clubs/%d", clubID), "Club saved.")
}

func adminPostClubDelete(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	clubID := c.ParamInt("club_id")
	form := c.PostForm()
	if !adminFormHas(form, "confirm") {
		adminBack(c, fmt.Sprintf("/admin/clubs/%d", clubID), "Confirm the deletion first.", false)
		return
	}
	deleted := 0
	for _, category := range RecordCategories() {
		for _, it := range IterRecordItems(category) {
			if adminAsInt(it.Record["ClubId"], -1) == clubID ||
				(category == "clubs_records" && it.ID == strconv.Itoa(clubID)) {
				DeleteRecord(category, it.ID)
				deleted++
			}
		}
	}
	adminAudit(session, "club deleted", fmt.Sprintf("Club %d: %d record(s)", clubID, deleted))
	adminBack(c, "/admin/clubs", fmt.Sprintf("Deleted club %d and %d related record(s).", clubID, deleted))
}

func adminGetAI(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	rows := [][]any{}
	for _, it := range IterRecordItems("ai_access") {
		record := it.Record
		username := ""
		if account := ReadRecord("accounts", it.ID); account != nil {
			username = adminText(account["username"])
		}
		if username == "" {
			username = "-"
		}
		form := adminForm(fmt.Sprintf("/admin/ai/%s", it.ID),
			adminCheckbox("roomieAiAccess", "Roomie AI", adminAsBool(record["RoomieAiAccess"]))+
				adminCheckbox("gameAiAccess", "Game AI", adminAsBool(record["GameAiAccess"]))+
				adminCheckbox("roomieCompanionBuild", "Companion build", adminAsBool(record["RoomieCompanionBuild"]))+
				adminInput("lastGameAiRoomId", "Last AI room", adminGetOr(record, "LastGameAiRoomId", ""))+
				adminInput("gameAiErrorId", "AI error id", adminGetOr(record, "GameAiErrorId", "")),
			"Save")
		rows = append(rows, []any{it.ID, username, form})
	}
	balances := [][]any{}
	for _, it := range IterRecordItems("ai_balances") {
		balances = append(balances, []any{it.ID, adminJSONBlock(it.Record)})
	}
	body := "<h3>Access flags</h3>" +
		adminTable([]string{"Account", "Username", "Settings"}, rows, "No AI access records.") +
		"<h3>Balances</h3>" +
		adminTable([]string{"Account", "Record"}, balances, "No AI balances.")
	adminPage(c, "AI", body, session)
}

func adminPostAI(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	accountID := c.ParamInt("account_id")
	record := ReadRecord("ai_access", accountID)
	if len(record) == 0 {
		record = Obj{"AccountId": accountID}
	}
	form := c.PostForm()
	record["AccountId"] = accountID
	record["RoomieAiAccess"] = adminFormHas(form, "roomieAiAccess")
	record["GameAiAccess"] = adminFormHas(form, "gameAiAccess")
	record["RoomieCompanionBuild"] = adminFormHas(form, "roomieCompanionBuild")
	record["LastGameAiRoomId"] = adminAsInt(form.Get("lastGameAiRoomId"), 0)
	var errorID any
	if v := adminTrunc(strings.TrimSpace(form.Get("gameAiErrorId")), 200); v != "" {
		errorID = v
	}
	record["GameAiErrorId"] = errorID
	record["UpdatedAt"] = adminNowISO()
	WriteRecord("ai_access", accountID, record)
	adminAudit(session, "AI access changed", fmt.Sprintf("Account %d", accountID))
	adminBack(c, "/admin/ai", "AI access saved.")
}

func adminGetData(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	categories := RecordCategories()
	selected := c.Query("category")
	if !adminContainsString(categories, selected) {
		if len(categories) > 0 {
			selected = categories[0]
		} else {
			selected = ""
		}
	}
	var options strings.Builder
	for _, name := range categories {
		sel := ""
		if name == selected {
			sel = " selected"
		}
		fmt.Fprintf(&options, "<option value=\"%s\"%s>%s</option>", adminEscape(name), sel, adminEscape(name))
	}
	picker := adminForm("/admin/data",
		fmt.Sprintf("<label>Category<select name=\"category\">%s</select></label>", options.String()),
		"Open", "get")
	rows := [][]any{}
	if selected != "" {
		for _, it := range IterRecordItems(selected) {
			preview := adminJSONValue(it.Record, false, 0)
			rows = append(rows, []any{
				it.ID,
				adminTrunc(preview, 180),
				adminButtonForm("/admin/data/delete", "Apply",
					adminHidden("category", selected)+
						adminHidden("id", it.ID)+
						adminCheckbox("confirm", "Delete", false)),
			})
		}
	}
	body := string(picker) + adminTable([]string{"Record ID", "Preview", ""}, rows, "No records in this category.")
	title := selected
	if title == "" {
		title = "-"
	}
	adminPage(c, "Data: "+title, body, session)
}

func adminPostDataDelete(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	form := c.PostForm()
	category := form.Get("category")
	key := form.Get("id")
	back := fmt.Sprintf("/admin/data?category=%s", adminQuote(category))
	if !adminFormHas(form, "confirm") {
		adminBack(c, back, "Tick the confirm box first.", false)
		return
	}
	if !adminContainsString(RecordCategories(), category) || !adminRecordKeyRE.MatchString(key) {
		adminBack(c, back, "Invalid category or record ID.", false)
		return
	}
	if !DeleteRecord(category, key) {
		adminBack(c, back, "Record not found.", false)
		return
	}
	adminAudit(session, "record deleted", fmt.Sprintf("%s/%s", category, key))
	adminBack(c, back, fmt.Sprintf("Deleted %s/%s.", category, key))
}

func adminGetAudit(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	entries := IterRecords(adminAuditCategory)
	sort.SliceStable(entries, func(i, j int) bool {
		return adminAsInt(entries[i]["Id"], 0) > adminAsInt(entries[j]["Id"], 0)
	})
	if len(entries) > 300 {
		entries = entries[:300]
	}
	rows := [][]any{}
	for _, entry := range entries {
		rows = append(rows, []any{
			adminAsInt(entry["Id"], 0),
			adminText(entry["At"]),
			adminOrDash(entry["Username"]),
			adminText(entry["Action"]),
			adminText(entry["Details"]),
		})
	}
	adminPage(c, "Audit log", adminTable([]string{"#", "At", "By", "Action", "Details"}, rows), session)
}

func adminGetConfig(c *Ctx) {
	session, ok := adminRequireSession(c)
	if !ok {
		return
	}
	sessionHours := adminSessionSeconds() / 3600
	jwtText := "local fallback (data/auth/jwt_secret.json)"
	if os.Getenv("JWT_SECRET") != "" {
		jwtText = "set"
	}
	body := "<h3>Allowed account IDs</h3>" +
		adminJSONBlock(adminConfigJSON()) +
		"<p class=\"small\">Edit <code>static/admin.json</code> and reload this page. " +
		"It accepts <code>{\"accountIds\": [1, 2]}</code> or a plain list " +
		"<code>[1, 2]</code>. Changes take effect on the next request, and " +
		"signed-in accounts lose access as soon as their ID is removed.</p>" +
		"<h3>Session</h3>" +
		adminTable([]string{"Setting", "Value"}, [][]any{
			{"Cookie", adminCookieName},
			{"Lifetime", fmt.Sprintf("%d hour(s)", sessionHours)},
			{"JWT_SECRET", jwtText},
			{"Allowlist file", "static/admin.json"},
		}) +
		"<h3>Static files</h3>" +
		adminTable([]string{"File", "Contents"}, [][]any{
			{"photon.json", adminJSONBlock(adminStaticJSON("photon.json"))},
			{"voice.json", adminJSONBlock(adminStaticJSON("voice.json"))},
			{"versions.json", adminJSONBlock(adminStaticJSON("versions.json"))},
		})
	adminPage(c, "Configuration", body, session)
}
