package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Port of routes/api.py lines 2274-4345 (custom avatar items, images,
// inventions). Registered twice (root + /api) via registerAPI2.

// Chunk-A constants reused here: apiCustomItems, apiCustomItemOutfitType,
// apiMaxImageBytes, apiMinPlayerItemPrice, apiMaxPlayerItemPrice,
// apiMaxInventionPrice (routes_api1.go).
const (
	apiImagesCategory          = "images"
	apiImageCheersCategory     = "api_image_cheers"
	apiMaxUploadBytes          = 10 * 1024 * 1024
	apiInventionsCategory      = "inventions"
	apiInventionCheersCategory = "api_invention_cheers"
	apiInventionPurchasesCat   = "inventory_invention"
	apiInventionAuditCategory  = "api_invention_audit"
	apiDiscordConfigAsset      = "discord.json"
)

var (
	apiInvTagRE            = regexp.MustCompile(`^[a-z]{1,15}$`)
	apiInvNameRE           = regexp.MustCompile(`^[A-Za-z0-9 \-:]{3,24}$`)
	apiPermissionCleanRE   = regexp.MustCompile(`[\s_-]+`)
	apiInventionPermValues = map[string]int{
		"unassigned":        0,
		"limitedoneuseonly": 10,
		"disallowkeylock":   15,
		"useonly":           20,
		"editandsave":       40,
		"publish":           60,
		"charge":            80,
		"unlimited":         100,
	}
)

// ---- api2 local copies of chunk-A helpers (distinct names, no collision) ----

func api2ParseInt(v any) (int, bool) { return apiParseInt(v) }

func api2ParseIntOrNil(v any) any {
	if n, ok := api2ParseInt(v); ok {
		return n
	}
	return nil
}

func api2AsBool(v any) bool { return apiAsBool(v) }

func api2NowIso() string { return apiNowIso() }

func api2StrOrEmpty(v any) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return ""
}

func api2StrOrDefault(v any, def string) string {
	if Truthy(v) {
		return AsStr(v)
	}
	return def
}

func api2StrOrNil(v any) any {
	if s, ok := v.(string); ok {
		return s
	}
	return nil
}

func api2IsPyInt(v any) (any, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case int:
		return t, true
	case int64:
		return t, true
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			return nil, false
		}
		if _, err := t.Int64(); err != nil {
			return nil, false
		}
		return t, true
	default:
		return nil, false
	}
}

func api2PyIntOrNil(v any) any {
	if val, ok := api2IsPyInt(v); ok {
		return val
	}
	return nil
}

// api2EqZero mirrors python `v == 0` for JSON-shaped values.
func api2EqZero(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return !t
	case int:
		return t == 0
	case int64:
		return t == 0
	case float64:
		return t == 0
	case json.Number:
		f, err := t.Float64()
		return err == nil && f == 0
	default:
		return false
	}
}

func api2BearerClaims(c *Ctx) (Obj, bool) {
	claims := apiBearerClaims(c)
	if claims == nil {
		return nil, false
	}
	return claims, true
}

func api2AccountId(claims Obj) (int, bool) {
	if claims == nil {
		return 0, false
	}
	v, ok := claims["sub"]
	if !ok {
		return 0, false
	}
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
	case float64:
		return int(t), true
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
		if f, err := t.Float64(); err == nil {
			return int(f), true
		}
		return 0, false
	case string:
		n, ok2 := parsePythonInt(t)
		return n, ok2
	default:
		return 0, false
	}
}

func api2Staff(claims Obj) bool { return apiStaff(claims) }

func api2RuneLen(s string) int { return len([]rune(s)) }

func api2RandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func api2ImageExtension(payload []byte) (string, bool) { return apiImageExtension(payload) }

func api2FormFields(c *Ctx) map[string][]string { return apiFormFields(c) }

func api2RequestParts(c *Ctx) map[string][][]byte { return apiRequestParts(c) }

func api2FirstBytes(parts map[string][][]byte, names ...string) ([]byte, bool) {
	for _, name := range names {
		if vals, ok := parts[name]; ok && len(vals) > 0 {
			return vals[0], true
		}
	}
	return nil, false
}

func api2FirstStr(fields map[string][]string, names ...string) (string, bool) {
	return apiFirst(fields, names...)
}

func api2JsonObject(c *Ctx) Obj { return apiJsonObject(c) }

func api2IdsFromValues(values []string) []int { return apiIdsFromValues(values) }

func api2LowerEnvelope(c *Ctx, status int, success bool, errStr string) {
	c.JSON(status, apiLowerEnvelope(success, errStr))
}

func api2Skip(c *Ctx) int {
	s := AsInt(c.Query("skip"), 0)
	if s < 0 {
		return 0
	}
	return s
}

func api2Take(c *Ctx, def int) int {
	t := AsInt(c.Query("take"), def)
	if t < 0 {
		t = 0
	}
	if t > 200 {
		t = 200
	}
	return t
}

func api2SliceObjs(rows []Obj, skip, take int) []Obj {
	if skip < 0 {
		skip = 0
	}
	if take < 0 {
		take = 0
	}
	if skip >= len(rows) {
		return []Obj{}
	}
	end := skip + take
	if end > len(rows) {
		end = len(rows)
	}
	out := make([]Obj, end-skip)
	copy(out, rows[skip:end])
	return out
}

func api2CreatedKey(row Obj) string { return api2StrOrEmpty(row["CreatedAt"]) }

func api2SortCreatedDesc(rows []Obj) {
	sort.SliceStable(rows, func(i, j int) bool {
		return api2CreatedKey(rows[i]) > api2CreatedKey(rows[j])
	})
}

func api2ModifiedKey(row Obj) string {
	if v := row["ModifiedAt"]; Truthy(v) {
		return AsStr(v)
	}
	if v := row["CreatedAt"]; Truthy(v) {
		return AsStr(v)
	}
	return ""
}

func api2IntListFromAny(v any) []any {
	out := []any{}
	arr := AsArr(v)
	if arr == nil {
		return out
	}
	for _, e := range arr {
		if _, ok := api2ParseInt(e); ok {
			out = append(out, AsInt(e, 0))
		}
	}
	return out
}

func api2StrListFromAny(v any) []any {
	out := []any{}
	arr := AsArr(v)
	if arr == nil {
		return out
	}
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func api2Caller(c *Ctx) (int, bool, Obj, bool) {
	claims, claimsOK := api2BearerClaims(c)
	if !claimsOK {
		return 0, false, nil, false
	}
	id, idOK := api2AccountId(claims)
	return id, idOK, claims, true
}

// ---- envelopes (api.py _item_envelope / _e9 / _ev: identical payloads) ----

func apiItemEnvelope(c *Ctx, value any, success bool, errVal any, status int) {
	c.JSON(status, Obj{"Value": value, "Success": success, "Error": errVal, "error_id": nil})
}

func apiE9(c *Ctx, value any, success bool, errVal any, status int) {
	apiItemEnvelope(c, value, success, errVal, status)
}

func apiEv(c *Ctx, success bool, errVal any, status int) {
	apiE9(c, nil, success, errVal, status)
}

// ---- custom avatar items ----

func apiCustomItemSave(save Obj, quest bool) Obj {
	projected := ServedCustomSave(save, quest)
	var ua2, ua2h any
	if s, ok := projected["UnityAsset2"].(string); ok {
		ua2 = s
	}
	if s, ok := projected["UnityAsset2Hash"].(string); ok {
		ua2h = s
	}
	return Obj{
		"CustomAvatarItemSaveId":  AsInt(save["CustomAvatarItemSaveId"], 0),
		"CustomAvatarItemId":      api2StrOrEmpty(save["CustomAvatarItemId"]),
		"UnityAssetId":            api2StrOrEmpty(save["UnityAssetId"]),
		"BodyType":                AsInt(save["BodyType"], 0),
		"OutfitType":              AsInt(save["OutfitType"], apiCustomItemOutfitType),
		"QAState":                 AsInt(save["QAState"], 0),
		"CreatedAt":               api2StrOrEmpty(save["CreatedAt"]),
		"ModifiedAt":              api2StrOrEmpty(save["ModifiedAt"]),
		"Description":             api2StrOrNil(save["Description"]),
		"ThumbnailFileName":       api2StrOrEmpty(save["ThumbnailFileName"]),
		"AdditionalConfiguration": api2StrOrDefault(save["AdditionalConfiguration"], "{}"),
		"UnityAsset":              api2StrOrEmpty(projected["UnityAsset"]),
		"UnityAssetHash":          api2StrOrEmpty(projected["UnityAssetHash"]),
		"UnityAsset2":             ua2,
		"UnityAsset2Hash":         ua2h,
	}
}

func apiQuestAssetName(name any) any {
	s, ok := name.(string)
	if !ok || !strings.HasSuffix(s, ".assetbundle") {
		return name
	}
	if strings.HasPrefix(s, "quest/") {
		return s
	}
	return "quest/" + s
}

// apiCustomItemProjection mirrors parseCustomAvatarItem: the stored record with
// the DTO defaults, plus the Quest asset renames for unityAssetTarget 2.
func apiCustomItemProjection(record Obj, quest bool) Obj {
	result := CloneObj(record)
	if _, ok := result["CurrentSaves"]; !ok {
		result["CurrentSaves"] = []any{}
	}
	if _, ok := result["Tags"]; !ok {
		result["Tags"] = []any{}
	}
	if _, ok := result["CustomBadgeMetadata"]; !ok {
		result["CustomBadgeMetadata"] = nil
	}
	result["RankingContext"] = nil
	result["PurchaseInfo"] = nil
	if !quest {
		return result
	}
	saves, isList := result["CurrentSaves"].([]any)
	if !isList {
		return result
	}
	projected := make([]any, 0, len(saves))
	for _, sv := range saves {
		so, isObj := sv.(Obj)
		if !isObj {
			projected = append(projected, sv)
			continue
		}
		ns := CloneObj(so)
		ns["UnityAsset"] = apiQuestAssetName(ns["UnityAsset"])
		ns["UnityAsset2"] = apiQuestAssetName(ns["UnityAsset2"])
		if v, exists := ns["QuestUnityAssetHash"]; exists && v != nil {
			ns["UnityAssetHash"] = v
		}
		if v, exists := ns["QuestUnityAsset2Hash"]; exists && v != nil {
			ns["UnityAsset2Hash"] = v
		}
		projected = append(projected, ns)
	}
	result["CurrentSaves"] = projected
	return result
}

func apiCustomItemTokenPriced(record Obj) bool {
	currency := AsInt(record["PurchaseCurrencyType"], 2)
	return currency == 2 || currency == 0
}

func apiSortCustomItems(rows []Obj) {
	sort.SliceStable(rows, func(i, j int) bool {
		ci, cj := api2CreatedKey(rows[i]), api2CreatedKey(rows[j])
		if ci != cj {
			return ci > cj
		}
		return api2StrOrEmpty(rows[i]["CustomAvatarItemId"]) < api2StrOrEmpty(rows[j]["CustomAvatarItemId"])
	})
}

func apiItemPriceValid(price any) bool {
	n, ok := api2ParseInt(price)
	return ok && (n == 0 || (n >= apiMinPlayerItemPrice && n <= apiMaxPlayerItemPrice))
}

func apiQueryOrFormValues(c *Ctx, fields map[string][]string, names ...string) []string {
	values := []string{}
	for _, name := range names {
		values = append(values, fields[name]...)
		values = append(values, c.QueryAll(name)...)
	}
	result := []string{}
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				result = append(result, trimmed)
			}
		}
	}
	return result
}

