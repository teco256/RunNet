package main

// Port of routes/auth.py (auth service, mounted under /auth).

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"unicode"
)

const (
	authsvcAccountsCat     = "accounts"
	authsvcAuthAccountsCat = "auth_accounts"
	authsvcAuthRefreshCat  = "auth_refresh"
	authsvcAuthDeviceCat   = "auth_device_codes"
	authsvcAuthResetCat    = "auth_password_reset"
	authsvcAuthNonceCat    = "auth_nonce"
	authsvcPresenceCat     = "match_presence"

	authsvcDefaultCreatedAt = "2020-01-01T00:00:00Z"
	authsvcDefaultBirthday  = "2000-01-01T00:00:00Z"

	authsvcResetCodeTTLSeconds  = 30 * 60
	authsvcResetCooldownSeconds = 2 * 60

	authsvcStudioClientID = "recroom.studio"

	authsvcTokenIssuer = "https://auth.recflare.net"
	authsvcTokenScope  = "offline_access profile rn rn.accounts rn.accounts.gc rn.api rn.chat rn.clubs rn.commerce rn.match.read rn.match.write rn.notify rn.rooms rn.storage"
	authsvcTokenKey    = "8oQ+e+WQaOBPbEcakhqs3dwZZdOmmyDUmJSD9u4AHMY="

	authsvcOrientationRoomID     = 13
	authsvcOrientationInstanceID = -2
)

var authsvcTokenScopeClaims = []string{
	"profile", "rn", "rn.accounts", "rn.accounts.gc", "rn.api", "rn.chat",
	"rn.clubs", "rn.commerce", "rn.match.read", "rn.match.write", "rn.notify",
	"rn.rooms", "rn.storage", "offline_access",
}

func authsvcEnvInt(name string, def int) int {
	v, ok := os.LookupEnv(name)
	if !ok {
		return def
	}
	n, ok2 := parsePythonInt(v)
	if !ok2 {
		return def
	}
	return n
}

func authsvcEnvString(name string, def string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return def
}

var (
	authsvcTokenTTLSeconds           = authsvcEnvInt("TOKEN_TTL_SECONDS", 86400)
	authsvcRefreshTTLSeconds         = authsvcEnvInt("REFRESH_TTL_SECONDS", 30*24*3600)
	authsvcDeviceCodeTTLSeconds      = authsvcEnvInt("DEVICE_CODE_TTL_SECONDS", 600)
	authsvcDevicePollIntervalSeconds = authsvcEnvInt("DEVICE_POLL_INTERVAL_SECONDS", 5)
	authsvcSignupCapPlatformID       = authsvcEnvInt("MAX_ACCOUNTS_PER_PLATFORM_ID", 0)
	authsvcSignupCapIP               = authsvcEnvInt("MAX_ACCOUNTS_PER_IP", 0)
	authsvcSignupCapDeviceID         = authsvcEnvInt("MAX_ACCOUNTS_PER_DEVICE_ID", 0)
	authsvcStudioClientSecret        = authsvcEnvString("STUDIO_CLIENT_SECRET", "recroom-studio-secret")
)

// authsvcRoleImplies mirrors ROLE_IMPLIES in auth.py.
var authsvcRoleImplies = map[string]map[string]bool{
	"admin":       {"admin": true},
	"developer":   {"developer": true, "admin": true},
	"moderator":   {"moderator": true, "developer": true, "admin": true},
	"screenshare": {"screenshare": true},
}

func registerAuth(r *Router) {
	r.Get("/eac/challenge", authsvcGetEacChallenge)
	r.Get("/oculus/nonce", authsvcGetOculusNonce)
	r.Get("/role/{role}/{id}", authsvcGetRoleByID)
	r.Get("/role/{role}", authsvcGetRole)
	r.Post("/role/{role}", authsvcPostRole)
	r.Get("/cachedlogin/forplatformid/{platform}/{id}", authsvcGetCachedLoginForPlatformID)
	r.Post("/cachedlogin/forplatformid/{platform}/{id}", authsvcPostCachedLoginForPlatformID)
	r.Post("/cachedlogin/forplatformids", authsvcPostCachedLoginForPlatformIDs)
	r.Post("/connect/deviceauthorization", authsvcPostConnectDeviceAuthorization)
	r.Post("/connect/device/approve", authsvcPostConnectDeviceApprove)
	r.Post("/connect/device/deny", authsvcPostConnectDeviceDeny)
	r.Post("/connect/token", authsvcPostConnectToken)
	r.Post("/account/me/changepassword", authsvcPostAccountMeChangePassword)
	r.Post("/account/recoverpassword", authsvcPostAccountRecoverPassword)
	r.Post("/account/resetpassword", authsvcPostAccountResetPassword)
	r.Get("/privileges/me/restrictions", authsvcGetPrivilegesMeRestrictions)
	r.Get("/role/developer/{id}", authsvcGetRoleDeveloperByID)
	r.Get("/role/developer", authsvcGetRoleDeveloper)
	r.Get("/role/moderator/{id}", authsvcGetRoleModeratorByID)
	r.Get("/role/moderator", authsvcGetRoleModerator)
	r.Get("/role/screenshare/{id}", authsvcGetRoleScreenshareByID)
}

// ---------------------------------------------------------------------------
// Small utilities (python str(x or "") and friends)
// ---------------------------------------------------------------------------

func authsvcNowIso() string {
	return IsoNoMicro(NowUTC())
}

func authsvcStrOrEmpty(v any) string {
	if !Truthy(v) {
		return ""
	}
	return AsStr(v)
}

func authsvcStrValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return AsStr(v)
}

func authsvcSetDefault(obj Obj, key string, val any) {
	if _, ok := obj[key]; !ok {
		obj[key] = val
	}
}

func authsvcGetOr(obj Obj, key string, def any) any {
	if v, ok := obj[key]; ok {
		return v
	}
	return def
}

func authsvcEnsureList(obj Obj, key string) []any {
	if arr := AsArr(obj[key]); arr != nil {
		return arr
	}
	arr := []any{}
	obj[key] = arr
	return arr
}

func authsvcContainsValue(arr []any, s string) bool {
	for _, e := range arr {
		if e == s {
			return true
		}
	}
	return false
}

func authsvcAppendDeviceID(record Obj, deviceID string) bool {
	ids := authsvcEnsureList(record, "deviceIds")
	if authsvcContainsValue(ids, deviceID) {
		return false
	}
	record["deviceIds"] = append(ids, deviceID)
	return true
}

func authsvcIntPtr(v int) *int { return &v }

func authsvcStrPtr(v string) *string { return &v }

func authsvcOAuthError(status int, errStr string, description string) (int, Obj) {
	return status, Obj{"error": errStr, "error_description": description}
}

func authsvcRandBelow(n int64) int64 {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return v.Int64()
}

func authsvcTokenURLSafe(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return b64urlEncode(b)
}

func authsvcTokenHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func authsvcIsVerifiedPlatform(platform int) bool {
	return platform == 0 || platform == 1 || platform == 101
}

// ---------------------------------------------------------------------------
// Account records
// ---------------------------------------------------------------------------

func authsvcReadAccount(accountID int) Obj {
	record := ReadRecord(authsvcAccountsCat, accountID)
	if record == nil {
		return nil
	}
	authsvcSetDefault(record, "accountId", accountID)
	return record
}

func authsvcWriteAccount(record Obj) {
	WriteRecord(authsvcAccountsCat, AsInt(record["accountId"], 0), record)
}

