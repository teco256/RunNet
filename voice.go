package main

// Voice server: two protocols share this one UDP port, discriminated by
// packet format (see handleTachyon):
//
//  1. Custom Hello/Voice protocol for our own clients (below): a small
//     UDP forwarder. The server never decodes audio; clients send Opus
//     frames tagged with a room string and the server stamps the sender
//     identity on and forwards them to the other peers in that room.
//  2. Stock-client Tachyon path: LiteNetLib handshake + Netcode approval
//     + Dissonance protocol (dissonance.go). Room grouping there comes
//     from the Dissonance room names clients claim in their own
//     ClientState/DeltaChannelState packets — the Tachyon/Netcode
//     handshake carries no instance identifier this server routes by
//     (in a real deployment each instance gets its own Tachyon server
//     process via matchmaking; here one process serves all instances
//     assigned to it, with broadcast fallback when rooms are unknown).
//
// Everything else (capture, encode, jitter buffer, playback, speaking
// detection) lives on the clients.
//
// Wire format (all integers little-endian). First byte is the packet type:
//
//	Hello    0x01  u16 tokenLen, token (login JWT), u16 roomLen, room
//	HelloAck 0x02  u32 sessionId, u64 playerId
//	Voice    0x03  u32 sessionId, u32 seq, opus bytes...
//	         forwarded as: u32 senderSessionId, u64 senderPlayerId, u32 seq, opus...
//	Leave    0x04  u32 sessionId
//	Ping     0x05  u32 sessionId
//	Pong     0x06  u32 sessionId, i64 serverUnixMilli
//	Error    0x7f  u16 msgLen, message (best effort, may be dropped)
//
// The token is the player's normal login JWT: DecodeJWT verifies the HS256
// signature and expiry, and the player id is taken from the authoritative
// `sub` claim, never from a client-claimed field. The room is a free-form
// string chosen by the client ("instance:<roomInstanceId>" for in-room
// voice, "chat:<chatThreadId>" for party calls); the server groups peers
// by exact string match.
//
// The same UDP port also answers the stock client's Tachyon handshake
// (LiteNetLib ConnectRequest -> ConnectAccept, plaintext mode trailer
// 0x11; see handleTachyon). Tachyon/Netcode/Dissonance auth is
// accept-anyone FOR NOW: no JWT or token is checked on the UDP path at
// any layer (login JWTs only gate the HTTP API and the custom protocol
// above), and accepting the handshake is what lets room load proceed.
// This is temporary until proper Tachyon authentication is figured out
// (the real encrypted path needs the server private key matching the
// public key hard-coded in the client, or a patched client); until
// then anyone who can reach the UDP port can join voice under any
// claimed identity. Packets are discriminated by the 0x11 trailer plus
// the LiteNetLib property byte and Syn magic (u32 == 13 at offset 1).
//
// Configuration comes from static/voice.json (see voice.example.json).
// Absent or enabled:false means no voice server; connection-info then
// hands out empty voiceConnectionInfo/voiceServerId as before.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	voicePktHello    = 0x01
	voicePktHelloAck = 0x02
	voicePktVoice    = 0x03
	voicePktLeave    = 0x04
	voicePktPing     = 0x05
	voicePktPong     = 0x06
	voicePktError    = 0x7f
)

type voiceConfig struct {
	Enabled            bool   `json:"enabled"`
	ListenHost         string `json:"listenHost"`
	UDPPort            int    `json:"udpPort"`
	PublicHost         string `json:"publicHost"`
	ServerName         string `json:"serverName"`
	Cluster            string `json:"cluster"`
	Version            string `json:"version"`
	IdleTimeoutSeconds int    `json:"idleTimeoutSeconds"`
	MaxPacketBytes     int    `json:"maxPacketBytes"`
	MaxPeersPerRoom    int    `json:"maxPeersPerRoom"`
	// LogPackets logs every received packet (type/length/first bytes).
	// For protocol debugging (e.g. capturing what a stock client's
	// Tachyon handshake sends us); leave off in production — packet
	// contents are logged in the clear.
	LogPackets bool `json:"logPackets"`
}

