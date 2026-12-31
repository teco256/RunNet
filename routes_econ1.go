package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Port of routes/econ.py lines 1-2032 (chunk A of 2): shared helpers plus
// avatar catalogue, custom avatar items, objectives, checklists, wishlists,
// gifts, equipment, consumables, room consumables and room currencies.
// Chunk B (routes_econ2.go) calls the econ* helpers defined here.

func registerEcon(r *Router) {
	r.Post("/api/avatar/v1/lockeditems/bulk", econHPostApiAvatarV1LockeditemsBulk)
	r.Get("/api/avatar/v1/defaultunlocked", econHGetApiAvatarV1Defaultunlocked)
	r.Get("/api/avatar/v1/defaultbaseavataritems", econHGetApiAvatarV1Defaultbaseavataritems)
	r.Get("/api/avatar/v4/items", econHGetApiAvatarV4Items)
	r.Get("/econ/customAvatarItems/v1/ownedby/{accountId}", econHGetEconCustomAvatarItemsOwnedby)
	r.Post("/circuitsRoomRewards/grantRoomBadge", econHPostCircuitsRoomRewardsGrantRoomBadge)
	r.Get("/econ/customAvatarItems/v1/owned", econHGetEconCustomAvatarItemsOwned)
	r.Get("/api/objectives/v1/myprogress", econHGetApiObjectivesMyprogress)
	r.Get("/api/objectives/v1/cleargroup", econHGetApiObjectivesCleargroupGet)
	r.Post("/api/objectives/v1/cleargroup", econHGetApiObjectivesCleargroupPost)
	r.Post("/api/objectives/v1/updateobjective", econHPostApiObjectivesUpdateobjective)
	r.Get("/api/avatar/v2", econHGetApiAvatarV2)
	r.Post("/api/avatar/v2/set", econHPostApiAvatarV2Set)
	r.Get("/api/checklist/v1/current", econHGetApiChecklistV1Current)
	r.Get("/api/checklist/v2/current", econHGetApiChecklistV2Current)
	r.Post("/api/checklist/v1/complete", econHPostApiChecklistV1Complete)
	r.Post("/api/checklist/v2/complete", econHPostApiChecklistV2Complete)
	r.Get("/api/itemWishlists/v1/wishlist/me", econHGetApiWishlistMe)
	r.Get("/api/itemWishlists/v1/wishlist/{accountId}", econHGetApiWishlistByAccount)
	r.Post("/api/itemWishlists/v1/wishlist/add", econHPostApiWishlistAdd)
	r.Post("/api/itemWishlists/v1/wishlist/remove", econHPostApiWishlistRemove)
	r.Post("/api/itemWishlists/v1/isonwishlist/bulk", econHPostApiWishlistIsOnBulk)
	r.Get("/api/avatar/v3/saved", econHGetApiAvatarV3Saved)
	r.Post("/api/avatar/v3/saved/set", econHPostApiAvatarV3SavedSet)
	r.Post("/api/avatar/v4/saved/set", econHPostApiAvatarV4SavedSet)
	r.Get("/api/avatar/v2/gifts", econHGetApiAvatarV2Gifts)
	r.Post("/api/avatar/v2/gifts/consume", econHPostApiAvatarV2GiftsConsume)
	r.Get("/api/avatar/v2/{id}", econHGetApiAvatarV2ById)
	r.Get("/api/equipment/v2/getUnlocked", econHGetApiEquipmentGetUnlocked)
	r.Put("/api/equipment/v1/update", econEquipmentUpdate)
	r.Post("/api/equipment/v1/update", econEquipmentUpdate)
	r.Get("/api/consumables/v1/all", econHGetApiConsumablesAll)
	r.Post("/api/consumables/v1/query/bulk", econHPostApiConsumablesQueryBulk)
	r.Get("/api/consumables/v2/getUnlocked", econHGetApiConsumablesGetUnlocked)
	r.Post("/api/consumables/v1/consume", econHPostApiConsumablesConsume)
	r.Post("/api/consumables/v1/updateActive", econHPostApiConsumablesUpdateActive)
	r.Get("/api/roomconsumables/v1/roomConsumable/room/{roomId}", econHGetRoomConsumablesByRoom)
	r.Get("/api/roomconsumables/v1/roomConsumable/{id}/isOwned", econHGetRoomConsumableIsOwned)
	r.Delete("/api/roomconsumables/v1/roomConsumable/{id}", econHDeleteRoomConsumable)
	r.Get("/api/roomconsumables/v1/roomConsumable/room/{roomId}/me", econHGetRoomConsumablesMe)
	r.Post("/api/roomconsumables/v1/roomConsumable/awardBulk", econHPostRoomConsumablesAwardBulk)
	r.Put("/api/roomconsumables/v1/roomConsumable", econHPutRoomConsumable)
	r.Put("/api/roomconsumables/v1/roomConsumable/{id}/consume", econHPutRoomConsumableConsume)
	r.Put("/api/roomconsumables/v1/roomconsumable/{id}/purchase/{via}", econHPutRoomConsumablePurchase)
	r.Get("/api/roomcurrencies/v1/currencies", econHGetRoomCurrencies)
	r.Post("/api/roomcurrencies/v1/createCurrency", econHPostCreateRoomCurrency)
	r.Post("/api/roomcurrencies/v1/updateCurrency", econHPostUpdateRoomCurrency)
	r.Get("/api/roomcurrencies/v1/getPurchaseOffersBatch", econHGetRoomCurrencyOffersBatch)
	r.Post("/api/roomcurrencies/v1/createPurchaseOffer", econHPostCreateRoomCurrencyOffer)
	r.Post("/api/roomcurrencies/v1/deletePurchaseOffer", econHPostDeleteRoomCurrencyOffer)
	r.Post("/api/roomcurrencies/v1/awardCurrency/bulk", econHPostAwardRoomCurrencyBulk)
	r.Get("/api/roomcurrencies/v1/getAllBalances", econHGetAllRoomCurrencyBalances)
	r.Get("/api/roomcurrencies/v1/getBalance", econHGetRoomCurrencyBalance)
	r.Post("/api/roomCurrencies/v2/purchase", econHPostRoomCurrencyPurchase)
}

// ---------------------------------------------------------------------------
// Response shaping (_SCHEMAS / _sample / _apply / _shape / _envelope)
// ---------------------------------------------------------------------------

