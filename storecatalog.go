package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
)

// Port of store_catalog.py: read-only projection of the served 2025
// storefront catalog (static/storefronts/sf3-2025.json plus the matching
// custom-avatar-item export). Process-wide caches mirror python _CACHE /
// _CUSTOM_CACHE / _CUSTOM_ASSETS (set once, never invalidated).

const (
	storeCatalogAsset = "storefronts/sf3-2025.json"
	storeCustomAsset  = "customAvatarItems/sf3-2025.json"
	storeRowSize      = 50
)

// storeUnsellableRarity mirrors UNSELLABLE_RARITIES = {-1}.
const storeUnsellableRarity = -1

type storeRowRule struct {
	kind            string
	words           []string
	rarity          int
	hasRarity       bool
	subscribersOnly bool
}

var storeRowRules = map[string]storeRowRule{
	"skinsitem":        {kind: "skin"},
	"skinsitems":       {kind: "skin"},
	"headwearitems":    {kind: "avatar", words: []string{"hat"}},
	"topsitems":        {kind: "avatar", words: []string{"shirt", "jacket", "dress"}},
	"handsitems":       {kind: "avatar", words: []string{"glove", "hand", "wrist"}},
	"hairitems":        {kind: "avatar", words: []string{"hair"}},
	"facialhairitems":  {kind: "avatar", words: []string{"beard", "mustache"}},
	"waistitems":       {kind: "avatar", words: []string{"belt"}},
	"accessoriesitems": {kind: "avatar", words: []string{"earrings", "hearing aids"}},
	"footwearitems":    {kind: "avatar", words: []string{"shoes", "sneakers", "sandals", "boots"}},
	"bottomsitems":     {kind: "avatar", words: []string{"pants", "shorts"}},
	"shoulderitems":    {kind: "avatar", words: []string{"quiver", "backpack", "sword"}},
	"hairdyeitem":      {kind: "avatar", words: []string{"hair dye"}},
	"consumablesitems": {kind: "consumable"},
	"fivestaritem":     {kind: "avatar", rarity: 50, hasRarity: true},
}

var storeDefaultRowRule = storeRowRule{kind: "avatar"}

var (
	storeEntriesCache      []Obj
	storeEntriesOnce       sync.Once
	storeCustomCache       []Obj
	storeCustomOnce        sync.Once
	storeCustomAssetsCache Obj
	storeCustomAssetsOnce  sync.Once
)

// store_text mirrors python _text: stripped string, else "".
func store_text(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// store_int mirrors python _int: bool/None -> default, else
// int(str(value).strip()) with default on failure. Unlike AsInt, bool is
// the default (not 1/0) and "3.5"/3.5-style values fail like python.
func store_int(v any, def int) int {
	if v == nil {
		return def
	}
	if _, ok := v.(bool); ok {
		return def
	}
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case json.Number:
		s = t.String()
	case int:
		s = strconv.Itoa(t)
	case int64:
		s = strconv.FormatInt(t, 10)
	case uint64:
		s = strconv.FormatUint(t, 10)
	case float64:
		s = AsStr(t) // python str(float), e.g. "3.0" -> unparseable -> def
	default:
		return def // str(list/dict) is never a plain integer
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return def
	}
	return int(n)
}

// store_pyInt reports whether v is a python int (JSON number without
// '.'/'e', Go int/int64), excluding bool/float/str.
func store_pyInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
		return AsInt(t, 0), true
	default:
		return 0, false
	}
}

// store_in01 mirrors python `v in (0, 1)` (== comparison, so bool counts:
// False == 0 and True == 1).
func store_in01(v any) bool {
	switch t := v.(type) {
	case bool:
		return true
	case int:
		return t == 0 || t == 1
	case int64:
		return t == 0 || t == 1
	case float64:
		return t == 0 || t == 1
	case json.Number:
		f, err := t.Float64()
		return err == nil && (f == 0 || f == 1)
	default:
		return false
	}
}

func store_kind(gift Obj) string {
	if store_text(gift["ConsumableItemDesc"]) != "" {
		return "consumable"
	}
	if Truthy(gift["EquipmentItemId"]) || store_text(gift["EquipmentPrefabName"]) != "" {
		return "skin"
	}
	if store_in01(gift["AvatarItemType"]) || Truthy(gift["AvatarItemId"]) || store_text(gift["CustomAvatarItemId"]) != "" {
		return "avatar"
	}
	return "other"
}

