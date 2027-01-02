package main

// NGO (Unity Netcode) wire codec as forked by the 2025 Rec Room client:
// hashes, bit-packed integers, the 24-byte batch header and the two
// handshake messages. Behaviour follows the MIT-licensed Tachyon server
// (Copyright (c) 2026 djdevin), voice-only 2025 mode.

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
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

// approvalJSON: "DR":"Carrot" is required by the client. KT (session key) is
// deliberately omitted so the client stays on the plaintext (0x11) path.
const approvalJSON = `{"DR":"Carrot"}`

// buildApprovedBatch echoes the client's version header byte for byte, then
// OwnerClientId, NetworkTick and the length-prefixed approval payload.
func buildApprovedBatch(versionHeader []byte, approvedIndex int, ownerClientID uint64, tick int32) []byte {
	w := bitWriter{buf: append([]byte(nil), versionHeader...)}
	w.writeUint64BP(ownerClientID)
	w.writeInt32BP(tick)
	w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(len(approvalJSON)))
	w.buf = append(w.buf, approvalJSON...)
	return buildBatch([]mlapiMessage{{typeIdx: approvedIndex, payload: w.buf}})
}

// buildApprovedBatch2026 is the 20260323.14 approval: DR and KT are packed as
// a character string (u32 bit-packed length, then each character as a
// 1-or-2-byte packed value) rather than the older raw byte array.
func buildApprovedBatch2026(versionHeader []byte, approvedIndex int, ownerClientID uint64, tick int32, encryptedKey []byte) []byte {
	body := "{\"DR\":\"Carrot\",\"KT\":\"" + base64.StdEncoding.EncodeToString(encryptedKey) + "\"}"
	w := bitWriter{buf: append([]byte(nil), versionHeader...)}
	w.writeUint64BP(ownerClientID)
	w.writeInt32BP(tick)
	w.writeUint32BP(uint32(len(body)))
	for i := 0; i < len(body); i++ {
		packed := uint32(body[i]) << 2
		count := uint32(1)
		if packed > 255 {
			count = 2
		}
		packed |= count
		for j := uint32(0); j < count; j++ {
			w.buf = append(w.buf, byte(packed>>(8*j)))
		}
	}
	return buildBatch([]mlapiMessage{{typeIdx: approvedIndex, payload: w.buf}})
}

// voice2026HandshakeJSON extracts the ConnectionData JSON of a 20260323.14
// ConnectionRequest: version table, 8-byte config hash, i32 length, JSON.
// It returns nil when the payload does not have that exact shape.
func voice2026HandshakeJSON(payload []byte) []byte {
	off := versionHeaderLen(payload)
	if off < 0 || off+12 > len(payload) {
		return nil
	}
	n := int(int32(binary.LittleEndian.Uint32(payload[off+8:])))
	if n < 2 || n > 16384 || off+12+n != len(payload) {
		return nil
	}
	return payload[off+12 : off+12+n]
}

// atoiSafe parses a small decimal account id.
func atoiSafe(s string) int {
	n := 0
	if s == "" {
		return 0
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// versionHeaderLen returns the byte length of the version list at the start
// of a ConnectionRequest that parseConnectionRequest already accepted.
func versionHeaderLen(payload []byte) int {
	r := newBitReader(payload)
	count := r.readInt32BP()
	for i := int32(0); i < count && r.ok; i++ {
		r.pos += 4
		r.readInt32BP()
	}
	return r.pos
}

// connectionAccountID pulls "AI" out of the Tachyon JSON in ConnectionData.
// It locates the JSON instead of assuming an offset. "AI" is plaintext and
// NOT authenticated: the token beside it is encrypted to a key we don't have.
func connectionAccountID(payload []byte) string {
	key := bytes.Index(payload, []byte(`"AI"`))
	if key < 0 {
		return ""
	}
	start := bytes.LastIndexByte(payload[:key], '{')
	if start < 0 {
		return ""
	}
	var data struct {
		AI string `json:"AI"`
	}
	if json.NewDecoder(bytes.NewReader(payload[start:])).Decode(&data) != nil || len(data.AI) > 20 {
		return ""
	}
	return data.AI
}

// parseBatch validates a batch and returns its messages.
func parseBatch(data []byte) ([]mlapiMessage, bool) {
	if len(data) < mlapiBatchHeaderLen ||
		binary.LittleEndian.Uint16(data) != mlapiBatchMagic ||
		binary.LittleEndian.Uint32(data[4:]) != uint32(len(data)) {
		return nil, false
	}
	body := data[mlapiBatchHeaderLen:]
	if xxHash64(body, 0) != binary.LittleEndian.Uint64(data[8:]) {
		return nil, false
	}
	r := newBitReader(body)
	var out []mlapiMessage
	for i := int(binary.LittleEndian.Uint16(data[16:])); i > 0; i-- {
		typeIdx := int(r.readUint32BP())
		size := int(r.readUint32BP())
		if !r.ok || size < 0 || size > len(body)-r.pos {
			return nil, false
		}
		out = append(out, mlapiMessage{typeIdx: typeIdx, payload: body[r.pos : r.pos+size]})
		r.pos += size
	}
	return out, true
}
