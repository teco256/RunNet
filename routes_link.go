package main

// Port of routes/link.py.

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"os"
	"strconv"
	"strings"
	"time"
)

const link_category = "link_links"
const link_codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
const link_codeLength = 6
const link_maxAttempts = 8
const link_maxValidHours = 87600

func registerLink(r *Router) {
	r.Post("/actionlink", link_postActionlink)
	r.Get("/actionlink/{code}", link_getActionlink)
	r.Post("/pageview/consume", link_postPageviewConsume)
}

func link_now() time.Time {
	return NowUTC()
}

func link_iso(moment time.Time) string {
	return IsoNoMicro(moment)
}

// link_parseInt mirrors python _int: int(str(value).strip()) or failure.
func link_parseInt(v any) (int, bool) {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return int(n), err == nil
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case json.Number:
		n, err := t.Int64()
		return int(n), err == nil
	default:
		return 0, false
	}
}

func link_parseMultipartFields(body []byte, contentType string) (map[string][]string, bool) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, false
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, false
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	fields := map[string][]string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, false
		}
		name := part.FormName()
		if name == "" {
			continue
		}
		fields[name] = append(fields[name], string(data))
	}
	return fields, true
}

func link_firstValues(fields map[string][]string) map[string]string {
	out := map[string]string{}
	for key, values := range fields {
		if len(values) > 0 {
			out[key] = values[0]
		}
	}
	return out
}

// link_fields mirrors python _fields: form parsing when the content type
// contains "form" ({} on failure), otherwise parse_qs on the raw body.
func link_fields(c *Ctx) map[string]string {
	ct := c.R.Header.Get("Content-Type")
	ctLower := strings.ToLower(ct)
	if strings.Contains(ctLower, "form") {
		if strings.Contains(ctLower, "multipart/form-data") {
			fields, ok := link_parseMultipartFields(c.Body(), ct)
			if !ok {
				return map[string]string{}
			}
			return link_firstValues(fields)
		} else if strings.Contains(ctLower, "application/x-www-form-urlencoded") {
			return link_firstValues(ParseQS(string(c.Body())))
		}
		// Starlette form() yields no fields for other "form" types.
		return map[string]string{}
	}
	return link_firstValues(ParseQS(string(c.Body())))
}

func link_randomCode() string {
	var sb strings.Builder
	for i := 0; i < link_codeLength; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(link_codeAlphabet))))
		if err != nil {
			panic(err)
		}
		sb.WriteByte(link_codeAlphabet[n.Int64()])
	}
	return sb.String()
}

func link_postActionlink(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Empty(401)
		return
	}

	fields := link_fields(c)
	codeType, codeTypeOK := link_parseInt(fields["codeType"])
	validHours, validHoursOK := link_parseInt(fields["validHours"])
	if !codeTypeOK {
		c.JSON(400, Obj{"error": "codeType is required"})
		return
	}
	if !validHoursOK || validHours <= 0 || validHours > link_maxValidHours {
		c.JSON(400, Obj{"error": "validHours must be a positive number of hours"})
		return
	}

	code := ""
	for i := 0; i < link_maxAttempts; i++ {
		candidate := link_randomCode()
		if ReadRecord(link_category, candidate) == nil {
			code = candidate
			break
		}
	}
	if code == "" {
		c.JSON(500, Obj{"error": "no free link code"})
		return
	}

	created := link_now()
	var extraDataID any
	if v, parseOK := link_parseInt(fields["extraDataId"]); parseOK {
		extraDataID = v
	}
	var data any
	if v, exists := fields["data"]; exists {
		data = v
	}
	WriteRecord(link_category, code, Obj{
		"Code":             code,
		"CreatorAccountId": accountID,
		"CodeType":         codeType,
		"ExtraDataId":      extraDataID,
		"Data":             data,
		"ValidHours":       validHours,
		"CreatedAt":        link_iso(created),
		"ExpiresAt":        link_iso(created.Add(time.Duration(validHours) * time.Hour)),
	})

	base, hasBase := os.LookupEnv("PUBLIC_SITE_URL")
	if !hasBase {
		base = "https://rec.run/recrun"
	}
	base = strings.TrimRight(base, "/")
	separator := "?"
	if strings.Contains(base, "?") {
		separator = "&"
	}
	c.OK(base + separator + "a=" + code)
}

func link_getActionlink(c *Ctx) {
	record := ReadRecord(link_category, strings.ToUpper(strings.TrimSpace(c.Param("code"))))
	if record == nil {
		c.Empty(404)
		return
	}
	expires, expiresOK := ParseISO(strings.ReplaceAll(PyStr(record["ExpiresAt"]), "Z", "+00:00"))
	if !expiresOK {
		expires = link_now()
	}
	creatorID, creatorOK := link_parseInt(record["CreatorAccountId"])
	if !creatorOK {
		creatorID = 0
	}
	c.OK(Obj{
		"CreatorPlayerId": creatorID,
		"Data":            record["Data"],
		"IsValid":         expires.After(link_now()),
	})
}

func link_postPageviewConsume(c *Ctx) {
	c.OK(Obj{})
}
