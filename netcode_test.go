package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestXXHashEmptyVectors(t *testing.T) {
	if got := xxHash32(nil, 0); got != 0x02CC5D05 {
		t.Fatalf("xxh32(\"\") = %#x, want 0x02cc5d05", got)
	}
	if got := xxHash64(nil, 0); got != 0xEF46DB3751D8E999 {
		t.Fatalf("xxh64(\"\") = %#x, want 0xef46db3751d8e999", got)
	}
}

func TestBitPackedRoundTrip(t *testing.T) {
	var w bitWriter
	w.writeUint32BP(0)
	w.writeUint32BP(1)
	w.writeUint32BP(100)
	w.writeUint32BP(1917)
	w.writeUint64BP(0x123456789ABCDEF)
	w.writeInt32BP(-1)
	w.writeInt32BP(0)
	w.writeInt32BP(-2147483648)
	r := newBitReader(w.buf)
	if !r.ok {
		t.Fatal("reader not ok")
	}
	checks := []struct {
		got  uint32
		want uint32
	}{
		{r.readUint32BP(), 0},
		{r.readUint32BP(), 1},
		{r.readUint32BP(), 100},
		{r.readUint32BP(), 1917},
	}
	for i, c := range checks {
		if c.got != c.want {
			t.Fatalf("u32[%d] = %d, want %d", i, c.got, c.want)
		}
	}
	if got := r.readUint64BP(); got != 0x123456789ABCDEF {
		t.Fatalf("u64 = %#x", got)
	}
	if got := r.readInt32BP(); got != -1 {
		t.Fatalf("zigzag -1 = %d", got)
	}
	if got := r.readInt32BP(); got != 0 {
		t.Fatalf("zigzag 0 = %d", got)
	}
	if got := r.readInt32BP(); got != -2147483648 {
		t.Fatalf("zigzag min = %d", got)
	}
	if !r.ok {
		t.Fatal("reader failed mid-stream")
	}
}

// Golden byte vectors, independent of the reader/writer pair (they pin
// the shifts verified in BytePacker/ByteUnpacker ISIL: u32 <<3, u64 <<4).
func TestBitPackedGoldenVectors(t *testing.T) {
	u32Cases := []struct {
		v    uint32
		want []byte
	}{
		{0, []byte{0x01}},
		{1, []byte{0x09}},
		{100, []byte{0x22, 0x03}},  // (100<<3)|2 = 802
		{1917, []byte{0xEA, 0x3B}}, // (1917<<3)|2 = 15338 = 0x3BEA
	}
	for _, c := range u32Cases {
		var w bitWriter
		w.writeUint32BP(c.v)
		if string(w.buf) != string(c.want) {
			t.Fatalf("u32 BP(%d) = % x, want % x", c.v, w.buf, c.want)
		}
		r := newBitReader(c.want)
		if got := r.readUint32BP(); got != c.v || !r.ok {
			t.Fatalf("u32 decode % x = %d (ok=%v), want %d", c.want, got, r.ok, c.v)
		}
	}
	u64Cases := []struct {
		v    uint64
		want []byte
	}{
		{0, []byte{0x01}},
		{1, []byte{0x11}},         // (1<<4)|1 — NOT 0x09 (that is the u32 form)
		{300, []byte{0xC2, 0x12}}, // (300<<4)|2 = 0x12C2
		{0x123456789A, []byte{0xA6, 0x89, 0x67, 0x45, 0x23, 0x01}}, // (v<<4)|6 = 0x123456789A6
	}
	for _, c := range u64Cases {
		var w bitWriter
		w.writeUint64BP(c.v)
		if string(w.buf) != string(c.want) {
			t.Fatalf("u64 BP(%d) = % x, want % x", c.v, w.buf, c.want)
		}
		r := newBitReader(c.want)
		if got := r.readUint64BP(); got != c.v || !r.ok || r.pos != len(c.want) {
			t.Fatalf("u64 decode % x = %d (ok=%v,pos=%d), want %d", c.want, got, r.ok, r.pos, c.v)
		}
	}
	// 9-byte form for v >= 2^60: low nibble of first byte is 9.
	var w bitWriter
	w.writeUint64BP((uint64(1) << 60) + 5)
	if len(w.buf) != 9 || w.buf[0]&0x0F != 9 {
		t.Fatalf("u64 BP(2^60+5) = % x, want 9 bytes starting with nibble 9", w.buf)
	}
	r := newBitReader(w.buf)
	if got := r.readUint64BP(); got != (uint64(1)<<60)+5 || !r.ok {
		t.Fatalf("u64 9-byte decode = %d (ok=%v)", got, r.ok)
	}
}

