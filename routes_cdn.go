package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cdnCacheControl = "public, max-age=2592000"
const cdnBlobCategory = "cdn"
const cdnUnityCategory = "cdn_unity_asset"
const cdnMaxAssetBytes = 64 * 1024 * 1024

var cdnAvatarUnityAssetRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}/[0-9a-f-]{36}$`)

// cdnFallbackTips mirrors cdn.py _FALLBACK_TIPS.
func cdnFallbackTips() []any {
	return []any{
		Obj{
			"Name":               "00000000000000000000000000000000",
			"Title":              "Welcome to Rec Room",
			"Message":            "Explore rooms, meet friends and make something new.",
			"RoomNames":          []any{},
			"Context":            0,
			"InputType":          0,
			"Visibility":         0,
			"AllowCycling":       true,
			"RestrictToNewUsers": false,
			"ImageName":          "",
			"PlatformMask":       0,
			"CreatedAt":          "2026-01-01T00:00:00Z",
		},
	}
}

func cdnEtag(payload []byte) string {
	return "\"" + Md5Hex(payload) + "\""
}

// cdnStripWeakPrefix mirrors python s[7:] for s.startswith("W/") (the python
// code slices 7 chars, not 2 — bug-compatible on purpose).
func cdnStripWeakPrefix(s string) string {
	if strings.HasPrefix(s, "W/") {
		if len(s) >= 7 {
			return s[7:]
		}
		return ""
	}
	return s
}

func cdnEtagMatches(header string, etag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	normalized := cdnStripWeakPrefix(etag)
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		candidate = cdnStripWeakPrefix(candidate)
		if candidate == normalized {
			return true
		}
	}
	return false
}

func cdnParsePythonInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func cdnParseRange(specification string, total int) (int, int, bool) {
	idx := strings.Index(specification, "-")
	if idx < 0 {
		return 0, 0, false
	}
	startText := strings.TrimSpace(specification[:idx])
	endText := strings.TrimSpace(specification[idx+1:])
	var start, end int
	if startText == "" {
		suffix, ok := cdnParsePythonInt(endText)
		if !ok {
			return 0, 0, false
		}
		if suffix <= 0 || total == 0 {
			return 0, 0, false
		}
		start = total - suffix
		if start < 0 {
			start = 0
		}
		end = total - 1
	} else {
		s, ok := cdnParsePythonInt(startText)
		if !ok {
			return 0, 0, false
		}
		start = s
		if endText != "" {
			e, ok := cdnParsePythonInt(endText)
			if !ok {
				return 0, 0, false
			}
			end = e
		} else {
			end = total - 1
		}
	}
	if start < 0 || end < 0 || start > end || start >= total || total == 0 {
		return 0, 0, false
	}
	if end > total-1 {
		end = total - 1
	}
	return start, end, true
}

func cdnAssetHeaders(payload []byte) map[string]string {
	return map[string]string{
		"ETag":                    cdnEtag(payload),
		"Accept-Ranges":           "bytes",
		"Cache-Control":           cdnCacheControl,
		"Content-Length":          strconv.Itoa(len(payload)),
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Vary":                    "accept-encoding",
	}
}

func cdnApplyHeaders(c *Ctx, headers map[string]string) {
	for k, v := range headers {
		c.Header(k, v)
	}
}

func cdnLastSegment(s string) string {
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

// cdnQuoteSafeEmpty mirrors urllib.parse.quote(name, safe="").
func cdnQuoteSafeEmpty(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.' || ch == '-' || ch == '~' {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func cdnR2BaseURL() string {
	base, present := os.LookupEnv("R2_BASE_URL")
	if !present {
		base = "https://r2-cdn.recflare.net"
	}
	return strings.TrimRight(base, "/")
}

// cdnR2AssetURL keeps the full key path so /cdn/avatar/<x> maps to
// <base>/avatar/<x> and /cdn/avatar/quest/<x> maps to <base>/avatar/quest/<x>.
func cdnR2AssetURL(key string) string {
	parts := strings.Split(key, "/")
	for i, part := range parts {
		parts[i] = cdnQuoteSafeEmpty(part)
	}
	return cdnR2BaseURL() + "/" + strings.Join(parts, "/")
}

func cdnWriteBlobSafe(category string, key string, payload []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	WriteBlob(category, key, payload)
	return true
}

func cdnFetchR2Asset(key string) ([]byte, bool) {
	url := cdnR2AssetURL(key)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Accept", "application/octet-stream,*/*;q=0.8")
	req.Header.Set("User-Agent", UAString)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, false
	}
	if resp.ContentLength > cdnMaxAssetBytes {
		return nil, false
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, cdnMaxAssetBytes+1))
	if err != nil {
		return nil, false
	}
	if len(payload) == 0 || len(payload) > cdnMaxAssetBytes {
		return nil, false
	}
	if !cdnWriteBlobSafe(cdnBlobCategory, key, payload) {
		fmt.Fprintf(os.Stderr, "Could not cache CDN asset %s\n", key)
	}
	return payload, true
}

var cdnQuestHashCache sync.Map

// cdnQuestAssetHash returns base64(SHA-256) of the Quest bundle bytes the CDN
// serves for key ("avatar/quest/<name>.assetbundle"). Empty when the blob is
// not cached and cannot be fetched.
func cdnQuestAssetHash(key string, fetch bool) string {
	if v, ok := cdnQuestHashCache.Load(key); ok {
		return v.(string)
	}
	payload, _, ok := ReadBlob(cdnBlobCategory, key)
	if !ok || len(payload) == 0 {
		if !fetch {
			return ""
		}
		fetched, fok := cdnFetchR2Asset(key)
		if !fok {
			return ""
		}
		payload = fetched
	}
	sum := sha256.Sum256(payload)
	hash := base64.StdEncoding.EncodeToString(sum[:])
	cdnQuestHashCache.Store(key, hash)
	return hash
}

// cdnFillQuestHashes replaces the blank Quest asset hashes on a custom avatar
// item with the base64(SHA-256) of the bundle this server actually serves.
func cdnFillQuestHashes(item Obj) {
	for _, sv := range AsArr(item["CurrentSaves"]) {
		save := AsObj(sv)
		if save == nil {
			continue
		}
		for _, pair := range [][2]string{{"UnityAsset", "UnityAssetHash"}, {"UnityAsset2", "UnityAsset2Hash"}} {
			asset, _ := save[pair[0]].(string)
			if !strings.HasPrefix(asset, "quest/") {
				continue
			}
			if h := cdnQuestAssetHash("avatar/"+asset, true); h != "" {
				save[pair[1]] = h
			}
		}
	}
}

func cdnServeAsset(c *Ctx, key string, storedType bool) {
	if strings.Contains(key, "..") || strings.Contains(key, "\\") {
		c.Empty(400)
		return
	}
	payload, declared, ok := ReadBlob(cdnBlobCategory, key)
	if !ok {
		if fetched, fok := cdnFetchR2Asset(key); fok {
			payload = fetched
			declared = "application/octet-stream"
			ok = true
		}
	}
	if !ok {
		c.Empty(404)
		return
	}
	mediaType := "application/octet-stream"
	if storedType && declared != "" {
		mediaType = declared
	}
	headers := cdnAssetHeaders(payload)

	ifNoneMatch := c.R.Header.Get("If-None-Match")
	if ifNoneMatch != "" && cdnEtagMatches(ifNoneMatch, headers["ETag"]) {
		delete(headers, "Content-Length")
		cdnApplyHeaders(c, headers)
		c.Empty(304)
		return
	}

	rangeHeader := strings.TrimSpace(c.R.Header.Get("Range"))
	if strings.HasPrefix(strings.ToLower(rangeHeader), "bytes=") {
		specification := strings.TrimSpace(rangeHeader[6:])
		if strings.Contains(specification, ",") {
			if len(payload) > 0 {
				headers["Content-Range"] = fmt.Sprintf("bytes 0-%d/%d", len(payload)-1, len(payload))
			} else {
				headers["Content-Range"] = fmt.Sprintf("bytes */%d", len(payload))
			}
			cdnApplyHeaders(c, headers)
			c.Data(200, payload, mediaType)
			return
		}
		start, end, valid := cdnParseRange(specification, len(payload))
		if !valid {
			headers["Content-Range"] = fmt.Sprintf("bytes */%d", len(payload))
			cdnApplyHeaders(c, headers)
			c.Empty(416)
			return
		}
		headers["Content-Range"] = fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload))
		headers["Content-Length"] = strconv.Itoa(end - start + 1)
		cdnApplyHeaders(c, headers)
		c.Data(206, payload[start:end+1], mediaType)
		return
	}

	cdnApplyHeaders(c, headers)
	c.Data(200, payload, mediaType)
}

func cdnUnityKey(filename string) (string, bool) {
	if strings.Contains(filename, "..") || strings.Contains(filename, "\\") {
		return "", false
	}
	for _, record := range IterRecords(cdnUnityCategory) {
		v := record["filename"]
		name := ""
		if Truthy(v) {
			name = AsStr(v)
		}
		if name == filename {
			if ks, ok := record["key"].(string); ok && ks != "" {
				return ks, true
			}
		}
	}
	candidate := "unityasset/" + filename
	if _, _, ok := ReadBlob(cdnBlobCategory, candidate); ok {
		return candidate, true
	}
	return "", false
}

// ---------- handlers (python definition order) ----------

func cdnGetIndex(c *Ctx) {
	c.OK(Obj{"service": "cdn", "status": "ok"})
}

func cdnGetLoadingScreenTipData(c *Ctx) {
	if raw, ok := ReadStatic("loading-screen-tip-data.json"); ok {
		trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		if v, err := DecodeJSONBytes(trimmed); err == nil {
			if arr, isList := v.([]any); isList {
				c.OK(arr)
				return
			}
		}
	}
	c.OK(cdnFallbackTips())
}

func cdnGetConfigByName(c *Ctx) {
	name := c.Param("name")
	if strings.Contains(name, "..") || strings.Contains(name, "\\") {
		c.Empty(404)
		return
	}
	last := cdnLastSegment(name)
	var candidates []string
	if strings.Contains(last, ".") {
		candidates = []string{name}
	} else {
		candidates = []string{name, name + ".json"}
	}
	var payload []byte
	found := false
	for _, candidate := range candidates {
		if data, ok := ReadStatic("config/" + candidate); ok {
			payload = data
			found = true
			break
		}
	}
	if !found {
		c.Empty(404)
		return
	}
	headers := cdnAssetHeaders(payload)
	ifNoneMatch := c.R.Header.Get("If-None-Match")
	if ifNoneMatch != "" && cdnEtagMatches(ifNoneMatch, headers["ETag"]) {
		delete(headers, "Content-Length")
		cdnApplyHeaders(c, headers)
		c.Empty(304)
		return
	}
	mediaType := "application/octet-stream"
	if strings.HasSuffix(last, ".json") {
		mediaType = "application/json"
	}
	cdnApplyHeaders(c, headers)
	c.Data(200, payload, mediaType)
}

func cdnGetSigs(c *Ctx) {
	cdnServeAsset(c, "sigs/"+c.Param("sigName"), false)
}

func cdnGetRoom(c *Ctx) {
	cdnServeAsset(c, "room/"+c.Param("dataBlob"), false)
}

func cdnGetInvention(c *Ctx) {
	cdnServeAsset(c, "invention/"+c.Param("dataBlob"), false)
}

func cdnGetData(c *Ctx) {
	cdnServeAsset(c, "data/"+c.Param("id"), false)
}

func cdnGetAvatar(c *Ctx) {
	cdnServeAsset(c, "avatar/"+c.Param("asset"), false)
}

func cdnGetAvatarUnityAsset(c *Ctx) {
	filename := c.Param("filename")
	if strings.Contains(filename, "..") || strings.Contains(filename, "\\") {
		c.Empty(404)
		return
	}
	if !cdnAvatarUnityAssetRE.MatchString(filename) {
		c.Empty(404)
		return
	}
	cdnServeAsset(c, "avatarunityasset/"+filename, false)
}

func cdnGetVideo(c *Ctx) {
	cdnServeAsset(c, "video/"+c.Param("name"), true)
}

func cdnGetRoomUnityAsset(c *Ctx) {
	cdnServeAsset(c, "roomunityasset/"+c.Param("filename"), false)
}

func cdnHeadUnityAsset(c *Ctx) {
	filename := c.Param("filename")
	if strings.Contains(filename, "..") || strings.Contains(filename, "\\") {
		c.Empty(400)
		return
	}
	if _, ok := cdnUnityKey(filename); ok {
		c.Empty(200)
	} else {
		c.Empty(404)
	}
}

func cdnGetUnityAsset(c *Ctx) {
	filename := c.Param("filename")
	if strings.Contains(filename, "..") || strings.Contains(filename, "\\") {
		c.Empty(400)
		return
	}
	key, ok := cdnUnityKey(filename)
	if !ok {
		c.Empty(404)
		return
	}
	cdnServeAsset(c, key, false)
}

func registerCDN(r *Router) {
	r.Get("/", cdnGetIndex)
	r.Get("/config/LoadingScreenTipData", cdnGetLoadingScreenTipData)
	r.Head("/config/LoadingScreenTipData", cdnGetLoadingScreenTipData)
	r.Get("/config/{name}", cdnGetConfigByName)
	r.Head("/config/{name}", cdnGetConfigByName)
	r.Get("/sigs/{sigName}", cdnGetSigs)
	r.Head("/sigs/{sigName}", cdnGetSigs)
	r.Get("/room/{dataBlob:path}", cdnGetRoom)
	r.Head("/room/{dataBlob:path}", cdnGetRoom)
	r.Get("/invention/{dataBlob:path}", cdnGetInvention)
	r.Head("/invention/{dataBlob:path}", cdnGetInvention)
	r.Get("/data/{id:path}", cdnGetData)
	r.Head("/data/{id:path}", cdnGetData)
	r.Get("/avatar/{asset:path}", cdnGetAvatar)
	r.Head("/avatar/{asset:path}", cdnGetAvatar)
	r.Get("/avatarunityasset/{filename:path}", cdnGetAvatarUnityAsset)
	r.Head("/avatarunityasset/{filename:path}", cdnGetAvatarUnityAsset)
	r.Get("/video/{name:path}", cdnGetVideo)
	r.Head("/video/{name:path}", cdnGetVideo)
	r.Get("/roomunityasset/{filename:path}", cdnGetRoomUnityAsset)
	r.Head("/roomunityasset/{filename:path}", cdnGetRoomUnityAsset)
	r.Head("/unityasset/{filename:path}", cdnHeadUnityAsset)
	r.Get("/unityasset/{filename:path}", cdnGetUnityAsset)
}