func apiAllCustomItems() []Obj {
	records := []Obj{}
	for _, rec := range IterRecords(apiCustomItems) {
		if rec != nil {
			records = append(records, rec)
		}
	}
	known := map[string]bool{}
	for _, rec := range records {
		if rec["CustomAvatarItemId"] != nil {
			known[PyStr(rec["CustomAvatarItemId"])] = true
		}
	}
	for _, rec := range StoreCustomItems() {
		if rec == nil {
			continue
		}
		if !known[PyStr(rec["CustomAvatarItemId"])] {
			records = append(records, rec)
		}
	}
	return records
}

func apiHPostApiCustomAvatarItemsV1(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	parts := api2RequestParts(c)
	metadataRaw, _ := api2FirstBytes(parts, "metadata")
	metadata := Obj{}
	if v, err := DecodeJSONBytes(metadataRaw); err == nil {
		if o, isObj := v.(Obj); isObj {
			metadata = o
		}
	}
	price := 0
	if n, pok := api2ParseInt(metadata["Price"]); pok {
		price = n
	}
	if !apiItemPriceValid(price) {
		apiItemEnvelope(c, nil, false, "Invalid price", 400)
		return
	}
	if price > 0 && !IsPlus(authClaims) {
		apiItemEnvelope(c, nil, false, "Plus required", 403)
		return
	}
	thumbnails := parts["thumbnailImage"]
	designs := parts["design"]
	tooLarge := false
	for _, item := range append(append([][]byte{}, thumbnails...), designs...) {
		if len(item) > apiMaxImageBytes {
			tooLarge = true
		}
	}
	if tooLarge {
		apiItemEnvelope(c, nil, false, "Image too large", 413)
		return
	}
	var thumb, design []byte
	if len(thumbnails) > 0 {
		thumb = thumbnails[0]
	}
	if len(designs) > 0 {
		design = designs[0]
	}
	thumbExt, thumbOK := api2ImageExtension(thumb)
	designExt, designOK := api2ImageExtension(design)
	if !thumbOK || !designOK {
		apiItemEnvelope(c, nil, false, "Unsupported image type", 400)
		return
	}
	itemID := UUID4()
	stamp := Strftime(NowUTC(), "%Y-%m-%d")
	thumbKey := fmt.Sprintf("avatar-item/%s/%s-thumb.%s", stamp, itemID, thumbExt)
	designKey := fmt.Sprintf("avatar-item/%s/%s-design.%s", stamp, itemID, designExt)
	WriteBlob("img", thumbKey, thumb)
	WriteBlob("img", designKey, design)
	timestamp := api2NowIso()
	record := Obj{
		"CustomAvatarItemId":     itemID,
		"CreatorAccountId":       authID,
		"Name":                   api2StrOrDefault(metadata["Name"], "Custom item"),
		"Description":            api2StrOrEmpty(metadata["Description"]),
		"Price":                  price,
		"Accessibility":          AsInt(metadata["Accessibility"], 1),
		"ForceCannotPublish":     false,
		"IsFeatured":             false,
		"IsRecRoomApproved":      false,
		"BaseAvatarItemId":       api2PyIntOrNil(metadata["BaseAvatarItemId"]),
		"BaseAvatarItemColor":    api2StrOrNil(metadata["BaseAvatarItemColor"]),
		"DesignFilename":         designKey,
		"ThumbnailImageFilename": thumbKey,
		"CreatedAt":              timestamp,
		"ModifiedAt":             timestamp,
		"PreviewOrientation":     AsInt(metadata["PreviewOrientation"], 0),
		"OutfitType":             apiCustomItemOutfitType,
		"CurrentSaves":           []any{},
		"Tags":                   []any{},
		"RankedEntityId":         itemID,
		"CustomBadgeMetadata":    nil,
		"RankingContext":         nil,
		"PurchaseInfo":           nil,
		"PurchaseCurrencyType":   2,
	}
	WriteRecord(apiCustomItems, itemID, record)
	apiItemEnvelope(c, apiCustomItemProjection(record, false), true, nil, 200)
}

func apiHGetApiCustomAvatarItemsV1Featured(c *Ctx) {
	rows := []Obj{}
	for _, rec := range apiAllCustomItems() {
		if Truthy(rec["IsFeatured"]) && AsInt(rec["Accessibility"], 0) != 0 && apiCustomItemTokenPriced(rec) {
			rows = append(rows, rec)
		}
	}
	apiSortCustomItems(rows)
	if len(rows) > 50 {
		rows = rows[:50]
	}
	out := []any{}
	for _, row := range rows {
		out = append(out, apiCustomItemProjection(row, false))
	}
	c.OK(out)
}

func apiHGetApiCustomAvatarItemsV1Search(c *Ctx) {
	searchQuery := Casefold(strings.TrimSpace(c.Query("searchQuery")))
	outfitTypes := map[int]bool{}
	for _, v := range c.QueryAll("outfitTypes") {
		if n, ok := api2ParseInt(strings.TrimSpace(v)); ok {
			outfitTypes[n] = true
		}
	}
	if searchQuery != "" && outfitTypes[101] && !outfitTypes[105] {
		outfitTypes[105] = true
	}
	skip := api2Skip(c)
	take := api2Take(c, 50)
	minPrice, minOK := api2ParseInt(c.Query("minPrice"))
	maxPrice, maxOK := api2ParseInt(c.Query("maxPrice"))
	includeCoach := strings.ToLower(c.Query("includeCoachItems")) != "false"
	creator, creatorOK := api2ParseInt(c.Query("creatorAccountId"))
	quest := false
	if n, ok := api2ParseInt(c.Query("unityAssetTarget")); ok && n == 2 {
		quest = true
	}
	ownedOnly := strings.ToLower(c.Query("isOwned")) == "true"
	ownedBy := 0
	if ownedOnly {
		caller, _, ok := c.Auth()
		if !ok {
			c.OK([]any{})
			return
		}
		ownedBy = caller
	}
	if take == 0 {
		c.OK([]any{})
		return
	}

	rows := []Obj{}
	for _, record := range apiAllCustomItems() {
		if AsInt(record["Accessibility"], 0) == 0 {
			continue
		}
		if !apiCustomItemTokenPriced(record) {
			continue
		}
		owner := AsInt(record["CreatorAccountId"], 0)
		if !includeCoach && owner == 1 {
			continue
		}
		if creatorOK && owner != creator {
			continue
		}
		if len(outfitTypes) > 0 && !outfitTypes[AsInt(record["OutfitType"], apiCustomItemOutfitType)] {
			continue
		}
		price := AsInt(record["Price"], 0)
		if minOK && price < minPrice {
			continue
		}
		if maxOK && price > maxPrice {
			continue
		}
		if ownedOnly {
			if owner != ownedBy && !econOwnsCustomAvatarItem(ownedBy, record["CustomAvatarItemId"]) {
				continue
			}
		}
		if searchQuery != "" {
			name := Casefold(api2StrOrEmpty(record["Name"]))
			description := Casefold(api2StrOrEmpty(record["Description"]))
			itemID := Casefold(api2StrOrEmpty(record["CustomAvatarItemId"]))
			if !strings.Contains(name, searchQuery) && !strings.Contains(description, searchQuery) && itemID != searchQuery {
				continue
			}
		}
		rows = append(rows, record)
	}
	apiSortCustomItems(rows)
	out := []any{}
	for _, row := range api2SliceObjs(rows, skip, take) {
		out = append(out, apiCustomItemProjection(row, quest))
	}
	c.OK(out)
}

func apiHGetApiCustomAvatarItemsV1Hot(c *Ctx) {
	rows := []Obj{}
	for _, rec := range apiAllCustomItems() {
		if AsInt(rec["Accessibility"], 0) != 0 && apiCustomItemTokenPriced(rec) {
			rows = append(rows, rec)
		}
	}
	apiSortCustomItems(rows)
	if len(rows) > 50 {
		rows = rows[:50]
	}
	out := []any{}
	for _, row := range rows {
		out = append(out, apiCustomItemProjection(row, false))
	}
	c.OK(out)
}

func apiCustomItemByIDInsensitive(id string) Obj {
	record := ReadRecord(apiCustomItems, id)
	if record == nil {
		wanted := Casefold(id)
		for _, rec := range IterRecords(apiCustomItems) {
			if rec != nil && Casefold(api2StrOrEmpty(rec["CustomAvatarItemId"])) == wanted {
				record = rec
				break
			}
		}
	}
	if record == nil {
		record = StoreCustomItem(id)
	}
	return record
}

func apiHPostApiCustomAvatarItemsV1Bulk(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := api2FormFields(c)
	ids := apiQueryOrFormValues(c, fields, "customAvatarItemIds")
	targetRaw, targetOK := api2FirstStr(fields, "unityAssetTarget")
	if !targetOK || targetRaw == "" {
		targetRaw = c.Query("unityAssetTarget")
	}
	quest := false
	if n, pok := api2ParseInt(targetRaw); pok && n == 2 {
		quest = true
	}
	if len(ids) > 100 {
		c.OK([]any{})
		return
	}
	staff := api2Staff(authClaims)
	result := []any{}
	for _, requested := range ids {
		record := apiCustomItemByIDInsensitive(requested)
		if record == nil {
			continue
		}
		if AsInt(record["Accessibility"], 0) == 0 && AsInt(record["CreatorAccountId"], 0) != authID && !staff {
			continue
		}
		item := apiCustomItemProjection(record, quest)
		if quest {
			cdnFillQuestHashes(item)
		}
		result = append(result, item)
	}
	c.OK(result)
}

func apiHGetApiCustomAvatarItemsV2FromCreatorByAccountId(c *Ctx) {
	accountID := c.ParamInt("accountId")
	caller, callerOK, _, _ := api2Caller(c)
	includeUnpublished := callerOK && caller == accountID
	rows := []Obj{}
	for _, rec := range apiAllCustomItems() {
		if AsInt(rec["CreatorAccountId"], 0) == accountID &&
			(AsInt(rec["Accessibility"], 0) != 0 || includeUnpublished) {
			rows = append(rows, rec)
		}
	}
	apiSortCustomItems(rows)
	if len(rows) > 1000 {
		rows = rows[:1000]
	}
	values := []any{}
	for _, row := range rows {
		values = append(values, apiCustomItemProjection(row, false))
	}
	c.OK(Obj{"Results": values, "TotalResults": len(values)})
}

func apiHGetApiCustomAvatarItemsV1ByIdItemset(c *Ctx) {
	// The client reads the set containing this item. No sets are stored on this server,
	// so an item in no set answers an empty set, which hides the set panel.
	c.OK(Obj{"Name": "", "CreatorAccountId": 0, "CustomAvatarItems": []any{}})
}

func apiHPutApiCustomAvatarItemsV1ById(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	id := c.Param("id")
	record := ReadRecord(apiCustomItems, id)
	if record == nil {
		apiItemEnvelope(c, nil, false, "No such item", 404)
		return
	}
	if AsInt(record["CreatorAccountId"], 0) != authID {
		apiItemEnvelope(c, nil, false, "Not the creator", 403)
		return
	}
	body := api2JsonObject(c)
	if pv, present := body["Price"]; present && pv != nil {
		if !apiItemPriceValid(pv) {
			apiItemEnvelope(c, nil, false, "Invalid price", 400)
			return
		}
		if AsInt(pv, 0) > 0 && !IsPlus(authClaims) {
			apiItemEnvelope(c, nil, false, "Plus required", 403)
			return
		}
		record["Price"] = AsInt(pv, 0)
	}
	for _, key := range []string{"Name", "Description"} {
		if s, isStr := body[key].(string); isStr {
			record[key] = s
		}
	}
	if av, present := body["Accessibility"]; present {
		if _, isInt := api2IsPyInt(av); isInt {
			record["Accessibility"] = av
		}
	}
	record["ModifiedAt"] = api2NowIso()
	WriteRecord(apiCustomItems, id, record)
	apiItemEnvelope(c, apiCustomItemProjection(record, false), true, nil, 200)
}