// Stripped 200-response schemas from python _SCHEMAS (specs/econ.json),
// keyed by operationId, injected verbatim.
const econSchemasJSON = `{"deleteEconRoomInventoryItemsByRoomIdByOriginId":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"error_id":{"type":"null"}},"required":["Success","Error","error_id"],"type":"object"},"getApiAvatarV1Defaultbaseavataritems":{"items":{},"type":"array"},"getApiAvatarV1Defaultunlocked":{"items":{},"type":"array"},"getApiAvatarV2":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"getApiAvatarV2ById":{"properties":{"FaceFeatures":{},"HairColor":{},"OutfitSelections":{},"SkinColor":{}},"required":["OutfitSelections","FaceFeatures","SkinColor","HairColor"],"type":"object"},"getApiAvatarV2Gifts":{"items":{},"type":"array"},"getApiAvatarV3Saved":{"items":{},"type":"array"},"getApiAvatarV4Items":{"items":{"properties":{"avatarItemDesc":{"type":"string"},"avatarItemId":{"type":"integer"},"avatarItemType":{"type":"integer"},"friendlyName":{"type":"string"},"isBaseAvatarItem":{"type":"boolean"},"rarity":{"type":"integer"},"tagList":{"type":"string"},"tooltip":{"type":"string"}},"required":["avatarItemId","avatarItemDesc","friendlyName","tooltip","tagList","avatarItemType","rarity","isBaseAvatarItem"],"type":"object"},"type":"array"},"getApiCampusCardV1SignUpBonus":{"properties":{"MaxFreeItemsPrice":{"type":"integer"},"MinFreeItemsPrice":{"type":"integer"},"RRPlusSignUpBonusId":{"type":"integer"}},"required":["RRPlusSignUpBonusId","MinFreeItemsPrice","MaxFreeItemsPrice"],"type":"object"},"getApiChallengeV2GetCurrent":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"getApiChecklistV1Current":{"items":{"properties":{"Count":{"type":"integer"},"CreditAmount":{"type":"integer"},"Objective":{"type":"integer"},"Order":{"type":"integer"}},"required":["Order","Objective","Count","CreditAmount"],"type":"object"},"type":"array"},"getApiChecklistV2Current":{"items":{"properties":{"Count":{"type":"integer"},"CreditAmount":{"type":"integer"},"Objective":{"type":"integer"},"Order":{"type":"integer"}},"required":["Order","Objective","Count","CreditAmount"],"type":"object"},"type":"array"},"getApiConsumablesV1All":{"items":{},"type":"array"},"getApiConsumablesV2GetUnlocked":{"items":{},"type":"array"},"getApiEquipmentV2GetUnlocked":{"items":{},"type":"array"},"getApiGamerewardsV1Pending":{"items":{},"type":"array"},"getApiIncentivizedreferralsProgress":{"properties":{"success":{"type":"boolean"},"value":{"properties":{"PlayerReferralRewards":{"items":{},"type":"array"},"ReferralsVerifiedCount":{"type":"integer"}},"required":["ReferralsVerifiedCount","PlayerReferralRewards"],"type":"object"}},"required":["success","value"],"type":"object"},"getApiInfluencerpartnerprogramInfluencer":{"type":"integer"},"getApiInfluencerpartnerprogramInfluencers":{"properties":{"ContinuationToken":{"type":"null"},"InfluencerIds":{"items":{"type":"integer"},"type":"array"}},"required":["InfluencerIds","ContinuationToken"],"type":"object"},"getApiInfluencerpartnerprogramMyinfluencer":{"type":"integer"},"getApiItemWishlistsV1WishlistByAccountId":{"items":{"properties":{"AccountId":{"type":"integer"},"CreatedAt":{"type":"string"},"CustomAvatarItemId":{"anyOf":[{"type":"string"},{"type":"null"}]},"PurchasableItemId":{"type":"integer"},"WishlistItemId":{"type":"string"}},"required":["WishlistItemId","AccountId","PurchasableItemId","CustomAvatarItemId","CreatedAt"],"type":"object"},"type":"array"},"getApiItemWishlistsV1WishlistMe":{"items":{"properties":{"AccountId":{"type":"integer"},"CreatedAt":{"type":"string"},"CustomAvatarItemId":{"anyOf":[{"type":"string"},{"type":"null"}]},"PurchasableItemId":{"type":"integer"},"WishlistItemId":{"type":"string"}},"required":["WishlistItemId","AccountId","PurchasableItemId","CustomAvatarItemId","CreatedAt"],"type":"object"},"type":"array"},"getApiMakeraiCheckfreetrialeligibility":{"type":"boolean"},"getApiObjectivesV1Cleargroup":{"items":{},"type":"array"},"getApiObjectivesV1Myprogress":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"getApiRoomconsumablesV1RoomConsumableRoomByRoomId":{"items":{"properties":{"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"MaximumCountPerPurchase":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomConsumableId":{"type":"string"},"RoomId":{"type":"integer"}},"required":["RoomConsumableId","RoomId","Name","Description","ImageName","Price","PurchaseCurrencyId","ModifiedAt","MaximumCountPerPurchase"],"type":"object"},"type":"array"},"getApiRoomconsumablesV1RoomConsumableRoomByRoomIdMe":{"items":{"properties":{"AccountId":{"type":"integer"},"ConcurrencyCode":{"anyOf":[{"type":"string"},{"type":"null"}]},"Consumable":{"properties":{"Description":{"type":"string"},"ImageName":{"type":"string"},"IsGiftable":{"type":"boolean"},"MaximumCountPerPurchase":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomConsumableId":{"type":"string"},"RoomId":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["RoomConsumableId","RoomId","Name","Description","ImageName","Price","PurchaseCurrencyId","ModifiedAt","MaximumCountPerPurchase","IsGiftable","Visibility"],"type":"object"},"Count":{"type":"integer"},"ModifiedAt":{"type":"string"},"RoomConsumableId":{"type":"string"}},"required":["RoomConsumableId","AccountId","Count","ConcurrencyCode","ModifiedAt","Consumable"],"type":"object"},"type":"array"},"getApiRoomcurrenciesV1Currencies":{"items":{"properties":{"Color":{"type":"integer"},"CreatedAt":{"type":"string"},"CurrencyId":{"type":"string"},"CurrencyType":{"type":"number"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Limit":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"RoomId":{"type":"integer"},"Shape":{"type":"integer"}},"required":["CurrencyId","RoomId","Name","Description","CurrencyType","Limit","Shape","Color","ImageName","CreatedAt","ModifiedAt"],"type":"object"},"type":"array"},"getApiRoomcurrenciesV1GetAllBalances":{"items":{},"type":"array"},"getApiRoomcurrenciesV1GetBalance":{"properties":{"AccountId":{"type":"integer"},"Balance":{"type":"integer"},"CurrencyId":{"type":"string"},"ModifiedAt":{"type":"string"}},"required":["AccountId","CurrencyId","Balance","ModifiedAt"],"type":"object"},"getApiRoomcurrenciesV1GetPurchaseOffersBatch":{"items":{"properties":{"CurrencyAmount":{"type":"integer"},"CurrencyId":{"type":"string"},"CurrencyPurchaseOfferId":{"type":"string"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Order":{"type":"integer"},"Price":{"type":"integer"}},"required":["CurrencyPurchaseOfferId","CurrencyId","Order","Name","CurrencyAmount","Price","ModifiedAt"],"type":"object"},"type":"array"},"getApiRoomkeysV1Mine":{"items":{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"type":"string"},"IsGiftable":{"type":"boolean"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"ReplicationId":{"type":"string"},"RoomId":{"type":"integer"},"RoomKeyId":{"type":"integer"},"Type":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["RoomKeyId","ReplicationId","RoomId","Name","Description","Price","PurchaseCurrencyId","CreatedAt","ImageName","Type","IsGiftable","Visibility"],"type":"object"},"type":"array"},"getApiRoomkeysV1Room":{"items":{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"ReplicationId":{"type":"string"},"RoomId":{"type":"integer"},"RoomKeyId":{"type":"integer"},"Type":{"type":"integer"}},"required":["RoomKeyId","ReplicationId","RoomId","Name","Description","Price","PurchaseCurrencyId","CreatedAt","ImageName","Type"],"type":"object"},"type":"array"},"getApiStorefrontsV1Adcarouselitems":{"items":{},"type":"array"},"getApiStorefrontsV1BuyRoomKey":{"properties":{"BalanceUpdateResponse":{"properties":{"Balance":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"anyOf":[{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},{"type":"null"}]},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"},"Platform":{"type":"integer"}},"required":["BalanceUpdates","Balance","CurrencyType","Platform"],"type":"object"},"RoomKeyResponse":{"properties":{"RoomKey":{"anyOf":[{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","RoomKey"],"type":"object"}},"required":["RoomKeyResponse","BalanceUpdateResponse"],"type":"object"},"getApiStorefrontsV2BuyInvention":{"properties":{"BalanceUpdateResponse":{"properties":{"Balance":{"type":"integer"},"BalanceType":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"}},"required":["Balance","BalanceType","CurrencyType","BalanceUpdates"],"type":"object"},"InventionResponse":{"properties":{"Invention":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"InventionVersion":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"Status":{"type":"integer"}},"required":["Status","Invention","InventionVersion"],"type":"object"}},"required":["BalanceUpdateResponse","InventionResponse"],"type":"object"},"getApiStorefrontsV3GiftdropstoreById":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"getApiStorefrontsV4BalanceByCurrencyType":{"items":{"properties":{"Balance":{"type":"integer"},"CurrencyType":{"type":"integer"},"Platform":{"type":"integer"}},"required":["CurrencyType","Platform","Balance"],"type":"object"},"type":"array"},"getApiSubscriptionseasonsV1SeasonsCurrent":{"anyOf":[{"items":{},"type":"array"},{"properties":{"ImageName":{"type":"string"},"Milestones":{"items":{},"type":"array"},"Name":{"type":"string"},"NextSeasonStart":{"anyOf":[{"type":"string"},{"type":"null"}]},"StartAt":{"type":"string"},"SubscriptionSeasonId":{"pattern":"^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$","type":"string"}},"required":["SubscriptionSeasonId","Name","ImageName","StartAt","NextSeasonStart","Milestones"],"type":"object"}]},"getApiUgcPurchasablesV1ItemsRoomByRoomId":{"items":{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"ItemId":{"type":"string"},"ItemType":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomId":{"type":"integer"}},"required":["ItemType","ItemId","Name","Description","ImageName","RoomId","Price","PurchaseCurrencyId","CreatedAt","ModifiedAt"],"type":"object"},"type":"array"},"getEconCustomAvatarItemsV1Owned":{"properties":{"Results":{"items":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"type":"array"},"TotalResults":{"type":"integer"}},"required":["Results","TotalResults"],"type":"object"},"getEconCustomAvatarItemsV1OwnedbyByAccountId":{"properties":{"Results":{"items":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"type":"array"},"TotalResults":{"type":"integer"}},"required":["Results","TotalResults"],"type":"object"},"getEconRoomEconConfigByRoomId":{"properties":{"EnableSortingTabs":{"type":"boolean"},"RoomId":{"type":"integer"}},"required":["RoomId","EnableSortingTabs"],"type":"object"},"getEconRoomGiftDropShopsRoomByRoomId":{"items":{},"type":"array"},"getEconRoomInventoryItemTagsRoomByRoomId":{"items":{"properties":{"Name":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"TagId":{"type":"integer"}},"required":["TagId","Name","Properties"],"type":"object"},"type":"array"},"getEconRoomInventoryRoomByRoomId":{"items":{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"IconColor":{"type":"integer"},"IconShape":{"type":"integer"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"NewTags":{"items":{"properties":{"Name":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"TagId":{"type":"integer"}},"required":["TagId","Name","Properties"],"type":"object"},"type":"array"},"OriginId":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomId":{"type":"integer"},"TagIds":{"items":{"type":"integer"},"type":"array"}},"required":["OriginId","RoomId","Name","Description","ImageName","CreatedAt","ModifiedAt","Properties","TagIds","NewTags","IconShape","IconColor"],"type":"object"},"type":"array"},"getEconRoomInventoryRoomByRoomIdPlayer":{"items":{"properties":{"ConcurrencyCode":{"type":"string"},"Count":{"type":"integer"},"CreatedAt":{"type":"string"},"ModifiedAt":{"type":"string"},"RoomId":{"type":"integer"},"RoomInventoryItemOriginId":{"type":"string"}},"required":["RoomId","RoomInventoryItemOriginId","Count","ConcurrencyCode","CreatedAt","ModifiedAt"],"type":"object"},"type":"array"},"getEconRoomOfferRoomByRoomId":{"items":{"properties":{"AllowRename":{"type":"boolean"},"CreatedAt":{"type":"string"},"Description":{"type":"string"},"HasDynamicPrice":{"type":"boolean"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"IsGiftable":{"type":"boolean"},"ItemMappings":{"anyOf":[{"items":{"properties":{"Count":{"type":"integer"},"ItemOriginId":{"type":"string"},"ItemType":{"type":"integer"}},"required":["ItemType","ItemOriginId","Count"],"type":"object"},"type":"array"},{"type":"null"}]},"MaxCountPerPurchase":{"type":"integer"},"MaxNumPurchasesPerPlayer":{"anyOf":[{"type":"integer"},{"type":"null"}]},"MaximumDynamicPrice":{"anyOf":[{"type":"integer"},{"type":"null"}]},"MinimumDynamicPrice":{"anyOf":[{"type":"integer"},{"type":"null"}]},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"OriginId":{"type":"string"},"Price":{"type":"integer"},"PriceUnitId":{},"RoomId":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["Name","Price","OriginId","RoomId","CreatedAt","ModifiedAt"],"type":"object"},"type":"array"},"getEconRoomOfferRoomByRoomIdPurchaseCounts":{"anyOf":[{"items":{},"type":"array"},{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"items":{},"type":"array"},"error_id":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["Value","Success","Error","error_id"],"type":"object"}]},"getEconRoomOfferRoomByRoomIdRecentPurchases":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"items":{},"type":"array"},"error_id":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["Value","Success","Error","error_id"],"type":"object"},"getPaintballBattlePassConfig":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"postApiAvatarV1LockeditemsBulk":{"items":{},"type":"array"},"postApiAvatarV2GiftsConsume":{"properties":{"error":{"type":"string"},"success":{"type":"boolean"},"value":{"type":"null"}},"required":["error","success","value"],"type":"object"},"postApiAvatarV2Set":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"postApiAvatarV3SavedSet":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"postApiAvatarV4SavedSet":{"properties":{"Slot":{"type":"integer"},"Success":{"type":"boolean"}},"required":["Success","Slot"],"type":"object"},"postApiCampusCardV1UpdateAndGetSubscription":{"anyOf":[{"properties":{"PlatformAccountSubscribedPlayerId":{"type":"null"},"Subscription":{"properties":{"CreatedAt":{"type":"string"},"ExpirationDate":{"type":"string"},"IsAutoRenewing":{"type":"boolean"},"Level":{"type":"integer"},"ModifiedAt":{"type":"string"},"Period":{"type":"integer"},"PlatformId":{"type":"string"},"PlatformPurchaseId":{"type":"string"},"PlatformType":{"anyOf":[{"type":"integer"},{"type":"null"}]},"RecNetPlayerId":{"type":"integer"},"SubscriptionId":{"type":"integer"}},"required":["SubscriptionId","RecNetPlayerId","PlatformType","PlatformId","PlatformPurchaseId","Level","Period","ExpirationDate","IsAutoRenewing","CreatedAt","ModifiedAt"],"type":"object"}},"required":["Subscription","PlatformAccountSubscribedPlayerId"],"type":"object"},{"properties":{"PlatformAccountSubscribedPlayerId":{"type":"null"},"Subscription":{"type":"null"}},"required":["Subscription","PlatformAccountSubscribedPlayerId"],"type":"object"}]},"postApiChallengeV2UpdateProgress":{"properties":{"ChallengeId":{"type":"integer"},"ChallengeMapId":{"type":"integer"},"Complete":{"type":"boolean"},"Config":{"type":"string"}},"required":["ChallengeMapId","ChallengeId","Config","Complete"],"type":"object"},"postApiChecklistV1Complete":{"properties":{"Balance":{"type":"integer"},"BalanceType":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"items":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"type":"array"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"}},"required":["BalanceUpdates","Balance","CurrencyType","BalanceType"],"type":"object"},"postApiChecklistV2Complete":{"properties":{"Balance":{"type":"integer"},"BalanceType":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"items":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"type":"array"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"}},"required":["BalanceUpdates","Balance","CurrencyType","BalanceType"],"type":"object"},"postApiConsumablesV1Consume":{"properties":{"error":{"type":"string"},"success":{"type":"boolean"},"value":{"type":"null"}},"required":["error","success","value"],"type":"object"},"postApiConsumablesV1QueryBulk":{"items":{},"type":"array"},"postApiGamerewardsV1Request":{"items":{},"type":"array"},"postApiInfluencerpartnerprogramRemove":{"properties":{"Error":{"type":"null"},"Success":{"type":"boolean"},"error_id":{"type":"null"}},"required":["Success","Error","error_id"],"type":"object"},"postApiInfluencerpartnerprogramSupport":{"properties":{"Error":{"type":"null"},"Success":{"type":"boolean"},"error_id":{"type":"null"}},"required":["Success","Error","error_id"],"type":"object"},"postApiItemWishlistsV1IsonwishlistBulk":{"items":{"type":"boolean"},"type":"array"},"postApiItemWishlistsV1WishlistAdd":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"CreatedAt":{"type":"string"},"CustomAvatarItemId":{"anyOf":[{"type":"string"},{"type":"null"}]},"PurchasableItemId":{"type":"integer"},"WishlistItemId":{"type":"string"}},"required":["WishlistItemId","AccountId","PurchasableItemId","CustomAvatarItemId","CreatedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiItemWishlistsV1WishlistRemove":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"CreatedAt":{"type":"string"},"CustomAvatarItemId":{"anyOf":[{"type":"string"},{"type":"null"}]},"PurchasableItemId":{"type":"integer"},"WishlistItemId":{"type":"string"}},"required":["WishlistItemId","AccountId","PurchasableItemId","CustomAvatarItemId","CreatedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiItemsBulkpurchase":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"Balance":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"properties":{"CustomAvatarItem":{"anyOf":[{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},{"type":"null"}]},"GiftPackage":{"anyOf":[{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},{"type":"null"}]},"PurchasableItemId":{"anyOf":[{"type":"integer"},{"type":"null"}]}},"required":["GiftPackage","PurchasableItemId","CustomAvatarItem"],"type":"object"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"},"Platform":{"type":"integer"}},"required":["Balance","CurrencyType","Platform","BalanceUpdates"],"type":"object"},{"type":"null"}]},"error_id":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["Success","Error","error_id","Value"],"type":"object"},"postApiItemsPurchaseInfos":{"items":{"properties":{"AvailableAt":{"anyOf":[{"type":"string"},{"type":"null"}]},"AvailableUntil":{"anyOf":[{"type":"string"},{"type":"null"}]},"CanApplySubscriberDiscount":{"type":"boolean"},"CanBeGifted":{"type":"boolean"},"IsFeatured":{"type":"boolean"},"ItemId":{"properties":{"itemId":{"type":"string"},"itemType":{"type":"integer"}},"required":["itemType","itemId"],"type":"object"},"NewUntil":{"anyOf":[{"type":"string"},{"type":"null"}]},"Prices":{"items":{"properties":{"CurrencyType":{"type":"integer"},"Price":{"type":"integer"},"StorefrontSaleData":{"anyOf":[{"properties":{"SaleEndDate":{"anyOf":[{"type":"string"},{"type":"null"}]},"SalePercent":{"type":"integer"},"SaleStartDate":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["SalePercent","SaleStartDate","SaleEndDate"],"type":"object"},{"type":"null"}]}},"required":["CurrencyType","Price","StorefrontSaleData"],"type":"object"},"type":"array"},"PurchaseMethodId":{"properties":{"Guid":{"anyOf":[{"type":"string"},{"type":"null"}]},"NumberId":{"anyOf":[{"type":"integer"},{"type":"null"}]},"Type":{"type":"integer"}},"required":["Type","NumberId","Guid"],"type":"object"},"SubscribersOnly":{"type":"boolean"}},"required":["ItemId","PurchaseMethodId","Prices","NewUntil","AvailableAt","AvailableUntil","CanBeGifted","CanApplySubscriberDiscount","SubscribersOnly","IsFeatured"],"type":"object"},"type":"array"},"postApiObjectivesV1Cleargroup":{"items":{},"type":"array"},"postApiObjectivesV1Updateobjective":{"properties":{"clearedAt":{"type":"string"},"group":{"type":"integer"},"isCompleted":{"type":"boolean"}},"required":["group","isCompleted","clearedAt"],"type":"object"},"postApiRoomCurrenciesV2Purchase":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"CurrencyBalanceResponse":{"properties":{"AccountId":{"type":"integer"},"Balance":{"type":"integer"},"CurrencyId":{"type":"string"},"ModifiedAt":{"type":"string"}},"required":["AccountId","CurrencyId","Balance","ModifiedAt"],"type":"object"},"TokenBalanceResponse":{"properties":{"Balance":{"type":"integer"},"CurrencyType":{"type":"integer"},"Platform":{"type":"integer"}},"required":["Balance","CurrencyType","Platform"],"type":"object"}},"required":["CurrencyBalanceResponse","TokenBalanceResponse"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiRoomconsumablesV1RoomConsumableAwardBulk":{"items":{"properties":{"ConsumableId":{"type":"string"},"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Response":{"anyOf":[{"properties":{"AwardedAt":{"type":"string"},"ConsumableId":{"type":"string"},"PlayerId":{"type":"integer"},"Quantity":{"type":"integer"}},"required":["PlayerId","ConsumableId","Quantity","AwardedAt"],"type":"object"},{"type":"null"}]},"Success":{"type":"boolean"}},"required":["ConsumableId","Success","Error","Response"],"type":"object"},"type":"array"},"postApiRoomcurrenciesV1AwardCurrencyBulk":{"items":{"properties":{"AccountId":{"type":"integer"},"CurrencyId":{"type":"string"},"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Response":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"AmountAwarded":{"type":"integer"},"AwardedAt":{"type":"string"},"Balance":{"type":"integer"},"CurrencyId":{"type":"string"}},"required":["AccountId","CurrencyId","Balance","AmountAwarded","AwardedAt"],"type":"object"},{"type":"null"}]},"Success":{"type":"boolean"}},"required":["AccountId","CurrencyId","Success","Error","Response"],"type":"object"},"type":"array"},"postApiRoomcurrenciesV1CreateCurrency":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"Color":{"type":"integer"},"CreatedAt":{"type":"string"},"CurrencyId":{"type":"string"},"CurrencyType":{"type":"number"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Limit":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"RoomId":{"type":"integer"},"Shape":{"type":"integer"}},"required":["CurrencyId","RoomId","Name","Description","CurrencyType","Limit","Shape","Color","ImageName","CreatedAt","ModifiedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiRoomcurrenciesV1CreatePurchaseOffer":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"CurrencyAmount":{"type":"integer"},"CurrencyId":{"type":"string"},"CurrencyPurchaseOfferId":{"type":"string"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Order":{"type":"integer"},"Price":{"type":"integer"}},"required":["CurrencyPurchaseOfferId","CurrencyId","Order","Name","CurrencyAmount","Price","ModifiedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiRoomcurrenciesV1DeletePurchaseOffer":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"CurrencyAmount":{"type":"integer"},"CurrencyId":{"type":"string"},"CurrencyPurchaseOfferId":{"type":"string"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Order":{"type":"integer"},"Price":{"type":"integer"}},"required":["CurrencyPurchaseOfferId","CurrencyId","Order","Name","CurrencyAmount","Price","ModifiedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiRoomcurrenciesV1UpdateCurrency":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"Color":{"type":"integer"},"CreatedAt":{"type":"string"},"CurrencyId":{"type":"string"},"CurrencyType":{"type":"number"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Limit":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"RoomId":{"type":"integer"},"Shape":{"type":"integer"}},"required":["CurrencyId","RoomId","Name","Description","CurrencyType","Limit","Shape","Color","ImageName","CreatedAt","ModifiedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postApiRoomkeysV1Awardbulk":{"items":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"RoomKeyId":{"type":"integer"}},"required":["RoomKeyId","AccountId"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"type":"array"},"postApiRoomkeysV1Create":{"properties":{"RoomKey":{"anyOf":[{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"ReplicationId":{"type":"string"},"RoomId":{"type":"integer"},"RoomKeyId":{"type":"integer"},"Type":{"type":"integer"}},"required":["RoomKeyId","ReplicationId","RoomId","Name","Description","Price","PurchaseCurrencyId","CreatedAt","ImageName","Type"],"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","RoomKey"],"type":"object"},"postApiRoomkeysV1OwnsBulk":{"items":{"properties":{"AccountId":{"type":"integer"},"DoesPlayerOwnRoomKey":{"type":"boolean"},"RoomKeyId":{"type":"integer"}},"required":["AccountId","RoomKeyId","DoesPlayerOwnRoomKey"],"type":"object"},"type":"array"},"postApiStorefrontsV1Purchasableitems":{"items":{},"type":"array"},"postApiStorefrontsV1PurchaseRoomKeyWithCurrency":{"properties":{"Balance":{"properties":{"AccountId":{"type":"integer"},"Balance":{"type":"integer"},"CurrencyId":{"type":"string"},"ModifiedAt":{"type":"string"}},"required":["AccountId","CurrencyId","Balance","ModifiedAt"],"type":"object"},"RoomKeyResponse":{"properties":{"RoomKey":{"anyOf":[{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","RoomKey"],"type":"object"}},"required":["Balance","RoomKeyResponse"],"type":"object"},"postApiStorefrontsV2BuyItem":{"properties":{"Balance":{"type":"integer"},"BalanceType":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"items":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"type":"array"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"}},"required":["BalanceUpdates","Balance","CurrencyType","BalanceType"],"type":"object"},"postApiStorefrontsV3BuyInvention":{"properties":{"BalanceUpdateResponse":{"properties":{"Balance":{"type":"integer"},"BalanceUpdates":{"items":{"properties":{"Data":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"UpdateResponse":{"type":"integer"}},"required":["UpdateResponse","Data"],"type":"object"},"type":"array"},"CurrencyType":{"type":"integer"},"Platform":{"type":"integer"}},"required":["BalanceUpdates","Balance","CurrencyType","Platform"],"type":"object"},"InventionResponse":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"properties":{"Invention":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"InventionVersion":{"type":"null"},"Status":{"type":"integer"},"TagsResponse":{"type":"null"}},"required":["Status","Invention","InventionVersion","TagsResponse"],"type":"object"},"error_id":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["Value","Success","Error","error_id"],"type":"object"}},"required":["InventionResponse","BalanceUpdateResponse"],"type":"object"},"postApiTimedCurrencyGrantsUpdate":{"additionalProperties":{},"propertyNames":{"type":"string"},"type":"object"},"postApiUgcPurchasablesV1ItemsBulk":{"items":{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"type":"string"},"ItemId":{"type":"string"},"ItemType":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomId":{"type":"integer"}},"required":["ItemType","ItemId","Name","Description","ImageName","RoomId","Price","PurchaseCurrencyId","CreatedAt","ModifiedAt"],"type":"object"},"type":"array"},"postCircuitsRoomRewardsGrantRoomBadge":{"properties":{"ErrorMessage":{"anyOf":[{"type":"string"},{"type":"null"}]},"ResponseCode":{"anyOf":[{"type":"number"},{"type":"number"},{"type":"number"}]}},"required":["ResponseCode","ErrorMessage"],"type":"object"},"postEconRoomInventoryRoomByRoomId":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"IconColor":{"type":"integer"},"IconShape":{"type":"integer"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"NewTags":{"items":{"properties":{"Name":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"TagId":{"type":"integer"}},"required":["TagId","Name","Properties"],"type":"object"},"type":"array"},"OriginId":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomId":{"type":"integer"},"TagIds":{"items":{"type":"integer"},"type":"array"}},"required":["OriginId","RoomId","Name","Description","ImageName","CreatedAt","ModifiedAt","Properties","TagIds","NewTags","IconShape","IconColor"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"postEconRoomInventoryV2Award":{"items":{"properties":{"PlayerRoomInventoryItem":{"anyOf":[{"properties":{"ConcurrencyCode":{"type":"string"},"Count":{"type":"integer"},"CreatedAt":{"type":"string"},"ModifiedAt":{"type":"string"},"RoomId":{"type":"integer"},"RoomInventoryItemOriginId":{"type":"string"}},"required":["RoomId","RoomInventoryItemOriginId","Count","ConcurrencyCode","CreatedAt","ModifiedAt"],"type":"object"},{"type":"null"}]},"Result":{"type":"integer"}},"required":["Result","PlayerRoomInventoryItem"],"type":"object"},"type":"array"},"postEconRoomOfferRoomByRoomId":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"AllowRename":{"type":"boolean"},"CreatedAt":{"type":"string"},"Description":{"type":"string"},"HasDynamicPrice":{"type":"boolean"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"IsGiftable":{"type":"boolean"},"ItemMappings":{"anyOf":[{"items":{"properties":{"Count":{"type":"integer"},"ItemOriginId":{"type":"string"},"ItemType":{"type":"integer"}},"required":["ItemType","ItemOriginId","Count"],"type":"object"},"type":"array"},{"type":"null"}]},"MaxCountPerPurchase":{"type":"integer"},"MaxNumPurchasesPerPlayer":{"anyOf":[{"type":"integer"},{"type":"null"}]},"MaximumDynamicPrice":{"anyOf":[{"type":"integer"},{"type":"null"}]},"MinimumDynamicPrice":{"anyOf":[{"type":"integer"},{"type":"null"}]},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"OriginId":{"type":"string"},"Price":{"type":"integer"},"PriceUnitId":{},"RoomId":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["Name","Price","OriginId","RoomId","CreatedAt","ModifiedAt"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"putApiRoomconsumablesV1RoomConsumable":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"MaximumCountPerPurchase":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomConsumableId":{"type":"string"},"RoomId":{"type":"integer"}},"required":["RoomConsumableId","RoomId","Name","Description","ImageName","Price","PurchaseCurrencyId","ModifiedAt","MaximumCountPerPurchase"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"},"putApiRoomconsumablesV1RoomConsumableByIdConsume":{"properties":{"InventoryItem":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"ConcurrencyCode":{"anyOf":[{"type":"string"},{"type":"null"}]},"Consumable":{"properties":{"Description":{"type":"string"},"ImageName":{"type":"string"},"IsGiftable":{"type":"boolean"},"MaximumCountPerPurchase":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomConsumableId":{"type":"string"},"RoomId":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["RoomConsumableId","RoomId","Name","Description","ImageName","Price","PurchaseCurrencyId","ModifiedAt","MaximumCountPerPurchase","IsGiftable","Visibility"],"type":"object"},"Count":{"type":"integer"},"ModifiedAt":{"type":"string"},"RoomConsumableId":{"type":"string"}},"required":["RoomConsumableId","AccountId","Count","ConcurrencyCode","ModifiedAt","Consumable"],"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","InventoryItem"],"type":"object"},"putApiRoomconsumablesV1RoomconsumableByIdPurchaseByVia":{"properties":{"BalanceUpdateResult":{"type":"integer"},"CurrencyBalanceResponse":{"properties":{"AccountId":{"type":"integer"},"Balance":{"type":"integer"},"CurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"ModifiedAt":{"type":"string"}},"required":["AccountId","CurrencyId","Balance","ModifiedAt"],"type":"object"},"OperationResult":{"properties":{"InventoryItem":{"anyOf":[{"properties":{"AccountId":{"type":"integer"},"ConcurrencyCode":{"anyOf":[{"type":"string"},{"type":"null"}]},"Consumable":{"properties":{"Description":{"type":"string"},"ImageName":{"type":"string"},"IsGiftable":{"type":"boolean"},"MaximumCountPerPurchase":{"type":"integer"},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomConsumableId":{"type":"string"},"RoomId":{"type":"integer"},"Visibility":{"type":"integer"}},"required":["RoomConsumableId","RoomId","Name","Description","ImageName","Price","PurchaseCurrencyId","ModifiedAt","MaximumCountPerPurchase","IsGiftable","Visibility"],"type":"object"},"Count":{"type":"integer"},"ModifiedAt":{"type":"string"},"RoomConsumableId":{"type":"string"}},"required":["RoomConsumableId","AccountId","Count","ConcurrencyCode","ModifiedAt","Consumable"],"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","InventoryItem"],"type":"object"}},"required":["BalanceUpdateResult","CurrencyBalanceResponse","OperationResult"],"type":"object"},"putApiRoomkeysV1UpdateAll":{"properties":{"RoomKey":{"anyOf":[{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"Name":{"type":"string"},"Price":{"type":"integer"},"PurchaseCurrencyId":{"anyOf":[{"type":"string"},{"type":"null"}]},"ReplicationId":{"type":"string"},"RoomId":{"type":"integer"},"RoomKeyId":{"type":"integer"},"Type":{"type":"integer"}},"required":["RoomKeyId","ReplicationId","RoomId","Name","Description","Price","PurchaseCurrencyId","CreatedAt","ImageName","Type"],"type":"object"},{"type":"null"}]},"Status":{"type":"integer"}},"required":["Status","RoomKey"],"type":"object"},"putEconRoomInventoryItemsByRoomIdByOriginId":{"properties":{"Error":{"anyOf":[{"type":"string"},{"type":"null"}]},"Success":{"type":"boolean"},"Value":{"anyOf":[{"properties":{"CreatedAt":{"type":"string"},"Description":{"type":"string"},"IconColor":{"type":"integer"},"IconShape":{"type":"integer"},"ImageName":{"anyOf":[{"type":"string"},{"type":"null"}]},"ModifiedAt":{"type":"string"},"Name":{"type":"string"},"NewTags":{"items":{"properties":{"Name":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"TagId":{"type":"integer"}},"required":["TagId","Name","Properties"],"type":"object"},"type":"array"},"OriginId":{"type":"string"},"Properties":{"anyOf":[{"type":"string"},{"type":"null"}]},"RoomId":{"type":"integer"},"TagIds":{"items":{"type":"integer"},"type":"array"}},"required":["OriginId","RoomId","Name","Description","ImageName","CreatedAt","ModifiedAt","Properties","TagIds","NewTags","IconShape","IconColor"],"type":"object"},{"type":"null"}]},"error_id":{"type":"null"}},"required":["Value","Success","Error","error_id"],"type":"object"}}`

