package main

// Tachyon for the stock 2025 client (20250718.01) and, when voicekeys.json
// exists, the 2026 client (20260323.14). LiteNetLib 1.x transport
// (ProtocolId 13) with the plaintext 0x11 marker or the 2026 Rabbit-encrypted
// 0x2A marker, then the NGO approval, room gameplay relay and voice. Room
// scoping and id handling follow the MIT-licensed Tachyon server
// (Copyright (c) 2026 djdevin).

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"time"
)

// LiteNetLib 1.x packet properties (low 5 bits of byte 0).
const (
	tachyonPropUnreliable     = 0
	tachyonPropChanneled      = 1
	tachyonPropAck            = 2
	tachyonPropPing           = 3
	tachyonPropPong           = 4
	tachyonPropConnectRequest = 5
	tachyonPropConnectAccept  = 6
	tachyonPropDisconnect     = 7
	tachyonPropMtuCheck       = 9
	tachyonPropMtuOk          = 10
	tachyonPropMerged         = 12
	tachyonPropShutdownOk     = 13

	tachyonPlaintextTrailer = 0x11
	tachyonEncryptedTrailer = 0x2A
	tachyonSynMagic         = 13
)

const (
	lnlMaxSequence     = 32768
	lnlWindow          = 64
	lnlReliableOrdered = 2 // channel id = channel*4 + delivery method
	lnlFragmentData    = 1000
	lnlResendAfter     = 200 * time.Millisecond
	lnlMaxBacklog      = 70000
	lnlMaxFragments    = 65535
	lnlMaxAssemblies   = 8

	tachyonTickRate        = 30
	tachyonApproveDeadline = 10 * time.Second
	tachyonPacketsPerSec   = 500
	tachyonPacketBurst     = 5000
	tachyonMaxPeers        = 512
)

// relSeq is LiteNetLib's signed distance from b to a, modulo MaxSequence.
func relSeq(a, b uint16) int {
	return (int(a)-int(b)+lnlMaxSequence+lnlMaxSequence/2)%lnlMaxSequence - lnlMaxSequence/2
}

type lnlReceiver struct {
	next        uint16 // next in-order sequence
	windowStart uint16
	acked       [lnlWindow]bool
	held        map[uint16]lnlSegment
}

type lnlSegment struct {
	fragmented          bool
	fragID, part, total uint16
	data                []byte
}

type lnlPending struct {
	seq    uint16
	packet []byte
	sentAt time.Time
	acked  bool
}

type fragAssembly struct {
	total, got int
	parts      [][]byte
}

type tachyonPeer struct {
	addr        *net.UDPAddr
	connectTime int64
	peerID      int32
	connNum     byte
	connectedAt time.Time
	lastSeen    time.Time
	tokens      float64
	tokensAt    time.Time

	recv  map[byte]*lnlReceiver
	frags map[uint16]*fragAssembly

	nextSeq    uint16
	nextFragID uint16
	window     []*lnlPending // in flight, oldest first
	queue      [][]byte      // waiting for window space

	approved    bool
	account     string
	room        int
	msgVersions []msgVersion
	clientID    uint64

	// 2026 encrypted session (nil/zero for 2025 peers).
	v2026     bool
	key       []byte // transport key CKA XOR B; Rabbit uses the first 16 bytes
	encrypted bool   // set on the first encrypted inbound datagram

	// 2026 room gameplay and Dissonance state.
	gameJoined   bool
	pendingVoice []byte
	replay       *gameReplay

	dissID      uint16
	clientState []byte // last Dissonance ClientState, replayed to joiners
	voiceName   string // 2026 handshake identity
	voiceCodec  []byte
}

type tachyonState struct {
	peers      map[string]*tachyonPeer
	nextPeerID int32
	started    time.Time
	done       chan struct{}

	// lookupRoom maps an account to its live room instance (0 = none).
	lookupRoom   func(account string) int
	nextIsolated int // negative ids for clients with no room
	game         *rrRooms

	sessions    map[int]uint32    // room -> Dissonance session
	idByAccount map[string]uint16 // stable across reconnects
	idOwner     map[uint16]*tachyonPeer
	nextDissID  uint16
}