// loadVoiceConfig reads static/voice.json. present=false when the file is
// absent (voice disabled). A malformed file is an error so an operator
// typo is loud instead of silently disabling voice.
func loadVoiceConfig() (cfg voiceConfig, present bool, err error) {
	raw, ok := ReadStatic("voice.json")
	if !ok || len(raw) == 0 {
		return voiceConfig{}, false, nil
	}
	cfg, err = parseVoiceConfig(raw)
	if err != nil {
		return voiceConfig{}, true, err
	}
	return cfg, true, nil
}

func parseVoiceConfig(raw []byte) (voiceConfig, error) {
	var cfg voiceConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return voiceConfig{}, err
	}
	cfg.normalize()
	// The stock client's Tachyon connect splits voiceConnectionInfo on
	// ':' and IPAddress.Parse()s the host part — hostnames are rejected
	// before any packet is sent and room load fails with
	// FailedToConnectToVoice. publicHost must be an IP literal.
	if cfg.Enabled && cfg.PublicHost != "" && net.ParseIP(cfg.PublicHost) == nil {
		fmt.Printf("[voice] WARNING publicHost %q is not an IP literal; clients using IPAddress.Parse will reject it — use the server's IPv4 address\n", cfg.PublicHost)
	}
	return cfg, nil
}

func (c *voiceConfig) normalize() {
	if c.UDPPort == 0 {
		c.UDPPort = 5055
	}
	if c.ServerName == "" {
		c.ServerName = "runnet-voice-1"
	}
	if c.Cluster == "" {
		c.Cluster = "local"
	}
	if c.Version == "" {
		c.Version = "1"
	}
	if c.IdleTimeoutSeconds <= 0 {
		c.IdleTimeoutSeconds = 30
	}
	if c.MaxPacketBytes <= 0 {
		c.MaxPacketBytes = 4096
	}
	if c.MaxPeersPerRoom <= 0 {
		c.MaxPeersPerRoom = 32
	}
}

// voiceSrv is the running media server, nil when voice is not configured.
var voiceSrv *voiceServer

// voiceAdvertisedAddress returns the host:port and server id handed to
// clients in connection-info (voiceConnectionInfo / voiceServerId).
func voiceAdvertisedAddress() (address, serverID string) {
	if voiceSrv == nil {
		return "", ""
	}
	host := voiceSrv.cfg.PublicHost
	if host == "" {
		host = voiceSrv.cfg.ListenHost
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	port := voiceSrv.cfg.UDPPort
	if port == 0 && voiceSrv.addr != nil {
		port = voiceSrv.addr.Port
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), voiceSrv.cfg.ServerName
}

type voicePeer struct {
	sessionID uint32
	playerID  int64
	room      string
	addr      *net.UDPAddr
	lastSeen  time.Time
}

type voiceServer struct {
	cfg  voiceConfig
	conn *net.UDPConn
	addr *net.UDPAddr

	mu          sync.Mutex
	peers       map[string]*voicePeer            // addr.String() -> peer
	byRoom      map[string]map[uint32]*voicePeer // room -> sessionID -> peer
	nextSession uint32
	closeOnce   sync.Once

	// Tachyon (LiteNetLib) peers, keyed by addr.String(). Separate from
	// the forwarder peers above: a stock client uses Tachyon, our own
	// clients use the Hello/Voice protocol.
	tachyonMu      sync.Mutex
	tachyonPeers   map[string]*tachyonPeer
	nextTachyonID  int32
	tachyonTraffic int // packets seen after handshake (for logging/tests)

	// Dissonance-layer server state (see dissonance.go), guarded by tachyonMu.
	dissSessionID uint32
	dissNextID    uint16
}

type tachyonPeer struct {
	addr         *net.UDPAddr
	connectionID int64
	peerID       int32 // server-assigned, sent in ConnectAccept
	sessionByte  byte  // bits 5-6 session/generation byte; 0 for first connection
	lastSeen     time.Time

	// LiteNetLib reliable-channel state (channel 0).
	nextSeq          uint16
	nextFragID       uint16
	frags            map[uint16]*fragAssembly
	approved         bool
	approvedPackets  [][]byte // cached ConnectionApproved packets (verbatim resend)
	approvedReqIndex int      // client's ConnectionRequestMessage index (from its version list)
	msgVersions      []msgVersion

	// Dissonance-layer state (see dissonance.go), guarded by tachyonMu.
	dissID        uint16 // server-assigned Dissonance client id (0 = unassigned)
	dissName      string
	dissCodec     [9]byte
	dissHasCodec  bool
	dissRooms     map[string]bool
	dissAnnounced bool
}

func startVoiceServer(cfg voiceConfig) (*voiceServer, error) {
	// cfg is expected normalized already (loadVoiceConfig does that); a
	// UDPPort of 0 here means an ephemeral port (tests).
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(cfg.ListenHost, strconv.Itoa(cfg.UDPPort)))
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}
	s := &voiceServer{
		cfg:          cfg,
		conn:         conn,
		addr:         conn.LocalAddr().(*net.UDPAddr),
		peers:        map[string]*voicePeer{},
		byRoom:       map[string]map[uint32]*voicePeer{},
		tachyonPeers: map[string]*tachyonPeer{},
	}
	go s.serve()
	go s.sweepLoop()
	return s, nil
}

