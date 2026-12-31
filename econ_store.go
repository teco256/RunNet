package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
)

// RecRun econ helpers ported from recflare/server apps/econ/src/econ.app.ts:
// storefront loading by StorefrontType + client build, price checks, gift-drop
// grants, consumable units, and the shared item purchase flows.

const (
	econAllPlatforms          = -2
	econCoachAccountID        = 1
	econLegacyClientBuild     = 20230414
	econGiftContextDefaultMsg = "A gift for you <3"
	econBulkPurchaseCap       = 200
)

// ---------------------------------------------------------------------------
// Storefront loading
// ---------------------------------------------------------------------------

var (
	econStorefrontMu    sync.Mutex
	econStorefrontCache = map[string]Obj{}
)

// econStorefrontPath mirrors storefrontAssetPath. Storefront 3 has a 2025
// variant for clients newer than LEGACY_CLIENT_BUILD; every other id is
// static/storefronts/sf{id}.json.
func econStorefrontPath(id string, build int, hasBuild bool) string {
	if id == "3" && hasBuild && build > econLegacyClientBuild {
		return "storefronts/sf3-2025.json"
	}
	return "storefronts/sf" + id + ".json"
}

func econLoadStaticObj(key string) (Obj, bool) {
	raw, ok := ReadStatic(key)
	if !ok || len(raw) == 0 {
		return nil, false
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return nil, false
	}
	o, isObj := v.(Obj)
	if !isObj {
		return nil, false
	}
	return o, true
}

// econLoadStorefront reads and caches one storefront catalog file.
func econLoadStorefront(id string, build int, hasBuild bool) (Obj, bool) {
	path := econStorefrontPath(id, build, hasBuild)
	econStorefrontMu.Lock()
	if cached, ok := econStorefrontCache[path]; ok {
		econStorefrontMu.Unlock()
		return cached, true
	}
	econStorefrontMu.Unlock()
	catalog, ok := econLoadStaticObj(path)
	if !ok {
		return nil, false
	}
	econStorefrontMu.Lock()
	econStorefrontCache[path] = catalog
	econStorefrontMu.Unlock()
	return catalog, true
}

func econStorefrontItems(catalog Obj) []Obj {
	raw, ok := catalog["StoreItems"].([]any)
	if !ok {
		return nil
	}
	items := make([]Obj, 0, len(raw))
	for _, entry := range raw {
		if o := AsObj(entry); o != nil {
			items = append(items, o)
		}
	}
	return items
}

func econLoadStorefrontItems(id string, build int, hasBuild bool) []Obj {
	catalog, ok := econLoadStorefront(id, build, hasBuild)
	if !ok {
		return nil
	}
	return econStorefrontItems(catalog)
}

func econStorefrontItemByID(items []Obj, purchasableID int) Obj {
	for _, item := range items {
		if econAsInt(item["PurchasableItemId"], -1) == purchasableID {
			return item
		}
	}
	return nil
}

func econAuthedBuild(c *Ctx) (int, bool) {
	return econStorefrontBuild(c)
}

// econLoadRollCatalog is the sf3-2025 catalog query loot boxes roll against.
func econLoadRollCatalog() []Obj {
	return econLoadStorefrontItems("3", econLegacyClientBuild+1, true)
}

// ---------------------------------------------------------------------------
// Currency, price checks, gift messages
// ---------------------------------------------------------------------------

// econIsSpendable mirrors isSpendable: account-scoped currencies only.
func econIsSpendable(currencyType int) bool {
	switch currencyType {
	case 1, 2, 100, 101, 200, 500:
		return true
	}
	return false
}

func econSubscriberFloor(regular int) int {
	return (regular * 90) / 100
}

// econPriceCheck answers (charge, status) where status is "ok",
// "no-currency" or "mismatch".
func econPriceCheck(item Obj, currencyType int, subscriber bool, requested any) (int, string) {
	regular := -1
	found := false
	if prices, ok := item["Prices"].([]any); ok {
		for _, raw := range prices {
			po := AsObj(raw)
			if po != nil && econAsInt(po["CurrencyType"], -1) == currencyType {
				regular = econAsInt(po["Price"], 0)
				found = true
				break
			}
		}
	}
	if !found {
		return 0, "no-currency"
	}
	req, isInt := econStrictInt(requested)
	if !isInt {
		return 0, "mismatch"
	}
	if req == regular {
		return req, "ok"
	}
	if !subscriber {
		return 0, "mismatch"
	}
	floor := econSubscriberFloor(regular)
	if subs, ok := item["SubscriberPrices"].([]any); ok {
		for _, raw := range subs {
			po := AsObj(raw)
			if po != nil && econAsInt(po["CurrencyType"], -1) == currencyType {
				listed := econAsInt(po["Price"], regular)
				if listed < floor {
					floor = listed
				}
				break
			}
		}
	}
	if req >= floor && req < regular {
		return req, "ok"
	}
	return 0, "mismatch"
}

// econStrictInt reports whether v is a JSON integer (bool/float/string not).
func econStrictInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		n, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	}
	return 0, false
}

func econTruncateUTF16(s string, max int) string {
	if len(utf16.Encode([]rune(s))) <= max {
		return s
	}
	units := 0
	out := []rune{}
	for _, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > max {
			break
		}
		out = append(out, r)
		units += w
	}
	return string(out)
}

