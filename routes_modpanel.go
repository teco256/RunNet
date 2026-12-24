package main

// Serves the moderation panel static files (static/modpanel/) under /mod.
// The panel itself is a static design/page bundle; authorization is
// enforced client-side via /modauth/me before rendering, and will be
// enforced per-endpoint on the moderation APIs it eventually calls.

import "strings"

func modpanelServe(c *Ctx, file string) {
	if file == "" {
		file = "index.html"
	}
	if strings.Contains(file, "..") || strings.Contains(file, "\\") || strings.HasPrefix(file, "/") {
		c.Empty(404)
		return
	}
	data, ok := ReadStatic("modpanel/" + file)
	if !ok {
		c.Empty(404)
		return
	}
	contentType := "application/octet-stream"
	switch {
	case strings.HasSuffix(file, ".html"):
		contentType = "text/html; charset=utf-8"
	case strings.HasSuffix(file, ".css"):
		contentType = "text/css; charset=utf-8"
	case strings.HasSuffix(file, ".js"):
		contentType = "text/javascript; charset=utf-8"
	case strings.HasSuffix(file, ".png"):
		contentType = "image/png"
	case strings.HasSuffix(file, ".svg"):
		contentType = "image/svg+xml"
	case strings.HasSuffix(file, ".ico"):
		contentType = "image/x-icon"
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(200, data, contentType)
}

func registerModpanel(r *Router) {
	r.Get("/", func(c *Ctx) {
		// The panel pages use relative asset URLs (site.css, mod.html):
		// served from bare /mod they would resolve against the server
		// root and 404 into the catch-all. Canonicalise to /mod/.
		if c.R.URL.Path == "/mod" {
			c.Redirect("/mod/", 301)
			return
		}
		modpanelServe(c, "index.html")
	})
	r.Get("/{file:path}", func(c *Ctx) { modpanelServe(c, c.Param("file")) })
}
