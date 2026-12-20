package main

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func econBSanitize(s string) string { return ProfanitySanitize(s, "*", false) }

func econBObjOrEmpty(v any) Obj {
	if o, ok := v.(Obj); ok {
		return o
	}
	return Obj{}
}

func econBValuesEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

// econBIsInt mirrors python isinstance(v, int) (bool is an int subclass).
func econBIsInt(v any) bool {
	switch t := v.(type) {
	case bool, int, int64:
		return true
	case json.Number:
		_, err := t.Int64()
		return err == nil
	}
	return false
}

func econBIsIntNonBool(v any) bool {
	if _, isBool := v.(bool); isBool {
		return false
	}
	return econBIsInt(v)
}

// econBValueEqInt mirrors python `value == target_int` across JSON types.
func econBValueEqInt(v any, target int) bool {
	switch t := v.(type) {
	case bool:
		if t {
			return target == 1
		}
		return target == 0
	case int:
		return t == target
	case int64:
		return int(t) == target
	case float64:
		return t == float64(target)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n) == target
		}
		f, err := t.Float64()
		return err == nil && f == float64(target)
	}
	return false
}

// econBIsDashDigits mirrors python s.lstrip("-").isdigit().
func econBIsDashDigits(s string) bool {
	return IsDigitStr(strings.TrimLeft(s, "-"))
}

func econBIntsToAny(in []int) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

func econBObjsToAny(in []Obj) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

// econBStrOrEmpty mirrors python str(v or "").
func econBStrOrEmpty(v any) string {
	if !Truthy(v) {
		return ""
	}
	return AsStr(v)
}

func econBInventionIDString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return AsStr(v)
}

// econBGrantObj adapts core AddXP's (progression, gained) to the python
// add_xp dict shape econGrantLevelGifts expects.
func econBGrantObj(accountID, xp int) Obj {
	prog, gained := AddXP(accountID, xp)
	return Obj{"progression": prog, "levelsGained": gained}
}

func registerEcon2(r *Router) {
	r.Get("/econ/roomInventory/room/{roomId}", econHGetRoomInventory)
	r.Post("/econ/roomInventory/room/{roomId}", econHPostRoomInventoryItem)
	r.Put("/econ/roomInventory/items/{roomId}/{originId}", econHPutRoomInventoryItem)
	r.Delete("/econ/roomInventory/items/{roomId}/{originId}", econHDeleteRoomInventoryItem)
	r.Post("/econ/roomInventory/v2/award", econHPostRoomInventoryAward)
	r.Get("/econ/roomInventory/room/{roomId}/player", econHGetRoomInventoryPlayer)
	r.Get("/econ/roomInventoryItemTags/room/{roomId}", econHGetRoomInventoryTags)
	r.Get("/econ/roomOffer/room/{roomId}", econHGetRoomOffers)
	r.Get("/econ/roomOffer/room/{roomId}/purchaseCounts", econHGetRoomOfferPurchaseCounts)
	r.Get("/econ/roomOffer/room/{roomId}/recentPurchases", econHGetRoomOfferRecentPurchases)
	r.Post("/econ/roomOffer/room/{roomId}", econHPostRoomOffer)
	r.Get("/econ/roomGiftDropShops/room/{roomId}", econHGetRoomGiftDropShops)
	r.Get("/econ/roomEconConfig/{roomId}", econHGetRoomEconConfig)
	r.Get("/paintball-battle-pass/config", econHGetPaintballBattlePassConfig)
	r.Post("/api/timedCurrencyGrants/update", econHPostTimedCurrencyGrantsUpdate)
	r.Post("/api/distanceMovedRewardTracks/distance", econHPostDistanceMoved)
	r.Get("/api/ugcPurchasables/v1/items/room/{roomId}", econHGetUgcPurchasablesForRoom)
	r.Post("/api/ugcPurchasables/v1/items/bulk", econHPostUgcPurchasablesBulk)
	r.Post("/api/items/purchaseInfos", econHPostItemsPurchaseInfos)
	r.Post("/api/storefronts/v1/purchasableitems", econHPostStorefrontPurchasableItems)
	r.Get("/api/storefronts/v4/balance/{currencyType}", econHGetStorefrontBalance)
	r.Get("/api/storefronts/v3/giftdropstore/{id}", econHGetGiftDropStore)
	r.Post("/api/storefronts/v2/buyItem", econHPostStorefrontBuyItem)
	r.Post("/api/items/bulkpurchase", econHPostItemsBulkpurchase)
	r.Get("/api/storefronts/v2/buyInvention", econHGetStorefrontBuyInvention)
	r.Post("/api/storefronts/v3/buyInvention", econHPostStorefrontBuyInvention)
	r.Get("/api/storefronts/v1/adcarouselitems", econHGetAdCarouselItems)
	r.Get("/api/purchasePromotions/v2/promotion", econHGetPurchasePromotion)
	r.Get("/api/challenge/v2/getCurrent", econHGetChallengeCurrent)
	r.Post("/api/challenge/v2/updateProgress", econHPostChallengeUpdateProgress)
	r.Get("/api/gamerewards/v1/pending", econHGetGameRewardsPending)
	r.Post("/api/gamerewards/v1/request", econHPostGameRewardsRequest)
	r.Get("/api/roomkeys/v1/mine", econHGetRoomKeysMine)
	r.Get("/api/roomkeys/v1/room", econHGetRoomKeysForRoom)
	r.Post("/api/roomkeys/v1/create", econHPostRoomKeyCreate)
	r.Put("/api/roomkeys/v1/updateAll", econHPutRoomKeyUpdate)
	r.Get("/api/storefronts/v1/buyRoomKey", econHGetBuyRoomKey)
	r.Post("/api/storefronts/v1/PurchaseRoomKeyWithCurrency", econHPostPurchaseRoomKeyWithCurrency)
	r.Post("/api/roomkeys/v1/awardbulk", econHPostRoomKeysAwardBulk)
	r.Post("/api/roomkeys/v1/owns/bulk", econHPostRoomKeysOwnsBulk)
	r.Get("/api/CampusCard/v1/SignUpBonus", econHGetCampusCardSignUpBonus)
	r.Post("/api/CampusCard/v1/UpdateAndGetSubscription", econHPostCampusCardSubscription)
	r.Get("/api/subscriptionseasons/v1/seasons/current", econHGetCurrentSubscriptionSeason)
	r.Get("/api/makerai/checkfreetrialeligibility", econHGetMakerAiFreeTrialEligibility)
	r.Get("/api/incentivizedreferrals/progress", econHGetReferralProgress)
	r.Get("/api/influencerpartnerprogram/influencers", econHGetInfluencers)
	r.Get("/api/influencerpartnerprogram/influencer", econHGetInfluencer)
	r.Get("/api/influencerpartnerprogram/myinfluencer", econHGetMyInfluencer)
	r.Post("/api/influencerpartnerprogram/support", econHPostInfluencerSupport)
	r.Post("/api/influencerpartnerprogram/remove", econHPostInfluencerRemove)
}

func econHGetRoomInventory(c *Ctx) {
	views := make([]any, 0)
	for _, item := range econRoomItems(c.Param("roomId")) {
		views = append(views, econRoomItemView(item))
	}
	c.OK(econShape("getEconRoomInventoryRoomByRoomId", views))
}

func econHPostRoomInventoryItem(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.OK(econEnvelope("postEconRoomInventoryRoomByRoomId", nil, false, "Invalid body"))
		return
	}
	roomID := econAsInt(c.Param("roomId"), 0)
	econClaimRoom(roomID, accountID)
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	originID := econText(econField(body, "OriginId", nil), "")
	var existing Obj
	if originID != "" {
		existing = econFind("econ_room_inventory_items", roomID, originID)
	}
	createdAt := ""
	if originID != "" && existing != nil {
		createdAt = econText(existing["CreatedAt"], "")
	} else if originID != "" && existing == nil && func() bool {
		for _, item := range econRecords("econ_room_inventory_items") {
			if econText(item["OriginId"], "") == originID {
				return true
			}
		}
		return false
	}() {
		c.OK(econEnvelope("postEconRoomInventoryRoomByRoomId", nil, false, "Item belongs to another room"))
		return
	} else {
		originID = UUID4()
		createdAt = econNow()
	}
	validTags := map[int]bool{}
	for _, tag := range econRoomTags(c.Param("roomId")) {
		validTags[econAsInt(tag["TagId"], 0)] = true
	}
	tagIDs := make([]any, 0)
	for _, value := range econAsList(econField(body, "TagIds", nil)) {
		if iv := econAsInt(value, 0); validTags[iv] {
			tagIDs = append(tagIDs, iv)
		}
	}
	newIDs, newTags := econApplyNewTags(c.Param("roomId"), econField(body, "NewTags", nil))
	record := Obj{
		"OriginId":    originID,
		"RoomId":      roomID,
		"Name":        econBSanitize(econText(econField(body, "Name", "New item"), "")),
		"Description": econBSanitize(econText(econField(body, "Description", nil), "")),
		"ImageName":   econField(body, "ImageName", nil),
		"CreatedAt":   createdAt,
		"ModifiedAt":  econNow(),
		"Properties":  econField(body, "Properties", nil),
		"TagIds":      append(tagIDs, econBIntsToAny(newIDs)...),
		"NewTags":     econBObjsToAny(newTags),
		"IconShape":   econAsInt(econField(body, "IconShape", nil), 0),
		"IconColor":   econAsInt(econField(body, "IconColor", nil), 0),
	}
	econSave("econ_room_inventory_items", roomID, originID, record)
	c.OK(econEnvelope("postEconRoomInventoryRoomByRoomId", econRoomItemView(record), true, nil))
}

