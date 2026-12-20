package main

// Dissonance (NFGO) server-role protocol subset, carried inside MLAPI
// NamedMessages on top of the Tachyon/Netcode layer:
//
//   MLAPI payload = [NamedMessageType u16 LE][Nfgo length i32 LE][packet]
//   Dissonance packet = [magic u16 BE 0x8BC7][type u8][fields...]
//
// Primitive encodings (PacketBuilder/PacketReader in DissonanceVoip,
// FPIFOKCNKJE/AJLLGKJMHIO ISIL): all integers big-endian; strings are
// [u16 BE byteCount+1][utf8 bytes] with NO terminator written (the +1 is
// a quirk of the original writer; the reader consumes len-1 bytes);
// segments are [u16 BE length][bytes]; CodecSettings is 9 bytes
// [u8 codec][u32 BE][i32 BE sampleRate].
//
// Packet types (FNCFGMCPJLN): 1 ClientState, 2 VoiceData, 3 TextData,
// 4 HandshakeRequest, 5 HandshakeResponse, 6 ErrorWrongSession,
// 7 ServerRelayReliable, 8 ServerRelayUnreliable, 9 DeltaChannelState,
// 10 RemoveClient, 11 HandshakeP2P.
//
// Client->server flows handled here: HandshakeRequest (assign client
// id, reply HandshakeResponse + full ClientState), ClientState (store
// name/codec/rooms, broadcast state), DeltaChannelState (room
// membership, relay), VoiceData (rewrap as ServerRelayUnreliable with
// server-assigned sender identity), TextData (relay to recipient).
// Anything unparsed falls back to the existing blind relay (with the
// NamedMessage hash rewritten 1=DissonanceToServer -> 2=
// DissonanceToClient, which the blind relay previously forgot).
//
// Room grouping note: the room names used for relay decisions are the
// plaintext names clients claim in their ClientState/DeltaChannelState
// packets. No instance identifier is taken from the Tachyon/Netcode
// handshake (which carries none that this server routes by), and this
// single process serves every instance assigned to it — unlike a real
// deployment, where matchmaking assigns a dedicated Tachyon server
// process per room instance. Peers with no known rooms fall back to
// broadcast-to-all-approved-peers (see dissSharesRoomLocked).

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
)

// NamedMessageType values (Unity.Netcode.NamedMessageType).
const (
	namedDissonanceToServer = 1
	namedDissonanceToClient = 2
)

var hashNamedMessage = xxHash32([]byte("Unity.Netcode.NamedMessage"), 0)

// Dissonance packet types (FNCFGMCPJLN).
const (
	dissClientState         = 1
	dissVoiceData           = 2
	dissTextData            = 3
	dissHandshakeRequest    = 4
	dissHandshakeResponse   = 5
	dissErrorWrongSession   = 6
	dissServerRelayReliable = 7
	dissServerRelayUnrel    = 8
	dissDeltaChannelState   = 9
	dissRemoveClient        = 10
	dissHandshakeP2P        = 11

	dissMagic = 0x8BC7
)

func newDissSessionID() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0x1badb002
	}
	id := binary.LittleEndian.Uint32(b[:])
	if id == 0 {
		id = 1
	}
	return id
}

// --- Dissonance packet reader (big-endian primitives) ---

type dissReader struct {
	buf []byte
	pos int
	ok  bool
}

func newDissReader(buf []byte) *dissReader { return &dissReader{buf: buf, ok: true} }

func (r *dissReader) u8() byte {
	if !r.ok || r.pos >= len(r.buf) {
		r.ok = false
		return 0
	}
	v := r.buf[r.pos]
	r.pos++
	return v
}

func (r *dissReader) u16() uint16 {
	if !r.ok || r.pos+2 > len(r.buf) {
		r.ok = false
		return 0
	}
	v := binary.BigEndian.Uint16(r.buf[r.pos:])
	r.pos += 2
	return v
}

func (r *dissReader) u32() uint32 {
	if !r.ok || r.pos+4 > len(r.buf) {
		r.ok = false
		return 0
	}
	v := binary.BigEndian.Uint32(r.buf[r.pos:])
	r.pos += 4
	return v
}