var (
	econSchemasOnce  sync.Once
	econSchemasCache Obj
)

func econLoadSchemas() Obj {
	econSchemasOnce.Do(func() {
		econSchemasCache = Obj{}
		if v, err := DecodeJSONBytes([]byte(econSchemasJSON)); err == nil {
			if o, ok := v.(Obj); ok {
				econSchemasCache = o
			}
		}
	})
	return econSchemasCache
}

func econDictOf(v any) (Obj, bool) {
	if o, ok := v.(Obj); ok {
		return o, true
	}
	return nil, false
}

func econListOf(v any) ([]any, bool) {
	switch t := v.(type) {
	case nil:
		return nil, false
	case []any:
		return t, true
	case []Obj:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out, true
	case []string:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out, true
	case []int:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out, true
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		if _, isBytes := v.([]byte); isBytes {
			return nil, false
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = rv.Index(i).Interface()
		}
		return out, true
	}
	return nil, false
}

// econIsPyInt mirrors python isinstance(v, int) and not bool.
func econIsPyInt(v any) bool {
	switch t := v.(type) {
	case int, int64, uint64:
		return true
	case json.Number:
		_, err := t.Int64()
		return err == nil
	}
	return false
}

func econIsNumberVal(v any) bool {
	switch v.(type) {
	case int, int64, uint64, float64, json.Number:
		return true
	}
	return false
}

func econSample(schema any, depth int) any {
	schemaObj := AsObj(schema)
	if depth > 12 || schemaObj == nil || len(schemaObj) == 0 {
		return Obj{}
	}
	variants := []any{}
	if a := econAsList(schemaObj["anyOf"]); a != nil {
		variants = append(variants, a...)
	}
	if a := econAsList(schemaObj["oneOf"]); a != nil {
		variants = append(variants, a...)
	}
	for _, variant := range variants {
		if vo := AsObj(variant); vo != nil && vo["type"] != "null" {
			return econSample(variant, depth+1)
		}
	}
	var kinds string
	if arr, ok := econListOf(schemaObj["type"]); ok {
		kinds = "null"
		for _, k := range arr {
			if k != "null" {
				kinds = econText(k)
				break
			}
		}
	} else if ks, ok := schemaObj["type"].(string); ok {
		kinds = ks
	}
	if enumArr := AsArr(schemaObj["enum"]); len(enumArr) > 0 {
		return enumArr[0]
	}
	if kinds == "null" {
		return nil
	}
	if kinds == "object" {
		return econSampleObject(schemaObj, depth)
	}
	if _, hasProps := schemaObj["properties"]; hasProps {
		return econSampleObject(schemaObj, depth)
	}
	if kinds == "array" {
		items := schemaObj["items"]
		if !Truthy(items) {
			items = Obj{}
		}
		return []any{econSample(items, depth+1)}
	}
	if kinds == "integer" || kinds == "number" {
		return 0
	}
	if kinds == "boolean" {
		return false
	}
	if kinds == "string" {
		return ""
	}
	return Obj{}
}

func econSampleObject(schemaObj Obj, depth int) any {
	props := AsObj(schemaObj["properties"])
	result := Obj{}
	for name, ps := range props {
		result[name] = econSample(ps, depth+1)
	}
	return result
}

func econAcceptsNone(schema any) bool {
	o := AsObj(schema)
	if o == nil {
		return true
	}
	if o["type"] == "null" || len(o) == 0 {
		return true
	}
	if arr, ok := econListOf(o["type"]); ok {
		for _, k := range arr {
			if k == "null" {
				return true
			}
		}
	}
	variants := []any{}
	if a := econAsList(o["anyOf"]); a != nil {
		variants = append(variants, a...)
	}
	if a := econAsList(o["oneOf"]); a != nil {
		variants = append(variants, a...)
	}
	for _, variant := range variants {
		if vo := AsObj(variant); vo != nil && vo["type"] == "null" {
			return true
		}
	}
	return false
}

func econCompatible(template, value any) bool {
	if template == nil {
		return value == nil
	}
	if tObj, ok := template.(Obj); ok {
		if _, isDict := econDictOf(value); isDict {
			return true
		}
		return len(tObj) == 0
	}
	if _, isList := econListOf(template); isList {
		_, isValList := econListOf(value)
		return isValList
	}
	if _, ok := template.(bool); ok {
		_, okVal := value.(bool)
		return okVal
	}
	if econIsPyInt(template) {
		return econIsPyInt(value)
	}
	if _, ok := template.(string); ok {
		_, okVal := value.(string)
		return okVal
	}
	return true
}

