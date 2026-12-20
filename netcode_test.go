package main

import (
	"encoding/binary"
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
		payload.writeUint32BP(mv.hash)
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
	for i := 0; i < 3; i++ {
		_ = mr.readUint32BP()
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
}
