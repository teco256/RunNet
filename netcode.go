package main

// Minimal Unity Netcode (MLAPI) client-handshake responder, enough for
// the stock client's TachyonClient to complete NetworkManager.StartClient
// against this fake server:
//
//   - Client sends (over LiteNetLib channeled/reliable, possibly
//     fragmented) one MLAPI batch containing a ConnectionRequestMessage:
//     version list, 8-byte config hash, connection data (the 1917-byte
//     RSA-wrapped payload — ignored entirely, see below).
//   - Server replies with one batch containing a ConnectionApprovedMessage:
//     echo of the client's version list, OwnerClientId=1, NetworkTick=0,
//     Payload="" (empty!).
//
// The empty payload is the accept-anyone trick: the client's
// OnClientConnectedCallback handler (BAOFAOBLAMJ.CDJMICBEALM) checks
// RecRoom_ConnectionInfo (= our Payload); empty means "no session-key
// exchange", it completes the connect task immediately and the LiteNetLib
// encrypt layer stays in plaintext mode (0x11 trailer) for the session.
// Any non-empty payload would be RSA-decrypted with the client's
// ephemeral key and fail — the real server's RSA private key is
// unavailable (the public half is hard-coded in the client), so empty
// is the only viable fake.
//
// No TimeSyncMessage is sent: it is server->client, unreliable, only
// emitted when the (unknown to us) NetworkConfig.EnableTimeResync is on,
// every TimeResyncInterval ticks (NetworkTimeSystem.OnTickSyncTime), and
// the client merely adjusts its time offset on receipt — absence does
// not disconnect it. Sending ticks at a guessed TickRate risks repeated
// hard time-resets, so we deliberately omit it for now.
//
// Batch framing (NetworkMessageManager): 24-byte header
//   u16 magic=4448, u16 pad, i32 batchSize(total), u64 XXHash64(payload,0),
//   u16 count, 6 pad bytes; then per message: BitPacked uint32 typeIndex,
//   BitPacked uint32 size, payload bytes. MessageType is an INDEX into
//   the peer's message-handler table; we locate ConnectionApprovedMessage
//   by XXHash32("Unity.Netcode.ConnectionApprovedMessage") within the
//   version list the client itself sends in its ConnectionRequest.

import (
	"encoding/binary"
	"fmt"
	"net"
)

// --- XXHash32/64 (seed 0), standard algorithm ---

const (
	xx32Prime1 uint32 = 2654435761
	xx32Prime2 uint32 = 2246822519
	xx32Prime3 uint32 = 3266489917
	xx32Prime4 uint32 = 668265263
	xx32Prime5 uint32 = 374761393
)

func xxHash32(data []byte, seed uint32) uint32 {
	n := len(data)
	var h uint32
	i := 0
	if n >= 16 {
		v1 := seed + xx32Prime1 + xx32Prime2
		v2 := seed + xx32Prime2
		v3 := seed
		v4 := seed - xx32Prime1
		for ; i+16 <= n; i += 16 {
			v1 += binary.LittleEndian.Uint32(data[i:]) * xx32Prime2
			v1 = rotl32(v1, 13) * xx32Prime1
			v2 += binary.LittleEndian.Uint32(data[i+4:]) * xx32Prime2
			v2 = rotl32(v2, 13) * xx32Prime1
			v3 += binary.LittleEndian.Uint32(data[i+8:]) * xx32Prime2
			v3 = rotl32(v3, 13) * xx32Prime1
			v4 += binary.LittleEndian.Uint32(data[i+12:]) * xx32Prime2
			v4 = rotl32(v4, 13) * xx32Prime1
		}
		h = rotl32(v1, 1) + rotl32(v2, 7) + rotl32(v3, 12) + rotl32(v4, 18)
	} else {
		h = seed + xx32Prime5
	}
	h += uint32(n)
	for ; i+4 <= n; i += 4 {
		h += binary.LittleEndian.Uint32(data[i:]) * xx32Prime3
		h = rotl32(h, 17) * xx32Prime4
	}
	for ; i < n; i++ {
		h += uint32(data[i]) * xx32Prime5
		h = rotl32(h, 11) * xx32Prime1
	}
	h ^= h >> 15
	h *= xx32Prime2
	h ^= h >> 13
	h *= xx32Prime3
	h ^= h >> 16
	return h
}

