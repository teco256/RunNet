package main

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

const nsDefaultBaseURL = "http://localhost:8000"

var nsLoopbackHosts = map[string]bool{
	"localhost": true,
	"127.0.0.1": true,
	"::1":       true,
	"0.0.0.0":   true,
}

// Embedded defaults, used only when static/nameserver.json is missing/broken.
var nsFallbackServices = [][2]string{
	{"Accounts", "/accounts"},
	{"AI", "/ai"},
	{"API", "/api"},
	{"Auth", "/auth"},
	{"BugReporting", "/bugreporting"},
	{"Cards", "/cards"},
	{"CDN", "/cdn"},
	{"Chat", "/chat"},
	{"Clubs", "/clubs"},
	{"CMS", "/cms"},
	{"Commerce", "/commerce"},
	{"Data", "/data"},
	{"DataCollection", "/datacollection"},
	{"Discovery", "/discovery"},
	{"Econ", "/econ"},
	{"GameLogs", "/gamelogs"},
	{"Geo", "/geo"},
	{"Images", "/img"},
	{"Leaderboard", "/leaderboard"},
	{"Link", "/link"},
	{"Lists", "/lists"},
	{"Matchmaking", "/match"},
	{"Moderation", "/moderation"},
	{"Notifications", "/notify"},
	{"PlatformNotifications", "/platformnotifications"},
	{"PlayerSettings", "/playersettings"},
	{"RoomComments", "/roomcomments"},
	{"RoomieIntegrations", "/roomieintegrations"},
	{"Rooms", "/rooms"},
	{"Storage", "/storage"},
	{"Strings", "/strings"},
	{"StringsCDN", "/strings-cdn"},
	{"Studio", "/studio"},
	{"Thorn", "/thorn"},
	{"Videos", "/videos"},
	{"WWW", "/www"},
}

func nsDefaultConfig() Obj {
	services := Obj{}
	for _, pair := range nsFallbackServices {
		services[pair[0]] = pair[1]
	}
	return Obj{
		"baseUrl":   nsDefaultBaseURL,
		"services":  services,
		"overrides": Obj{},
	}
}

func nsLoadConfig() Obj {
	raw, ok := ReadStatic("nameserver.json")
	if ok && len(raw) > 0 && utf8.Valid(raw) {
		parsed, err := DecodeJSONBytes(raw)
		if err == nil {
			if obj, isObj := parsed.(Obj); isObj {
				if services, isServices := obj["services"].(Obj); isServices && len(services) > 0 {
					return obj
				}
			}
		}
	}
	return nsDefaultConfig()
}

// nsText mirrors python _text: stripped string, or "" for the None case.
func nsText(value any) string {
	if s, ok := value.(string); ok {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

func nsIndex(mapping any) map[string]string {
	result := map[string]string{}
	obj, ok := mapping.(Obj)
	if !ok {
		return result
	}
	for key, value := range obj {
		text := nsText(value)
		if text != "" {
			result[key] = text
			result[Casefold(key)] = text
		}
	}
	return result
}

func nsOverride(index map[string]string, label string) string {
	if v := index[label]; v != "" {
		return v
	}
	return index[Casefold(label)]
}

func nsBaseURL(config Obj) string {
	raw := nsText(config["baseUrl"])
	if raw == "" {
		raw = nsText(config["base_url"])
	}
	if raw == "" {
		raw = nsDefaultBaseURL
	}
	base := strings.TrimRight(raw, "/")
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	return base
}

func nsIsLoopbackURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	host := Casefold(strings.TrimSpace(u.Hostname()))
	return nsLoopbackHosts[host]
}

func nsRequestBaseURL(c *Ctx) string {
	forwardedHost := c.R.Header.Get("x-forwarded-host")
	host := ""
	if forwardedHost != "" {
		host = forwardedHost
	} else {
		host = c.R.Host
		if host == "" {
			host = c.R.Header.Get("host")
		}
	}
	if idx := strings.Index(host, ","); idx >= 0 {
		host = host[:idx]
	}
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, "/?#@ \t") {
		return ""
	}
	forwardedProto := c.R.Header.Get("x-forwarded-proto")
	scheme := ""
	if forwardedProto != "" {
		scheme = forwardedProto
	} else if c.R.URL != nil && c.R.URL.Scheme != "" {
		scheme = c.R.URL.Scheme
	} else if c.R.TLS != nil {
		scheme = "https"
	} else {
		scheme = "http"
	}
	if idx := strings.Index(scheme, ","); idx >= 0 {
		scheme = scheme[:idx]
	}
	scheme = strings.TrimSpace(scheme)
	if scheme != "http" && scheme != "https" {
		scheme = "https"
	}
	return strings.TrimRight(scheme+"://"+host, "/")
}

func nsJoin(base, value string) string {
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		return strings.TrimRight(value, "/")
	}
	if strings.HasPrefix(value, "//") {
		scheme := ""
		if u, err := url.Parse(base); err == nil {
			scheme = u.Scheme
		}
		return strings.TrimRight(scheme+":"+value, "/")
	}
	return strings.TrimRight(base+"/"+strings.TrimLeft(value, "/"), "/")
}

func nsBuildEndpoints(baseURL string) Obj {
	config := nsLoadConfig()
	base := baseURL
	if base == "" {
		base = nsBaseURL(config)
	}
	base = strings.TrimRight(base, "/")
	overrides := nsIndex(config["overrides"])

	endpoints := Obj{}
	services, _ := config["services"].(Obj)
	for label, entry := range services {
		if label == "" {
			continue
		}
		var path, serviceURL string
		switch e := entry.(type) {
		case string:
			path = e
		case Obj:
			path = nsText(e["path"])
			if path == "" {
				path = "/" + Casefold(label)
			}
			serviceURL = nsText(e["url"])
		default:
			continue
		}

		chosen := nsOverride(overrides, label)
		if chosen == "" {
			chosen = serviceURL
		}
		if chosen == "" {
			chosen = path
		}
		endpoints[label] = nsJoin(base, chosen)
	}
	return endpoints
}

func nsGetNameServer(c *Ctx) {
	configured := nsBaseURL(nsLoadConfig())
	if nsIsLoopbackURL(configured) {
		if public := nsRequestBaseURL(c); public != "" {
			c.OK(nsBuildEndpoints(public))
			return
		}
	}
	c.OK(nsBuildEndpoints(configured))
}

func registerNameserver(r *Router) {
	r.Get("/", nsGetNameServer)
}