// econGiftMessage mirrors giftMessage: default, cap at 150 UTF-16 units, censored.
func econGiftMessage(gift Obj, fallback ...string) string {
	dflt := econGiftContextDefaultMsg
	if len(fallback) > 0 && fallback[0] != "" {
		dflt = fallback[0]
	}
	if gift == nil {
		return dflt
	}
	msg, ok := gift["Message"].(string)
	if !ok {
		return dflt
	}
	return ProfanitySanitize(econTruncateUTF16(msg, 150), "*", false)
}

func econAccountExists(accountID int) bool {
	return ReadRecord("accounts", accountID) != nil
}

// ---------------------------------------------------------------------------
// Consumables (definitions, units, rows)
// ---------------------------------------------------------------------------

var (
	econConsDefsOnce sync.Once
	econConsDefs     []any
	econConsUnitMap  map[string]int
	econConsRROMap   map[string]bool
	econConsIDMu     sync.Mutex
)

func econConsumableDefs() []any {
	econConsDefsOnce.Do(func() {
		v := econStaticJson("consumables.json", []any{})
		econConsDefs, _ = v.([]any)
		econConsUnitMap = map[string]int{}
		econConsRROMap = map[string]bool{}
		for _, raw := range econConsDefs {
			def := AsObj(raw)
			if def == nil {
				continue
			}
			desc := econText(def["ConsumableItemDesc"])
			if desc == "" {
				continue
			}
			if n, ok := econStrictInt(def["Count"]); ok && n > 1 {
				econConsUnitMap[desc] = n
			}
			if b, ok := def["IsRRO"].(bool); ok && b {
				econConsRROMap[desc] = true
			}
		}
	})
	return econConsDefs
}

func econConsumableUnitCount(desc string) int {
	econConsumableDefs()
	if n, ok := econConsUnitMap[desc]; ok {
		return n
	}
	return 1
}

func econIsRROConsumable(desc string) bool {
	econConsumableDefs()
	return econConsRROMap[desc]
}

func econConsumablePackSize(drop Obj) int {
	if n, ok := econStrictInt(drop["ItemCount"]); ok && n > 0 {
		return n
	}
	return 1
}

func econNextConsumableID() int {
	econConsIDMu.Lock()
	defer econConsIDMu.Unlock()
	rec := econFind("econ_consumable_ids", "counter")
	value := econAsInt(rec["Value"]) + 1
	econSave("econ_consumable_ids", "counter", Obj{"Value": value})
	return value
}

func econAllConsumableRows() []Obj {
	rows := econRecords("econ_consumable_rows")
	sort.SliceStable(rows, func(i, j int) bool {
		return econAsInt(rows[i]["Id"], 0) < econAsInt(rows[j]["Id"], 0)
	})
	return rows
}

func econConsumableRowKey(accountID, rowID int) string {
	return econKey(accountID, rowID)
}

func econConsumableRowsFor(accountID int) []Obj {
	out := []Obj{}
	for _, row := range econAllConsumableRows() {
		if econAsInt(row["AccountId"], 0) == accountID {
			out = append(out, row)
		}
	}
	return out
}

// econGrantConsumable grants units of a consumable, one row per unit for a
// metered item and one shared row for a stacked one. Returns the first row id
// the grant landed on, the resulting total in the item's unit, and how much
// this grant added.
func econGrantConsumable(accountID int, desc string, units int) (int, int, int) {
	if units < 0 {
		units = 0
	}
	unit := econConsumableUnitCount(desc)
	now := econNow()
	firstID := 0
	rows := econConsumableRowsFor(accountID)

	if unit > 1 {
		for i := 0; i < units; i++ {
			id := econNextConsumableID()
			row := Obj{
				"Id":                 id,
				"AccountId":          accountID,
				"ConsumableItemDesc": desc,
				"Count":              unit,
				"CreatedAt":          now,
			}
			econSave("econ_consumable_rows", econConsumableRowKey(accountID, id), row)
			if firstID == 0 {
				firstID = id
			}
		}
	} else {
		var target Obj
		for _, row := range rows {
			if econText(row["ConsumableItemDesc"]) == desc {
				target = CloneObj(row)
				break
			}
		}
		if target == nil {
			id := econNextConsumableID()
			target = Obj{
				"Id":                 id,
				"AccountId":          accountID,
				"ConsumableItemDesc": desc,
				"Count":              0,
				"CreatedAt":          now,
			}
			firstID = id
		} else {
			firstID = econAsInt(target["Id"], 0)
		}
		target["Count"] = econAsInt(target["Count"], 0) + units
		econSave("econ_consumable_rows", econConsumableRowKey(accountID, econAsInt(target["Id"], 0)), target)
	}

	total := 0
	for _, row := range econConsumableRowsFor(accountID) {
		if econText(row["ConsumableItemDesc"]) == desc {
			total += econAsInt(row["Count"], 0)
		}
	}
	return firstID, total, units * unit
}

func econConsumeConsumableRow(accountID, rowID, delta int) (Obj, bool) {
	for _, row := range econAllConsumableRows() {
		if econAsInt(row["Id"], 0) != rowID || econAsInt(row["AccountId"], 0) != accountID {
			continue
		}
		previous := econAsInt(row["Count"], 0)
		remaining := previous - delta
		key := econConsumableRowKey(accountID, rowID)
		if remaining > 0 {
			row["Count"] = remaining
			econSave("econ_consumable_rows", key, row)
		} else {
			econDrop("econ_consumable_rows", key)
		}
		if remaining < 0 {
			remaining = 0
		}
		return Obj{
			"Id":                 rowID,
			"ConsumableItemDesc": econText(row["ConsumableItemDesc"]),
			"CreatedAt":          econText(row["CreatedAt"]),
			"PreviousCount":      previous,
			"Remaining":          remaining,
		}, true
	}
	return nil, false
}

