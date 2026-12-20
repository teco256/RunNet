package main

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const commTransactionID = 0

var commSKUKeys = []string{
	"skuId",
	"name",
	"description",
	"imageName",
	"price",
	"oculusSkuId",
	"appleProductId",
	"googlePlaySkuId",
	"picoSkuId",
	"xboxProductId",
	"xboxStoreId",
	"psnProductLabel",
	"psnEntitlementLabel",
	"nintendoSkuId",
	"isSingleUse",
	"shouldAppearInTokenStore",
	"dataSchemaVersion",
}

// What the client actually shows when no catalog asset has been published.
var commDefaultCatalog = []Obj{
	{
		"skuId":                    1,
		"name":                     "100 Tokens",
		"description":              "",
		"imageName":                "TokenPack100",
		"price":                    99,
		"oculusSkuId":              "",
		"appleProductId":           "",
		"googlePlaySkuId":          "",
		"isSingleUse":              true,
		"shouldAppearInTokenStore": true,
		"dataSchemaVersion":        1,
		"data":                     Obj{"giftDropIds": []any{}, "message": ""},
	},
	{
		"skuId":                    2,
		"name":                     "1,000 Tokens",
		"description":              "",
		"imageName":                "TokenPack1000",
		"price":                    899,
		"oculusSkuId":              "",
		"appleProductId":           "",
		"googlePlaySkuId":          "",
		"isSingleUse":              true,
		"shouldAppearInTokenStore": true,
		"dataSchemaVersion":        1,
		"data":                     Obj{"giftDropIds": []any{}, "message": ""},
	},
}

// commAsInt mirrors commerce _as_int: bool/None -> default, then
// int(str(value).strip()), else int(float(value)), else default.
func commAsInt(value any, def int) int {
	if value == nil {
		return def
	}
	if _, isBool := value.(bool); isBool {
		return def
	}
	switch t := value.(type) {
	case string:
		s := strings.TrimSpace(t)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f)
		}
		return def
	case json.Number:
		s := strings.TrimSpace(t.String())
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n)
		}
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f)
		}
		return def
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return def
		}
		return int(t)
	default:
		return def
	}
}

// commAsBool mirrors commerce _as_bool.
func commAsBool(value any) bool {
	if b, ok := value.(bool); ok {
		return b
	}
	s := ""
	if Truthy(value) {
		s = AsStr(value)
	}
	switch Casefold(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func commStrOrEmpty(value any) string {
	if !Truthy(value) {
		return ""
	}
	return AsStr(value)
}

func commProjectData(raw any) Obj {
	data, _ := raw.(Obj)
	drops := any(nil)
	if data != nil {
		drops = data["giftDropIds"]
	}
	giftDropIDs := []any{}
	if arr, ok := drops.([]any); ok {
		for _, item := range arr {
			giftDropIDs = append(giftDropIDs, commAsInt(item, 0))
		}
	}
	projected := Obj{
		"giftDropIds": giftDropIDs,
		"message":     "",
	}
	if data != nil {
		projected["message"] = commStrOrEmpty(data["message"])
		if sub, has := data["subscriptionPurchase"]; has {
			projected["subscriptionPurchase"] = sub
		}
	}
	return projected
}

func commProjectSKU(raw any) Obj {
	sku, _ := raw.(Obj)
	projected := Obj{}
	for _, key := range commSKUKeys {
		var val any
		if sku != nil {
			val = sku[key]
		}
		switch key {
		case "skuId", "price", "dataSchemaVersion":
			projected[key] = commAsInt(val, 0)
		case "isSingleUse", "shouldAppearInTokenStore":
			projected[key] = commAsBool(val)
		default:
			projected[key] = commStrOrEmpty(val)
		}
	}
	var dataRaw any
	if sku != nil {
		dataRaw = sku["data"]
	}
	projected["data"] = commProjectData(dataRaw)
	if sku != nil {
		if sub, has := sku["subscriptionPurchase"]; has {
			projected["subscriptionPurchase"] = sub
		}
	}
	return projected
}

func commCatalog() []any {
	if raw, ok := ReadStatic("commerce/catalog.json"); ok {
		if parsed, err := DecodeJSONBytes(raw); err == nil {
			switch p := parsed.(type) {
			case []any:
				out := []any{}
				for _, item := range p {
					if _, isObj := item.(Obj); isObj {
						out = append(out, commProjectSKU(item))
					}
				}
				return out
			case Obj:
				if entries, isArr := p["skus"].([]any); isArr {
					out := []any{}
					for _, item := range entries {
						if _, isObj := item.(Obj); isObj {
							out = append(out, commProjectSKU(item))
						}
					}
					return out
				}
			}
		}
	}
	out := []any{}
	for _, item := range commDefaultCatalog {
		out = append(out, commProjectSKU(item))
	}
	return out
}

func commGetIndex(c *Ctx) {
	c.OK(Obj{"service": "commerce", "status": "ok"})
}

func commGetPurchaseV1Hasspentmoney(c *Ctx) { c.OK(false) }

func commGetPurchaseRestrictionIsplayerrestricted(c *Ctx) { c.OK(false) }

func commPostPurchaseV1Initiatepurchase(c *Ctx) {
	c.OK(Obj{"transactionId": commTransactionID})
}

func commGetApiCatalogV1All(c *Ctx) {
	c.OK(commCatalog())
}

func commGetPurchaseV1Cleanuppending(c *Ctx) { c.OK([]any{}) }

func commPostPurchaseV1Cleanuppending(c *Ctx) { c.OK([]any{}) }

func commGetPurchasecampaignAllcurrentV2(c *Ctx) { c.OK([]any{}) }

func commGetReminderCurrentTokenBundlesV2(c *Ctx) { c.OK([]any{}) }

func registerCommerce(r *Router) {
	r.Get("/", commGetIndex)
	r.Get("/purchase/v1/hasspentmoney", commGetPurchaseV1Hasspentmoney)
	r.Get("/purchaseRestriction/isplayerrestricted", commGetPurchaseRestrictionIsplayerrestricted)
	r.Post("/purchase/v1/initiatepurchase", commPostPurchaseV1Initiatepurchase)
	r.Get("/api/catalog/v1/all", commGetApiCatalogV1All)
	r.Get("/purchase/v1/cleanuppending", commGetPurchaseV1Cleanuppending)
	r.Post("/purchase/v1/cleanuppending", commPostPurchaseV1Cleanuppending)
	r.Get("/purchasecampaign/allcurrent/v2", commGetPurchasecampaignAllcurrentV2)
	r.Get("/reminder/currentTokenBundles/v2", commGetReminderCurrentTokenBundlesV2)
}
