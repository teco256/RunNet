package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// Handler is a route handler receiving the request context.
type Handler func(*Ctx)

// Ctx carries the request/response plus path params and the raw body.
type Ctx struct {
	W      http.ResponseWriter
	R      *http.Request
	Params map[string]string
	body   []byte
	wrote  bool
}

func (c *Ctx) Param(name string) string { return c.Params[name] }

func (c *Ctx) ParamInt(name string) int {
	n, _ := strconv.Atoi(c.Params[name])
	return n
}

// Query returns the first value for name ("" when absent), mirroring
// FastAPI/Starlette query_params.get(name).
func (c *Ctx) Query(name string) string { return c.R.URL.Query().Get(name) }

func (c *Ctx) QueryAll(name string) []string { return c.R.URL.Query()[name] }

func (c *Ctx) HasQuery(name string) bool {
	_, ok := c.R.URL.Query()[name]
	return ok
}

// QueryInt parses a query value with python int() semantics, def on failure.
func (c *Ctx) QueryInt(name string, def int) int {
	v, ok := c.R.URL.Query()[name]
	if !ok || len(v) == 0 {
		return def
	}
	return AsInt(v[0], def)
}

func (c *Ctx) QueryFloat(name string, def float64) float64 {
	v, ok := c.R.URL.Query()[name]
	if !ok || len(v) == 0 {
		return def
	}
	return AsFloat(v[0], def)
}

// QueryBool parses "true"/"false"/"1"/"0" (FastAPI bool query parsing, approx).
func (c *Ctx) QueryBool(name string, def bool) bool {
	v, ok := c.R.URL.Query()[name]
	if !ok || len(v) == 0 {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v[0])) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off", "":
		return false
	}
	return def
}

func (c *Ctx) Body() []byte { return c.body }

// JSONBody decodes the request body (json.Number preserved).
func (c *Ctx) JSONBody() (any, error) {
	if len(c.body) == 0 {
		return nil, fmt.Errorf("empty body")
	}
	return DecodeJSONBytes(c.body)
}

// ObjBody returns the body as an Obj, empty Obj when not a JSON object.
// This mirrors handlers doing `(await request.json() or {})` guarded by try.
func (c *Ctx) ObjBody() Obj {
	v, err := c.JSONBody()
	if err != nil {
		// Form-encoded fallback (many handlers also accept form fields).
		if f := c.PostForm(); len(f) > 0 {
			o := Obj{}
			for k, vs := range f {
				if len(vs) == 1 {
					o[k] = vs[0]
				} else {
					arr := make([]any, len(vs))
					for i, x := range vs {
						arr[i] = x
					}
					o[k] = arr
				}
			}
			return o
		}
		return Obj{}
	}
	if o, ok := v.(Obj); ok {
		return o
	}
	return Obj{}
}

// ListBody returns the body as a list, nil when not a JSON array.
func (c *Ctx) ListBody() []any {
	v, err := c.JSONBody()
	if err != nil {
		return nil
	}
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

// FormBodyObj is ObjBody without the form fallback (strict JSON object or {}).
func (c *Ctx) FormBodyObj() Obj { return c.ObjBody() }

func (c *Ctx) PostForm() url.Values {
	r := c.R
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			return url.Values{}
		}
	} else {
		// Body bytes were already read; parse them as urlencoded if applicable.
		if strings.Contains(ct, "application/x-www-form-urlencoded") && len(c.body) > 0 {
			vals, err := url.ParseQuery(string(c.body))
			if err == nil {
				return vals
			}
			return url.Values{}
		}
		if err := r.ParseForm(); err != nil {
			return url.Values{}
		}
	}
	return r.PostForm
}

func (c *Ctx) FormValue(name string) string { return c.PostForm().Get(name) }

// RawQuery returns the raw query string (python's parse_qs(request.url.query)).
func (c *Ctx) RawQuery() string { return c.R.URL.RawQuery }

