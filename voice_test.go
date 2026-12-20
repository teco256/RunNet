package main

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestParseVoiceConfigDefaultsAndLogPackets(t *testing.T) {
	cfg, err := parseVoiceConfig([]byte(`{"enabled":true,"udpPort":5055,"publicHost":"203.0.113.7","logPackets":true}`))
	if err != nil {
		t.Fatalf("parseVoiceConfig: %v", err)
	}
	if !cfg.LogPackets {
		t.Fatal("logPackets not parsed")
	}
	if cfg.IdleTimeoutSeconds != 30 || cfg.MaxPacketBytes != 4096 || cfg.MaxPeersPerRoom != 32 {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if cfg.ServerName == "" || cfg.Cluster == "" || cfg.Version == "" {
		t.Fatalf("identity defaults not applied: %+v", cfg)
	}
	if _, err := parseVoiceConfig([]byte(`{not json`)); err == nil {
		t.Fatal("malformed config must error")
	}
}

func voiceTestToken(playerID int) string {
	return EncodeJWT(Obj{
		"sub": strconv.Itoa(playerID),
		"exp": time.Now().Unix() + 3600,
	})
}

func voiceDial(t *testing.T, addr *net.UDPAddr) *net.UDPConn {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func voiceHello(t *testing.T, conn *net.UDPConn, token, room string) (sessionID uint32, playerID uint64) {
	t.Helper()
	packet := []byte{voicePktHello}
	var lenBuf [2]byte
	binary.LittleEndian.PutUint16(lenBuf[:], uint16(len(token)))
	packet = append(packet, lenBuf[:]...)
	packet = append(packet, token...)
	binary.LittleEndian.PutUint16(lenBuf[:], uint16(len(room)))
	packet = append(packet, lenBuf[:]...)
	packet = append(packet, room...)

	if _, err := conn.Write(packet); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read hello-ack: %v", err)
	}
	if n < 13 || buf[0] != voicePktHelloAck {
		t.Fatalf("unexpected hello reply: %v", buf[:n])
	}
	return binary.LittleEndian.Uint32(buf[1:]), binary.LittleEndian.Uint64(buf[5:])
}

func voiceSend(t *testing.T, conn *net.UDPConn, sessionID, seq uint32, payload []byte) {
	t.Helper()
	packet := make([]byte, 9, 9+len(payload))
	packet[0] = voicePktVoice
	binary.LittleEndian.PutUint32(packet[1:], sessionID)
	binary.LittleEndian.PutUint32(packet[5:], seq)
	packet = append(packet, payload...)
	if _, err := conn.Write(packet); err != nil {
		t.Fatalf("write voice: %v", err)
	}
}

func voiceExpectNone(t *testing.T, conn *net.UDPConn, what string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err == nil {
		t.Fatalf("expected no packet (%s), got %d bytes: %v", what, n, buf[:n])
	}
}

func startVoiceTestServer(t *testing.T) *voiceServer {
	t.Helper()
	srv, err := startVoiceServer(voiceConfig{
		Enabled:            true,
		ListenHost:         "127.0.0.1",
		UDPPort:            0, // ephemeral
		ServerName:         "test-voice",
		IdleTimeoutSeconds: 30,
		MaxPacketBytes:     4096,
		MaxPeersPerRoom:    32,
	})
	if err != nil {
		t.Fatalf("startVoiceServer: %v", err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func TestVoiceForwardsBetweenRoomPeers(t *testing.T) {
	srv := startVoiceTestServer(t)
	addr := srv.addr

	alice := voiceDial(t, addr)
	bob := voiceDial(t, addr)

	sessA, playerA := voiceHello(t, alice, voiceTestToken(1001), "instance:42")
	if playerA != 1001 {
		t.Fatalf("alice player id = %d, want 1001", playerA)
	}
	sessB, _ := voiceHello(t, bob, voiceTestToken(1002), "instance:42")
	if sessA == sessB {
		t.Fatalf("sessions collided: %d", sessA)
	}
	if got := srv.voicePeerCount(); got != 2 {
		t.Fatalf("peer count = %d, want 2", got)
	}

	// Alice speaks; Bob receives stamped with her identity, Alice does not.
	voiceSend(t, alice, sessA, 7, []byte("opus-frame-bytes"))
	_ = bob.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := bob.Read(buf)
	if err != nil {
		t.Fatalf("bob read voice: %v", err)
	}
	if n < 17 || buf[0] != voicePktVoice {
		t.Fatalf("bob got malformed packet: %v", buf[:n])
	}
	if got := binary.LittleEndian.Uint32(buf[1:]); got != sessA {
		t.Fatalf("sender session = %d, want %d", got, sessA)
	}
	if got := binary.LittleEndian.Uint64(buf[5:]); got != 1001 {
		t.Fatalf("sender player = %d, want 1001", got)
	}
	if got := binary.LittleEndian.Uint32(buf[13:]); got != 7 {
		t.Fatalf("seq = %d, want 7", got)
	}
	if got := string(buf[17:n]); got != "opus-frame-bytes" {
		t.Fatalf("payload = %q", got)
	}
	voiceExpectNone(t, alice, "sender must not receive own voice")

	// Different room: Carol in instance:43 hears nothing from Alice.
	carol := voiceDial(t, addr)
	sessC, _ := voiceHello(t, carol, voiceTestToken(1003), "instance:43")
	_ = sessC
	voiceSend(t, alice, sessA, 8, []byte("more-opus"))
	voiceExpectNone(t, carol, "different room must not receive voice")
	// Bob (same room) does receive that second packet; drain it so the
	// pong read below isn't reading queued voice.
	_ = bob.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err = bob.Read(buf)
	if err != nil {
		t.Fatalf("bob read second voice: %v", err)
	}
	if n < 17 || string(buf[17:n]) != "more-opus" {
		t.Fatalf("bob second voice payload = %q", buf[17:n])
	}

	// Ping/pong keeps the session alive.
	ping := []byte{voicePktPing, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(ping[1:], sessB)
	if _, err := bob.Write(ping); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_ = bob.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err = bob.Read(buf)
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if n < 13 || buf[0] != voicePktPong || binary.LittleEndian.Uint32(buf[1:]) != sessB {
		t.Fatalf("bad pong: %v", buf[:n])
	}
}

func TestTachyonSynAck(t *testing.T) {
	srv := startVoiceTestServer(t)
	conn := voiceDial(t, srv.addr)

	// The exact Syn packet captured from the stock client (37 bytes):
	// property 5, magic 13, connectionId ticks, peerId 0, sockaddr
	// 127.0.0.1:5055, empty connect key, 0x11 trailer.
	syn, err := hexDecode("050d0000000ade21a75d5edf080000000010020013bf7f0000010000000000000000010011")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(syn); err != nil {
		t.Fatalf("write syn: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read synack: %v", err)
	}
	want, _ := hexDecode("060ade21a75d5edf0800000000000011")
	if string(buf[:n]) != string(want) {
		t.Fatalf("synack = %x, want %x", buf[:n], want)
	}

	// Retransmitted Syn gets the identical SynAck (same peer id).
	if _, err := conn.Write(syn); err != nil {
		t.Fatalf("write syn2: %v", err)
	}
	n, err = conn.Read(buf)
	if err != nil {
		t.Fatalf("read synack2: %v", err)
	}
	if string(buf[:n]) != string(want) {
		t.Fatalf("synack2 = %x, want %x", buf[:n], want)
	}

	// Ping -> Pong with echoed sequence number.
	ping := []byte{0x03, 0x34, 0x12, 1, 0, 0, 0, 0, 0, 0, 0, 0x11}
	if _, err := conn.Write(ping); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	n, err = conn.Read(buf)
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if n != 12 || buf[0]&0x1F != tachyonPropPong || buf[1] != 0x34 || buf[2] != 0x12 || buf[11] != 0x11 {
		t.Fatalf("bad pong: %x", buf[:n])
	}
}

func hexDecode(s string) ([]byte, error) { return hex.DecodeString(s) }

func TestVoiceRejectsBadTokenAndUnknownSession(t *testing.T) {
	srv := startVoiceTestServer(t)
	addr := srv.addr

	// Bad token: hello is rejected (error packet or silence, never a session).
	mallory := voiceDial(t, addr)
	packet := []byte{voicePktHello}
	var lenBuf [2]byte
	binary.LittleEndian.PutUint16(lenBuf[:], uint16(len("not-a-jwt")))
	packet = append(packet, lenBuf[:]...)
	packet = append(packet, "not-a-jwt"...)
	binary.LittleEndian.PutUint16(lenBuf[:], uint16(len("instance:42")))
	packet = append(packet, lenBuf[:]...)
	packet = append(packet, "instance:42"...)
	if _, err := mallory.Write(packet); err != nil {
		t.Fatalf("write bad hello: %v", err)
	}
	_ = mallory.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	badBuf := make([]byte, 4096)
	n, err := mallory.Read(badBuf)
	if err == nil && badBuf[0] == voicePktHelloAck {
		t.Fatalf("bad token got a session: %v", badBuf[:n])
	}
	if got := srv.voicePeerCount(); got != 0 {
		t.Fatalf("peer count after bad hello = %d, want 0", got)
	}

	// Voice from an address with no session (or wrong session id) is dropped.
	alice := voiceDial(t, addr)
	sessA, _ := voiceHello(t, alice, voiceTestToken(1001), "instance:42")
	bob := voiceDial(t, addr)
	sessB, _ := voiceHello(t, bob, voiceTestToken(1002), "instance:42")

	voiceSend(t, bob, sessA+999, 1, []byte("forged")) // wrong session for bob's addr
	voiceExpectNone(t, alice, "wrong-session voice must be dropped")

	// Correct session from Bob does go through.
	voiceSend(t, bob, sessB, 2, []byte("legit"))
	_ = alice.SetReadDeadline(time.Now().Add(2 * time.Second))
	rx := make([]byte, 4096)
	n, err = alice.Read(rx)
	if err != nil {
		t.Fatalf("alice read legit voice: %v", err)
	}
	if n < 17 || string(rx[17:n]) != "legit" {
		t.Fatalf("unexpected payload: %v", rx[:n])
	}
}
