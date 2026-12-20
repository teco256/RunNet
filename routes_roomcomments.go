package main

// Port of routes/roomcomments.py.

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"sort"
	"strconv"
	"strings"
)

const rc_category = "roomcomments"
const rc_maxMessageLength = 1000
const rc_defaultCount = 100
const rc_minCount = 1
const rc_maxCount = 500
const rc_defaultMinID = -1

var rc_commentKeys = []string{
	"CommentId",
	"RoomId",
	"SubRoomId",
	"AccountId",
	"CreatedAt",
	"Message",
	"Style",
	"Unread",
	"PositionX",
	"PositionY",
	"PositionZ",
}

func registerRoomcomments(r *Router) {
	r.Get("/", rc_getIndex)
	r.Get("/comments/get/{roomId}", rc_getCommentsGetByRoomID)
	r.Post("/comments/create/{roomId}", rc_postCommentsCreateByRoomID)
}

// rc_parseInt mirrors python int(str(value).strip()) with a failure flag.
func rc_parseInt(v any) (int, bool) {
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

// rc_parseFloat mirrors python float(str(value).strip()) with a default.
func rc_parseFloat(v any, def float64) float64 {
	switch t := v.(type) {
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return def
		}
		return f
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case uint64:
		return float64(t)
	case float64:
		return t
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return def
		}
		return f
	default:
		return def
	}
}

func rc_nowIso() string {
	return IsoNoMicro(NowUTC())
}

func rc_parseMultipartFields(body []byte, contentType string) (map[string][]string, bool) {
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

// rc_form mirrors python _form: form parsing when the content type contains
// "form", falling through to parse_qs on the raw body on failure / otherwise.
func rc_form(c *Ctx) map[string][]string {
	ct := c.R.Header.Get("Content-Type")
	ctLower := strings.ToLower(ct)
	if strings.Contains(ctLower, "form") {
		if strings.Contains(ctLower, "multipart/form-data") {
			if fields, ok := rc_parseMultipartFields(c.Body(), ct); ok {
				return fields
			}
		} else if strings.Contains(ctLower, "application/x-www-form-urlencoded") {
			return ParseQS(string(c.Body()))
		} else {
			// Starlette form() yields no fields for other "form" types.
			return map[string][]string{}
		}
	}
	return ParseQS(string(c.Body()))
}

func rc_one(fields map[string][]string, key string) string {
	values := fields[key]
	if len(values) > 0 {
		return values[0]
	}
	return ""
}

func rc_dto(record Obj) Obj {
	dto := Obj{}
	for _, key := range rc_commentKeys {
		dto[key] = record[key]
	}
	return dto
}

func rc_getIndex(c *Ctx) {
	c.OK(Obj{"service": "roomcomments", "status": "ok"})
}

func rc_getCommentsGetByRoomID(c *Ctx) {
	room, roomOK := rc_parseInt(c.Param("roomId"))
	count, countOK := rc_parseInt(c.Query("count"))
	if !countOK {
		count = rc_defaultCount
	}
	if count < rc_minCount {
		count = rc_minCount
	}
	if count > rc_maxCount {
		count = rc_maxCount
	}
	minID, minOK := rc_parseInt(c.Query("minId"))
	if !minOK {
		minID = rc_defaultMinID
	}

	var subRoom int
	var subRoomOK bool
	if c.HasQuery("subRoomId") {
		subRoom, subRoomOK = rc_parseInt(c.Query("subRoomId"))
	}

	comments := []Obj{}
	for _, record := range IterRecords(rc_category) {
		recRoom, recRoomOK := rc_parseInt(record["RoomId"])
		if !roomOK || !recRoomOK || recRoom != room {
			continue
		}
		commentID, cidOK := rc_parseInt(record["CommentId"])
		if !cidOK || commentID <= minID {
			continue
		}
		if subRoomOK {
			recSub, recSubOK := rc_parseInt(record["SubRoomId"])
			if !recSubOK || recSub != subRoom {
				continue
			}
		}
		comments = append(comments, rc_dto(record))
	}

	sort.Slice(comments, func(i, j int) bool {
		ai, _ := rc_parseInt(comments[i]["CommentId"])
		aj, _ := rc_parseInt(comments[j]["CommentId"])
		return ai > aj
	})
	if len(comments) > count {
		comments = comments[:count]
	}
	c.OK(comments)
}

func rc_postCommentsCreateByRoomID(c *Ctx) {
	accountID, _, ok := c.Auth()
	if !ok {
		c.Unauthorized()
		return
	}

	room, roomOK := rc_parseInt(c.Param("roomId"))
	if !roomOK || room <= 0 {
		c.Empty(400)
		return
	}

	fields := rc_form(c)
	message := rc_one(fields, "message")
	if strings.TrimSpace(message) == "" {
		c.Empty(400)
		return
	}
	subRoom, subOK := rc_parseInt(rc_one(fields, "subRoomId"))
	if !subOK {
		c.Empty(400)
		return
	}

	style, styleOK := rc_parseInt(rc_one(fields, "style"))
	if !styleOK {
		style = 0
	}
	if runes := []rune(message); len(runes) > rc_maxMessageLength {
		message = string(runes[:rc_maxMessageLength])
	}
	comment := Obj{
		"CommentId": NextNumericID1(rc_category),
		"RoomId":    room,
		"SubRoomId": subRoom,
		"AccountId": accountID,
		"CreatedAt": rc_nowIso(),
		"Message":   message,
		"Style":     style,
		"Unread":    true,
		"PositionX": rc_parseFloat(rc_one(fields, "positionX"), 0),
		"PositionY": rc_parseFloat(rc_one(fields, "positionY"), 0),
		"PositionZ": rc_parseFloat(rc_one(fields, "positionZ"), 0),
	}
	WriteRecord(rc_category, comment["CommentId"], comment)
	c.OK(comment)
}