// Regression test from captured real-client traffic (2026-12-20 phone
// run): ConnectionRequest payload starts 81 | 7d9ae2a5 01 | b23617b3 01 |
// d3f61cb8 01 | a6228997 01 ... i.e. zigzag-BP count (8), then per entry
// fixed 4-byte LE hash + BP zigzag version (0x01). Hashes must NOT be
// read as BitPacked.
func TestParseConnectionRequestCapturedPrefix(t *testing.T) {
	payload := []byte{0x81} // zigzag BP int: raw16 -> count 8
	hashes := []uint32{0xa5e29a7d, 0xb31736b2, 0xb81cf6d3, 0x978922a6, 1, 2, 3, 4}
	for _, h := range hashes {
		var hb [4]byte
		binary.LittleEndian.PutUint32(hb[:], h)
		payload = append(payload, hb[:]...)
		payload = append(payload, 0x01) // BP zigzag version 0
	}
	payload = append(payload, make([]byte, 8)...) // config hash
	payload = append(payload, 0x09)               // conn-data BP len 1
	payload = append(payload, 'x')
	versions, ok := parseConnectionRequest(payload)
	if !ok {
		t.Fatal("parseConnectionRequest failed on captured-format payload")
	}
	if len(versions) != 8 {
		t.Fatalf("versions = %d, want 8", len(versions))
	}
	for i, h := range hashes {
		if versions[i].hash != h || versions[i].version != 0 {
			t.Fatalf("version[%d] = {%08x,%d}, want {%08x,0}", i, versions[i].hash, versions[i].version, h)
		}
	}
}

// buildTestRequestBatch builds a synthetic client ConnectionRequest batch:
// versions list with ConnectionRequest at index 0 and ConnectionApproved
// at index 1 (plus a decoy), config hash zeros, connection data payload.
func buildTestRequestBatch(t *testing.T) []byte {
	t.Helper()
	versions := []msgVersion{
		{hash: hashConnectionRequest, version: 0},
		{hash: hashConnectionApproved, version: 0},
		{hash: xxHash32([]byte("Unity.Netcode.TimeSyncMessage"), 0), version: 0},
	}
	var payload bitWriter
	payload.writeInt32BP(int32(len(versions)))
	for _, mv := range versions {
		var hb [4]byte
		binary.LittleEndian.PutUint32(hb[:], mv.hash)
		payload.buf = append(payload.buf, hb[:]...)
		payload.writeInt32BP(mv.version)
	}
	payload.buf = append(payload.buf, make([]byte, 8)...) // config hash
	data := []byte("fake-connection-data")
	payload.writeUint32BP(uint32(len(data)))
	payload.buf = append(payload.buf, data...)

	var msg bitWriter
	msg.writeUint32BP(0) // ConnectionRequest index in client's list
	msg.writeUint32BP(uint32(len(payload.buf)))
	msg.buf = append(msg.buf, payload.buf...)

	batch := make([]byte, mlapiBatchHeaderLen+len(msg.buf))
	binary.LittleEndian.PutUint16(batch[0:], mlapiBatchMagic)
	binary.LittleEndian.PutUint32(batch[4:], uint32(len(batch)))
	binary.LittleEndian.PutUint64(batch[8:], xxHash64(msg.buf, 0))
	binary.LittleEndian.PutUint16(batch[16:], 1)
	copy(batch[mlapiBatchHeaderLen:], msg.buf)
	return batch
}

// sendRequestFragmented sends an MLAPI batch as two LiteNetLib fragments.
func sendBatchFragmented(t *testing.T, conn *net.UDPConn, batch []byte) {
	t.Helper()
	half := len(batch) / 2
	parts := [][]byte{batch[:half], batch[half:]}
	for i, part := range parts {
		pkt := make([]byte, 0, 10+len(part)+1)
		hdr := make([]byte, 10)
		hdr[0] = tachyonPropChanneled | 0x80
		binary.LittleEndian.PutUint16(hdr[1:], uint16(i))
		hdr[3] = 0
		binary.LittleEndian.PutUint16(hdr[4:], 7)
		binary.LittleEndian.PutUint16(hdr[6:], uint16(i))
		binary.LittleEndian.PutUint16(hdr[8:], uint16(len(parts)))
		pkt = append(pkt, hdr...)
		pkt = append(pkt, part...)
		pkt = append(pkt, tachyonPlaintextTrailer)
		if _, err := conn.Write(pkt); err != nil {
			t.Fatalf("write fragment %d: %v", i, err)
		}
	}
}

