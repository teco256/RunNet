package main

// Port of routes/platformnotifications.py.

var pn_categories = []any{
	Obj{
		"CategoryId":  2,
		"Importance":  0,
		"Name":        "Friends",
		"Description": "Friend requests and friend activity",
		"IsMuteable":  true,
	},
}

func registerPlatformnotifications(r *Router) {
	r.Get("/accounts/{accountId}/receives/GameplayInvites", pn_getReceivesGameplayInvites)
	r.Get("/config/categories", pn_getConfigCategories)
	r.Get("/crm/me/config/v3", pn_getCrmMeConfigV3)
	r.Get("/preferences", pn_getPreferences)
	r.Put("/device", pn_putDevice)
	r.Delete("/device", pn_deleteDevice)
}

func pn_getReceivesGameplayInvites(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(true)
}

func pn_getConfigCategories(c *Ctx) {
	c.OK(Obj{"Results": pn_categories, "TotalResults": len(pn_categories)})
}

func pn_getCrmMeConfigV3(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(Obj{
		"Value": Obj{
			"UserConfig": Obj{
				"AssignedCrmType":                 0,
				"AssignedPushNotificationService": nil,
				"AllowPush":                       false,
			},
			"BrazeConfig": nil,
		},
		"Success":  true,
		"Error":    nil,
		"error_id": nil,
	})
}

func pn_getPreferences(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.OK(Obj{"MutedCategories": []any{}})
}

func pn_putDevice(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.Empty(200)
}

func pn_deleteDevice(c *Ctx) {
	if _, _, ok := c.Auth(); !ok {
		c.Unauthorized()
		return
	}
	c.Empty(200)
}