func (s *voiceServer) Close() {
	s.closeOnce.Do(func() { _ = s.conn.Close() })
}

func (s *voiceServer) serve() {
	buf := make([]byte, 65535)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return // conn closed
		}
		if n == 0 || n > s.cfg.MaxPacketBytes {
			if s.cfg.LogPackets && n > 0 {
				fmt.Printf("[voice] %s dropped oversized packet len=%d (max=%d) first=%x\n", s.cfg.ServerName, n, s.cfg.MaxPacketBytes, buf[:min(n, 16)])
			}
			continue
		}
		// Copy: the buffer is reused on the next read, and handlers may
		// forward from goroutines.
		packet := make([]byte, n)
		copy(packet, buf[:n])
		go s.handle(addr, packet)
	}
}

func (s *voiceServer) sweepLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		cutoff := time.Now().Add(-time.Duration(s.cfg.IdleTimeoutSeconds) * time.Second)
		s.mu.Lock()
		for key, peer := range s.peers {
			if peer.lastSeen.Before(cutoff) {
				s.removePeerLocked(key, peer)
				fmt.Printf("[voice] %s peer %d (player %d) timed out of room %q\n", s.cfg.ServerName, peer.sessionID, peer.playerID, peer.room)
			}
		}
		s.mu.Unlock()

		s.tachyonMu.Lock()
		var dissOuts []dissOutbound
		for key, peer := range s.tachyonPeers {
			if peer.lastSeen.Before(cutoff) {
				delete(s.tachyonPeers, key)
				dissOuts = append(dissOuts, s.dissPeerRemovedLocked(peer)...)
				fmt.Printf("[tachyon] %s peer %d (conn %d) timed out\n", s.cfg.ServerName, peer.peerID, peer.connectionID)
			}
		}
		s.tachyonMu.Unlock()
		s.writeOutbound(dissOuts)
	}
}

func (s *voiceServer) handle(addr *net.UDPAddr, packet []byte) {
	if s.handleTachyon(addr, packet) {
		return
	}
	if s.cfg.LogPackets {
		s.logPacket(addr, packet)
	}
	switch packet[0] {
	case voicePktHello:
		s.handleHello(addr, packet)
	case voicePktVoice:
		s.handleVoice(addr, packet)
	case voicePktLeave:
		s.handleLeave(addr, packet)
	case voicePktPing:
		s.handlePing(addr, packet)
	}
}

// logPacket prints a received packet for protocol debugging. Hello
// packets carry a JWT, so only their shape is logged, never the token.
func (s *voiceServer) logPacket(addr *net.UDPAddr, packet []byte) {
	if packet[0] == voicePktHello {
		if token, off, ok := readLenPrefixed(packet, 1); ok {
			room, _, _ := readLenPrefixed(packet, off)
			fmt.Printf("[voice] pkt from %s type=hello tokenLen=%d room=%q totalLen=%d\n", addr, len(token), room, len(packet))
			return
		}
	}
	n := len(packet)
	if n > 48 {
		n = 48
	}
	fmt.Printf("[voice] pkt from %s type=0x%02x len=%d first=%x\n", addr, packet[0], len(packet), packet[:n])
}