func econHPutRoomInventoryItem(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.OK(econEnvelope("putEconRoomInventoryItemsByRoomIdByOriginId", nil, false, "Invalid body"))
		return
	}
	roomID := econAsInt(c.Param("roomId"), 0)
	originID := c.Param("originId")
	record := econFind("econ_room_inventory_items", roomID, originID)
	if record == nil {
		c.OK(econEnvelope("putEconRoomInventoryItemsByRoomIdByOriginId", nil, false, "Unknown item"))
		return
	}
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	for _, key := range []string{"Name", "Description", "ImageName", "Properties", "IconShape", "IconColor"} {
		if _, present := body[key]; present {
			value := econField(body, key, nil)
			if key == "Name" || key == "Description" {
				record[key] = econBSanitize(econText(value, ""))
			} else {
				record[key] = value
			}
		}
	}
	if _, present := body["TagIds"]; present {
		validTags := map[int]bool{}
		for _, tag := range econRoomTags(c.Param("roomId")) {
			validTags[econAsInt(tag["TagId"], 0)] = true
		}
		tagIDs := make([]any, 0)
		for _, value := range econAsList(body["TagIds"]) {
			if iv := econAsInt(value, 0); validTags[iv] {
				tagIDs = append(tagIDs, iv)
			}
		}
		record["TagIds"] = tagIDs
	}
	newIDs, newTags := econApplyNewTags(c.Param("roomId"), econField(body, "NewTags", nil))
	record["TagIds"] = append(econAsList(record["TagIds"]), econBIntsToAny(newIDs)...)
	record["NewTags"] = econBObjsToAny(newTags)
	record["ModifiedAt"] = econNow()
	econSave("econ_room_inventory_items", roomID, originID, record)
	c.OK(econEnvelope("putEconRoomInventoryItemsByRoomIdByOriginId", econRoomItemView(record), true, nil))
}

func econHDeleteRoomInventoryItem(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	roomID := econAsInt(c.Param("roomId"), 0)
	originID := c.Param("originId")
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	econDrop("econ_room_inventory_items", roomID, originID)
	for _, holding := range econRecords("econ_room_inventory_holdings") {
		if econAsInt(holding["RoomId"], 0) == roomID && econBValuesEqual(holding["RoomInventoryItemOriginId"], originID) {
			econDrop("econ_room_inventory_holdings", holding["AccountId"], roomID, originID)
		}
	}
	c.OK(econShape("deleteEconRoomInventoryItemsByRoomIdByOriginId", Obj{"Success": true, "Error": nil, "error_id": nil}))
}

func econHPostRoomInventoryAward(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	var entries []any
	if list, isList := bodyAny.([]any); isList {
		entries = list
	} else {
		entries = econAsList(econField(bodyAny, "Requests", nil))
	}
	results := make([]any, 0)
	for _, entryAny := range entries {
		entry, isDict := entryAny.(Obj)
		if !isDict {
			continue
		}
		roomID := econAsInt(econField(entry, "RoomId", nil), 0)
		originID := econText(econField(entry, "RoomInventoryItemOriginId", nil), "")
		item := econFind("econ_room_inventory_items", roomID, originID)
		quantity := econField(entry, "Quantity", nil)
		if item == nil || !econBIsInt(quantity) {
			results = append(results, Obj{"Result": 1, "PlayerRoomInventoryItem": nil})
			continue
		}
		holding := econFind("econ_room_inventory_holdings", accountID, roomID, originID)
		if holding == nil {
			holding = Obj{
				"RoomId":                    roomID,
				"RoomInventoryItemOriginId": originID,
				"AccountId":                 accountID,
				"Count":                     0,
				"ConcurrencyCode":           "",
				"CreatedAt":                 econNow(),
			}
		}
		newCount := econAsInt(holding["Count"], 0) + AsInt(quantity, 0)
		if newCount < 0 {
			newCount = 0
		}
		holding["Count"] = newCount
		codes := econField(entry, "ConcurrencyCodes", nil)
		holding["ConcurrencyCode"] = econText(econField(codes, "NewConcurrencyCode", nil), "")
		holding["ModifiedAt"] = econNow()
		econSave("econ_room_inventory_holdings", accountID, roomID, originID, holding)
		results = append(results, Obj{
			"Result": 0,
			"PlayerRoomInventoryItem": Obj{
				"RoomId":                    roomID,
				"RoomInventoryItemOriginId": originID,
				"Count":                     holding["Count"],
				"ConcurrencyCode":           holding["ConcurrencyCode"],
				"CreatedAt":                 holding["CreatedAt"],
				"ModifiedAt":                holding["ModifiedAt"],
			},
		})
	}
	c.OK(econShape("postEconRoomInventoryV2Award", results))
}

func econHGetRoomInventoryPlayer(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	held := make([]any, 0)
	for _, item := range econRoomItems(c.Param("roomId")) {
		record := econFind("econ_room_inventory_holdings", accountID, item["RoomId"], item["OriginId"])
		if record != nil {
			held = append(held, record)
		}
	}
	c.OK(econShape("getEconRoomInventoryRoomByRoomIdPlayer", held))
}

func econHGetRoomInventoryTags(c *Ctx) {
	tags := make([]any, 0)
	for _, tag := range econRoomTags(c.Param("roomId")) {
		tags = append(tags, Obj{
			"TagId":      econAsInt(tag["TagId"], 0),
			"Name":       econText(tag["Name"], ""),
			"Properties": tag["Properties"],
		})
	}
	c.OK(econShape("getEconRoomInventoryItemTagsRoomByRoomId", tags))
}

func econRoomOffers(roomID any) []Obj {
	out := make([]Obj, 0)
	for _, record := range econRecords("econ_room_offers") {
		if econAsInt(record["RoomId"], 0) == econAsInt(roomID, 0) {
			out = append(out, record)
		}
	}
	return out
}

func econOfferDto(record Obj) Obj {
	return Obj{
		"Name":                     econText(record["Name"], ""),
		"Price":                    econAsInt(record["Price"], 0),
		"OriginId":                 econText(record["OriginId"], ""),
		"RoomId":                   econAsInt(record["RoomId"], 0),
		"CreatedAt":                econText(record["CreatedAt"], ""),
		"ModifiedAt":               econText(record["ModifiedAt"], ""),
		"Description":              econText(record["Description"], ""),
		"ImageName":                record["ImageName"],
		"HasDynamicPrice":          Truthy(record["HasDynamicPrice"]),
		"MinimumDynamicPrice":      record["MinimumDynamicPrice"],
		"MaximumDynamicPrice":      record["MaximumDynamicPrice"],
		"MaxNumPurchasesPerPlayer": record["MaxNumPurchasesPerPlayer"],
		"MaxCountPerPurchase":      econAsInt(record["MaxCountPerPurchase"], 1),
		"ItemMappings":             econAsList(record["ItemMappings"]),
		"AllowRename":              Truthy(record["AllowRename"]),
		"IsGiftable":               Truthy(record["IsGiftable"]),
		"Visibility":               econAsInt(record["Visibility"], 0),
		"PriceUnitId":              record["PriceUnitId"],
	}
}

func econHGetRoomOffers(c *Ctx) {
	offers := make([]any, 0)
	for _, item := range econRoomOffers(c.Param("roomId")) {
		offers = append(offers, econOfferDto(item))
	}
	c.OK(econShape("getEconRoomOfferRoomByRoomId", offers))
}

func econHGetRoomOfferPurchaseCounts(c *Ctx) {
	counts := make([]any, 0)
	for _, offer := range econRoomOffers(c.Param("roomId")) {
		n := 0
		for _, record := range econRecords("econ_offer_purchases") {
			if econBValuesEqual(record["OriginId"], offer["OriginId"]) {
				n++
			}
		}
		counts = append(counts, Obj{"OriginId": offer["OriginId"], "PurchaseCount": n})
	}
	c.OK(econShape("getEconRoomOfferRoomByRoomIdPurchaseCounts", counts))
}

func econHGetRoomOfferRecentPurchases(c *Ctx) {
	c.OK(econShape("getEconRoomOfferRoomByRoomIdRecentPurchases", Obj{"Value": make([]any, 0), "Success": true, "Error": nil, "error_id": nil}))
}