func econConsumableRowsFrom(accountID int, desc string, fromID int) []Obj {
	out := []Obj{}
	for _, row := range econAllConsumableRows() {
		if econAsInt(row["AccountId"], 0) == accountID &&
			econText(row["ConsumableItemDesc"]) == desc &&
			econAsInt(row["Id"], 0) >= fromID &&
			econAsInt(row["Count"], 0) > 0 {
			out = append(out, row)
		}
	}
	return out
}

func econUnlockedConsumables(accountID int) []any {
	groups := []Obj{}
	index := map[string]int{}
	for _, row := range econConsumableRowsFor(accountID) {
		desc := econText(row["ConsumableItemDesc"])
		count := econAsInt(row["Count"], 0)
		key := desc + "\x00" + strconv.Itoa(count)
		idx, ok := index[key]
		if !ok {
			entry := Obj{
				"Ids":                   []any{econAsInt(row["Id"], 0)},
				"CreatedAts":            []any{econText(row["CreatedAt"])},
				"ConsumableItemDesc":    desc,
				"Count":                 count,
				"InitialCount":          count,
				"IsActive":              false,
				"ActiveDurationMinutes": 0,
				"IsTransferable":        false,
			}
			groups = append(groups, entry)
			index[key] = len(groups) - 1
		} else {
			entry := groups[idx]
			entry["Ids"] = append(entry["Ids"].([]any), econAsInt(row["Id"], 0))
			entry["CreatedAts"] = append(entry["CreatedAts"].([]any), econText(row["CreatedAt"]))
		}
	}
	out := make([]any, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	return out
}

func econConsumableFrame(kind string, rowID int, desc string, createdAt string, count int, initial int) Obj {
	return Obj{
		"Id":                    rowID,
		"ConsumableItemDesc":    desc,
		"CreatedAt":             createdAt,
		"Count":                 count,
		"InitialCount":          initial,
		"IsActive":              false,
		"ActiveDurationMinutes": 0,
		"IsTransferable":        false,
		"ActivatedByRoomie":     false,
		"IsRRO":                 econIsRROConsumable(desc),
	}
}

func econPushConsumableRemoved(accountID int, consumed Obj) {
	if consumed == nil {
		return
	}
	Notify("ConsumableMappingRemoved", []int{accountID}, econConsumableFrame(
		"ConsumableMappingRemoved",
		econAsInt(consumed["Id"], 0),
		econText(consumed["ConsumableItemDesc"]),
		econText(consumed["CreatedAt"]),
		econAsInt(consumed["Remaining"], 0),
		econAsInt(consumed["PreviousCount"], 0),
	))
}

func econAnnounceConsumableRows(accountID int, desc string, fromID int, preExisting int) {
	if fromID == 0 {
		return
	}
	for _, row := range econConsumableRowsFrom(accountID, desc, fromID) {
		Notify("ConsumableMappingAdded", []int{accountID}, econConsumableFrame(
			"ConsumableMappingAdded",
			econAsInt(row["Id"], 0),
			desc,
			econNow(),
			econAsInt(row["Count"], 0),
			preExisting,
		))
	}
}

// ---------------------------------------------------------------------------
// Gift drops, inventory/equipment/custom grants, gift boxes
// ---------------------------------------------------------------------------

func econDropBoxAvatarItemType(drop Obj) any {
	desc := econText(drop["AvatarItemDesc"])
	custom := econText(drop["CustomAvatarItemId"])
	if desc != "" || custom != "" {
		return econAsInt(drop["AvatarItemType"], 0)
	}
	return nil
}

func econDropBoxCustomID(drop Obj) any {
	if s := econText(drop["CustomAvatarItemId"]); s != "" {
		return s
	}
	return nil
}

func econGrantAvatarItem(accountID int, drop Obj) {
	desc := econText(drop["AvatarItemDesc"])
	if desc == "" {
		return
	}
	tooltip := ""
	if s, ok := drop["Tooltip"].(string); ok {
		tooltip = s
	}
	record := Obj{
		"AccountId":      accountID,
		"AvatarItemType": econAsInt(drop["AvatarItemType"], 0),
		"AvatarItemDesc": desc,
		"PlatformMask":   -1,
		"FriendlyName":   econText(drop["FriendlyName"]),
		"Tooltip":        tooltip,
		"Rarity":         econAsInt(drop["Rarity"], 0),
		"GrantedAt":      econNow(),
		"ItemId":         desc,
		"ItemType":       2,
	}
	econSave("econ_inventories", accountID, fmt.Sprintf("avatar__%s", desc), record)
}

func econGrantEquipment(accountID int, drop Obj) {
	guid := econText(drop["EquipmentModificationGuid"])
	if guid == "" {
		return
	}
	existing := econFind("econ_equipment", accountID, guid)
	favorited := false
	if existing != nil {
		favorited = Truthy(existing["Favorited"])
	}
	tooltip := ""
	if s, ok := drop["Tooltip"].(string); ok {
		tooltip = s
	}
	record := Obj{
		"AccountId":        accountID,
		"ModificationGuid": guid,
		"PrefabName":       econText(drop["EquipmentPrefabName"]),
		"FriendlyName":     econText(drop["FriendlyName"]),
		"Tooltip":          tooltip,
		"Rarity":           econAsInt(drop["Rarity"], 0),
		"PlatformMask":     -1,
		"Favorited":        favorited,
		"GrantedAt":        econNow(),
	}
	econSave("econ_equipment", accountID, guid, record)
}

func econOwnedAvatarDescriptors(accountID int) map[string]bool {
	out := map[string]bool{}
	for _, rec := range econRecords("econ_inventories") {
		if econAsInt(rec["AccountId"], 0) != accountID {
			continue
		}
		if desc := econText(econOrValue(rec["AvatarItemDesc"], rec["ItemId"])); desc != "" && strings.Contains(desc, ",") {
			out[desc] = true
		}
	}
	return out
}

func econOwnedEquipmentGuids(accountID int) map[string]bool {
	out := map[string]bool{}
	for _, rec := range econRecords("econ_equipment") {
		if econAsInt(rec["AccountId"], 0) == accountID {
			if guid := econText(econOrValue(rec["ModificationGuid"], rec["EquipmentModificationGuid"])); guid != "" {
				out[guid] = true
			}
		}
	}
	return out
}

// econResolveDrop rolls a query drop (a loot box) against sf3-2025, skipping
// items the account already owns.
func econResolveDrop(drop Obj, accountID int) Obj {
	if drop == nil || !Truthy(drop["IsQuery"]) {
		return drop
	}
	rarity := econAsInt(drop["QueryRedirectRarity"], econAsInt(drop["Rarity"], 0))
	haveItems := econOwnedAvatarDescriptors(accountID)
	haveEquipment := econOwnedEquipmentGuids(accountID)
	pool := []Obj{}
	for _, item := range econLoadRollCatalog() {
		candidate := AsObj(item["GiftDrop"])
		if candidate == nil || Truthy(candidate["IsQuery"]) || econAsInt(candidate["Rarity"], 0) != rarity {
			continue
		}
		desc := econText(candidate["AvatarItemDesc"])
		if desc != "" {
			if !haveItems[desc] {
				pool = append(pool, candidate)
			}
			continue
		}
		guid := econText(candidate["EquipmentModificationGuid"])
		if guid != "" && !haveEquipment[guid] {
			pool = append(pool, candidate)
		}
	}
	if len(pool) == 0 {
		return drop
	}
	return pool[rand.Intn(len(pool))]
}

type econGrantOptions struct {
	copies      int
	skipGiftBox bool
	fromID      int
	giftContext any
}

type econGrantedGift struct {
	ID   int
	Drop Obj
	Box  Obj
}

// econBuildGiftContent mirrors toGiftContent.
func econBuildGiftContent(drop Obj, message string, consumableCount, mappingID, preExisting int, fromID int, giftContext any) Obj {
	contextVal := giftContext
	if contextVal == nil {
		contextVal = drop["Context"]
	}
	return Obj{
		"FromPlayerId":               fromID,
		"GiftContext":                contextVal,
		"ConsumableItemDesc":         econText(drop["ConsumableItemDesc"]),
		"ConsumableCount":            consumableCount,
		"ConsumableMappingId":        mappingID,
		"ConsumablePreExistingCount": preExisting,
		"AvatarItemDesc":             econText(drop["AvatarItemDesc"]),
		"AvatarItemType":             econDropBoxAvatarItemType(drop),
		"CustomAvatarItemId":         econDropBoxCustomID(drop),
		"CurrencyType":               econAsInt(drop["CurrencyType"], 0),
		"Currency":                   econAsInt(drop["Currency"], 0),
		"Xp":                         econAsInt(drop["Xp"], 0),
		"PackageType":                0,
		"Message":                    message,
		"EquipmentPrefabName":        econText(drop["EquipmentPrefabName"]),
		"EquipmentModificationGuid":  econText(drop["EquipmentModificationGuid"]),
		"GiftRarity":                 econAsInt(drop["Rarity"], 0),
		"Platform":                   -1,
		"PlatformsToSpawnOn":         -1,
		"BalanceType":                nil,
	}
}

func econBuildCustomGiftContent(itemID, message string, fromID int, giftContext any) Obj {
	ctxVal := giftContext
	if ctxVal == nil {
		ctxVal = 0
	}
	return Obj{
		"FromPlayerId":               fromID,
		"GiftContext":                ctxVal,
		"ConsumableItemDesc":         "",
		"ConsumableCount":            0,
		"ConsumableMappingId":        0,
		"ConsumablePreExistingCount": 0,
		"AvatarItemDesc":             "",
		"AvatarItemType":             0,
		"CustomAvatarItemId":         itemID,
		"CurrencyType":               0,
		"Currency":                   0,
		"Xp":                         0,
		"PackageType":                0,
		"Message":                    message,
		"EquipmentPrefabName":        "",
		"EquipmentModificationGuid":  "",
		"GiftRarity":                 0,
		"Platform":                   -1,
		"PlatformsToSpawnOn":         -1,
		"BalanceType":                nil,
	}
}

// econGrantGiftDrop grants what a drop carries and creates its gift box.
func econGrantGiftDrop(accountID int, drop Obj, message string, options econGrantOptions) econGrantedGift {
	copies := options.copies
	if copies < 1 {
		copies = 1
	}
	fromID := options.fromID
	if fromID == 0 {
		fromID = econCoachAccountID
	}
	resolved := econResolveDrop(drop, accountID)
	if resolved == nil {
		resolved = Obj{}
	}

	if econText(resolved["AvatarItemDesc"]) != "" {
		econGrantAvatarItem(accountID, resolved)
	}
	if econText(resolved["EquipmentModificationGuid"]) != "" {
		econGrantEquipment(accountID, resolved)
	}
	if customID := econText(resolved["CustomAvatarItemId"]); customID != "" {
		econGrantCustomAvatarItem(accountID, customID, fromID)
	}

	isConsumable := econText(resolved["ConsumableItemDesc"]) != ""
	consumableCount := 0
	mappingID := 0
	preExisting := 0
	if isConsumable {
		consumableCount = econConsumablePackSize(resolved) * copies
		var total, added int
		mappingID, total, added = econGrantConsumable(accountID, econText(resolved["ConsumableItemDesc"]), consumableCount)
		preExisting = total - added
	}
	if options.skipGiftBox {
		if isConsumable {
			econAnnounceConsumableRows(accountID, econText(resolved["ConsumableItemDesc"]), mappingID, preExisting)
		}
		return econGrantedGift{ID: 0, Drop: resolved}
	}
	content := econBuildGiftContent(resolved, message, consumableCount, mappingID, preExisting, fromID, options.giftContext)
	box := econNewGiftBox(accountID, content)
	return econGrantedGift{ID: econAsInt(box["Id"], 0), Drop: resolved, Box: box}
}

// econGiftPackageFrame builds the 20-key GiftPackage DTO from content plus id.
func econGiftPackageFrame(giftID int, receiverID int, content Obj) Obj {
	return Obj{
		"Id":                        giftID,
		"PlayerId":                  receiverID,
		"FromPlayerId":              content["FromPlayerId"],
		"ConsumableItemDesc":        content["ConsumableItemDesc"],
		"AvatarItemType":            content["AvatarItemType"],
		"AvatarItemDesc":            content["AvatarItemDesc"],
		"CustomAvatarItemId":        content["CustomAvatarItemId"],
		"EquipmentPrefabName":       content["EquipmentPrefabName"],
		"EquipmentModificationGuid": content["EquipmentModificationGuid"],
		"CurrencyType":              content["CurrencyType"],
		"Currency":                  content["Currency"],
		"Xp":                        content["Xp"],
		"GiftContext":               content["GiftContext"],
		"GiftRarity":                content["GiftRarity"],
		"Message":                   content["Message"],
		"Signature":                 nil,
		"IsSignatureValid":          false,
		"Platform":                  -1,
		"PlatformsToSpawnOn":        -1,
		"BalanceType":               econAllPlatforms,
	}
}

func econMakeGiftPackage(box Obj, receiverID int) Obj {
	return econGiftPackageFrame(econAsInt(box["Id"], 0), receiverID, box)
}

func econMakeGiftPackageFromContent(giftID int, receiverID int, content Obj) Obj {
	return econGiftPackageFrame(giftID, receiverID, content)
}

func econStoredGiftDTO(box Obj) Obj {
	out := CloneObj(box)
	delete(out, "GiftId")
	delete(out, "AccountId")
	delete(out, "BadgeCustomAvatarItemId")
	return out
}

// econPushGiftReceived pushes GiftPackageReceivedImmediate for a box handed to
// its receiver.
func econPushGiftReceived(receiverID int, box Obj) {
	if box == nil {
		return
	}
	Notify("GiftPackageReceivedImmediate", []int{receiverID}, econGiftFrame(box))
}

// econGiftFrameToBalanceData builds one buyItem BalanceUpdates[].Data entry.
func econGiftFrameToBalanceData(granted econGrantedGift, fromID int, message string, giftContext any) Obj {
	drop := granted.Drop
	if drop == nil {
		drop = Obj{}
	}
	ctxVal := giftContext
	if ctxVal == nil {
		ctxVal = drop["Context"]
	}
	return Obj{
		"Id":                        granted.ID,
		"FromPlayerId":              fromID,
		"ConsumableItemDesc":        econText(drop["ConsumableItemDesc"]),
		"AvatarItemDesc":            econText(drop["AvatarItemDesc"]),
		"AvatarItemType":            econDropBoxAvatarItemType(drop),
		"EquipmentPrefabName":       econText(drop["EquipmentPrefabName"]),
		"EquipmentModificationGuid": econText(drop["EquipmentModificationGuid"]),
		"CurrencyType":              econAsInt(drop["CurrencyType"], 0),
		"Currency":                  econAsInt(drop["Currency"], 0),
		"Xp":                        econAsInt(drop["Xp"], 0),
		"Level":                     0,
		"Platform":                  -1,
		"PlatformsToSpawnOn":        -1,
		"BalanceType":               econAllPlatforms,
		"GiftContext":               ctxVal,
		"GiftRarity":                econAsInt(drop["Rarity"], 0),
		"Message":                   message,
	}
}

// ---------------------------------------------------------------------------
// Convenience wrappers kept for older call sites
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Buy item / bulk purchase (recflare postApiStorefrontsV2BuyItem, bulkpurchase)
// ---------------------------------------------------------------------------

func econGiftRequestReceiver(gift Obj, buyerID int) int {
	if gift != nil {
		if v, ok := econStrictInt(gift["ToPlayerId"]); ok {
			return v
		}
	}
	return buyerID
}

func econGiftRequestSender(gift Obj, buyerID int) int {
	if gift != nil {
		if anon, isBool := gift["Anonymous"].(bool); !isBool || !anon {
			return buyerID
		}
	}
	return econCoachAccountID
}

func econGiftRequestContext(gift Obj) any {
	if gift == nil {
		return nil
	}
	if v, ok := econStrictInt(gift["GiftContext"]); ok {
		return v
	}
	return nil
}

func econHPostStorefrontBuyItem(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyVal, err := c.JSONBody()
	body, isObj := bodyVal.(Obj)
	if err != nil || !isObj {
		c.JSON(400, Obj{"error": "Invalid request body"})
		return
	}
	storefrontType, stOK := econStrictInt(body["StorefrontType"])
	purchasableID, piOK := econStrictInt(body["PurchasableItemId"])
	currencyType, curOK := econStrictInt(body["CurrencyType"])
	requestedPrice, prOK := econStrictInt(body["RequestedPrice"])
	if !stOK || !piOK || !curOK || !prOK {
		c.JSON(400, Obj{"error": "StorefrontType, PurchasableItemId, CurrencyType and RequestedPrice are required"})
		return
	}
	build, hasBuild := econAuthedBuild(c)
	items := econLoadStorefrontItems(strconv.Itoa(storefrontType), build, hasBuild)
	item := econStorefrontItemByID(items, purchasableID)
	if item == nil {
		c.JSON(404, Obj{"error": "Item not found"})
		return
	}
	price, status := econPriceCheck(item, currencyType, IsPlus(claims), requestedPrice)
	if status == "no-currency" {
		c.JSON(400, Obj{"error": "Currency type not available for this item"})
		return
	}
	if status == "mismatch" {
		c.JSON(409, Obj{"error": "Price has changed"})
		return
	}
	if !econIsSpendable(currencyType) {
		c.JSON(400, Obj{"error": "Currency type is not spendable"})
		return
	}
	gift := AsObj(body["Gift"])
	receiverID := econGiftRequestReceiver(gift, accountID)
	fromPlayerID := econGiftRequestSender(gift, accountID)
	message := econGiftMessage(gift)
	giftContext := econGiftRequestContext(gift)
	if receiverID != accountID && !econAccountExists(receiverID) {
		c.JSON(404, Obj{"error": "No such player to gift to"})
		return
	}
	balance := econTokenBalance(accountID, currencyType, econAllPlatforms)
	if balance < price {
		c.JSON(400, Obj{"error": "Insufficient balance"})
		return
	}
	newBalance := econSetTokenBalance(accountID, balance-price, currencyType, econAllPlatforms)
	drop := AsObj(item["GiftDrop"])
	if drop == nil {
		drop = Obj{}
	}
	granted := econGrantGiftDrop(receiverID, drop, message, econGrantOptions{
		fromID: fromPlayerID, giftContext: giftContext,
	})
	if receiverID != accountID {
		econPushGiftReceived(receiverID, granted.Box)
	}
	if price != 0 {
		Notify("StorefrontBalancePurchase", []int{accountID}, Obj{
			"BalanceAddType": 1400, "Delta": -price, "Balance": newBalance,
			"Platform": econAllPlatforms, "CurrencyType": currencyType,
		})
	}
	data := econGiftFrameToBalanceData(granted, fromPlayerID, message, giftContext)
	c.OK(Obj{
		"BalanceUpdates": []any{Obj{"UpdateResponse": 0, "Data": []any{data}}},
		"Balance":        -price,
		"CurrencyType":   currencyType,
		"BalanceType":    econAllPlatforms,
	})
}

// econBulkMethod mirrors toPurchaseMethodId.
func econBulkMethod(raw any) Obj {
	id := AsObj(raw)
	methodType := 0
	if id != nil {
		if v, ok := econStrictInt(id["Type"]); ok {
			methodType = v
		}
	}
	var numberVal any
	if id != nil {
		if v, ok := econStrictInt(id["NumberId"]); ok {
			numberVal = v
		}
	}
	var guidVal any
	if id != nil {
		if s, ok := id["Guid"].(string); ok {
			guidVal = s
		}
	}
	return Obj{"Type": methodType, "NumberId": numberVal, "Guid": guidVal}
}

func econBulkFailure(idx int, method Obj, code int, msg string) Obj {
	return Obj{"idx": idx, "ok": false, "method": method, "code": code, "error": msg}
}

func econHPostItemsBulkpurchase(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	refuse := func(msg string, status int) {
		c.JSON(status, Obj{"Success": false, "Error": msg, "error_id": nil, "Value": nil})
	}
	bodyVal, err := c.JSONBody()
	body, isObj := bodyVal.(Obj)
	if err != nil || !isObj {
		refuse("Invalid request body", 400)
		return
	}
	lines, linesOK := body["PurchaseItemRequests"].([]any)
	if !linesOK || len(lines) == 0 {
		refuse("PurchaseItemRequests must be a non-empty array", 400)
		return
	}
	storefrontType, stOK := econStrictInt(body["StorefrontType"])
	currencyType, curOK := econStrictInt(body["CurrencyType"])
	if !stOK || !curOK {
		refuse("StorefrontType and CurrencyType are required", 400)
		return
	}
	if !econIsSpendable(currencyType) {
		refuse("Currency type is not spendable", 400)
		return
	}
	allowPartial, _ := body["AllowPartialSuccess"].(bool)
	skipGiftBox, _ := body["BypassGiftPackages"].(bool)
	subscriber := IsPlus(claims)
	build, hasBuild := econAuthedBuild(c)
	bagCatalog, bagExists := econLoadStorefront(strconv.Itoa(storefrontType), build, hasBuild)
	bagItems := []Obj{}
	if bagExists {
		bagItems = econStorefrontItems(bagCatalog)
	}

	resolved := make([]Obj, 0, len(lines))
	for idx, lineAny := range lines {
		line := AsObj(lineAny)
		if line == nil {
			line = Obj{}
		}
		method := econBulkMethod(line["ItemPurchaseMethodId"])
		if v, exists := line["CouponConsumablePlayerMappingId"]; exists && v != nil {
			resolved = append(resolved, econBulkFailure(idx, method, 5, "Coupons are not supported"))
			continue
		}
		count := 1
		if v, exists := line["DuplicateItemCount"]; exists && v != nil {
			n, isInt := econStrictInt(v)
			if !isInt || n < 1 {
				resolved = append(resolved, econBulkFailure(idx, method, 7, "DuplicateItemCount must be a positive integer"))
				continue
			}
			count = n
		}
		gift := AsObj(line["Gift"])
		if econAsInt(method["Type"], 0) == 1 {
			guid, isStr := method["Guid"].(string)
			item := StoreCustomItem(guid)
			if !isStr || guid == "" || item == nil || econAsInt(item["Accessibility"], 0) == 0 {
				resolved = append(resolved, econBulkFailure(idx, method, 4, "Item not found"))
				continue
			}
			receiverID := econGiftRequestReceiver(gift, accountID)
			if creator := econAsInt(item["CreatorAccountId"], 0); creator == receiverID {
				msg := "The recipient created this item"
				if receiverID == accountID {
					msg = "Cannot buy your own item"
				}
				resolved = append(resolved, econBulkFailure(idx, method, 8, msg))
				continue
			}
			if econOwnsCustomAvatarItem(receiverID, guid) {
				resolved = append(resolved, econBulkFailure(idx, method, 3, "Already owned"))
				continue
			}
			if econAsInt(item["PurchaseCurrencyType"], 2) != 2 {
				resolved = append(resolved, econBulkFailure(idx, method, 4, "This item is earned in its game's store, not sold for tokens"))
				continue
			}
			if currencyType != 2 {
				resolved = append(resolved, econBulkFailure(idx, method, 4, "Currency type not available for this item"))
				continue
			}
			if count != 1 {
				resolved = append(resolved, econBulkFailure(idx, method, 7, "This item can only be bought once per line"))
				continue
			}
			price, isInt := econStrictInt(item["Price"])
			req, reqInt := econStrictInt(line["RequestedPrice"])
			if !isInt || !reqInt || req != price {
				msg := "Price has changed"
				if !reqInt {
					msg = "RequestedPrice is required"
				}
				resolved = append(resolved, econBulkFailure(idx, method, 6, msg))
				continue
			}
			resolved = append(resolved, Obj{
				"idx": idx, "ok": true, "kind": "custom", "method": method,
				"item": item, "price": price, "count": 1, "gift": gift,
			})
			continue
		}
		if econAsInt(method["Type"], 0) != 0 || method["NumberId"] == nil {
			resolved = append(resolved, econBulkFailure(idx, method, 4, "Only storefront item ids and custom avatar item guids can be bought"))
			continue
		}
		if !bagExists {
			resolved = append(resolved, econBulkFailure(idx, method, 4, "No such storefront"))
			continue
		}
		item := econStorefrontItemByID(bagItems, econAsInt(method["NumberId"], 0))
		if item == nil {
			resolved = append(resolved, econBulkFailure(idx, method, 4, "Item not found"))
			continue
		}
		drop := AsObj(item["GiftDrop"])
		if drop == nil {
			drop = Obj{}
		}
		if count > 1 && econText(drop["ConsumableItemDesc"]) == "" {
			resolved = append(resolved, econBulkFailure(idx, method, 7, "This item can only be bought once per line"))
			continue
		}
		price, status := econPriceCheck(item, currencyType, subscriber, line["RequestedPrice"])
		if status == "no-currency" {
			resolved = append(resolved, econBulkFailure(idx, method, 4, "Currency type not available for this item"))
			continue
		}
		if status == "mismatch" {
			msg := "Price has changed"
			if _, reqInt := econStrictInt(line["RequestedPrice"]); !reqInt {
				msg = "RequestedPrice is required"
			}
			resolved = append(resolved, econBulkFailure(idx, method, 6, msg))
			continue
		}
		resolved = append(resolved, Obj{
			"idx": idx, "ok": true, "kind": "catalog", "method": method,
			"item": item, "drop": drop, "price": price, "count": count, "gift": gift,
		})
	}

	buyable := []Obj{}
	copies := 0
	for _, line := range resolved {
		if Truthy(line["ok"]) {
			buyable = append(buyable, line)
			copies += econAsInt(line["count"], 0)
		}
	}
	if copies > econBulkPurchaseCap {
		refuse("A bulk purchase is capped at 200 items", 400)
		return
	}
	var firstFailure Obj
	for _, line := range resolved {
		if !Truthy(line["ok"]) {
			firstFailure = line
			break
		}
	}
	if !allowPartial && firstFailure != nil {
		refuse(econText(firstFailure["error"]), 200)
		return
	}
	seenRecipients := map[int]bool{}
	for _, line := range buyable {
		gift := AsObj(line["gift"])
		if gift == nil {
			continue
		}
		to, isInt := econStrictInt(gift["ToPlayerId"])
		if isInt && to != accountID && !seenRecipients[to] {
			seenRecipients[to] = true
			if !econAccountExists(to) {
				refuse("No such player to gift to", 404)
				return
			}
		}
	}

	balance := econTokenBalance(accountID, currencyType, econAllPlatforms)
	affordable := []Obj{}
	total := 0
	for _, line := range buyable {
		cost := econAsInt(line["price"], 0) * econAsInt(line["count"], 0)
		if cost > 0 && total+cost > balance {
			continue
		}
		total += cost
		affordable = append(affordable, line)
	}
	if !allowPartial && len(affordable) != len(buyable) {
		refuse("Insufficient balance", 200)
		return
	}
	if len(affordable) == 0 {
		if firstFailure != nil {
			refuse(econText(firstFailure["error"]), 200)
		} else {
			refuse("Insufficient balance", 200)
		}
		return
	}
	newBalance := balance
	if total > 0 {
		newBalance = econSetTokenBalance(accountID, balance-total, currencyType, econAllPlatforms)
	}

	bought := map[int]bool{}
	for _, line := range affordable {
		bought[econAsInt(line["idx"], 0)] = true
	}
	packages := map[int]any{}
	for _, line := range affordable {
		idx := econAsInt(line["idx"], 0)
		gift := AsObj(line["gift"])
		receiverID := econGiftRequestReceiver(gift, accountID)
		fromPlayerID := econGiftRequestSender(gift, accountID)
		message := econGiftMessage(gift)
		giftContext := econGiftRequestContext(gift)
		count := econAsInt(line["count"], 1)
		price := econAsInt(line["price"], 0)
		if line["kind"] == "custom" {
			item := AsObj(line["item"])
			itemID := econText(item["CustomAvatarItemId"])
			econGrantCustomAvatarItem(receiverID, itemID, fromPlayerID)
			if price > 0 {
				creatorID := econAsInt(item["CreatorAccountId"], 0)
				creatorBalance := econTokenBalance(creatorID, currencyType, econAllPlatforms)
				creatorBalance = econSetTokenBalance(creatorID, creatorBalance+price, currencyType, econAllPlatforms)
				Notify("StorefrontBalanceUpdate", []int{creatorID}, Obj{
					"Balance": creatorBalance, "CurrencyType": currencyType, "Platform": econAllPlatforms,
				})
			}
			if skipGiftBox {
				packages[idx] = nil
				continue
			}
			content := econBuildCustomGiftContent(itemID, message, fromPlayerID, giftContext)
			box := econNewGiftBox(receiverID, content)
			if receiverID != accountID {
				econPushGiftReceived(receiverID, box)
			}
			packages[idx] = econGiftPackageFrame(econAsInt(box["Id"], 0), receiverID, content)
			continue
		}
		drop := AsObj(line["drop"])
		granted := econGrantGiftDrop(receiverID, drop, message, econGrantOptions{
			copies: count, skipGiftBox: skipGiftBox, fromID: fromPlayerID, giftContext: giftContext,
		})
		if receiverID != accountID && !skipGiftBox && granted.Box != nil {
			econPushGiftReceived(receiverID, granted.Box)
		}
		if skipGiftBox {
			packages[idx] = nil
		} else {
			packages[idx] = econMakeGiftPackage(granted.Box, receiverID)
		}
	}

	updates := make([]any, 0, len(resolved))
	for _, line := range resolved {
		idx := econAsInt(line["idx"], 0)
		method := AsObj(line["method"])
		if !Truthy(line["ok"]) {
			updates = append(updates, Obj{
				"UpdateResponse": econAsInt(line["code"], 0),
				"Data": Obj{
					"GiftPackage":       nil,
					"PurchasableItemId": method["NumberId"],
					"CustomAvatarItem":  nil,
				},
			})
			continue
		}
		sold := bought[idx]
		var pkg any
		var custom any
		if sold {
			pkg = packages[idx]
			if line["kind"] == "custom" {
				custom = line["item"]
			}
		}
		code := 0
		if !sold {
			code = 2
		}
		updates = append(updates, Obj{
			"UpdateResponse": code,
			"Data": Obj{
				"GiftPackage":       pkg,
				"PurchasableItemId": method["NumberId"],
				"CustomAvatarItem":  custom,
			},
		})
	}
	if total > 0 {
		Notify("StorefrontBalancePurchase", []int{accountID}, Obj{
			"BalanceAddType": 1400, "Delta": -total, "Balance": newBalance,
			"Platform": econAllPlatforms, "CurrencyType": currencyType,
		})
	}
	c.OK(Obj{
		"Success":  true,
		"Error":    nil,
		"error_id": nil,
		"Value": Obj{
			"Balance":        newBalance,
			"CurrencyType":   currencyType,
			"Platform":       econAllPlatforms,
			"BalanceUpdates": updates,
		},
	})
}

// ---------------------------------------------------------------------------
// Catalog rows from the served 2025 storefront
// ---------------------------------------------------------------------------

// econCatalogAvatarItems mirrors the econ catalog rows of kind avatar_item
// loaded from sf3-2025.json, projected to CatalogAvatarItem.
func econCatalogAvatarItems() []any {
	items := econLoadStorefrontItems("3", econLegacyClientBuild+1, true)
	out := make([]any, 0)
	for _, item := range items {
		drop := AsObj(item["GiftDrop"])
		if drop == nil {
			continue
		}
		desc := econText(drop["AvatarItemDesc"])
		if desc == "" {
			continue
		}
		row := Obj{
			"AvatarItemDesc":   desc,
			"AvatarItemType":   econAsInt(drop["AvatarItemType"], 0),
			"PlatformMask":     -1,
			"FriendlyName":     econText(drop["FriendlyName"]),
			"Tooltip":          drop["Tooltip"],
			"Rarity":           econAsInt(drop["Rarity"], 0),
			"TagList":          drop["TagList"],
			"AvatarItemId":     econAsInt(drop["AvatarItemId"], 0),
			"IsBaseAvatarItem": false,
		}
		if thumb, ok := drop["ThumbnailImageName"]; ok && thumb != nil {
			row["ThumbnailImage"] = thumb
		}
		out = append(out, row)
	}
	return out
}