func authsvcDefaultAccount(accountID int) Obj {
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
		"createdAt":                authsvcDefaultCreatedAt,
		"email":                    "",
		"birthday":                 authsvcDefaultBirthday,
		"availableUsernameChanges": 3,
		"isDeleted":                false,
		"bio":                      "",
		"phone":                    "",
	}
}

func authsvcAllAccounts() []Obj {
	accounts := []Obj{}
	for _, record := range IterRecords(authsvcAccountsCat) {
		if record == nil {
			continue
		}
		aid := AsInt(record["accountId"], 0)
		if aid != 0 {
			rec := authsvcDefaultAccount(aid)
			for k, v := range record {
				rec[k] = v
			}
			rec["accountId"] = aid
			accounts = append(accounts, rec)
		}
	}
	return accounts
}

func authsvcFindAccountByUsername(username string) Obj {
	name := strings.TrimSpace(username)
	if strings.HasPrefix(name, "@") {
		name = name[1:]
	}
	name = Casefold(name)
	if name == "" {
		return nil
	}
	matches := []Obj{}
	for _, a := range authsvcAllAccounts() {
		if Casefold(authsvcStrOrEmpty(a["username"])) == name {
			matches = append(matches, a)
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

func authsvcAuthAccount(accountID int) Obj {
	record := ReadRecord(authsvcAuthAccountsCat, accountID)
	if record == nil {
		record = Obj{}
	}
	authsvcSetDefault(record, "accountId", accountID)
	authsvcSetDefault(record, "passwordHash", nil)
	authsvcSetDefault(record, "passwordSalt", nil)
	authsvcSetDefault(record, "platformLinks", []any{})
	authsvcSetDefault(record, "roles", []any{})
	authsvcSetDefault(record, "restrictions", []any{})
	authsvcSetDefault(record, "deviceIds", []any{})
	return record
}

func authsvcSaveAuthAccount(record Obj) {
	WriteRecord(authsvcAuthAccountsCat, AsInt(record["accountId"], 0), record)
}

func authsvcRandomUsername() string {
	used := map[string]bool{}
	for _, a := range authsvcAllAccounts() {
		used[Casefold(authsvcStrOrEmpty(a["username"]))] = true
	}
	for {
		candidate := RandomUsernameCandidate()
		if !used[Casefold(candidate)] {
			return candidate
		}
	}
}

func authsvcPlatformInt(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	var s string
	if str, ok := value.(string); ok {
		s = str
	} else {
		s = AsStr(value)
	}
	return parsePythonInt(strings.TrimSpace(s))
}

func authsvcNormalizePlatformID(value any) string {
	if !Truthy(value) {
		return ""
	}
	return strings.TrimSpace(AsStr(value))
}

func authsvcDeviceKey(value any) string {
	if !Truthy(value) {
		return ""
	}
	return strings.TrimSpace(AsStr(value))
}

func authsvcIsPlaceholderIdentity(platform int, hasPlatform bool, platformID string) bool {
	pid := authsvcNormalizePlatformID(platformID)
	if pid == "" || pid == "0" || pid == "1" {
		return true
	}
	return hasPlatform && platform == 1 && pid == "1"
}

func authsvcLinkDeviceID(link Obj) string {
	return authsvcDeviceKey(link["deviceId"])
}

func authsvcRecordedDevices(record Obj) []string {
	out := []string{}
	for _, d := range AsArr(record["deviceIds"]) {
		if k := authsvcDeviceKey(d); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func authsvcLegacyLinkOwnerDevice(authRecord Obj) string {
	devices := authsvcRecordedDevices(authRecord)
	if len(devices) == 0 {
		return ""
	}
	return devices[0]
}

func authsvcLinkPlatform(authRecord Obj, platform int, platformID string, deviceID string) bool {
	platformID = authsvcNormalizePlatformID(platformID)
	if authsvcIsPlaceholderIdentity(platform, true, platformID) {
		return false
	}

	device := ""
	if !authsvcIsVerifiedPlatform(platform) {
		device = authsvcDeviceKey(deviceID)
	}
	ownerDevice := authsvcLegacyLinkOwnerDevice(authRecord)
	links := authsvcEnsureList(authRecord, "platformLinks")
	for _, lv := range links {
		link := AsObj(lv)
		if link == nil {
			continue
		}
		if AsInt(link["platform"], 0) != platform {
			continue
		}
		if authsvcStrOrEmpty(link["platformId"]) != platformID {
			continue
		}
		if authsvcIsVerifiedPlatform(platform) {
			link["lastLoginTime"] = authsvcNowIso()
			delete(link, "deviceId")
			return true
		}
		stored := authsvcLinkDeviceID(link)
		if stored == device {
			link["lastLoginTime"] = authsvcNowIso()
			return true
		}
		if stored == "" && device != "" && device == ownerDevice {
			link["deviceId"] = device
			link["lastLoginTime"] = authsvcNowIso()
			return true
		}
	}

	if !authsvcIsVerifiedPlatform(platform) && device == "" {
		return false
	}

	newLink := Obj{
		"platform":      platform,
		"platformId":    platformID,
		"lastLoginTime": authsvcNowIso(),
	}
	if device != "" {
		newLink["deviceId"] = device
	}
	authRecord["platformLinks"] = append(links, newLink)
	return true
}

func authsvcFindLinksForPlatformID(platform int, hasPlatform bool, platformID string) []Obj {
	results := []Obj{}
	for _, record := range IterRecords(authsvcAuthAccountsCat) {
		if record == nil {
			continue
		}
		aid := AsInt(record["accountId"], 0)
		if aid == 0 {
			continue
		}
		for _, lv := range AsArr(record["platformLinks"]) {
			link := AsObj(lv)
			if link == nil {
				continue
			}
			lp := AsInt(link["platform"], -9999)
			lid := authsvcStrOrEmpty(link["platformId"])
			if lid != platformID {
				continue
			}
			if hasPlatform && lp != platform {
				continue
			}
			account := authsvcReadAccount(aid)
			created := authsvcDefaultCreatedAt
			if account != nil && Truthy(account["createdAt"]) {
				created = AsStr(account["createdAt"])
			}
			lastLogin := created
			if Truthy(link["lastLoginTime"]) {
				lastLogin = AsStr(link["lastLoginTime"])
			}
			results = append(results, Obj{
				"platform":        lp,
				"platformId":      lid,
				"accountId":       aid,
				"lastLoginTime":   lastLogin,
				"requirePassword": false,
				"deviceId":        authsvcLinkDeviceID(link),
			})
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		ai := AsInt(results[i]["accountId"], 0)
		aj := AsInt(results[j]["accountId"], 0)
		if ai != aj {
			return ai < aj
		}
		return AsInt(results[i]["platform"], 0) < AsInt(results[j]["platform"], 0)
	})
	return results
}

func authsvcLinkVisible(link Obj, deviceID string, accountID int, hasAccountID bool) bool {
	if authsvcIsVerifiedPlatform(AsInt(link["platform"], -9999)) {
		return true
	}
	device := authsvcDeviceKey(deviceID)
	if device == "" {
		return false
	}
	stored := authsvcLinkDeviceID(link)
	if stored != "" {
		return stored == device
	}
	aid := accountID
	if !hasAccountID {
		aid = AsInt(link["accountId"], 0)
	}
	if aid == 0 {
		return false
	}
	return authsvcLegacyLinkOwnerDevice(authsvcAuthAccount(aid)) == device
}

func authsvcVisibleLinks(links []Obj, platform int, hasPlatform bool, deviceID string) []Obj {
	if hasPlatform && authsvcIsVerifiedPlatform(platform) {
		return links
	}
	out := []Obj{}
	for _, link := range links {
		if authsvcLinkVisible(link, deviceID, 0, false) {
			out = append(out, link)
		}
	}
	return out
}

func authsvcPublicLink(link Obj) Obj {
	lastLogin := authsvcDefaultCreatedAt
	if Truthy(link["lastLoginTime"]) {
		lastLogin = AsStr(link["lastLoginTime"])
	}
	return Obj{
		"platform":        AsInt(link["platform"], 0),
		"platformId":      authsvcStrOrEmpty(link["platformId"]),
		"accountId":       AsInt(link["accountId"], 0),
		"lastLoginTime":   lastLogin,
		"requirePassword": Truthy(link["requirePassword"]),
	}
}

func authsvcPrimaryLink(links []Obj) Obj {
	if len(links) == 0 {
		return nil
	}
	best := links[0]
	bestID := AsInt(best["accountId"], 0)
	for _, link := range links[1:] {
		if id := AsInt(link["accountId"], 0); id < bestID {
			best = link
			bestID = id
		}
	}
	return best
}

func authsvcVerifyPlatformAuth(platform int, platformID string, platformAuth string) (bool, string) {
	if platform == 1 && platformID == "1" {
		return false, platformID
	}
	if platformAuth == "" {
		return false, platformID
	}
	v, err := DecodeJSONBytes([]byte(platformAuth))
	if err != nil {
		return false, platformID
	}
	payload := AsObj(v)
	if payload == nil {
		return false, platformID
	}

	if platform == 0 { // Steam
		ticket, ok := payload["Ticket"].(string)
		if !ok || strings.TrimSpace(ticket) == "" {
			return false, platformID
		}
		resolved := platformID
		if Truthy(payload["SteamId"]) {
			resolved = AsStr(payload["SteamId"])
		} else if Truthy(payload["steamId"]) {
			resolved = AsStr(payload["steamId"])
		}
		resolved = strings.TrimSpace(resolved)
		if resolved == "" {
			resolved = platformID
		}
		return true, resolved
	}

	if platform == 1 { // Meta/Oculus
		nonce, ok := payload["Nonce"].(string)
		if !ok || strings.TrimSpace(nonce) == "" {
			return false, platformID
		}
		if _, hasSecret := os.LookupEnv("META_APP_SECRET"); !hasSecret {
			return true, platformID
		}
		return true, platformID
	}

	return true, platformID
}

func authsvcAccountRoles(authRecord Obj, account Obj) []string {
	roles := []string{}
	for _, rv := range AsArr(authRecord["roles"]) {
		if role, ok := rv.(string); ok && role != "" {
			found := false
			for _, existing := range roles {
				if existing == role {
					found = true
					break
				}
			}
			if !found {
				roles = append(roles, role)
			}
		}
	}
	if Truthy(account["isJunior"]) {
		found := false
		for _, r := range roles {
			if r == "junior" {
				found = true
				break
			}
		}
		if !found {
			roles = append(roles, "junior")
		}
	}
	return roles
}

func authsvcIssueTokens(account Obj, platform *int, platformID *string, ver *string, extra Obj) (int, Obj) {
	if JWTSecret() == "" {
		return authsvcOAuthError(500, "server_error", "JWT_SECRET is not configured")
	}

	accountID := AsInt(account["accountId"], 0)
	authRecord := authsvcAuthAccount(accountID)
	roles := authsvcAccountRoles(authRecord, account)
	tokenRoles := []any{"gameClient"}
	for _, role := range roles {
		if role != "gameClient" {
			tokenRoles = append(tokenRoles, role)
		}
	}
	platformValue := 0
	if platform != nil {
		platformValue = *platform
	}
	platformIDValue := ""
	if platformID != nil {
		platformIDValue = *platformID
	}
	version := ""
	if ver != nil && *ver != "" {
		version = *ver
	} else {
		version = os.Getenv("GAME_VERSION")
	}

	now := NowUnix()
	scopeClaims := make([]any, 0, len(authsvcTokenScopeClaims))
	for _, s := range authsvcTokenScopeClaims {
		scopeClaims = append(scopeClaims, s)
	}
	accessClaims := Obj{
		"iss":         authsvcTokenIssuer,
		"aud":         authsvcTokenIssuer,
		"nbf":         now,
		"iat":         now,
		"exp":         now + int64(authsvcTokenTTLSeconds),
		"auth_time":   now,
		"amr":         "cached_login",
		"client_id":   "recroom",
		"sub":         fmt.Sprintf("%d", accountID),
		"idp":         "local",
		"platform":    platformValue,
		"platform_id": platformIDValue,
		"rn.ver":      version,
		"rn.plat":     platformValue,
		"role":        tokenRoles,
		"scope":       scopeClaims,
		"jti":         UUID4(),
	}
	hasJunior := false
	for _, r := range roles {
		if r == "junior" {
			hasJunior = true
			break
		}
	}
	if hasJunior {
		accessClaims["rn.privilege"] = []any{"BanVChat", "BanRmChat"}
	}
	if b, ok := account["hasPlus"].(bool); ok && b {
		accessClaims["rn.plus"] = true
	}

	accessToken := EncodeJWT(accessClaims)

	refreshToken := authsvcTokenURLSafe(48)
	var platformVal any
	if platform != nil {
		platformVal = *platform
	}
	var platformIDVal any
	if platformID != nil {
		platformIDVal = *platformID
	}
	WriteRecord(authsvcAuthRefreshCat, refreshToken, Obj{
		"token":      refreshToken,
		"accountId":  accountID,
		"platform":   platformVal,
		"platformId": platformIDVal,
		"ver":        version,
		"issuedAt":   now,
		"expiresAt":  now + int64(authsvcRefreshTTLSeconds),
		"used":       false,
	})

	tokenBody := Obj{
		"access_token":  accessToken,
		"expires_in":    authsvcTokenTTLSeconds,
		"token_type":    "Bearer",
		"refresh_token": refreshToken,
		"scope":         authsvcTokenScope,
		"key":           authsvcTokenKey,
	}
	if len(extra) > 0 {
		for k, v := range extra {
			tokenBody[k] = v
		}
	}
	return 200, tokenBody
}

func authsvcSeedOrientationPresence(accountID int, platform int, deviceClass int, version string) {
	WriteRecord(authsvcPresenceCat, accountID, Obj{
		"AccountId":        accountID,
		"ExpiresAt":        int(NowUnix()) + 300,
		"RoomInstanceId":   authsvcOrientationInstanceID,
		"RoomId":           authsvcOrientationRoomID,
		"SubRoomId":        1,
		"appVersion":       version,
		"deviceClass":      deviceClass,
		"statusVisibility": 0,
		"vrMovementMode":   1,
		"platform":         platform,
		"isOnline":         true,
		"errorCode":        0,
	})
}

func authsvcRevokeRefreshTokensForAccount(accountID int) {
	for _, record := range IterRecords(authsvcAuthRefreshCat) {
		if record == nil {
			continue
		}
		if AsInt(record["accountId"], 0) == accountID && !Truthy(record["used"]) {
			record["used"] = true
			WriteRecord(authsvcAuthRefreshCat, PyStr(record["token"]), record)
		}
	}
}

// ---------------------------------------------------------------------------
// EAC / Oculus
// ---------------------------------------------------------------------------

func authsvcGetEacChallenge(c *Ctx) {
	c.Text(200, `"AA=="`)
}

func authsvcGetOculusNonce(c *Ctx) {
	nonce := authsvcTokenHex(32)
	WriteRecord(authsvcAuthNonceCat, nonce, Obj{"nonce": nonce, "issuedAt": NowUnix()})
	c.OK(nonce)
}

// ---------------------------------------------------------------------------
// Cached login
// ---------------------------------------------------------------------------

func authsvcCachedLoginResponse(platform string, platformID string, deviceID string) []Obj {
	if strings.TrimSpace(platform) == "1" && strings.TrimSpace(platformID) == "1" {
		return []Obj{
			{
				"platform":        1,
				"platformId":      "1",
				"accountId":       0,
				"lastLoginTime":   authsvcDefaultCreatedAt,
				"requirePassword": true,
			},
		}
	}
	pInt, hasPlatform := authsvcPlatformInt(platform)
	links := authsvcFindLinksForPlatformID(pInt, hasPlatform, strings.TrimSpace(platformID))
	links = authsvcVisibleLinks(links, pInt, hasPlatform, deviceID)
	out := []Obj{}
	for _, link := range links {
		out = append(out, authsvcPublicLink(link))
	}
	return out
}

func authsvcPickerDeviceIDJSON(body []byte) string {
	if _, err := DecodeJSONBytes(body); err != nil {
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return ""
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return ""
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return ""
		}
		key, ok := kt.(string)
		if !ok {
			return ""
		}
		var val any
		if err := dec.Decode(&val); err != nil {
			return ""
		}
		val = normalizeJSON(val)
		folded := Casefold(key)
		if (folded == "deviceid" || folded == "device_id") && val != nil {
			return strings.TrimSpace(AsStr(val))
		}
	}
	return ""
}

func authsvcPickerDeviceID(c *Ctx) string {
	contentType := Casefold(c.R.Header.Get("Content-Type"))
	if strings.Contains(contentType, "json") {
		return authsvcPickerDeviceIDJSON(c.Body())
	}
	raw := c.Body()
	if len(raw) == 0 {
		return ""
	}
	if strings.Contains(contentType, "form") {
		form := c.PostForm()
		for _, key := range []string{"deviceId", "deviceid", "device_id", "DeviceId"} {
			if value := form.Get(key); value != "" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	parsed, _ := url.ParseQuery(string(raw))
	for _, key := range []string{"deviceId", "deviceid", "device_id", "DeviceId"} {
		if values := parsed[key]; len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
	}
	return ""
}

func authsvcHoldsRole(accountID int, role string) bool {
	record := ReadRecord(authsvcAuthAccountsCat, accountID)
	if record == nil {
		return false
	}
	held := map[string]bool{}
	for _, v := range AsArr(record["roles"]) {
		if s, ok := v.(string); ok {
			held[Casefold(s)] = true
		}
	}
	implied, ok := authsvcRoleImplies[role]
	if !ok {
		return false
	}
	for r := range implied {
		if held[r] {
			return true
		}
	}
	return false
}

func authsvcGetRoleByID(c *Ctx) {
	wanted := Casefold(c.Param("role"))
	if _, ok := authsvcRoleImplies[wanted]; !ok {
		c.Empty(404)
		return
	}
	accountID := AsInt(c.Param("id"), -1)
	if accountID < 0 || authsvcReadAccount(accountID) == nil {
		c.Empty(404)
		return
	}
	c.OK(authsvcHoldsRole(accountID, wanted))
}

func authsvcRoleFilter(role string, c *Ctx) ([]int, bool) {
	wanted := Casefold(role)
	if _, ok := authsvcRoleImplies[wanted]; !ok {
		return nil, true
	}
	raw := append([]string{}, c.QueryAll("id")...)
	if c.R.Method == "POST" {
		form := c.PostForm()
		raw = append(raw, form["id"]...)
	}
	ids := []int{}
	for _, value := range raw {
		for _, piece := range strings.Split(value, ",") {
			parsed := AsInt(strings.TrimSpace(piece), -1)
			if parsed >= 0 {
				found := false
				for _, existing := range ids {
					if existing == parsed {
						found = true
						break
					}
				}
				if !found {
					ids = append(ids, parsed)
				}
			}
		}
	}
	out := []int{}
	for _, accountID := range ids {
		if authsvcHoldsRole(accountID, wanted) {
			out = append(out, accountID)
		}
	}
	return out, false
}

func authsvcGetRole(c *Ctx) {
	out, notFound := authsvcRoleFilter(c.Param("role"), c)
	if notFound {
		c.Empty(404)
		return
	}
	c.OK(out)
}

func authsvcPostRole(c *Ctx) {
	out, notFound := authsvcRoleFilter(c.Param("role"), c)
	if notFound {
		c.Empty(404)
		return
	}
	c.OK(out)
}

func authsvcGetCachedLoginForPlatformID(c *Ctx) {
	c.OK(authsvcCachedLoginResponse(c.Param("platform"), c.Param("id"), ""))
}

func authsvcPostCachedLoginForPlatformID(c *Ctx) {
	deviceID := authsvcPickerDeviceID(c)
	c.OK(authsvcCachedLoginResponse(c.Param("platform"), c.Param("id"), deviceID))
}

func authsvcPostCachedLoginForPlatformIDs(c *Ctx) {
	ids := []string{}
	deviceID := ""
	contentType := c.R.Header.Get("Content-Type")
	if strings.Contains(contentType, "application/x-www-form-urlencoded") || strings.Contains(contentType, "multipart/form-data") {
		form := c.PostForm()
		ids = append(ids, form["id"]...)
		for _, key := range []string{"deviceId", "deviceid", "device_id", "DeviceId"} {
			if value := form.Get(key); value != "" {
				deviceID = strings.TrimSpace(value)
				break
			}
		}
	} else {
		body := c.Body()
		if len(body) > 0 {
			parsed, _ := url.ParseQuery(string(body))
			ids = append(ids, parsed["id"]...)
			for _, key := range []string{"deviceId", "deviceid", "device_id", "DeviceId"} {
				if values := parsed[key]; len(values) > 0 {
					deviceID = strings.TrimSpace(values[0])
					break
				}
			}
		}
	}
	if len(ids) == 0 {
		c.OK([]Obj{})
		return
	}
	out := []Obj{}
	for _, raw := range ids {
		links := authsvcFindLinksForPlatformID(0, false, strings.TrimSpace(raw))
		links = authsvcVisibleLinks(links, 0, false, deviceID)
		for _, link := range links {
			out = append(out, authsvcPublicLink(link))
		}
	}
	c.OK(out)
}

// ---------------------------------------------------------------------------
// Device authorization (Studio)
// ---------------------------------------------------------------------------

func authsvcNormalizeUserCode(code string) string {
	var b strings.Builder
	for _, ch := range code {
		up := unicode.ToUpper(ch)
		if unicode.IsLetter(up) || unicode.IsDigit(up) {
			b.WriteRune(up)
		}
	}
	return b.String()
}

func authsvcNewUserCode() string {
	alphabet := []rune("ABCDEFGHJKLMNPQRSTUVWXYZ23456789")
	raw := make([]rune, 8)
	for i := range raw {
		raw[i] = alphabet[authsvcRandBelow(int64(len(alphabet)))]
	}
	return string(raw[:4]) + "-" + string(raw[4:])
}

func authsvcPostConnectDeviceAuthorization(c *Ctx) {
	form := c.PostForm()
	clientID := form.Get("client_id")
	clientSecret := form.Get("client_secret")
	if clientID != authsvcStudioClientID || clientSecret != authsvcStudioClientSecret {
		status, body := authsvcOAuthError(400, "invalid_client", "invalid client credentials")
		c.JSON(status, body)
		return
	}
	deviceCode := authsvcTokenURLSafe(32)
	userCode := authsvcNewUserCode()
	now := NowUnix()
	record := Obj{
		"deviceCode":         deviceCode,
		"userCode":           userCode,
		"normalizedUserCode": authsvcNormalizeUserCode(userCode),
		"clientId":           clientID,
		"status":             "pending",
		"accountId":          nil,
		"issuedAt":           now,
		"expiresAt":          now + int64(authsvcDeviceCodeTTLSeconds),
		"interval":           authsvcDevicePollIntervalSeconds,
	}
	WriteRecord(authsvcAuthDeviceCat, deviceCode, record)
	verificationURI := "https://rec.net/device"
	c.OK(Obj{
		"device_code":               deviceCode,
		"user_code":                 userCode,
		"verification_uri":          verificationURI,
		"verification_uri_complete": verificationURI + "?user_code=" + userCode,
		"expires_in":                authsvcDeviceCodeTTLSeconds,
		"interval":                  authsvcDevicePollIntervalSeconds,
	})
}

func authsvcFindDeviceByUserCode(userCode string) Obj {
	norm := authsvcNormalizeUserCode(userCode)
	if norm == "" {
		return nil
	}
	for _, record := range IterRecords(authsvcAuthDeviceCat) {
		if record == nil {
			continue
		}
		if PyStr(record["normalizedUserCode"]) == norm {
			return record
		}
	}
	return nil
}

// authsvcDeviceErrorOrOK reports (status, body, isError) like the python
// helper returning either a JSONResponse or {"ok": True}.
func authsvcDeviceErrorOrOK(record Obj) (int, Obj, bool) {
	if record == nil {
		status, body := authsvcOAuthError(400, "invalid_grant", "unknown or expired code")
		return status, body, true
	}
	now := NowUnix()
	statusVal := record["status"]
	if AsInt(record["expiresAt"], 0) <= int(now) || statusVal == "expired" || statusVal == "used" {
		record["status"] = "expired"
		WriteRecord(authsvcAuthDeviceCat, PyStr(record["deviceCode"]), record)
		status, body := authsvcOAuthError(400, "expired_token", "device code expired")
		return status, body, true
	}
	if statusVal == "approved" || statusVal == "denied" {
		status, body := authsvcOAuthError(400, "invalid_grant", "code already used")
		return status, body, true
	}
	return 200, Obj{"ok": true}, false
}

func authsvcPostConnectDeviceApprove(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	form := c.PostForm()
	record := authsvcFindDeviceByUserCode(form.Get("user_code"))
	status, body, isErr := authsvcDeviceErrorOrOK(record)
	if isErr {
		c.JSON(status, body)
		return
	}
	record["status"] = "approved"
	record["accountId"] = authID
	WriteRecord(authsvcAuthDeviceCat, PyStr(record["deviceCode"]), record)
	c.OK(body)
}

func authsvcPostConnectDeviceDeny(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	form := c.PostForm()
	record := authsvcFindDeviceByUserCode(form.Get("user_code"))
	status, body, isErr := authsvcDeviceErrorOrOK(record)
	if isErr {
		c.JSON(status, body)
		return
	}
	record["status"] = "denied"
	record["accountId"] = authID
	WriteRecord(authsvcAuthDeviceCat, PyStr(record["deviceCode"]), record)
	c.OK(body)
}

// ---------------------------------------------------------------------------
// Token endpoint
// ---------------------------------------------------------------------------

func authsvcResolveAccountForPassword(username string, accountID string) Obj {
	if strings.TrimSpace(accountID) != "" {
		aid, ok := parsePythonInt(strings.TrimSpace(accountID))
		if !ok {
			return nil
		}
		return authsvcReadAccount(aid)
	}
	if strings.TrimSpace(username) != "" {
		return authsvcFindAccountByUsername(username)
	}
	return nil
}

func authsvcPyRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r < 0x10000:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

func authsvcFormPyStr(form url.Values, name string) string {
	vals, ok := form[name]
	if !ok || len(vals) == 0 {
		return "None"
	}
	return vals[0]
}

func authsvcLogTokenFailure(form url.Values, status int, body Obj) {
	if status < 400 {
		return
	}
	description := ""
	if body != nil {
		if Truthy(body["error_description"]) {
			description = AsStr(body["error_description"])
		} else if Truthy(body["error"]) {
			description = AsStr(body["error"])
		}
	}
	grant := form.Get("grant_type")
	if grant == "" {
		grant = "password"
	}
	usernameRepr := "None"
	if vals, ok := form["username"]; ok && len(vals) > 0 {
		usernameRepr = authsvcPyRepr(vals[0])
	}
	fmt.Printf("[auth-fail] %d grant=%s error=%s platform=%s platform_id=%s device_id=%s username=%s\n",
		status, grant, authsvcPyRepr(description),
		authsvcFormPyStr(form, "platform"), authsvcFormPyStr(form, "platform_id"),
		authsvcFormPyStr(form, "device_id"), usernameRepr)
}

func authsvcClientIP(c *Ctx) string {
	if c == nil {
		return ""
	}
	for _, header := range []string{"cf-connecting-ip", "x-forwarded-for", "x-real-ip"} {
		if value := c.R.Header.Get(header); value != "" {
			return strings.TrimSpace(strings.Split(value, ",")[0])
		}
	}
	if host, _, err := net.SplitHostPort(c.R.RemoteAddr); err == nil {
		return host
	}
	return c.R.RemoteAddr
}

func authsvcSignupCapError(vPlatform int, vPID string, hasVerified bool, deviceID string, clientIP string) (int, Obj, bool) {
	if authsvcSignupCapPlatformID > 0 && hasVerified {
		if authsvcIsVerifiedPlatform(vPlatform) {
			count := 0
			for _, record := range IterRecords(authsvcAuthAccountsCat) {
				if record == nil {
					continue
				}
				found := false
				for _, lv := range AsArr(record["platformLinks"]) {
					link := AsObj(lv)
					if link == nil {
						continue
					}
					if AsInt(link["platform"], 0) == vPlatform && PyStr(link["platformId"]) == vPID {
						found = true
						break
					}
				}
				if found {
					count++
				}
			}
			if count >= authsvcSignupCapPlatformID {
				status, body := authsvcOAuthError(400, "invalid_grant", "signup cap reached")
				return status, body, true
			}
		}
	}
	if authsvcSignupCapDeviceID > 0 && deviceID != "" {
		count := 0
		for _, record := range IterRecords(authsvcAuthAccountsCat) {
			if record != nil && authsvcContainsValue(AsArr(record["deviceIds"]), deviceID) {
				count++
			}
		}
		if count >= authsvcSignupCapDeviceID {
			status, body := authsvcOAuthError(400, "invalid_grant", "signup cap reached")
			return status, body, true
		}
	}
	if authsvcSignupCapIP > 0 && clientIP != "" {
		count := 0
		for _, record := range IterRecords(authsvcAuthAccountsCat) {
			if record != nil && authsvcStrOrEmpty(record["signupIp"]) == clientIP {
				count++
			}
		}
		if count >= authsvcSignupCapIP {
			status, body := authsvcOAuthError(400, "invalid_grant", "signup cap reached")
			return status, body, true
		}
	}
	return 0, nil, false
}

func authsvcPostConnectToken(c *Ctx) {
	form := c.PostForm()
	status, body := authsvcConnectToken(form, c)
	authsvcLogTokenFailure(form, status, body)
	c.JSON(status, body)
}

func authsvcConnectToken(form url.Values, c *Ctx) (int, Obj) {
	grantType := form.Get("grant_type")
	accountIDRaw := form.Get("account_id")
	username := form.Get("username")
	password := form.Get("password")
	platformRaw := form.Get("platform")
	platformID := authsvcNormalizePlatformID(form.Get("platform_id"))
	platformAuth := form.Get("platform_auth")
	refreshToken := form.Get("refresh_token")
	clientID := form.Get("client_id")
	clientSecret := form.Get("client_secret")
	deviceCode := form.Get("device_code")
	assertion := form.Get("assertion")
	deviceID := form.Get("device_id")
	deviceClass := AsInt(form.Get("device_class"), 0)
	verStr := strings.TrimSpace(form.Get("ver"))
	var ver *string
	if verStr != "" {
		ver = authsvcStrPtr(verStr)
	}

	platform, hasPlatform := authsvcPlatformInt(platformRaw)

	known := map[string]bool{
		"create_account": true,
		"cached_login":   true,
		"refresh_token":  true,
		"password":       true,
		"urn:ietf:params:oauth:grant-type:device_code": true,
		"identity_assertion":                           true,
	}
	effectiveGrant := "password"
	if known[grantType] {
		effectiveGrant = grantType
	}

	if effectiveGrant == "urn:ietf:params:oauth:grant-type:device_code" {
		if clientID != authsvcStudioClientID || clientSecret != authsvcStudioClientSecret {
			return authsvcOAuthError(400, "invalid_client", "invalid client")
		}
		if deviceCode == "" {
			return authsvcOAuthError(400, "invalid_request", "device_code required")
		}
		record := ReadRecord(authsvcAuthDeviceCat, deviceCode)
		if record == nil {
			return authsvcOAuthError(400, "invalid_grant", "invalid device code")
		}
		now := NowUnix()
		if AsInt(record["expiresAt"], 0) <= int(now) {
			record["status"] = "expired"
			WriteRecord(authsvcAuthDeviceCat, deviceCode, record)
			return authsvcOAuthError(400, "expired_token", "device code expired")
		}
		status := PyStr(record["status"])
		if status == "pending" {
			return authsvcOAuthError(400, "authorization_pending", "authorization pending")
		}
		if status == "denied" {
			record["status"] = "used"
			WriteRecord(authsvcAuthDeviceCat, deviceCode, record)
			return authsvcOAuthError(400, "access_denied", "access denied")
		}
		if status != "approved" {
			return authsvcOAuthError(400, "invalid_grant", "invalid device code")
		}
		aid := AsInt(record["accountId"], 0)
		account := authsvcReadAccount(aid)
		if account == nil {
			return authsvcOAuthError(400, "invalid_grant", "account not found")
		}
		record["status"] = "used"
		WriteRecord(authsvcAuthDeviceCat, deviceCode, record)
		return authsvcIssueTokens(account, nil, nil, ver, nil)
	}

	if effectiveGrant == "refresh_token" {
		if refreshToken == "" {
			return authsvcOAuthError(400, "invalid_grant", "refresh_token required")
		}
		stored := ReadRecord(authsvcAuthRefreshCat, refreshToken)
		if stored == nil {
			return authsvcOAuthError(400, "invalid_grant", "invalid refresh token")
		}
		now := NowUnix()
		if Truthy(stored["used"]) || AsInt(stored["expiresAt"], 0) <= int(now) {
			stored["used"] = true
			WriteRecord(authsvcAuthRefreshCat, refreshToken, stored)
			return authsvcOAuthError(400, "invalid_grant", "invalid or expired refresh token")
		}
		aid := AsInt(stored["accountId"], 0)
		account := authsvcReadAccount(aid)
		if account == nil {
			stored["used"] = true
			WriteRecord(authsvcAuthRefreshCat, refreshToken, stored)
			return authsvcOAuthError(400, "invalid_grant", "account not found")
		}
		stored["used"] = true
		WriteRecord(authsvcAuthRefreshCat, refreshToken, stored)
		var pPtr *int
		if stored["platform"] != nil {
			pPtr = authsvcIntPtr(AsInt(stored["platform"], 0))
		}
		var pidPtr *string
		if stored["platformId"] != nil {
			pidPtr = authsvcStrPtr(AsStr(stored["platformId"]))
		}
		verCandidate := ""
		if Truthy(stored["ver"]) {
			verCandidate = AsStr(stored["ver"])
		} else if ver != nil {
			verCandidate = *ver
		}
		var verOut *string
		if verCandidate != "" {
			verOut = authsvcStrPtr(verCandidate)
		}
		return authsvcIssueTokens(account, pPtr, pidPtr, verOut, nil)
	}

	if effectiveGrant == "cached_login" {
		if !hasPlatform || platformID == "" || platformAuth == "" || strings.TrimSpace(accountIDRaw) == "" {
			return authsvcOAuthError(400, "invalid_grant", "missing cached_login fields")
		}
		aid, ok := parsePythonInt(strings.TrimSpace(accountIDRaw))
		if !ok {
			return authsvcOAuthError(400, "invalid_grant", "invalid account_id")
		}
		verified, resolvedPID := authsvcVerifyPlatformAuth(platform, platformID, platformAuth)
		if !verified {
			return authsvcOAuthError(400, "invalid_grant", "unverifiable platform_auth")
		}
		authRecord := authsvcAuthAccount(aid)
		linked := false
		for _, lv := range AsArr(authRecord["platformLinks"]) {
			l := AsObj(lv)
			if l == nil {
				continue
			}
			if AsInt(l["platform"], 0) == platform && PyStr(l["platformId"]) == resolvedPID && authsvcLinkVisible(l, deviceID, aid, true) {
				linked = true
				break
			}
		}
		if !linked {
			return authsvcOAuthError(400, "invalid_grant", "account not linked to platform identity")
		}
		account := authsvcReadAccount(aid)
		if account == nil {
			return authsvcOAuthError(400, "invalid_grant", "account not found")
		}
		authsvcLinkPlatform(authRecord, platform, resolvedPID, deviceID)
		authsvcSaveAuthAccount(authRecord)
		return authsvcIssueTokens(account, authsvcIntPtr(platform), authsvcStrPtr(resolvedPID), ver, nil)
	}

	if effectiveGrant == "identity_assertion" {
		if assertion == "" {
			return authsvcOAuthError(400, "invalid_grant", "assertion required")
		}
		if JWTSecret() == "" {
			return authsvcOAuthError(500, "server_error", "JWT_SECRET is not configured")
		}
		claims := DecodeJWT(assertion)
		if claims == nil {
			return authsvcOAuthError(400, "invalid_grant", "invalid assertion")
		}
		p := AsInt(claims["platform"], 101)
		pidRaw := claims["platform_id"]
		if !Truthy(pidRaw) {
			pidRaw = claims["platformId"]
		}
		pid := strings.TrimSpace(authsvcStrOrEmpty(pidRaw))
		if pid == "" {
			return authsvcOAuthError(400, "invalid_grant", "invalid assertion")
		}
		links := authsvcFindLinksForPlatformID(p, true, pid)
		if len(links) > 1 {
			return authsvcOAuthError(400, "invalid_grant", "multiple accounts linked")
		}
		if len(links) == 1 {
			account := authsvcReadAccount(AsInt(links[0]["accountId"], 0))
			if account == nil {
				return authsvcOAuthError(400, "invalid_grant", "account not found")
			}
			authRecord := authsvcAuthAccount(AsInt(account["accountId"], 0))
			authsvcLinkPlatform(authRecord, p, pid, "")
			authsvcSaveAuthAccount(authRecord)
			return authsvcIssueTokens(account, authsvcIntPtr(p), authsvcStrPtr(pid), ver, nil)
		}
		aid := NextNumericID(authsvcAccountsCat, 1001)
		account := authsvcDefaultAccount(aid)
		account["username"] = authsvcRandomUsername()
		account["displayName"] = account["username"]
		account["platforms"] = p
		account["createdAt"] = authsvcNowIso()
		authsvcWriteAccount(account)
		authRecord := authsvcAuthAccount(aid)
		authsvcLinkPlatform(authRecord, p, pid, "")
		authsvcSaveAuthAccount(authRecord)
		return authsvcIssueTokens(account, authsvcIntPtr(p), authsvcStrPtr(pid), ver, Obj{"created": true})
	}

	if effectiveGrant == "create_account" {
		hasVerified := false
		vPlatform := 0
		vPID := ""
		if hasPlatform && platformID != "" && platformAuth != "" {
			verified, resolvedPID := authsvcVerifyPlatformAuth(platform, platformID, platformAuth)
			if verified && !authsvcIsPlaceholderIdentity(platform, true, resolvedPID) {
				hasVerified = true
				vPlatform = platform
				vPID = resolvedPID
			}
		}

		if hasVerified {
			links := authsvcVisibleLinks(authsvcFindLinksForPlatformID(vPlatform, true, vPID), vPlatform, true, deviceID)
			existing := authsvcPrimaryLink(links)
			if existing != nil {
				existingAccount := authsvcReadAccount(AsInt(existing["accountId"], 0))
				if existingAccount != nil {
					existingAuth := authsvcAuthAccount(AsInt(existing["accountId"], 0))
					authsvcLinkPlatform(existingAuth, vPlatform, vPID, deviceID)
					if deviceID != "" {
						authsvcAppendDeviceID(existingAuth, deviceID)
					}
					authsvcSaveAuthAccount(existingAuth)
					return authsvcIssueTokens(existingAccount, authsvcIntPtr(vPlatform), authsvcStrPtr(vPID), ver, nil)
				}
			}
		}

		if status, body, hasErr := authsvcSignupCapError(vPlatform, vPID, hasVerified, deviceID, authsvcClientIP(c)); hasErr {
			return status, body
		}

		aid := NextNumericID(authsvcAccountsCat, 1)
		account := authsvcDefaultAccount(aid)
		account["username"] = authsvcRandomUsername()
		account["displayName"] = account["username"]
		account["createdAt"] = authsvcNowIso()
		if hasPlatform {
			account["platforms"] = platform
		}
		authsvcWriteAccount(account)
		authRecord := authsvcAuthAccount(aid)
		if deviceID != "" {
			authsvcAppendDeviceID(authRecord, deviceID)
		}
		if hasVerified {
			authsvcLinkPlatform(authRecord, vPlatform, vPID, deviceID)
			platformID = vPID
		} else {
			platformID = ""
		}
		if password != "" {
			ph, ps := HashPassword(password)
			authRecord["passwordHash"] = ph
			authRecord["passwordSalt"] = ps
		}
		clientIP := authsvcClientIP(c)
		if clientIP != "" {
			authRecord["signupIp"] = clientIP
		}
		authsvcSaveAuthAccount(authRecord)

		var tokenPlatform *int
		if platformID != "" {
			if hasPlatform {
				tokenPlatform = authsvcIntPtr(platform)
			}
		} else {
			tokenPlatform = authsvcIntPtr(0)
		}
		seedPlatform := 0
		if tokenPlatform != nil {
			seedPlatform = *tokenPlatform
		}
		seedVersion := os.Getenv("GAME_VERSION")
		if ver != nil && *ver != "" {
			seedVersion = *ver
		}
		authsvcSeedOrientationPresence(aid, seedPlatform, deviceClass, seedVersion)

		var tokenPID *string
		if platformID != "" {
			tokenPID = authsvcStrPtr(platformID)
		}
		return authsvcIssueTokens(account, tokenPlatform, tokenPID, ver, nil)
	}

	// password grant (default)
	account := authsvcResolveAccountForPassword(username, accountIDRaw)
	targetID := 0
	if account != nil {
		targetID = AsInt(account["accountId"], 0)
	}

	hasVerified := false
	vPlatform := 0
	vPID := ""
	if hasPlatform && platformID != "" && platformAuth != "" {
		verified, resolvedPID := authsvcVerifyPlatformAuth(platform, platformID, platformAuth)
		if verified && !authsvcIsPlaceholderIdentity(platform, true, resolvedPID) {
			hasVerified = true
			vPlatform = platform
			vPID = resolvedPID
		}
	}

	authorized := false
	authRecord := Obj{}
	if account != nil {
		authRecord = authsvcAuthAccount(targetID)
		if VerifyPassword(password, authsvcStrValue(authRecord["passwordHash"]), authsvcStrValue(authRecord["passwordSalt"])) {
			authorized = true
		} else if !Truthy(authRecord["passwordHash"]) && hasVerified {
			for _, lv := range AsArr(authRecord["platformLinks"]) {
				link := AsObj(lv)
				if link == nil {
					continue
				}
				if AsInt(link["platform"], 0) == vPlatform && PyStr(link["platformId"]) == vPID && authsvcLinkVisible(link, deviceID, targetID, true) {
					authorized = true
					break
				}
			}
		}
	}

	if authorized && account != nil {
		var resolvedPlatform *int
		var resolvedPID *string
		if hasVerified {
			authsvcLinkPlatform(authRecord, vPlatform, vPID, deviceID)
			authsvcSaveAuthAccount(authRecord)
			resolvedPlatform = authsvcIntPtr(vPlatform)
			resolvedPID = authsvcStrPtr(vPID)
		}
		if deviceID != "" {
			if authsvcAppendDeviceID(authRecord, deviceID) {
				authsvcSaveAuthAccount(authRecord)
			}
		}
		return authsvcIssueTokens(account, resolvedPlatform, resolvedPID, ver, nil)
	}

	if hasVerified && (account == nil || !Truthy(authRecord["passwordHash"])) {
		links := authsvcVisibleLinks(authsvcFindLinksForPlatformID(vPlatform, true, vPID), vPlatform, true, deviceID)
		best := authsvcPrimaryLink(links)
		if best != nil {
			linkedAccount := authsvcReadAccount(AsInt(best["accountId"], 0))
			if linkedAccount != nil {
				linkedAuth := authsvcAuthAccount(AsInt(best["accountId"], 0))
				authsvcLinkPlatform(linkedAuth, vPlatform, vPID, deviceID)
				if deviceID != "" {
					authsvcAppendDeviceID(linkedAuth, deviceID)
				}
				authsvcSaveAuthAccount(linkedAuth)
				return authsvcIssueTokens(linkedAccount, authsvcIntPtr(vPlatform), authsvcStrPtr(vPID), ver, nil)
			}
		}
	}

	if account == nil {
		return authsvcOAuthError(400, "invalid_grant", "account not found")
	}
	return authsvcOAuthError(400, "invalid_grant", "invalid credentials")
}

// ---------------------------------------------------------------------------
// Password change / recovery / reset
// ---------------------------------------------------------------------------

func authsvcPostAccountMeChangePassword(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	form := c.PostForm()
	newPassword := form.Get("newPassword")
	oldPassword := form.Get("oldPassword")
	if newPassword == "" {
		c.JSON(400, Obj{"success": false, "error": "newPassword required"})
		return
	}
	account := authsvcReadAccount(authID)
	if account == nil {
		c.Empty(404)
		return
	}
	authRecord := authsvcAuthAccount(authID)
	if Truthy(authRecord["passwordHash"]) {
		if !VerifyPassword(oldPassword, authsvcStrValue(authRecord["passwordHash"]), authsvcStrValue(authRecord["passwordSalt"])) {
			c.JSON(400, Obj{"success": false, "error": "old password incorrect"})
			return
		}
	}
	ph, ps := HashPassword(newPassword)
	authRecord["passwordHash"] = ph
	authRecord["passwordSalt"] = ps
	authsvcSaveAuthAccount(authRecord)
	c.OK(Obj{"success": true})
}

func authsvcFindAccountByEmail(email string) Obj {
	target := Casefold(strings.TrimSpace(email))
	if target == "" {
		return nil
	}
	for _, account := range authsvcAllAccounts() {
		if Casefold(strings.TrimSpace(authsvcStrOrEmpty(account["email"]))) == target {
			return account
		}
	}
	return nil
}

func authsvcPostAccountRecoverPassword(c *Ctx) {
	form := c.PostForm()
	address := strings.TrimSpace(form.Get("email"))
	if address == "" || !strings.Contains(address, "@") {
		c.OK(Obj{"Success": false, "Error": "invalid email", "error_id": nil})
		return
	}
	account := authsvcFindAccountByEmail(address)
	now := NowUnix()
	if account != nil {
		authsvcAuthAccount(AsInt(account["accountId"], 0))
		reset := ReadRecord(authsvcAuthResetCat, Casefold(address))
		if reset != nil {
			issuedAt := AsInt(reset["issuedAt"], 0)
			if int(now)-issuedAt < authsvcResetCooldownSeconds {
				c.OK(Obj{"Success": true, "Error": nil, "error_id": nil})
				return
			}
		}
		code := fmt.Sprintf("%06d", authsvcRandBelow(1000000))
		record := Obj{
			"email":     Casefold(address),
			"accountId": AsInt(account["accountId"], 0),
			"code":      code,
			"issuedAt":  now,
			"expiresAt": now + authsvcResetCodeTTLSeconds,
			"used":      false,
		}
		WriteRecord(authsvcAuthResetCat, Casefold(address), record)
		fmt.Printf("[auth] password recovery code %s for %s (https://rec.net/reset-password?email=%s&code=%s)\n", code, address, address, code)
	}
	c.OK(Obj{"Success": true, "Error": nil, "error_id": nil})
}

func authsvcPostAccountResetPassword(c *Ctx) {
	form := c.PostForm()
	email := form.Get("email")
	code := form.Get("code")
	newPassword := form.Get("newPassword")
	if strings.TrimSpace(email) == "" || strings.TrimSpace(code) == "" || newPassword == "" {
		c.JSON(400, Obj{"success": false, "error": "missing field"})
		return
	}
	key := Casefold(strings.TrimSpace(email))
	record := ReadRecord(authsvcAuthResetCat, key)
	now := NowUnix()
	const genericError = "invalid or expired code"
	if record == nil {
		c.JSON(400, Obj{"success": false, "error": genericError})
		return
	}
	if Truthy(record["used"]) {
		c.JSON(400, Obj{"success": false, "error": genericError})
		return
	}
	if AsInt(record["expiresAt"], 0) <= int(now) {
		record["used"] = true
		WriteRecord(authsvcAuthResetCat, key, record)
		c.JSON(400, Obj{"success": false, "error": genericError})
		return
	}
	if authsvcStrOrEmpty(record["code"]) != strings.TrimSpace(code) {
		record["used"] = true
		WriteRecord(authsvcAuthResetCat, key, record)
		c.JSON(400, Obj{"success": false, "error": genericError})
		return
	}
	account := authsvcReadAccount(AsInt(record["accountId"], 0))
	if account == nil {
		record["used"] = true
		WriteRecord(authsvcAuthResetCat, key, record)
		c.JSON(400, Obj{"success": false, "error": genericError})
		return
	}
	authRecord := authsvcAuthAccount(AsInt(account["accountId"], 0))
	ph, ps := HashPassword(newPassword)
	authRecord["passwordHash"] = ph
	authRecord["passwordSalt"] = ps
	authsvcSaveAuthAccount(authRecord)

	record["used"] = true
	WriteRecord(authsvcAuthResetCat, key, record)
	authsvcRevokeRefreshTokensForAccount(AsInt(account["accountId"], 0))
	c.OK(Obj{"success": true})
}

// ---------------------------------------------------------------------------
// Privileges / roles
// ---------------------------------------------------------------------------

func authsvcGetPrivilegesMeRestrictions(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	record := authsvcAuthAccount(authID)
	arr, isList := record["restrictions"].([]any)
	if !isList {
		c.OK([]any{})
		return
	}
	out := []any{}
	for _, rv := range arr {
		r := AsObj(rv)
		if r == nil {
			continue
		}
		name := ""
		if v, exists := r["Name"]; exists {
			name = PyStr(v)
		}
		description := ""
		if v, exists := r["Description"]; exists {
			description = PyStr(v)
		}
		out = append(out, Obj{
			"AccountId":                 AsInt(authsvcGetOr(r, "AccountId", authID), 0),
			"Name":                      name,
			"Description":               description,
			"EndDate":                   authsvcGetOr(r, "EndDate", nil),
			"AssociatedAccountId":       authsvcGetOr(r, "AssociatedAccountId", nil),
			"AssociatedAccountUsername": authsvcGetOr(r, "AssociatedAccountUsername", nil),
			"ReportCategory":            authsvcGetOr(r, "ReportCategory", nil),
			"DisplayReason":             authsvcGetOr(r, "DisplayReason", nil),
		})
	}
	c.OK(out)
}

func authsvcRoleFlag(accountID int, role string) (bool, bool) {
	account := authsvcReadAccount(accountID)
	if account == nil {
		return false, false
	}
	authRecord := authsvcAuthAccount(accountID)
	wanted := Casefold(role)
	for _, rv := range AsArr(authRecord["roles"]) {
		if s, ok := rv.(string); ok && Casefold(s) == wanted {
			return true, true
		}
	}
	return false, true
}

func authsvcIsSignedDigitStr(s string) bool {
	return IsDigitStr(strings.TrimLeft(strings.TrimSpace(s), "-"))
}

func authsvcRoleByIDSpecific(c *Ctx, role string) {
	idStr := c.Param("id")
	if !authsvcIsSignedDigitStr(idStr) {
		c.Empty(404)
		return
	}
	aid, ok := parsePythonInt(strings.TrimSpace(idStr))
	if !ok {
		c.Empty(404)
		return
	}
	value, exists := authsvcRoleFlag(aid, role)
	if !exists {
		c.Empty(404)
		return
	}
	c.OK(value)
}

func authsvcRoleListSpecific(c *Ctx, role string) {
	out := []int{}
	seen := map[int]bool{}
	for _, raw := range c.QueryAll("id") {
		s := strings.TrimSpace(raw)
		if !authsvcIsSignedDigitStr(s) {
			continue
		}
		aid, ok := parsePythonInt(s)
		if !ok {
			continue
		}
		if seen[aid] {
			continue
		}
		seen[aid] = true
		if value, exists := authsvcRoleFlag(aid, role); exists && value {
			out = append(out, aid)
		}
	}
	c.OK(out)
}

func authsvcGetRoleDeveloperByID(c *Ctx) { authsvcRoleByIDSpecific(c, "developer") }

func authsvcGetRoleDeveloper(c *Ctx) { authsvcRoleListSpecific(c, "developer") }

func authsvcGetRoleModeratorByID(c *Ctx) { authsvcRoleByIDSpecific(c, "moderator") }

func authsvcGetRoleModerator(c *Ctx) { authsvcRoleListSpecific(c, "moderator") }

func authsvcGetRoleScreenshareByID(c *Ctx) { authsvcRoleByIDSpecific(c, "screenshare") }