func apiHDeleteApiCustomAvatarItemsV1ById(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	id := c.Param("id")
	record := ReadRecord(apiCustomItems, id)
	if record == nil {
		apiItemEnvelope(c, nil, false, "No such item", 404)
		return
	}
	creator := AsInt(record["CreatorAccountId"], 0)
	if creator == 1 {
		apiItemEnvelope(c, nil, false, "First-party item", 403)
		return
	}
	if creator != authID && !api2Staff(authClaims) {
		apiItemEnvelope(c, nil, false, "Not allowed", 403)
		return
	}
	for _, key := range []string{"ThumbnailImageFilename", "DesignFilename"} {
		if filename, isStr := record[key].(string); isStr && filename != "" {
			DeleteBlob("img", filename)
		}
	}
	DeleteRecord(apiCustomItems, id)
	apiItemEnvelope(c, apiCustomItemProjection(record, false), true, nil, 200)
}

// ---- saved images ----

func apiImageRaw(row Obj) Obj {
	return Obj{
		"Id":                  AsInt(row["Id"], 0),
		"Type":                AsInt(row["Type"], 0),
		"Accessibility":       AsInt(row["Accessibility"], 0),
		"AccessibilityLocked": Truthy(row["AccessibilityLocked"]),
		"ImageName":           api2StrOrEmpty(row["ImageName"]),
		"Description":         api2StrOrNil(row["Description"]),
		"PlayerId":            AsInt(row["PlayerId"], 0),
		"TaggedPlayerIds":     api2IntListFromAny(row["TaggedPlayerIds"]),
		"RoomId":              api2PyIntOrNil(row["RoomId"]),
		"PlayerEventId":       api2PyIntOrNil(row["PlayerEventId"]),
		"CreatedAt":           api2StrOrEmpty(row["CreatedAt"]),
		"CheerCount":          AsInt(row["CheerCount"], 0),
		"CommentCount":        AsInt(row["CommentCount"], 0),
	}
}

func apiImagePlayer(row Obj) Obj {
	raw := apiImageRaw(row)
	return Obj{
		"SavedImageId":        raw["Id"],
		"SavedImageType":      raw["Type"],
		"Accessibility":       raw["Accessibility"],
		"AccessibilityLocked": raw["AccessibilityLocked"],
		"CheerCount":          raw["CheerCount"],
		"CommentCount":        raw["CommentCount"],
		"CreatedAt":           raw["CreatedAt"],
		"Description":         raw["Description"],
		"ImageName":           raw["ImageName"],
		"PlayerEventId":       raw["PlayerEventId"],
		"PlayerId":            raw["PlayerId"],
		"RoomId":              raw["RoomId"],
	}
}

func apiImageByName(name string) Obj {
	for _, row := range IterRecords(apiImagesCategory) {
		if api2StrOrEmpty(row["ImageName"]) == name {
			return row
		}
	}
	return nil
}

func apiImageCheers(accountID int) map[int]bool {
	out := map[int]bool{}
	rec := ReadRecord(apiImageCheersCategory, accountID)
	if rec == nil {
		return out
	}
	arr := AsArr(rec["cheered"])
	if arr == nil {
		return out
	}
	for _, v := range arr {
		if _, ok := api2ParseInt(v); ok {
			out[AsInt(v, 0)] = true
		}
	}
	return out
}

func apiSaveImageCheers(accountID int, cheered map[int]bool) {
	keys := make([]int, 0, len(cheered))
	for k := range cheered {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	arr := []any{}
	for _, k := range keys {
		arr = append(arr, k)
	}
	WriteRecord(apiImageCheersCategory, accountID, Obj{"AccountId": accountID, "cheered": arr})
}

func apiSetImageCheer(accountID int, imageID int, cheer bool) {
	cheered := apiImageCheers(accountID)
	if cheer {
		cheered[imageID] = true
	} else {
		delete(cheered, imageID)
	}
	apiSaveImageCheers(accountID, cheered)
}

func apiResyncImageCheers(imageID int) {
	count := 0
	for _, record := range IterRecords(apiImageCheersCategory) {
		found := false
		if arr := AsArr(record["cheered"]); arr != nil {
			for _, v := range arr {
				if _, ok := api2ParseInt(v); ok && AsInt(v, 0) == imageID {
					found = true
				}
			}
		}
		if found {
			count++
		}
	}
	row := ReadRecord(apiImagesCategory, imageID)
	if row != nil {
		row["CheerCount"] = count
		WriteRecord(apiImagesCategory, imageID, row)
	}
}

func apiImageError(c *Ctx, message string, status int) {
	c.JSON(status, Obj{"error": message})
}

// ---- Discord webhook ----

func apiDiscordConfig() Obj {
	config := Obj{"enabled": true, "webhookUrl": "", "username": "RecRun", "avatarUrl": ""}
	raw, ok := ReadStatic(apiDiscordConfigAsset)
	if !ok {
		return config
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return config
	}
	loaded, isObj := v.(Obj)
	if !isObj {
		return config
	}
	for key := range config {
		if val, present := loaded[key]; present {
			config[key] = val
		}
	}
	if !Truthy(config["webhookUrl"]) {
		if wv := loaded["webhook_url"]; Truthy(wv) {
			config["webhookUrl"] = wv
		} else {
			config["webhookUrl"] = ""
		}
	}
	return config
}

func apiDiscordImageMessage(photographer string, room string, takenAt int64, description string) string {
	lines := []string{"**New image**", fmt.Sprintf("Photographer: %s", photographer), fmt.Sprintf("Room: %s", room)}
	if strings.TrimSpace(description) != "" {
		lines = append(lines, fmt.Sprintf("Description: %s", strings.TrimSpace(description)))
	}
	lines = append(lines, fmt.Sprintf("At: <t:%d:f>", takenAt))
	s := strings.Join(lines, "\n")
	if r := []rune(s); len(r) > 2000 {
		s = string(r[:2000])
	}
	return s
}

func apiSendDiscordImage(config Obj, content string, key string, payload []byte, contentType string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "Discord image webhook failed: %v\n", r)
		}
	}()
	webhookURL := strings.TrimSpace(api2StrOrEmpty(config["webhookUrl"]))
	parsed, err := url.Parse(webhookURL)
	if err != nil || (strings.ToLower(parsed.Scheme) != "http" && strings.ToLower(parsed.Scheme) != "https") || parsed.Host == "" {
		fmt.Fprintf(os.Stderr, "Discord image webhook URL is not http(s): %q\n", webhookURL)
		return
	}
	boundary := "----recrun" + api2RandHex(8)
	filename := key
	if idx := strings.LastIndex(key, "/"); idx >= 0 {
		filename = key[idx+1:]
	}
	fields := Obj{
		"content":          content,
		"username":         api2StrOrDefault(config["username"], "RecRun"),
		"allowed_mentions": Obj{"parse": []any{}},
		"flags":            4,
	}
	if avatar := strings.TrimSpace(api2StrOrEmpty(config["avatarUrl"])); avatar != "" {
		fields["avatar_url"] = avatar
	}
	var body bytes.Buffer
	fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"payload_json\"\r\nContent-Type: application/json\r\n\r\n", boundary)
	body.Write(MarshalJSON(fields))
	fmt.Fprintf(&body, "\r\n--%s\r\nContent-Disposition: form-data; name=\"files[0]\"; filename=\"%s\"\r\nContent-Type: %s\r\n\r\n", boundary, filename, contentType)
	body.Write(payload)
	fmt.Fprintf(&body, "\r\n--%s--\r\n", boundary)
	req, err := http.NewRequest("POST", webhookURL, bytes.NewReader(body.Bytes()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Discord image webhook failed: %v\n", err)
		return
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("User-Agent", "DiscordBot (RecRun, 1.0)")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Discord image webhook failed: %v\n", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
}

func apiAnnounceImage(playerID int, roomID any, key string, payload []byte, contentType string, description string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "Could not queue Discord image post: %v\n", r)
		}
	}()
	config := apiDiscordConfig()
	enabledVal, present := config["enabled"]
	if !present {
		enabledVal = true
	}
	if !api2AsBool(enabledVal) {
		return
	}
	if strings.TrimSpace(api2StrOrEmpty(config["webhookUrl"])) == "" {
		return
	}
	account := ReadRecord("accounts", playerID)
	if account == nil {
		account = Obj{}
	}
	photographer := api2StrOrEmpty(account["displayName"])
	if photographer == "" {
		photographer = api2StrOrEmpty(account["username"])
	}
	if photographer == "" {
		photographer = "Unknown"
	}
	roomLabel := "Unknown"
	if roomID != nil {
		roomIDInt := AsInt(roomID, 0)
		room := ReadRecord("rooms", roomIDInt)
		if room == nil {
			room = Obj{}
		}
		nameVal := room["Name"]
		if !Truthy(nameVal) {
			nameVal = room["RoomName"]
		}
		if s, isStr := nameVal.(string); isStr && strings.TrimSpace(s) != "" {
			roomLabel = strings.TrimSpace(s)
		} else {
			roomLabel = fmt.Sprintf("Room %d", roomIDInt)
		}
	}
	content := apiDiscordImageMessage(photographer, roomLabel, time.Now().Unix(), description)
	go func() {
		defer func() { _ = recover() }()
		apiSendDiscordImage(config, content, key, payload, contentType)
	}()
}

func apiHGetApiImagesV2Named(c *Ctx) {
	c.OK([]any{})
}

func apiHPostApiImagesV4Uploadsaved(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	parts := api2RequestParts(c)
	payload, _ := api2FirstBytes(parts, "image", "file")
	if payload == nil {
		payload = []byte{}
	}
	if len(payload) > apiMaxUploadBytes {
		apiImageError(c, "Image too large", 413)
		return
	}
	extension, extOK := api2ImageExtension(payload)
	if !extOK {
		apiImageError(c, "Unsupported image", 400)
		return
	}
	metaRaw, _ := api2FirstBytes(parts, "imgMeta", "imgmeta")
	meta := Obj{}
	if v, err := DecodeJSONBytes(metaRaw); err == nil {
		if o, isObj := v.(Obj); isObj {
			meta = o
		}
	}
	imageType := AsInt(meta["savedImageType"], 1)
	accessibilityRaw := meta["accessibility"]
	if accessibilityRaw == nil {
		accessibilityRaw = meta["Accessibility"]
	}
	accessibility := 1
	if n, pok := api2ParseInt(accessibilityRaw); pok {
		accessibility = n
	}
	stamp := Strftime(NowUTC(), "%Y-%m-%d")
	key := fmt.Sprintf("sharecamera/%s/%s.%s", stamp, api2RandHex(8), extension)
	contentType := "image/jpeg"
	if extension == "png" {
		contentType = "image/png"
	}
	WriteBlob("img", key, payload)
	imageID := NextNumericID1(apiImagesCategory)
	row := Obj{
		"Id":                  imageID,
		"Type":                imageType,
		"Accessibility":       accessibility,
		"AccessibilityLocked": false,
		"ImageName":           key,
		"Description":         api2StrOrNil(meta["description"]),
		"PlayerId":            authID,
		"TaggedPlayerIds":     api2IntListFromAny(meta["playerIds"]),
		"RoomId":              api2ParseIntOrNil(meta["roomId"]),
		"PlayerEventId":       api2ParseIntOrNil(meta["playerEventId"]),
		"CreatedAt":           api2NowIso(),
		"CheerCount":          0,
		"CommentCount":        0,
	}
	WriteRecord(apiImagesCategory, imageID, row)
	if imageType == 4 {
		account := ReadRecord("accounts", authID)
		if account == nil {
			account = Obj{}
		}
		account["profileImage"] = key
		WriteRecord("accounts", authID, account)
	}
	if imageType == 1 && accessibility != 0 {
		apiAnnounceImage(authID, row["RoomId"], key, payload, contentType, api2StrOrEmpty(row["Description"]))
	}
	c.OK(Obj{"ImageName": key})
}