func (r *dissReader) bytes(n int) []byte {
	if !r.ok || n < 0 || r.pos+n > len(r.buf) {
		r.ok = false
		return nil
	}
	v := r.buf[r.pos : r.pos+n]
	r.pos += n
	return v
}

// segment: u16 BE length + raw bytes.
func (r *dissReader) segment() []byte {
	n := int(r.u16())
	if !r.ok {
		return nil
	}
	return r.bytes(n)
}

// str: u16 BE (byteCount+1) + utf8 bytes (no terminator on the wire).
func (r *dissReader) str() string {
	n := int(r.u16())
	if !r.ok {
		return ""
	}
	if n == 0 {
		return ""
	}
	b := r.bytes(n - 1)
	if !r.ok {
		return ""
	}
	return string(b)
}

// codec: 9 raw bytes (u8 codec, u32, i32 sampleRate), kept verbatim.
func (r *dissReader) codec() [9]byte {
	var c [9]byte
	b := r.bytes(9)
	if r.ok {
		copy(c[:], b)
	}
	return c
}

// --- Dissonance packet writer ---

type dissWriter struct{ buf []byte }

func (w *dissWriter) u8(v byte) { w.buf = append(w.buf, v) }

func (w *dissWriter) u16(v uint16) {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], v)
	w.buf = append(w.buf, b[:]...)
}

func (w *dissWriter) u32(v uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	w.buf = append(w.buf, b[:]...)
}

func (w *dissWriter) bytes(b []byte) { w.buf = append(w.buf, b...) }

func (w *dissWriter) segment(b []byte) {
	w.u16(uint16(len(b)))
	w.buf = append(w.buf, b...)
}

func (w *dissWriter) str(s string) {
	w.u16(uint16(len(s) + 1))
	w.buf = append(w.buf, s...)
}

func (w *dissWriter) codec(c [9]byte) { w.buf = append(w.buf, c[:]...) }

func dissHeader(w *dissWriter, pktType byte) {
	w.u16(dissMagic)
	w.u8(pktType)
}

// --- Server state helpers (all assume tachyonMu is held) ---

func (s *voiceServer) dissEnsureSessionLocked() uint32 {
	if s.dissSessionID == 0 {
		s.dissSessionID = newDissSessionID()
	}
	return s.dissSessionID
}

func (s *voiceServer) dissAssignLocked(peer *tachyonPeer) uint16 {
	if peer.dissID != 0 {
		return peer.dissID
	}
	if s.dissNextID == 0 {
		s.dissNextID = 1
	}
	peer.dissID = s.dissNextID
	s.dissNextID++
	if s.dissNextID == 0 {
		s.dissNextID = 1
	}
	return peer.dissID
}

// dissAssignedPeersLocked returns approved peers with a Dissonance id.
func (s *voiceServer) dissAssignedPeersLocked() []*tachyonPeer {
	var out []*tachyonPeer
	for _, p := range s.tachyonPeers {
		if p.approved && p.dissID != 0 {
			out = append(out, p)
		}
	}
	return out
}

// buildClientStateAllLocked builds a full-state ClientState packet
// (type 1): [u32 session][u16 playerCount] — exactly ONE ushort here;
// an extra recipient-id ushort shifts all fields by 2 (empty names,
// out-of-bounds reads in the client's NMLPNGKMABC parser).
// [per player: string name, u16 id, codec9]
// [u16 roomCount][per room: string name, u16 memberCount,
//
//	per member: u16 id, u8 0].
//
// Players are all assigned peers; rooms are the union of peer room sets.
func (s *voiceServer) buildClientStateAllLocked() []byte {
	players := s.dissAssignedPeersLocked()
	rooms := map[string][]uint16{}
	var roomNames []string
	for _, p := range players {
		for room := range p.dissRooms {
			if _, seen := rooms[room]; !seen {
				roomNames = append(roomNames, room)
			}
			rooms[room] = append(rooms[room], p.dissID)
		}
	}
	sortUint16s(roomNames)
	var w dissWriter
	dissHeader(&w, dissClientState)
	w.u32(s.dissEnsureSessionLocked())
	w.u16(uint16(len(players)))
	for _, p := range players {
		w.str(p.dissName)
		w.u16(p.dissID)
		w.codec(p.dissCodec)
	}
	w.u16(uint16(len(roomNames)))
	for _, room := range roomNames {
		members := rooms[room]
		sortIDs(members)
		w.str(room)
		w.u16(uint16(len(members)))
		for _, id := range members {
			w.u16(id)
			w.u8(0)
		}
	}
	return w.buf
}