const (
	xx64Prime1 uint64 = 11400714785074694791
	xx64Prime2 uint64 = 14029467366897019727
	xx64Prime3 uint64 = 1609587929392839161
	xx64Prime4 uint64 = 9650029242287828579
	xx64Prime5 uint64 = 2870177450012600261
)

func xxHash64(data []byte, seed uint64) uint64 {
	n := len(data)
	var h uint64
	i := 0
	if n >= 32 {
		v1 := seed + xx64Prime1 + xx64Prime2
		v2 := seed + xx64Prime2
		v3 := seed
		v4 := seed - xx64Prime1
		for ; i+32 <= n; i += 32 {
			v1 += binary.LittleEndian.Uint64(data[i:]) * xx64Prime2
			v1 = rotl64(v1, 31) * xx64Prime1
			v2 += binary.LittleEndian.Uint64(data[i+8:]) * xx64Prime2
			v2 = rotl64(v2, 31) * xx64Prime1
			v3 += binary.LittleEndian.Uint64(data[i+16:]) * xx64Prime2
			v3 = rotl64(v3, 31) * xx64Prime1
			v4 += binary.LittleEndian.Uint64(data[i+24:]) * xx64Prime2
			v4 = rotl64(v4, 31) * xx64Prime1
		}
		h = rotl64(v1, 1) + rotl64(v2, 7) + rotl64(v3, 12) + rotl64(v4, 18)
		mergeRound := func(acc, val uint64) uint64 {
			val *= xx64Prime2
			val = rotl64(val, 31)
			val *= xx64Prime1
			acc ^= val
			return acc*xx64Prime1 + xx64Prime4
		}
		h = mergeRound(h, v1)
		h = mergeRound(h, v2)
		h = mergeRound(h, v3)
		h = mergeRound(h, v4)
	} else {
		h = seed + xx64Prime5
	}
	h += uint64(n)
	for ; i+8 <= n; i += 8 {
		k := binary.LittleEndian.Uint64(data[i:])
		k *= xx64Prime2
		k = rotl64(k, 31)
		k *= xx64Prime1
		h ^= k
		h = rotl64(h, 27)*xx64Prime1 + xx64Prime4
	}
	if i+4 <= n {
		h ^= uint64(binary.LittleEndian.Uint32(data[i:])) * xx64Prime1
		h = rotl64(h, 23)*xx64Prime2 + xx64Prime3
		i += 4
	}
	for ; i < n; i++ {
		h ^= uint64(data[i]) * xx64Prime5
		h = rotl64(h, 11) * xx64Prime1
	}
	h ^= h >> 33
	h *= xx64Prime2
	h ^= h >> 29
	h *= xx64Prime3
	h ^= h >> 32
	return h
}

func rotl32(x uint32, r uint) uint32 { return x<<r | x>>(32-r) }
func rotl64(x uint64, r uint) uint64 { return x<<r | x>>(64-r) }

// --- BitPacked integers (Unity Netcode BytePacker) ---
// Encoding: little-endian integer (value<<shift)|nBytes where nBytes is
// the total byte count, minimal n that fits. The shift differs by type
// (verified against ByteUnpacker ISIL): u32/int32 use shift=3, mask=0x7,
// n=1..5 (ReadValueBitPacked(uint32) 0x170217F0); u64 uses shift=4,
// mask=0xF, n=1..9 (ReadValueBitPacked(uint64) 0x1701E8A4: AND 0xF,
// UBFM >>4; writer 0x1701DD10 emits a leading 9 byte + full value for
// v >= 2^60). Mixing these up corrupts OwnerClientId: e.g. u64 value 1
// must encode as the single byte 0x11, not 0x09 (which a u64 reader
// interprets as a 9-byte field).

