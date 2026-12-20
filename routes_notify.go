package main

// Mirrors routes/notify.py: SignalR notification hub mounted at /notify.
// The negotiate handshake and WebSocket hub follow RecFlare's apps/notify
// implementation exactly. Our router strips trailing slashes, so the python
// double registration of /hub/v1/ and /hub/v1 is one r.Get("/hub/v1", ...).

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

func registerNotify(r *Router) {
	r.Post("/hub/v1/negotiate", notifyPostNegotiate)
	r.Get("/hub/v1", notifyHub)
}

// notify_pythonInt mirrors python int(value) strictly: bool -> 1/0, float /
// float-shaped json.Number truncates toward zero, integer strings (trimmed,
// optional sign, digits) parse, everything else fails.
func notify_pythonInt(v any) (int, bool) {
	switch t := v.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return int(t), true
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
		if f, err := t.Float64(); err == nil {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return 0, false
			}
			return int(f), true
		}
		return 0, false
	case string:
		return parsePythonInt(t)
	default:
		return 0, false
	}
}

// notify_owner mirrors `_owner`: bearer header first, else access_token
// query; the id comes from the verified token's sub, parsed with int().
func notify_owner(c *Ctx) (int, bool) {
	token := ""
	auth := c.R.Header.Get("Authorization")
	scheme := auth
	value := ""
	if idx := strings.Index(auth, " "); idx >= 0 {
		scheme = auth[:idx]
		value = auth[idx+1:]
	}
	if Casefold(scheme) == "bearer" && strings.TrimSpace(value) != "" {
		token = strings.TrimSpace(value)
	}
	if token == "" {
		token = c.Query("access_token")
	}
	if token == "" {
		return 0, false
	}
	claims := DecodeJWT(token)
	if claims == nil {
		return 0, false
	}
	sub, ok := claims["sub"]
	if !ok {
		return 0, false
	}
	return notify_pythonInt(sub)
}

