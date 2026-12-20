package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Port of routes/import_rooms.py, mounted at the root as /import.
// The Recflare import runs in a goroutine (python threading.Thread)
// writing progress to import_jobs records; file imports are synchronous.
// Prefix imp_ is shared with roomimport.go's core helpers (imp_now,
// imp_int, imp_objSlice, ...), which are reused here, not redefined.

const impJobsCategory = "import_jobs"

var impJobMu sync.Mutex

// impNowJSON mirrors _now in import_rooms.py via roomimport.go's imp_now.

// imp_saveJob mirrors _save_job: read-modify-write one job record.
func imp_saveJob(jobID string, fields Obj) {
	impJobMu.Lock()
	defer impJobMu.Unlock()
	record := ReadRecord(impJobsCategory, jobID)
	if len(record) == 0 {
		record = Obj{"JobId": jobID, "CreatedAt": imp_now()}
	}
	for k, v := range fields {
		record[k] = v
	}
	record["UpdatedAt"] = imp_now()
	WriteRecord(impJobsCategory, jobID, record)
}

func imp_saveJobSafe(jobID string, fields Obj) {
	defer func() { _ = recover() }()
	imp_saveJob(jobID, fields)
}

// imp_runRecflareImport mirrors _run_recflare_import: the whole body is
// wrapped so a failure lands in the job record instead of crashing.
func imp_runRecflareImport(jobID string, roomID int, ownerID int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			imp_saveJobSafe(jobID, Obj{
				"Status":  "error",
				"Message": fmt.Sprintf("%v", recovered),
			})
		}
	}()
	imp_saveJob(jobID, Obj{
		"Status":  "running",
		"Message": "Reading the room from Recflare…",
	})
	source := FetchRecflareRoom(roomID)
	if source == nil {
		imp_saveJob(jobID, Obj{
			"Status":  "error",
			"Message": fmt.Sprintf("Recflare did not return room %d.", roomID),
		})
		return
	}

	progress := func(done int, total int) {
		if done%5 == 0 || done == total {
			imp_saveJob(jobID, Obj{
				"Message": "Downloading room assets…",
				"Done":    done,
				"Total":   total,
			})
		}
	}

	blobs := FetchRecflareAssets(source, progress)
	imp_saveJob(jobID, Obj{"Message": "Writing the room…"})
	record, err := ImportRoom(source, imp_objSlice(source["SubRooms"]), blobs, ownerID)
	if err != nil {
		imp_saveJob(jobID, Obj{
			"Status":  "error",
			"Message": err.Error(),
		})
		return
	}
	imp_saveJob(jobID, Obj{
		"Status":   "done",
		"Message":  "Imported.",
		"RoomId":   record["RoomId"],
		"RoomName": record["Name"],
	})
}

const impStyle = `
:root{color-scheme:dark}
body{margin:0;background:#09131a;color:#e8f4f9;font-family:"Changa One","Arial Rounded MT Bold","Helvetica Neue",Arial,sans-serif;line-height:1.4}
main{max-width:780px;margin:0 auto;padding:28px 20px 60px}
h1{margin:0 0 6px;font-size:clamp(36px,8vw,56px);line-height:1;font-weight:400;color:#00caff}
.sub{margin:0 0 24px;color:#b9ccd5;font-size:18px}
.card{margin:18px 0;padding:20px;border:3px solid rgba(0,202,255,.35);border-radius:14px;background:rgba(255,255,255,.05)}
h2{margin:0 0 12px;font-size:24px;font-weight:400;color:#00caff}
h3{margin:18px 0 8px;font-size:19px;font-weight:400}
label{display:block;margin:10px 0 4px;color:#b9ccd5}
input[type=file],input[type=number],input[type=text]{display:block;width:100%;max-width:420px;margin:6px 0 14px;padding:10px;border:2px solid rgba(0,202,255,.35);border-radius:10px;background:#09131a;color:#e8f4f9;font:inherit}
button{padding:11px 20px;border:0;border-radius:12px;background:#ffb300;color:#06222f;font:inherit;font-size:18px;cursor:pointer;box-shadow:0 4px 0 #a87600}
button:active{transform:translateY(3px);box-shadow:0 1px 0 #a87600}
.note{margin:6px 0 0;color:#8fa6b2;font-size:14px}
.good{color:#3dff8a}.bad{color:#ff8080}
a{color:#00caff}
.result{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:9px 0;border-top:1px solid rgba(255,255,255,.08)}
.result:first-of-type{border-top:0}
.result div{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.result button{padding:7px 14px;font-size:15px;box-shadow:0 3px 0 #a87600}
`