func sortUint16s(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func sortIDs(s []uint16) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// sendNamedLocked wraps a Dissonance packet in an MLAPI NamedMessage
// (DissonanceToClient) for one peer and returns the LiteNetLib packets
// to write. Caller must hold tachyonMu (packet building mutates the
// peer's sequence state); write the returned packets after unlocking.
func (s *voiceServer) sendNamedLocked(peer *tachyonPeer, dissPacket []byte) [][]byte {
	idx := versionIndexOf(peer.msgVersions, hashNamedMessage)
	if idx < 0 {
		return nil
	}
	payload := make([]byte, 0, 6+len(dissPacket))
	var hdr [6]byte
	binary.LittleEndian.PutUint16(hdr[0:], namedDissonanceToClient)
	binary.LittleEndian.PutUint32(hdr[2:], uint32(len(dissPacket)))
	payload = append(payload, hdr[:]...)
	payload = append(payload, dissPacket...)
	batch := buildBatch([]mlapiMessage{{typeIdx: idx, payload: payload}})
	return tachyonChanneledPackets(peer, batch)
}

type dissOutbound struct {
	addr    *net.UDPAddr
	packets [][]byte
}

// --- NamedMessage (Dissonance) processing ---

// processNamedMessage handles one MLAPI NamedMessage payload from an
// approved peer. Returns true if handled (including deliberate drops);
// false means "not a DissonanceToServer message we understand" and the
// caller should fall back to blind relay.
func (s *voiceServer) processNamedMessage(from *tachyonPeer, payload []byte) bool {
	if len(payload) < 6 {
		return false
	}
	if binary.LittleEndian.Uint16(payload[0:]) != namedDissonanceToServer {
		return false // not DissonanceToServer; blind relay handles it
	}
	n := int(int32(binary.LittleEndian.Uint32(payload[2:])))
	if n < 3 || 6+n > len(payload) {
		if s.cfg.LogPackets {
			fmt.Printf("[diss] bad Nfgo segment len=%d payload=%d from peer %d\n", n, len(payload), from.peerID)
		}
		return true // drop garbage, don't relay
	}
	packet := payload[6 : 6+n]
	r := newDissReader(packet)
	if r.u16() != dissMagic {
		return false
	}
	pktType := r.u8()
	if !r.ok {
		return false
	}
	switch pktType {
	case dissHandshakeRequest:
		return s.handleDissHandshakeRequest(from, r)
	case dissClientState:
		return s.handleDissClientState(from, r)
	case dissDeltaChannelState:
		return s.handleDissDeltaChannelState(from, r)
	case dissVoiceData:
		return s.handleDissVoiceData(from, r)
	case dissTextData:
		return s.handleDissTextData(from, r)
	default:
		if s.cfg.LogPackets {
			fmt.Printf("[diss] unhandled packet type=%d from peer %d (blind relay fallback)\n", pktType, from.peerID)
		}
		return false
	}
}

func (s *voiceServer) handleDissHandshakeRequest(from *tachyonPeer, r *dissReader) bool {
	codec := r.codec()
	name := r.str()
	if !r.ok {
		return false
	}
	s.tachyonMu.Lock()
	already := from.dissID != 0
	assigned := s.dissAssignLocked(from)
	from.dissName = name
	from.dissCodec = codec
	from.dissHasCodec = true
	session := s.dissEnsureSessionLocked()

	// HandshakeResponse: [u32 session][u16 assignedId]
	var resp dissWriter
	dissHeader(&resp, dissHandshakeResponse)
	resp.u32(session)
	resp.u16(assigned)
	outs := []dissOutbound{}
	if pkts := s.sendNamedLocked(from, resp.buf); pkts != nil {
		outs = append(outs, dissOutbound{addr: from.addr, packets: pkts})
	}
	// Full state to the new peer; changed-state broadcast to others
	// (only on first assignment, duplicates just re-answer).
	stateSelf := s.buildClientStateAllLocked()
	if pkts := s.sendNamedLocked(from, stateSelf); pkts != nil {
		outs = append(outs, dissOutbound{addr: from.addr, packets: pkts})
	}
	if !already {
		for _, other := range s.dissAssignedPeersLocked() {
			if other == from {
				continue
			}
			st := s.buildClientStateAllLocked()
			if pkts := s.sendNamedLocked(other, st); pkts != nil {
				outs = append(outs, dissOutbound{addr: other.addr, packets: pkts})
			}
		}
	}
	s.tachyonMu.Unlock()
	s.writeOutbound(outs)
	fmt.Printf("[diss] peer %d assigned dissId=%d name=%q session=%08x (handshake %s)\n", from.peerID, assigned, name, session, dupStr(already))
	return true
}

func dupStr(b bool) string {
	if b {
		return "duplicate"
	}
	return "new"
}

func (s *voiceServer) handleDissClientState(from *tachyonPeer, r *dissReader) bool {
	_ = r.u32() // claimed session (ignored, accept-anyone)
	name := r.str()
	claimedID := r.u16()
	codec := r.codec()
	roomCount := int(r.u16())
	rooms := map[string]bool{}
	for i := 0; i < roomCount && r.ok; i++ {
		rooms[r.str()] = true
	}
	if !r.ok {
		return false
	}
	s.tachyonMu.Lock()
	assigned := s.dissAssignLocked(from)
	changed := !from.dissAnnounced || from.dissName != name || roomsChanged(from.dissRooms, rooms)
	from.dissName = name
	from.dissCodec = codec
	from.dissHasCodec = true
	from.dissRooms = rooms
	from.dissAnnounced = true
	var outs []dissOutbound
	if changed {
		for _, target := range s.dissAssignedPeersLocked() {
			st := s.buildClientStateAllLocked()
			if pkts := s.sendNamedLocked(target, st); pkts != nil {
				outs = append(outs, dissOutbound{addr: target.addr, packets: pkts})
			}
		}
	}
	s.tachyonMu.Unlock()
	s.writeOutbound(outs)
	if s.cfg.LogPackets {
		fmt.Printf("[diss] clientstate peer %d id=%d (claimed=%d) name=%q rooms=%v changed=%v\n", from.peerID, assigned, claimedID, name, keysOf(rooms), changed)
	}
	return true
}

func roomsChanged(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return true
	}
	for k := range a {
		if !b[k] {
			return true
		}
	}
	return false
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortUint16s(out)
	return out
}