func econHPostRoomOffer(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.OK(econEnvelope("postEconRoomOfferRoomByRoomId", nil, false, "Invalid body"))
		return
	}
	roomID := econAsInt(c.Param("roomId"), 0)
	econClaimRoom(roomID, accountID)
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	originID := econText(econField(body, "OriginId", nil), "")
	var existing Obj
	if originID != "" {
		existing = econFind("econ_room_offers", roomID, originID)
	}
	createdAt := ""
	if originID != "" && existing != nil {
		createdAt = econText(existing["CreatedAt"], "")
	} else if originID != "" && existing == nil && func() bool {
		for _, item := range econRecords("econ_room_offers") {
			if econText(item["OriginId"], "") == originID {
				return true
			}
		}
		return false
	}() {
		c.OK(econEnvelope("postEconRoomOfferRoomByRoomId", nil, false, "Offer belongs to another room"))
		return
	} else {
		originID = UUID4()
		createdAt = econNow()
	}
	name := econText(econField(body, "Name", "New offer"), "")
	description := econText(econField(body, "Description", nil), "")
	if name == "" || len([]rune(name)) > 40 || len([]rune(description)) > 180 {
		c.OK(econEnvelope("postEconRoomOfferRoomByRoomId", nil, false, "Invalid name or description"))
		return
	}
	validItems := map[string]bool{}
	for _, item := range econRoomItems(c.Param("roomId")) {
		validItems[econText(item["OriginId"], "")] = true
	}
	mappings := make([]any, 0)
	for _, mappingAny := range econAsList(econField(body, "ItemMappings", nil)) {
		mapping, isDict := mappingAny.(Obj)
		if !isDict {
			continue
		}
		if econAsInt(econField(mapping, "ItemType", 1), 1) == 1 && validItems[econText(econField(mapping, "ItemOriginId", nil), "")] {
			count := econAsInt(econField(mapping, "Count", 1), 1)
			if count < 1 {
				count = 1
			}
			mappings = append(mappings, Obj{
				"ItemType":     1,
				"ItemOriginId": econText(econField(mapping, "ItemOriginId", nil), ""),
				"Count":        count,
			})
		}
	}
	price := econAsInt(econField(body, "Price", nil), 0)
	if price < 0 {
		price = 0
	}
	maxCount := econAsInt(econField(body, "MaxCountPerPurchase", 1), 1)
	if maxCount < 1 {
		maxCount = 1
	}
	record := Obj{
		"OriginId":                 originID,
		"RoomId":                   roomID,
		"Name":                     econBSanitize(name),
		"Description":              econBSanitize(description),
		"ImageName":                econField(body, "ImageName", nil),
		"Price":                    price,
		"HasDynamicPrice":          econAsBool(econField(body, "HasDynamicPrice", nil), false),
		"MinimumDynamicPrice":      econField(body, "MinimumDynamicPrice", nil),
		"MaximumDynamicPrice":      econField(body, "MaximumDynamicPrice", nil),
		"MaxNumPurchasesPerPlayer": econField(body, "MaxNumPurchasesPerPlayer", nil),
		"MaxCountPerPurchase":      maxCount,
		"ItemMappings":             mappings,
		"AllowRename":              econAsBool(econField(body, "AllowRename", nil), false),
		"IsGiftable":               econAsBool(econField(body, "IsGiftable", nil), false),
		"Visibility":               econAsInt(econField(body, "Visibility", nil), 0),
		"PriceUnitId":              econField(body, "PriceUnitId", nil),
		"CreatedAt":                createdAt,
		"ModifiedAt":               econNow(),
	}
	econSave("econ_room_offers", roomID, originID, record)
	c.OK(econEnvelope("postEconRoomOfferRoomByRoomId", econOfferDto(record), true, nil))
}

func econHGetRoomGiftDropShops(c *Ctx) {
	c.OK(econShape("getEconRoomGiftDropShopsRoomByRoomId", make([]any, 0)))
}

func econHGetRoomEconConfig(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	if !econBIsDashDigits(econText(c.Param("roomId"), "")) {
		c.Empty(400)
		return
	}
	c.OK(econShape("getEconRoomEconConfigByRoomId", Obj{"RoomId": econAsInt(c.Param("roomId"), 0), "EnableSortingTabs": false}))
}

func econHGetPaintballBattlePassConfig(c *Ctx) {
	c.OK(econShape("getPaintballBattlePassConfig", Obj{}))
}

func econHPostTimedCurrencyGrantsUpdate(c *Ctx) {
	econPayload(c)
	c.OK(econShape("postApiTimedCurrencyGrantsUpdate", Obj{}))
}

func econHPostDistanceMoved(c *Ctx) {
	econPayload(c)
	c.Empty(200)
}

func econHGetUgcPurchasablesForRoom(c *Ctx) {
	roomID := econAsInt(c.Param("roomId"), 0)
	items := make([]any, 0)
	for _, key := range econRecords("econ_room_keys") {
		if econAsInt(key["RoomId"], 0) != roomID {
			continue
		}
		items = append(items, Obj{
			"ItemType":           0,
			"ItemId":             econText(key["ReplicationId"], ""),
			"Name":               econText(key["Name"], ""),
			"Description":        econText(key["Description"], ""),
			"ImageName":          key["ImageName"],
			"RoomId":             roomID,
			"Price":              econAsInt(key["Price"], 0),
			"PurchaseCurrencyId": key["PurchaseCurrencyId"],
			"CreatedAt":          econText(key["CreatedAt"], ""),
			"ModifiedAt":         econText(key["ModifiedAt"], ""),
		})
	}
	for _, consumable := range econRecords("econ_room_consumables") {
		if econAsInt(consumable["RoomId"], 0) != roomID {
			continue
		}
		items = append(items, Obj{
			"ItemType":           1,
			"ItemId":             econText(consumable["RoomConsumableId"], ""),
			"Name":               econText(consumable["Name"], ""),
			"Description":        econText(consumable["Description"], ""),
			"ImageName":          consumable["ImageName"],
			"RoomId":             roomID,
			"Price":              econAsInt(consumable["Price"], 0),
			"PurchaseCurrencyId": consumable["PurchaseCurrencyId"],
			"CreatedAt":          econText(consumable["CreatedAt"], ""),
			"ModifiedAt":         econText(consumable["ModifiedAt"], ""),
		})
	}
	for _, offer := range econRecords("econ_room_currency_offers") {
		currency := econFind("econ_room_currencies", offer["CurrencyId"])
		if currency == nil || econAsInt(currency["RoomId"], 0) != roomID {
			continue
		}
		items = append(items, Obj{
			"ItemType":           3,
			"ItemId":             econText(offer["CurrencyPurchaseOfferId"], ""),
			"Name":               econText(offer["Name"], ""),
			"Description":        econText(currency["Description"], ""),
			"ImageName":          nil,
			"RoomId":             roomID,
			"Price":              econAsInt(offer["Price"], 0),
			"PurchaseCurrencyId": nil,
			"CreatedAt":          econText(offer["ModifiedAt"], ""),
			"ModifiedAt":         econText(offer["ModifiedAt"], ""),
		})
	}
	c.OK(econShape("getApiUgcPurchasablesV1ItemsRoomByRoomId", items))
}

func econHPostUgcPurchasablesBulk(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	_, isObj := bodyAny.(Obj)
	idsVal := econField(bodyAny, "Ids", nil)
	ids, isList := idsVal.([]any)
	if !isObj || !isList {
		c.Empty(400)
		return
	}
	roomID := econAsInt(econField(bodyAny, "RoomId", nil), 0)
	items := make([]any, 0)
	for _, identifierAny := range ids {
		identifier, isDict := identifierAny.(Obj)
		if !isDict || econAsInt(econField(identifier, "itemType", nil), 0) != 3 {
			continue
		}
		itemID := econText(econField(identifier, "itemId", nil), "")
		record := econCustomAvatarItem(itemID)
		if !Truthy(record) {
			continue
		}
		items = append(items, Obj{
			"ItemType":           3,
			"ItemId":             itemID,
			"Name":               econText(record["Name"], ""),
			"Description":        econText(record["Description"], ""),
			"ImageName":          econText(record["ImageName"], ""),
			"RoomId":             roomID,
			"Price":              econAsInt(record["Price"], 0),
			"PurchaseCurrencyId": record["PurchaseCurrencyId"],
			"CreatedAt":          econText(record["CreatedAt"], ""),
			"ModifiedAt":         econText(record["ModifiedAt"], ""),
		})
	}
	c.OK(econShape("postApiUgcPurchasablesV1ItemsBulk", items))
}

func econHPostItemsPurchaseInfos(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	_, isObj := bodyAny.(Obj)
	idsVal := econField(bodyAny, "Ids", nil)
	ids, isList := idsVal.([]any)
	if !isObj || !isList {
		c.Empty(400)
		return
	}
	infos := make([]any, 0)
	for _, identifierAny := range ids {
		identifier, isDict := identifierAny.(Obj)
		if !isDict || econAsInt(econField(identifier, "itemType", nil), 0) != 3 {
			continue
		}
		itemID := econText(econField(identifier, "itemId", nil), "")
		record := econCustomAvatarItem(itemID)
		info := StorePurchaseInfo(itemID)
		if record == nil && info == nil {
			continue
		}
		if info == nil {
			info = Obj{
				"ItemId":           Obj{"itemType": 3, "itemId": itemID},
				"PurchaseMethodId": Obj{"Type": 1, "NumberId": nil, "Guid": itemID},
				"Prices": []any{Obj{
					"CurrencyType":       2,
					"Price":              econAsInt(record["Price"], 0),
					"StorefrontSaleData": nil,
				}},
				"NewUntil":                   nil,
				"AvailableAt":                nil,
				"AvailableUntil":             nil,
				"CanBeGifted":                Truthy(record["IsGiftable"]),
				"CanApplySubscriberDiscount": true,
				"SubscribersOnly":            false,
				"IsFeatured":                 false,
			}
		}
		infos = append(infos, info)
	}
	c.OK(econShape("postApiItemsPurchaseInfos", infos))
}

func econHPostStorefrontPurchasableItems(c *Ctx) {
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	if !isObj {
		c.Empty(400)
		return
	}
	ids := econField(body, "PurchasableItemIds", nil)
	if ids == nil {
		c.OK(econShape("postApiStorefrontsV1Purchasableitems", make([]any, 0)))
		return
	}
	idsList, isList := ids.([]any)
	if !isList {
		c.Empty(400)
		return
	}
	c.OK(econShape("postApiStorefrontsV1Purchasableitems", StoreListings(idsList)))
}

func econHGetStorefrontBalance(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	if !econBIsDashDigits(econText(c.Param("currencyType"), "")) {
		c.Empty(400)
		return
	}
	currencyType := econAsInt(c.Param("currencyType"), 0)
	balance := econTokenBalance(accountID, currencyType, -2)
	c.OK(econShape("getApiStorefrontsV4BalanceByCurrencyType", []any{Obj{"CurrencyType": currencyType, "Platform": -2, "Balance": balance}}))
}