// readChanneledBatch reads packets until a Channeled (prop 1) packet
// arrives and returns its batch payload (trailer stripped).
func readChanneledBatch(t *testing.T, conn *net.UDPConn) []byte {
	t.Helper()
	buf := make([]byte, 8192)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("read channeled: %v", err)
		}
		pkt := buf[:n]
		if len(pkt) < 5 || pkt[len(pkt)-1] != tachyonPlaintextTrailer {
			continue
		}
		if pkt[0]&0x1F != tachyonPropChanneled {
			continue // ack
		}
		if pkt[0]&0x80 != 0 {
			t.Fatalf("unexpected fragmented packet in test (len=%d)", n)
		}
		return append([]byte(nil), pkt[4:len(pkt)-1]...)
	}
	t.Fatal("timeout waiting for channeled batch")
	return nil
}

func tachyonHandshakeApprove(t *testing.T, conn *net.UDPConn) {
	t.Helper()
	syn, _ := hexDecode("050d0000000ade21a75d5edf080000000010020013bf7f0000010000000000000000010011")
	if _, err := conn.Write(syn); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8192)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(buf); err != nil {
		t.Fatalf("read synack: %v", err)
	}
	sendBatchFragmented(t, conn, buildTestRequestBatch(t))
	_ = readChanneledBatch(t, conn) // approved
}

func TestNetcodeRelayBetweenApprovedPeers(t *testing.T) {
	srv := startVoiceTestServer(t)

	alice := voiceDial(t, srv.addr)
	bob := voiceDial(t, srv.addr)
	tachyonHandshakeApprove(t, alice)
	tachyonHandshakeApprove(t, bob)

	// Alice sends a NamedMessage (typeIdx 3 in the test version list is
	// out of range for our 3-entry list... use typeIdx 2 = TimeSync slot
	// as a stand-in "any post-approval message").
	payload := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22}
	batch := buildBatch([]mlapiMessage{{typeIdx: 2, payload: payload}})
	sendBatchFragmented(t, alice, batch)

	// Bob must receive the relayed batch with identical payload.
	got := readChanneledBatch(t, bob)
	if len(got) < mlapiBatchHeaderLen {
		t.Fatalf("relayed batch too short: %d", len(got))
	}
	r := newBitReader(got[mlapiBatchHeaderLen:])
	idx := int(r.readUint32BP())
	size := int(r.readUint32BP())
	if idx != 2 {
		t.Fatalf("relayed typeIdx = %d, want 2", idx)
	}
	if size != len(payload) || string(got[mlapiBatchHeaderLen+r.pos:mlapiBatchHeaderLen+r.pos+size]) != string(payload) {
		t.Fatalf("relayed payload mismatch (size=%d)", size)
	}
	// Alice must not receive her own relayed message (drain acks first).
	drain := make([]byte, 4096)
	for {
		_ = alice.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := alice.Read(drain); err != nil {
			break
		}
	}
	voiceExpectNone(t, alice, "sender must not receive own relayed message")
}