// ParseQueryAll mirrors urllib.parse.parse_qs on the raw query string:
// blank values kept only when python code passes keep_blank_values; here we
// keep blanks (parse_qs default drops blank values!). Use ParseQS above.
func ParseQS(raw string) map[string][]string {
	out := map[string][]string{}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return out
	}
	for k, v := range vals {
		out[k] = v
	}
	return out
}

// Upload is one multipart file part.
type Upload struct {
	Name        string // form field name
	Filename    string
	ContentType string
	Data        []byte
}

func (c *Ctx) uploads() []Upload {
	r := c.R
	ct := r.Header.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil || mt != "multipart/form-data" {
		return nil
	}
	if c.body == nil {
		return nil
	}
	boundary := params["boundary"]
	mr := multipart.NewReader(strings.NewReader(string(c.body)), boundary)
	var out []Upload
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		data, _ := io.ReadAll(p)
		out = append(out, Upload{Name: p.FormName(), Filename: p.FileName(), ContentType: p.Header.Get("Content-Type"), Data: data})
	}
	return out
}

// AllUploads returns every multipart part (files and plain fields with a
// filename may be empty for plain fields — python's UploadFile list only
// includes file parts; handlers usually filter filename).
func (c *Ctx) AllUploads() []Upload { return c.uploads() }

// FormFile returns the first uploaded file for a field name.
func (c *Ctx) FormFile(name string) (Upload, bool) {
	for _, u := range c.uploads() {
		if u.Name == name {
			return u, true
		}
	}
	return Upload{}, false
}

// ---------- responses ----------

func (c *Ctx) Header(k, v string) { c.W.Header().Set(k, v) }

func (c *Ctx) JSON(status int, v any) {
	if c.wrote {
		return
	}
	c.wrote = true
	var data []byte
	if v == nil {
		data = []byte("null")
	} else {
		switch t := v.(type) {
		case []byte:
			data = t
		case string:
			// python returning a str from a JSON endpoint serialises as JSON string.
			data, _ = json.Marshal(t)
		default:
			data = MarshalJSON(v)
		}
	}
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(status)
	_, _ = c.W.Write(data)
}

func (c *Ctx) OK(v any) { c.JSON(200, v) }

// Empty writes a bare status with no body (python Response(status_code=401) etc).
func (c *Ctx) Empty(status int) {
	if c.wrote {
		return
	}
	c.wrote = true
	c.W.WriteHeader(status)
}

func (c *Ctx) Text(status int, s string) {
	if c.wrote {
		return
	}
	c.wrote = true
	c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.W.WriteHeader(status)
	_, _ = io.WriteString(c.W, s)
}

func (c *Ctx) Data(status int, data []byte, contentType string) {
	if c.wrote {
		return
	}
	c.wrote = true
	if contentType != "" {
		c.W.Header().Set("Content-Type", contentType)
	}
	c.W.WriteHeader(status)
	_, _ = c.W.Write(data)
}

func (c *Ctx) Redirect(location string, status int) {
	if c.wrote {
		return
	}
	c.wrote = true
	if status == 0 {
		status = 307
	}
	c.W.Header().Set("Location", location)
	c.W.WriteHeader(status)
}

// Unauthorized mirrors auth_utils.unauthorized(): bare 401, empty body.
func (c *Ctx) Unauthorized() { c.Empty(401) }

// ValidationError emits a FastAPI-style 422 body for a missing/invalid field.
func (c *Ctx) ValidationError(loc []string, msg, typ, input string) {
	// FastAPI renders the input of a "missing" error as JSON null.
	var inputVal any = input
	if typ == "missing" {
		inputVal = nil
	}
	detail := []any{Obj{
		"type": typ, "loc": append([]any{}, locToAny(loc)...), "msg": msg, "input": inputVal,
	}}
	c.JSON(422, Obj{"detail": detail})
}