// readLenPrefixed reads a u16-length-prefixed string starting at off.
func readLenPrefixed(b []byte, off int) (string, int, bool) {
	if off+2 > len(b) {
		return "", 0, false
	}
	n := int(binary.LittleEndian.Uint16(b[off:]))
	off += 2
	if off+n > len(b) {
		return "", 0, false
	}
	return string(b[off : off+n]), off + n, true
}

// --- Tachyon/LiteNetLib handshake (stock client) ---
//
// LiteNetLib fork wire notes (from ISIL): header byte = property (bits 0-4)
// | session byte (bits 5-6) | fragmented (bit 7). Properties: 1 Channeled,
// 2 Ack, 3 Ping, 4 Pong, 5 ConnectRequest (Syn), 6 ConnectAccept (SynAck),
// 7 Disconnect. Plaintext packets end with a 0x11 trailer appended by the
// encryption provider when no key is set (encrypted mode appends nonce +
// 0x2A instead; we never set a key, and the RecRoomClientEncryptLayer
// above this transport is a separate concern handled at the Netcode
// layer). Syn layout: [hdr][magic u32=13][connectionId i64 ticks]
// [clientPeerId i32][addrLen u8][sockaddr][connectKey string]. SynAck:
// [hdr=6][connectionId i64 echo][session byte][0][serverPeerId i32] + 0x11.
// Auth is accept-anyone by design here (see file header).

const (
	tachyonPropChanneled      = 1
	tachyonPropAck            = 2
	tachyonPropPing           = 3
	tachyonPropPong           = 4
	tachyonPropConnectRequest = 5
	tachyonPropConnectAccept  = 6
	tachyonPropDisconnect     = 7
	tachyonPlaintextTrailer   = 0x11
	tachyonSynMagic           = 13
)

// handleTachyon consumes LiteNetLib packets. Returns false when the
// packet is not Tachyon (let the Hello/Voice protocol see it).
func (s *voiceServer) handleTachyon(addr *net.UDPAddr, packet []byte) bool {
	if len(packet) < 2 || packet[len(packet)-1] != tachyonPlaintextTrailer {
		if s.cfg.LogPackets && len(packet) >= 1 && packet[0]&0x1F == tachyonPropChanneled {
			fmt.Printf("[tachyon] %s channeled packet with bad trailer %02x len=%d first=%x\n", s.cfg.ServerName, packet[len(packet)-1], len(packet), packet[:min(len(packet), 24)])
		}
		return false
	}
	prop := packet[0] & 0x1F
	body := packet[:len(packet)-1]

	switch prop {
	case tachyonPropConnectRequest:
		if len(body) < 18 || binary.LittleEndian.Uint32(body[1:]) != tachyonSynMagic {
			return false
		}
		connectionID := int64(binary.LittleEndian.Uint64(body[5:]))
		s.tachyonSyn(addr, connectionID, packet[0]>>5&0x03)
		return true
	case tachyonPropPing:
		s.tachyonMu.Lock()
		peer := s.tachyonPeers[addr.String()]
		s.tachyonMu.Unlock()
		if peer == nil {
			return false
		}
		peer.lastSeen = time.Now()
		if len(body) >= 11 {
			pong := make([]byte, 12)
			pong[0] = tachyonPropPong | (packet[0] & 0x60)
			copy(pong[1:], body[1:3]) // echo ping sequence
			binary.LittleEndian.PutUint64(pong[3:], uint64(dotnetTicks(time.Now())))
			pong[11] = tachyonPlaintextTrailer
			_, _ = s.conn.WriteToUDP(pong, addr)
		}
		return true
	case tachyonPropDisconnect:
		s.tachyonMu.Lock()
		var dissOuts []dissOutbound
		if peer := s.tachyonPeers[addr.String()]; peer != nil {
			delete(s.tachyonPeers, addr.String())
			dissOuts = s.dissPeerRemovedLocked(peer)
			fmt.Printf("[tachyon] %s peer %d (conn %d) disconnected\n", s.cfg.ServerName, peer.peerID, peer.connectionID)
		}
		s.tachyonMu.Unlock()
		s.writeOutbound(dissOuts)
		return true
	case tachyonPropAck:
		s.tachyonMu.Lock()
		peer := s.tachyonPeers[addr.String()]
		if peer != nil {
			peer.lastSeen = time.Now()
			s.tachyonTraffic++
		}
		s.tachyonMu.Unlock()
		return peer != nil
	case tachyonPropChanneled:
		s.tachyonMu.Lock()
		peer := s.tachyonPeers[addr.String()]
		if peer != nil {
			peer.lastSeen = time.Now()
			s.tachyonTraffic++
		}
		s.tachyonMu.Unlock()
		if peer == nil {
			return false
		}
		if s.cfg.LogPackets {
			n := len(packet)
			if n > 64 {
				n = 64
			}
			fmt.Printf("[tachyon] pkt from %s prop=%d len=%d first=%x\n", addr, prop, len(packet), packet[:n])
		}
		s.tachyonChanneledData(peer, body)
		return true
	}
	return false
}