func TestNetcodeApprovesConnectionRequest(t *testing.T) {
	srv := startVoiceTestServer(t)
	conn := voiceDial(t, srv.addr)

	// LiteNetLib handshake first (captured Syn).
	syn, _ := hexDecode("050d0000000ade21a75d5edf080000000010020013bf7f0000010000000000000000010011")
	if _, err := conn.Write(syn); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 8192)
	if _, err := conn.Read(buf); err != nil {
		t.Fatalf("read synack: %v", err)
	}

	batch := buildTestRequestBatch(t)
	// Send as two LiteNetLib fragments (fragId 7), channel 0, seq 0 and 1.
	half := len(batch) / 2
	parts := [][]byte{batch[:half], batch[half:]}
	for i, part := range parts {
		pkt := make([]byte, 0, 10+len(part)+1)
		hdr := make([]byte, 10)
		hdr[0] = tachyonPropChanneled | 0x80 // fragmented
		binary.LittleEndian.PutUint16(hdr[1:], uint16(i))
		hdr[3] = 0 // channel
		binary.LittleEndian.PutUint16(hdr[4:], 7)
		binary.LittleEndian.PutUint16(hdr[6:], uint16(i))
		binary.LittleEndian.PutUint16(hdr[8:], uint16(len(parts)))
		pkt = append(pkt, hdr...)
		pkt = append(pkt, part...)
		pkt = append(pkt, tachyonPlaintextTrailer)
		if _, err := conn.Write(pkt); err != nil {
			t.Fatalf("write fragment %d: %v", i, err)
		}
	}

	// Read until we see the Approved channeled packet (acks arrive too).
	var approved []byte
	deadline := time.Now().Add(3 * time.Second)
	for approved == nil && time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("read approved: %v", err)
		}
		pkt := buf[:n]
		if len(pkt) < 5 || pkt[len(pkt)-1] != tachyonPlaintextTrailer {
			continue
		}
		if pkt[0]&0x1F != tachyonPropChanneled {
			continue // ack
		}
		approved = append([]byte(nil), pkt...)
	}
	if approved == nil {
		t.Fatal("no approved packet received")
	}

	body := approved[4 : len(approved)-1] // strip LiteNetLib header + trailer
	if len(body) < mlapiBatchHeaderLen {
		t.Fatalf("approved batch too short: %d", len(body))
	}
	if binary.LittleEndian.Uint16(body[0:]) != mlapiBatchMagic {
		t.Fatalf("bad batch magic %x", body[:2])
	}
	if int(binary.LittleEndian.Uint32(body[4:])) != len(body) {
		t.Fatalf("batch size field mismatch")
	}
	payload := body[mlapiBatchHeaderLen:]
	if xxHash64(payload, 0) != binary.LittleEndian.Uint64(body[8:]) {
		t.Fatal("approved batch hash mismatch")
	}
	r := newBitReader(payload)
	typeIdx := r.readUint32BP()
	size := int(r.readUint32BP())
	if typeIdx != 1 {
		t.Fatalf("approved type index = %d, want 1", typeIdx)
	}
	msgPayload := payload[r.pos : r.pos+size]
	mr := newBitReader(msgPayload)
	count := mr.readInt32BP()
	if count != 3 {
		t.Fatalf("echoed versions count = %d, want 3", count)
	}
	wantHashes := []uint32{hashConnectionRequest, hashConnectionApproved, xxHash32([]byte("Unity.Netcode.TimeSyncMessage"), 0)}
	for i := 0; i < 3; i++ {
		if mr.pos+4 > len(msgPayload) {
			t.Fatalf("echoed version %d: hash truncated", i)
		}
		if got := binary.LittleEndian.Uint32(msgPayload[mr.pos:]); got != wantHashes[i] {
			t.Fatalf("echoed version %d hash = %08x, want %08x (fixed 4-byte LE)", i, got, wantHashes[i])
		}
		mr.pos += 4
		_ = mr.readInt32BP()
	}
	if owner := mr.readUint64BP(); owner != 1 {
		t.Fatalf("ownerClientId = %d, want 1", owner)
	}
	if tick := mr.readInt32BP(); tick != 0 {
		t.Fatalf("networkTick = %d, want 0", tick)
	}
	if s := mr.readUint32BP(); s != 0 {
		t.Fatalf("payload string len = %d, want 0 (empty)", s)
	}
	if !mr.ok {
		t.Fatal("approved payload parse failed")
	}
	// The OwnerClientId u64 must have consumed exactly its 1-byte form:
	// with the correct <<4 encoding the whole payload is consumed.
	if mr.pos != len(msgPayload) {
		t.Fatalf("approved payload trailing bytes: pos=%d len=%d", mr.pos, len(msgPayload))
	}
}

// buildTestRequestBatchN builds a ConnectionRequest batch whose version
// list has nVersions entries (Request, Approved, then decoys), making the
// echoed Approved reply large enough to require LiteNetLib fragmentation.
func buildTestRequestBatchN(t *testing.T, nVersions int) []byte {
	t.Helper()
	versions := make([]msgVersion, 0, nVersions)
	versions = append(versions, msgVersion{hash: hashConnectionRequest})
	versions = append(versions, msgVersion{hash: hashConnectionApproved})
	for i := 2; i < nVersions; i++ {
		versions = append(versions, msgVersion{hash: xxHash32([]byte(fmt.Sprintf("Unity.Netcode.DecoyMessage%d", i)), 0)})
	}
	var payload bitWriter
	payload.writeInt32BP(int32(len(versions)))
	for _, mv := range versions {
		var hb [4]byte
		binary.LittleEndian.PutUint32(hb[:], mv.hash)
		payload.buf = append(payload.buf, hb[:]...)
		payload.writeInt32BP(mv.version)
	}
	payload.buf = append(payload.buf, make([]byte, 8)...) // config hash
	data := []byte("fake-connection-data")
	payload.writeUint32BP(uint32(len(data)))
	payload.buf = append(payload.buf, data...)

	var msg bitWriter
	msg.writeUint32BP(0)
	msg.writeUint32BP(uint32(len(payload.buf)))
	msg.buf = append(msg.buf, payload.buf...)

	batch := make([]byte, mlapiBatchHeaderLen+len(msg.buf))
	binary.LittleEndian.PutUint16(batch[0:], mlapiBatchMagic)
	binary.LittleEndian.PutUint32(batch[4:], uint32(len(batch)))
	binary.LittleEndian.PutUint64(batch[8:], xxHash64(msg.buf, 0))
	binary.LittleEndian.PutUint16(batch[16:], 1)
	copy(batch[mlapiBatchHeaderLen:], msg.buf)
	return batch
}