type bitWriter struct{ buf []byte }

func (w *bitWriter) writeUint32BP(v uint32) {
	for n := uint(1); n <= 5; n++ {
		if uint64(v) < uint64(1)<<(8*n-3) {
			enc := uint64(v)<<3 | uint64(n)
			for i := uint(0); i < n; i++ {
				w.buf = append(w.buf, byte(enc>>(8*i)))
			}
			return
		}
	}
}

func (w *bitWriter) writeUint64BP(v uint64) {
	for n := uint(1); n <= 8; n++ {
		if v < uint64(1)<<(8*n-4) {
			enc := v<<4 | uint64(n)
			for i := uint(0); i < n; i++ {
				w.buf = append(w.buf, byte(enc>>(8*i)))
			}
			return
		}
	}
	// 9-byte form: little-endian (v<<4)|9 as a 72-bit integer.
	w.buf = append(w.buf,
		byte(v<<4)|9,
		byte(v>>4), byte(v>>12), byte(v>>20), byte(v>>28),
		byte(v>>36), byte(v>>44), byte(v>>52), byte(v>>60),
	)
}

func (w *bitWriter) writeInt32BP(v int32) {
	w.writeUint32BP(uint32(v<<1) ^ uint32(v>>31))
}

type bitReader struct {
	buf []byte
	pos int
	ok  bool
}

func newBitReader(buf []byte) *bitReader { return &bitReader{buf: buf, ok: true} }

func (r *bitReader) readUint32BP() uint32 {
	if !r.ok || r.pos >= len(r.buf) {
		r.ok = false
		return 0
	}
	n := int(r.buf[r.pos] & 0x07)
	if n == 0 || n > 5 || r.pos+n > len(r.buf) {
		r.ok = false
		return 0
	}
	var v uint64
	for i := 0; i < n; i++ {
		v |= uint64(r.buf[r.pos+i]) << (8 * i)
	}
	r.pos += n
	return uint32(v >> 3)
}

func (r *bitReader) readUint64BP() uint64 {
	if !r.ok || r.pos >= len(r.buf) {
		r.ok = false
		return 0
	}
	n := int(r.buf[r.pos] & 0x0F)
	if n == 0 || n > 9 || r.pos+n > len(r.buf) {
		r.ok = false
		return 0
	}
	var v uint64
	for i := 0; i < n && i < 8; i++ {
		v |= uint64(r.buf[r.pos+i]) << (8 * i)
	}
	r.pos += n
	v >>= 4
	if n == 9 {
		v |= uint64(r.buf[r.pos-1]&0x0F) << 60
	}
	return v
}

func (r *bitReader) readInt32BP() int32 {
	u := r.readUint32BP()
	return int32(u>>1) ^ -int32(u&1)
}

// --- MLAPI batch + ConnectionRequest/Approved ---

const (
	mlapiBatchMagic     = 4448
	mlapiBatchHeaderLen = 24
)

type msgVersion struct {
	hash    uint32
	version int32
}

// parseConnectionRequest tries to parse a message payload as a
// ConnectionRequestMessage. Returns its version list and whether the
// list contains both handshake message hashes.
func parseConnectionRequest(payload []byte) (versions []msgVersion, ok bool) {
	r := newBitReader(payload)
	count := r.readInt32BP()
	if !r.ok || count <= 0 || count > 4096 {
		return nil, false
	}
	versions = make([]msgVersion, 0, count)
	for i := int32(0); i < count; i++ {
		// MessageVersionData.Hash is written unmanaged (fixed 4-byte
		// LE), only Version is BitPacked — verified against captured
		// client traffic: entries are 4-byte hash + 1-byte version 0x01.
		if r.pos+4 > len(payload) {
			return nil, false
		}
		h := binary.LittleEndian.Uint32(payload[r.pos:])
		r.pos += 4
		v := r.readInt32BP()
		if !r.ok {
			return nil, false
		}
		versions = append(versions, msgVersion{hash: h, version: v})
	}
	if r.pos+8 > len(payload) {
		return nil, false // config hash doesn't fit: not a ConnectionRequest
	}
	return versions, true
}

