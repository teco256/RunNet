package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// modapiTestSetup isolates DataDir/StaticDir in temp dirs with one
// allowlisted Discord moderator ("999" / modtester, game account 1).
func modapiTestSetup(t *testing.T) {
	t.Helper()
	oldData, oldStatic := DataDir, StaticDir
	DataDir = t.TempDir()
	StaticDir = t.TempDir()
	t.Cleanup(func() { DataDir, StaticDir = oldData, oldStatic })
	if err := os.WriteFile(filepath.Join(StaticDir, "mod_discord_allowlist.json"), []byte(`{"discordIds":["999"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	WriteRecord(modDiscordUsersCat, "999", Obj{
		"discordId": "999", "username": "modtester", "accountId": 1, "loginCount": 1,
	})
}

func modapiTestCtx(method, path, discordID, body string, params map[string]string) (*Ctx, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if discordID != "" {
		token := EncodeJWT(Obj{
			"sub": "1", "discordId": discordID,
			"iat": NowUnix(), "exp": NowUnix() + 3600,
		})
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	ctx := &Ctx{W: rec, R: req, Params: params}
	ctx.body = []byte(body)
	return ctx, rec
}

func TestModapiRequire(t *testing.T) {
	modapiTestSetup(t)

	ctx, rec := modapiTestCtx("GET", "/modapi/summary", "", "", nil)
	if _, ok := modapiRequire(ctx); ok || rec.Code != 401 {
		t.Fatalf("no token: ok=%v code=%d, want false/401", ok, rec.Code)
	}

	ctx, rec = modapiTestCtx("GET", "/modapi/summary", "888", "", nil)
	if _, ok := modapiRequire(ctx); ok || rec.Code != 401 {
		t.Fatalf("unlisted user: ok=%v code=%d, want false/401", ok, rec.Code)
	}

	ctx, rec = modapiTestCtx("GET", "/modapi/summary", "999", "", nil)
	sess, ok := modapiRequire(ctx)
	if !ok || sess.Username != "modtester" || sess.AccountID != 1 {
		t.Fatalf("allowlisted: ok=%v sess=%+v code=%d", ok, sess, rec.Code)
	}
}

func TestModapiReportKindCategorySeverity(t *testing.T) {
	modapiTestSetup(t)

	kind, _ := modapiReportKind(Obj{"chat_message_id": 12, "reported_player_id": 42})
	if kind != "chat" {
		t.Fatalf("chat kind = %q", kind)
	}
	kind, ref := modapiReportKind(Obj{"invention_id": 7, "reported_player_id": 42})
	if kind != "invention" || ref != 7 {
		t.Fatalf("invention kind/ref = %q/%d", kind, ref)
	}
	kind, _ = modapiReportKind(Obj{"reported_player_id": 42})
	if kind != "player" {
		t.Fatalf("player kind = %q", kind)
	}
	if got := modapiCategoryLabel(101); got != "Sexual content" {
		t.Fatalf("category 101 label = %q", got)
	}
	if got := modapiCategoryLabel(3); got != "Cheating" {
		t.Fatalf("category 3 label = %q", got)
	}
	if modapiSeverity(102) != "high" || modapiSeverity(3) != "medium" || modapiSeverity(6) != "low" {
		t.Fatal("severity mapping wrong")
	}

	priors := modapiReportCounts([]Obj{
		{"reported_player_id": 42},
		{"reported_player_id": 42, "modStatus": "dismissed"},
		{"reported_player_id": 9},
	})
	if priors[42] != 1 || priors[9] != 1 {
		t.Fatalf("priors = %v, want 42:1 9:1", priors)
	}
}

func TestModapiReportBanAndDismiss(t *testing.T) {
	modapiTestSetup(t)
	WriteRecord(apiCategoryReports, 7, Obj{
		"id": 7, "reporter_player_id": 5, "reported_player_id": 42,
		"ReportCategory": 3, "details": "speed hacking", "banned": false, "ban_expires": nil,
	})
	WriteRecord(apiCategoryReports, 8, Obj{
		"id": 8, "reporter_player_id": 5, "reported_player_id": 43,
		"ReportCategory": 6, "details": "rude", "banned": false, "ban_expires": nil,
	})

	before := NowUnix()
	ctx, rec := modapiTestCtx("POST", "/modapi/reports/7/action", "999",
		`{"action":"ban","durationMinutes":1440,"note":"confirmed on clip"}`,
		map[string]string{"id": "7"})
	modapiHandleReportAction(ctx)
	after := NowUnix()
	if rec.Code != 200 {
		t.Fatalf("ban: code=%d body=%s", rec.Code, rec.Body.String())
	}
	stored := ReadRecord(apiCategoryReports, 7)
	if !Truthy(stored["banned"]) {
		t.Fatalf("ban: banned not set: %v", stored)
	}
	exp := int64(AsInt(stored["ban_expires"], 0))
	if exp < before+86400 || exp > after+86400 {
		t.Fatalf("ban_expires=%d, want within [%d,%d]", exp, before+86400, after+86400)
	}
	if AsStr(stored["modStatus"]) != "actioned" || AsStr(stored["modBy"]) != "modtester" {
		t.Fatalf("ban: mod fields = %v", stored)
	}
	audit := IterRecords(modAPIAuditCat)
	if len(audit) != 1 || !strings.Contains(AsStr(audit[0]["Action"]), "Banned") {
		t.Fatalf("audit = %v, want one Banned entry", audit)
	}
	if !modapiBannedAccounts(IterRecords(apiCategoryReports))[42] {
		t.Fatal("banned accounts set missing 42")
	}
	if apiActiveBan(42) == nil {
		t.Fatal("apiActiveBan does not see the panel ban (game would not enforce it)")
	}

	ctx, rec = modapiTestCtx("POST", "/modapi/reports/8/action", "999",
		`{"action":"dismiss","note":"not against rules"}`,
		map[string]string{"id": "8"})
	modapiHandleReportAction(ctx)
	if rec.Code != 200 {
		t.Fatalf("dismiss: code=%d body=%s", rec.Code, rec.Body.String())
	}
	stored = ReadRecord(apiCategoryReports, 8)
	if AsStr(stored["modStatus"]) != "dismissed" || Truthy(stored["banned"]) {
		t.Fatalf("dismiss: stored = %v", stored)
	}
}

func TestModapiPlayerBanPermanentAndRestrict(t *testing.T) {
	modapiTestSetup(t)
	WriteRecord("accounts", 42, Obj{"accountId": 42, "username": "badguy", "displayName": "Bad Guy"})

	ctx, rec := modapiTestCtx("POST", "/modapi/players/42/action", "999",
		`{"action":"restrict","durationMinutes":1440,"note":"chat timeout"}`,
		map[string]string{"id": "42"})
	modapiPlayerAction(ctx)
	if rec.Code != 200 {
		t.Fatalf("restrict: code=%d body=%s", rec.Code, rec.Body.String())
	}
	auth := ReadRecord("auth_accounts", 42)
	arr, _ := auth["restrictions"].([]any)
	if len(arr) != 1 {
		t.Fatalf("restrictions = %v, want 1", auth["restrictions"])
	}
	entry := AsObj(arr[0])
	if entry == nil || AsStr(entry["Description"]) != "chat timeout" || entry["EndDate"] == nil {
		t.Fatalf("restriction entry = %v", entry)
	}

	ctx, rec = modapiTestCtx("POST", "/modapi/players/42/action", "999",
		`{"action":"ban","note":"repeat offender"}`,
		map[string]string{"id": "42"})
	modapiPlayerAction(ctx)
	if rec.Code != 200 {
		t.Fatalf("player ban: code=%d body=%s", rec.Code, rec.Body.String())
	}
	foundPermanent := false
	for _, rep := range IterRecords(apiCategoryReports) {
		if AsInt(rep["reported_player_id"], 0) == 42 && Truthy(rep["banned"]) &&
			AsInt(rep["ban_expires"], 0) == apiPermanentBanSeconds {
			foundPermanent = true
		}
	}
	if !foundPermanent {
		t.Fatal("no permanent ban report row created for player 42")
	}

	ctx, rec = modapiTestCtx("POST", "/modapi/players/42/action", "999",
		`{"action":"unban"}`,
		map[string]string{"id": "42"})
	modapiPlayerAction(ctx)
	if rec.Code != 200 {
		t.Fatalf("unban: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if modapiBannedAccounts(IterRecords(apiCategoryReports))[42] {
		t.Fatal("player 42 still banned after unban")
	}
}