func tachyonTestSyn(t *testing.T, conn interface {
	Write([]byte) (int, error)
	Read([]byte) (int, error)
	SetReadDeadline(time.Time) error
}) {
	t.Helper()
	syn, _ := hexDecode("050d0000000ade21a75d5edf080000000010020013bf7f0000010000000000000000010011")
	if _, err := conn.Write(syn); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 8192)
	if _, err := conn.Read(buf); err != nil {
		t.Fatalf("read synack: %v", err)
	}
}

func sendTestChanneled(t *testing.T, conn interface {
	Write([]byte) (int, error)
}, seq uint16, data []byte) {
	t.Helper()
	pkt := make([]byte, 0, 4+len(data)+1)
	hdr := make([]byte, 4)
	hdr[0] = tachyonPropChanneled
	binary.LittleEndian.PutUint16(hdr[1:], seq)
	pkt = append(pkt, hdr...)
	pkt = append(pkt, data...)
	pkt = append(pkt, tachyonPlaintextTrailer)
	if _, err := conn.Write(pkt); err != nil {
		t.Fatalf("write channeled: %v", err)
	}
}

// readApprovedBatch reads packets until one complete MLAPI batch (after
// LiteNetLib fragment reassembly) is collected; returns the batch and the
// raw packets that carried it.
func readApprovedBatch(t *testing.T, conn interface {
	Read([]byte) (int, error)
	SetReadDeadline(time.Time) error
}) ([]byte, [][]byte) {
	t.Helper()
	buf := make([]byte, 8192)
	var raw [][]byte
	parts := map[int][]byte{}
	total := -1
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("read approved: %v", err)
		}
		pkt := append([]byte(nil), buf[:n]...)
		if len(pkt) < 5 || pkt[len(pkt)-1] != tachyonPlaintextTrailer {
			continue
		}
		if pkt[0]&0x1F != tachyonPropChanneled {
			continue // ack
		}
		raw = append(raw, pkt)
		body := pkt[:len(pkt)-1]
		if body[0]&0x80 == 0 {
			return body[4:], raw
		}
		part := int(binary.LittleEndian.Uint16(body[6:]))
		total = int(binary.LittleEndian.Uint16(body[8:]))
		parts[part] = append([]byte(nil), body[10:]...)
		if len(parts) == total {
			var batch []byte
			for i := 0; i < total; i++ {
				batch = append(batch, parts[i]...)
			}
			return batch, raw
		}
	}
	t.Fatal("no complete approved batch received")
	return nil, nil
}