func store_tokenPrice(listing Obj) int {
	prices := AsArr(listing["Prices"])
	if prices == nil {
		return 0
	}
	for _, p := range prices {
		if price, ok := p.(Obj); ok && store_int(price["CurrencyType"], 0) == 2 {
			return store_int(price["Price"], 0)
		}
	}
	return 0
}

// StoreEntries returns every priced catalog row, projected once and cached.
func StoreEntries() []Obj {
	storeEntriesOnce.Do(func() {
		result := []Obj{}
		if raw, ok := ReadStatic(storeCatalogAsset); ok && len(raw) > 0 {
			if v, err := DecodeJSONBytes(raw); err == nil {
				if catalog, isObj := v.(Obj); isObj {
					if items := AsArr(catalog["StoreItems"]); items != nil {
						for _, item := range items {
							listing, isObj := item.(Obj)
							if !isObj {
								continue
							}
							catalogID, isInt := store_pyInt(listing["PurchasableItemId"])
							if !isInt {
								continue
							}
							prices := AsArr(listing["Prices"])
							if prices == nil || len(prices) == 0 {
								continue
							}
							gift := AsObj(listing["GiftDrop"])
							if gift == nil {
								gift = Obj{}
							}
							result = append(result, Obj{
								"catalog_id":            catalogID,
								"kind":                  store_kind(gift),
								"name":                  store_text(gift["FriendlyName"]),
								"rarity":                store_int(gift["Rarity"], 0),
								"price":                 store_tokenPrice(listing),
								"subscribers_only":      Truthy(gift["SubscribersOnly"]),
								"custom_avatar_item_id": store_text(gift["CustomAvatarItemId"]),
								"gift":                  gift,
								"listing":               listing,
							})
						}
					}
				}
			}
		}
		storeEntriesCache = result
	})
	return storeEntriesCache
}

func store_matches(entry Obj, rule storeRowRule) bool {
	if AsStr(entry["kind"]) != rule.kind {
		return false
	}
	rarity := AsInt(entry["rarity"], 0)
	if rarity == storeUnsellableRarity {
		return false
	}
	if rule.hasRarity && rarity != rule.rarity {
		return false
	}
	if rule.subscribersOnly && !Truthy(entry["subscribers_only"]) {
		return false
	}
	if len(rule.words) == 0 {
		return true
	}
	name := Casefold(AsStr(entry["name"]))
	for _, w := range rule.words {
		if strings.Contains(name, Casefold(w)) {
			return true
		}
	}
	return false
}

// NewPyRandomUint64 seeds like random.Random(uint64_seed). CPython
// init_by_array takes the little-endian 32-bit words of abs(seed)
// (trimmed; [0] for zero) — for a seed >= 2^63 that is [low32, high32],
// which NewPyRandom(int64) cannot express (its s=-s breaks on the
// negative wrap). Same package, so reuse the MT state/initGenrand here.
func NewPyRandomUint64(seed uint64) *PyRandom {
	r := &PyRandom{idx: mtN + 1}
	r.storeSeedUint64(seed)
	return r
}

func (r *PyRandom) storeSeedUint64(seed uint64) {
	var key []uint32
	if seed == 0 {
		key = []uint32{0}
	} else {
		for s := seed; s > 0; s >>= 32 {
			key = append(key, uint32(s&0xffffffff))
		}
	}
	r.initGenrand(19650218)
	i, j := 1, 0
	for k := mtN; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k := mtN - 1; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
	}
	r.mt[0] = 0x80000000
	r.idx = mtN
}

func store_draw(candidates []Obj, slug string) []Obj {
	if len(candidates) <= storeRowSize {
		return candidates
	}
	sum := sha256.Sum256([]byte(Casefold(slug)))
	seed := binary.BigEndian.Uint64(sum[:8])
	idx := NewPyRandomUint64(seed).SampleIndices(len(candidates), storeRowSize)
	out := make([]Obj, 0, storeRowSize)
	for _, i := range idx {
		out = append(out, candidates[i])
	}
	return out
}

// StoreRowEntries returns the catalog rows backing one store carousel slug.
func StoreRowEntries(slug string) []Obj {
	rule, ok := storeRowRules[Casefold(slug)]
	if !ok {
		rule = storeDefaultRowRule
	}
	candidates := []Obj{}
	for _, entry := range StoreEntries() {
		if store_matches(entry, rule) {
			candidates = append(candidates, entry)
		}
	}
	return store_draw(candidates, slug)
}