// imp_escapeHTML mirrors python html.escape(s) with quote=True.
var impHTMLEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&#x27;",
)

func imp_escapeHTML(s string) string {
	return impHTMLEscaper.Replace(s)
}

// imp_page mirrors _page byte-for-byte.
func imp_page(result string, query string, ownerID int, search string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n")
	b.WriteString(`<html lang="en"><head><meta charset="utf-8">` + "\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<title>Import a room | rec.run</title>\n")
	b.WriteString("<link rel=\"stylesheet\" href=\"https://fonts.googleapis.com/css2?family=Changa+One:ital@0;1&display=swap\">\n")
	b.WriteString("<style>")
	b.WriteString(impStyle)
	b.WriteString("</style></head>\n")
	b.WriteString("<body><main>\n")
	b.WriteString("<h1>Import a room</h1>\n")
	b.WriteString("<p class=\"sub\">Bring a room in from a file bundle or straight from Recflare.</p>\n")
	b.WriteString(result)
	b.WriteString("\n")
	b.WriteString(`<section class="card">
  <h2>From room files</h2>
  <form method="post" action="/import/files" enctype="multipart/form-data">
    <label for="files">Room JSON, subroom JSON, images and scene blobs - or one .zip of them</label>
    <input id="files" type="file" name="files" multiple required>
    <label for="owner1">Owner account id</label>
    <input id="owner1" type="number" name="ownerId" value="1" min="1">
    <button type="submit">Import files</button>
    <p class="note">The first room record is imported; subrooms that reference it come along.</p>
  </form>
</section>
<section class="card">
  <h2>From Recflare</h2>
  <form method="get" action="/import">
    <label for="query">Search Recflare rooms</label>
    <input id="query" type="text" name="query" value="`)
	b.WriteString(imp_escapeHTML(query))
	b.WriteString("\" placeholder=\"Room name…\">\n")
	b.WriteString("    <label for=\"owner3\">Owner account id</label>\n")
	b.WriteString("    <input id=\"owner3\" type=\"number\" name=\"ownerId\" value=\"")
	b.WriteString(strconv.Itoa(ownerID))
	b.WriteString("\" min=\"1\">\n")
	b.WriteString("    <button type=\"submit\">Search</button>\n")
	b.WriteString("  </form>\n")
	b.WriteString("  ")
	b.WriteString(search)
	b.WriteString(`
  <h3>Or import by id</h3>
  <form method="post" action="/import/recflare">
    <label for="roomId">Recflare room id</label>
    <input id="roomId" type="number" name="roomId" min="1" required>
    <label for="owner2">Owner account id</label>
    <input id="owner2" type="number" name="ownerId" value="`)
	b.WriteString(strconv.Itoa(ownerID))
	b.WriteString(`" min="1">
    <button type="submit">Import from Recflare</button>
    <p class="note">Read from rooms.recflare.net; the image, scene and every Studio bundle come from its CDN. Large rooms download in the background.</p>
  </form>
</section>
</main></body></html>`)
	return b.String()
}