func versionIndexOf(versions []msgVersion, hash uint32) int {
	for i, mv := range versions {
		if mv.hash == hash {
			return i
		}
	}
	return -1
}

var (
	hashConnectionRequest  = xxHash32([]byte("Unity.Netcode.ConnectionRequestMessage"), 0)
	hashConnectionApproved = xxHash32([]byte("Unity.Netcode.ConnectionApprovedMessage"), 0)
)

type mlapiMessage struct {
	typeIdx int
	payload []byte
}

// buildBatch wraps messages in one MLAPI batch datagram (24-byte header
// with XXHash64 over the message bytes).
func buildBatch(messages []mlapiMessage) []byte {
	var buf bitWriter
	for _, m := range messages {
		buf.writeUint32BP(uint32(m.typeIdx))
		buf.writeUint32BP(uint32(len(m.payload)))
		buf.buf = append(buf.buf, m.payload...)
	}
	batch := make([]byte, mlapiBatchHeaderLen+len(buf.buf))
	binary.LittleEndian.PutUint16(batch[0:], mlapiBatchMagic)
	binary.LittleEndian.PutUint32(batch[4:], uint32(len(batch)))
	binary.LittleEndian.PutUint64(batch[8:], xxHash64(buf.buf, 0))
	binary.LittleEndian.PutUint16(batch[16:], uint16(len(messages)))
	copy(batch[mlapiBatchHeaderLen:], buf.buf)
	return batch
}

// buildApprovedBatch builds the MLAPI batch datagram containing one
// ConnectionApprovedMessage with empty Payload.
func buildApprovedBatch(versions []msgVersion, approvedIndex int, ownerClientID uint64) []byte {
	var payload bitWriter
	payload.writeInt32BP(int32(len(versions)))
	for _, mv := range versions {
		// Hash is fixed 4-byte LE (WriteUnmanaged), not BitPacked.
		var hb [4]byte
		binary.LittleEndian.PutUint32(hb[:], mv.hash)
		payload.buf = append(payload.buf, hb[:]...)
		payload.writeInt32BP(mv.version)
	}
	payload.writeUint64BP(ownerClientID)
	payload.writeInt32BP(0)  // NetworkTick
	payload.writeUint32BP(0) // Payload string: zero chars
	return buildBatch([]mlapiMessage{{typeIdx: approvedIndex, payload: payload.buf}})
}

// --- LiteNetLib channeled (reliable) handling + reassembly ---

type fragAssembly struct {
	total int
	parts [][]byte
	got   int
}