func locToAny(loc []string) []any {
	out := make([]any, len(loc))
	for i, s := range loc {
		out[i] = s
	}
	return out
}

func (c *Ctx) MissingQuery(name string) {
	c.ValidationError([]string{"query", name}, "Field required", "missing", "")
}

func (c *Ctx) Auth() (int, Obj, bool) { return Authenticate(c.R) }

// ---------- router ----------

type route struct {
	method   string
	pattern  string
	segments []string
	handler  Handler
}

type Router struct {
	routes []*route
	prefix string
	root   *Router
}

func NewRouter() *Router {
	r := &Router{}
	r.root = r
	return r
}

// Group returns a prefixed view sharing the same route table.
func (r *Router) Group(prefix string) *Router {
	return &Router{prefix: r.prefix + prefix, root: r.root}
}

func (r *Router) Handle(method, pattern string, h Handler) {
	full := normalizePattern(r.prefix + pattern)
	rt := &route{method: method, pattern: full, segments: splitPath(full), handler: h}
	r.root.routes = append(r.root.routes, rt)
}

func (r *Router) Get(pattern string, h Handler)    { r.Handle("GET", pattern, h) }
func (r *Router) Post(pattern string, h Handler)   { r.Handle("POST", pattern, h) }
func (r *Router) Put(pattern string, h Handler)    { r.Handle("PUT", pattern, h) }
func (r *Router) Delete(pattern string, h Handler) { r.Handle("DELETE", pattern, h) }
func (r *Router) Patch(pattern string, h Handler)  { r.Handle("PATCH", pattern, h) }
func (r *Router) Head(pattern string, h Handler)   { r.Handle("HEAD", pattern, h) }

func normalizePattern(p string) string {
	if p == "" {
		return "/"
	}
	if len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// match returns params if path matches this route's pattern (any method).
func (rt *route) match(pathSegs []string) (map[string]string, bool) {
	params := map[string]string{}
	segs := rt.segments
	for i, seg := range segs {
		isPath := strings.HasSuffix(seg, ":path}")
		if isPath {
			// name:path consumes the rest (possibly empty handled by caller)
			name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), ":path}")
			if i >= len(pathSegs) {
				// Allow empty rest only if pattern was exactly consumed:
				// Starlette {x:path} requires the slash segment present;
				// /cdn/room/{dataBlob:path} on /cdn/room -> no match.
				return nil, false
			}
			params[name] = strings.Join(pathSegs[i:], "/")
			return params, true
		}
		if i >= len(pathSegs) {
			return nil, false
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			inner := seg[1 : len(seg)-1]
			name := inner
			colon := strings.Index(inner, ":")
			if colon >= 0 {
				typ := inner[colon+1:]
				name = inner[:colon]
				if typ == "int" {
					if _, err := strconv.Atoi(pathSegs[i]); err != nil {
						return nil, false
					}
				}
			}
			if pathSegs[i] == "" {
				return nil, false
			}
			params[name] = pathSegs[i]
			continue
		}
		if seg != pathSegs[i] {
			return nil, false
		}
	}
	if len(pathSegs) != len(segs) {
		return nil, false
	}
	return params, true
}

type loggingResponseWriter struct {
	http.ResponseWriter
	status int
}

func (lrw *loggingResponseWriter) WriteHeader(code int) {
	lrw.status = code
	lrw.ResponseWriter.WriteHeader(code)
}

func (lrw *loggingResponseWriter) Write(b []byte) (int, error) {
	if lrw.status == 0 {
		lrw.status = 200
	}
	return lrw.ResponseWriter.Write(b)
}

// Hijack forwards websocket upgrades through the wrapper.
func (lrw *loggingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := lrw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijacking unsupported")
	}
	return hj.Hijack()
}