func TestNetcodeApprovedFragmentedForLargeVersionList(t *testing.T) {
	srv := startVoiceTestServer(t)
	conn := voiceDial(t, srv.addr)
	tachyonTestSyn(t, conn)

	batch := buildTestRequestBatchN(t, 400)
	sendTestChanneled(t, conn, 0, batch)

	body, raw := readApprovedBatch(t, conn)
	if len(raw) < 2 {
		t.Fatalf("expected fragmented approved (>1 packet), got %d", len(raw))
	}
	if binary.LittleEndian.Uint16(body[0:]) != mlapiBatchMagic {
		t.Fatalf("bad batch magic %x", body[:2])
	}
	if int(binary.LittleEndian.Uint32(body[4:])) != len(body) {
		t.Fatalf("batch size field mismatch: %d vs %d", binary.LittleEndian.Uint32(body[4:]), len(body))
	}
	payload := body[mlapiBatchHeaderLen:]
	if xxHash64(payload, 0) != binary.LittleEndian.Uint64(body[8:]) {
		t.Fatal("approved batch hash mismatch")
	}
	r := newBitReader(payload)
	if idx := r.readUint32BP(); idx != 1 {
		t.Fatalf("approved type index = %d, want 1", idx)
	}
	size := int(r.readUint32BP())
	mr := newBitReader(payload[r.pos : r.pos+size])
	if count := mr.readInt32BP(); count != 400 {
		t.Fatalf("echoed versions count = %d, want 400", count)
	}
	for i := 0; i < 400; i++ {
		mr.pos += 4 // fixed 4-byte LE hash
		_ = mr.readInt32BP()
	}
	if owner := mr.readUint64BP(); owner != 1 {
		t.Fatalf("ownerClientId = %d, want 1", owner)
	}
	if !mr.ok {
		t.Fatal("approved payload parse failed")
	}

	// Duplicate ConnectionRequest: cached Approved must be resent verbatim.
	sendTestChanneled(t, conn, 1, batch)
	_, raw2 := readApprovedBatch(t, conn)
	if len(raw2) != len(raw) {
		t.Fatalf("resent approved packet count = %d, want %d", len(raw2), len(raw))
	}
	for i := range raw {
		if string(raw2[i]) != string(raw[i]) {
			t.Fatalf("resent packet %d differs from cached approved packet", i)
		}
	}
}

// --- Dissonance layer tests ---

// dissTestVersions mirrors the real client's registration order:
// Approved=0, Request=1, DisconnectReason=2, NamedMessage=3, TimeSync=4.
func dissTestVersions() []msgVersion {
	return []msgVersion{
		{hash: hashConnectionApproved},
		{hash: hashConnectionRequest},
		{hash: xxHash32([]byte("Unity.Netcode.DisconnectReasonMessage"), 0)},
		{hash: hashNamedMessage},
		{hash: xxHash32([]byte("Unity.Netcode.TimeSyncMessage"), 0)},
	}
}

func approveDissPeer(t *testing.T, srv *voiceServer, conn interface {
	Write([]byte) (int, error)
	Read([]byte) (int, error)
	SetReadDeadline(time.Time) error
}) uint16 {
	t.Helper()
	tachyonTestSyn(t, conn)
	versions := dissTestVersions()
	var payload bitWriter
	payload.writeInt32BP(int32(len(versions)))
	for _, mv := range versions {
		var hb [4]byte
		binary.LittleEndian.PutUint32(hb[:], mv.hash)
		payload.buf = append(payload.buf, hb[:]...)
		payload.writeInt32BP(mv.version)
	}
	payload.buf = append(payload.buf, make([]byte, 8)...)
	payload.writeUint32BP(4)
	payload.buf = append(payload.buf, []byte("data")...)
	batch := buildBatch([]mlapiMessage{{typeIdx: 1, payload: payload.buf}})
	sendTestChanneled(t, conn, 0, batch)
	body, _ := readApprovedBatch(t, conn)
	r := newBitReader(body[mlapiBatchHeaderLen:])
	if idx := r.readUint32BP(); idx != 0 {
		t.Fatalf("approved typeIdx=%d want 0", idx)
	}
	return 1 // next client seq after the request packet (seq 0)
}

func sendDissNamed(t *testing.T, conn interface {
	Write([]byte) (int, error)
}, seq *uint16, dissPacket []byte) {
	t.Helper()
	var p dissWriter
	p.u16(namedDissonanceToServer)
	// Nfgo length prefix is fixed i32 LE, injected manually:
	payload := make([]byte, 0, 6+len(dissPacket))
	var hdr [6]byte
	binary.LittleEndian.PutUint16(hdr[0:], namedDissonanceToServer)
	binary.LittleEndian.PutUint32(hdr[2:], uint32(len(dissPacket)))
	payload = append(payload, hdr[:]...)
	payload = append(payload, dissPacket...)
	batch := buildBatch([]mlapiMessage{{typeIdx: 3, payload: payload}})
	sendTestChanneled(t, conn, *seq, batch)
	*seq++
	_ = p
}