// tachyonChanneledData processes one LiteNetLib Channeled packet body
// (trailer already stripped by the caller in handleTachyon via the
// packet slice; here packet includes header byte). It reassembles
// fragments, sends per-packet acks, and on a complete MLAPI batch
// looks for a ConnectionRequest to approve.
func (s *voiceServer) tachyonChanneledData(peer *tachyonPeer, packet []byte) {
	// packet[0] header, [1:3] seq u16, [3] channel.
	if len(packet) < 4 {
		return
	}
	seq := binary.LittleEndian.Uint16(packet[1:])
	fragmented := packet[0]&0x80 != 0
	var data []byte
	if !fragmented {
		data = packet[4:]
	} else {
		if len(packet) < 10 {
			return
		}
		fragID := binary.LittleEndian.Uint16(packet[4:])
		fragPart := int(binary.LittleEndian.Uint16(packet[6:]))
		fragTotal := int(binary.LittleEndian.Uint16(packet[8:]))
		if fragTotal <= 0 || fragTotal > 1024 || fragPart < 0 || fragPart >= fragTotal {
			if s.cfg.LogPackets {
				fmt.Printf("[netcode] bad fragment header from %s: id=%d part=%d total=%d len=%d\n", peer.addr, fragID, fragPart, fragTotal, len(packet))
			}
			return
		}
		s.tachyonMu.Lock()
		asm := peer.frags[fragID]
		if asm == nil || asm.total != fragTotal {
			asm = &fragAssembly{total: fragTotal, parts: make([][]byte, fragTotal)}
			peer.frags[fragID] = asm
		}
		if asm.parts[fragPart] == nil {
			part := make([]byte, len(packet)-10)
			copy(part, packet[10:])
			asm.parts[fragPart] = part
			asm.got++
		}
		complete := asm.got == asm.total
		if complete {
			data = nil
			for _, p := range asm.parts {
				data = append(data, p...)
			}
			delete(peer.frags, fragID)
		}
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] fragment from %s: id=%d part=%d/%d got=%d complete=%v\n", peer.addr, fragID, fragPart, fragTotal, asm.got, complete)
		}
		s.tachyonMu.Unlock()
		if !complete {
			s.sendTachyonAck(peer, seq)
			return
		}
	}
	s.sendTachyonAck(peer, seq)
	s.processMLAPIBatch(peer, data)
}

func (s *voiceServer) sendTachyonAck(peer *tachyonPeer, seq uint16) {
	ack := make([]byte, 8)
	ack[0] = tachyonPropAck | (peer.sessionByte << 5)
	binary.LittleEndian.PutUint16(ack[1:], seq)
	// bytes 3..6: ack mask = 0 (only the latest sequence is acked)
	ack[7] = tachyonPlaintextTrailer
	_, _ = s.conn.WriteToUDP(ack, peer.addr)
}

func (s *voiceServer) processMLAPIBatch(peer *tachyonPeer, datagram []byte) {
	if len(datagram) < mlapiBatchHeaderLen {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] short datagram from %s len=%d first=%x\n", peer.addr, len(datagram), datagram[:min(len(datagram), 16)])
		}
		return
	}
	if binary.LittleEndian.Uint16(datagram[0:]) != mlapiBatchMagic {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] bad batch magic from %s: %04x len=%d first=%x\n", peer.addr, binary.LittleEndian.Uint16(datagram[0:]), len(datagram), datagram[:min(len(datagram), 32)])
		}
		return
	}
	if int32(binary.LittleEndian.Uint32(datagram[4:])) != int32(len(datagram)) {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] batch size mismatch from %s: field=%d actual=%d\n", peer.addr, binary.LittleEndian.Uint32(datagram[4:]), len(datagram))
		}
		return
	}
	payload := datagram[mlapiBatchHeaderLen:]
	if xxHash64(payload, 0) != binary.LittleEndian.Uint64(datagram[8:]) {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] batch hash mismatch from %s (dropping)\n", peer.addr)
		}
		return
	}
	count := int(binary.LittleEndian.Uint16(datagram[16:]))
	r := newBitReader(payload)
	for i := 0; i < count; i++ {
		typeIdx := int(r.readUint32BP())
		size := int(r.readUint32BP())
		if !r.ok || size < 0 || r.pos+size > len(payload) {
			return
		}
		msgPayload := payload[r.pos : r.pos+size]
		r.pos += size

		s.tachyonMu.Lock()
		already := peer.approved
		reqIndex := peer.approvedReqIndex
		s.tachyonMu.Unlock()
		if already {
			// A genuine ConnectionRequest retransmit (same type index
			// as the original, parses as a request) gets the cached
			// Approved resent. Dissonance NamedMessages are handled by
			// the server-role protocol in dissonance.go; everything
			// else is blind-relayed to the other approved peers.
			if typeIdx == reqIndex {
				if versions, ok := parseConnectionRequest(msgPayload); ok &&
					versionIndexOf(versions, hashConnectionRequest) >= 0 &&
					versionIndexOf(versions, hashConnectionApproved) >= 0 {
					s.resendApproved(peer)
					continue
				}
			}
			if typeIdx >= 0 && typeIdx < len(peer.msgVersions) &&
				peer.msgVersions[typeIdx].hash == hashNamedMessage &&
				s.processNamedMessage(peer, msgPayload) {
				continue
			}
			s.relayMLAPIMessage(peer, typeIdx, msgPayload)
			continue
		}

		versions, ok := parseConnectionRequest(msgPayload)
		if !ok {
			if s.cfg.LogPackets {
				fmt.Printf("[netcode] msg typeIdx=%d size=%d from %s is not a ConnectionRequest (first=%x)\n", typeIdx, size, peer.addr, msgPayload[:min(len(msgPayload), 24)])
			}
			continue
		}
		reqIdx := versionIndexOf(versions, hashConnectionRequest)
		appIdx := versionIndexOf(versions, hashConnectionApproved)
		if reqIdx < 0 || appIdx < 0 {
			if s.cfg.LogPackets {
				fmt.Printf("[netcode] ConnectionRequest-like msg from %s: versions=%d reqIdx=%d appIdx=%d (hashes not found)\n", peer.addr, len(versions), reqIdx, appIdx)
			}
			continue
		}
		// First approvable request: accept regardless of typeIdx (the
		// version-list order is the client's own index assignment).
		s.sendApproved(peer, versions, appIdx, reqIdx)
	}
}