func (s *voiceServer) tachyonSyn(addr *net.UDPAddr, connectionID int64, sessionByte byte) {
	key := addr.String()
	s.tachyonMu.Lock()
	peer := s.tachyonPeers[key]
	isNew := peer == nil || peer.connectionID != connectionID
	if isNew {
		peer = &tachyonPeer{
			addr:         addr,
			connectionID: connectionID,
			peerID:       s.nextTachyonID,
			sessionByte:  sessionByte,
			frags:        map[uint16]*fragAssembly{},
		}
		s.nextTachyonID++
		s.tachyonPeers[key] = peer
	}
	peer.lastSeen = time.Now()
	ackPeerID := peer.peerID
	s.tachyonMu.Unlock()

	ack := make([]byte, 16)
	ack[0] = tachyonPropConnectAccept
	binary.LittleEndian.PutUint64(ack[1:], uint64(connectionID))
	ack[9] = sessionByte
	ack[10] = 0
	binary.LittleEndian.PutUint32(ack[11:], uint32(ackPeerID))
	ack[15] = tachyonPlaintextTrailer
	_, _ = s.conn.WriteToUDP(ack, addr)
	if isNew {
		fmt.Printf("[tachyon] %s peer %d connected from %s (conn %d)\n", s.cfg.ServerName, ackPeerID, addr, connectionID)
	}
}

// dotnetTicks converts t to .NET DateTime ticks (100ns since 0001-01-01).
func dotnetTicks(t time.Time) int64 {
	return t.UnixNano()/100 + 621355968000000000
}

func (s *voiceServer) handleHello(addr *net.UDPAddr, packet []byte) {
	token, off, ok := readLenPrefixed(packet, 1)
	if !ok {
		return
	}
	room, _, ok := readLenPrefixed(packet, off)
	if !ok || room == "" || len(room) > 128 {
		s.sendError(addr, "bad room")
		return
	}
	claims := DecodeJWT(token)
	if claims == nil {
		s.sendError(addr, "unauthorized")
		return
	}
	playerID := int64(AsInt(claims["sub"], 0))
	if playerID <= 0 {
		s.sendError(addr, "unauthorized")
		return
	}

	now := time.Now()
	s.mu.Lock()
	// A re-hello from the same address replaces the old session.
	if old, exists := s.peers[addr.String()]; exists {
		s.removePeerLocked(addr.String(), old)
	}
	roomPeers := s.byRoom[room]
	if len(roomPeers) >= s.cfg.MaxPeersPerRoom {
		s.mu.Unlock()
		s.sendError(addr, "room full")
		return
	}
	s.nextSession++
	if s.nextSession == 0 {
		s.nextSession++
	}
	peer := &voicePeer{
		sessionID: s.nextSession,
		playerID:  playerID,
		room:      room,
		addr:      addr,
		lastSeen:  now,
	}
	s.peers[addr.String()] = peer
	if roomPeers == nil {
		roomPeers = map[uint32]*voicePeer{}
		s.byRoom[room] = roomPeers
	}
	roomPeers[peer.sessionID] = peer
	s.mu.Unlock()

	ack := make([]byte, 13)
	ack[0] = voicePktHelloAck
	binary.LittleEndian.PutUint32(ack[1:], peer.sessionID)
	binary.LittleEndian.PutUint64(ack[5:], uint64(playerID))
	_, _ = s.conn.WriteToUDP(ack, addr)
	fmt.Printf("[voice] %s peer %d (player %d) joined room %q\n", s.cfg.ServerName, peer.sessionID, playerID, room)
}