// accessLogWanted gates the [access] request log: everything when
// ACCESS_LOG=1, otherwise only the low-volume dorm/matchmake/CDN paths
// whose sequences matter when diagnosing load hangs.
func accessLogWanted(path string) bool {
	if os.Getenv("ACCESS_LOG") == "1" {
		return true
	}
	return strings.Contains(path, "/subrooms/") ||
		strings.Contains(path, "entities") ||
		strings.HasPrefix(path, "/match/matchmake") ||
		strings.HasPrefix(path, "/match/player/login") ||
		strings.HasPrefix(path, "/match/player/exclusivelogin") ||
		strings.HasPrefix(path, "/cdn/unityasset") ||
		strings.HasPrefix(path, "/cdn/room/")
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// CORS (mirrors CORSMiddleware allow_origins=["*"], credentials, all methods/headers)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Allow-Methods", "*")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	if req.Method == http.MethodOptions && req.Header.Get("Origin") != "" && req.Header.Get("Access-Control-Request-Method") != "" {
		if h := req.Header.Get("Access-Control-Request-Headers"); h != "" {
			w.Header().Set("Access-Control-Allow-Headers", h)
		}
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "OK")
		return
	}

	defer func() {
		if rec := recover(); rec != nil {
			body := "<unreadable>"
			if req.Body != nil {
				b, _ := io.ReadAll(req.Body)
				body = string(b)
			}
			fmt.Fprintf(os.Stderr, "[exception]\n  method: %s\n  path: %s\n  headers: %v\n  body: %s\n  traceback:\n%s\n", req.Method, req.URL.Path, req.Header, body, string(debug.Stack()))
			w2 := w
			w2.Header().Set("Content-Type", "application/json")
			w2.WriteHeader(500)
			_, _ = io.WriteString(w2, `{"error":"internal_server_error"}`)
		}
	}()

	// Raw path (decoded by net/http into URL.Path). Trailing-slash equivalence.
	path := req.URL.Path
	if path == "" {
		path = "/"
	}
	segs := []string{}
	if trimmed := strings.Trim(path, "/"); trimmed != "" {
		segs = strings.Split(trimmed, "/")
	}
	// URL-decode segments like Starlette (Path is already decoded; RawPath double-check)
	// Params containing %2F etc. are an edge case; net/http already decoded URL.Path.

	isWS := strings.EqualFold(req.Header.Get("Upgrade"), "websocket")

	var body []byte
	if !isWS && req.Body != nil && req.Method != http.MethodGet && req.Method != http.MethodHead {
		body, _ = io.ReadAll(req.Body)
	} else if !isWS && req.Body != nil {
		// GET with body: python handlers sometimes read it; read too (cheap).
		body, _ = io.ReadAll(req.Body)
	}

	lrw := &loggingResponseWriter{ResponseWriter: w, status: 200}
	logAccess := func() {
		if accessLogWanted(path) {
			uri := req.URL.RequestURI()
			if len(uri) > 200 {
				uri = uri[:200]
			}
			ua := req.Header.Get("User-Agent")
			if len(ua) > 60 {
				ua = ua[:60]
			}
			fmt.Fprintf(os.Stderr, "[access] %s %s -> %d ua=%q\n", req.Method, uri, lrw.status, ua)
		}
	}

	for _, rt := range r.routes {
		params, ok := rt.match(segs)
		if !ok {
			continue
		}
		if rt.method != req.Method {
			continue
		}
		ctx := &Ctx{W: lrw, R: req, Params: params, body: body}
		rt.handler(ctx)
		logAccess()
		return
	}

	// Catch-all (main.py): log and return {} 200 for every other method/path.
	fmt.Fprintf(os.Stderr, "[unimplemented]\n  method: %s\n  path: %s\n  headers: %v\n  body: %s\n", req.Method, req.URL.Path, req.Header, string(body))
	lrw.Header().Set("Content-Type", "application/json")
	lrw.WriteHeader(200)
	_, _ = io.WriteString(lrw, "{}")
	logAccess()
}