// resendApproved re-sends the cached ConnectionApproved packets verbatim
// (same sequence numbers; LiteNetLib retransmit semantics).
func (s *voiceServer) resendApproved(peer *tachyonPeer) {
	s.tachyonMu.Lock()
	packets := peer.approvedPackets
	s.tachyonMu.Unlock()
	for _, p := range packets {
		_, _ = s.conn.WriteToUDP(p, peer.addr)
	}
}

// tachyonChanneledPackets wraps data (a full MLAPI batch) in LiteNetLib
// Channeled packet(s) on channel 0, fragmenting when the body does not
// fit comfortably in one UDP packet. The echoed version list in an
// Approved reply is ~6 bytes per registered message type and can exceed
// the MTU for a client with many message types; the client reassembles
// fragments by fragID (same layout tachyonChanneledData parses). Each
// fragment gets its own sequence number, like the real transport.
func tachyonChanneledPackets(peer *tachyonPeer, data []byte) [][]byte {
	const maxChanneledData = 1024
	if len(data) <= maxChanneledData {
		packet := make([]byte, 0, 4+len(data)+1)
		hdr := make([]byte, 4)
		hdr[0] = tachyonPropChanneled | (peer.sessionByte << 5)
		binary.LittleEndian.PutUint16(hdr[1:], peer.nextSeq)
		peer.nextSeq++
		// hdr[3] = channel 0
		packet = append(packet, hdr...)
		packet = append(packet, data...)
		packet = append(packet, tachyonPlaintextTrailer)
		return [][]byte{packet}
	}
	total := (len(data) + maxChanneledData - 1) / maxChanneledData
	fragID := peer.nextFragID
	peer.nextFragID++
	packets := make([][]byte, 0, total)
	for part := 0; part < total; part++ {
		start := part * maxChanneledData
		end := start + maxChanneledData
		if end > len(data) {
			end = len(data)
		}
		packet := make([]byte, 0, 10+(end-start)+1)
		hdr := make([]byte, 10)
		hdr[0] = tachyonPropChanneled | 0x80 | (peer.sessionByte << 5) // fragmented
		binary.LittleEndian.PutUint16(hdr[1:], peer.nextSeq)
		peer.nextSeq++
		// hdr[3] = channel 0
		binary.LittleEndian.PutUint16(hdr[4:], fragID)
		binary.LittleEndian.PutUint16(hdr[6:], uint16(part))
		binary.LittleEndian.PutUint16(hdr[8:], uint16(total))
		packet = append(packet, hdr...)
		packet = append(packet, data[start:end]...)
		packet = append(packet, tachyonPlaintextTrailer)
		packets = append(packets, packet)
	}
	return packets
}