func newTachyonState() tachyonState {
	return tachyonState{
		peers:       map[string]*tachyonPeer{},
		started:     time.Now(),
		done:        make(chan struct{}),
		lookupRoom:  tachyonPresenceRoom,
		sessions:    map[int]uint32{},
		idByAccount: map[string]uint16{},
		idOwner:     map[uint16]*tachyonPeer{},
	}
}

// tachyonPresenceRoom reads the same presence record matchmaking writes.
func tachyonPresenceRoom(account string) int {
	id, err := strconv.Atoi(account)
	if err != nil || id <= 0 {
		return 0
	}
	record := matchPresence(id)
	if !matchLive(record) {
		return 0
	}
	return matchInt(record["RoomInstanceId"], 0)
}

// handleTachyon consumes LiteNetLib datagrams. It returns false when the
// packet is not Tachyon, so the Hello/Voice protocol can see it.
func (s *voiceServer) handleTachyon(addr *net.UDPAddr, packet []byte) bool {
	n := len(packet)
	if n < 2 {
		return false
	}
	marker := packet[n-1]
	if marker != tachyonPlaintextTrailer && marker != tachyonEncryptedTrailer {
		return false
	}

	s.tachyonMu.Lock()
	defer s.tachyonMu.Unlock()

	var body []byte
	if marker == tachyonEncryptedTrailer {
		if n <= 9 {
			return true
		}
		peer := s.tachyon.peers[addr.String()]
		if peer == nil || len(peer.key) < 16 {
			return true // encrypted datagram before the session key exists
		}
		data := append([]byte(nil), packet[:n-9]...)
		rabbitTransform(data, peer.key, packet[n-9:n-1])
		if data[0]&0x1F >= 18 {
			return true // wrong key or garbage
		}
		peer.encrypted = true
		body = data
	} else {
		body = packet[:n-1]
	}

	if body[0]&0x1F == tachyonPropConnectRequest {
		if len(body) < 18 || binary.LittleEndian.Uint32(body[1:]) != tachyonSynMagic {
			return false
		}
		s.tachyonConnect(addr, int64(binary.LittleEndian.Uint64(body[5:])), body[0]>>5&0x03)
		return true
	}
	peer := s.tachyon.peers[addr.String()]
	if peer == nil {
		return false
	}
	if s.cfg.LogPackets {
		fmt.Printf("[tachyon] pkt from %s len=%d first=%x\n", addr, len(packet), packet[:min(len(packet), 64)])
	}

	now := time.Now()
	peer.tokens = min(tachyonPacketBurst, peer.tokens+now.Sub(peer.tokensAt).Seconds()*tachyonPacketsPerSec)
	peer.tokensAt = now
	if peer.tokens < 1 {
		s.tachyonKick(peer, "flooding")
		return true
	}
	peer.tokens--
	peer.lastSeen = now
	s.tachyonPacket(peer, body, 0)
	return true
}

func (s *voiceServer) tachyonPacket(peer *tachyonPeer, body []byte, depth int) {
	if len(body) == 0 || s.tachyon.peers[peer.addr.String()] != peer {
		return
	}
	switch body[0] & 0x1F {
	case tachyonPropUnreliable:
		s.tachyonBatch(peer, body[1:], false)
	case tachyonPropChanneled:
		s.tachyonChanneled(peer, body)
	case tachyonPropAck:
		s.tachyonAck(peer, body)
	case tachyonPropPing:
		if len(body) >= 3 {
			pong := []byte{tachyonPropPong | peer.connNum<<5, body[1], body[2]}
			pong = binary.LittleEndian.AppendUint64(pong, uint64(dotnetTicks(time.Now())))
			s.tachyonWrite(peer, pong)
		}
	case tachyonPropMtuCheck:
		reply := append([]byte(nil), body...)
		reply[0] = tachyonPropMtuOk | peer.connNum<<5
		s.tachyonWrite(peer, reply)
	case tachyonPropMerged:
		if depth > 0 {
			return
		}
		for rest := body[1:]; len(rest) >= 2; {
			n := int(binary.LittleEndian.Uint16(rest))
			if n == 0 || n > len(rest)-2 {
				return
			}
			s.tachyonPacket(peer, rest[2:2+n], depth+1)
			rest = rest[2+n:]
		}
	case tachyonPropDisconnect:
		if len(body) >= 9 && int64(binary.LittleEndian.Uint64(body[1:])) == peer.connectTime {
			s.tachyonWrite(peer, []byte{tachyonPropShutdownOk | peer.connNum<<5})
			s.tachyonRemove(peer, "disconnected")
		}
	}
}