func econStorefrontBuild(c *Ctx) (int, bool) {
	scheme, token, _ := strings.Cut(c.R.Header.Get("Authorization"), " ")
	// python partition(" ") keeps remainder (incl. further spaces) as token.
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "bearer") || token == "" {
		return 0, false
	}
	claims := DecodeJWT(token)
	if len(claims) == 0 {
		return 0, false
	}
	var version any
	if recRoom, isObj := claims["rn"].(Obj); isObj {
		version = recRoom["ver"]
	} else {
		version = claims["rn.ver"]
	}
	if version == nil || version == "" {
		version = claims["ver"]
	}
	s := ""
	if Truthy(version) {
		s = AsStr(version)
	}
	digits := ""
	for _, ch := range s {
		if !unicode.IsDigit(ch) {
			break
		}
		digits += string(ch)
	}
	if digits == "" {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

func econHGetGiftDropStore(c *Ctx) {
	if econText(c.Param("id"), "") != "3" {
		c.Empty(404)
		return
	}
	build, hasBuild := econStorefrontBuild(c)
	name := "sf3-2025.json"
	if hasBuild && build <= 20230414 {
		name = "sf3.json"
	}
	raw, ok := ReadStatic("storefronts/" + name)
	if !ok {
		c.Empty(404)
		return
	}
	parsed, err := DecodeJSONBytes(raw)
	if err != nil {
		c.Empty(404)
		return
	}
	catalog := econBObjOrEmpty(parsed)
	c.OK(econShape("getApiStorefrontsV3GiftdropstoreById", catalog))
}

func econHPostStorefrontBuyItem(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	if !isObj || !econBIsInt(econField(body, "PurchasableItemId", nil)) {
		c.OK(Obj{"error": "Invalid body"})
		return
	}
	itemID := econAsInt(econField(body, "PurchasableItemId", nil), 0)
	price := econAsInt(econField(body, "RequestedPrice", nil), 0)
	if price < 0 {
		price = 0
	}
	currencyType := econAsInt(econField(body, "CurrencyType", 2), 2)
	balance := econTokenBalance(accountID, currencyType, -2)
	if balance < price {
		c.JSON(400, Obj{"error": "Insufficient balance"})
		return
	}
	gift := econBObjOrEmpty(econField(body, "Gift", nil))
	recipient := econAsInt(econField(gift, "ToPlayerId", nil), accountID)
	if recipient == 0 {
		recipient = accountID
	}
	fromAccount := 1
	if len(gift) > 0 && !econAsBool(econField(gift, "Anonymous", nil), false) {
		fromAccount = accountID
	}
	balanceAfter := econSetTokenBalance(accountID, balance-price, currencyType, -2)
	econSave("econ_inventories", recipient, itemID, Obj{
		"AccountId":         recipient,
		"ItemId":            strconv.Itoa(itemID),
		"ItemType":          2,
		"PurchasableItemId": itemID,
		"PurchasedAt":       econNow(),
	})
	entry := econCatalogEntry(itemID)
	var data []any
	if entry != nil {
		granted := econBuyStorefrontListing(recipient, econBObjOrEmpty(entry["listing"]), gift, fromAccount)
		d := Obj{"PurchasableItemId": itemID}
		for k, v := range granted {
			d[k] = v
		}
		data = []any{d}
		if recipient != accountID {
			notifyObj := Obj{}
			for k, v := range d {
				notifyObj[k] = v
			}
			notifyObj["FromGiftDropId"] = 0
			notifyObj["Level"] = 0
			Notify("GiftPackageReceivedImmediate", []int{recipient}, notifyObj)
		}
	} else {
		box := econNewGiftBox(recipient, Obj{
			"PurchasableItemId": itemID,
			"Anonymous":         econAsBool(econField(gift, "Anonymous", nil), false),
			"Message":           econText(econField(gift, "Message", nil), ""),
		})
		data = []any{Obj{"PurchasableItemId": itemID, "Id": box["GiftId"]}}
	}
	Notify("StorefrontBalancePurchase", []int{accountID}, Obj{"Balance": balanceAfter, "Delta": -price, "BalanceType": -2})
	c.OK(econShape("postApiStorefrontsV2BuyItem", Obj{
		"BalanceUpdates": []any{Obj{"UpdateResponse": 0, "Data": data}},
		"Balance":        -price,
		"CurrencyType":   currencyType,
		"BalanceType":    -2,
	}))
}

func econHPostItemsBulkpurchase(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	refuse := func(msg string) {
		c.OK(econEnvelope("postApiItemsBulkpurchase", nil, false, msg))
	}
	bodyAny := econPayload(c)
	linesVal := econField(bodyAny, "PurchaseItemRequests", nil)
	lines, linesIsList := linesVal.([]any)
	_, bodyIsObj := bodyAny.(Obj)
	if !bodyIsObj || !linesIsList || len(lines) == 0 {
		refuse("PurchaseItemRequests must be a non-empty array")
		return
	}
	currencyType := econAsInt(econField(bodyAny, "CurrencyType", 2), 2)
	allowPartial := econAsBool(econField(bodyAny, "AllowPartialSuccess", nil), false)
	skipGift := econAsBool(econField(bodyAny, "BypassGiftPackages", nil), false)
	subscriber := IsPlus(claims)
	buyer := accountID

	failure := func(index int, method Obj, code int, errText string) Obj {
		return Obj{"index": index, "ok": false, "code": code, "error": errText, "method": method}
	}
	normalMethod := func(rawAny any) Obj {
		raw := econBObjOrEmpty(rawAny)
		number := econField(raw, "NumberId", nil)
		var numberVal any
		if econBIsIntNonBool(number) {
			numberVal = number
		}
		var guidVal any
		if guid := econText(econField(raw, "Guid", nil), ""); guid != "" {
			guidVal = guid
		}
		return Obj{
			"Type":     econAsInt(econField(raw, "Type", nil), 0),
			"NumberId": numberVal,
			"Guid":     guidVal,
		}
	}

	resolved := make([]Obj, 0, len(lines))
	for index, lineAny := range lines {
		line, isDict := lineAny.(Obj)
		if !isDict {
			resolved = append(resolved, failure(index, normalMethod(nil), 4, "No item available"))
			continue
		}
		method := normalMethod(econField(line, "ItemPurchaseMethodId", nil))
		requested := econField(line, "RequestedPrice", nil)
		gift := econLineGift(line)
		receiver := econLineReceiver(gift, buyer)

		if econField(line, "CouponConsumablePlayerMappingId", nil) != nil {
			resolved = append(resolved, failure(index, method, 5, "Coupons are not supported"))
			continue
		}
		count := econAsInt(econField(line, "DuplicateItemCount", 1), 1)
		if count < 1 {
			resolved = append(resolved, failure(index, method, 7, "DuplicateItemCount must be positive"))
			continue
		}

		if methodType := econAsInt(method["Type"], 0); methodType == 1 {
			itemID := econText(method["Guid"], "")
			record := econCustomAvatarItem(itemID)
			if itemID == "" || record == nil || econAsInt(record["Accessibility"], 0) == 0 {
				resolved = append(resolved, failure(index, method, 4, "Item not found"))
				continue
			}
			if econAsInt(record["CreatorAccountId"], 0) == receiver {
				resolved = append(resolved, failure(index, method, 8, "Cannot buy your own item"))
				continue
			}
			if econOwnsCustomAvatarItem(receiver, itemID) {
				resolved = append(resolved, failure(index, method, 3, "Already owned"))
				continue
			}
			if currencyType != 2 || econAsInt(record["PurchaseCurrencyType"], 2) != 2 {
				resolved = append(resolved, failure(index, method, 4, "Currency type not available"))
				continue
			}
			if count != 1 {
				resolved = append(resolved, failure(index, method, 7, "This item can only be bought once"))
				continue
			}
			price := econAsInt(record["Price"], 0)
			if !econBValueEqInt(requested, price) {
				resolved = append(resolved, failure(index, method, 6, "Price has changed"))
				continue
			}
			resolved = append(resolved, Obj{
				"index": index, "ok": true, "kind": "custom", "method": method,
				"item": record, "price": price, "count": 1, "gift": gift, "receiver": receiver,
			})
			continue
		}

		if econAsInt(method["Type"], 0) != 0 || method["NumberId"] == nil {
			resolved = append(resolved, failure(index, method, 4, "Only storefront and custom item ids can be bought"))
			continue
		}
		entry := econCatalogEntry(method["NumberId"])
		if entry == nil {
			resolved = append(resolved, failure(index, method, 4, "Item not found"))
			continue
		}
		drop := econBObjOrEmpty(entry["gift"])
		if count > 1 && econText(drop["ConsumableItemDesc"], "") == "" {
			resolved = append(resolved, failure(index, method, 7, "This item can only be bought once"))
			continue
		}
		charge, chargeOK := econCatalogCharge(econBObjOrEmpty(entry["listing"]), currencyType, requested, subscriber)
		if !chargeOK {
			resolved = append(resolved, failure(index, method, 6, "Price has changed"))
			continue
		}
		resolved = append(resolved, Obj{
			"index": index, "ok": true, "kind": "catalog", "method": method,
			"entry": entry, "price": charge, "count": count, "gift": gift, "receiver": receiver,
		})
	}

	buyable := make([]Obj, 0)
	totalCount := 0
	for _, line := range resolved {
		if Truthy(line["ok"]) {
			buyable = append(buyable, line)
			totalCount += econAsInt(line["count"], 0)
		}
	}
	if totalCount > 200 {
		refuse("A bulk purchase is capped at 200 items")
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
		refuse(econText(firstFailure["error"], ""))
		return
	}

	balance := econTokenBalance(buyer, currencyType, -2)
	affordable := make([]Obj, 0)
	total := 0
	for _, line := range buyable {
		cost := econAsInt(line["price"], 0) * econAsInt(line["count"], 0)
		if total+cost > balance {
			continue
		}
		total += cost
		affordable = append(affordable, line)
	}
	if !allowPartial && len(affordable) != len(buyable) {
		refuse("Insufficient balance")
		return
	}
	if len(affordable) == 0 {
		if firstFailure != nil {
			refuse(econText(firstFailure["error"], ""))
		} else {
			refuse("Insufficient balance")
		}
		return
	}

	balanceAfter := econSetTokenBalance(buyer, balance-total, currencyType, -2)
	if total > 0 {
		Notify("StorefrontBalancePurchase", []int{buyer}, Obj{"Balance": balanceAfter, "Delta": -total, "BalanceType": -2})
	}

	bought := map[int]bool{}
	for _, line := range affordable {
		bought[econAsInt(line["index"], 0)] = true
	}
	packages := map[int]any{}
	for _, line := range affordable {
		gift := econBObjOrEmpty(line["gift"])
		fromAccount := 1
		if len(gift) > 0 && !econAsBool(econField(gift, "Anonymous", nil), false) {
			fromAccount = buyer
		}
		receiver := econAsInt(line["receiver"], 0)
		var drop Obj
		if line["kind"] == "custom" {
			record := econBObjOrEmpty(line["item"])
			itemID := econText(record["CustomAvatarItemId"], "")
			econGrantCustomAvatarItem(receiver, itemID, fromAccount)
			creator := econAsInt(record["CreatorAccountId"], 0)
			price := econAsInt(line["price"], 0)
			if price > 0 && creator != 0 && creator != buyer {
				creatorBalance := econTokenBalance(creator, currencyType, -2) + price
				econSetTokenBalance(creator, creatorBalance, currencyType, -2)
				Notify("StorefrontBalanceUpdate", []int{creator}, Obj{"Balance": creatorBalance, "Delta": price, "BalanceType": -2})
			}
			drop = Obj{"CustomAvatarItemId": itemID, "AvatarItemType": 0}
		} else {
			entry := econBObjOrEmpty(line["entry"])
			drop = econResolveGiftDrop(econBObjOrEmpty(entry["listing"]), receiver)
			econGrantStorefrontDrop(receiver, drop, fromAccount, econAsInt(line["count"], 0))
		}
		content := econGiftContent(drop, gift, fromAccount)
		if line["kind"] == "catalog" {
			if econText(drop["ConsumableItemDesc"], "") != "" {
				content["ConsumableCount"] = econAsInt(line["count"], 0)
			} else {
				content["ConsumableCount"] = 0
			}
		}
		var pkg any
		if !skipGift {
			box := econNewGiftBox(receiver, content)
			pkg = econGiftPackage(box, content, receiver)
			if receiver != buyer {
				notifyObj := Obj{}
				if pkgObj, isObj := pkg.(Obj); isObj {
					for k, v := range pkgObj {
						notifyObj[k] = v
					}
				}
				notifyObj["FromGiftDropId"] = 0
				notifyObj["Level"] = 0
				Notify("GiftPackageReceivedImmediate", []int{receiver}, notifyObj)
			}
		}
		packages[econAsInt(line["index"], 0)] = pkg
	}

	updates := make([]any, 0, len(resolved))
	for _, line := range resolved {
		idx := econAsInt(line["index"], 0)
		sold := bought[idx]
		var custom any
		if sold && line["kind"] == "custom" {
			custom = line["item"]
		}
		var codeVal any
		if sold {
			codeVal = 0
		} else {
			codeVal = line["code"]
			if codeVal == nil {
				// python line["code"] on an ok-but-unafordable line -> KeyError (500).
				panic("KeyError: 'code'")
			}
		}
		var pkg any
		if sold {
			pkg = packages[idx]
		}
		method := econBObjOrEmpty(line["method"])
		updates = append(updates, Obj{
			"UpdateResponse": codeVal,
			"Data": Obj{
				"GiftPackage":       pkg,
				"PurchasableItemId": method["NumberId"],
				"CustomAvatarItem":  custom,
			},
		})
	}
	c.OK(econEnvelope("postApiItemsBulkpurchase", Obj{
		"Balance":        balanceAfter,
		"CurrencyType":   currencyType,
		"Platform":       -2,
		"BalanceUpdates": updates,
	}, true, nil))
}

func econInventionRecord(inventionID any) Obj {
	row := ReadRecord("inventions", inventionID)
	if row != nil && len(row) > 0 {
		return row
	}
	legacy := econFind("econ_inventions", inventionID)
	if legacy != nil && len(legacy) > 0 {
		return legacy
	}
	return nil
}

func econOwnsInvention(accountID int, inventionID any) bool {
	record := ReadRecord("inventory_invention", accountID)
	if record != nil {
		if owned, ok := record["owned"].(Obj); ok {
			if _, present := owned[econBInventionIDString(inventionID)]; present {
				return true
			}
		}
	}
	return econFind("econ_invention_ownership", accountID, inventionID) != nil
}

func econGrantInvention(accountID int, inventionID any) {
	record := ReadRecord("inventory_invention", accountID)
	if record == nil {
		record = Obj{}
	}
	owned := Obj{}
	if existing, ok := record["owned"].(Obj); ok {
		owned = CloneObj(existing)
	}
	owned[econBInventionIDString(inventionID)] = econNow()
	WriteRecord("inventory_invention", accountID, Obj{"AccountId": accountID, "owned": owned})
	econSave("econ_invention_ownership", accountID, inventionID, Obj{
		"AccountId":   accountID,
		"InventionId": econAsInt(inventionID, 0),
		"PurchasedAt": econNow(),
	})
}

func econInventionDownloads(inventionID any) int {
	n := 0
	want := econBInventionIDString(inventionID)
	for _, record := range IterRecords("inventory_invention") {
		if record == nil {
			continue
		}
		if owned, ok := record["owned"].(Obj); ok {
			if _, present := owned[want]; present {
				n++
			}
		}
	}
	return n
}

// econBParseInt mirrors api._parse_int: int(str(v).strip()) or None.
func econBParseInt(v any) (int, bool) {
	if v == nil {
		return 0, false
	}
	s := strings.TrimSpace(AsStr(v))
	if s == "" {
		return 0, false
	}
	rest := s
	if strings.HasPrefix(rest, "+") || strings.HasPrefix(rest, "-") {
		rest = rest[1:]
	}
	if rest == "" {
		return 0, false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func econBInvTags(row Obj) []Obj {
	out := make([]Obj, 0)
	if arr, ok := row["Tags"].([]any); ok {
		for _, tagAny := range arr {
			if tag, isObj := tagAny.(Obj); isObj {
				out = append(out, tag)
			}
		}
	}
	return out
}

func econBInvLegacyVersion(row Obj) Obj {
	version := econBObjOrEmpty(row["Version"])
	refInventions := make([]any, 0)
	if arr, ok := version["ReferencedInventions"].([]any); ok {
		for _, value := range arr {
			if parsed, valid := econBParseInt(value); valid {
				refInventions = append(refInventions, AsInt(value, 0))
				_ = parsed
			}
		}
	}
	refAssets := make([]any, 0)
	if arr, ok := version["ReferencedUnityAssetIds"].([]any); ok {
		for _, value := range arr {
			if s, isStr := value.(string); isStr {
				refAssets = append(refAssets, s)
			}
		}
	}
	var blobHash any
	if s, isStr := version["BlobHash"].(string); isStr {
		blobHash = s
	}
	return Obj{
		"InventionId":             AsInt(row["InventionId"], 0),
		"ReplicationId":           econBStrOrEmpty(row["ReplicationId"]),
		"VersionNumber":           AsInt(version["VersionNumber"], AsInt(row["CurrentVersionNumber"], 1)),
		"BlobName":                econBStrOrEmpty(version["BlobName"]),
		"BlobHash":                blobHash,
		"InstantiationCost":       AsInt(version["InstantiationCost"], 0),
		"LightsCost":              AsInt(version["LightsCost"], 0),
		"ChipsCost":               AsInt(version["ChipsCost"], 0),
		"CloudVariablesCost":      AsInt(version["CloudVariablesCost"], 0),
		"AICost":                  AsInt(version["AICost"], 0),
		"HasBetaContent":          Truthy(version["HasBetaContent"]),
		"ReferencedInventions":    refInventions,
		"ReferencedUnityAssetIds": refAssets,
	}
}

func econBInvBase(row Obj) Obj {
	refInventions := make([]any, 0)
	if arr, ok := row["ReferencedInventions"].([]any); ok {
		for _, value := range arr {
			if _, valid := econBParseInt(value); valid {
				refInventions = append(refInventions, AsInt(value, 0))
			}
		}
	}
	var firstPublished any
	if s, isStr := row["FirstPublishedAt"].(string); isStr {
		firstPublished = s
	}
	return Obj{
		"InventionId":              AsInt(row["InventionId"], 0),
		"ReplicationId":            econBStrOrEmpty(row["ReplicationId"]),
		"CreatorPlayerId":          AsInt(row["CreatorPlayerId"], 0),
		"Name":                     econBStrOrEmpty(row["Name"]),
		"Description":              econBStrOrEmpty(row["Description"]),
		"ImageName":                econBStrOrEmpty(row["ImageName"]),
		"CurrentVersionNumber":     AsInt(row["CurrentVersionNumber"], 1),
		"Accessibility":            AsInt(row["Accessibility"], 0),
		"IsPublished":              Truthy(row["IsPublished"]),
		"IsFeatured":               Truthy(row["IsFeatured"]),
		"ModifiedAt":               econBStrOrEmpty(row["ModifiedAt"]),
		"CreatedAt":                econBStrOrEmpty(row["CreatedAt"]),
		"FirstPublishedAt":         firstPublished,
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
		"ReferencedInventions":     refInventions,
	}
}

func econInventionDto(row Obj) Obj {
	result := econBInvBase(row)
	result["CurrentVersion"] = econBInvLegacyVersion(row)
	result["UgcVersion"] = AsInt(row["UgcVersion"], 1)
	result["LongDescription"] = econBStrOrEmpty(row["LongDescription"])
	if s, isStr := row["DisplayMetadataJson"].(string); isStr {
		result["DisplayMetadataJson"] = s
	} else {
		result["DisplayMetadataJson"] = ""
	}
	if econBIsInt(row["ConvertedFromInventionId"]) {
		result["ConvertedFromInventionId"] = row["ConvertedFromInventionId"]
	}
	if arr, ok := row["ReferencedUnityAssetIds"].([]any); ok {
		assets := make([]any, 0)
		for _, value := range arr {
			if s, isStr := value.(string); isStr {
				assets = append(assets, s)
			}
		}
		result["ReferencedUnityAssetIds"] = assets
	}
	if tags := econBInvTags(row); len(tags) > 0 {
		tagList := make([]any, 0, len(tags))
		for _, tag := range tags {
			tagList = append(tagList, Obj{
				"Tag":  econBStrOrEmpty(tag["Tag"]),
				"Type": AsInt(tag["Type"], 0),
			})
		}
		result["Tags"] = tagList
	}
	return result
}

func econInventionDtoV9(row Obj) Obj {
	base := econBInvBase(row)
	var creationRoomID any
	if econBIsInt(row["CreationRoomId"]) {
		creationRoomID = row["CreationRoomId"]
	}
	var price any
	if econBIsInt(row["Price"]) {
		price = row["Price"]
	}
	var displayMeta any
	if s, isStr := row["DisplayMetadataJson"].(string); isStr {
		displayMeta = s
	}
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
		"CreationRoomId":           creationRoomID,
		"NumPlayersHaveUsedInRoom": base["NumPlayersHaveUsedInRoom"],
		"NumDownloads":             base["NumDownloads"],
		"CheerCount":               base["CheerCount"],
		"CreatorPermission":        base["CreatorPermission"],
		"GeneralPermission":        base["GeneralPermission"],
		"IsAGInvention":            base["IsAGInvention"],
		"IsCertifiedInvention":     base["IsCertifiedInvention"],
		"IsRecRoomApproved":        Truthy(row["IsRecRoomApproved"]),
		"AllowTrial":               base["AllowTrial"],
		"Price":                    price,
		"HideFromPlayer":           base["HideFromPlayer"],
		"DisplayMetadataJson":      displayMeta,
	}
}

// econBuyInvention: on refusal returns (nil, errBody, status); on success
// (Obj{"balance":…, "invention":listing}, nil, 0).
func econBuyInvention(accountID int, inventionID string, requestedPrice any) (Obj, Obj, int) {
	listing := econInventionRecord(inventionID)
	if listing == nil {
		return nil, Obj{"error": "Invention not found"}, 404
	}
	if !Truthy(listing["IsPublished"]) {
		return nil, Obj{"error": "Invention is not for sale"}, 403
	}
	creator := econAsInt(listing["CreatorPlayerId"], 0)
	if creator == accountID {
		return nil, Obj{"error": "Cannot buy your own invention"}, 400
	}
	if econOwnsInvention(accountID, inventionID) {
		return nil, Obj{"error": "Already owned"}, 409
	}
	price := econAsInt(listing["Price"], 0)
	if price < 0 {
		price = 0
	}
	parsedPrice := 0
	if requestedPrice != nil {
		parsedPrice = econAsInt(requestedPrice, 0)
	}
	if parsedPrice != price {
		return nil, Obj{"error": "Price has changed"}, 409
	}
	balance := econTokenBalance(accountID, 2, -2)
	if balance < price {
		return nil, Obj{"error": "Insufficient balance"}, 400
	}
	if price > 0 {
		econSetTokenBalance(accountID, balance-price, 2, -2)
		if creator > 0 {
			econSetTokenBalance(creator, econTokenBalance(creator, 2, -2)+price, 2, -2)
			Notify("StorefrontBalanceUpdate", []int{creator}, Obj{"Balance": econTokenBalance(creator, 2, -2), "BalanceType": -2, "Delta": price})
		}
	}
	econGrantInvention(accountID, inventionID)
	listing = CloneObj(listing)
	listing["NumDownloads"] = econInventionDownloads(inventionID)
	WriteRecord("inventions", econAsInt(inventionID, 0), listing)
	resultingBalance := econTokenBalance(accountID, 2, -2)
	if price > 0 {
		Notify("StorefrontBalancePurchase", []int{accountID}, Obj{"Balance": resultingBalance, "BalanceType": -2, "Delta": -price})
	}
	return Obj{"balance": resultingBalance, "invention": listing}, nil, 0
}

func econHGetStorefrontBuyInvention(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	inventionID := c.Query("inventionId")
	if inventionID == "" {
		c.Empty(400)
		return
	}
	var requested any
	if c.HasQuery("requestedPrice") {
		requested = c.Query("requestedPrice")
	}
	result, errBody, errStatus := econBuyInvention(accountID, inventionID, requested)
	if errBody != nil {
		c.JSON(errStatus, errBody)
		return
	}
	invention := econInventionDto(econBObjOrEmpty(result["invention"]))
	var currentVersion any
	if Truthy(invention["CurrentVersion"]) {
		currentVersion = invention["CurrentVersion"]
	} else {
		currentVersion = Obj{}
	}
	c.OK(econShape("getApiStorefrontsV2BuyInvention", Obj{
		"BalanceUpdateResponse": Obj{
			"Balance":        result["balance"],
			"BalanceType":    -2,
			"CurrencyType":   2,
			"BalanceUpdates": []any{Obj{"UpdateResponse": 0, "Data": invention}},
		},
		"InventionResponse": Obj{
			"Status":           0,
			"Invention":        invention,
			"InventionVersion": currentVersion,
		},
	}))
}

func econHPostStorefrontBuyInvention(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	inventionID := econText(econField(bodyAny, "InventionId", nil), "")
	if inventionID == "" {
		c.OK(Obj{"error": "Invalid body"})
		return
	}
	result, errBody, errStatus := econBuyInvention(accountID, inventionID, econField(bodyAny, "RequestedPrice", nil))
	if errBody != nil {
		c.JSON(errStatus, errBody)
		return
	}
	invention := econInventionDtoV9(econBObjOrEmpty(result["invention"]))
	c.OK(econShape("postApiStorefrontsV3BuyInvention", Obj{
		"InventionResponse": Obj{
			"Value": Obj{
				"Status":           0,
				"Invention":        invention,
				"InventionVersion": nil,
				"TagsResponse":     nil,
			},
			"Success":  true,
			"Error":    nil,
			"error_id": nil,
		},
		"BalanceUpdateResponse": Obj{
			"Balance":        result["balance"],
			"BalanceUpdates": []any{Obj{"UpdateResponse": 0, "Data": invention}},
			"CurrencyType":   2,
			"Platform":       -2,
		},
	}))
}

func econHGetAdCarouselItems(c *Ctx) {
	c.OK(econShape("getApiStorefrontsV1Adcarouselitems", make([]any, 0)))
}

func econHGetPurchasePromotion(c *Ctx) {
	c.OK(nil)
}

func econHGetChallengeCurrent(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	rotation := CurrentRotation()
	challenges := AsArr(rotation["Challenges"])
	for _, challengeAny := range challenges {
		challenge, isObj := challengeAny.(Obj)
		if !isObj {
			continue
		}
		status := econFind("econ_challenge_status", accountID, rotation["ChallengeMapId"], challenge["ChallengeId"])
		if status == nil {
			continue
		}
		if Truthy(status["Config"]) {
			challenge["Config"] = AsStr(status["Config"])
		}
		if Truthy(status["Complete"]) {
			challenge["Complete"] = true
		}
	}
	c.OK(econShape("getApiChallengeV2GetCurrent", rotation))
}

func econHPostChallengeUpdateProgress(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	challengeMapID := econAsInt(econField(bodyAny, "ChallengeMapId", nil), 0)
	challengeID := econAsInt(econField(bodyAny, "ChallengeId", nil), 0)
	previous := econFind("econ_challenge_status", accountID, challengeMapID, challengeID)
	if previous == nil {
		previous = Obj{}
	}
	config := econText(econField(bodyAny, "Config", nil), econText(previous["Config"], ""))
	complete := econAsBool(econField(bodyAny, "Complete", nil), false) || Truthy(previous["Complete"])
	record := Obj{
		"AccountId":      accountID,
		"ChallengeMapId": challengeMapID,
		"ChallengeId":    challengeID,
		"Config":         config,
		"Complete":       complete,
	}
	econSave("econ_challenge_status", accountID, challengeMapID, challengeID, record)
	if complete && !Truthy(previous["Complete"]) {
		econGrantLevelGifts(accountID, econBGrantObj(accountID, 25))
	}
	c.OK(econShape("postApiChallengeV2UpdateProgress", record))
}

func econHGetGameRewardsPending(c *Ctx) {
	c.OK(econShape("getApiGamerewardsV1Pending", make([]any, 0)))
}

const econGameRewardDailyXpCap = 150
const econFirstActivityOfDay = "FirstActivityOfDay"
const econRewardAllowance = "econ_reward_allowance"
const econDefaultRewardXp = 5
const econAllowanceWindow = 24 * time.Hour

var econRewardXpMap = map[string]int{
	"FirstActivityOfDay": 10,
	"PostGameActivity":   5,
	"PostQuestActivity":  20,
}

func econRewardXp(rewardType string) int {
	if xp, present := econRewardXpMap[rewardType]; present {
		return xp
	}
	return econDefaultRewardXp
}

func econClaimXpAllowance(accountID int, amount int, cap int) int {
	record := econFind(econRewardAllowance, accountID)
	if record == nil {
		record = Obj{"AccountId": accountID, "Grants": make([]any, 0)}
	}
	cutoff := NowUTC().Add(-econAllowanceWindow)
	grants := make([]any, 0)
	for _, entryAny := range econAsList(record["Grants"]) {
		entry, isDict := entryAny.(Obj)
		if !isDict {
			continue
		}
		if entry["At"] == nil {
			continue
		}
		atStr := strings.ReplaceAll(AsStr(entry["At"]), "Z", "+00:00")
		at, parsed := ParseISO(atStr)
		if !parsed {
			continue
		}
		if at.After(cutoff) {
			grants = append(grants, Obj{"At": entry["At"], "Amount": econAsInt(entry["Amount"], 0)})
		}
	}
	total := 0
	for _, grantAny := range grants {
		if grant, isObj := grantAny.(Obj); isObj {
			total += econAsInt(grant["Amount"], 0)
		}
	}
	if total+amount > cap {
		return 0
	}
	grants = append(grants, Obj{"At": econNow(), "Amount": amount})
	econSave(econRewardAllowance, accountID, Obj{"AccountId": accountID, "Grants": grants})
	return amount
}

func econHPostGameRewardsRequest(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	rewardType := econText(econField(bodyAny, "rewardType", nil), "")
	contextVal := econText(econField(bodyAny, "giftContext", nil), "")
	if rewardType == "" {
		c.OK(econShape("postApiGamerewardsV1Request", make([]any, 0)))
		return
	}
	daily := rewardType == econFirstActivityOfDay
	contextKey := contextVal
	if daily {
		contextKey = ""
	}
	record := econFind("econ_reward_status", accountID, rewardType, contextKey)
	now := NowUTC()
	if record != nil {
		atStr := strings.ReplaceAll(econText(record["ClaimedAt"], ""), "Z", "+00:00")
		if last, parsed := ParseISO(atStr); parsed {
			window := time.Hour
			if daily {
				window = econAllowanceWindow
			}
			if now.Sub(last) < window {
				c.OK(econShape("postApiGamerewardsV1Request", make([]any, 0)))
				return
			}
		}
	}
	econSave("econ_reward_status", accountID, rewardType, contextKey, Obj{
		"AccountId":   accountID,
		"RewardType":  rewardType,
		"GiftContext": contextVal,
		"ClaimedAt":   econLater(0),
	})
	amount := econRewardXp(rewardType)
	xp := amount
	if rewardType != econFirstActivityOfDay {
		xp = econClaimXpAllowance(accountID, amount, econGameRewardDailyXpCap)
	}
	if xp > 0 {
		message := econText(econField(bodyAny, "Message", nil), "")
		if message == "" {
			message = "Reward earned!"
		}
		grant := econBGrantObj(accountID, xp)
		econGrantXpGift(accountID, xp, message)
		econGrantLevelGifts(accountID, grant)
	}
	c.OK(econShape("postApiGamerewardsV1Request", make([]any, 0)))
}

func econKeyView(record Obj, owned bool) Obj {
	view := Obj{
		"RoomKeyId":          econAsInt(record["RoomKeyId"], 0),
		"ReplicationId":      econText(record["ReplicationId"], ""),
		"RoomId":             econAsInt(record["RoomId"], 0),
		"Name":               econText(record["Name"], ""),
		"Description":        econText(record["Description"], ""),
		"Price":              econAsInt(record["Price"], 0),
		"PurchaseCurrencyId": record["PurchaseCurrencyId"],
		"CreatedAt":          econText(record["CreatedAt"], ""),
		"ImageName":          econText(record["ImageName"], ""),
		"Type":               econAsInt(record["Type"], 0),
	}
	if owned {
		view["IsGiftable"] = false
		view["Visibility"] = 0
	} else {
		view["ImageName"] = record["ImageName"]
	}
	return view
}

func econRoomKeys(roomID any) []Obj {
	out := make([]Obj, 0)
	for _, record := range econRecords("econ_room_keys") {
		if econAsInt(record["RoomId"], 0) == econAsInt(roomID, 0) {
			out = append(out, record)
		}
	}
	return out
}

func econHGetRoomKeysMine(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	held := make([]any, 0)
	for _, record := range econRecords("econ_room_key_holdings") {
		if econAsInt(record["AccountId"], 0) != accountID {
			continue
		}
		key := econFind("econ_room_keys", record["RoomKeyId"])
		if key != nil {
			held = append(held, econKeyView(key, true))
		}
	}
	c.OK(econShape("getApiRoomkeysV1Mine", held))
}

func econHGetRoomKeysForRoom(c *Ctx) {
	roomID := c.Query("roomId")
	keys := make([]any, 0)
	for _, key := range econRoomKeys(roomID) {
		keys = append(keys, econKeyView(key, false))
	}
	c.OK(econShape("getApiRoomkeysV1Room", keys))
}

func econHPostRoomKeyCreate(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	roomID := econAsInt(econField(bodyAny, "RoomId", nil), 0)
	name := strings.TrimSpace(econBSanitize(econText(econField(bodyAny, "Name", nil), "")))
	if roomID == 0 || name == "" {
		c.OK(econShape("postApiRoomkeysV1Create", Obj{"Status": 1, "RoomKey": nil}))
		return
	}
	econClaimRoom(roomID, accountID)
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	var purchaseCurrency any
	if trimmed := strings.TrimSpace(econText(econField(bodyAny, "PurchaseCurrencyId", nil), "")); trimmed != "" {
		purchaseCurrency = trimmed
	}
	price := econAsInt(econField(bodyAny, "Price", nil), 0)
	if price < 0 {
		price = 0
	}
	if price != 0 && purchaseCurrency == nil && !IsPlus(claims) {
		econRefused(c)
		return
	}
	if len(econRoomKeys(roomID)) >= 50 {
		c.OK(econShape("postApiRoomkeysV1Create", Obj{"Status": 1, "RoomKey": nil}))
		return
	}
	keyID := NextNumericID("econ_room_keys", 1)
	record := Obj{
		"RoomKeyId":          keyID,
		"ReplicationId":      UUID4(),
		"RoomId":             roomID,
		"Name":               name,
		"Description":        econBSanitize(econText(econField(bodyAny, "Description", nil), "")),
		"Price":              price,
		"PurchaseCurrencyId": purchaseCurrency,
		"CreatedAt":          econNow(),
		"ImageName":          nil,
		"Type":               econAsInt(econField(bodyAny, "Type", nil), 0),
	}
	econSave("econ_room_keys", keyID, record)
	Notify("LocalRoomKeyCreated", []int{}, record)
	c.OK(econShape("postApiRoomkeysV1Create", Obj{"Status": 0, "RoomKey": econKeyView(record, false)}))
}

func econHPutRoomKeyUpdate(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	body, isObj := bodyAny.(Obj)
	keyID := econAsInt(econField(bodyAny, "RoomKeyId", nil), 0)
	record := econFind("econ_room_keys", keyID)
	if record == nil {
		c.OK(econShape("putApiRoomkeysV1UpdateAll", Obj{"Status": 1, "RoomKey": nil}))
		return
	}
	if !econCanManageRoom(record["RoomId"], accountID, claims) {
		econRefused(c)
		return
	}
	if isObj {
		if _, present := body["Name"]; present {
			record["Name"] = econBSanitize(econText(body["Name"], ""))
		}
		if _, present := body["Description"]; present {
			record["Description"] = econBSanitize(econText(body["Description"], ""))
		}
		if _, present := body["Price"]; present {
			price := econAsInt(body["Price"], 0)
			if price < 0 {
				price = 0
			}
			record["Price"] = price
		}
		if _, present := body["PurchaseCurrencyId"]; present {
			if trimmed := strings.TrimSpace(econText(body["PurchaseCurrencyId"], "")); trimmed != "" {
				record["PurchaseCurrencyId"] = trimmed
			} else {
				record["PurchaseCurrencyId"] = nil
			}
		}
		if _, present := body["ImageName"]; present {
			if trimmed := strings.TrimSpace(econText(body["ImageName"], "")); trimmed != "" {
				record["ImageName"] = trimmed
			} else {
				record["ImageName"] = nil
			}
		}
	}
	if econAsInt(record["Price"], 0) != 0 && !Truthy(record["PurchaseCurrencyId"]) && !IsPlus(claims) {
		econRefused(c)
		return
	}
	econSave("econ_room_keys", keyID, record)
	c.OK(econShape("putApiRoomkeysV1UpdateAll", Obj{"Status": 0, "RoomKey": econKeyView(record, false)}))
}

func econHGetBuyRoomKey(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	keyID := econAsInt(c.Query("RoomKeyId"), 0)
	requestedPrice := econAsInt(c.Query("RequestedPrice"), 0)
	key := econFind("econ_room_keys", keyID)
	status := 0
	code := 0
	var data any
	if key == nil {
		status, code, data = 1, 4, nil
	} else if econFind("econ_room_key_holdings", accountID, keyID) != nil {
		status, code, data = 1, 3, econKeyView(key, true)
	} else if Truthy(key["PurchaseCurrencyId"]) {
		status, code, data = 1, 4, econKeyView(key, true)
	} else {
		price := econAsInt(key["Price"], 0)
		balance := econTokenBalance(accountID, 2, -2)
		roomOwner, _ := econRoomOwner(key["RoomId"])
		privileged := econCanManageRoom(key["RoomId"], accountID, claims)
		if requestedPrice != price && !privileged {
			status, code, data = 1, 6, econKeyView(key, true)
		} else if !privileged && balance < price {
			status, code, data = 1, 2, econKeyView(key, true)
		} else {
			if price != 0 && !privileged {
				balance = econSetTokenBalance(accountID, balance-price, 2, -2)
				if roomOwner != 0 {
					econSetTokenBalance(roomOwner, econTokenBalance(roomOwner, 2, -2)+price, 2, -2)
				}
			}
			econSave("econ_room_key_holdings", accountID, keyID, Obj{
				"AccountId":   accountID,
				"RoomKeyId":   keyID,
				"PurchasedAt": econNow(),
			})
			Notify("StorefrontBalancePurchase", []int{accountID}, Obj{"Balance": balance})
			status, code, data = 0, 0, econKeyView(key, true)
		}
	}
	c.OK(econShape("getApiStorefrontsV1BuyRoomKey", Obj{
		"RoomKeyResponse": Obj{"Status": status, "RoomKey": data},
		"BalanceUpdateResponse": Obj{
			"BalanceUpdates": []any{Obj{"UpdateResponse": code, "Data": data}},
			"Balance":        econTokenBalance(accountID, 2, -2),
			"CurrencyType":   2,
			"Platform":       -2,
		},
	}))
}

func econHPostPurchaseRoomKeyWithCurrency(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	keyID := econAsInt(econField(bodyAny, "RoomKeyId", nil), 0)
	key := econFind("econ_room_keys", keyID)
	status := 1
	if key == nil || !Truthy(key["PurchaseCurrencyId"]) {
		status = 1
	} else if econFind("econ_room_key_holdings", accountID, keyID) != nil {
		status = 1
	} else {
		currencyID := econText(key["PurchaseCurrencyId"], "")
		requestedCurrency := econText(econField(bodyAny, "RequestedPurchaseCurrencyId", nil), "")
		price := econAsInt(key["Price"], 0)
		privileged := econCanManageRoom(key["RoomId"], accountID, claims)
		if requestedCurrency != currencyID || (econAsInt(econField(bodyAny, "RequestedPrice", nil), 0) != price && !privileged) {
			status = 1
		} else {
			balance := econRoomBalance(accountID, currencyID)
			if balance < price && !privileged {
				status = 1
			} else {
				if price != 0 && !privileged {
					econSetRoomBalance(accountID, currencyID, balance-price)
				}
				econSave("econ_room_key_holdings", accountID, keyID, Obj{
					"AccountId":   accountID,
					"RoomKeyId":   keyID,
					"PurchasedAt": econNow(),
				})
				status = 0
			}
		}
	}
	currencyIDStr := ""
	if key != nil {
		currencyIDStr = econText(key["PurchaseCurrencyId"], "")
	}
	var roomKeyVal any
	if key != nil && status == 0 {
		roomKeyVal = econKeyView(key, true)
	}
	c.OK(econShape("postApiStorefrontsV1PurchaseRoomKeyWithCurrency", Obj{
		"Balance": Obj{
			"AccountId":  accountID,
			"CurrencyId": currencyIDStr,
			"Balance":    econRoomBalance(accountID, currencyIDStr),
			"ModifiedAt": econNow(),
		},
		"RoomKeyResponse": Obj{"Status": status, "RoomKey": roomKeyVal},
	}))
}

func econHPostRoomKeysAwardBulk(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	var entries []any
	if list, isList := bodyAny.([]any); isList {
		entries = list
	} else {
		entries = econAsList(econField(bodyAny, "Requests", nil))
	}
	results := make([]any, 0)
	for _, entryAny := range entries {
		entry, isDict := entryAny.(Obj)
		if !isDict {
			continue
		}
		keyID := econAsInt(econField(entry, "RoomKeyId", nil), 0)
		key := econFind("econ_room_keys", keyID)
		if key == nil {
			results = append(results, Obj{"Value": nil, "Success": false, "Error": "Unknown room key", "error_id": nil})
			continue
		}
		econSave("econ_room_key_holdings", accountID, keyID, Obj{
			"AccountId": accountID,
			"RoomKeyId": keyID,
			"AwardedAt": econNow(),
		})
		results = append(results, Obj{
			"Value":    Obj{"RoomKeyId": keyID, "AccountId": accountID},
			"Success":  true,
			"Error":    nil,
			"error_id": nil,
		})
	}
	c.OK(econShape("postApiRoomkeysV1Awardbulk", results))
}

func econHPostRoomKeysOwnsBulk(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	var entries []any
	if list, isList := bodyAny.([]any); isList {
		entries = list
	} else {
		entries = econAsList(econField(bodyAny, "Requests", nil))
	}
	results := make([]any, 0)
	for _, entryAny := range entries {
		entry, isDict := entryAny.(Obj)
		if !isDict {
			continue
		}
		acctID := econAsInt(econField(entry, "AccountId", nil), -1)
		keyID := econAsInt(econField(entry, "RoomKeyId", nil), -1)
		if acctID < 0 || keyID < 0 {
			continue
		}
		results = append(results, Obj{
			"AccountId":            acctID,
			"RoomKeyId":            keyID,
			"DoesPlayerOwnRoomKey": econFind("econ_room_key_holdings", acctID, keyID) != nil,
		})
	}
	c.OK(econShape("postApiRoomkeysV1OwnsBulk", results))
}

func econHGetCampusCardSignUpBonus(c *Ctx) {
	c.OK(econShape("getApiCampusCardV1SignUpBonus", Obj{
		"RRPlusSignUpBonusId": 1,
		"MinFreeItemsPrice":   100,
		"MaxFreeItemsPrice":   1000,
	}))
}

func econHPostCampusCardSubscription(c *Ctx) {
	accountID, claims, authOK := c.Auth()
	if authOK && IsPlus(claims) {
		subscription := Obj{
			"SubscriptionId":     1,
			"RecNetPlayerId":     accountID,
			"PlatformType":       -1,
			"PlatformId":         "",
			"PlatformPurchaseId": "",
			"Level":              0,
			"Period":             1,
			"ExpirationDate":     econLater(365 * 24 * 3600),
			"IsAutoRenewing":     true,
			"CreatedAt":          econNow(),
		}
		c.OK(econShape("postApiCampusCardV1UpdateAndGetSubscription", Obj{
			"Subscription":                      subscription,
			"PlatformAccountSubscribedPlayerId": nil,
		}))
		return
	}
	c.OK(econShape("postApiCampusCardV1UpdateAndGetSubscription", Obj{
		"Subscription":                      nil,
		"PlatformAccountSubscribedPlayerId": nil,
	}))
}

func econHGetCurrentSubscriptionSeason(c *Ctx) {
	c.OK(econShape("getApiSubscriptionseasonsV1SeasonsCurrent", make([]any, 0)))
}

func econHGetMakerAiFreeTrialEligibility(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiMakeraiCheckfreetrialeligibility", false))
}

func econHGetReferralProgress(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiIncentivizedreferralsProgress", Obj{
		"success": true,
		"value":   Obj{"ReferralsVerifiedCount": 0, "PlayerReferralRewards": make([]any, 0)},
	}))
}