// relayMLAPIMessage forwards one MLAPI message from an approved peer to
// every other approved peer. Message indices are translated by type hash
// through each recipient's own version list (clients may register types
// in different orders). This is the fallback path for message types the
// Dissonance layer in dissonance.go does not parse; DissonanceToServer
// NamedMessages are retagged to DissonanceToClient here. Grouping is
// currently "all approved peers on this server" (see dissonance.go for
// per-room voice grouping).
func (s *voiceServer) relayMLAPIMessage(from *tachyonPeer, typeIdx int, payload []byte) {
	if typeIdx < 0 || typeIdx >= len(from.msgVersions) {
		if s.cfg.LogPackets {
			fmt.Printf("[netcode] relay: typeIdx=%d out of range for peer %d (versions=%d)\n", typeIdx, from.peerID, len(from.msgVersions))
		}
		return
	}
	hash := from.msgVersions[typeIdx].hash
	if hash == hashNamedMessage && len(payload) >= 2 &&
		binary.LittleEndian.Uint16(payload[0:]) == namedDissonanceToServer {
		// Blind-relayed NamedMessages must be retagged
		// DissonanceToClient or recipients' handlers (registered
		// for type 2) will never fire.
		cp := append([]byte(nil), payload...)
		binary.LittleEndian.PutUint16(cp[0:], namedDissonanceToClient)
		payload = cp
	}

	type outbound struct {
		addr    *net.UDPAddr
		packets [][]byte
	}
	s.tachyonMu.Lock()
	var outs []outbound
	for _, target := range s.tachyonPeers {
		if target == from || !target.approved {
			continue
		}
		idx := versionIndexOf(target.msgVersions, hash)
		if idx < 0 {
			continue
		}
		batch := buildBatch([]mlapiMessage{{typeIdx: idx, payload: payload}})
		outs = append(outs, outbound{addr: target.addr, packets: tachyonChanneledPackets(target, batch)})
	}
	s.tachyonMu.Unlock()

	for _, out := range outs {
		for _, p := range out.packets {
			_, _ = s.conn.WriteToUDP(p, out.addr)
		}
	}
	if s.cfg.LogPackets {
		fmt.Printf("[netcode] relay typeIdx=%d hash=%08x size=%d from peer %d -> %d peer(s) first=%x\n", typeIdx, hash, len(payload), from.peerID, len(outs), payload[:min(len(payload), 32)])
	}
}

func (s *voiceServer) sendApproved(peer *tachyonPeer, versions []msgVersion, approvedIndex, reqIndex int) {
	ownerClientID := uint64(peer.peerID) + 1 // server is clientId 0; peers get 1,2,... in connect order
	batch := buildApprovedBatch(versions, approvedIndex, ownerClientID)

	s.tachyonMu.Lock()
	if peer.approved {
		packets := peer.approvedPackets
		s.tachyonMu.Unlock()
		for _, p := range packets {
			_, _ = s.conn.WriteToUDP(p, peer.addr)
		}
		return
	}
	packets := tachyonChanneledPackets(peer, batch)
	peer.approvedPackets = packets
	peer.approvedReqIndex = reqIndex
	peer.msgVersions = versions
	peer.approved = true
	s.tachyonMu.Unlock()

	for _, p := range packets {
		_, _ = s.conn.WriteToUDP(p, peer.addr)
	}
	fmt.Printf("[netcode] %s approved tachyon peer %d (conn %d, ownerClientId=%d, %d packet(s))\n", s.cfg.ServerName, peer.peerID, peer.connectionID, ownerClientID, len(packets))
}
