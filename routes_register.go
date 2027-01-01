package main

// registerAll wires every router in the same order main.py mounts them.
// Each routes_*.go file provides one register* function.
func registerAll(r *Router) {
	registerAccounts(r.Group("/accounts"))
	registerAdmin(r.Group("/admin"))
	registerAI(r.Group("/ai"))
	registerAPI(r)               // root mount
	registerAPI(r.Group("/api")) // alias mount (main.py double-mount)
	registerAuth(r.Group("/auth"))
	registerCDN(r.Group("/cdn"))
	registerCDNRoot(r) // root alias (CDN service path "/"); keeps / for nameserver
	registerCards(r.Group("/cards"))
	registerChat(r.Group("/chat"))
	registerClubs(r.Group("/clubs"))
	registerCommerce(r.Group("/commerce"))
	registerDatacollection(r.Group("/datacollection"))
	registerDiscovery(r.Group("/discovery"))
	registerEcon(r.Group("/econ"))
	registerEcon2(r.Group("/econ"))
	registerLeaderboard(r.Group("/leaderboard"))
	registerImg(r.Group("/img"))
	registerImportRooms(r) // root mount
	registerLink(r.Group("/link"))
	registerLists(r.Group("/lists"))
	registerMatch(r.Group("/match"))
	registerModeration(r.Group("/moderation"))
	registerModauth(r.Group("/modauth"))
	registerModpanel(r.Group("/mod"))
	registerModapi(r.Group("/modapi"))
	registerNotify(r.Group("/notify"))
	registerPlayersettings(r.Group("/playersettings"))
	registerPlatformnotifications(r.Group("/platformnotifications"))
	registerRoomcomments(r.Group("/roomcomments"))
	registerRooms(r.Group("/rooms"))
	registerRooms2(r.Group("/rooms"))
	registerStorageRoutes(r.Group("/storage"))
	registerNameserver(r)
	registerServerstats(r)
}
