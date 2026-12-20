package main

var cardsChannels = map[string]bool{
	"None":                true,
	"Announcements":       true,
	"JustInTimeTutorials": true,
}

func cardsGetIamMeChannelsByChannel(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	if !cardsChannels[c.Param("channel")] {
		c.Empty(400)
		return
	}
	c.OK([]any{})
}

func registerCards(r *Router) {
	r.Get("/iam/me/channels/{channel}", cardsGetIamMeChannelsByChannel)
}
