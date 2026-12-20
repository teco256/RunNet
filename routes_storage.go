package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const storBlobCategory = "cdn"
const storUploadCategory = "storage_upload"
const storUnityCategory = "cdn_unity_asset"
const storVideoCategory = "storage_video"
const storDefaultLimit = 25 * 1024 * 1024

type storFileType struct {
	Folder    string
	Extension string
}

// storFileTypes mirrors storage.py FILE_TYPES (FileType -> folder, extension).
var storFileTypes = map[string]storFileType{
	"1":  {Folder: "room", Extension: ".room"},
	"2":  {Folder: "data", Extension: ".htr"},
	"3":  {Folder: "image", Extension: ""},
	"4":  {Folder: "video", Extension: ""},
	"5":  {Folder: "invention", Extension: ".inv"},
	"6":  {Folder: "room", Extension: ".meta"},
	"8":  {Folder: "room", Extension: ""},
	"9":  {Folder: "roomunityasset", Extension: ""},
	"10": {Folder: "unityasset", Extension: ""},
	"13": {Folder: "avatar", Extension: ""},
	"14": {Folder: "avatarunityasset", Extension: ""},
}

var storTypeNames = map[string]string{
	"roomsave":     "1",
	"holotar":      "2",
	"image":        "3",
	"video":        "4",
	"invention":    "5",
	"roommetadata": "6",
}

var storVideoTypes = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",
}

var storSafeSegmentRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func storJSON(c *Ctx, status int, payload any) {
	c.JSON(status, payload)
}

func storError(c *Ctx, message string, status int) {
	storJSON(c, status, Obj{"error": message})
}

func storNow() string {
	return IsoNoMicro(NowUTC())
}

func storDateFolder() string {
	return Strftime(NowUTC(), "%Y-%m-%d")
}

func storSafeSegment(value string) string {
	cleaned := storSafeSegmentRE.ReplaceAllString(value, "_")
	cleaned = strings.Trim(cleaned, "._")
	if cleaned == "" {
		return "upload"
	}
	return cleaned
}

func storStaff(claims Obj) bool {
	return HasRole(claims, "developer") || HasRole(claims, "moderator")
}

func storUploadLimit() int {
	raw, present := os.LookupEnv("UPLOAD_MAX_BYTES")
	if !present {
		raw = strconv.Itoa(storDefaultLimit)
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return storDefaultLimit
	}
	if n < 1 {
		return 1
	}
	return n
}

