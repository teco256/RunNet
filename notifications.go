package main

// Mirrors notifications.py: in-process SignalR hub fan-out.
// Routers persist durable messages; when a player has a live hub socket the
// same frame is delivered over SignalR too.

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

const SignalRRS = "\u001e"

const MaxPendingPerPlayer = 500

// HubConnection is one accepted hub socket and the player it belongs to.
type HubConnection struct {
	ConnectionID  string
	PlayerID      int
	WS            *WSConn
	HandshakeDone bool
	channels      map[string]bool
	subscriptions map[int]bool
	mu            sync.Mutex
}

func NewHubConnection(id string, playerID int, ws *WSConn) *HubConnection {
	return &HubConnection{ConnectionID: id, PlayerID: playerID, WS: ws, channels: map[string]bool{}, subscriptions: map[int]bool{}}
}

func (c *HubConnection) Subscribe(playerID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subscriptions == nil {
		c.subscriptions = map[int]bool{}
	}
	c.subscriptions[playerID] = true
}

func (c *HubConnection) Unsubscribe(playerID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.subscriptions, playerID)
}

// SetSubscriptions replaces the player subscription set (python assignment).
func (c *HubConnection) SetSubscriptions(ids []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subscriptions = map[int]bool{}
	for _, id := range ids {
		c.subscriptions[id] = true
	}
}

func (c *HubConnection) RemoveChannel(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.channels, name)
}

// ReplaceChannels swaps the channel set atomically (python set assignment).
func (c *HubConnection) ReplaceChannels(names []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.channels = map[string]bool{}
	for _, n := range names {
		c.channels[n] = true
	}
}

func (c *HubConnection) AddChannel(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.channels == nil {
		c.channels = map[string]bool{}
	}
	c.channels[name] = true
}

func (c *HubConnection) HasChannel(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.channels[name]
}

// ChannelsSnapshot returns the channel names (sorted by caller if needed).
func (c *HubConnection) ChannelsSnapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.channels))
	for k := range c.channels {
		out = append(out, k)
	}
	return out
}

func (c *HubConnection) SubscriptionsSnapshot() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int, 0, len(c.subscriptions))
	for k := range c.subscriptions {
		out = append(out, k)
	}
	return out
}

func (c *HubConnection) receives(playerID int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.HandshakeDone {
		return false
	}
	return c.PlayerID == playerID || c.subscriptions[playerID]
}

var (
	hubMu          sync.Mutex
	hubConnections = map[string]*HubConnection{}
	hubPending     = map[int][]string{}
)

func HubRegister(c *HubConnection) {
	hubMu.Lock()
	defer hubMu.Unlock()
	hubConnections[c.ConnectionID] = c
}

func HubUnregister(id string) {
	hubMu.Lock()
	defer hubMu.Unlock()
	delete(hubConnections, id)
}

func HubConnections() []*HubConnection {
	hubMu.Lock()
	defer hubMu.Unlock()
	out := make([]*HubConnection, 0, len(hubConnections))
	for _, c := range hubConnections {
		out = append(out, c)
	}
	return out
}

// SignalRInvocation builds a JSON hub-protocol invocation frame.
func SignalRInvocation(target string, args []any) string {
	frame := Obj{"type": 1, "target": target, "arguments": args}
	return string(MarshalJSON(frame)) + SignalRRS
}

func SignalRCompletion(invocationID string, result any) string {
	frame := Obj{"type": 3, "invocationId": invocationID, "result": result}
	return string(MarshalJSON(frame)) + SignalRRS
}

func SignalRCompletionError(invocationID, errStr string) string {
	frame := Obj{"type": 3, "invocationId": invocationID, "error": errStr}
	return string(MarshalJSON(frame)) + SignalRRS
}

// NotificationFrame builds the Notification argument: a JSON string {Id, Msg}.
// Id is always a string.
func NotificationFrame(notificationID any, data Obj) string {
	msg := Obj{}
	for k, v := range data {
		if v != nil {
			msg[k] = v
		}
	}
	if msg == nil {
		msg = Obj{}
	}
	payload := string(MarshalJSON(Obj{"Id": AsStr(notificationID), "Msg": msg}))
	return SignalRInvocation("Notification", []any{payload})
}

func hubSend(c *HubConnection, frame string) bool {
	if c.WS == nil {
		return false
	}
	return c.WS.SendText(frame) == nil
}

// Deliver sends a frame to every live connection receiving this player's
// pushes. Offline players queue the newest MaxPendingPerPlayer frames.
func Deliver(playerID int, frame string, queue bool) int {
	targets := []*HubConnection{}
	hubMu.Lock()
	for _, c := range hubConnections {
		if c.WS != nil && c.receives(playerID) {
			targets = append(targets, c)
		}
	}
	hubMu.Unlock()
	delivered := 0
	for _, c := range targets {
		if hubSend(c, frame) {
			delivered++
		}
	}
	if delivered == 0 && queue {
		hubMu.Lock()
		pending := hubPending[playerID]
		pending = append(pending, frame)
		if len(pending) > MaxPendingPerPlayer {
			pending = pending[len(pending)-MaxPendingPerPlayer:]
		}
		hubPending[playerID] = pending
		hubMu.Unlock()
	}
	return delivered
}

// FlushPending replays frames queued while offline, in arrival order.
func FlushPending(c *HubConnection) {
	hubMu.Lock()
	pending := hubPending[c.PlayerID]
	delete(hubPending, c.PlayerID)
	hubMu.Unlock()
	for _, frame := range pending {
		if !hubSend(c, frame) {
			break
		}
	}
}

func (c *HubConnection) handshakeDone() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.HandshakeDone
}

func (c *HubConnection) SetHandshakeDone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.HandshakeDone = true
}

// Notify logs an intended push and delivers it to connected hub clients.
func Notify(kind string, recipients []int, payload Obj) {
	encoded := MarshalJSON(payload)
	parts := make([]string, len(recipients))
	for i, id := range recipients {
		parts[i] = fmt.Sprint(id)
	}
	fmt.Fprintf(os.Stdout, "[notification] %s -> [%s]: %s\n", kind, strings.Join(parts, ", "), string(encoded))
	frame := NotificationFrame(kind, payload)
	seen := map[int]bool{}
	for _, pid := range recipients {
		if seen[pid] {
			continue
		}
		seen[pid] = true
		go Deliver(pid, frame, true)
	}
}