func (s *voiceServer) handleVoice(addr *net.UDPAddr, packet []byte) {
	if len(packet) < 9 {
		return
	}
	sessionID := binary.LittleEndian.Uint32(packet[1:])
	seq := binary.LittleEndian.Uint32(packet[5:])
	payload := packet[9:]

	s.mu.Lock()
	peer := s.peers[addr.String()]
	if peer == nil || peer.sessionID != sessionID {
		s.mu.Unlock()
		return // unknown session: drop
	}
	peer.lastSeen = time.Now()
	targets := make([]*voicePeer, 0, len(s.byRoom[peer.room]))
	for _, other := range s.byRoom[peer.room] {
		if other.sessionID != sessionID {
			targets = append(targets, other)
		}
	}
	s.mu.Unlock()

	out := make([]byte, 0, 17+len(payload))
	var hdr [17]byte
	hdr[0] = voicePktVoice
	binary.LittleEndian.PutUint32(hdr[1:], peer.sessionID)
	binary.LittleEndian.PutUint64(hdr[5:], uint64(peer.playerID))
	binary.LittleEndian.PutUint32(hdr[13:], seq)
	out = append(out, hdr[:]...)
	out = append(out, payload...)
	for _, target := range targets {
		_, _ = s.conn.WriteToUDP(out, target.addr)
	}
}

func (s *voiceServer) handleLeave(addr *net.UDPAddr, packet []byte) {
	if len(packet) < 5 {
		return
	}
	sessionID := binary.LittleEndian.Uint32(packet[1:])
	s.mu.Lock()
	peer := s.peers[addr.String()]
	if peer != nil && peer.sessionID == sessionID {
		s.removePeerLocked(addr.String(), peer)
		fmt.Printf("[voice] %s peer %d (player %d) left room %q\n", s.cfg.ServerName, peer.sessionID, peer.playerID, peer.room)
	}
	s.mu.Unlock()
}

func (s *voiceServer) handlePing(addr *net.UDPAddr, packet []byte) {
	if len(packet) < 5 {
		return
	}
	sessionID := binary.LittleEndian.Uint32(packet[1:])
	s.mu.Lock()
	peer := s.peers[addr.String()]
	valid := peer != nil && peer.sessionID == sessionID
	if valid {
		peer.lastSeen = time.Now()
	}
	s.mu.Unlock()
	if !valid {
		return
	}
	pong := make([]byte, 13)
	pong[0] = voicePktPong
	binary.LittleEndian.PutUint32(pong[1:], sessionID)
	binary.LittleEndian.PutUint64(pong[5:], uint64(time.Now().UnixMilli()))
	_, _ = s.conn.WriteToUDP(pong, addr)
}

func (s *voiceServer) sendError(addr *net.UDPAddr, msg string) {
	out := make([]byte, 0, 3+len(msg))
	var hdr [3]byte
	hdr[0] = voicePktError
	binary.LittleEndian.PutUint16(hdr[1:], uint16(len(msg)))
	out = append(out, hdr[:]...)
	out = append(out, msg...)
	_, _ = s.conn.WriteToUDP(out, addr)
}

// removePeerLocked deletes a peer from both indexes. Caller holds s.mu.
func (s *voiceServer) removePeerLocked(key string, peer *voicePeer) {
	delete(s.peers, key)
	if roomPeers := s.byRoom[peer.room]; roomPeers != nil {
		delete(roomPeers, peer.sessionID)
		if len(roomPeers) == 0 {
			delete(s.byRoom, peer.room)
		}
	}
}

// voicePeerCount is a small introspection helper for logging/tests.
func (s *voiceServer) voicePeerCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.peers)
}