func imp_searchResults(query string, ownerID int) string {
	rows, ok := SearchRecflareRooms(query, 0, 20)
	if !ok {
		return `<p class="bad">Recflare did not answer the search.</p>`
	}
	if len(rows) == 0 {
		return `<p class="note">No rooms matched.</p>`
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<h3>%d result(s) for “%s”</h3>", len(rows), imp_escapeHTML(query)))
	limit := len(rows)
	if limit > 20 {
		limit = 20
	}
	for _, row := range rows[:limit] {
		roomID := row["RoomId"]
		if roomID == nil {
			continue
		}
		nameValue := row["Name"]
		if !Truthy(nameValue) {
			nameValue = "Untitled Room"
		}
		name := imp_escapeHTML(PyStr(nameValue))
		creatorValue := row["CreatorAccountId"]
		if !Truthy(creatorValue) {
			creatorValue = "?"
		}
		creator := imp_escapeHTML(PyStr(creatorValue))
		b.WriteString(`<div class="result">`)
		b.WriteString(fmt.Sprintf("<div><b>%s</b> <span class=\"note\">#%s · creator %s</span></div>",
			name, PyStr(roomID), creator))
		b.WriteString(`<form method="post" action="/import/recflare">`)
		b.WriteString(fmt.Sprintf("<input type=\"hidden\" name=\"roomId\" value=\"%s\">",
			imp_escapeHTML(PyStr(roomID))))
		b.WriteString(fmt.Sprintf("<input type=\"hidden\" name=\"ownerId\" value=\"%d\">", ownerID))
		b.WriteString(`<button type="submit">Import</button></form></div>`)
	}
	return b.String()
}

func imp_success(record Obj) string {
	site, present := os.LookupEnv("PUBLIC_SITE_URL")
	if !present {
		site = "https://rec.run"
	}
	site = strings.TrimRight(site, "/")
	roomID := record["RoomId"]
	url := fmt.Sprintf("%s/room?id=%s", site, PyStr(roomID))
	nameValue := record["Name"]
	if !Truthy(nameValue) {
		nameValue = "room"
	}
	return fmt.Sprintf(
		"<p class=\"good\">Imported <b>%s</b> as room %s.</p><p><a href=\"%s\">%s</a></p>",
		imp_escapeHTML(PyStr(nameValue)),
		PyStr(roomID),
		imp_escapeHTML(url),
		imp_escapeHTML(url),
	)
}

// imp_isPyInt mirrors isinstance(v, int): bool counts (True is an int),
// floats/float-strings do not.
func imp_isPyInt(v any) bool {
	switch t := v.(type) {
	case bool, int, int64, uint64:
		return true
	case json.Number:
		return !strings.ContainsAny(t.String(), ".eE")
	default:
		return false
	}
}

func imp_formatPyInt(v any) string {
	switch t := v.(type) {
	case bool:
		if t {
			return "True"
		}
		return "False"
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return strconv.FormatInt(n, 10)
		}
		return t.String()
	default:
		return PyStr(v)
	}
}

func imp_jobBox(jobID string) string {
	record := ReadRecord(impJobsCategory, jobID)
	if record == nil {
		return `<p class="bad">No such import job.</p>`
	}
	status := ""
	if statusRaw := record["Status"]; Truthy(statusRaw) {
		status = PyStr(statusRaw)
	}
	message := ""
	if messageRaw := record["Message"]; Truthy(messageRaw) {
		message = imp_escapeHTML(PyStr(messageRaw))
	}
	if status == "queued" || status == "running" {
		doneRaw := record["Done"]
		totalRaw := record["Total"]
		extra := ""
		if imp_isPyInt(doneRaw) && imp_isPyInt(totalRaw) {
			extra = fmt.Sprintf(" (%s/%s)", imp_formatPyInt(doneRaw), imp_formatPyInt(totalRaw))
		}
		return `<meta http-equiv="refresh" content="5">` +
			fmt.Sprintf("<p>Importing room %s: %s%s</p>", PyStr(record["RoomId"]), message, extra) +
			`<p class="note">This page refreshes itself until the import finishes.</p>`
	}
	if status == "done" {
		return imp_success(Obj{"RoomId": record["RoomId"], "Name": record["RoomName"]})
	}
	return fmt.Sprintf(`<p class="bad">Import failed: %s</p>`, message)
}