func storSniffImage(payload []byte) string {
	if len(payload) >= 8 && string(payload[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(payload) >= 3 && payload[0] == 0xff && payload[1] == 0xd8 && payload[2] == 0xff {
		return "image/jpeg"
	}
	if len(payload) >= 6 && (string(payload[:6]) == "GIF87a" || string(payload[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(payload) >= 12 && string(payload[:4]) == "RIFF" && string(payload[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(payload) >= 2 && string(payload[:2]) == "BM" {
		return "image/bmp"
	}
	return ""
}

type storPart struct {
	Field       string
	Filename    string
	Data        []byte
	ContentType string
}

func storWriteBlobSafe(key string, payload []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	WriteBlob(storBlobCategory, key, payload)
	return true
}

// storParts mirrors storage.py _parts: form fields and binary parts from
// multipart, urlencoded, raw octet-stream, or query-string bodies. In the Go
// multipart helper, plain field parts have an empty Filename and file parts
// carry one, which is how the two kinds are told apart here (a multipart
// file part sent with an empty filename is therefore read as a field).
func storParts(c *Ctx) (map[string]string, []storPart) {
	fields := map[string]string{}
	var files []storPart
	contentType := Casefold(c.R.Header.Get("Content-Type"))

	if strings.Contains(contentType, "form") {
		if strings.Contains(contentType, "multipart/form-data") {
			for _, u := range c.AllUploads() {
				if u.Filename != "" {
					files = append(files, storPart{Field: u.Name, Filename: u.Filename, Data: u.Data, ContentType: u.ContentType})
				} else {
					fields[u.Name] = string(u.Data)
				}
			}
			return fields, files
		}
		for k, vs := range c.PostForm() {
			if len(vs) > 0 {
				fields[k] = vs[len(vs)-1]
			} else {
				fields[k] = ""
			}
		}
		return fields, files
	}

	raw := c.Body()
	if strings.Contains(contentType, "application/octet-stream") && len(raw) > 0 {
		name := c.Query("name")
		if name == "" {
			name = c.Query("filename")
		}
		if name == "" {
			name = "upload.bin"
		}
		files = append(files, storPart{Field: "File", Filename: name, Data: raw, ContentType: contentType})
		return fields, files
	}

	vals, _ := url.ParseQuery(string(raw))
	for k, vs := range vals {
		if len(vs) > 0 {
			fields[k] = vs[len(vs)-1]
		} else {
			fields[k] = ""
		}
	}
	return fields, files
}

func storNameOnly(fields map[string]string) string {
	for _, key := range []string{"imageName", "filename", "name"} {
		value := strings.TrimSpace(fields[key])
		if value != "" {
			return value
		}
	}
	return ""
}

func storUUIDHex() string {
	return strings.ReplaceAll(UUID4(), "-", "")
}

// storSplitext mirrors posixpath.splitext: leading dots of the final path
// component are not considered extension separators.
func storSplitext(filename string) (string, string) {
	basenameStart := 0
	if idx := strings.LastIndex(filename, "/"); idx >= 0 {
		basenameStart = idx + 1
	}
	i := basenameStart
	for i < len(filename) && filename[i] == '.' {
		i++
	}
	rest := filename[i:]
	dot := strings.LastIndex(rest, ".")
	if dot < 0 {
		return filename, ""
	}
	dotPos := i + dot
	return filename[:dotPos], filename[dotPos:]
}

// ---------- handlers (python definition order) ----------

func storGetIndex(c *Ctx) {
	c.Text(200, "hello, world!")
}

func storPostUploadUnityAssets(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	_, files := storParts(c)
	results := []any{}
	for _, part := range files {
		safe := storSafeSegment(part.Filename)
		key := "unityasset/" + safe
		if !storWriteBlobSafe(key, part.Data) {
			continue
		}
		digest := Sha256Hex(part.Data)
		WriteRecord(storUnityCategory, safe, Obj{
			"filename":  part.Filename,
			"key":       key,
			"sha256":    digest,
			"accountId": accountID,
			"createdAt": storNow(),
		})
		results = append(results, Obj{"filename": part.Filename, "sha256": digest})
	}
	storJSON(c, 200, results)
}

func storPostUploadVideo(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	if !HasRole(claims, "developer") {
		storError(c, "developer role required", 403)
		return
	}

	var body Obj
	if v, err := c.JSONBody(); err == nil {
		body = AsObj(v)
	}
	filename := ""
	if body != nil {
		v := body["filename"]
		s := ""
		if Truthy(v) {
			s = AsStr(v)
		}
		filename = strings.TrimSpace(s)
	}
	name, extensionRaw := storSplitext(filename)
	extension := Casefold(extensionRaw)
	contentType, supported := storVideoTypes[extension]
	if name == "" || !supported {
		storError(c, "unsupported video filename", 400)
		return
	}

	objectID := storUUIDHex()
	key := fmt.Sprintf("video/%s-%s%s", storSafeSegment(name), objectID, extension)
	expiresIn := 900
	base, present := os.LookupEnv("CDN_BASE_URL")
	if !present {
		base = "https://cdn.recflare.net"
	}
	base = strings.TrimRight(base, "/")
	secret, present := os.LookupEnv("JWT_SECRET")
	if !present {
		secret = "recflare-storage"
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(key))
	signature := hex.EncodeToString(mac.Sum(nil))
	uploadURL := fmt.Sprintf("%s/%s?X-Amz-Expires=%d&X-Amz-Signature=%s", base, key, expiresIn, signature)

	WriteRecord(storVideoCategory, objectID, Obj{
		"key":         key,
		"filename":    filename,
		"contentType": contentType,
		"accountId":   accountID,
		"expiresIn":   expiresIn,
		"createdAt":   storNow(),
	})
	storJSON(c, 200, Obj{
		"uploadUrl":   uploadURL,
		"key":         key,
		"contentType": contentType,
		"expiresIn":   expiresIn,
	})
}

func storPostUpload(c *Ctx) {
	accountID, claims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}

	fields, files := storParts(c)
	if len(files) == 0 {
		name := storNameOnly(fields)
		if name != "" {
			storJSON(c, 200, Obj{"filename": name})
		} else {
			storError(c, "no file or name provided", 400)
		}
		return
	}

	rawType := strings.TrimSpace(fields["FileType"])
	typeID := ""
	if _, in := storFileTypes[rawType]; in {
		typeID = rawType
	} else if mapped, found := storTypeNames[Casefold(rawType)]; found {
		typeID = mapped
	}
	mapping, hasMapping := storFileTypes[typeID]
	if !hasMapping {
		storError(c, "unknown FileType", 400)
		return
	}
	folder := mapping.Folder
	extension := mapping.Extension

	part := files[0]
	if !storStaff(claims) && len(part.Data) > storUploadLimit() {
		storError(c, "file too large", 413)
		return
	}

	contentType := part.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if folder == "image" {
		detected := storSniffImage(part.Data)
		if detected == "" {
			storError(c, "not an image", 400)
			return
		}
		contentType = detected
	}

	date := storDateFolder()
	unique := storUUIDHex()
	filename := fmt.Sprintf("%s/%s%s", date, unique, extension)
	key := folder + "/" + filename
	if !storWriteBlobSafe(key, part.Data) {
		storError(c, "invalid upload key", 400)
		return
	}

	WriteRecord(storUploadCategory, fmt.Sprintf("%s_%s_%s%s", folder, date, unique, extension), Obj{
		"filename":    filename,
		"key":         key,
		"fileType":    AsInt(typeID, 0),
		"contentType": contentType,
		"size":        len(part.Data),
		"accountId":   accountID,
		"createdAt":   storNow(),
	})
	storJSON(c, 200, Obj{"filename": filename})
}

func registerStorageRoutes(r *Router) {
	r.Get("/", storGetIndex)
	r.Post("/upload/unityassets", storPostUploadUnityAssets)
	r.Post("/upload/video", storPostUploadVideo)
	r.Post("/upload", storPostUpload)
}