// tachyonWrite appends the plaintext 0x11 marker, or once an encrypted
// inbound datagram arrived, the 8-byte IV and 0x2A marker. It never modifies
// b's backing array.
func (s *voiceServer) tachyonWrite(peer *tachyonPeer, b []byte) {
	if peer.encrypted && len(peer.key) >= 16 {
		out := make([]byte, len(b)+9)
		copy(out, b)
		iv := out[len(b) : len(b)+8]
		_, _ = rand.Read(iv)
		rabbitTransform(out[:len(b)], peer.key, iv)
		out[len(b)+8] = tachyonEncryptedTrailer
		_, _ = s.conn.WriteToUDP(out, peer.addr)
		return
	}
	out := append(append(make([]byte, 0, len(b)+1), b...), tachyonPlaintextTrailer)
	_, _ = s.conn.WriteToUDP(out, peer.addr)
}

func (s *voiceServer) tachyonConnect(addr *net.UDPAddr, connectTime int64, connNum byte) {
	key := addr.String()
	peer := s.tachyon.peers[key]
	if peer != nil && connectTime < peer.connectTime {
		return // stale retransmit from a previous connection
	}
	if peer == nil || peer.connectTime != connectTime {
		if peer != nil {
			s.tachyonRemove(peer, "reconnected")
		} else if len(s.tachyon.peers) >= tachyonMaxPeers {
			return
		}
		now := time.Now()
		peer = &tachyonPeer{
			addr: addr, connectTime: connectTime, peerID: s.tachyon.nextPeerID, connNum: connNum,
			clientID:    uint64(s.tachyon.nextPeerID) + 1,
			connectedAt: now, lastSeen: now, tokens: tachyonPacketBurst, tokensAt: now,
			recv: map[byte]*lnlReceiver{}, frags: map[uint16]*fragAssembly{},
		}
		s.tachyon.nextPeerID++
		s.tachyon.peers[key] = peer
		fmt.Printf("[tachyon] peer %d connected from %s\n", peer.peerID, addr)
	}
	accept := []byte{tachyonPropConnectAccept}
	accept = binary.LittleEndian.AppendUint64(accept, uint64(connectTime))
	accept = append(accept, peer.connNum, 0)
	accept = binary.LittleEndian.AppendUint32(accept, uint32(peer.peerID))
	s.tachyonWrite(peer, accept)
}

// --- reliable receive ---