func econInfluencerIds() []int {
	ids := make([]int, 0)
	for _, record := range econRecords("econ_influencers") {
		if Truthy(record["IsInfluencer"]) {
			ids = append(ids, econAsInt(record["AccountId"], 0))
		}
	}
	sort.Ints(ids)
	return ids
}

func econHGetInfluencers(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	ids := econInfluencerIds()
	idsAny := make([]any, 0, len(ids))
	for _, id := range ids {
		idsAny = append(idsAny, id)
	}
	c.OK(econShape("getApiInfluencerpartnerprogramInfluencers", Obj{
		"InfluencerIds":     idsAny,
		"ContinuationToken": nil,
	}))
}

func econHGetInfluencer(c *Ctx) {
	_, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	raw := c.Query("accountId")
	if !c.HasQuery("accountId") || !econBIsDashDigits(econText(raw, "")) {
		c.Empty(400)
		return
	}
	record := econFind("econ_influencer_support", econAsInt(raw, 0))
	value := 0
	if record != nil {
		value = econAsInt(record["InfluencerAccountId"], 0)
	}
	c.OK(econShape("getApiInfluencerpartnerprogramInfluencer", value))
}

func econHGetMyInfluencer(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	record := econFind("econ_influencer_support", accountID)
	value := 0
	if record != nil {
		value = econAsInt(record["InfluencerAccountId"], 0)
	}
	c.OK(econShape("getApiInfluencerpartnerprogramMyinfluencer", value))
}