func (s *voiceServer) handleDissDeltaChannelState(from *tachyonPeer, r *dissReader) bool {
	_ = r.u32()
	joined := r.u8()
	claimedID := r.u16()
	room := r.str()
	if !r.ok {
		return false
	}
	s.tachyonMu.Lock()
	assigned := s.dissAssignLocked(from)
	if from.dissRooms == nil {
		from.dissRooms = map[string]bool{}
	}
	if joined != 0 {
		from.dissRooms[room] = true
	} else {
		delete(from.dissRooms, room)
	}
	// Relay with sender id rewritten to our assignment.
	var w dissWriter
	dissHeader(&w, dissDeltaChannelState)
	w.u32(s.dissEnsureSessionLocked())
	w.u8(joined)
	w.u16(assigned)
	w.str(room)
	var outs []dissOutbound
	for _, target := range s.dissAssignedPeersLocked() {
		if target == from {
			continue
		}
		if pkts := s.sendNamedLocked(target, w.buf); pkts != nil {
			outs = append(outs, dissOutbound{addr: target.addr, packets: pkts})
		}
	}
	s.tachyonMu.Unlock()
	s.writeOutbound(outs)
	if s.cfg.LogPackets {
		fmt.Printf("[diss] delta peer %d id=%d claimed=%d joined=%v room=%q -> %d peer(s)\n", from.peerID, assigned, claimedID, joined != 0, room, len(outs))
	}
	return true
}