func (s *voiceServer) tachyonChanneled(peer *tachyonPeer, p []byte) {
	if len(p) < 4 {
		return
	}
	seq, channel := binary.LittleEndian.Uint16(p[1:]), p[3]
	if seq >= lnlMaxSequence {
		return
	}
	seg := lnlSegment{fragmented: p[0]&0x80 != 0}
	if seg.fragmented {
		if len(p) < 10 {
			return
		}
		seg.fragID = binary.LittleEndian.Uint16(p[4:])
		seg.part = binary.LittleEndian.Uint16(p[6:])
		seg.total = binary.LittleEndian.Uint16(p[8:])
		if seg.total == 0 || seg.total > lnlMaxFragments || seg.part >= seg.total {
			return
		}
		seg.data = append([]byte(nil), p[10:]...)
	} else {
		seg.data = append([]byte(nil), p[4:]...)
	}

	method := channel % 4
	if channel/4 != 0 {
		return // the client only uses channel 0
	}
	r := peer.recv[channel]
	if r == nil {
		r = &lnlReceiver{held: map[uint16]lnlSegment{}}
		peer.recv[channel] = r
	}
	if method == 1 || method == 3 { // sequenced: newest wins
		if relSeq(seq, r.next) >= 0 {
			r.next = (seq + 1) % lnlMaxSequence
			s.tachyonDeliver(peer, seg)
			if method == 3 {
				ack := []byte{tachyonPropAck | peer.connNum<<5, p[1], p[2], channel}
				s.tachyonWrite(peer, ack)
			}
		}
		return
	}

	rel := relSeq(seq, r.windowStart)
	if relSeq(seq, r.next) > lnlWindow || rel >= lnlWindow*2 {
		return
	}
	if rel >= 0 {
		if rel >= lnlWindow { // slide the ack window, forgetting old bits
			for n := rel - lnlWindow + 1; n > 0; n-- {
				r.acked[r.windowStart%lnlWindow] = false
				r.windowStart = (r.windowStart + 1) % lnlMaxSequence
			}
		}
		fresh := !r.acked[seq%lnlWindow]
		r.acked[seq%lnlWindow] = true
		if fresh {
			if method == 0 {
				s.tachyonDeliver(peer, seg)
				for r.acked[r.next%lnlWindow] && relSeq(r.next, seq) <= 0 {
					r.next = (r.next + 1) % lnlMaxSequence
				}
			} else if relSeq(seq, r.next) >= 0 {
				r.held[seq] = seg
			}
		}
	}
	s.tachyonSendAck(peer, channel, r) // duplicates are re-acked too

	for method == lnlReliableOrdered {
		next, ok := r.held[r.next]
		if !ok {
			break
		}
		delete(r.held, r.next)
		r.next = (r.next + 1) % lnlMaxSequence
		s.tachyonDeliver(peer, next)
	}
}

// tachyonSendAck writes LiteNetLib's fixed-size ack: the client ignores any
// other length.
func (s *voiceServer) tachyonSendAck(peer *tachyonPeer, channel byte, r *lnlReceiver) {
	ack := make([]byte, 4+(lnlWindow-1)/8+2)
	ack[0] = tachyonPropAck | peer.connNum<<5
	binary.LittleEndian.PutUint16(ack[1:], r.windowStart)
	ack[3] = channel
	for i, set := range r.acked {
		if set {
			ack[4+i/8] |= 1 << (i % 8)
		}
	}
	s.tachyonWrite(peer, ack)
}

func (s *voiceServer) tachyonDeliver(peer *tachyonPeer, seg lnlSegment) {
	if !seg.fragmented {
		s.tachyonBatch(peer, seg.data, true)
		return
	}
	a := peer.frags[seg.fragID]
	if a == nil {
		if len(peer.frags) >= lnlMaxAssemblies {
			return
		}
		a = &fragAssembly{total: int(seg.total), parts: make([][]byte, seg.total)}
		peer.frags[seg.fragID] = a
	}
	if a.total != int(seg.total) || a.parts[seg.part] != nil {
		return
	}
	a.parts[seg.part] = seg.data
	if a.got++; a.got < a.total {
		return
	}
	delete(peer.frags, seg.fragID)
	var data []byte
	for _, part := range a.parts {
		data = append(data, part...)
	}
	s.tachyonBatch(peer, data, true)
}

// --- reliable send ---

// tachyonSendReliable queues data on the ReliableOrdered channel.
func (s *voiceServer) tachyonSendReliable(peer *tachyonPeer, data []byte) {
	total := (len(data) + lnlFragmentData - 1) / lnlFragmentData
	var fragID uint16
	if total > 1 {
		fragID = peer.nextFragID
		peer.nextFragID++
	}
	for part := 0; part < total; part++ {
		chunk := data[part*lnlFragmentData : min((part+1)*lnlFragmentData, len(data))]
		// Bytes 1-2 (sequence) are filled when the packet enters the window.
		pkt := []byte{tachyonPropChanneled | peer.connNum<<5, 0, 0, lnlReliableOrdered}
		if total > 1 {
			pkt[0] |= 0x80
			pkt = binary.LittleEndian.AppendUint16(pkt, fragID)
			pkt = binary.LittleEndian.AppendUint16(pkt, uint16(part))
			pkt = binary.LittleEndian.AppendUint16(pkt, uint16(total))
		}
		peer.queue = append(peer.queue, append(pkt, chunk...))
	}
	s.tachyonPump(peer)
}

