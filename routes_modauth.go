package main

// Moderator Discord sign-in for the mod panel (separate from the game
// auth service). Flow:
//   GET /modauth/discord/login     -> redirect to Discord OAuth2 (identify)
//   GET /modauth/discord/callback  -> code exchange, @me lookup, upsert the
//                                     user record in data/mod_discord_users/,
//                                     then redirect to the panel with a
//                                     session token in the URL fragment
//   GET /modauth/me                -> the caller's stored record (panel check)
//   GET /modauth/done              -> landing page used when MOD_PANEL_URL
//                                     is not configured
//
// Configuration (env): DISCORD_CLIENT_ID / DISCORD_CLIENT_SECRET (required
// for login), DISCORD_REDIRECT_URI (default https://ns.rec.run/modauth/
// discord/callback), MOD_PANEL_URL (where to send authorized users;
// defaults to the built-in /modauth/done page).
//
// Authorization: a Discord user is authorized iff their ID is listed in
// static/mod_discord_allowlist.json ({"discordIds": [...]} or a bare
// array), read per request. Everyone who completes Discord OAuth gets a
// stored record; allowlisted users get a session token, everyone else is
// redirected back with #error=not_authorized (their ID is included so an
// admin can add them).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	modDiscordUsersCat     = "mod_discord_users"
	modDiscordStateCat     = "mod_discord_oauth_state"
	modDiscordAllowlistKey = "mod_discord_allowlist.json"
	modDiscordTokenTTL     = 7 * 24 * 3600
	modDiscordStateTTL     = 600
)

func modDiscordClientID() string     { return os.Getenv("DISCORD_CLIENT_ID") }
func modDiscordClientSecret() string { return os.Getenv("DISCORD_CLIENT_SECRET") }

func modDiscordRedirectURI() string {
	if v := os.Getenv("DISCORD_REDIRECT_URI"); v != "" {
		return v
	}
	return "https://ns.rec.run/modauth/discord/callback"
}

// modDiscordDoneBase is where login outcomes are sent: the configured
// panel URL, or the built-in done page (relative).
func modDiscordDoneBase() string {
	if v := os.Getenv("MOD_PANEL_URL"); v != "" {
		return strings.TrimSuffix(v, "#")
	}
	return "/modauth/done"
}

func modDiscordDoneRedirect(c *Ctx, fragment string) {
	loc := modDiscordDoneBase()
	if fragment != "" {
		loc += "#" + fragment
	}
	c.Redirect(loc, 302)
}

// modDiscordParseAllowlist accepts {"discordIds": [...]} or a bare array.
// Entries may be JSON strings ("123") or bare numbers (123): the file is
// often hand-edited without quotes, and a number-vs-string type mismatch
// previously made the whole allowlist read as empty. Numbers are taken
// from the raw JSON text so no float precision is lost on 64-bit IDs.
func modDiscordParseAllowlist(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	var raw struct {
		DiscordIDs []json.RawMessage `json:"discordIds"`
		IDs        []json.RawMessage `json:"ids"`
	}
	if err := json.Unmarshal(data, &raw); err == nil {
		ids := raw.DiscordIDs
		if len(ids) == 0 {
			ids = raw.IDs
		}
		return modDiscordCleanRawIDs(ids)
	}
	var bare []json.RawMessage
	if err := json.Unmarshal(data, &bare); err == nil {
		return modDiscordCleanRawIDs(bare)
	}
	return nil
}