// notify_playerIDs mirrors `_player_ids`. The bool result is false when the
// argument was unreadable (python None) and must not replace subscriptions.
func notify_playerIDs(args []any) ([]int, bool) {
	if len(args) == 0 {
		return []int{}, true
	}
	first := args[0]
	var candidate any
	if obj, ok := first.(Obj); ok {
		// first.get("playerIds", first.get("PlayerIds")): key presence wins,
		// even when the value is None.
		if v, exists := obj["playerIds"]; exists {
			candidate = v
		} else if v, exists := obj["PlayerIds"]; exists {
			candidate = v
		} else {
			candidate = nil
		}
	} else if arr, ok := first.([]any); ok {
		candidate = arr
	} else {
		candidate = args
	}
	candArr, isArr := candidate.([]any)
	if !isArr {
		return nil, false
	}
	ids := make([]int, 0, len(candArr))
	for _, value := range candArr {
		if _, isBool := value.(bool); isBool {
			return nil, false
		}
		n, ok := notify_pythonInt(value)
		if !ok {
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

func notifyPostNegotiate(c *Ctx) {
	rawVersion := "0"
	if c.HasQuery("negotiateVersion") {
		rawVersion = c.Query("negotiateVersion")
	}
	version := 0
	if n, ok := parsePythonInt(rawVersion); ok {
		version = n
	}
	connectionID := UUID4()
	c.OK(Obj{
		"negotiateVersion":    version,
		"connectionId":        connectionID,
		"connectionToken":     connectionID,
		"availableTransports": []any{Obj{"transport": "WebSockets", "transferFormats": []any{"Text"}}},
	})
}

// notify_handshake mirrors `_handshake`. Returns true when the hub must stop
// (unsupported protocol was refused with close code 1002).
func notify_handshake(conn *HubConnection, record string) bool {
	var protocol any = "json"
	if v, err := DecodeJSONBytes([]byte(record)); err == nil {
		if obj, ok := v.(Obj); ok {
			if p, exists := obj["protocol"]; exists {
				protocol = p
			}
		}
	}
	if s, ok := protocol.(string); !ok || s != "json" {
		msg := Obj{"error": fmt.Sprintf("Unsupported protocol '%s'", PyStr(protocol))}
		_ = conn.WS.SendText(string(MarshalJSON(msg)) + SignalRRS)
		_ = conn.WS.SendCloseCode(1002)
		return true
	}
	conn.SetHandshakeDone()
	_ = conn.WS.SendText("{}" + SignalRRS)
	_ = conn.WS.SendText(SignalRInvocation("OnConnect", []any{}))
	FlushPending(conn)
	return false
}

// notify_sendCompletion preserves the invocationId JSON type: strings use
// the string-typed helper, anything else is marshalled raw.
func notify_sendCompletion(conn *HubConnection, invocationID any, result any) {
	var frame string
	if s, ok := invocationID.(string); ok {
		frame = SignalRCompletion(s, result)
	} else {
		frame = string(MarshalJSON(Obj{"type": 3, "invocationId": invocationID, "result": result})) + SignalRRS
	}
	_ = conn.WS.SendText(frame)
}

func notify_sendCompletionError(conn *HubConnection, invocationID any, errStr string) {
	var frame string
	if s, ok := invocationID.(string); ok {
		frame = SignalRCompletionError(s, errStr)
	} else {
		frame = string(MarshalJSON(Obj{"type": 3, "invocationId": invocationID, "error": errStr})) + SignalRRS
	}
	_ = conn.WS.SendText(frame)
}

// notify_invocation mirrors `_invocation`.
func notify_invocation(conn *HubConnection, message Obj) {
	targetRaw := message["target"]
	invocationID := message["invocationId"]
	argsRaw := message["arguments"]
	args, isArgs := argsRaw.([]any)
	if !isArgs {
		args = []any{}
	}
	target, _ := targetRaw.(string)

	if target == "SubscribeTo" || target == "UnsubscribeFrom" {
		var first any
		if len(args) > 0 {
			first = args[0]
		}
		var channels any
		if obj, ok := first.(Obj); ok {
			// first.get("Channels", first.get("channels"))
			if v, exists := obj["Channels"]; exists {
				channels = v
			} else if v, exists := obj["channels"]; exists {
				channels = v
			}
		}
		chanArr, isArr := channels.([]any)
		invalid := !isArr || len(chanArr) > 128
		if !invalid {
			for _, ch := range chanArr {
				s, ok := ch.(string)
				if !ok || s == "" || utf8.RuneCountInString(s) > 256 {
					invalid = true
					break
				}
			}
		}
		if invalid {
			if Truthy(invocationID) {
				notify_sendCompletionError(conn, invocationID, "Invalid channel subscriptions.")
			}
			return
		}
		current := map[string]bool{}
		for _, name := range conn.ChannelsSnapshot() {
			current[name] = true
		}
		for _, ch := range chanArr {
			s := ch.(string)
			if target == "SubscribeTo" {
				current[s] = true
			} else {
				delete(current, s)
			}
		}
		if len(current) > 128 {
			if Truthy(invocationID) {
				notify_sendCompletionError(conn, invocationID, "Too many channel subscriptions.")
			}
			return
		}
		names := make([]string, 0, len(current))
		for name := range current {
			names = append(names, name)
		}
		conn.ReplaceChannels(names)
		if Truthy(invocationID) {
			notify_sendCompletion(conn, invocationID, nil)
		}
		return
	}

	if target == "SubscribeToPlayers" {
		ids, ok := notify_playerIDs(args)
		if !ok {
			fmt.Printf("[notify] unreadable SubscribeToPlayers arguments: %s\n", PyStr(args))
		} else {
			conn.SetSubscriptions(ids)
			FlushPending(conn)
		}
		if Truthy(invocationID) {
			notify_sendCompletion(conn, invocationID, nil)
		}
		return
	}

	if target == "GetSubscriptions" {
		if Truthy(invocationID) {
			subs := conn.SubscriptionsSnapshot()
			sort.Ints(subs)
			result := make([]any, len(subs))
			for i, id := range subs {
				result[i] = id
			}
			notify_sendCompletion(conn, invocationID, result)
		}
		return
	}

	if Truthy(invocationID) {
		notify_sendCompletionError(conn, invocationID, fmt.Sprintf("Unknown method '%s'", PyStr(targetRaw)))
	}
}

// notify_typeIs mirrors python `message.get("type") == want` for JSON values
// (numbers compare numerically; True == 1 in python).
func notify_typeIs(v any, want int) bool {
	switch t := v.(type) {
	case bool:
		return t && want == 1
	case int:
		return t == want
	case int64:
		return int(t) == want
	case float64:
		return t == float64(want)
	case json.Number:
		f, err := t.Float64()
		return err == nil && f == float64(want)
	default:
		return false
	}
}

// notify_message mirrors `_message`. Returns true when the hub must stop
// (type 7 close, python's default close code 1000).
func notify_message(conn *HubConnection, message Obj) bool {
	kind := message["type"]
	if notify_typeIs(kind, 1) {
		notify_invocation(conn, message)
		return false
	}
	if notify_typeIs(kind, 6) {
		_ = conn.WS.SendText(string(MarshalJSON(Obj{"type": 6})) + SignalRRS)
		return false
	}
	if notify_typeIs(kind, 7) {
		_ = conn.WS.SendCloseCode(1000)
		return true
	}
	return false
}

func notifyHub(c *Ctx) {
	ownerID, okOwner := notify_owner(c)
	ws, err := UpgradeWS(c.W, c.R)
	if err != nil {
		return
	}
	if !okOwner {
		_ = ws.SendCloseCode(4401)
		_ = ws.Close()
		return
	}
	connectionID := c.Query("id")
	if connectionID == "" {
		connectionID = UUID4()
	}
	conn := NewHubConnection(connectionID, ownerID, ws)
	HubRegister(conn)
	defer func() {
		HubUnregister(connectionID)
		_ = ws.Close()
	}()
loop:
	for {
		_, payload, err := ws.ReadMessage()
		if err != nil {
			break
		}
		text := strings.ToValidUTF8(string(payload), "\uFFFD")
		for _, record := range strings.Split(text, SignalRRS) {
			if record == "" {
				continue
			}
			if !conn.handshakeDone() {
				if notify_handshake(conn, record) {
					break loop
				}
				continue
			}
			v, err := DecodeJSONBytes([]byte(record))
			if err != nil {
				continue
			}
			message, ok := v.(Obj)
			if !ok {
				continue
			}
			if notify_message(conn, message) {
				break loop
			}
		}
	}
}