func (s *voiceServer) handleDissVoiceData(from *tachyonPeer, r *dissReader) bool {
	_ = r.u32() // claimed session (ignored)
	claimedID := r.u16()
	descriptor := r.u8()
	seq := r.u16()
	chanCount := int(r.u16())
	if chanCount > 64 {
		return false
	}
	rawChans := r.bytes(chanCount * 4)
	opus := r.segment()
	if !r.ok {
		return false
	}
	s.tachyonMu.Lock()
	assigned := s.dissAssignLocked(from)
	// ServerRelayUnreliable: [u32 session][string senderName]
	// [u8 descriptor][u16 seq][u16 chanCount][pairs][segment].
	var w dissWriter
	dissHeader(&w, dissServerRelayUnrel)
	w.u32(s.dissEnsureSessionLocked())
	w.str(from.dissName)
	w.u8(descriptor)
	w.u16(seq)
	w.u16(uint16(chanCount))
	w.bytes(rawChans)
	w.segment(opus)
	var outs []dissOutbound
	for _, target := range s.dissAssignedPeersLocked() {
		if target == from {
			continue
		}
		if !s.dissSharesRoomLocked(from, target) {
			continue
		}
		if pkts := s.sendNamedLocked(target, w.buf); pkts != nil {
			outs = append(outs, dissOutbound{addr: target.addr, packets: pkts})
		}
	}
	s.tachyonMu.Unlock()
	s.writeOutbound(outs)
	if s.cfg.LogPackets {
		fmt.Printf("[diss] voice relay from peer %d (id=%d claimed=%d seq=%d chans=%d opus=%dB) -> %d peer(s) first=%x\n", from.peerID, assigned, claimedID, seq, chanCount, len(opus), len(outs), opus[:min(len(opus), 16)])
	}
	return true
}

// dissSharesRoomLocked: true if the peers share a Dissonance room, or
// if either side has no known rooms yet (fallback: broadcast to all).
func (s *voiceServer) dissSharesRoomLocked(a, b *tachyonPeer) bool {
	if len(a.dissRooms) == 0 || len(b.dissRooms) == 0 {
		return true
	}
	for room := range a.dissRooms {
		if b.dissRooms[room] {
			return true
		}
	}
	return false
}

func (s *voiceServer) handleDissTextData(from *tachyonPeer, r *dissReader) bool {
	_ = r.u32()
	kind := r.u8()
	claimedSender := r.u16()
	recipient := r.u16()
	text := r.str()
	if !r.ok {
		return false
	}
	s.tachyonMu.Lock()
	assigned := s.dissAssignLocked(from)
	var w dissWriter
	dissHeader(&w, dissTextData)
	w.u32(s.dissEnsureSessionLocked())
	w.u8(kind)
	w.u16(assigned)
	w.u16(recipient)
	w.str(text)
	var outs []dissOutbound
	for _, target := range s.dissAssignedPeersLocked() {
		if target == from {
			continue
		}
		if recipient != 0 && target.dissID != recipient {
			continue
		}
		if pkts := s.sendNamedLocked(target, w.buf); pkts != nil {
			outs = append(outs, dissOutbound{addr: target.addr, packets: pkts})
		}
	}
	s.tachyonMu.Unlock()
	s.writeOutbound(outs)
	if s.cfg.LogPackets {
		fmt.Printf("[diss] text relay from peer %d (id=%d claimed=%d) to id=%d text=%q -> %d peer(s)\n", from.peerID, assigned, claimedSender, recipient, text, len(outs))
	}
	return true
}

// dissPeerRemovedLocked broadcasts RemoveClient for a departing peer.
// Caller must hold tachyonMu and have already removed the peer from
// tachyonPeers. Returns outbound packets to write after unlocking.
func (s *voiceServer) dissPeerRemovedLocked(peer *tachyonPeer) []dissOutbound {
	if peer.dissID == 0 {
		return nil
	}
	var w dissWriter
	dissHeader(&w, dissRemoveClient)
	w.u32(s.dissEnsureSessionLocked())
	w.u16(peer.dissID)
	var outs []dissOutbound
	for _, target := range s.dissAssignedPeersLocked() {
		if pkts := s.sendNamedLocked(target, w.buf); pkts != nil {
			outs = append(outs, dissOutbound{addr: target.addr, packets: pkts})
		}
	}
	if s.cfg.LogPackets {
		fmt.Printf("[diss] peer %d (id=%d name=%q) removed -> %d peer(s)\n", peer.peerID, peer.dissID, peer.dissName, len(outs))
	}
	return outs
}

func (s *voiceServer) writeOutbound(outs []dissOutbound) {
	for _, out := range outs {
		for _, p := range out.packets {
			_, _ = s.conn.WriteToUDP(p, out.addr)
		}
	}
}