func econHPostInfluencerSupport(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	raw := econField(bodyAny, "influencerAccountId", nil)
	if raw == nil || !econBIsDashDigits(econText(raw, "")) {
		c.Empty(400)
		return
	}
	influencerID := econAsInt(raw, 0)
	record := econFind("econ_influencers", influencerID)
	success := record != nil && Truthy(record["IsInfluencer"]) && influencerID != accountID
	if success {
		econSave("econ_influencer_support", accountID, Obj{
			"AccountId":           accountID,
			"InfluencerAccountId": influencerID,
		})
	}
	c.OK(econShape("postApiInfluencerpartnerprogramSupport", Obj{"Success": success, "Error": nil, "error_id": nil}))
}

func econHPostInfluencerRemove(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	bodyAny := econPayload(c)
	raw := econField(bodyAny, "influencerAccountId", nil)
	if raw == nil || !econBIsDashDigits(econText(raw, "")) {
		c.Empty(400)
		return
	}
	record := econFind("econ_influencer_support", accountID)
	if record != nil && econAsInt(record["InfluencerAccountId"], 0) == econAsInt(raw, 0) {
		econDrop("econ_influencer_support", accountID)
	}
	c.OK(econShape("postApiInfluencerpartnerprogramRemove", Obj{"Success": true, "Error": nil, "error_id": nil}))
}
