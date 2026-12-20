package main

func modGetVoiceConfig(c *Ctx) {
	c.OK(Obj{"AccountId": "", "ApiKey": ""})
}

func modGetRoomieEnabled(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(false)
}

func modPostRoomieConversation(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	conversation := c.FormValue("conversation")
	if conversation != "" && !ProfanityIsPure(conversation, true) {
		c.Empty(400)
		return
	}
	c.OK(Obj{})
}

func registerModeration(r *Router) {
	r.Get("/voice/config", modGetVoiceConfig)
	r.Get("/aimoderation/roomie/enabledForPlayer", modGetRoomieEnabled)
	r.Post("/aimoderation/roomie/conversation", modPostRoomieConversation)
}