// readDissPacket reads one MLAPI batch and returns its first message's
// Dissonance packet (validating NamedMessage hash=2 retagging).
func readDissPacket(t *testing.T, conn interface {
	Read([]byte) (int, error)
	SetReadDeadline(time.Time) error
}) (pktType byte, packet []byte) {
	t.Helper()
	body, _ := readApprovedBatch(t, conn)
	if binary.LittleEndian.Uint16(body[0:]) != mlapiBatchMagic {
		t.Fatalf("bad batch magic")
	}
	pl := body[mlapiBatchHeaderLen:]
	if xxHash64(pl, 0) != binary.LittleEndian.Uint64(body[8:]) {
		t.Fatal("batch hash mismatch")
	}
	r := newBitReader(pl)
	idx := r.readUint32BP()
	size := int(r.readUint32BP())
	if idx != 3 {
		t.Fatalf("MLAPI typeIdx=%d want 3 (NamedMessage)", idx)
	}
	msg := pl[r.pos : r.pos+size]
	if len(msg) < 6 || binary.LittleEndian.Uint16(msg[0:]) != namedDissonanceToClient {
		t.Fatalf("named hash=%x want 2 (DissonanceToClient), msg=%x", msg[:min(2, len(msg))], msg[:min(len(msg), 16)])
	}
	n := int(int32(binary.LittleEndian.Uint32(msg[2:])))
	if 6+n > len(msg) {
		t.Fatalf("nfgo len %d exceeds payload %d", n, len(msg))
	}
	packet = msg[6 : 6+n]
	if len(packet) < 3 || binary.BigEndian.Uint16(packet[0:]) != dissMagic {
		t.Fatalf("bad diss magic %x", packet[:min(len(packet), 8)])
	}
	return packet[2], packet
}

func dissCodecOpus() [9]byte {
	var c [9]byte
	c[0] = 1 // Opus
	binary.BigEndian.PutUint32(c[1:], 960)
	binary.BigEndian.PutUint32(c[5:], 48000)
	return c
}

func buildDissPacket(pktType byte, fill func(w *dissWriter)) []byte {
	var w dissWriter
	dissHeader(&w, pktType)
	fill(&w)
	return w.buf
}