func econApply(template, value, schema any) any {
	if value == nil {
		if econAcceptsNone(schema) {
			return nil
		}
		return DeepCopy(template)
	}
	if tObj, ok := template.(Obj); ok {
		vObj, isDict := econDictOf(value)
		if !isDict {
			if len(tObj) == 0 {
				if sObj := AsObj(schema); sObj != nil && len(sObj) == 0 {
					return value
				}
			}
			return DeepCopy(template)
		}
		if len(tObj) == 0 {
			return CloneObj(vObj)
		}
		props := Obj{}
		if sObj := AsObj(schema); sObj != nil {
			if p := AsObj(sObj["properties"]); p != nil {
				props = p
			}
		}
		result := Obj{}
		for key, childTemplate := range tObj {
			var childSchema any = Obj{}
			if cs, ok := props[key]; ok {
				childSchema = cs
			}
			if childVal, present := vObj[key]; present && econCompatible(childTemplate, childVal) {
				result[key] = econApply(childTemplate, childVal, childSchema)
			} else {
				result[key] = DeepCopy(childTemplate)
			}
		}
		return result
	}
	if tList, isListT := econListOf(template); isListT {
		vList, isValList := econListOf(value)
		if !isValList {
			return DeepCopy(template)
		}
		var itemsSchema any = Obj{}
		if sObj := AsObj(schema); sObj != nil {
			if it, ok := sObj["items"]; ok {
				itemsSchema = it
			}
		}
		var childTemplate any = Obj{}
		if len(tList) > 0 {
			childTemplate = tList[0]
		}
		out := make([]any, 0, len(vList))
		for _, item := range vList {
			if econCompatible(childTemplate, item) {
				out = append(out, econApply(childTemplate, item, itemsSchema))
			} else {
				out = append(out, DeepCopy(childTemplate))
			}
		}
		return out
	}
	if econCompatible(template, value) {
		return value
	}
	return DeepCopy(template)
}

// econShape projects value through the named operation's response schema.
func econShape(operationID string, value ...any) any {
	var v any
	if len(value) > 0 {
		v = value[0]
	}
	schemas := econLoadSchemas()
	var schema any = Obj{}
	if s, ok := schemas[operationID]; ok {
		schema = s
	}
	return econApply(econSample(schema, 0), v, schema)
}

// econEnvelope builds the {Value, Success, Error, error_id} envelope.
// Optional args: success bool (default true), error any (default nil).
func econEnvelope(operationID string, value any, rest ...any) any {
	success := true
	var errStr any
	if len(rest) > 0 && rest[0] != nil {
		if b, ok := rest[0].(bool); ok {
			success = b
		} else {
			success = Truthy(rest[0])
		}
	}
	if len(rest) > 1 {
		errStr = rest[1]
	}
	return econShape(operationID, Obj{
		"Value":    value,
		"Success":  success,
		"Error":    errStr,
		"error_id": nil,
	})
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

func econNow() string {
	return IsoNoMicro(NowUTC())
}

func econLater(seconds int) string {
	return IsoNoMicro(NowUTC().Add(time.Duration(seconds) * time.Second))
}

// econKey flattens compound key parts into one slash-free storage segment.
func econKey(parts ...any) string {
	strs := make([]string, len(parts))
	replacer := strings.NewReplacer("/", "_", "\\", "_")
	for i, part := range parts {
		strs[i] = replacer.Replace(PyStr(part))
	}
	return strings.Join(strs, "__")
}

func econAsInt(v any, def ...int) int {
	d := 0
	if len(def) > 0 {
		d = def[0]
	}
	if _, isBool := v.(bool); isBool {
		return d
	}
	return AsInt(v, d)
}

func econAsFloat(v any, def ...float64) float64 {
	d := 0.0
	if len(def) > 0 {
		d = def[0]
	}
	if _, isBool := v.(bool); isBool {
		return d
	}
	if AsObj(v) != nil {
		return d
	}
	if _, isList := econListOf(v); isList {
		return d
	}
	return AsFloat(v, d)
}

func econAsBool(v any, def ...bool) bool {
	d := false
	if len(def) > 0 {
		d = def[0]
	}
	switch t := v.(type) {
	case bool:
		return t
	case nil:
		return d
	case int:
		return t != 0
	case int64:
		return t != 0
	case uint64:
		return t != 0
	case float64:
		return t != 0
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f != 0
		}
		return d
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	default:
		s := strings.ToLower(strings.TrimSpace(PyStr(v)))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
}

func econText(v any, def ...string) string {
	d := ""
	if len(def) > 0 {
		d = def[0]
	}
	switch t := v.(type) {
	case nil:
		return d
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return pyFloatStr(t)
	case json.Number:
		return t.String()
	default:
		return d
	}
}

// econField is a case-insensitive, defensive field lookup.
func econField(data any, name string, def ...any) any {
	var dflt any
	if len(def) > 0 {
		dflt = def[0]
	}
	o := AsObj(data)
	if o == nil {
		return dflt
	}
	if val, ok := o[name]; ok {
		return val
	}
	lowered := Casefold(name)
	for key, val := range o {
		if Casefold(key) == lowered {
			return val
		}
	}
	return dflt
}

func econAsList(v any) []any {
	if v == nil {
		return []any{}
	}
	if s, ok := v.(string); ok && s == "" {
		return []any{}
	}
	if arr, ok := econListOf(v); ok {
		return arr
	}
	return []any{v}
}

// econOrValue mirrors python `a or b`.
func econOrValue(a, b any) any {
	if Truthy(a) {
		return a
	}
	return b
}

// econPayload reads a JSON, form, or verbatim body without rejecting.
func econPayload(c *Ctx) any {
	if c == nil {
		return Obj{}
	}
	ct := strings.ToLower(c.R.Header.Get("Content-Type"))
	if strings.Contains(ct, "json") {
		if v, err := c.JSONBody(); err == nil {
			return v
		}
	}
	form := c.PostForm()
	if len(form) > 0 {
		result := Obj{}
		for key, values := range form {
			if len(values) == 1 {
				result[key] = values[0]
			} else {
				arr := make([]any, len(values))
				for i, x := range values {
					arr[i] = x
				}
				result[key] = arr
			}
		}
		if len(result) > 0 {
			return result
		}
	}
	if v, err := c.JSONBody(); err == nil {
		return v
	}
	return Obj{}
}

// econRequiredAuth mirrors _required_auth: (accountID, claims, ok).
func econRequiredAuth(c *Ctx) (int, Obj, bool) {
	id, claims, ok := c.Auth()
	return id, claims, ok
}

// econRefused writes the bare 403 refusal, like _refused(Response()) .
func econRefused(c *Ctx) bool {
	c.Empty(403)
	return true
}

func econStaticJson(key string, def any) any {
	raw, ok := ReadStatic(key)
	if !ok || raw == nil {
		return def
	}
	v, err := DecodeJSONBytes(raw)
	if err != nil {
		return def
	}
	return v
}

func econDefaultAvatar() Obj {
	value := econStaticJson("default-avatar.json", Obj{})
	if o, ok := value.(Obj); ok {
		return o
	}
	return Obj{}
}

func econAvatarItemV4(item Obj) Obj {
	isBase := false
	if b, ok := item["IsBaseAvatarItem"].(bool); ok && b {
		isBase = true
	}
	return Obj{
		"avatarItemId":     econAsInt(item["AvatarItemId"]),
		"avatarItemDesc":   econText(item["AvatarItemDesc"]),
		"friendlyName":     econText(item["FriendlyName"]),
		"tooltip":          econText(item["Tooltip"]),
		"tagList":          econText(item["TagList"]),
		"avatarItemType":   econAsInt(item["AvatarItemType"]),
		"rarity":           econAsInt(item["Rarity"]),
		"isBaseAvatarItem": isBase,
	}
}

func econRecords(category string) []Obj {
	return IterRecords(category)
}

func econFind(category string, parts ...any) Obj {
	return ReadRecord(category, econKey(parts...))
}

// econSave mirrors _save(category, *parts, record): last arg is the record.
func econSave(category string, partsAndRecord ...any) Obj {
	if len(partsAndRecord) == 0 {
		return Obj{}
	}
	last := partsAndRecord[len(partsAndRecord)-1]
	record := AsObj(last)
	if record == nil {
		record = Obj{}
	}
	keyParts := partsAndRecord[:len(partsAndRecord)-1]
	WriteRecord(category, econKey(keyParts...), record)
	return record
}

func econDrop(category string, parts ...any) {
	DeleteRecord(category, econKey(parts...))
}

// ---------------------------------------------------------------------------
// Room ownership and balances
// ---------------------------------------------------------------------------

func econRoomOwner(roomID any) (int, bool) {
	record := econFind("econ_room_owners", roomID)
	if !Truthy(record) {
		return 0, false
	}
	return econAsInt(record["CreatorAccountId"]), true
}

func econRoomOwnerRecord(roomID any) Obj {
	record := econFind("econ_room_owners", roomID)
	if !Truthy(record) {
		return nil
	}
	return record
}

func econClaimRoom(roomID any, accountID int) {
	if _, ok := econRoomOwner(roomID); !ok {
		econSave("econ_room_owners", roomID, Obj{
			"RoomId":            econAsInt(roomID),
			"CreatorAccountId":  accountID,
			"CoOwnerAccountIds": []any{},
		})
	}
}

func econCanManageRoom(roomID any, accountID int, claims Obj) bool {
	record := econFind("econ_room_owners", roomID)
	if !Truthy(record) {
		return true
	}
	if econAsInt(record["CreatorAccountId"]) == accountID {
		return true
	}
	for _, item := range econAsList(record["CoOwnerAccountIds"]) {
		if econAsInt(item) == accountID {
			return true
		}
	}
	return HasRole(claims, "admin") || HasRole(claims, "moderator")
}

func econTokenBalance(accountID int, rest ...int) int {
	currencyType, platform := 2, -2
	if len(rest) > 0 {
		currencyType = rest[0]
	}
	if len(rest) > 1 {
		platform = rest[1]
	}
	record := econFind("econ_balances", accountID, currencyType, platform)
	if record == nil {
		record = Obj{
			"AccountId":    accountID,
			"CurrencyType": currencyType,
			"Platform":     platform,
			"Balance":      1500,
			"ModifiedAt":   econNow(),
		}
		econSave("econ_balances", accountID, currencyType, platform, record)
	}
	return econAsInt(record["Balance"])
}

func econSetTokenBalance(accountID, balance int, rest ...int) int {
	currencyType, platform := 2, -2
	if len(rest) > 0 {
		currencyType = rest[0]
	}
	if len(rest) > 1 {
		platform = rest[1]
	}
	record := Obj{
		"AccountId":    accountID,
		"CurrencyType": currencyType,
		"Platform":     platform,
		"Balance":      balance,
		"ModifiedAt":   econNow(),
	}
	econSave("econ_balances", accountID, currencyType, platform, record)
	return balance
}

func econRoomBalance(accountID int, currencyID string) int {
	record := econFind("econ_room_balances", accountID, currencyID)
	if record == nil {
		return 0
	}
	return econAsInt(record["Balance"])
}

func econSetRoomBalance(accountID int, currencyID string, balance int) Obj {
	record := Obj{
		"AccountId":  accountID,
		"CurrencyId": currencyID,
		"Balance":    balance,
		"ModifiedAt": econNow(),
	}
	econSave("econ_room_balances", accountID, currencyID, record)
	return record
}

// ---------------------------------------------------------------------------
// Gift boxes and level gifts
// ---------------------------------------------------------------------------

const econGiftIdsCategory = "econ_gift_ids"

var econGiftIdLock sync.Mutex

const econLevelGiftTokens = 25

func econNextGiftId() int {
	econGiftIdLock.Lock()
	defer econGiftIdLock.Unlock()
	record := econFind(econGiftIdsCategory, "counter")
	var cur any
	if record != nil {
		cur = record["Value"]
	}
	value := econAsInt(cur) + 1
	econSave(econGiftIdsCategory, "counter", Obj{"Value": value})
	return value
}

func econNewGiftBox(accountID int, payload Obj) Obj {
	boxID := UUID4()
	box := Obj{
		"Id":        econNextGiftId(),
		"GiftId":    boxID,
		"AccountId": accountID,
		"CreatedAt": econNow(),
	}
	for k, v := range payload {
		box[k] = v
	}
	econSave("econ_giftboxes", accountID, boxID, box)
	return box
}

func econGiftFrame(box Obj) Obj {
	return Obj{
		"Id":                        box["Id"],
		"FromGiftDropId":            0,
		"FromPlayerId":              box["FromPlayerId"],
		"ConsumableItemDesc":        econText(box["ConsumableItemDesc"]),
		"AvatarItemDesc":            econText(box["AvatarItemDesc"]),
		"AvatarItemType":            box["AvatarItemType"],
		"CustomAvatarItemId":        box["CustomAvatarItemId"],
		"EquipmentPrefabName":       econText(box["EquipmentPrefabName"]),
		"EquipmentModificationGuid": econText(box["EquipmentModificationGuid"]),
		"CurrencyType":              econAsInt(box["CurrencyType"]),
		"Currency":                  econAsInt(box["Currency"]),
		"Xp":                        econAsInt(box["Xp"]),
		"Level":                     0,
		"Platform":                  -1,
		"PlatformsToSpawnOn":        -1,
		"BalanceType":               -2,
		"GiftContext":               econAsInt(box["GiftContext"]),
		"GiftRarity":                econAsInt(box["GiftRarity"]),
		"Message":                   econText(box["Message"]),
	}
}

func econAnnounceGift(box Obj) {
	Notify("GiftPackageReceivedImmediate", []int{econAsInt(box["AccountId"])}, econGiftFrame(box))
}

func econGrantXpGift(accountID int, xp int, message string) Obj {
	box := econNewGiftBox(accountID, Obj{
		"FromPlayerId":              1,
		"GiftContext":               0,
		"ConsumableItemDesc":        "",
		"ConsumableCount":           0,
		"AvatarItemDesc":            "",
		"AvatarItemType":            nil,
		"CurrencyType":              0,
		"Currency":                  0,
		"Xp":                        xp,
		"PackageType":               0,
		"Message":                   message,
		"EquipmentPrefabName":       "",
		"EquipmentModificationGuid": "",
		"GiftRarity":                0,
		"Platform":                  -1,
		"PlatformsToSpawnOn":        -1,
		"BalanceType":               -2,
	})
	econAnnounceGift(box)
	return box
}

func econGrantLevelGifts(accountID int, grant Obj) {
	gained := econAsInt(grant["levelsGained"])
	if gained <= 0 {
		return
	}
	prog := AsObj(grant["progression"])
	level := econAsInt(prog["Level"])
	for reached := level - gained + 1; reached <= level; reached++ {
		balance := econTokenBalance(accountID) + econLevelGiftTokens
		econSetTokenBalance(accountID, balance)
		box := econNewGiftBox(accountID, Obj{
			"FromPlayerId":              1,
			"GiftContext":               0,
			"ConsumableItemDesc":        "",
			"ConsumableCount":           0,
			"AvatarItemDesc":            "",
			"AvatarItemType":            nil,
			"CurrencyType":              2,
			"Currency":                  econLevelGiftTokens,
			"Xp":                        0,
			"PackageType":               0,
			"Message":                   fmt.Sprintf("Level %d!", reached),
			"EquipmentPrefabName":       "",
			"EquipmentModificationGuid": "",
			"GiftRarity":                0,
			"Platform":                  -1,
			"PlatformsToSpawnOn":        -1,
			"BalanceType":               -2,
		})
		econAnnounceGift(box)
		Notify("StorefrontBalanceUpdate", []int{accountID}, Obj{"Balance": balance, "CurrencyType": 2, "Platform": -2})
	}
}

// ---------------------------------------------------------------------------
// Custom avatar item ownership and storefront gift boxes
// ---------------------------------------------------------------------------

func econCustomAvatarItem(itemID any) Obj {
	wanted := econText(itemID)
	if wanted == "" {
		return nil
	}
	if rec := econFind("customavataritems", wanted); Truthy(rec) {
		return rec
	}
	if rec := econFind("econ_custom_avatar_items", wanted); Truthy(rec) {
		return rec
	}
	return StoreCustomItem(wanted)
}

func econQuestAssetName(name any) any {
	s, ok := name.(string)
	if !ok || s == "" {
		return name
	}
	if !strings.HasSuffix(s, ".assetbundle") {
		return name
	}
	if strings.HasPrefix(s, "quest/") {
		return s
	}
	return "quest/" + s
}

// econProjectOwnedCustomItem clones a custom item for a response and, when
// quest is true, points its saves at the quest assetbundles (recflare's
// toQuestCustomAvatarItem).
func econProjectOwnedCustomItem(record Obj, quest ...bool) Obj {
	q := false
	if len(quest) > 0 {
		q = quest[0]
	}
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
	if !q {
		return result
	}
	saves, isList := econListOf(result["CurrentSaves"])
	if !isList {
		return result
	}
	projected := make([]any, 0, len(saves))
	for _, save := range saves {
		so := AsObj(save)
		if so == nil {
			projected = append(projected, save)
			continue
		}
		ns := CloneObj(so)
		ns["UnityAsset"] = econQuestAssetName(ns["UnityAsset"])
		ns["UnityAsset2"] = econQuestAssetName(ns["UnityAsset2"])
		if v, exists := ns["QuestUnityAssetHash"]; exists && v != nil {
			ns["UnityAssetHash"] = v
		}
		if v, exists := ns["QuestUnityAsset2Hash"]; exists && v != nil {
			ns["UnityAsset2Hash"] = v
		}
		projected = append(projected, ns)
	}
	result["CurrentSaves"] = projected
	cdnFillQuestHashes(result)
	return result
}

var econGuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func econValidGuid(value any) bool {
	s, ok := value.(string)
	return ok && econGuidRe.MatchString(s)
}

func econSafeCustomItem(record Obj) Obj {
	itemID := econText(record["CustomAvatarItemId"])
	if !econValidGuid(itemID) {
		fmt.Printf("[econ:custom-items] dropping item with non-Guid id %s\n", pyReprString(itemID))
		return nil
	}
	result := CloneObj(record)
	if !econValidGuid(result["RankedEntityId"]) {
		result["RankedEntityId"] = itemID
	}
	return result
}

func econAllCustomAvatarItemRecords() []Obj {
	found := Obj{}
	order := []string{}
	add := func(stock Obj, overwrite bool) {
		key := Casefold(econText(stock["CustomAvatarItemId"]))
		if _, exists := found[key]; exists {
			if overwrite {
				found[key] = stock
			}
			return
		}
		found[key] = stock
		order = append(order, key)
	}
	for _, record := range StoreCustomItems() {
		stock := econSafeCustomItem(record)
		if stock == nil {
			continue
		}
		add(stock, true)
	}
	for _, category := range []string{"customavataritems", "econ_custom_avatar_items"} {
		for _, record := range econRecords(category) {
			safe := econSafeCustomItem(record)
			if safe == nil {
				continue
			}
			add(safe, false)
		}
	}
	result := make([]Obj, 0, len(order))
	for _, k := range order {
		if o, ok := found[k].(Obj); ok {
			result = append(result, o)
		}
	}
	return result
}

// econOwnsCustomAvatarItem reports whether accountID owns the custom item:
// they created it or have a purchase row for it. Owning a GUID in the store
// catalog is not ownership.
func econOwnsCustomAvatarItem(accountID int, itemID any) bool {
	wanted := econText(itemID)
	if wanted == "" {
		return false
	}
	if record := econCustomAvatarItem(wanted); record != nil && econAsInt(record["CreatorAccountId"], 0) == accountID {
		return true
	}
	wantedKey := Casefold(wanted)
	for _, record := range econRecords("econ_inventories") {
		if econAsInt(record["AccountId"]) != accountID || econAsInt(record["ItemType"]) != 3 {
			continue
		}
		held := econText(econOrValue(record["ItemId"], record["CustomAvatarItemId"]))
		if Casefold(held) == wantedKey {
			return true
		}
	}
	return false
}

func econGrantCustomAvatarItem(accountID int, itemID any, from ...int) Obj {
	fromID := 1
	if len(from) > 0 {
		fromID = from[0]
	}
	wanted := econText(itemID)
	grant := Obj{
		"AccountId":          accountID,
		"ItemId":             wanted,
		"CustomAvatarItemId": wanted,
		"ItemType":           3,
		"FromAccountId":      fromID,
		"GrantedAt":          econNow(),
	}
	econSave("econ_inventories", accountID, wanted, grant)
	return grant
}

type econOwnedCustomEntry struct {
	key      string
	acquired string
	record   Obj
}

// econOwnedCustomAvatarRecords mirrors getOwnedCustomAvatarItems: bought rows
// plus items the account created (drafts included), oldest first.
func econOwnedCustomAvatarRecords(accountID int, quest ...bool) []Obj {
	q := false
	if len(quest) > 0 {
		q = quest[0]
	}
	entries := []econOwnedCustomEntry{}
	seen := map[string]bool{}
	for _, grant := range econRecords("econ_inventories") {
		if econAsInt(grant["AccountId"]) != accountID || econAsInt(grant["ItemType"]) != 3 {
			continue
		}
		itemID := econText(econOrValue(grant["ItemId"], grant["CustomAvatarItemId"]))
		record := econCustomAvatarItem(itemID)
		if record == nil {
			continue
		}
		key := Casefold(itemID)
		if seen[key] {
			continue
		}
		seen[key] = true
		acquired := econText(econOrValue(grant["GrantedAt"], grant["PurchasedAt"]))
		if acquired == "" {
			acquired = econText(record["CreatedAt"])
		}
		entries = append(entries, econOwnedCustomEntry{key: key, acquired: acquired, record: record})
	}
	for _, record := range econAllCustomAvatarItemRecords() {
		if econAsInt(record["CreatorAccountId"], 0) != accountID {
			continue
		}
		itemID := econText(record["CustomAvatarItemId"])
		key := Casefold(itemID)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		entries = append(entries, econOwnedCustomEntry{
			key: key, acquired: econText(record["CreatedAt"]), record: record,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].acquired != entries[j].acquired {
			return entries[i].acquired < entries[j].acquired
		}
		return entries[i].key < entries[j].key
	})
	rows := make([]Obj, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, econProjectOwnedCustomItem(entry.record, q))
	}
	return rows
}