func modDiscordCleanRawIDs(raws []json.RawMessage) []string {
	out := []string{}
	for _, r := range raws {
		s := strings.TrimSpace(string(r))
		if len(s) >= 2 && s[0] == '"' {
			var str string
			if err := json.Unmarshal(r, &str); err != nil {
				continue
			}
			s = str
		}
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func modDiscordAllowlist() []string {
	raw, ok := ReadStatic(modDiscordAllowlistKey)
	if !ok {
		return nil
	}
	return modDiscordParseAllowlist(raw)
}

func modDiscordIsAllowed(id string) bool {
	for _, allowed := range modDiscordAllowlist() {
		if allowed == id {
			return true
		}
	}
	return false
}

func modDiscordRandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func modDiscordLogin(c *Ctx) {
	clientID := modDiscordClientID()
	if clientID == "" || modDiscordClientSecret() == "" {
		modDiscordDoneRedirect(c, "error=not_configured")
		return
	}
	state := modDiscordRandomHex(32)
	WriteRecord(modDiscordStateCat, state, Obj{"createdAt": NowUnix()})
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("response_type", "code")
	q.Set("scope", "identify")
	q.Set("state", state)
	q.Set("redirect_uri", modDiscordRedirectURI())
	c.Redirect("https://discord.com/oauth2/authorize?"+q.Encode(), 302)
}

type modDiscordUser struct {
	ID            string `json:"id"`
	Username      string `json:"username"`
	GlobalName    string `json:"global_name"`
	Avatar        string `json:"avatar"`
	Discriminator string `json:"discriminator"`
}

func modDiscordHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

func modDiscordExchangeCode(code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", modDiscordClientID())
	form.Set("client_secret", modDiscordClientSecret())
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", modDiscordRedirectURI())
	req, err := http.NewRequest("POST", "https://discord.com/api/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := modDiscordHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("discord token exchange failed (%d): %s", resp.StatusCode, string(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("discord token exchange: bad response")
	}
	return out.AccessToken, nil
}

func modDiscordFetchUser(accessToken string) (*modDiscordUser, error) {
	req, err := http.NewRequest("GET", "https://discord.com/api/users/@me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := modDiscordHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("discord @me failed (%d)", resp.StatusCode)
	}
	var user modDiscordUser
	if err := json.Unmarshal(body, &user); err != nil || user.ID == "" {
		return nil, fmt.Errorf("discord @me: bad response")
	}
	return &user, nil
}

// modDiscordUpsertUser stores (or refreshes) the record for a Discord
// user who completed OAuth, and returns it with the live authorization
// state applied.
func modDiscordUpsertUser(user *modDiscordUser) Obj {
	record := ReadRecord(modDiscordUsersCat, user.ID)
	if record == nil {
		record = Obj{
			"discordId":   user.ID,
			"createdAt":   IsoNoMicro(NowUTC()),
			"loginCount":  0,
			"accountId":   nil,
			"permissions": []any{},
		}
	}
	record["discordId"] = user.ID
	record["username"] = user.Username
	if user.GlobalName != "" {
		record["globalName"] = user.GlobalName
	}
	if user.Avatar != "" {
		record["avatar"] = user.Avatar
	}
	record["authorized"] = modDiscordIsAllowed(user.ID)
	record["lastLoginAt"] = IsoNoMicro(NowUTC())
	record["loginCount"] = AsInt(record["loginCount"], 0) + 1
	WriteRecord(modDiscordUsersCat, user.ID, record)
	return record
}

func modDiscordCallback(c *Ctx) {
	code := c.Query("code")
	state := c.Query("state")
	saved := ReadRecord(modDiscordStateCat, state)
	if saved != nil {
		DeleteRecord(modDiscordStateCat, state)
	}
	if code == "" || saved == nil || NowUnix()-int64(AsInt(saved["createdAt"], 0)) > modDiscordStateTTL {
		modDiscordDoneRedirect(c, "error=invalid_state")
		return
	}
	accessToken, err := modDiscordExchangeCode(code)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[modauth] token exchange failed: %v\n", err)
		modDiscordDoneRedirect(c, "error=exchange_failed")
		return
	}
	user, err := modDiscordFetchUser(accessToken)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[modauth] @me fetch failed: %v\n", err)
		modDiscordDoneRedirect(c, "error=exchange_failed")
		return
	}
	record := modDiscordUpsertUser(user)
	if !Truthy(record["authorized"]) {
		frag := url.Values{}
		frag.Set("error", "not_authorized")
		frag.Set("discord_id", user.ID)
		modDiscordDoneRedirect(c, frag.Encode())
		return
	}
	now := NowUnix()
	claims := Obj{
		"sub":             fmt.Sprintf("%d", AsInt(record["accountId"], 0)),
		"discordId":       user.ID,
		"discordUsername": user.Username,
		"iat":             now,
		"exp":             now + modDiscordTokenTTL,
	}
	token := EncodeJWT(claims)
	frag := url.Values{}
	frag.Set("access_token", token)
	frag.Set("discord_id", user.ID)
	modDiscordDoneRedirect(c, frag.Encode())
}