func TestDissonanceHandshakeVoiceRelay(t *testing.T) {
	srv := startVoiceTestServer(t)
	connA := voiceDial(t, srv.addr)
	connB := voiceDial(t, srv.addr)
	seqA := approveDissPeer(t, srv, connA)
	seqB := approveDissPeer(t, srv, connB)

	// A: HandshakeRequest -> expect HandshakeResponse (id=1) + ClientState.
	sendDissNamed(t, connA, &seqA, buildDissPacket(dissHandshakeRequest, func(w *dissWriter) {
		w.codec(dissCodecOpus())
		w.str("Alice")
	}))
	typ, pkt := readDissPacket(t, connA)
	if typ != dissHandshakeResponse {
		t.Fatalf("A first packet type=%d want HandshakeResponse(5)", typ)
	}
	r := newDissReader(pkt[3:])
	session := r.u32()
	assignedA := r.u16()
	if session == 0 || assignedA != 1 {
		t.Fatalf("A assignment session=%08x id=%d want nonzero/1", session, assignedA)
	}
	typ, _ = readDissPacket(t, connA)
	if typ != dissClientState {
		t.Fatalf("A second packet type=%d want ClientState(1)", typ)
	}

	// B: HandshakeRequest -> id=2, state lists both players.
	sendDissNamed(t, connB, &seqB, buildDissPacket(dissHandshakeRequest, func(w *dissWriter) {
		w.codec(dissCodecOpus())
		w.str("Bob")
	}))
	typ, pkt = readDissPacket(t, connB)
	if typ != dissHandshakeResponse {
		t.Fatalf("B first packet type=%d want HandshakeResponse", typ)
	}
	r = newDissReader(pkt[3:])
	if s2 := r.u32(); s2 != session {
		t.Fatalf("B session=%08x want %08x (shared)", s2, session)
	}
	if idB := r.u16(); idB != 2 {
		t.Fatalf("B assigned id=%d want 2", idB)
	}
	typ, statePkt := readDissPacket(t, connB)
	if typ != dissClientState {
		t.Fatalf("B second packet type=%d want ClientState", typ)
	}
	sr := newDissReader(statePkt[3:])
	_ = sr.u32()
	_ = sr.u16() // recipient own id
	if count := sr.u16(); count != 2 {
		t.Fatalf("state playerCount=%d want 2", count)
	}
	names := map[string]uint16{}
	for i := 0; i < 2; i++ {
		nm := sr.str()
		names[nm] = sr.u16()
		_ = sr.codec()
	}
	if names["Alice"] != 1 || names["Bob"] != 2 {
		t.Fatalf("state players=%v want Alice=1 Bob=2", names)
	}
	// A gets a state broadcast mentioning Bob.
	typ, _ = readDissPacket(t, connA)
	if typ != dissClientState {
		t.Fatalf("A broadcast type=%d want ClientState", typ)
	}

	// A sends VoiceData (claimed sender 999 must be rewritten to Alice).
	opus := []byte("fake-opus-audio-bytes")
	voicePkt := buildDissPacket(dissVoiceData, func(w *dissWriter) {
		w.u32(session)
		w.u16(999) // claimed sender (must be ignored)
		w.u8(0x85) // descriptor|0x80
		w.u16(42)  // seq
		w.u16(1)   // channel count
		w.u16(7)   // channel id
		w.u16(0)   // channel field
		w.segment(opus)
	})
	sendDissNamed(t, connA, &seqA, voicePkt)

	typ, relay := readDissPacket(t, connB)
	if typ != dissServerRelayUnrel {
		t.Fatalf("B voice packet type=%d want ServerRelayUnreliable(8)", typ)
	}
	rr := newDissReader(relay[3:])
	if s := rr.u32(); s != session {
		t.Fatalf("relay session=%08x want %08x", s, session)
	}
	if sender := rr.str(); sender != "Alice" {
		t.Fatalf("relay sender=%q want Alice", sender)
	}
	if d := rr.u8(); d != 0x85 {
		t.Fatalf("relay descriptor=%02x want 85", d)
	}
	if seq := rr.u16(); seq != 42 {
		t.Fatalf("relay seq=%d want 42", seq)
	}
	if ch := rr.u16(); ch != 1 {
		t.Fatalf("relay chanCount=%d want 1", ch)
	}
	if id := rr.u16(); id != 7 {
		t.Fatalf("relay chanId=%d want 7", id)
	}
	_ = rr.u16()
	if got := rr.segment(); string(got) != string(opus) {
		t.Fatalf("relay opus=%q want %q", got, opus)
	}
	if !rr.ok {
		t.Fatal("relay parse incomplete")
	}

	// A must receive nothing for its own voice (LiteNetLib acks for its
	// own packets are fine and expected).
	expectNoChanneled(t, connA, 400*time.Millisecond)

	// Room grouping: A joins room1, B joins room2 -> voice blocked.
	// (DeltaChannelState packets are relayed to the other peer; consume
	// them.)
	sendDissNamed(t, connA, &seqA, buildDissPacket(dissDeltaChannelState, func(w *dissWriter) {
		w.u32(session)
		w.u8(1)
		w.u16(999)
		w.str("room1")
	}))
	if typ, _ := readDissPacket(t, connB); typ != dissDeltaChannelState {
		t.Fatalf("B delta relay type=%d want 9", typ)
	}
	sendDissNamed(t, connB, &seqB, buildDissPacket(dissDeltaChannelState, func(w *dissWriter) {
		w.u32(session)
		w.u8(1)
		w.u16(999)
		w.str("room2")
	}))
	if typ, _ := readDissPacket(t, connA); typ != dissDeltaChannelState {
		t.Fatalf("A delta relay type=%d want 9", typ)
	}
	sendDissNamed(t, connA, &seqA, voicePkt)
	expectNoChanneled(t, connB, 400*time.Millisecond)

	// B joins room1 too -> voice flows again.
	sendDissNamed(t, connB, &seqB, buildDissPacket(dissDeltaChannelState, func(w *dissWriter) {
		w.u32(session)
		w.u8(1)
		w.u16(2)
		w.str("room1")
	}))
	if typ, _ := readDissPacket(t, connA); typ != dissDeltaChannelState {
		t.Fatalf("A delta relay2 type=%d want 9", typ)
	}
	sendDissNamed(t, connA, &seqA, voicePkt)
	if typ, _ := readDissPacket(t, connB); typ != dissServerRelayUnrel {
		t.Fatalf("B voice after shared room type=%d want 8", typ)
	}
}

// expectNoChanneled fails if any LiteNetLib Channeled packet arrives
// within d (acks/pings are ignored).
func expectNoChanneled(t *testing.T, conn interface {
	Read([]byte) (int, error)
	SetReadDeadline(time.Time) error
}, d time.Duration) {
	t.Helper()
	buf := make([]byte, 8192)
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(d))
		n, err := conn.Read(buf)
		if err != nil {
			return // deadline = only acks/nothing arrived
		}
		if n >= 1 && buf[0]&0x1F == tachyonPropChanneled {
			t.Fatalf("unexpected channeled packet (%d bytes)", n)
		}
	}
}
