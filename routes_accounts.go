package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Mirrors routes/accounts.py (mounted under /accounts).

const (
	accCategory               = "accounts"
	accDefaultCreatedAt       = "2020-01-01T00:00:00Z"
	accDefaultBirthday        = "2000-01-01T00:00:00Z"
	accDefaultUsernameChanges = 3
	accCodeTTLSeconds         = 30 * 60
	accCodeCooldownSeconds    = 2 * 60
)

var accWhitelistedEmojis = []string{
	"😀",
	"😂",
	"🥰",
	"😍",
	"😎",
	"🥳",
	"😭",
	"😡",
	"🤔",
	"😴",
	"🤩",
	"😇",
	"👍",
	"👎",
	"👏",
	"🙌",
	"❤️",
	"💛",
	"💚",
	"💙",
	"🔥",
	"✨",
	"🎉",
	"💯",
	"🎮",
	"🏆",
	"🍕",
	"⚽",
	"🌟",
	"🚀",
}

var (
	accDisplayNameRE = regexp.MustCompile(`^[A-Za-z0-9 .,'!?_&()#@:+\-]{1,15}$`)
	accUsernameRE    = regexp.MustCompile(`^[A-Za-z0-9]{1,50}$`)
	accEmailRE       = regexp.MustCompile("^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+$")
	accDigitsRE      = regexp.MustCompile(`^[0-9]+$`)
)

func registerAccounts(r *Router) {
	r.Get("/", accGetIndex)
	r.Get("/emojiConfig/whitelistedEmojis", accGetEmojiConfigWhitelistedEmojis)
	r.Get("/account/me", accGetAccountMe)
	r.Get("/parentalcontrol/me", accGetParentalcontrolMe)
	r.Get("/account/search", accGetAccountSearch)
	r.Get("/account/username/{name}", accGetAccountUsernameByName)
	r.Get("/account", accGetAccount)
	r.Get("/account/bulk", accGetAccountBulk)
	r.Post("/account/bulk", accPostAccountBulk)
	r.Get("/account/all", accGetAccountAll)
	r.Get("/account/{id}/bio", accGetAccountByIDBio)
	r.Get("/accountprivacysettings/{id}", accGetAccountPrivacySettingsByID)
	r.Post("/account/create", accPostAccountCreate)
	r.Get("/account/{id}", accGetAccountByID)
	r.Put("/account/me/displayname", accPutAccountMeDisplayname)
	r.Put("/account/me/username", accPutAccountMeUsername)
	r.Post("/account/me/email", accPostAccountMeEmail)
	r.Get("/account/me/email/pending", accGetAccountMeEmailPending)
	r.Post("/account/me/email/confirm", accPostAccountMeEmailConfirm)
	r.Post("/account/me/phone", accPostAccountMePhone)
	r.Put("/account/me/identityflags", accPutAccountMeIdentityflags)
	r.Put("/account/me/personalpronouns", accPutAccountMePersonalpronouns)
	r.Put("/account/me/bio", accPutAccountMeBio)
	r.Put("/account/me/emoji", accPutAccountMeEmoji)
	r.Put("/account/me/bannerimage", accPutAccountMeBannerimage)
	r.Put("/account/me/profileimage", accPutAccountMeProfileimage)
}

// ---------------------------------------------------------------------------
// Helpers (mirroring the python module helpers; _b64decode/_authenticate/
// _has_plus are provided by Authenticate/c.Auth/IsPlus, _as_int by AsInt,
// _now_iso by IsoNoMicro(NowUTC()), _is_pure by ProfanityIsPure)
// ---------------------------------------------------------------------------

func accStrOrEmpty(v any) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return ""
}

func accStrOrDefault(v any, def string) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return def
}

// accParsePyIntStr mirrors python int(s) for a string: optional surrounding
// whitespace/sign, digits with single underscores between digits.
func accParsePyIntStr(s string) (int, bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, false
	}
	sign := 1
	rest := t
	if rest[0] == '+' {
		rest = rest[1:]
	} else if rest[0] == '-' {
		sign = -1
		rest = rest[1:]
	}
	if rest == "" {
		return 0, false
	}
	var b strings.Builder
	prevUnderscore := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if ch == '_' {
			if i == 0 || i == len(rest)-1 || prevUnderscore {
				return 0, false
			}
			prevUnderscore = true
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, false
		}
		prevUnderscore = false
		b.WriteByte(ch)
	}
	if b.Len() == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(b.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return sign * int(n), true
}