func econHoldsInventoryValue(accountID int, key string, value string) bool {
	wanted := Casefold(value)
	for _, record := range econRecords("econ_inventories") {
		if econAsInt(record["AccountId"]) == accountID && Casefold(econText(record[key])) == wanted {
			return true
		}
	}
	return false
}

func econHoldsEquipment(accountID int, guid string) bool {
	wanted := Casefold(guid)
	for _, record := range econRecords("econ_equipment") {
		if econAsInt(record["AccountId"]) != accountID {
			continue
		}
		if Casefold(econText(record["ModificationGuid"])) == wanted ||
			Casefold(econText(record["EquipmentModificationGuid"])) == wanted {
			return true
		}
	}
	return false
}

func econGiftContent(drop Obj, gift Obj, from ...int) Obj {
	fromID := econCoachAccountID
	if len(from) > 0 {
		fromID = from[0]
	}
	var ctxAny any
	if gift != nil {
		if v, exists := gift["GiftContext"]; exists && v != nil {
			ctxAny = v
		}
	}
	message := econGiftMessage(gift)
	return econBuildGiftContent(drop, message, 0, 0, 0, fromID, ctxAny)
}

func econGiftPackage(box Obj, content Obj, receiverID int) Obj {
	return econMakeGiftPackage(box, receiverID)
}

func econCatalogEntry(catalogID any) Obj {
	wanted := econAsInt(catalogID, -1)
	for _, entry := range StoreEntries() {
		if econAsInt(entry["catalog_id"], -2) == wanted {
			return entry
		}
	}
	return nil
}

func econPyIntValue(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
	}
	return 0, false
}

func econCatalogCharge(listing Obj, currencyType int, requested any, subscriber bool) (int, bool) {
	req, isInt := econPyIntValue(requested)
	if !isInt {
		return 0, false
	}
	regular := -1
	hasRegular := false
	if prices, ok := econListOf(listing["Prices"]); ok {
		for _, p := range prices {
			if po := AsObj(p); po != nil && econAsInt(po["CurrencyType"]) == currencyType {
				regular = econAsInt(po["Price"])
				hasRegular = true
				break
			}
		}
	}
	if !hasRegular {
		return 0, false
	}
	if req == regular {
		return req, true
	}
	if !subscriber {
		return 0, false
	}
	listed := -1
	hasListed := false
	if prices, ok := econListOf(listing["SubscriberPrices"]); ok {
		for _, p := range prices {
			if po := AsObj(p); po != nil && econAsInt(po["CurrencyType"]) == currencyType {
				listed = econAsInt(po["Price"])
				hasListed = true
				break
			}
		}
	}
	floor := int(float64(regular) * 0.9)
	if hasListed && listed < floor {
		floor = listed
	}
	if floor <= req && req < regular {
		return req, true
	}
	return 0, false
}

func econLineGift(entry Obj) Obj {
	gift := econField(entry, "Gift")
	if o := AsObj(gift); o != nil {
		return o
	}
	return nil
}

func econLineReceiver(gift Obj, buyerID int) int {
	recipient := 0
	if Truthy(gift) {
		recipient = econAsInt(econField(gift, "ToPlayerId"), 0)
	}
	if recipient != 0 {
		return recipient
	}
	return buyerID
}

func econResolveGiftDrop(listing Obj, accountID int) Obj {
	drop := AsObj(listing["GiftDrop"])
	if drop == nil {
		drop = Obj{}
	}
	if !Truthy(drop["IsQuery"]) {
		return drop
	}
	rarity := econAsInt(drop["QueryRedirectRarity"], econAsInt(drop["Rarity"]))
	pool := []Obj{}
	for _, entry := range StoreEntries() {
		candidate := AsObj(entry["gift"])
		if candidate == nil {
			candidate = Obj{}
		}
		if Truthy(candidate["IsQuery"]) || econAsInt(candidate["Rarity"]) != rarity {
			continue
		}
		avatarDesc := econText(candidate["AvatarItemDesc"])
		customID := econText(candidate["CustomAvatarItemId"])
		equipmentGuid := econText(candidate["EquipmentModificationGuid"])
		if avatarDesc == "" && customID == "" && equipmentGuid == "" {
			continue
		}
		if avatarDesc != "" && econHoldsInventoryValue(accountID, "AvatarItemDesc", avatarDesc) {
			continue
		}
		if customID != "" && econOwnsCustomAvatarItem(accountID, customID) {
			continue
		}
		if equipmentGuid != "" && econHoldsEquipment(accountID, equipmentGuid) {
			continue
		}
		pool = append(pool, candidate)
	}
	if len(pool) > 0 {
		return pool[rand.Intn(len(pool))]
	}
	return drop
}

func econGrantStorefrontDrop(accountID int, drop Obj, rest ...int) {
	fromID, count := econCoachAccountID, 1
	if len(rest) > 0 {
		fromID = rest[0]
	}
	if len(rest) > 1 {
		count = rest[1]
	}
	if count < 1 {
		count = 1
	}
	if econText(drop["AvatarItemDesc"]) != "" {
		econGrantAvatarItem(accountID, drop)
	}
	if customID := econText(drop["CustomAvatarItemId"]); customID != "" {
		econGrantCustomAvatarItem(accountID, customID, fromID)
	}
	if guid := econText(drop["EquipmentModificationGuid"]); guid != "" {
		econGrantEquipment(accountID, drop)
	}
	if desc := econText(drop["ConsumableItemDesc"]); desc != "" {
		units := econConsumablePackSize(drop) * count
		econGrantConsumable(accountID, desc, units)
	}
}

func econBuyStorefrontListing(accountID int, listing Obj, gift Obj, from ...int) Obj {
	fromID := 1
	if len(from) > 0 {
		fromID = from[0]
	}
	drop := econResolveGiftDrop(listing, accountID)
	econGrantStorefrontDrop(accountID, drop, fromID)
	content := econGiftContent(drop, gift, fromID)
	box := econNewGiftBox(accountID, content)
	result := Obj{"Id": box["GiftId"]}
	for k, v := range content {
		result[k] = v
	}
	return result
}

// ---------------------------------------------------------------------------
// Avatar catalogue, objectives, checklists and wishlists
// ---------------------------------------------------------------------------

func econHPostApiAvatarV1LockeditemsBulk(c *Ctx) {
	catalogue := econCatalogAvatarItems()
	requested := []string{}
	if v, err := c.JSONBody(); err == nil {
		if body := AsObj(v); body != nil {
			if arr, ok := body["AvatarItemDescriptions"].([]any); ok {
				for _, item := range arr {
					if s, ok := item.(string); ok {
						requested = append(requested, s)
					}
				}
			}
		}
	}
	if len(requested) == 0 {
		c.OK(catalogue)
		return
	}
	wanted := map[string]bool{}
	for _, desc := range requested {
		wanted[desc] = true
	}
	filtered := make([]any, 0)
	for _, item := range catalogue {
		row := AsObj(item)
		if row != nil && wanted[econText(row["AvatarItemDesc"])] {
			filtered = append(filtered, row)
		}
	}
	c.OK(filtered)
}

var (
	econDefaultAvatarOnce sync.Once
	econDefaultAvatarList []any
)

// econDefaultAvatarItems returns the default-unlocked avatar items, excluding
// any item that is sold for a non-zero price in a storefront.
func econDefaultAvatarItems() []any {
	econDefaultAvatarOnce.Do(func() {
		sold := StoreSoldAvatarDescs()
		raw := econStaticJson("default-avatar-items.json", []any{})
		list, isList := raw.([]any)
		if !isList {
			list = []any{}
		}
		filtered := make([]any, 0, len(list))
		for _, item := range list {
			o := AsObj(item)
			if o == nil {
				continue
			}
			desc, _ := o["AvatarItemDesc"].(string)
			if desc != "" && sold[desc] {
				continue
			}
			filtered = append(filtered, item)
		}
		econDefaultAvatarList = filtered
	})
	return econDefaultAvatarList
}

func econHGetApiAvatarV1Defaultunlocked(c *Ctx) {
	c.OK(econShape("getApiAvatarV1Defaultunlocked", econDefaultAvatarItems()))
}

func econHGetApiAvatarV1Defaultbaseavataritems(c *Ctx) {
	c.OK(econShape("getApiAvatarV1Defaultbaseavataritems", econStaticJson("default-base-avatar-items.json", []any{})))
}