func modDiscordClaimsFromRequest(c *Ctx) Obj {
	auth := c.R.Header.Get("Authorization")
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") || parts[1] == "" {
		return nil
	}
	return DecodeJWT(parts[1])
}

func modDiscordMe(c *Ctx) {
	claims := modDiscordClaimsFromRequest(c)
	if claims == nil {
		c.Unauthorized()
		return
	}
	discordID := AsStr(claims["discordId"])
	if discordID == "" {
		c.Unauthorized()
		return
	}
	record := ReadRecord(modDiscordUsersCat, discordID)
	if record == nil {
		c.Unauthorized()
		return
	}
	c.OK(Obj{
		"discordId":   discordID,
		"username":    record["username"],
		"globalName":  record["globalName"],
		"accountId":   record["accountId"],
		"authorized":  modDiscordIsAllowed(discordID),
		"createdAt":   record["createdAt"],
		"lastLoginAt": record["lastLoginAt"],
		"loginCount":  record["loginCount"],
		"permissions": record["permissions"],
	})
}

const modDiscordDoneHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>Signed in | rec.run moderation</title>
<style>
  body{margin:0;min-height:100vh;background:#09131a;color:#e8f4f9;font-family:"Changa One","Arial Rounded MT Bold","Helvetica Neue",Arial,sans-serif;display:flex;align-items:center;justify-content:center;padding:24px}
  .card{max-width:460px;width:100%;padding:24px;border:3px solid rgba(0,202,255,.35);border-radius:14px;background:rgba(255,255,255,.05);text-align:center}
  h1{font-size:34px;margin:0 0 10px;color:#00caff;font-weight:400}
  p{color:#b9ccd5;line-height:1.5}
  p.bad{color:#ff8080}
</style>
</head>
<body>
<div class="card">
  <h1 id="title">Signing you in…</h1>
  <p id="msg">One moment.</p>
</div>
<script>
(function(){
  var h = new URLSearchParams(location.hash.replace(/^#/, ""));
  var title = document.getElementById("title"), msg = document.getElementById("msg");
  var errors = {
    not_authorized: "That Discord account isn't on the moderator allowlist yet. Quote this Discord ID to an admin: ",
    not_configured: "Discord sign-in isn't configured on the server yet.",
    invalid_state: "That sign-in link expired. Please try again.",
    exchange_failed: "Discord sign-in failed on the server. Please try again."
  };
  var err = h.get("error");
  if (err) {
    document.title = "Sign-in problem | rec.run moderation";
    title.textContent = "Sign-in problem";
    msg.className = "bad";
    msg.textContent = (errors[err] || "Sign-in failed.") + (err === "not_authorized" && h.get("discord_id") ? h.get("discord_id") : "");
    return;
  }
  var token = h.get("access_token");
  if (token) {
    try {
      localStorage.setItem("recrun_mod_session", JSON.stringify({
        access_token: token,
        discord_id: h.get("discord_id") || "",
        saved_at: Date.now()
      }));
    } catch (e) {}
    title.textContent = "You're signed in";
    msg.textContent = "You can close this tab and return to the moderation panel.";
    return;
  }
  title.textContent = "No sign-in data";
  msg.className = "bad";
  msg.textContent = "This page expects a Discord sign-in redirect. Start again from the mod panel login page.";
})();
</script>
</body>
</html>
`

func modDiscordDone(c *Ctx) {
	c.Data(200, []byte(modDiscordDoneHTML), "text/html; charset=utf-8")
}

func registerModauth(r *Router) {
	r.Get("/discord/login", modDiscordLogin)
	r.Get("/discord/callback", modDiscordCallback)
	r.Get("/discord/done", modDiscordDone)
	r.Get("/me", modDiscordMe)
}