func accParseAccountID(value string) (int, bool) {
	return accParsePyIntStr(value)
}

// accIsPyNumber mirrors isinstance(v, (int, float)) in python, where bool
// is a subclass of int.
func accIsPyNumber(v any) bool {
	switch v.(type) {
	case bool, int, int64, uint64, float64, json.Number:
		return true
	default:
		return false
	}
}

func accNowFloat() float64 {
	return float64(NowUTC().UnixNano()) / 1e9
}

func accRandBelow(n int64) int64 {
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		panic(err)
	}
	return v.Int64()
}

// accQueryInt reads a typed int query param with a default; a present but
// unparsable value is a FastAPI-style 422 (written to c).
func accQueryInt(c *Ctx, name string, def int) (int, bool) {
	if !c.HasQuery(name) {
		return def, true
	}
	raw := c.Query(name)
	n, ok := accParsePyIntStr(raw)
	if !ok {
		c.ValidationError([]string{"query", name}, "Input should be a valid integer, unable to parse string as an integer", "int_parsing", raw)
		return 0, false
	}
	return n, true
}

// accFormValue reads a FastAPI Form("") field. The request body has already
// been buffered by the router, so multipart fields come from AllUploads and
// urlencoded fields from the buffered body.
func accFormValue(c *Ctx, name string) string {
	ct := c.R.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		for _, u := range c.AllUploads() {
			if u.Name == name {
				return string(u.Data)
			}
		}
		return ""
	}
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		vals, _ := url.ParseQuery(string(c.Body()))
		return vals.Get(name)
	}
	return c.FormValue(name)
}

func accFormIDs(c *Ctx) []string {
	ct := c.R.Header.Get("Content-Type")
	if strings.Contains(ct, "form") {
		if strings.Contains(ct, "multipart/form-data") {
			out := []string{}
			for _, u := range c.AllUploads() {
				if u.Name == "id" {
					out = append(out, string(u.Data))
				}
			}
			return out
		}
		vals, _ := url.ParseQuery(string(c.Body()))
		out := []string{}
		out = append(out, vals["id"]...)
		return out
	}
	if ct == "" {
		raw := c.Body()
		if len(raw) > 0 {
			vals, _ := url.ParseQuery(string(raw))
			out := []string{}
			out = append(out, vals["id"]...)
			return out
		}
	}
	return []string{}
}

func accDefaultAccount(accountID int) Obj {
	return Obj{
		"accountId":                accountID,
		"username":                 "",
		"displayName":              "",
		"profileImage":             fmt.Sprintf("identicon2/%d.png", accountID),
		"bannerImage":              "",
		"displayEmoji":             "",
		"isJunior":                 false,
		"platforms":                0,
		"personalPronouns":         0,
		"identityFlags":            0,
		"createdAt":                accDefaultCreatedAt,
		"email":                    "",
		"birthday":                 accDefaultBirthday,
		"availableUsernameChanges": accDefaultUsernameChanges,
		"isDeleted":                false,
		"bio":                      "",
		"phone":                    "",
		"pendingEmail":             nil,
		"emailCode":                nil,
		"emailCodeSentTo":          nil,
		"emailCodeStage":           nil,
		"emailCodeIssuedAt":        nil,
		"lastEmailCodeAt":          nil,
		"lastRequestedEmail":       "",
	}
}

func accNormalize(record Obj, accountID int) Obj {
	normalized := accDefaultAccount(accountID)
	for k, v := range record {
		normalized[k] = v
	}
	normalized["accountId"] = accountID
	return normalized
}

func accLoadAccount(accountID int) Obj {
	stored := ReadRecord(accCategory, accountID)
	if stored != nil {
		return accNormalize(stored, accountID)
	}
	return accDefaultAccount(accountID)
}

func accSaveAccount(record Obj) {
	WriteRecord(accCategory, AsInt(record["accountId"], 0), record)
}

func accStoredAccounts() []Obj {
	accounts := []Obj{}
	for _, record := range IterRecords(accCategory) {
		accountID := AsInt(record["accountId"], 0)
		if accountID != 0 {
			accounts = append(accounts, accNormalize(record, accountID))
		}
	}
	return accounts
}