func (s *voiceServer) tachyonPump(peer *tachyonPeer) {
	for len(peer.queue) > 0 {
		if len(peer.window) > 0 && relSeq(peer.nextSeq, peer.window[0].seq) >= lnlWindow {
			return
		}
		pkt := peer.queue[0]
		peer.queue = peer.queue[1:]
		binary.LittleEndian.PutUint16(pkt[1:], peer.nextSeq)
		peer.window = append(peer.window, &lnlPending{seq: peer.nextSeq, packet: pkt, sentAt: time.Now()})
		peer.nextSeq = (peer.nextSeq + 1) % lnlMaxSequence
		s.tachyonWrite(peer, pkt)
	}
}

func (s *voiceServer) tachyonAck(peer *tachyonPeer, p []byte) {
	if len(p) != 4+(lnlWindow-1)/8+2 || p[3] != lnlReliableOrdered {
		return
	}
	start := binary.LittleEndian.Uint16(p[1:])
	for _, m := range peer.window {
		rel := relSeq(m.seq, start)
		if rel >= 0 && rel < lnlWindow && p[4+int(m.seq%lnlWindow)/8]&(1<<(m.seq%8)) != 0 {
			m.acked = true
		}
	}
	for len(peer.window) > 0 && peer.window[0].acked {
		peer.window = peer.window[1:]
	}
	s.tachyonPump(peer)
}

// --- NGO ---

// sendMessage sends one NGO message, numbered by the recipient's own table.
func (s *voiceServer) sendMessage(peer *tachyonPeer, hash uint32, payload []byte, reliable bool) {
	idx := versionIndexOf(peer.msgVersions, hash)
	if idx < 0 {
		return
	}
	batch := buildBatch([]mlapiMessage{{typeIdx: idx, payload: payload}})
	if reliable {
		s.tachyonSendReliable(peer, batch)
	} else if len(batch) <= lnlFragmentData {
		s.tachyonWrite(peer, append([]byte{tachyonPropUnreliable | peer.connNum<<5}, batch...))
	}
}

func (s *voiceServer) tachyonBatch(peer *tachyonPeer, data []byte, reliable bool) {
	messages, ok := parseBatch(data)
	if !ok {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] bad batch from peer %d len=%d\n", peer.peerID, len(data))
		}
		return
	}
	for _, m := range messages {
		if !peer.approved {
			s.tachyonApprove(peer, m.payload)
			continue
		}
		if m.typeIdx >= 0 && m.typeIdx < len(peer.msgVersions) && peer.msgVersions[m.typeIdx].hash == hashNamedMessage {
			if peer.v2026 {
				s.tachyonNamed2026(peer, m.payload, reliable)
			} else {
				s.dissReceive(peer, m.payload)
			}
		}
	}
}

func (s *voiceServer) tachyonTick() int32 {
	return int32(time.Since(s.tachyon.started) * tachyonTickRate / time.Second)
}