func econHGetApiAvatarV4Items(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	owned := []Obj{}
	for _, record := range econRecords("econ_inventories") {
		if econAsInt(record["AccountId"]) != accountID {
			continue
		}
		if econAsInt(record["ItemType"], 2) == 3 {
			continue
		}
		descriptor := econText(econOrValue(record["AvatarItemDesc"], record["ItemId"]))
		if !strings.Contains(descriptor, ",") {
			continue
		}
		owned = append(owned, record)
	}
	sort.SliceStable(owned, func(i, j int) bool {
		di := econText(econOrValue(owned[i]["AvatarItemDesc"], owned[i]["ItemId"]))
		dj := econText(econOrValue(owned[j]["AvatarItemDesc"], owned[j]["ItemId"]))
		return di < dj
	})
	defaultList := econDefaultAvatarItems()
	items := make([]any, 0, len(owned)+len(defaultList))
	for _, item := range owned {
		items = append(items, econAvatarItemV4(item))
	}
	for _, item := range defaultList {
		if io := AsObj(item); io != nil {
			items = append(items, econAvatarItemV4(io))
		}
	}
	c.OK(items)
}

func econHGetEconCustomAvatarItemsOwnedby(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	target := econAsInt(c.Param("accountId"))
	quest := econAsInt(c.Query("unityAssetTarget")) == 2
	outfitTypes := map[int]bool{}
	for _, name := range []string{"outfitType", "outfitTypes"} {
		for _, raw := range c.QueryAll(name) {
			if v := econAsInt(raw, -1); v >= 0 {
				outfitTypes[v] = true
			}
		}
	}
	owned := econOwnedCustomAvatarRecords(target, false)
	visible := make([]Obj, 0, len(owned))
	for _, record := range owned {
		if target != accountID && econAsInt(record["Accessibility"], 0) == 0 {
			continue
		}
		if len(outfitTypes) > 0 && !outfitTypes[econAsInt(record["OutfitType"], 101)] {
			continue
		}
		if quest {
			record = econProjectOwnedCustomItem(record, true)
		}
		visible = append(visible, record)
	}
	total := len(visible)
	skip := econAsInt(c.Query("skip"))
	if skip < 0 {
		skip = 0
	}
	take := econAsInt(c.Query("take"), 1000)
	if take < 0 {
		take = 0
	}
	if take > 1000 {
		take = 1000
	}
	if skip > len(visible) {
		skip = len(visible)
	}
	end := skip + take
	if end > len(visible) {
		end = len(visible)
	}
	page := visible[skip:end]
	c.OK(Obj{"Results": page, "TotalResults": total})
}

func econHPostCircuitsRoomRewardsGrantRoomBadge(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	target := econAsInt(econField(body, "TargetAccountId"))
	badgeID := econText(econField(body, "BadgeCustomAvatarItemId"))
	badge := econFind("econ_custom_avatar_items", badgeID)
	if !Truthy(badge) || !Truthy(badge["IsPublished"]) {
		c.OK(econShape("postCircuitsRoomRewardsGrantRoomBadge", Obj{"ResponseCode": 2, "ErrorMessage": nil}))
		return
	}
	if Truthy(econFind("econ_badge_grants", target, badgeID)) {
		c.OK(econShape("postCircuitsRoomRewardsGrantRoomBadge", Obj{"ResponseCode": 1, "ErrorMessage": nil}))
		return
	}
	grant := Obj{
		"AccountId":               target,
		"BadgeCustomAvatarItemId": badgeID,
		"RoomInstanceId":          econAsInt(econField(body, "RoomInstanceId")),
		"GrantMessage":            econText(econField(body, "GrantMessage")),
		"GrantedBy":               accountID,
		"CreatedAt":               econNow(),
	}
	econSave("econ_badge_grants", target, badgeID, grant)
	econNewGiftBox(target, Obj{"BadgeCustomAvatarItemId": badgeID})
	Notify("RoomBadgeGranted", []int{target}, grant)
	c.OK(econShape("postCircuitsRoomRewardsGrantRoomBadge", Obj{"ResponseCode": 0, "ErrorMessage": nil}))
}

func econHGetEconCustomAvatarItemsOwned(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	quest := econAsInt(c.Query("unityAssetTarget")) == 2
	results := econOwnedCustomAvatarRecords(accountID, quest)
	c.OK(Obj{"Results": results, "TotalResults": len(results)})
}

func econHGetApiObjectivesMyprogress(c *Ctx) {
	c.OK(econStaticJson("my-progress.json", Obj{"Objectives": []any{}, "ObjectiveGroups": []any{}}))
}

func econHGetApiObjectivesCleargroupGet(c *Ctx) {
	c.OK(econShape("getApiObjectivesV1Cleargroup", []any{}))
}

func econHGetApiObjectivesCleargroupPost(c *Ctx) {
	c.OK(econShape("postApiObjectivesV1Cleargroup", []any{}))
}

func econHPostApiObjectivesUpdateobjective(c *Ctx) {
	body := econPayload(c)
	group := econAsInt(econField(body, "Group"))
	c.OK(econShape("postApiObjectivesV1Updateobjective", Obj{
		"group":       group,
		"isCompleted": false,
		"clearedAt":   econNow(),
	}))
}

func econHGetApiAvatarV2(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	saved := econFind("econ_avatars", accountID)
	var value any
	if Truthy(saved) {
		value = saved
	} else {
		value = econDefaultAvatar()
	}
	c.OK(econShape("getApiAvatarV2", value))
}

func econHPostApiAvatarV2Set(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	bodyObj := AsObj(body)
	if bodyObj == nil {
		c.Empty(400)
		return
	}
	econSave("econ_avatars", accountID, CloneObj(bodyObj))
	c.OK(econShape("postApiAvatarV2Set", bodyObj))
}

func econChecklistRows() []Obj {
	objectives := []int{38, 32, 2, 30, 6}
	rows := make([]Obj, 0, len(objectives))
	for index, objective := range objectives {
		rows = append(rows, Obj{
			"Order":        index,
			"Objective":    objective,
			"Count":        1,
			"CreditAmount": 25,
		})
	}
	return rows
}

func econHGetApiChecklistV1Current(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiChecklistV1Current", econChecklistRows()))
}

func econHGetApiChecklistV2Current(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiChecklistV2Current", econChecklistRows()))
}

func econZeroBalance() Obj {
	return Obj{
		"BalanceUpdates": []any{},
		"Balance":        0,
		"CurrencyType":   2,
		"BalanceType":    -2,
	}
}

func econHPostApiChecklistV1Complete(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	_ = econPayload(c)
	c.OK(econShape("postApiChecklistV1Complete", econZeroBalance()))
}

func econHPostApiChecklistV2Complete(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	_ = econPayload(c)
	c.OK(econShape("postApiChecklistV2Complete", econZeroBalance()))
}

func econWishlistEntries(accountID int) []Obj {
	entries := []Obj{}
	for _, record := range econRecords("econ_wishlists") {
		if econAsInt(record["AccountId"]) == accountID {
			entries = append(entries, record)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return econText(entries[i]["CreatedAt"]) > econText(entries[j]["CreatedAt"])
	})
	return entries
}

func econWishlistItem(body any) (int, any) {
	purchasable := strings.TrimSpace(econText(econField(body, "purchasableItemId")))
	custom := strings.TrimSpace(econText(econField(body, "customAvatarItemId")))
	if purchasable != "" && purchasable != "0" {
		return econAsInt(purchasable), nil
	}
	if custom != "" {
		return 0, custom
	}
	return 0, nil
}

func econWishlistTarget(body any) (string, string) {
	purchasable := strings.TrimSpace(econText(econField(body, "purchasableItemId")))
	custom := strings.TrimSpace(econText(econField(body, "customAvatarItemId")))
	if purchasable != "" && purchasable != "0" {
		return "PurchasableItemId", purchasable
	}
	if custom != "" {
		return "CustomAvatarItemId", custom
	}
	return "", ""
}

func econHGetApiWishlistMe(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiItemWishlistsV1WishlistMe", econWishlistEntries(accountID)))
}

func econHGetApiWishlistByAccount(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	c.OK(econShape("getApiItemWishlistsV1WishlistByAccountId", econWishlistEntries(econAsInt(c.Param("accountId")))))
}

func econHPostApiWishlistAdd(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	field, value := econWishlistTarget(body)
	if field == "" {
		c.OK(econEnvelope("postApiItemWishlistsV1WishlistAdd", nil, false, "No item specified"))
		return
	}
	for _, entry := range econWishlistEntries(accountID) {
		if econText(entry[field]) == value {
			c.OK(econEnvelope("postApiItemWishlistsV1WishlistAdd", entry, true, nil))
			return
		}
	}
	var purchasable any = 0
	var custom any
	if field == "PurchasableItemId" {
		purchasable = econAsInt(value)
	} else {
		custom = value
	}
	entry := Obj{
		"WishlistItemId":     UUID4(),
		"AccountId":          accountID,
		"PurchasableItemId":  purchasable,
		"CustomAvatarItemId": custom,
		"CreatedAt":          econNow(),
	}
	econSave("econ_wishlists", accountID, entry["WishlistItemId"], entry)
	c.OK(econEnvelope("postApiItemWishlistsV1WishlistAdd", entry, true, nil))
}

func econHPostApiWishlistRemove(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	field, value := econWishlistTarget(body)
	if field == "" {
		c.OK(econEnvelope("postApiItemWishlistsV1WishlistRemove", nil, false, "No item specified"))
		return
	}
	var removed any
	for _, entry := range econWishlistEntries(accountID) {
		if econText(entry[field]) == value {
			removed = entry
			econDrop("econ_wishlists", accountID, entry["WishlistItemId"])
			break
		}
	}
	c.OK(econEnvelope("postApiItemWishlistsV1WishlistRemove", removed, true, nil))
}

func econHPostApiWishlistIsOnBulk(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	field, value := econWishlistTarget(body)
	rawIDs := econField(body, "accountIds")
	if !Truthy(rawIDs) {
		rawIDs = []any{}
	}
	accountIDs := []int{}
	for _, item := range econAsList(rawIDs) {
		for _, part := range strings.Split(econText(item), ",") {
			if strings.TrimSpace(part) != "" {
				accountIDs = append(accountIDs, econAsInt(part))
			}
		}
	}
	if field == "" {
		answers := make([]any, 0, len(accountIDs))
		for range accountIDs {
			answers = append(answers, false)
		}
		c.OK(econShape("postApiItemWishlistsV1IsonwishlistBulk", answers))
		return
	}
	answers := []any{}
	for _, accountID := range accountIDs {
		found := false
		for _, entry := range econWishlistEntries(accountID) {
			if econText(entry[field]) == value {
				found = true
				break
			}
		}
		answers = append(answers, found)
	}
	c.OK(econShape("postApiItemWishlistsV1IsonwishlistBulk", answers))
}

func econHGetApiAvatarV3Saved(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	slots := []any{}
	for _, record := range econRecords("econ_avatar_slots") {
		if econAsInt(record["AccountId"]) == accountID {
			slots = append(slots, record["Outfit"])
		}
	}
	c.OK(econShape("getApiAvatarV3Saved", slots))
}

func econAvatarSlotBody(c *Ctx) (int, Obj, Obj, bool) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return 0, nil, nil, false
	}
	body := econPayload(c)
	bodyObj := AsObj(body)
	slotVal, hasSlot := any(nil), false
	if bodyObj != nil {
		slotVal, hasSlot = bodyObj["Slot"]
	}
	if bodyObj == nil || !hasSlot || !econIsNumberVal(slotVal) {
		c.Empty(400)
		return 0, nil, nil, false
	}
	slot := econAsInt(slotVal)
	record := Obj{
		"AccountId":  accountID,
		"Slot":       slot,
		"Outfit":     CloneObj(bodyObj),
		"ModifiedAt": econNow(),
	}
	econSave("econ_avatar_slots", accountID, slot, record)
	return slot, bodyObj, record, true
}

func econHPostApiAvatarV3SavedSet(c *Ctx) {
	_, bodyObj, _, ok := econAvatarSlotBody(c)
	if !ok {
		return
	}
	c.OK(econShape("postApiAvatarV3SavedSet", bodyObj))
}

func econHPostApiAvatarV4SavedSet(c *Ctx) {
	slot, _, _, ok := econAvatarSlotBody(c)
	if !ok {
		return
	}
	c.OK(econShape("postApiAvatarV4SavedSet", Obj{"Success": true, "Slot": slot}))
}

func econHGetApiAvatarV2Gifts(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	found := []Obj{}
	for _, record := range econRecords("econ_giftboxes") {
		if econAsInt(record["AccountId"]) != accountID {
			continue
		}
		box := CloneObj(record)
		if !econIsPyInt(box["Id"]) {
			box["Id"] = econNextGiftId()
			econSave("econ_giftboxes", accountID, econText(box["GiftId"]), box)
		}
		found = append(found, box)
	}
	sort.SliceStable(found, func(i, j int) bool {
		return econAsInt(found[i]["Id"], 0) < econAsInt(found[j]["Id"], 0)
	})
	boxes := make([]any, 0, len(found))
	for _, box := range found {
		boxes = append(boxes, econStoredGiftDTO(box))
	}
	c.OK(boxes)
}

func econHPostApiAvatarV2GiftsConsume(c *Ctx) {
	body := econPayload(c)
	giftID := econAsInt(econField(body, "Id"), 0)
	authID, _, authOk := c.Auth()
	if authOk && giftID != 0 {
		var box Obj
		for _, record := range econRecords("econ_giftboxes") {
			if econAsInt(record["Id"], 0) != giftID {
				continue
			}
			if econAsInt(record["AccountId"], 0) != authID {
				c.Empty(403)
				return
			}
			box = record
			break
		}
		if box != nil {
			econDrop("econ_giftboxes", econAsInt(box["AccountId"], 0), econText(box["GiftId"]))
			if desc := econText(box["ConsumableItemDesc"]); desc != "" {
				econAnnounceConsumableRows(authID, desc, econAsInt(box["ConsumableMappingId"], 0), econAsInt(box["ConsumablePreExistingCount"], 0))
			}
		}
	}
	c.OK(Obj{"error": "", "success": true, "value": nil})
}

func econHGetApiAvatarV2ById(c *Ctx) {
	idParam := c.Param("id")
	if !econIsDigitString(idParam) {
		c.Empty(400)
		return
	}
	saved := econFind("econ_avatars", econAsInt(idParam))
	var value any
	if Truthy(saved) {
		value = saved
	} else {
		value = econDefaultAvatar()
	}
	c.OK(econShape("getApiAvatarV2ById", value))
}