// accProfileImage resolves the profile image to serve: accounts without a
// custom image (unset, or the legacy DefaultProfileImage.jpg placeholder)
// fall back to their identicon at /img/identicon2/{accountId}.png. Stored
// identicon/ values (the pre-RGBA-fix path, now edge-cached as undecodable
// RGB PNGs) are normalised to identicon2/ as well.
func accProfileImage(record Obj) string {
	if v := accStrOrEmpty(record["profileImage"]); v != "" && v != "DefaultProfileImage.jpg" {
		if strings.HasPrefix(v, "identicon/") {
			return fmt.Sprintf("identicon2/%d.png", AsInt(record["accountId"], 0))
		}
		return v
	}
	return fmt.Sprintf("identicon2/%d.png", AsInt(record["accountId"], 0))
}

func accPublicDTO(record Obj) Obj {
	return Obj{
		"accountId":        AsInt(record["accountId"], 0),
		"username":         accStrOrEmpty(record["username"]),
		"displayName":      accStrOrEmpty(record["displayName"]),
		"profileImage":     accProfileImage(record),
		"bannerImage":      accStrOrEmpty(record["bannerImage"]),
		"displayEmoji":     accStrOrEmpty(record["displayEmoji"]),
		"isJunior":         Truthy(record["isJunior"]),
		"platforms":        AsInt(record["platforms"], 0),
		"personalPronouns": AsInt(record["personalPronouns"], 0),
		"identityFlags":    AsInt(record["identityFlags"], 0),
		"createdAt":        accStrOrDefault(record["createdAt"], accDefaultCreatedAt),
	}
}

func accSelfDTO(record Obj) Obj {
	dto := accPublicDTO(record)
	dto["email"] = accStrOrEmpty(record["email"])
	dto["birthday"] = accDefaultBirthday
	dto["availableUsernameChanges"] = AsInt(record["availableUsernameChanges"], accDefaultUsernameChanges)
	isDeleted := Truthy(record["isDeleted"])
	dto["isDeleted"] = isDeleted
	if isDeleted {
		dto["deletedAt"] = accStrOrDefault(record["deletedAt"], accDefaultCreatedAt)
	}
	return dto
}

func accFindByUsername(username string) Obj {
	name := strings.TrimSpace(username)
	if strings.HasPrefix(name, "@") {
		name = name[1:]
	}
	name = Casefold(strings.TrimSpace(name))
	if name == "" {
		return nil
	}
	matches := []Obj{}
	for _, record := range accStoredAccounts() {
		if Casefold(accStrOrEmpty(record["username"])) == name {
			matches = append(matches, record)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return AsInt(matches[i]["accountId"], 0) < AsInt(matches[j]["accountId"], 0)
	})
	if len(matches) == 0 {
		return nil
	}
	return matches[0]
}

func accIsPure(text string) bool {
	return ProfanityIsPure(text, false)
}

func accValidDisplayName(value string) bool {
	return accDisplayNameRE.MatchString(value) && accIsPure(value)
}

func accValidUsername(value string) bool {
	return accUsernameRE.MatchString(value) && accIsPure(value)
}

func accValidEmail(value string) bool {
	if n := utf8.RuneCountInString(value); n <= 0 || n > 254 {
		return false
	}
	local := strings.SplitN(value, "@", 2)[0]
	if utf8.RuneCountInString(local) > 64 {
		return false
	}
	return accEmailRE.MatchString(value)
}

func accRandomUsername() string {
	used := map[string]bool{}
	for _, record := range accStoredAccounts() {
		used[Casefold(accStrOrEmpty(record["username"]))] = true
	}
	for {
		candidate := RandomUsernameCandidate()
		if !used[Casefold(candidate)] {
			return candidate
		}
	}
}

func accClearEmailStage(record Obj) {
	record["pendingEmail"] = nil
	record["emailCode"] = nil
	record["emailCodeSentTo"] = nil
	record["emailCodeStage"] = nil
	record["emailCodeIssuedAt"] = nil
}