func apiHPostApiImagesV1Deletesaved(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	name, isStr := body["ImageName"].(string)
	if !isStr || name == "" {
		apiImageError(c, "Missing ImageName", 400)
		return
	}
	row := apiImageByName(name)
	if row == nil {
		c.Empty(404)
		return
	}
	staff := api2Staff(authClaims)
	if AsInt(row["PlayerId"], 0) != authID && !staff {
		apiImageError(c, "Not the owner", 403)
		return
	}
	imageID := AsInt(row["Id"], 0)
	if staff && AsInt(row["PlayerId"], 0) != authID {
		Notify("ImageTakedown", []int{authID}, Obj{"ImageName": name, "PlayerId": AsInt(row["PlayerId"], 0)})
	}
	DeleteRecord(apiImagesCategory, imageID)
	for _, record := range IterRecords(apiImageCheersCategory) {
		accountID := AsInt(record["AccountId"], 0)
		cheered := apiImageCheers(accountID)
		if cheered[imageID] {
			delete(cheered, imageID)
			apiSaveImageCheers(accountID, cheered)
		}
	}
	DeleteBlob("img", name)
	c.OK(Obj{"success": true})
}

func apiHPostApiImagesV2Modifyaccessibility(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	name, isStr := body["ImageName"].(string)
	_, hasAcc := body["Accessibility"]
	if !isStr || name == "" || !hasAcc {
		apiImageError(c, "Missing field", 400)
		return
	}
	accessibility, pok := api2ParseInt(body["Accessibility"])
	if !pok || (accessibility != 0 && accessibility != 1) {
		apiImageError(c, "Invalid accessibility", 400)
		return
	}
	row := apiImageByName(name)
	if row == nil {
		c.Empty(404)
		return
	}
	if Truthy(row["AccessibilityLocked"]) || AsInt(row["PlayerId"], 0) != authID {
		apiImageError(c, "Not allowed", 403)
		return
	}
	row["Accessibility"] = accessibility
	WriteRecord(apiImagesCategory, AsInt(row["Id"], 0), row)
	c.OK(Obj{"success": true})
}

func apiHPostApiImagesV1Modifydescription(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	name, nameIsStr := body["ImageName"].(string)
	description := body["Description"]
	if !nameIsStr || name == "" {
		apiImageError(c, "Missing ImageName", 400)
		return
	}
	if description != nil {
		if _, isStr := description.(string); !isStr {
			apiImageError(c, "Invalid description", 400)
			return
		}
	}
	if s, isStr := description.(string); isStr && api2RuneLen(s) > 280 {
		apiImageError(c, "Description too long", 400)
		return
	}
	row := apiImageByName(name)
	if row == nil {
		c.Empty(404)
		return
	}
	if AsInt(row["PlayerId"], 0) != authID {
		apiImageError(c, "Not the owner", 403)
		return
	}
	if s, isStr := description.(string); isStr && s != "" {
		row["Description"] = s
	} else {
		row["Description"] = nil
	}
	WriteRecord(apiImagesCategory, AsInt(row["Id"], 0), row)
	c.OK(Obj{"success": true})
}

func apiHGetApiImagesV4RoomByRoomId(c *Ctx) {
	room, pok := api2ParseInt(c.Param("roomId"))
	if !pok {
		c.OK([]any{})
		return
	}
	skip := api2Skip(c)
	take := api2Take(c, 100)
	imageFilter := 0
	if n, ok := api2ParseInt(c.Query("filter")); ok {
		imageFilter = n
	}
	sortVal := 0
	if n, ok := api2ParseInt(c.Query("sort")); ok {
		sortVal = n
	}
	rows := []Obj{}
	for _, row := range IterRecords(apiImagesCategory) {
		if AsInt(row["Accessibility"], 0) != 0 && AsInt(row["RoomId"], 0) == room &&
			(imageFilter == 0 || AsInt(row["Type"], 0) == imageFilter) {
			rows = append(rows, row)
		}
	}
	if sortVal == 1 {
		sort.SliceStable(rows, func(i, j int) bool {
			return AsInt(rows[i]["CheerCount"], 0) > AsInt(rows[j]["CheerCount"], 0)
		})
	} else {
		api2SortCreatedDesc(rows)
	}
	out := []any{}
	for _, row := range api2SliceObjs(rows, skip, take) {
		out = append(out, apiImageRaw(row))
	}
	c.OK(out)
}

func apiPlayerImages(playerID int, c *Ctx, includeTagged bool) []any {
	caller, callerOK, _, _ := api2Caller(c)
	skip := api2Skip(c)
	take := api2Take(c, 100)
	sortVal := 0
	if n, ok := api2ParseInt(c.Query("sort")); ok {
		sortVal = n
	}
	rows := []Obj{}
	for _, row := range IterRecords(apiImagesCategory) {
		if AsInt(row["Type"], 0) != 1 {
			continue
		}
		owner := AsInt(row["PlayerId"], 0)
		taggedIDs := map[int]bool{}
		if arr := AsArr(row["TaggedPlayerIds"]); arr != nil {
			for _, v := range arr {
				if _, ok := api2ParseInt(v); ok {
					taggedIDs[AsInt(v, 0)] = true
				}
			}
		}
		if !(owner == playerID || (includeTagged && taggedIDs[playerID])) {
			continue
		}
		if AsInt(row["Accessibility"], 0) == 0 {
			ownerNeCaller := !callerOK || owner != caller
			if ownerNeCaller || (includeTagged && owner != playerID) {
				continue
			}
		}
		rows = append(rows, row)
	}
	if sortVal == 1 {
		sort.SliceStable(rows, func(i, j int) bool {
			return AsInt(rows[i]["CheerCount"], 0) > AsInt(rows[j]["CheerCount"], 0)
		})
	} else {
		api2SortCreatedDesc(rows)
	}
	out := []any{}
	for _, row := range api2SliceObjs(rows, skip, take) {
		out = append(out, apiImagePlayer(row))
	}
	return out
}

func apiHGetApiImagesV4PlayerByPlayerId(c *Ctx) {
	player, pok := api2ParseInt(c.Param("playerId"))
	if !pok {
		c.OK([]any{})
		return
	}
	c.OK(apiPlayerImages(player, c, false))
}

func apiHGetApiImagesV5PlayerByPlayerId(c *Ctx) {
	player, pok := api2ParseInt(c.Param("playerId"))
	if !pok {
		c.OK([]any{})
		return
	}
	c.OK(apiPlayerImages(player, c, false))
}

func apiHGetApiImagesV3FeedPlayerByPlayerId(c *Ctx) {
	player, pok := api2ParseInt(c.Param("playerId"))
	if !pok {
		c.OK([]any{})
		return
	}
	c.OK(apiPlayerImages(player, c, true))
}

func apiHGetApiImagesV1Slideshow(c *Ctx) {
	take := AsInt(c.Query("take"), 10)
	if take < 0 {
		take = 0
	}
	if take > 100 {
		take = 100
	}
	nowFloat := float64(time.Now().UnixNano()) / 1e9
	recent := []Obj{}
	older := []Obj{}
	for _, row := range IterRecords(apiImagesCategory) {
		if AsInt(row["Type"], 0) != 1 || AsInt(row["Accessibility"], 0) == 0 {
			continue
		}
		if row["RoomId"] == nil {
			continue
		}
		age := 0.0
		if t, ok := ParseISO(api2StrOrEmpty(row["CreatedAt"])); ok {
			age = nowFloat - float64(t.UnixNano())/1e9
		} else {
			age = 1e100
		}
		if age >= 0 && age <= 3*86400 {
			recent = append(recent, row)
		} else {
			older = append(older, row)
		}
	}
	api2SortCreatedDesc(recent)
	sort.SliceStable(recent, func(i, j int) bool {
		return AsInt(recent[i]["CheerCount"], 0) > AsInt(recent[j]["CheerCount"], 0)
	})
	api2SortCreatedDesc(older)
	selected := append(append([]Obj{}, recent...), older...)
	if take < len(selected) {
		selected = selected[:take]
	}
	images := []any{}
	for _, row := range selected {
		account := ReadRecord("accounts", AsInt(row["PlayerId"], 0))
		if account == nil {
			account = Obj{}
		}
		room := ReadRecord("rooms", AsInt(row["RoomId"], 0))
		if room == nil {
			room = Obj{}
		}
		images = append(images, Obj{
			"SavedImageId":   AsInt(row["Id"], 0),
			"ImageName":      api2StrOrEmpty(row["ImageName"]),
			"Username":       api2StrOrEmpty(account["username"]),
			"RoomName":       api2StrOrNil(room["RoomName"]),
			"RoomId":         api2PyIntOrNil(row["RoomId"]),
			"SavedImageType": AsInt(row["Type"], 0),
			"PlayerEventId":  api2PyIntOrNil(row["PlayerEventId"]),
			"Accessibility":  AsInt(row["Accessibility"], 0),
			"PlayerIds":      api2IntListFromAny(row["TaggedPlayerIds"]),
		})
	}
	validTill := IsoNoMicro(time.Unix(int64(nowFloat)+120, 0).UTC())
	c.OK(Obj{"Images": images, "ValidTill": validTill})
}

func apiHGetApiImagesV5Bulk(c *Ctx) {
	result := []any{}
	for _, imageID := range api2IdsFromValues(c.QueryAll("ids")) {
		row := ReadRecord(apiImagesCategory, imageID)
		if row == nil || AsInt(row["Accessibility"], 0) == 0 {
			continue
		}
		entry := apiImagePlayer(row)
		entry["ClubId"] = nil
		result = append(result, entry)
	}
	c.OK(result)
}

func apiHGetApiImagesV6(c *Ctx) {
	name := c.Query("name")
	if name == "" {
		apiImageError(c, "Missing name", 400)
		return
	}
	row := apiImageByName(name)
	if row == nil {
		c.Empty(404)
		return
	}
	c.OK(apiImageRaw(row))
}

func apiHGetApiImagesV6ById(c *Ctx) {
	imageID, pok := api2ParseInt(c.Param("id"))
	if !pok {
		c.Empty(404)
		return
	}
	row := ReadRecord(apiImagesCategory, imageID)
	if row == nil {
		c.Empty(404)
		return
	}
	caller, callerOK, claims, claimsOK := api2Caller(c)
	if AsInt(row["Accessibility"], 0) == 0 && (!callerOK || caller != AsInt(row["PlayerId"], 0)) {
		if !claimsOK || !api2Staff(claims) {
			c.Empty(404)
			return
		}
	}
	c.OK(apiImageRaw(row))
}

func apiHPostApiImagesV1Cheer(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	imageID, pok := api2ParseInt(body["SavedImageId"])
	if !pok {
		api2LowerEnvelope(c, 200, true, "")
		return
	}
	apiSetImageCheer(authID, imageID, api2AsBool(body["Cheer"]))
	apiResyncImageCheers(imageID)
	api2LowerEnvelope(c, 200, true, "")
}

func apiCheeredBulk(accountID int, values []string) []any {
	cheered := apiImageCheers(accountID)
	result := []any{}
	for _, value := range values {
		imageID, pok := api2ParseInt(value)
		if !pok {
			continue
		}
		result = append(result, Obj{"SavedImageId": imageID, "IsCheered": cheered[imageID]})
	}
	return result
}

