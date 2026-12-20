package main

func dcPostDataEvent(c *Ctx) {
	c.OK(Obj{})
}

func dcPostDataEvents(c *Ctx) {
	c.OK([]any{})
}

func dcGetSampling(c *Ctx) {
	c.OK([]any{})
}

func registerDatacollection(r *Router) {
	r.Post("/data/event", dcPostDataEvent)
	r.Post("/data/events", dcPostDataEvents)
	r.Get("/sampling", dcGetSampling)
}