// imp_formField reads one form field from a multipart body (plain field
// parts via AllUploads, since the request body was already consumed) or
// a urlencoded body via PostForm. The second result is presence.
func imp_formField(c *Ctx, name string) (string, bool) {
	if strings.Contains(c.R.Header.Get("Content-Type"), "multipart/form-data") {
		for _, u := range c.AllUploads() {
			if u.Name == name && u.Filename == "" {
				return string(u.Data), true
			}
		}
		return "", false
	}
	if vs, present := c.PostForm()[name]; present && len(vs) > 0 {
		return vs[0], true
	}
	return "", false
}

// imp_formIntField parses an int form field. Absent yields def; present
// but unparsable emits the FastAPI 422 and reports ok=false.
func imp_formIntField(c *Ctx, name string, def int, required bool) (int, bool) {
	raw, present := imp_formField(c, name)
	if !present {
		if required {
			c.ValidationError([]string{"body", name}, "Field required", "missing", "")
			return 0, false
		}
		return def, true
	}
	parsed, ok := parsePythonInt(raw)
	if !ok {
		c.ValidationError(
			[]string{"body", name},
			"Input should be a valid integer, unable to parse string as an integer",
			"int_parsing", raw,
		)
		return 0, false
	}
	return parsed, true
}

func imp_htmlResponse(c *Ctx, status int, body string) {
	c.Data(status, []byte(body), "text/html; charset=utf-8")
}

// ---------------------------------------------------------------------------
// Routes (root-mounted)
// ---------------------------------------------------------------------------

func registerImportRooms(r *Router) {
	r.Get("/import", impGetImport)
	r.Post("/import/files", impPostImportFiles)
	r.Post("/import/recflare", impPostImportRecflare)
}

func impGetImport(c *Ctx) {
	wanted := strings.TrimSpace(c.Query("query"))
	owner := 1
	if parsed, ok := parsePythonInt(c.Query("ownerId")); ok {
		owner = parsed
	}
	if owner <= 0 {
		owner = 1
	}
	result := ""
	if job := c.Query("job"); job != "" {
		result = imp_jobBox(job)
	}
	search := ""
	if wanted != "" {
		search = imp_searchResults(wanted, owner)
	}
	imp_htmlResponse(c, 200, imp_page(result, wanted, owner, search))
}

func impPostImportFiles(c *Ctx) {
	fileUploads := []Upload{}
	for _, u := range c.AllUploads() {
		if u.Name == "files" {
			fileUploads = append(fileUploads, u)
		}
	}
	if len(fileUploads) == 0 {
		c.ValidationError([]string{"body", "files"}, "Field required", "missing", "")
		return
	}
	ownerID, ok := imp_formIntField(c, "ownerId", 1, false)
	if !ok {
		return
	}
	parts := make([]ImportFilePart, 0, len(fileUploads))
	for _, upload := range fileUploads {
		name := upload.Filename
		if name == "" {
			name = "file"
		}
		parts = append(parts, ImportFilePart{
			Name:        name,
			Data:        upload.Data,
			ContentType: upload.ContentType,
		})
	}
	room, subrooms, blobs := CollectUploads(parts)
	if room == nil {
		imp_htmlResponse(c, 400, imp_page(
			`<p class="bad">No room JSON was found in those files.</p>`, "", 1, ""))
		return
	}
	record, err := ImportRoom(room, subrooms, blobs, ownerID)
	if err != nil {
		imp_htmlResponse(c, 400, imp_page(
			fmt.Sprintf(`<p class="bad">%s</p>`, imp_escapeHTML(err.Error())), "", 1, ""))
		return
	}
	imp_htmlResponse(c, 200, imp_page(imp_success(record), "", ownerID, ""))
}

func impPostImportRecflare(c *Ctx) {
	roomID, ok := imp_formIntField(c, "roomId", 0, true)
	if !ok {
		return
	}
	ownerID, ok := imp_formIntField(c, "ownerId", 1, false)
	if !ok {
		return
	}
	jobID := UUID4()
	imp_saveJob(jobID, Obj{
		"Status":  "queued",
		"Message": "Queued…",
		"RoomId":  roomID,
		"OwnerId": ownerID,
	})
	go imp_runRecflareImport(jobID, roomID, ownerID)
	c.Redirect(fmt.Sprintf("/import?job=%s", jobID), 303)
}