func econIsDigitString(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Equipment and consumables
// ---------------------------------------------------------------------------

func econHGetApiEquipmentGetUnlocked(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	owned := []Obj{}
	for _, record := range econRecords("econ_equipment") {
		if econAsInt(record["AccountId"]) != accountID {
			continue
		}
		prefab := econText(econOrValue(record["PrefabName"], record["EquipmentPrefabName"]))
		guid := econText(econOrValue(record["ModificationGuid"], record["EquipmentModificationGuid"]))
		owned = append(owned, Obj{
			"ModificationGuid": guid,
			"PrefabName":       prefab,
			"FriendlyName":     econText(record["FriendlyName"]),
			"Tooltip":          econText(record["Tooltip"]),
			"Rarity":           econAsInt(record["Rarity"], 0),
			"PlatformMask":     econAsInt(record["PlatformMask"], -1),
			"Favorited":        Truthy(record["Favorited"]),
		})
	}
	sort.SliceStable(owned, func(i, j int) bool {
		return econText(owned[i]["ModificationGuid"]) < econText(owned[j]["ModificationGuid"])
	})
	c.OK(owned)
}

func econEquipmentUpdate(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body, err := c.JSONBody()
	entries, isList := econListOf(body)
	if err != nil || !isList {
		c.Empty(400)
		return
	}
	for _, entry := range entries {
		eo := AsObj(entry)
		if eo == nil {
			continue
		}
		guid, isStr := eo["ModificationGuid"].(string)
		if !isStr || guid == "" {
			continue
		}
		record := econFind("econ_equipment", accountID, guid)
		if Truthy(record) {
			favorited := false
			if b, isBool := eo["Favorited"].(bool); isBool && b {
				favorited = true
			}
			record["Favorited"] = favorited
			econSave("econ_equipment", accountID, guid, record)
		}
	}
	c.Empty(200)
}

func econHGetApiConsumablesAll(c *Ctx) {
	c.OK(econConsumableDefs())
}

func econHPostApiConsumablesQueryBulk(c *Ctx) {
	_ = econPayload(c)
	c.OK([]any{})
}

func econHGetApiConsumablesGetUnlocked(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	items := econUnlockedConsumables(accountID)
	if build, hasBuild := econAuthedBuild(c); hasBuild && build >= 20260323 {
		for _, raw := range items {
			if item := AsObj(raw); item != nil {
				item["IsRRO"] = econIsRROConsumable(econText(item["ConsumableItemDesc"]))
			}
		}
	}
	c.OK(items)
}

func econHPostApiConsumablesConsume(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	consumableID := econAsInt(econField(body, "Id"), 0)
	delta := econAsInt(econField(body, "DeltaCount", 1), 1)
	if consumableID != 0 && delta > 0 {
		if consumed, found := econConsumeConsumableRow(accountID, consumableID, delta); found {
			if econAsInt(consumed["Remaining"], 0) == 0 {
				econPushConsumableRemoved(accountID, consumed)
			}
		}
	}
	c.OK(Obj{"error": "", "success": true, "value": nil})
}

func econHPostApiConsumablesUpdateActive(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	_ = econPayload(c)
	c.Empty(200)
}

// ---------------------------------------------------------------------------
// Room consumables
// ---------------------------------------------------------------------------

func econConsumableListing(record Obj) Obj {
	return Obj{
		"RoomConsumableId":        econText(record["RoomConsumableId"]),
		"RoomId":                  econAsInt(record["RoomId"]),
		"Name":                    econText(record["Name"]),
		"Description":             econText(record["Description"]),
		"ImageName":               record["ImageName"],
		"Price":                   econAsInt(record["Price"]),
		"PurchaseCurrencyId":      record["PurchaseCurrencyId"],
		"ModifiedAt":              econText(record["ModifiedAt"]),
		"MaximumCountPerPurchase": econAsInt(record["MaximumCountPerPurchase"], 1),
	}
}

func econConsumableInventoryView(record Obj) Obj {
	listing := econFind("econ_room_consumables", record["RoomConsumableId"])
	flat := Obj{}
	if Truthy(listing) {
		flat = econConsumableListing(listing)
	}
	flat["ImageName"] = econText(listing["ImageName"])
	flat["IsGiftable"] = false
	flat["Visibility"] = 0
	return Obj{
		"RoomConsumableId": econText(record["RoomConsumableId"]),
		"AccountId":        econAsInt(record["AccountId"]),
		"Count":            econAsInt(record["Count"]),
		"ConcurrencyCode":  record["ConcurrencyCode"],
		"ModifiedAt":       econText(record["ModifiedAt"]),
		"Consumable":       flat,
	}
}

func econHGetRoomConsumablesByRoom(c *Ctx) {
	roomID := econAsInt(c.Param("roomId"))
	listings := []any{}
	for _, record := range econRecords("econ_room_consumables") {
		if econAsInt(record["RoomId"]) == roomID {
			listings = append(listings, econConsumableListing(record))
		}
	}
	c.OK(econShape("getApiRoomconsumablesV1RoomConsumableRoomByRoomId", listings))
}

func econHGetRoomConsumablesMe(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	roomID := econAsInt(c.Param("roomId"))
	held := []any{}
	for _, listing := range econRecords("econ_room_consumables") {
		if econAsInt(listing["RoomId"]) != roomID {
			continue
		}
		record := econFind("econ_room_consumable_holdings", accountID, listing["RoomConsumableId"])
		if Truthy(record) && econAsInt(record["Count"]) > 0 {
			held = append(held, econConsumableInventoryView(record))
		}
	}
	c.OK(econShape("getApiRoomconsumablesV1RoomConsumableRoomByRoomIdMe", held))
}

func econHGetRoomConsumableIsOwned(c *Ctx) {
	consumable := econFind("econ_room_consumables", c.Param("id"))
	if !Truthy(consumable) {
		c.OK(false)
		return
	}
	ownerID, _ := econRoomOwner(consumable["RoomId"])
	for _, holding := range econRecords("econ_room_consumable_holdings") {
		if econText(holding["RoomConsumableId"]) != econText(consumable["RoomConsumableId"]) {
			continue
		}
		if econAsInt(holding["AccountId"]) == ownerID {
			continue
		}
		if econAsInt(holding["Count"]) > 0 {
			c.OK(true)
			return
		}
	}
	c.OK(false)
}

func econHDeleteRoomConsumable(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	idParam := c.Param("id")
	existing := econFind("econ_room_consumables", idParam)
	if !Truthy(existing) {
		c.OK(Obj{"Status": 4, "Consumable": nil})
		return
	}
	roomID := existing["RoomId"]
	if econRoomOwnerRecord(roomID) == nil {
		c.OK(Obj{"Status": 36, "Consumable": nil})
		return
	}
	if !econCanManageRoom(roomID, accountID, claims) {
		c.OK(Obj{"Status": 7, "Consumable": nil})
		return
	}
	econDrop("econ_room_consumables", idParam)
	for _, holding := range econRecords("econ_room_consumable_holdings") {
		if econText(holding["RoomConsumableId"]) == idParam {
			econDrop("econ_room_consumable_holdings", holding["AccountId"], idParam)
		}
	}
	c.OK(Obj{"Status": 0, "Consumable": econConsumableListing(existing)})
}

func econHPostRoomConsumablesAwardBulk(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	var requests any
	if AsObj(body) != nil {
		requests = econField(body, "Requests")
	} else {
		requests = body
	}
	results := []any{}
	if requestsObj := AsObj(requests); requestsObj != nil {
		for consumableID, spec := range requestsObj {
			listing := econFind("econ_room_consumables", consumableID)
			specObj := AsObj(spec)
			if !Truthy(listing) || specObj == nil {
				results = append(results, Obj{
					"ConsumableId": consumableID,
					"Success":      false,
					"Error":        "Unknown consumable",
					"Response":     nil,
				})
				continue
			}
			quantity := econAsInt(econField(specObj, "Quantity", 1), 1)
			holding := econFind("econ_room_consumable_holdings", accountID, consumableID)
			if !Truthy(holding) {
				holding = Obj{
					"AccountId":        accountID,
					"RoomConsumableId": consumableID,
					"Count":            0,
					"ConcurrencyCode":  nil,
					"ModifiedAt":       econNow(),
				}
			}
			total := econAsInt(holding["Count"]) + quantity
			if total < 0 {
				total = 0
			}
			holding["Count"] = total
			holding["ModifiedAt"] = econNow()
			econSave("econ_room_consumable_holdings", accountID, consumableID, holding)
			results = append(results, Obj{
				"ConsumableId": consumableID,
				"Success":      true,
				"Error":        nil,
				"Response": Obj{
					"PlayerId":     accountID,
					"ConsumableId": consumableID,
					"Quantity":     total,
					"AwardedAt":    econNow(),
				},
			})
		}
	}
	c.OK(econShape("postApiRoomconsumablesV1RoomConsumableAwardBulk", results))
}

func econSanitize(s string) string {
	return ProfanitySanitize(s, "*", false)
}

// econSanitizeValue mirrors python sanitize(value) for string values,
// passing through falsy non-strings the way sanitize returns them as-is.
func econSanitizeValue(v any) any {
	if s, ok := v.(string); ok {
		if s == "" {
			return ""
		}
		return ProfanitySanitize(s, "*", false)
	}
	if v == nil {
		return nil
	}
	return ProfanitySanitize(AsStr(v), "*", false)
}

func econHPutRoomConsumable(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	bodyObj := AsObj(body)
	if bodyObj == nil {
		c.OK(econEnvelope("putApiRoomconsumablesV1RoomConsumable", nil, false, "Invalid body"))
		return
	}
	consumableID := econText(econField(bodyObj, "RoomConsumableId"))
	var existing Obj
	if consumableID != "" {
		existing = econFind("econ_room_consumables", consumableID)
	}
	var roomID int
	if Truthy(existing) {
		roomID = econAsInt(existing["RoomId"])
	} else {
		roomID = econAsInt(econField(bodyObj, "RoomId"))
	}
	if !Truthy(existing) {
		econClaimRoom(roomID, accountID)
	}
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	pacRaw := econField(bodyObj, "PriceAndCurrency")
	pac := AsObj(pacRaw)
	if !Truthy(pacRaw) {
		pac = Obj{}
	}
	price := econAsInt(econField(pac, "Price", econField(bodyObj, "Price")))
	currencyRaw := econField(pac, "CurrencyId", econField(bodyObj, "PurchaseCurrencyId"))
	var currencyID any
	if s := econText(currencyRaw); s != "" {
		currencyID = s
	}
	if price != 0 && currencyID == nil && !IsPlus(claims) {
		econRefused(c)
		return
	}
	var createdAt string
	lowerID := strings.ToLower(consumableID)
	if consumableID == "" || lowerID == "none" || lowerID == "null" || lowerID == "0" {
		consumableID = UUID4()
		createdAt = econNow()
	} else if Truthy(existing) {
		createdAt = econText(existing["ModifiedAt"])
	} else {
		createdAt = econNow()
	}
	record := Obj{
		"RoomConsumableId":        consumableID,
		"RoomId":                  roomID,
		"Name":                    econSanitize(econText(econField(bodyObj, "Name", "New listing"))),
		"Description":             econSanitize(econText(econField(bodyObj, "Description"))),
		"ImageName":               econField(bodyObj, "ImageName"),
		"Price":                   price,
		"PurchaseCurrencyId":      currencyID,
		"MaximumCountPerPurchase": econAsInt(econField(bodyObj, "MaximumCountPerPurchase", econField(pac, "MaximumCountPerPurchase")), 1),
		"CreatedAt":               createdAt,
		"ModifiedAt":              econNow(),
	}
	econSave("econ_room_consumables", consumableID, record)
	Notify("RoomConsumableSaved", []int{accountID}, record)
	c.OK(econEnvelope("putApiRoomconsumablesV1RoomConsumable", econConsumableListing(record), true, nil))
}

func econHPutRoomConsumableConsume(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	idParam := c.Param("id")
	holding := econFind("econ_room_consumable_holdings", accountID, idParam)
	if !Truthy(holding) || econAsInt(holding["Count"]) <= 0 {
		c.OK(econShape("putApiRoomconsumablesV1RoomConsumableByIdConsume", Obj{"Status": 1, "InventoryItem": nil}))
		return
	}
	count := econAsInt(holding["Count"]) - 1
	if count < 0 {
		count = 0
	}
	holding["Count"] = count
	holding["ConcurrencyCode"] = econField(body, "NewConcurrencyCode", holding["ConcurrencyCode"])
	holding["ModifiedAt"] = econNow()
	econSave("econ_room_consumable_holdings", accountID, idParam, holding)
	c.OK(econShape("putApiRoomconsumablesV1RoomConsumableByIdConsume", Obj{
		"Status":        0,
		"InventoryItem": econConsumableInventoryView(holding),
	}))
}

func econConsumablePurchaseRefusal(accountID int, currencyID any, code int) any {
	var balance int
	if Truthy(currencyID) {
		balance = econRoomBalance(accountID, econText(currencyID))
	} else {
		balance = econTokenBalance(accountID)
	}
	return econShape("putApiRoomconsumablesV1RoomconsumableByIdPurchaseByVia", Obj{
		"BalanceUpdateResult": code,
		"CurrencyBalanceResponse": Obj{
			"AccountId":  accountID,
			"CurrencyId": currencyID,
			"Balance":    balance,
			"ModifiedAt": econNow(),
		},
		"OperationResult": Obj{"Status": 1, "InventoryItem": nil},
	})
}

func econHPutRoomConsumablePurchase(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	idParam := c.Param("id")
	listing := econFind("econ_room_consumables", idParam)
	if !Truthy(listing) {
		c.OK(econConsumablePurchaseRefusal(accountID, nil, 4))
		return
	}
	quantity := econAsInt(econField(body, "Quantity", 1), 1)
	if quantity < 1 {
		quantity = 1
	}
	total := econAsInt(listing["Price"]) * quantity
	paidCurrency := listing["PurchaseCurrencyId"]
	var currencyID any
	var balanceValue any
	if Truthy(paidCurrency) {
		currencyStr := econText(paidCurrency)
		balance := econRoomBalance(accountID, currencyStr)
		if balance < total {
			c.OK(econConsumablePurchaseRefusal(accountID, currencyStr, 2))
			return
		}
		newBalance := econSetRoomBalance(accountID, currencyStr, balance-total)
		currencyID = currencyStr
		balanceValue = newBalance["Balance"]
	} else {
		balance := econTokenBalance(accountID)
		if balance < total {
			c.OK(econConsumablePurchaseRefusal(accountID, nil, 2))
			return
		}
		balanceValue = econSetTokenBalance(accountID, balance-total)
	}
	recipient := econAsInt(econField(body, "GiftRecipientAccountId"), accountID)
	if recipient == 0 {
		recipient = accountID
	}
	holding := econFind("econ_room_consumable_holdings", recipient, idParam)
	if !Truthy(holding) {
		holding = Obj{
			"AccountId":        recipient,
			"RoomConsumableId": idParam,
			"Count":            0,
			"ConcurrencyCode":  nil,
		}
	}
	holding["Count"] = econAsInt(holding["Count"]) + quantity
	holding["ModifiedAt"] = econNow()
	econSave("econ_room_consumable_holdings", recipient, idParam, holding)
	Notify("RoomConsumablePurchased", []int{recipient}, Obj{"RoomConsumableId": idParam, "Quantity": quantity})
	c.OK(econShape("putApiRoomconsumablesV1RoomconsumableByIdPurchaseByVia", Obj{
		"BalanceUpdateResult": 0,
		"CurrencyBalanceResponse": Obj{
			"AccountId":  accountID,
			"CurrencyId": currencyID,
			"Balance":    balanceValue,
			"ModifiedAt": econNow(),
		},
		"OperationResult": Obj{"Status": 0, "InventoryItem": econConsumableInventoryView(holding)},
	}))
}

// ---------------------------------------------------------------------------
// Room currencies
// ---------------------------------------------------------------------------

func econCurrencyView(record Obj) Obj {
	return Obj{
		"CurrencyId":   econText(record["CurrencyId"]),
		"RoomId":       econAsInt(record["RoomId"]),
		"Name":         econText(record["Name"]),
		"Description":  econText(record["Description"]),
		"CurrencyType": 300,
		"Limit":        econAsInt(record["Limit"]),
		"Shape":        econAsInt(record["Shape"]),
		"Color":        econAsInt(record["Color"]),
		"ImageName":    record["ImageName"],
		"CreatedAt":    econText(record["CreatedAt"]),
		"ModifiedAt":   econText(record["ModifiedAt"]),
	}
}

func econOfferView(record Obj) Obj {
	return Obj{
		"CurrencyPurchaseOfferId": econText(record["CurrencyPurchaseOfferId"]),
		"CurrencyId":              econText(record["CurrencyId"]),
		"Order":                   econAsInt(record["Order"]),
		"Name":                    econText(record["Name"]),
		"CurrencyAmount":          econAsInt(record["CurrencyAmount"]),
		"Price":                   econAsInt(record["Price"]),
		"ModifiedAt":              econText(record["ModifiedAt"]),
	}
}

func econHGetRoomCurrencies(c *Ctx) {
	roomID := econAsInt(c.Query("roomId"))
	views := []any{}
	for _, record := range econRecords("econ_room_currencies") {
		if econAsInt(record["RoomId"]) == roomID {
			views = append(views, econCurrencyView(record))
		}
	}
	c.OK(econShape("getApiRoomcurrenciesV1Currencies", views))
}

func econHPostCreateRoomCurrency(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	roomID := econAsInt(econField(body, "RoomId"))
	name := strings.TrimSpace(econSanitize(econText(econField(body, "Name"))))
	if roomID == 0 || name == "" {
		c.OK(econEnvelope("postApiRoomcurrenciesV1CreateCurrency", nil, false, "RoomId and Name are required"))
		return
	}
	econClaimRoom(roomID, accountID)
	if !econCanManageRoom(roomID, accountID, claims) {
		econRefused(c)
		return
	}
	timestamp := econNow()
	record := Obj{
		"CurrencyId":   UUID4(),
		"RoomId":       roomID,
		"Name":         name,
		"Description":  econSanitize(econText(econField(body, "Description"))),
		"CurrencyType": 300,
		"Limit":        econAsInt(econField(body, "Limit")),
		"Shape":        econAsInt(econField(body, "Shape")),
		"Color":        econAsInt(econField(body, "Color")),
		"ImageName":    nil,
		"CreatedAt":    timestamp,
		"ModifiedAt":   timestamp,
	}
	econSave("econ_room_currencies", record["CurrencyId"], record)
	Notify("RoomCurrencyCreated", []int{accountID}, record)
	c.OK(econEnvelope("postApiRoomcurrenciesV1CreateCurrency", econCurrencyView(record), true, nil))
}

func econHPostUpdateRoomCurrency(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	bodyObj := AsObj(body)
	currencyID := econText(econField(body, "CurrencyId"))
	record := econFind("econ_room_currencies", currencyID)
	if !Truthy(record) {
		c.OK(econEnvelope("postApiRoomcurrenciesV1UpdateCurrency", nil, false, "Unknown currency"))
		return
	}
	if !econCanManageRoom(record["RoomId"], accountID, claims) {
		econRefused(c)
		return
	}
	if bodyObj != nil {
		for _, key := range []string{"Name", "Description", "Limit", "Shape", "Color"} {
			if _, present := bodyObj[key]; present {
				value := econField(bodyObj, key)
				if key == "Name" || key == "Description" {
					record[key] = econSanitizeValue(value)
				} else {
					record[key] = econAsInt(value)
				}
			}
		}
		if _, present := bodyObj["ImageName"]; present {
			record["ImageName"] = econField(bodyObj, "ImageName")
		}
	}
	record["ModifiedAt"] = econNow()
	econSave("econ_room_currencies", currencyID, record)
	Notify("RoomCurrencyModified", []int{}, econCurrencyView(record))
	c.OK(econEnvelope("postApiRoomcurrenciesV1UpdateCurrency", econCurrencyView(record), true, nil))
}

func econHGetRoomCurrencyOffersBatch(c *Ctx) {
	ids := c.Query("ids")
	requested := []string{}
	for _, item := range econAsList(ids) {
		for _, part := range strings.Split(econText(item), ",") {
			if strings.TrimSpace(part) != "" {
				requested = append(requested, strings.TrimSpace(part))
			}
		}
	}
	offers := []any{}
	for _, currencyID := range requested {
		matching := []Obj{}
		for _, record := range econRecords("econ_room_currency_offers") {
			if econText(record["CurrencyId"]) == currencyID {
				matching = append(matching, record)
			}
		}
		sort.SliceStable(matching, func(i, j int) bool {
			return econAsInt(matching[i]["Order"]) < econAsInt(matching[j]["Order"])
		})
		for _, item := range matching {
			offers = append(offers, econOfferView(item))
		}
	}
	c.OK(econShape("getApiRoomcurrenciesV1GetPurchaseOffersBatch", offers))
}

func econHPostCreateRoomCurrencyOffer(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	currencyID := econText(econField(body, "CurrencyId"))
	currency := econFind("econ_room_currencies", currencyID)
	if !Truthy(currency) {
		c.OK(econEnvelope("postApiRoomcurrenciesV1CreatePurchaseOffer", nil, false, "Unknown currency"))
		return
	}
	if !econCanManageRoom(currency["RoomId"], accountID, claims) {
		econRefused(c)
		return
	}
	price := econAsInt(econField(body, "Price"))
	if price != 0 && !IsPlus(claims) {
		econRefused(c)
		return
	}
	record := Obj{
		"CurrencyPurchaseOfferId": UUID4(),
		"CurrencyId":              currencyID,
		"Order":                   econAsInt(econField(body, "Order")),
		"Name":                    econSanitize(econText(econField(body, "Name"))),
		"CurrencyAmount":          econAsInt(econField(body, "Amount", econField(body, "CurrencyAmount"))),
		"Price":                   price,
		"ModifiedAt":              econNow(),
	}
	econSave("econ_room_currency_offers", record["CurrencyPurchaseOfferId"], record)
	c.OK(econEnvelope("postApiRoomcurrenciesV1CreatePurchaseOffer", econOfferView(record), true, nil))
}

func econHPostDeleteRoomCurrencyOffer(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	offerID := econText(econField(body, "PurchaseOfferId"))
	offer := econFind("econ_room_currency_offers", offerID)
	if !Truthy(offer) {
		c.OK(econEnvelope("postApiRoomcurrenciesV1DeletePurchaseOffer", nil, false, "Unknown offer"))
		return
	}
	currency := econFind("econ_room_currencies", offer["CurrencyId"])
	var roomArg any
	if Truthy(currency) {
		roomArg = currency["RoomId"]
	}
	if !econCanManageRoom(roomArg, accountID, claims) {
		econRefused(c)
		return
	}
	econDrop("econ_room_currency_offers", offerID)
	c.OK(econEnvelope("postApiRoomcurrenciesV1DeletePurchaseOffer", econOfferView(offer), true, nil))
}

func econHPostAwardRoomCurrencyBulk(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	var entries []any
	if list, isList := econListOf(body); isList {
		entries = list
	} else {
		entries = econAsList(econField(body, "Requests"))
	}
	results := []any{}
	for _, entry := range entries {
		eo := AsObj(entry)
		if eo == nil {
			continue
		}
		currencyID := econText(econField(eo, "CurrencyId"))
		recID := econAsInt(econField(eo, "RecipientId", econField(eo, "AccountId")), accountID)
		currency := econFind("econ_room_currencies", currencyID)
		if !Truthy(currency) || !econCanManageRoom(currency["RoomId"], accountID, claims) {
			results = append(results, Obj{
				"AccountId":  recID,
				"CurrencyId": currencyID,
				"Success":    false,
				"Error":      "Unknown currency or no permission",
				"Response":   nil,
			})
			continue
		}
		amount := econAsInt(econField(eo, "Amount"))
		before := econRoomBalance(recID, currencyID)
		after := before + amount
		if after < 0 {
			after = 0
		}
		awarded := after - before
		record := econSetRoomBalance(recID, currencyID, after)
		results = append(results, Obj{
			"AccountId":  recID,
			"CurrencyId": currencyID,
			"Success":    true,
			"Error":      nil,
			"Response": Obj{
				"AccountId":     recID,
				"CurrencyId":    currencyID,
				"Balance":       after,
				"AmountAwarded": awarded,
				"AwardedAt":     record["ModifiedAt"],
			},
		})
	}
	c.OK(econShape("postApiRoomcurrenciesV1AwardCurrencyBulk", results))
}

func econHGetAllRoomCurrencyBalances(c *Ctx) {
	accountID, _, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	rawRoomID := strings.TrimSpace(c.Query("roomId"))
	if rawRoomID == "" || !econIsDigitString(rawRoomID) {
		c.Empty(400)
		return
	}
	roomID := econAsInt(rawRoomID)
	if roomID <= 0 {
		c.Empty(400)
		return
	}
	currencies := []Obj{}
	for _, record := range econRecords("econ_room_currencies") {
		if econAsInt(record["RoomId"]) == roomID {
			currencies = append(currencies, record)
		}
	}
	sort.SliceStable(currencies, func(i, j int) bool {
		ci, cj := econText(currencies[i]["CreatedAt"]), econText(currencies[j]["CreatedAt"])
		if ci != cj {
			return ci < cj
		}
		return econText(currencies[i]["CurrencyId"]) < econText(currencies[j]["CurrencyId"])
	})
	balances := []any{}
	modifiedAt := econNow()
	for _, currency := range currencies {
		currencyID := econText(currency["CurrencyId"])
		if currencyID == "" {
			continue
		}
		record := econFind("econ_room_balances", accountID, currencyID)
		if record == nil {
			continue
		}
		balances = append(balances, Obj{
			"AccountId":  accountID,
			"CurrencyId": currencyID,
			"Balance":    econAsInt(record["Balance"]),
			"ModifiedAt": modifiedAt,
		})
	}
	c.OK(econShape("getApiRoomcurrenciesV1GetAllBalances", balances))
}

func econHGetRoomCurrencyBalance(c *Ctx) {
	if _, _, ok := econRequiredAuth(c); !ok {
		c.Unauthorized()
		return
	}
	currencyID := c.Query("currencyId")
	rawAccount := c.Query("accountId")
	ltrimmed := strings.TrimLeft(rawAccount, "-")
	if currencyID == "" || !c.HasQuery("accountId") || !econIsDigitString(ltrimmed) {
		c.Empty(400)
		return
	}
	accountID := econAsInt(rawAccount)
	c.OK(econShape("getApiRoomcurrenciesV1GetBalance", Obj{
		"AccountId":  accountID,
		"CurrencyId": currencyID,
		"Balance":    econRoomBalance(accountID, currencyID),
		"ModifiedAt": econNow(),
	}))
}

func econHPostRoomCurrencyPurchase(c *Ctx) {
	accountID, claims, ok := econRequiredAuth(c)
	if !ok {
		c.Unauthorized()
		return
	}
	body := econPayload(c)
	offerID := econText(econField(body, "PurchaseOfferId"))
	offer := econFind("econ_room_currency_offers", offerID)
	if !Truthy(offer) {
		c.OK(econEnvelope("postApiRoomCurrenciesV2Purchase", nil, false, "Unknown offer"))
		return
	}
	requestedPrice := econAsInt(econField(body, "RequestedPrice"))
	requestedAmount := econAsInt(econField(body, "RequestedAmount"))
	price := econAsInt(offer["Price"])
	currency := econFind("econ_room_currencies", offer["CurrencyId"])
	privileged := Truthy(currency) && econCanManageRoom(currency["RoomId"], accountID, claims)
	if !privileged && (requestedPrice != price || requestedAmount != econAsInt(offer["CurrencyAmount"])) {
		c.OK(econEnvelope("postApiRoomCurrenciesV2Purchase", nil, false, "Price or amount changed"))
		return
	}
	if price != 0 && !privileged {
		balance := econTokenBalance(accountID)
		if balance < price {
			c.OK(econEnvelope("postApiRoomCurrenciesV2Purchase", nil, false, "Insufficient tokens"))
			return
		}
		econSetTokenBalance(accountID, balance-price)
	}
	before := econRoomBalance(accountID, econText(offer["CurrencyId"]))
	currencyBalance := econSetRoomBalance(accountID, econText(offer["CurrencyId"]), before+econAsInt(offer["CurrencyAmount"]))
	c.OK(econEnvelope("postApiRoomCurrenciesV2Purchase", Obj{
		"CurrencyBalanceResponse": currencyBalance,
		"TokenBalanceResponse": Obj{
			"Balance":      econTokenBalance(accountID),
			"CurrencyType": 2,
			"Platform":     -2,
		},
	}, true, nil))
}

// ---------------------------------------------------------------------------
// Room inventory helpers (consumed by chunk B routes)
// ---------------------------------------------------------------------------

func econRoomItemView(record Obj) Obj {
	return Obj{
		"OriginId":    econText(record["OriginId"]),
		"RoomId":      econAsInt(record["RoomId"]),
		"Name":        econText(record["Name"]),
		"Description": econText(record["Description"]),
		"ImageName":   record["ImageName"],
		"CreatedAt":   econText(record["CreatedAt"]),
		"ModifiedAt":  econText(record["ModifiedAt"]),
		"Properties":  record["Properties"],
		"TagIds":      econAsList(record["TagIds"]),
		"NewTags":     econAsList(record["NewTags"]),
		"IconShape":   econAsInt(record["IconShape"]),
		"IconColor":   econAsInt(record["IconColor"]),
	}
}

func econRoomItems(roomID any) []Obj {
	items := []Obj{}
	want := econAsInt(roomID)
	for _, record := range econRecords("econ_room_inventory_items") {
		if econAsInt(record["RoomId"]) == want {
			items = append(items, record)
		}
	}
	return items
}

func econRoomTags(roomID any) []Obj {
	tags := []Obj{}
	want := econAsInt(roomID)
	for _, record := range econRecords("econ_room_inventory_tags") {
		if econAsInt(record["RoomId"]) == want {
			tags = append(tags, record)
		}
	}
	return tags
}

func econApplyNewTags(roomID any, newTags any) ([]int, []Obj) {
	tagIDs := []int{}
	created := []Obj{}
	for _, entry := range econAsList(newTags) {
		eo := AsObj(entry)
		if eo == nil {
			continue
		}
		name := econText(econField(eo, "Name"))
		if name == "" {
			continue
		}
		var existing Obj
		for _, tag := range econRoomTags(roomID) {
			if econText(tag["Name"]) == name {
				existing = tag
				break
			}
		}
		if existing != nil {
			tagIDs = append(tagIDs, econAsInt(existing["TagId"]))
			created = append(created, Obj{
				"TagId":      econAsInt(existing["TagId"]),
				"Name":       name,
				"Properties": existing["Properties"],
			})
			continue
		}
		tagID := NextNumericID("econ_room_inventory_tags", 1)
		tag := Obj{
			"TagId":      tagID,
			"RoomId":     econAsInt(roomID),
			"Name":       name,
			"Properties": econField(eo, "Properties"),
		}
		econSave("econ_room_inventory_tags", roomID, tagID, tag)
		tagIDs = append(tagIDs, tagID)
		created = append(created, Obj{
			"TagId":      tagID,
			"Name":       name,
			"Properties": tag["Properties"],
		})
	}
	return tagIDs, created
}