// PurchasableRow returns bare PurchasableItemId strings for a store row.
func PurchasableRow(slug string) []string {
	out := []string{}
	for _, entry := range StoreRowEntries(slug) {
		out = append(out, strconv.Itoa(AsInt(entry["catalog_id"], 0)))
	}
	return out
}

// CustomItemRow returns "1.<guid>" composite ids for a Generic store row.
func CustomItemRow(slug string) []string {
	out := []string{}
	for _, entry := range StoreRowEntries(slug) {
		if id := AsStr(entry["custom_avatar_item_id"]); id != "" {
			out = append(out, "1."+id)
		}
	}
	return out
}

// StoreListings returns the requested listings verbatim, in request
// order, without repeats.
func StoreListings(ids []any) []any {
	byID := map[int]any{}
	for _, entry := range StoreEntries() {
		byID[AsInt(entry["catalog_id"], 0)] = entry["listing"]
	}
	result := []any{}
	seen := map[int]bool{}
	for _, v := range ids {
		catalogID := store_int(v, -1)
		if seen[catalogID] {
			continue
		}
		listing, ok := byID[catalogID]
		if !ok {
			continue
		}
		seen[catalogID] = true
		result = append(result, listing)
	}
	return result
}

func store_customAssets() Obj {
	storeCustomAssetsOnce.Do(func() {
		result := Obj{}
		if raw, ok := ReadStatic(storeCustomAsset); ok && len(raw) > 0 {
			if v, err := DecodeJSONBytes(raw); err == nil {
				if rows := AsArr(v); rows != nil {
					for _, rv := range rows {
						row, isObj := rv.(Obj)
						if !isObj {
							continue
						}
						if id := store_text(row["CustomAvatarItemId"]); id != "" {
							result[id] = row
						}
					}
				}
			}
		}
		storeCustomAssetsCache = result
	})
	return storeCustomAssetsCache
}

// ServedCustomSave projects a CAI save for clients: blank PC hashes,
// optionally select Quest bundles. Shallow copy like python dict(save).
func ServedCustomSave(save Obj, quest bool) Obj {
	result := Obj{}
	for k, v := range save {
		result[k] = v
	}
	for _, key := range []string{"UnityAssetHash", "UnityAsset2Hash", "QuestUnityAssetHash", "QuestUnityAsset2Hash"} {
		if _, ok := result[key].(string); ok {
			result[key] = ""
		}
	}
	if quest {
		if s, ok := result["UnityAsset"].(string); ok && s != "" && !strings.HasPrefix(s, "quest/") {
			result["UnityAsset"] = "quest/" + s
		}
		if s, ok := result["UnityAsset2"].(string); ok && s != "" && !strings.HasPrefix(s, "quest/") {
			result["UnityAsset2"] = "quest/" + s
		}
	}
	return result
}