func accLogEmailCode(record Obj) {
	fmt.Printf("[accounts] confirmation code %s sent to %s (https://accounts.recflare.net/confirm-email)\n", PyStr(record["emailCode"]), PyStr(record["emailCodeSentTo"]))
}

// accPendingState returns (pending, sentTo), clearing a lapsed code.
func accPendingState(record Obj) (any, any) {
	if !Truthy(record["emailCode"]) || !Truthy(record["pendingEmail"]) {
		return nil, nil
	}
	issued := record["emailCodeIssuedAt"]
	if accIsPyNumber(issued) && accNowFloat()-AsFloat(issued, 0) > accCodeTTLSeconds {
		accClearEmailStage(record)
		return nil, nil
	}
	var sentTo any
	if Truthy(record["emailCodeSentTo"]) {
		sentTo = AsStr(record["emailCodeSentTo"])
	}
	return AsStr(record["pendingEmail"]), sentTo
}

func accEmailError(c *Ctx, message string) {
	c.JSON(400, Obj{"success": false, "error": message})
}

func accBulkResponse(values []string) []any {
	result := []any{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if accountID, ok := accParseAccountID(part); ok {
				result = append(result, accPublicDTO(accLoadAccount(accountID)))
			}
		}
	}
	return result
}

func accIsWhitelistedEmoji(value string) bool {
	for _, e := range accWhitelistedEmojis {
		if e == value {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func accGetIndex(c *Ctx) {
	c.OK(Obj{"service": "accounts", "status": "ok"})
}

func accGetEmojiConfigWhitelistedEmojis(c *Ctx) {
	out := make([]string, len(accWhitelistedEmojis))
	copy(out, accWhitelistedEmojis)
	c.OK(out)
}

func accGetAccountMe(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(accSelfDTO(accLoadAccount(id)))
}

func accGetParentalcontrolMe(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(Obj{"accountId": id, "disallowInAppPurchases": false})
}

func accGetAccountSearch(c *Ctx) {
	take, ok := accQueryInt(c, "take", 20)
	if !ok {
		return
	}
	limit := take
	if limit > 20 {
		limit = 20
	}
	if limit < 0 {
		limit = 0
	}
	prefix := Casefold(strings.TrimSpace(c.Query("name")))
	if prefix == "" {
		c.OK([]any{})
		return
	}
	matches := []Obj{}
	for _, record := range accStoredAccounts() {
		if strings.HasPrefix(Casefold(accStrOrEmpty(record["username"])), prefix) {
			matches = append(matches, record)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		ai := Casefold(accStrOrEmpty(matches[i]["username"]))
		aj := Casefold(accStrOrEmpty(matches[j]["username"]))
		if ai != aj {
			return ai < aj
		}
		return AsInt(matches[i]["accountId"], 0) < AsInt(matches[j]["accountId"], 0)
	})
	out := []any{}
	for i := 0; i < len(matches) && i < limit; i++ {
		out = append(out, accPublicDTO(matches[i]))
	}
	c.OK(out)
}

func accGetAccountUsernameByName(c *Ctx) {
	record := accFindByUsername(c.Param("name"))
	if record == nil {
		c.Empty(404)
		return
	}
	c.OK(accPublicDTO(record))
}

func accGetAccount(c *Ctx) {
	record := accFindByUsername(c.Query("username"))
	if record == nil {
		c.Empty(404)
		return
	}
	c.OK(accPublicDTO(record))
}

func accGetAccountBulk(c *Ctx) {
	values := []string{}
	values = append(values, c.QueryAll("id")...)
	values = append(values, accFormIDs(c)...)
	c.OK(accBulkResponse(values))
}

func accPostAccountBulk(c *Ctx) {
	values := []string{}
	values = append(values, c.QueryAll("id")...)
	values = append(values, accFormIDs(c)...)
	c.OK(accBulkResponse(values))
}

func accGetAccountAll(c *Ctx) {
	skip, ok := accQueryInt(c, "skip", 0)
	if !ok {
		return
	}
	take, ok := accQueryInt(c, "take", 50)
	if !ok {
		return
	}
	if _, _, authed := c.Auth(); !authed {
		c.Unauthorized()
		return
	}
	limit := take
	if limit > 100 {
		limit = 100
	}
	if limit < 0 {
		limit = 0
	}
	records := accStoredAccounts()
	sort.SliceStable(records, func(i, j int) bool {
		return AsInt(records[i]["accountId"], 0) < AsInt(records[j]["accountId"], 0)
	})
	start := skip
	if start < 0 {
		start = 0
	}
	out := []any{}
	idx := start
	for idx < len(records) && len(out) < limit {
		out = append(out, accPublicDTO(records[idx]))
		idx++
	}
	c.OK(out)
}

func accGetAccountByIDBio(c *Ctx) {
	accountID, ok := accParseAccountID(c.Param("id"))
	if !ok {
		c.Empty(400)
		return
	}
	c.OK(Obj{"accountId": accountID, "bio": accStrOrEmpty(accLoadAccount(accountID)["bio"])})
}

func accGetAccountPrivacySettingsByID(c *Ctx) {
	id := c.Param("id")
	if !accDigitsRE.MatchString(id) {
		c.Empty(400)
		return
	}
	accountID, ok := accParsePyIntStr(id)
	if !ok {
		c.Empty(400)
		return
	}
	c.OK(Obj{"accountId": accountID, "isRecentHistoryVisible": true})
}

func accPostAccountCreate(c *Ctx) {
	platform := accFormValue(c, "platform")
	_ = accFormValue(c, "platformId") // parsed for fidelity; not persisted yet
	accountID := NextNumericID(accCategory, 1001)
	record := accDefaultAccount(accountID)
	record["username"] = accRandomUsername()
	record["displayName"] = record["username"]
	record["platforms"] = AsInt(platform, 0)
	record["createdAt"] = IsoNoMicro(NowUTC())
	accSaveAccount(record)
	c.OK(Obj{"success": true, "value": accPublicDTO(record)})
}

func accGetAccountByID(c *Ctx) {
	accountID, ok := accParseAccountID(c.Param("id"))
	if !ok {
		c.Empty(400)
		return
	}
	c.OK(accPublicDTO(accLoadAccount(accountID)))
}

func accPutAccountMeDisplayname(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := strings.TrimSpace(accFormValue(c, "displayName"))
	if !accValidDisplayName(value) {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["displayName"] = value
	accSaveAccount(record)
	SyncDormName(id, true)
	c.OK(Obj{"success": true})
}

func accPutAccountMeUsername(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := strings.TrimSpace(accFormValue(c, "username"))
	if !accValidUsername(value) {
		c.OK(Obj{"success": false, "value": "", "error": "Invalid username."})
		return
	}
	for _, record := range accStoredAccounts() {
		if AsInt(record["accountId"], 0) != id && Casefold(accStrOrEmpty(record["username"])) == Casefold(value) {
			c.OK(Obj{"success": false, "value": "", "error": "Username is already taken."})
			return
		}
	}
	record := accLoadAccount(id)
	remaining := AsInt(record["availableUsernameChanges"], accDefaultUsernameChanges)
	if remaining <= 0 {
		c.OK(Obj{"success": false, "value": "", "error": "No username changes remaining."})
		return
	}
	record["username"] = value
	record["availableUsernameChanges"] = remaining - 1
	accSaveAccount(record)
	c.OK(Obj{"success": true, "value": accPublicDTO(record)})
}

func accPostAccountMeEmail(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	address := strings.TrimSpace(accFormValue(c, "email"))
	if !accValidEmail(address) {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	current := accStrOrEmpty(record["email"])
	if Casefold(current) == Casefold(address) {
		record["email"] = address
		accClearEmailStage(record)
		accSaveAccount(record)
		c.OK(Obj{"success": true})
		return
	}
	for _, other := range accStoredAccounts() {
		if AsInt(other["accountId"], 0) != id && Casefold(accStrOrEmpty(other["email"])) == Casefold(address) {
			accEmailError(c, "That email address is already in use.")
			return
		}
	}
	now := accNowFloat()
	if lastSent := record["lastEmailCodeAt"]; accIsPyNumber(lastSent) && now-AsFloat(lastSent, 0) < accCodeCooldownSeconds {
		lastRequested := accStrOrEmpty(record["lastRequestedEmail"])
		if current != "" || Casefold(address) == Casefold(lastRequested) {
			accEmailError(c, "Please wait before requesting another code.")
			return
		}
	}
	code := fmt.Sprintf("%06d", accRandBelow(1000000))
	sentTo := address
	if current != "" {
		sentTo = current
	}
	stage := "new"
	if current != "" {
		stage = "current"
	}
	record["pendingEmail"] = address
	record["emailCode"] = code
	record["emailCodeSentTo"] = sentTo
	record["emailCodeStage"] = stage
	record["emailCodeIssuedAt"] = now
	record["lastEmailCodeAt"] = now
	record["lastRequestedEmail"] = address
	accSaveAccount(record)
	accLogEmailCode(record)
	c.OK(Obj{"success": true})
}

func accGetAccountMeEmailPending(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	record := accLoadAccount(id)
	hadCode := Truthy(record["emailCode"])
	pending, sentTo := accPendingState(record)
	if hadCode && !Truthy(pending) {
		accSaveAccount(record)
	}
	c.OK(Obj{"pending": pending, "sentTo": sentTo})
}

func accPostAccountMeEmailConfirm(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	record := accLoadAccount(id)
	expected := record["emailCode"]
	issued := record["emailCodeIssuedAt"]
	expired := accIsPyNumber(issued) && accNowFloat()-AsFloat(issued, 0) > accCodeTTLSeconds
	code := strings.TrimSpace(accFormValue(c, "code"))
	if !Truthy(expected) || code == "" || code != AsStr(expected) || expired {
		accClearEmailStage(record)
		accSaveAccount(record)
		accEmailError(c, "Invalid or expired confirmation code.")
		return
	}
	address := accStrOrEmpty(record["pendingEmail"])
	if !accValidEmail(address) {
		accClearEmailStage(record)
		accSaveAccount(record)
		accEmailError(c, "Invalid or expired confirmation code.")
		return
	}
	now := accNowFloat()
	if stage, isStr := record["emailCodeStage"].(string); isStr && stage == "current" {
		record["emailCode"] = fmt.Sprintf("%06d", accRandBelow(1000000))
		record["emailCodeSentTo"] = address
		record["emailCodeStage"] = "new"
		record["emailCodeIssuedAt"] = now
		record["lastEmailCodeAt"] = now
		record["lastRequestedEmail"] = address
		accSaveAccount(record)
		accLogEmailCode(record)
		c.OK(Obj{"success": true, "applied": false, "pending": address, "sentTo": address})
		return
	}
	for _, other := range accStoredAccounts() {
		if AsInt(other["accountId"], 0) != AsInt(record["accountId"], 0) && Casefold(accStrOrEmpty(other["email"])) == Casefold(address) {
			accClearEmailStage(record)
			accSaveAccount(record)
			accEmailError(c, "That email address is already in use.")
			return
		}
	}
	record["email"] = address
	accClearEmailStage(record)
	accSaveAccount(record)
	c.OK(Obj{"success": true, "applied": true, "pending": nil, "sentTo": nil})
}

func accPostAccountMePhone(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := strings.TrimSpace(accFormValue(c, "phone"))
	if value == "" {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["phone"] = value
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMeIdentityflags(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	flags, ok := accParsePyIntStr(accFormValue(c, "identityFlags"))
	if !ok {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["identityFlags"] = flags
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMePersonalpronouns(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	flags, ok := accParsePyIntStr(accFormValue(c, "pronounFlags"))
	if !ok {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["personalPronouns"] = flags
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMeBio(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := accFormValue(c, "bio")
	if utf8.RuneCountInString(value) > 255 {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["bio"] = value
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMeEmoji(c *Ctx) {
	id, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := accFormValue(c, "displayEmoji")
	if value != "" && !accIsWhitelistedEmoji(value) {
		c.Empty(400)
		return
	}
	if value != "" && !IsPlus(claims) {
		c.Empty(403)
		return
	}
	record := accLoadAccount(id)
	record["displayEmoji"] = value
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMeBannerimage(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := strings.TrimSpace(accFormValue(c, "imageName"))
	if value == "" {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["bannerImage"] = value
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}

func accPutAccountMeProfileimage(c *Ctx) {
	id, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	value := strings.TrimSpace(accFormValue(c, "imageName"))
	if value == "" {
		c.Empty(400)
		return
	}
	record := accLoadAccount(id)
	record["profileImage"] = value
	accSaveAccount(record)
	c.OK(Obj{"success": true})
}