func apiHGetApiImagesV5CheeredBulk(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(apiCheeredBulk(authID, c.QueryAll("id")))
}

func apiHPostApiImagesV5CheeredBulk(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	fields := api2FormFields(c)
	values := append([]string{}, fields["id"]...)
	values = append(values, c.QueryAll("id")...)
	c.OK(apiCheeredBulk(authID, values))
}

// ---- inventions ----

func apiInvention(inventionID int) Obj {
	return ReadRecord(apiInventionsCategory, inventionID)
}

func apiAllInventions() []Obj {
	return IterRecords(apiInventionsCategory)
}

func apiSaveInvention(row Obj) {
	WriteRecord(apiInventionsCategory, AsInt(row["InventionId"], 0), row)
}

func apiInvTags(row Obj) []Obj {
	out := []Obj{}
	arr := AsArr(row["Tags"])
	if arr == nil {
		return out
	}
	for _, t := range arr {
		if o, ok := t.(Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

func apiTagNames(row Obj) []string {
	tags := apiInvTags(row)
	auto := []string{}
	custom := []string{}
	for _, tag := range tags {
		if AsInt(tag["Type"], 0) == 2 {
			auto = append(auto, PyStr(tag["Tag"]))
		} else {
			custom = append(custom, PyStr(tag["Tag"]))
		}
	}
	return append(auto, custom...)
}

func apiLegacyVersion(row Obj) Obj {
	version := AsObj(row["Version"])
	if version == nil {
		version = Obj{}
	}
	return Obj{
		"InventionId":             AsInt(row["InventionId"], 0),
		"ReplicationId":           api2StrOrEmpty(row["ReplicationId"]),
		"VersionNumber":           AsInt(version["VersionNumber"], AsInt(row["CurrentVersionNumber"], 1)),
		"BlobName":                api2StrOrEmpty(version["BlobName"]),
		"BlobHash":                api2StrOrNil(version["BlobHash"]),
		"InstantiationCost":       AsInt(version["InstantiationCost"], 0),
		"LightsCost":              AsInt(version["LightsCost"], 0),
		"ChipsCost":               AsInt(version["ChipsCost"], 0),
		"CloudVariablesCost":      AsInt(version["CloudVariablesCost"], 0),
		"AICost":                  AsInt(version["AICost"], 0),
		"HasBetaContent":          Truthy(version["HasBetaContent"]),
		"ReferencedInventions":    api2IntListFromAny(version["ReferencedInventions"]),
		"ReferencedUnityAssetIds": api2StrListFromAny(version["ReferencedUnityAssetIds"]),
	}
}

func apiFlatVersion(row Obj) Obj {
	version := apiLegacyVersion(row)
	createdAt := ""
	if v := version["CreatedAt"]; Truthy(v) {
		createdAt = AsStr(v)
	} else if v := row["CreatedAt"]; Truthy(v) {
		createdAt = AsStr(v)
	}
	return Obj{
		"InventionId":             version["InventionId"],
		"ReplicationId":           version["ReplicationId"],
		"VersionNumber":           version["VersionNumber"],
		"HasBetaContent":          version["HasBetaContent"],
		"InstantiationCost":       version["InstantiationCost"],
		"LightsCost":              version["LightsCost"],
		"ChipsCost":               version["ChipsCost"],
		"CloudVariablesCost":      version["CloudVariablesCost"],
		"BlobName":                version["BlobName"],
		"BlobHash":                version["BlobHash"],
		"CreatedAt":               createdAt,
		"UgcAccessibility":        nil,
		"ReferencedInventions":    version["ReferencedInventions"],
		"ReferencedUnityAssetIds": version["ReferencedUnityAssetIds"],
	}
}

func apiBaseInvention(row Obj) Obj {
	return Obj{
		"InventionId":              AsInt(row["InventionId"], 0),
		"ReplicationId":            api2StrOrEmpty(row["ReplicationId"]),
		"CreatorPlayerId":          AsInt(row["CreatorPlayerId"], 0),
		"Name":                     api2StrOrEmpty(row["Name"]),
		"Description":              api2StrOrEmpty(row["Description"]),
		"ImageName":                api2StrOrEmpty(row["ImageName"]),
		"CurrentVersionNumber":     AsInt(row["CurrentVersionNumber"], 1),
		"Accessibility":            AsInt(row["Accessibility"], 0),
		"IsPublished":              Truthy(row["IsPublished"]),
		"IsFeatured":               Truthy(row["IsFeatured"]),
		"ModifiedAt":               api2StrOrEmpty(row["ModifiedAt"]),
		"CreatedAt":                api2StrOrEmpty(row["CreatedAt"]),
		"FirstPublishedAt":         api2StrOrNil(row["FirstPublishedAt"]),
		"CreationRoomId":           AsInt(row["CreationRoomId"], 0),
		"NumPlayersHaveUsedInRoom": AsInt(row["NumPlayersHaveUsedInRoom"], 0),
		"NumDownloads":             AsInt(row["NumDownloads"], 0),
		"CheerCount":               AsInt(row["CheerCount"], 0),
		"CreatorPermission":        AsInt(row["CreatorPermission"], 255),
		"GeneralPermission":        AsInt(row["GeneralPermission"], 20),
		"IsAGInvention":            Truthy(row["IsAGInvention"]),
		"IsCertifiedInvention":     Truthy(row["IsCertifiedInvention"]),
		"Price":                    AsInt(row["Price"], 0),
		"AllowTrial":               Truthy(row["AllowTrial"]),
		"HideFromPlayer":           Truthy(row["HideFromPlayer"]),
		"ReferencedInventions":     api2IntListFromAny(row["ReferencedInventions"]),
	}
}

func api2InvTagProjections(tags []Obj) []any {
	out := []any{}
	for _, tag := range tags {
		out = append(out, Obj{"Tag": api2StrOrEmpty(tag["Tag"]), "Type": AsInt(tag["Type"], 0)})
	}
	return out
}

func apiLegacyInvention(row Obj) Obj {
	result := apiBaseInvention(row)
	result["CurrentVersion"] = apiLegacyVersion(row)
	result["UgcVersion"] = AsInt(row["UgcVersion"], 1)
	result["LongDescription"] = api2StrOrEmpty(row["LongDescription"])
	if s, ok := row["DisplayMetadataJson"].(string); ok {
		result["DisplayMetadataJson"] = s
	} else {
		result["DisplayMetadataJson"] = ""
	}
	if val, ok := api2IsPyInt(row["ConvertedFromInventionId"]); ok {
		result["ConvertedFromInventionId"] = val
	}
	if arr := AsArr(row["ReferencedUnityAssetIds"]); arr != nil {
		result["ReferencedUnityAssetIds"] = api2StrListFromAny(row["ReferencedUnityAssetIds"])
	}
	if tags := apiInvTags(row); len(tags) > 0 {
		result["Tags"] = api2InvTagProjections(tags)
	}
	return result
}

func apiFlatInvention(row Obj) Obj {
	base := apiBaseInvention(row)
	return Obj{
		"InventionId":              base["InventionId"],
		"ReplicationId":            base["ReplicationId"],
		"CreatorPlayerId":          base["CreatorPlayerId"],
		"Name":                     base["Name"],
		"Description":              base["Description"],
		"ImageName":                base["ImageName"],
		"UgcVersion":               AsInt(row["UgcVersion"], 1),
		"CurrentVersionNumber":     base["CurrentVersionNumber"],
		"LatestVersionNumber":      AsInt(row["LatestVersionNumber"], AsInt(base["CurrentVersionNumber"], 0)),
		"Accessibility":            base["Accessibility"],
		"ForceCannotPublish":       Truthy(row["ForceCannotPublish"]),
		"ModifiedAt":               base["ModifiedAt"],
		"CreatedAt":                base["CreatedAt"],
		"FirstPublishedAt":         base["FirstPublishedAt"],
		"CreationRoomId":           api2PyIntOrNil(row["CreationRoomId"]),
		"NumPlayersHaveUsedInRoom": base["NumPlayersHaveUsedInRoom"],
		"NumDownloads":             base["NumDownloads"],
		"CheerCount":               base["CheerCount"],
		"CreatorPermission":        base["CreatorPermission"],
		"GeneralPermission":        base["GeneralPermission"],
		"IsAGInvention":            base["IsAGInvention"],
		"IsCertifiedInvention":     base["IsCertifiedInvention"],
		"IsRecRoomApproved":        Truthy(row["IsRecRoomApproved"]),
		"AllowTrial":               base["AllowTrial"],
		"Price":                    api2PyIntOrNil(row["Price"]),
		"HideFromPlayer":           base["HideFromPlayer"],
		"DisplayMetadataJson":      api2StrOrNil(row["DisplayMetadataJson"]),
	}
}

func apiFpInvention(row Obj) Obj {
	result := apiFlatInvention(row)
	result["IsPublished"] = Truthy(row["IsPublished"])
	result["IsFeatured"] = Truthy(row["IsFeatured"])
	result["CurrentVersion"] = apiLegacyVersion(row)
	result["ReferencedInventions"] = api2IntListFromAny(row["ReferencedInventions"])
	if s, ok := row["LongDescription"].(string); ok {
		result["LongDescription"] = s
	}
	if val, ok := api2IsPyInt(row["ConvertedFromInventionId"]); ok {
		result["ConvertedFromInventionId"] = val
	}
	if tags := apiInvTags(row); len(tags) > 0 {
		result["Tags"] = api2InvTagProjections(tags)
	}
	return result
}

func apiLegacyEnvelope(row Obj) Obj {
	return Obj{
		"Status":           0,
		"Invention":        apiLegacyInvention(row),
		"InventionVersion": apiLegacyVersion(row),
	}
}

func apiE9Data(row Obj, tagResult int) Obj {
	return Obj{
		"Status":           0,
		"Invention":        apiFlatInvention(row),
		"InventionVersion": apiFlatVersion(row),
		"TagsResponse":     Obj{"Result": tagResult, "Tags": apiTagNames(row)},
	}
}

func apiInvError(c *Ctx, message string, status int) {
	c.JSON(status, Obj{"error": message})
}

func apiInvNameValid(name string) bool { return apiInvNameRE.MatchString(name) }

func apiInvDescriptionValid(description string) bool { return api2RuneLen(description) <= 512 }

func apiNormalizeTags(values any) ([]string, bool) {
	if values == nil {
		return []string{}, true
	}
	arr, ok := values.([]any)
	if !ok {
		return nil, false
	}
	result := []string{}
	for _, value := range arr {
		tag := Casefold(strings.TrimLeft(strings.TrimSpace(PyStr(value)), "#"))
		if !apiInvTagRE.MatchString(tag) {
			return nil, false
		}
		result = append(result, tag)
	}
	return result, true
}

func apiApplyTags(row Obj, auto []string, custom []string) {
	tags := []any{}
	for _, t := range auto {
		tags = append(tags, Obj{"Tag": t, "Type": 2})
	}
	for _, t := range custom {
		tags = append(tags, Obj{"Tag": t, "Type": 0})
	}
	row["Tags"] = tags
}

func apiPermissionValue(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	if _, isBool := value.(bool); isBool {
		return 0, false
	}
	switch t := value.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	}
	text := strings.TrimSpace(PyStr(value))
	if n, ok := api2ParseInt(text); ok {
		return n, true
	}
	key := Casefold(apiPermissionCleanRE.ReplaceAllString(text, ""))
	if v, ok := apiInventionPermValues[key]; ok {
		return v, true
	}
	return 0, false
}

func apiPriceValue(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	if _, isBool := value.(bool); isBool {
		return 0, false
	}
	return api2ParseInt(value)
}

func apiViewerId(c *Ctx) (int, bool) {
	viewer, viewerOK, _, _ := api2Caller(c)
	return viewer, viewerOK
}

func apiInventionVisible(row Obj, viewer int, viewerOK bool) bool {
	if Truthy(row["IsPublished"]) {
		return true
	}
	return viewerOK && viewer == AsInt(row["CreatorPlayerId"], 0)
}

func apiOwnedInventionIds(accountID int) map[int]string {
	result := map[int]string{}
	if rec := ReadRecord(apiInventionPurchasesCat, accountID); rec != nil {
		if owned, ok := rec["owned"].(Obj); ok {
			for k, v := range owned {
				if _, pok := api2ParseInt(k); pok {
					result[AsInt(k, 0)] = PyStr(v)
				}
			}
		}
	}
	for _, legacy := range IterRecords("econ_invention_ownership") {
		if legacy == nil || AsInt(legacy["AccountId"], 0) != accountID {
			continue
		}
		inventionID := AsInt(legacy["InventionId"], 0)
		if inventionID != 0 {
			if _, exists := result[inventionID]; !exists {
				result[inventionID] = api2StrOrEmpty(legacy["PurchasedAt"])
			}
		}
	}
	return result
}

func apiGiveInvention(accountID int, inventionID int, when string) {
	rec := ReadRecord(apiInventionPurchasesCat, accountID)
	if rec == nil {
		rec = Obj{}
	}
	owned := Obj{}
	if existing, ok := rec["owned"].(Obj); ok {
		for k, v := range existing {
			owned[k] = v
		}
	}
	if when == "" {
		when = api2NowIso()
	}
	owned[strconv.Itoa(inventionID)] = when
	WriteRecord(apiInventionPurchasesCat, accountID, Obj{"AccountId": accountID, "owned": owned})
}

func apiInventionCheers(accountID int) map[int]bool {
	out := map[int]bool{}
	rec := ReadRecord(apiInventionCheersCategory, accountID)
	if rec == nil {
		return out
	}
	arr := AsArr(rec["cheered"])
	if arr == nil {
		return out
	}
	for _, v := range arr {
		if _, ok := api2ParseInt(v); ok {
			out[AsInt(v, 0)] = true
		}
	}
	return out
}

func apiSaveInventionCheers(accountID int, cheered map[int]bool) {
	keys := make([]int, 0, len(cheered))
	for k := range cheered {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	arr := []any{}
	for _, k := range keys {
		arr = append(arr, k)
	}
	WriteRecord(apiInventionCheersCategory, accountID, Obj{"AccountId": accountID, "cheered": arr})
}

func apiResyncInventionCheers(inventionID int) {
	count := 0
	for _, record := range IterRecords(apiInventionCheersCategory) {
		found := false
		if arr := AsArr(record["cheered"]); arr != nil {
			for _, v := range arr {
				if _, ok := api2ParseInt(v); ok && AsInt(v, 0) == inventionID {
					found = true
				}
			}
		}
		if found {
			count++
		}
	}
	row := apiInvention(inventionID)
	if row != nil {
		row["CheerCount"] = count
		apiSaveInvention(row)
	}
}

func apiInventionRows(c *Ctx, publishedOnly bool) []Obj {
	viewer, viewerOK := apiViewerId(c)
	rows := []Obj{}
	for _, row := range apiAllInventions() {
		if publishedOnly && !Truthy(row["IsPublished"]) {
			continue
		}
		if !publishedOnly && !apiInventionVisible(row, viewer, viewerOK) {
			continue
		}
		if publishedOnly {
			owner := AsInt(row["CreatorPlayerId"], 0)
			if (!viewerOK || owner != viewer) && Truthy(row["HideFromPlayer"]) {
				continue
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func apiPaginate(rows []Obj, c *Ctx, defaultTake int) []Obj {
	return api2SliceObjs(rows, api2Skip(c), api2Take(c, defaultTake))
}

func apiNewInvention(authID int, body Obj, flat bool) Obj {
	stamp := api2NowIso()
	inventionID := NextNumericID1(apiInventionsCategory)
	version := Obj{
		"InventionId":        inventionID,
		"VersionNumber":      1,
		"BlobName":           api2StrOrEmpty(body["inventionDataFilename"]),
		"BlobHash":           nil,
		"CreatedAt":          stamp,
		"InstantiationCost":  AsInt(body["instantiationCost"], 0),
		"LightsCost":         AsInt(body["lightsCost"], 0),
		"ChipsCost":          AsInt(body["chipsCost"], 0),
		"CloudVariablesCost": AsInt(body["cloudVariablesCost"], 0),
		"AICost":             AsInt(body["aiCost"], 0),
	}
	if flat {
		version["HasBetaContent"] = Truthy(body["hasBetaContent"])
		version["ReferencedUnityAssetIds"] = api2StrListFromAny(body["referencedUnityAssetIds"])
	}
	name := "Untitled"
	if Truthy(body["Name"]) {
		name = AsStr(body["Name"])
	} else if Truthy(body["name"]) {
		name = AsStr(body["name"])
	}
	description := "No description yet"
	if Truthy(body["Description"]) {
		description = AsStr(body["Description"])
	} else if Truthy(body["description"]) {
		description = AsStr(body["description"])
	}
	imageName := ""
	if Truthy(body["imageName"]) {
		imageName = AsStr(body["imageName"])
	} else if Truthy(body["ImageName"]) {
		imageName = AsStr(body["ImageName"])
	}
	ugcVersion := 1
	if flat {
		ugcVersion = AsInt(body["ugcVersion"], 1)
	}
	var converted any
	if flat {
		converted = api2ParseIntOrNil(body["convertedFromInventionId"])
	}
	replicationID := fmt.Sprintf("inv-%d", inventionID)
	if Truthy(body["replicationId"]) {
		replicationID = AsStr(body["replicationId"])
	}
	return Obj{
		"InventionId":              inventionID,
		"ReplicationId":            replicationID,
		"CreatorPlayerId":          authID,
		"CreatorAccountId":         authID,
		"Name":                     name,
		"Description":              description,
		"LongDescription":          api2StrOrEmpty(body["longDescription"]),
		"ImageName":                imageName,
		"UgcVersion":               ugcVersion,
		"CurrentVersionNumber":     1,
		"LatestVersionNumber":      1,
		"Version":                  version,
		"Accessibility":            0,
		"IsPublished":              false,
		"IsFeatured":               false,
		"ModifiedAt":               stamp,
		"CreatedAt":                stamp,
		"FirstPublishedAt":         nil,
		"CreationRoomId":           api2ParseIntOrNil(body["creationRoomId"]),
		"NumPlayersHaveUsedInRoom": 0,
		"NumDownloads":             0,
		"CheerCount":               0,
		"CreatorPermission":        255,
		"GeneralPermission":        20,
		"IsAGInvention":            false,
		"IsCertifiedInvention":     false,
		"IsRecRoomApproved":        false,
		"AllowTrial":               false,
		"Price":                    nil,
		"HideFromPlayer":           false,
		"ForceCannotPublish":       false,
		"DisplayMetadataJson":      api2StrOrNil(body["displayMetadataJson"]),
		"ConvertedFromInventionId": converted,
		"ReferencedInventions":     api2IntListFromAny(body["referencedInventions"]),
		"Tags":                     []any{},
	}
}

func apiBatchInventions(c *Ctx, ids []int) []any {
	viewer, viewerOK := apiViewerId(c)
	result := []any{}
	for _, inventionID := range ids {
		row := apiInvention(inventionID)
		if row == nil || !apiInventionVisible(row, viewer, viewerOK) {
			continue
		}
		result = append(result, apiFpInvention(row))
	}
	return result
}

func apiHGetApiInventionsV1(c *Ctx) {
	inventionID, pok := api2ParseInt(c.Query("inventionId"))
	if !pok {
		apiInvError(c, "Missing inventionId", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	c.OK(apiLegacyInvention(row))
}

func apiHGetApiInventionsV1Tagfilters(c *Ctx) {
	counts := map[string]int{}
	for _, row := range apiAllInventions() {
		if !Truthy(row["IsPublished"]) {
			continue
		}
		for _, tag := range apiTagNames(row) {
			counts[tag]++
		}
	}
	ordered := make([]string, 0, len(counts))
	for name := range counts {
		ordered = append(ordered, name)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if counts[ordered[i]] != counts[ordered[j]] {
			return counts[ordered[i]] > counts[ordered[j]]
		}
		return ordered[i] < ordered[j]
	})
	toAny := func(names []string) []any {
		out := []any{}
		for _, n := range names {
			out = append(out, n)
		}
		return out
	}
	pinned := ordered
	if len(pinned) > 5 {
		pinned = pinned[:5]
	}
	popular := ordered
	if len(popular) > 20 {
		popular = popular[:20]
	}
	c.OK(Obj{"PinnedFilters": toAny(pinned), "PopularFilters": toAny(popular), "TrendingFilters": nil})
}

func apiHGetApiInventionsV2Batch(c *Ctx) {
	c.OK(apiBatchInventions(c, api2IdsFromValues(c.QueryAll("id"))))
}

func apiHPostApiInventionsV2Batch(c *Ctx) {
	fields := api2FormFields(c)
	ids := api2IdsFromValues(fields["id"])
	ids = append(ids, api2IdsFromValues(c.QueryAll("id"))...)
	c.OK(apiBatchInventions(c, ids))
}

func apiHGetApiInventionsV1Fulllineageowner(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	ids := api2IdsFromValues(c.QueryAll("id"))
	owned := apiOwnedInventionIds(authID)
	for _, inventionID := range ids {
		row := apiInvention(inventionID)
		if row == nil {
			c.OK(false)
			return
		}
		if AsInt(row["CreatorPlayerId"], 0) != authID {
			if _, has := owned[inventionID]; !has {
				c.OK(false)
				return
			}
		}
	}
	c.OK(true)
}

func apiHGetApiInventionsV1Room(c *Ctx) {
	room, pok := api2ParseInt(c.Query("id"))
	if !pok {
		apiInvError(c, "Missing id", 400)
		return
	}
	viewer, viewerOK := apiViewerId(c)
	rows := []Obj{}
	for _, row := range apiInventionRows(c, true) {
		if AsInt(row["CreationRoomId"], 0) == room && (apiInventionVisible(row, viewer, viewerOK) || !viewerOK) {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return api2ModifiedKey(rows[i]) > api2ModifiedKey(rows[j])
	})
	out := []any{}
	for _, row := range apiPaginate(rows, c, 100) {
		out = append(out, apiLegacyInvention(row))
	}
	c.OK(out)
}

func apiHGetApiInventionsV1PersonaldetailsByInventionId(c *Ctx) {
	inventionID, pok := api2ParseInt(c.Param("inventionId"))
	viewer, viewerOK := apiViewerId(c)
	cheered := map[int]bool{}
	if viewerOK {
		cheered = apiInventionCheers(viewer)
	}
	c.OK(Obj{"IsCheering": pok && cheered[inventionID]})
}

func apiHGetApiInventionsV1Version(c *Ctx) {
	inventionID, idOK := api2ParseInt(c.Query("inventionId"))
	versionNumber, verOK := api2ParseInt(c.Query("version"))
	if !idOK || !verOK {
		apiInvError(c, "Missing inventionId or version", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	version := apiLegacyVersion(row)
	if versionNumber != 0 && versionNumber != AsInt(version["VersionNumber"], 0) {
		c.Empty(404)
		return
	}
	c.OK(version)
}

func apiUpdateInvention(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	inventionID, pok := api2ParseInt(c.Query("inventionId"))
	if !pok {
		apiInvError(c, "Missing inventionId", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiInvError(c, "Not the creator", 403)
		return
	}
	if name := c.Query("name"); name != "" {
		if !apiInvNameValid(name) {
			apiInvError(c, "Invalid name", 400)
			return
		}
		row["Name"] = name
	}
	if c.HasQuery("description") {
		description := c.Query("description")
		if !apiInvDescriptionValid(description) {
			apiInvError(c, "Invalid description", 400)
			return
		}
		row["Description"] = description
	}
	if imageName := c.Query("imageName"); imageName != "" {
		row["ImageName"] = imageName
	}
	if allowTrial := c.Query("allowTrial"); allowTrial != "" {
		row["AllowTrial"] = api2AsBool(allowTrial)
	}
	if perm, pok := apiPermissionValue(c.Query("permission")); pok {
		row["GeneralPermission"] = perm
	}
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	c.OK(apiLegacyEnvelope(row))
}

func apiHGetApiInventionsV1Update(c *Ctx) {
	apiUpdateInvention(c)
}

func apiHPostApiInventionsV1Update(c *Ctx) {
	apiUpdateInvention(c)
}

func apiHGetApiInventionsV3Publish(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	inventionID, pok := api2ParseInt(c.Query("inventionId"))
	if !pok {
		apiInvError(c, "Missing inventionId", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiInvError(c, "Not the creator", 403)
		return
	}
	price := 0
	if n, pok := apiPriceValue(c.Query("price")); pok {
		price = n
	}
	if price > apiMaxInventionPrice {
		apiInvError(c, "Price too high", 400)
		return
	}
	if price > 0 && !IsPlus(authClaims) {
		apiInvError(c, "Plus required", 403)
		return
	}
	perm, permOK := apiPermissionValue(c.Query("permissionLevel"))
	if permOK {
		row["GeneralPermission"] = perm
	} else {
		row["GeneralPermission"] = 20
	}
	row["Price"] = price
	row["IsPublished"] = true
	row["Accessibility"] = 1
	if row["FirstPublishedAt"] == nil {
		row["FirstPublishedAt"] = api2NowIso()
	}
	row["ModifiedAt"] = row["FirstPublishedAt"]
	apiSaveInvention(row)
	c.OK(apiLegacyEnvelope(row))
}

func apiHPostApiInventionsV1Updateprice(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	inventionID, idOK := api2ParseInt(body["InventionId"])
	price, priceOK := apiPriceValue(body["Price"])
	if !idOK || !priceOK || price < 0 || price > apiMaxInventionPrice {
		apiInvError(c, "Invalid price", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiInvError(c, "Not the creator", 403)
		return
	}
	if price > 0 && !IsPlus(authClaims) {
		apiInvError(c, "Plus required", 403)
		return
	}
	row["Price"] = price
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	c.OK(apiLegacyEnvelope(row))
}

func apiHPostApiInventionsV1Settags(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok {
		apiInvError(c, "Missing InventionId", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiInvError(c, "Not the creator", 403)
		return
	}
	auto, autoOK := apiNormalizeTags(body["AutoTags"])
	custom, customOK := apiNormalizeTags(body["CustomTags"])
	if !autoOK || !customOK {
		apiInvError(c, "Invalid tag", 400)
		return
	}
	apiApplyTags(row, auto, custom)
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	c.OK(Obj{"Result": 0, "Tags": apiTagNames(row)})
}

func apiHGetApiInventionsV1Details(c *Ctx) {
	inventionID, pok := api2ParseInt(c.Query("inventionId"))
	if !pok {
		apiInvError(c, "Missing inventionId", 400)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		c.Empty(404)
		return
	}
	tags := []any{}
	for _, tag := range apiInvTags(row) {
		tags = append(tags, Obj{"Tag": api2StrOrEmpty(tag["Tag"]), "Type": AsInt(tag["Type"], 0)})
	}
	c.OK(Obj{"Tags": tags})
}

func apiHGetApiInventionsV1Toptoday(c *Ctx) {
	cutoff := float64(time.Now().UnixNano())/1e9 - 86400
	counts := map[int]int{}
	for _, record := range IterRecords(apiInventionPurchasesCat) {
		if record == nil {
			continue
		}
		owned, isObj := record["owned"].(Obj)
		if !isObj {
			continue
		}
		for key, when := range owned {
			inventionID, pok := api2ParseInt(key)
			if !pok {
				continue
			}
			t, ok := ParseISO(PyStr(when))
			if !ok {
				continue
			}
			if float64(t.UnixNano())/1e9 >= cutoff {
				counts[inventionID]++
			}
		}
	}
	rows := []Obj{}
	for _, row := range apiInventionRows(c, true) {
		if _, has := counts[AsInt(row["InventionId"], 0)]; has {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ci := counts[AsInt(rows[i]["InventionId"], 0)]
		cj := counts[AsInt(rows[j]["InventionId"], 0)]
		if ci != cj {
			return ci > cj
		}
		return api2CreatedKey(rows[i]) < api2CreatedKey(rows[j])
	})
	out := []any{}
	for _, row := range apiPaginate(rows, c, 50) {
		out = append(out, apiLegacyInvention(row))
	}
	c.OK(out)
}

func apiHGetApiInventionsV1Featured(c *Ctx) {
	rows := []Obj{}
	for _, row := range apiInventionRows(c, true) {
		if Truthy(row["IsFeatured"]) {
			rows = append(rows, row)
		}
	}
	api2SortCreatedDesc(rows)
	out := []any{}
	for _, row := range apiPaginate(rows, c, 50) {
		out = append(out, apiLegacyInvention(row))
	}
	c.OK(out)
}

func apiHGetApiInventionsV1Featureddormskins(c *Ctx) {
	c.OK([]any{})
}

func apiHGetApiInventionsV1Fromcreators(c *Ctx) {
	creators := map[int]bool{}
	for _, id := range api2IdsFromValues(c.QueryAll("id")) {
		creators[id] = true
	}
	if len(creators) == 0 {
		c.OK([]any{})
		return
	}
	rows := []Obj{}
	for _, row := range apiInventionRows(c, true) {
		if creators[AsInt(row["CreatorPlayerId"], 0)] {
			rows = append(rows, row)
		}
	}
	api2SortCreatedDesc(rows)
	out := []any{}
	for _, row := range apiPaginate(rows, c, 100) {
		out = append(out, apiFpInvention(row))
	}
	c.OK(out)
}

func apiHGetApiInventionsV2Search(c *Ctx) {
	value := c.Query("value")
	creators := map[int]bool{}
	terms := []string{}
	for _, term := range strings.Fields(value) {
		if strings.HasPrefix(term, "@") {
			var account Obj
			for _, row := range IterRecords("accounts") {
				if Casefold(api2StrOrEmpty(row["username"])) == Casefold(term[1:]) {
					account = row
					break
				}
			}
			if account == nil {
				c.OK([]any{})
				return
			}
			creators[AsInt(account["accountId"], 0)] = true
		} else {
			terms = append(terms, Casefold(term))
		}
	}
	rows := apiInventionRows(c, true)
	if len(creators) > 0 {
		filtered := []Obj{}
		for _, row := range rows {
			if creators[AsInt(row["CreatorPlayerId"], 0)] {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	for _, term := range terms {
		filtered := []Obj{}
		for _, row := range rows {
			if strings.Contains(Casefold(api2StrOrEmpty(row["Name"])), term) ||
				strings.Contains(Casefold(api2StrOrEmpty(row["Description"])), term) {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	api2SortCreatedDesc(rows)
	out := []any{}
	for _, row := range apiPaginate(rows, c, 100) {
		out = append(out, apiLegacyInvention(row))
	}
	c.OK(out)
}

func apiHGetApiInventionsV2Mine(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	owned := apiOwnedInventionIds(authID)
	rows := []Obj{}
	for _, row := range apiAllInventions() {
		if AsInt(row["CreatorPlayerId"], 0) == authID {
			rows = append(rows, row)
			continue
		}
		if _, has := owned[AsInt(row["InventionId"], 0)]; has {
			rows = append(rows, row)
		}
	}
	api2SortCreatedDesc(rows)
	out := []any{}
	for _, row := range rows {
		out = append(out, apiFpInvention(row))
	}
	c.OK(out)
}

func apiSetInventionCheer(authID int, body Obj) bool {
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok || apiInvention(inventionID) == nil {
		return false
	}
	cheered := apiInventionCheers(authID)
	if api2AsBool(body["Cheer"]) {
		cheered[inventionID] = true
	} else {
		delete(cheered, inventionID)
	}
	apiSaveInventionCheers(authID, cheered)
	apiResyncInventionCheers(inventionID)
	return true
}

func apiHPostApiInventionsV1Cheer(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	if !apiSetInventionCheer(authID, body) {
		api2LowerEnvelope(c, 404, false, "No such invention")
		return
	}
	api2LowerEnvelope(c, 200, true, "")
}

func apiHPostApiInventionsV2Cheer(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		apiEv(c, false, "Unauthorized", 401)
		return
	}
	body := api2JsonObject(c)
	if !apiSetInventionCheer(authID, body) {
		apiEv(c, false, "No such invention", 200)
		return
	}
	apiEv(c, true, nil, 200)
}

func apiHPostApiInventionsV6Save(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}
	body := api2JsonObject(c)
	if !Truthy(body["inventionDataFilename"]) {
		apiInvError(c, "Missing inventionDataFilename", 400)
		return
	}
	name := api2StrOrDefault(body["name"], "Untitled")
	if name == "" {
		name = "Untitled"
	}
	description := api2StrOrDefault(body["description"], "No description yet")
	if description == "" {
		description = "No description yet"
	}
	if !apiInvNameValid(name) || !apiInvDescriptionValid(description) {
		apiInvError(c, "Invalid name or description", 400)
		return
	}
	row := apiNewInvention(authID, body, false)
	row["Name"] = name
	row["Description"] = description
	apiSaveInvention(row)
	c.OK(apiLegacyEnvelope(row))
}

func apiHPostApiInventionsV9Save(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		apiE9(c, nil, false, "Unauthorized", 401)
		return
	}
	body := api2JsonObject(c)
	if !Truthy(body["inventionDataFilename"]) {
		apiE9(c, nil, false, "Missing inventionDataFilename", 200)
		return
	}
	name := api2StrOrDefault(body["name"], "Untitled")
	if name == "" {
		name = "Untitled"
	}
	description := api2StrOrDefault(body["description"], "No description yet")
	if description == "" {
		description = "No description yet"
	}
	if !apiInvNameValid(name) || !apiInvDescriptionValid(description) {
		apiE9(c, nil, false, "Invalid name or description", 200)
		return
	}
	row := apiNewInvention(authID, body, true)
	row["Name"] = name
	row["Description"] = description
	tagResult := 0
	if tagsRequest, isObj := body["tagsRequest"].(Obj); isObj {
		auto, autoOK := apiNormalizeTags(tagsRequest["AutoTags"])
		custom, customOK := apiNormalizeTags(tagsRequest["CustomTags"])
		if !autoOK || !customOK {
			tagResult = 1
		} else {
			apiApplyTags(row, auto, custom)
		}
	}
	apiSaveInvention(row)
	apiE9(c, apiE9Data(row, tagResult), true, nil, 200)
}

func apiInventionEdit(c *Ctx, body Obj, nameRequired bool, permissionDefault int, hasPermissionDefault bool) {
	authID, _, ok := c.Auth()
	if !ok {
		apiE9(c, nil, false, "Unauthorized", 401)
		return
	}
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok {
		apiE9(c, nil, false, "Missing InventionId", 200)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		apiE9(c, nil, false, "No such invention", 200)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiE9(c, nil, false, "Not the creator", 200)
		return
	}
	tagResult := 0
	if nameVal, present := body["Name"]; present {
		if nameVal == nil {
			if nameRequired {
				apiE9(c, nil, false, "Invalid name", 200)
				return
			}
		} else if s, isStr := nameVal.(string); !isStr || !apiInvNameValid(s) {
			apiE9(c, nil, false, "Invalid name", 200)
			return
		} else if s != "" {
			row["Name"] = s
		} else if nameRequired {
			apiE9(c, nil, false, "Invalid name", 200)
			return
		}
	}
	if descVal, present := body["Description"]; present {
		if descVal != nil {
			s, isStr := descVal.(string)
			if !isStr || !apiInvDescriptionValid(s) {
				apiE9(c, nil, false, "Invalid description", 200)
				return
			}
			row["Description"] = s
		} else {
			row["Description"] = ""
		}
	}
	if longVal, present := body["LongDescription"]; present {
		if longVal != nil {
			row["LongDescription"] = PyStr(longVal)
		} else {
			row["LongDescription"] = ""
		}
	}
	if imgVal, present := body["ImageName"]; present {
		if imgVal == nil || imgVal == "" {
			row["ImageName"] = ""
		} else if s, isStr := imgVal.(string); isStr {
			row["ImageName"] = s
		}
	}
	if permVal, present := body["Permission"]; present {
		if perm, pok := apiPermissionValue(permVal); pok {
			row["GeneralPermission"] = perm
		} else if hasPermissionDefault {
			row["GeneralPermission"] = permissionDefault
		}
	}
	if atVal, present := body["AllowTrial"]; present && atVal != nil {
		row["AllowTrial"] = api2AsBool(atVal)
	}
	if tagsRequest, isObj := body["TagsRequest"].(Obj); isObj {
		auto, autoOK := apiNormalizeTags(tagsRequest["AutoTags"])
		custom, customOK := apiNormalizeTags(tagsRequest["CustomTags"])
		if !autoOK || !customOK {
			tagResult = 1
		} else {
			apiApplyTags(row, auto, custom)
		}
	}
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	apiE9(c, apiE9Data(row, tagResult), true, nil, 200)
}

func apiHPutApiInventionsV2Metadata(c *Ctx) {
	apiInventionEdit(c, api2JsonObject(c), true, 0, false)
}

func apiHPostApiInventionsV2Update(c *Ctx) {
	apiInventionEdit(c, api2JsonObject(c), false, 0, false)
}

func apiHPostApiInventionsV4Publish(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		apiE9(c, nil, false, "Unauthorized", 401)
		return
	}
	body := api2JsonObject(c)
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok {
		apiE9(c, nil, false, "Missing InventionId", 200)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		apiE9(c, nil, false, "No such invention", 200)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiE9(c, nil, false, "Not the creator", 200)
		return
	}
	price, priceOK := apiPriceValue(body["Price"])
	if priceOK && price > apiMaxInventionPrice {
		apiE9(c, nil, false, "Price too high", 200)
		return
	}
	if priceOK && price > 0 && !IsPlus(authClaims) {
		apiE9(c, nil, false, "Plus required", 200)
		return
	}
	perm, permOK := apiPermissionValue(body["Permission"])
	if permOK {
		row["GeneralPermission"] = perm
	} else {
		row["GeneralPermission"] = 20
	}
	if accVal, present := body["Accessibility"]; present && accVal != nil {
		row["Accessibility"] = AsInt(accVal, 0)
	} else if api2EqZero(row["Accessibility"]) {
		row["Accessibility"] = 1
	}
	if priceOK && price >= 0 {
		row["Price"] = price
	}
	row["IsPublished"] = true
	if row["FirstPublishedAt"] == nil {
		row["FirstPublishedAt"] = api2NowIso()
	}
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	apiE9(c, apiE9Data(row, 0), true, nil, 200)
}

func apiHPostApiInventionsV2Unpublish(c *Ctx) {
	authID, _, ok := c.Auth()
	if !ok {
		apiE9(c, nil, false, "Unauthorized", 401)
		return
	}
	body := api2JsonObject(c)
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok {
		apiE9(c, nil, false, "Missing InventionId", 200)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		apiE9(c, nil, false, "No such invention", 200)
		return
	}
	if AsInt(row["CreatorPlayerId"], 0) != authID {
		apiE9(c, nil, false, "Not the creator", 200)
		return
	}
	row["IsPublished"] = false
	row["Accessibility"] = 0
	row["ModifiedAt"] = api2NowIso()
	apiSaveInvention(row)
	apiE9(c, apiE9Data(row, 0), true, nil, 200)
}

func apiHPostApiInventionsV2Delete(c *Ctx) {
	authID, authClaims, ok := c.Auth()
	if !ok {
		apiEv(c, false, "Unauthorized", 401)
		return
	}
	body := api2JsonObject(c)
	inventionID, pok := api2ParseInt(body["InventionId"])
	if !pok {
		apiEv(c, false, "Missing InventionId", 200)
		return
	}
	row := apiInvention(inventionID)
	if row == nil {
		apiEv(c, false, "No such invention", 200)
		return
	}
	staff := api2Staff(authClaims)
	if AsInt(row["CreatorPlayerId"], 0) != authID && !staff {
		apiEv(c, false, "Not the creator", 200)
		return
	}
	if staff && AsInt(row["CreatorPlayerId"], 0) != authID {
		audit := ReadRecord(apiInventionAuditCategory, inventionID)
		if audit == nil {
			audit = Obj{}
		}
		entries := []any{}
		if arr := AsArr(audit["entries"]); arr != nil {
			entries = append(entries, arr...)
		}
		entries = append(entries, Obj{"AccountId": authID, "At": api2NowIso()})
		WriteRecord(apiInventionAuditCategory, inventionID, Obj{"InventionId": inventionID, "entries": entries})
		Notify("InventionTakedown", []int{authID}, Obj{"InventionId": inventionID})
	}
	DeleteRecord(apiInventionsCategory, inventionID)
	DeleteRecord(apiInventionCheersCategory, inventionID)
	apiEv(c, true, nil, 200)
}

// ---- registration (python definition order) ----

func registerAPI2(r *Router) {
	// custom avatar items
	r.Post("/api/customAvatarItems/v1", apiHPostApiCustomAvatarItemsV1)
	r.Get("/api/customAvatarItems/v1/featured", apiHGetApiCustomAvatarItemsV1Featured)
	r.Get("/api/customAvatarItems/v1/search", apiHGetApiCustomAvatarItemsV1Search)
	r.Get("/api/customAvatarItems/v1/hot", apiHGetApiCustomAvatarItemsV1Hot)
	r.Post("/api/customAvatarItems/v1/bulk", apiHPostApiCustomAvatarItemsV1Bulk)
	r.Get("/api/customAvatarItems/v2/fromCreator/{accountId:int}", apiHGetApiCustomAvatarItemsV2FromCreatorByAccountId)
	r.Get("/api/customAvatarItems/v1/{id}/itemset", apiHGetApiCustomAvatarItemsV1ByIdItemset)
	r.Put("/api/customAvatarItems/v1/{id}", apiHPutApiCustomAvatarItemsV1ById)
	r.Delete("/api/customAvatarItems/v1/{id}", apiHDeleteApiCustomAvatarItemsV1ById)
	// images
	r.Get("/api/images/v2/named", apiHGetApiImagesV2Named)
	r.Post("/api/images/v4/uploadsaved", apiHPostApiImagesV4Uploadsaved)
	r.Post("/api/images/v1/deletesaved", apiHPostApiImagesV1Deletesaved)
	r.Post("/api/images/v2/modifyaccessibility", apiHPostApiImagesV2Modifyaccessibility)
	r.Post("/api/images/v1/modifydescription", apiHPostApiImagesV1Modifydescription)
	r.Get("/api/images/v4/room/{roomId}", apiHGetApiImagesV4RoomByRoomId)
	r.Get("/api/images/v4/player/{playerId}", apiHGetApiImagesV4PlayerByPlayerId)
	r.Get("/api/images/v5/player/{playerId}", apiHGetApiImagesV5PlayerByPlayerId)
	r.Get("/api/images/v3/feed/player/{playerId}", apiHGetApiImagesV3FeedPlayerByPlayerId)
	r.Get("/api/images/v1/slideshow", apiHGetApiImagesV1Slideshow)
	r.Get("/api/images/v5/bulk", apiHGetApiImagesV5Bulk)
	r.Get("/api/images/v6", apiHGetApiImagesV6)
	r.Get("/api/images/v6/{id}", apiHGetApiImagesV6ById)
	r.Post("/api/images/v1/cheer", apiHPostApiImagesV1Cheer)
	r.Get("/api/images/v5/cheered/bulk", apiHGetApiImagesV5CheeredBulk)
	r.Post("/api/images/v5/cheered/bulk", apiHPostApiImagesV5CheeredBulk)
	// inventions
	r.Get("/api/inventions/v1", apiHGetApiInventionsV1)
	r.Get("/api/inventions/v1/tagfilters", apiHGetApiInventionsV1Tagfilters)
	r.Get("/api/inventions/v2/batch", apiHGetApiInventionsV2Batch)
	r.Post("/api/inventions/v2/batch", apiHPostApiInventionsV2Batch)
	r.Get("/api/inventions/v1/fulllineageowner", apiHGetApiInventionsV1Fulllineageowner)
	r.Get("/api/inventions/v1/room", apiHGetApiInventionsV1Room)
	r.Get("/api/inventions/v1/personaldetails/{inventionId}", apiHGetApiInventionsV1PersonaldetailsByInventionId)
	r.Get("/api/inventions/v1/version", apiHGetApiInventionsV1Version)
	r.Get("/api/inventions/v1/update", apiHGetApiInventionsV1Update)
	r.Post("/api/inventions/v1/update", apiHPostApiInventionsV1Update)
	r.Get("/api/inventions/v3/publish", apiHGetApiInventionsV3Publish)
	r.Post("/api/inventions/v1/updateprice", apiHPostApiInventionsV1Updateprice)
	r.Post("/api/inventions/v1/settags", apiHPostApiInventionsV1Settags)
	r.Get("/api/inventions/v1/details", apiHGetApiInventionsV1Details)
	r.Get("/api/inventions/v1/toptoday", apiHGetApiInventionsV1Toptoday)
	r.Get("/api/inventions/v1/featured", apiHGetApiInventionsV1Featured)
	r.Get("/api/inventions/v1/featureddormskins", apiHGetApiInventionsV1Featureddormskins)
	r.Get("/api/inventions/v1/fromcreators", apiHGetApiInventionsV1Fromcreators)
	r.Get("/api/inventions/v2/search", apiHGetApiInventionsV2Search)
	r.Get("/api/inventions/v2/mine", apiHGetApiInventionsV2Mine)
	r.Post("/api/inventions/v1/cheer", apiHPostApiInventionsV1Cheer)
	r.Post("/api/inventions/v2/cheer", apiHPostApiInventionsV2Cheer)
	r.Post("/api/inventions/v6/save", apiHPostApiInventionsV6Save)
	r.Post("/api/inventions/v9/save", apiHPostApiInventionsV9Save)
	r.Put("/api/inventions/v2/metadata", apiHPutApiInventionsV2Metadata)
	r.Post("/api/inventions/v2/update", apiHPostApiInventionsV2Update)
	r.Post("/api/inventions/v4/publish", apiHPostApiInventionsV4Publish)
	r.Post("/api/inventions/v2/unpublish", apiHPostApiInventionsV2Unpublish)
	r.Post("/api/inventions/v2/delete", apiHPostApiInventionsV2Delete)
}