func (s *voiceServer) tachyonApprove(peer *tachyonPeer, payload []byte) {
	if peer.approved {
		return
	}
	versions, ok := parseConnectionRequest(payload)
	if !ok || versionIndexOf(versions, hashConnectionRequest) < 0 {
		return
	}
	approvedIdx := versionIndexOf(versions, hashConnectionApproved)
	if approvedIdx < 0 {
		return
	}
	var encryptedKey []byte
	if handshake := voice2026HandshakeJSON(payload); handshake != nil {
		if voiceKeys == nil {
			s.tachyonKick(peer, "2026 voice key missing")
			return
		}
		auth, err := decryptVoice2026(voiceKeys, string(handshake))
		if err != nil {
			if s.cfg.LogPackets {
				fmt.Printf("[tachyon] 2026 handshake not decryptable: %v\n", err)
			}
			s.tachyonKick(peer, "invalid 2026 handshake")
			return
		}
		claims := DecodeJWT(auth.token)
		if claims == nil || AsIntLoose(claims["sub"], 0) != atoiSafe(auth.account) {
			s.tachyonKick(peer, "invalid access token")
			return
		}
		peer.v2026 = true
		peer.key = append([]byte(nil), auth.key[:]...)
		peer.account = auth.account
		encryptedKey = auth.encryptedKey
	}
	if !peer.v2026 {
		peer.account = connectionAccountID(payload)
	}
	peer.clientID = uint64(peer.peerID) + 1
	peer.msgVersions = versions

	if peer.account != "" {
		// A newer connection for an account replaces the orphaned one.
		for _, old := range s.tachyon.peers {
			if old != peer && old.approved && old.account == peer.account {
				s.tachyonKick(old, "superseded")
			}
		}
		peer.room = s.tachyon.lookupRoom(peer.account)
	}
	if peer.room <= 0 {
		if peer.v2026 {
			// 2026 gameplay is room-scoped: a client with no instance cannot play.
			s.tachyonKick(peer, "no room")
			return
		}
		// fail safe: hears nobody, heard by nobody
		s.tachyon.nextIsolated--
		peer.room = s.tachyon.nextIsolated
	}

	header := payload[:versionHeaderLen(payload)]
	if peer.v2026 {
		s.tachyonSendReliable(peer, buildApprovedBatch2026(header, approvedIdx, peer.clientID, s.tachyonTick(), encryptedKey))
	} else {
		s.tachyonSendReliable(peer, buildApprovedBatch(header, approvedIdx, peer.clientID, s.tachyonTick()))
	}
	peer.approved = true
	fmt.Printf("[netcode] peer %d approved: account=%q room=%d\n", peer.peerID, peer.account, peer.room)
}

// --- lifecycle ---

func (s *voiceServer) tachyonRemove(peer *tachyonPeer, why string) {
	if s.tachyon.peers[peer.addr.String()] != peer {
		return
	}
	s.gameLeave(peer)
	delete(s.tachyon.peers, peer.addr.String())
	peer.key = nil
	s.dissRemove(peer)
	empty := true
	for _, p := range s.tachyon.peers {
		empty = empty && p.room != peer.room
	}
	if empty {
		delete(s.tachyon.sessions, peer.room)
	}
	fmt.Printf("[tachyon] peer %d (account %q) %s\n", peer.peerID, peer.account, why)
}

func (s *voiceServer) tachyonKick(peer *tachyonPeer, why string) {
	pkt := []byte{tachyonPropDisconnect | peer.connNum<<5}
	s.tachyonWrite(peer, binary.LittleEndian.AppendUint64(pkt, uint64(peer.connectTime)))
	s.tachyonRemove(peer, why)
}

// tachyonLoop retransmits, times out peers and sends TimeSync once a second.
func (s *voiceServer) tachyonLoop() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	idle := time.Duration(s.cfg.IdleTimeoutSeconds) * time.Second
	lastSync := time.Now()
	for {
		select {
		case <-s.tachyon.done:
			return
		case now := <-ticker.C:
			s.tachyonMu.Lock()
			sync := now.Sub(lastSync) >= time.Second
			if sync {
				lastSync = now
			}
			for _, peer := range s.tachyon.peers {
				switch {
				case now.Sub(peer.lastSeen) > idle:
					s.tachyonRemove(peer, "timed out")
					continue
				case !peer.approved && now.Sub(peer.connectedAt) > tachyonApproveDeadline:
					s.tachyonKick(peer, "never sent a ConnectionRequest")
					continue
				case len(peer.queue) > lnlMaxBacklog:
					s.tachyonKick(peer, "send backlog")
					continue
				}
				for _, m := range peer.window {
					if !m.acked && now.Sub(m.sentAt) >= lnlResendAfter {
						m.sentAt = now
						s.tachyonWrite(peer, m.packet)
					}
				}
				if sync && peer.approved {
					var w bitWriter
					w.writeInt32BP(s.tachyonTick())
					s.sendMessage(peer, hashTimeSync, w.buf, false)
				}
			}
			s.tachyonMu.Unlock()
		}
	}
}

// dotnetTicks converts t to .NET DateTime ticks (100ns since 0001-01-01).
func dotnetTicks(t time.Time) int64 {
	return t.UnixNano()/100 + 621355968000000000
}