// StoreCustomItem returns a store-backed custom avatar item record for a
// GUID, or nil Obj when there is none.
func StoreCustomItem(itemID any) Obj {
	wanted := store_text(itemID)
	if wanted == "" {
		return nil
	}
	var entry Obj
	for _, row := range StoreEntries() {
		if AsStr(row["custom_avatar_item_id"]) == wanted {
			entry = row
			break
		}
	}
	if entry == nil {
		return nil
	}
	gift := AsObj(entry["gift"])
	if gift == nil {
		gift = Obj{}
	}
	listing := AsObj(entry["listing"])
	if listing == nil {
		listing = Obj{}
	}
	source := AsObj(store_customAssets()[wanted])
	if source == nil {
		source = Obj{}
	}

	created := store_text(listing["AvailableAt"])
	if created == "" {
		created = store_text(source["CreatedAt"])
	}
	if created == "" {
		created = "2025-01-01T00:00:00Z"
	}
	description := store_text(gift["Tooltip"])
	if description == "" {
		description = store_text(source["Description"])
	}

	var baseAvatarItemID any
	if n, ok := store_pyInt(source["BaseAvatarItemId"]); ok {
		baseAvatarItemID = n
	}
	var baseAvatarItemColor any
	if s, ok := source["BaseAvatarItemColor"].(string); ok {
		baseAvatarItemColor = s
	}
	var designFilename any
	if s, ok := source["DesignFilename"].(string); ok {
		designFilename = s
	}
	var thumbnail any
	if t := store_text(gift["ThumbnailImageName"]); t != "" {
		thumbnail = t
	} else if t := store_text(source["ThumbnailImageFilename"]); t != "" {
		thumbnail = t
	}

	modifiedAt := store_text(listing["AvailableAt"])
	if modifiedAt == "" {
		modifiedAt = store_text(source["ModifiedAt"])
	}
	if modifiedAt == "" {
		modifiedAt = created
	}

	outfitType := store_int(source["OutfitType"], 101)
	if outfitType == 0 {
		outfitType = 101
	}

	currentSaves := []any{}
	if arr := AsArr(source["CurrentSaves"]); arr != nil {
		for _, sv := range arr {
			if so, ok := sv.(Obj); ok {
				currentSaves = append(currentSaves, ServedCustomSave(so, false))
			} else {
				currentSaves = append(currentSaves, sv)
			}
		}
	}
	tags := []any{}
	if arr := AsArr(source["Tags"]); arr != nil {
		tags = arr
	}

	return Obj{
		"CustomAvatarItemId":     wanted,
		"CreatorAccountId":       1,
		"Name":                   entry["name"],
		"Description":            description,
		"Price":                  entry["price"],
		"Accessibility":          store_int(source["Accessibility"], 1),
		"ForceCannotPublish":     Truthy(source["ForceCannotPublish"]),
		"IsFeatured":             Truthy(listing["IsFeatured"]),
		"IsRecRoomApproved":      true,
		"BaseAvatarItemId":       baseAvatarItemID,
		"BaseAvatarItemColor":    baseAvatarItemColor,
		"DesignFilename":         designFilename,
		"ThumbnailImageFilename": thumbnail,
		"CreatedAt":              created,
		"ModifiedAt":             modifiedAt,
		"PreviewOrientation":     store_int(source["PreviewOrientation"], 0),
		"OutfitType":             outfitType,
		"CurrentSaves":           currentSaves,
		"Tags":                   tags,
		"CustomBadgeMetadata":    source["CustomBadgeMetadata"],
		"RankedEntityId":         store_text(source["RankedEntityId"]),
		"PurchaseCurrencyType":   2,
	}
}

// StoreCustomItems returns all store-backed custom avatar item records (cached).
func StoreCustomItems() []Obj {
	storeCustomOnce.Do(func() {
		result := []Obj{}
		for _, entry := range StoreEntries() {
			id := AsStr(entry["custom_avatar_item_id"])
			if id == "" {
				continue
			}
			if record := StoreCustomItem(id); record != nil {
				result = append(result, record)
			}
		}
		storeCustomCache = result
	})
	return storeCustomCache
}

// StorePurchaseInfo returns purchase info for a store-backed GUID, or nil.
func StorePurchaseInfo(itemID any) Obj {
	record := StoreCustomItem(itemID)
	if record == nil {
		return nil
	}
	var entry Obj
	for _, row := range StoreEntries() {
		if AsStr(row["custom_avatar_item_id"]) == AsStr(record["CustomAvatarItemId"]) {
			entry = row
			break
		}
	}
	if entry == nil {
		return nil // unreachable: custom_item only succeeds for a catalog entry
	}
	listing := AsObj(entry["listing"])
	if listing == nil {
		listing = Obj{}
	}
	gift := AsObj(entry["gift"])
	if gift == nil {
		gift = Obj{}
	}

	var sale any
	if prices := AsArr(listing["Prices"]); prices != nil {
		for _, p := range prices {
			price, ok := p.(Obj)
			if !ok || store_int(price["CurrencyType"], 0) != 2 {
				continue
			}
			if rawSale, ok := price["StorefrontSaleData"].(Obj); ok {
				sale = Obj{
					"SalePercent":   store_int(rawSale["SalePercent"], 0),
					"SaleStartDate": rawSale["SaleStartDate"],
					"SaleEndDate":   rawSale["SaleEndDate"],
				}
			}
			break
		}
	}

	return Obj{
		"ItemId": Obj{"itemType": 3, "itemId": record["CustomAvatarItemId"]},
		"PurchaseMethodId": Obj{
			"Type":     1,
			"NumberId": nil,
			"Guid":     record["CustomAvatarItemId"],
		},
		"Prices": []any{
			Obj{
				"CurrencyType":       2,
				"Price":              record["Price"],
				"StorefrontSaleData": sale,
			},
		},
		"NewUntil":                   listing["NewUntil"],
		"AvailableAt":                listing["AvailableAt"],
		"AvailableUntil":             listing["AvailableUntil"],
		"CanBeGifted":                Truthy(listing["CanBeGifted"]),
		"CanApplySubscriberDiscount": true,
		"SubscribersOnly":            Truthy(gift["SubscribersOnly"]),
		"IsFeatured":                 Truthy(listing["IsFeatured"]),
	}
}
