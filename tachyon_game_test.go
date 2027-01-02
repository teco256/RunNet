package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"testing"
	"time"
)

func gameTestText(s string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(s)))
	for i := 0; i < len(s); i++ {
		b = append(b, s[i], 0)
	}
	return b
}

func gameTestConnect2026(t *testing.T, srv *voiceServer, key *rsa.PrivateKey, account, name string) (*testClient, uint64) {
	t.Helper()
	c := &testClient{t: t, conn: voiceDial(t, srv.addr)}
	syn, _ := hexDecode("050d0000000ade21a75d5edf080000000010020013bf7f0000010000000000000000010011")
	c.conn.Write(syn)
	token := EncodeJWT(Obj{"sub": account, "exp": time.Now().Unix() + 3600})
	jsonText, _, _ := test2026HandshakeJSON(t, key, account, token)
	var w bitWriter
	w.writeInt32BP(int32(len(testHashes)))
	for _, h := range testHashes {
		w.buf = binary.LittleEndian.AppendUint32(w.buf, h)
		w.writeInt32BP(0)
	}
	w.buf = append(w.buf, make([]byte, 8)...)
	w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(len(jsonText)))
	w.buf = append(w.buf, jsonText...)
	c.reliable(buildBatch([]mlapiMessage{{typeIdx: 1, payload: w.buf}}))
	approved := c.next(2 * time.Second)
	if approved == nil {
		t.Fatal("not approved")
	}
	r := newBitReader(approved[versionHeaderLen(approved):])
	owner := r.readUint64BP()

	join := []byte{5, 0, 100}
	join = append(join, gameTestText(name)...)
	join = append(join, gameTestText("PC")...)
	c.reliable(buildBatch([]mlapiMessage{{typeIdx: 3, payload: join}}))
	return c, owner
}

func (c *testClient) nextAll(timeout time.Duration) [][]byte {
	c.t.Helper()
	buf := make([]byte, 8192)
	c.conn.SetReadDeadline(time.Now().Add(timeout))
	for {
		n, err := c.conn.Read(buf)
		if err != nil {
			return nil
		}
		p := buf[:n-1]
		var batch []byte
		switch p[0] & 0x1F {
		case tachyonPropChanneled:
			ack := make([]byte, 13)
			ack[0], ack[3] = tachyonPropAck, p[3]
			seq := binary.LittleEndian.Uint16(p[1:])
			ack[4+seq%64/8] |= 1 << (seq % 8)
			c.write(ack)
			batch = p[4:]
		case tachyonPropUnreliable:
			batch = p[1:]
		default:
			continue
		}
		msgs, ok := parseBatch(batch)
		if !ok {
			c.t.Fatal("bad batch from server")
		}
		var out [][]byte
		for _, m := range msgs {
			if m.typeIdx == 4 {
				continue
			}
			out = append(out, append([]byte(nil), m.payload...))
		}
		if len(out) > 0 {
			return out
		}
	}
}

func namedToServer(kind uint16, body []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, kind)
	return append(b, body...)
}

func sendNamed(t *testing.T, c *testClient, msg []byte) {
	t.Helper()
	c.reliable(buildBatch([]mlapiMessage{{typeIdx: 3, payload: msg}}))
}

func TestTachyon2026GameplayRelay(t *testing.T) {
	oldKeys := voiceKeys
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	voiceKeys = key
	defer func() { voiceKeys = oldKeys }()

	srv := startVoiceTestServer(t)
	srv.tachyonMu.Lock()
	srv.tachyon.lookupRoom = func(a string) int { return 77 }
	srv.tachyonMu.Unlock()

	a, aid := gameTestConnect2026(t, srv, key, "42", "Alice")
	aMsgs := a.nextAll(2 * time.Second)
	if len(aMsgs) == 0 || len(aMsgs[0]) < 17 || binary.LittleEndian.Uint16(aMsgs[0]) != 6 ||
		aMsgs[0][2] != 101 || binary.LittleEndian.Uint64(aMsgs[0][5:]) != aid {
		t.Fatalf("bad Alice join response: %x", aMsgs)
	}

	// Room property update: {6,0,102,4, {52,1, key:"K", value:i32 7}}.
	if len(aMsgs[0]) < 5 || aMsgs[0][4] != 3 {
		t.Fatalf("expected no room props in join response: %x", aMsgs[0])
	}
	dict := []byte{52, 1, 0, 0, 0}
	dict = append(dict, 16, 1, 0, 0, 0, 'K', 0)
	dict = append(dict, 10, 7, 0, 0, 0)
	body := append([]byte{102, 4}, dict...)
	sendNamed(t, a, namedToServer(5, body))
	if got := a.nextAll(2 * time.Second); len(got) == 0 || !bytes.Equal(got[0], append([]byte{6, 0}, body...)) {
		t.Fatalf("room property broadcast = %x", got)
	}

	b, bid := gameTestConnect2026(t, srv, key, "43", "Bob")
	bMsgs := b.nextAll(2 * time.Second)
	if len(bMsgs) == 0 || len(bMsgs[0]) < 18 || binary.LittleEndian.Uint16(bMsgs[0]) != 6 ||
		bMsgs[0][2] != 101 || bMsgs[0][4] != 7 || binary.LittleEndian.Uint64(bMsgs[0][5:]) != aid ||
		binary.LittleEndian.Uint32(bMsgs[0][13:]) != 2 {
		t.Fatalf("bad Bob join response: %x", bMsgs)
	}
	if !bytes.Contains(bMsgs[0], gameTestText("Alice")) || !bytes.Contains(bMsgs[0], gameTestText("Bob")) ||
		!bytes.Contains(bMsgs[0], dict) {
		t.Fatalf("Bob join response missing roster or room props: %x", bMsgs[0])
	}
	if got := a.nextAll(2 * time.Second); len(got) == 0 || len(got[0]) < 15 ||
		binary.LittleEndian.Uint16(got[0]) != 6 || got[0][2] != 104 || !bytes.Contains(got[0], gameTestText("Bob")) {
		t.Fatalf("Alice did not get Bob join notice: %x", got)
	}

	// A cached actor event is relayed to the other member and replayed to late joiners.
	evBody := append([]byte{36, 2, 4, 0, 0}, []byte("payload")...)
	sendNamed(t, a, namedToServer(3, evBody))
	got := b.nextAll(2 * time.Second)
	wantForward := []byte{4, 0}
	wantForward = binary.LittleEndian.AppendUint32(wantForward, uint32(aid))
	wantForward = append(wantForward, 36)
	wantForward = binary.LittleEndian.AppendUint32(wantForward, 1)
	wantForward = append(wantForward, []byte("payload")...)
	if len(got) == 0 || !bytes.Equal(got[0], wantForward) {
		t.Fatalf("Bob event relay = %x, want %x", got, wantForward)
	}

	// Compare-and-set master handover from Alice to Bob.
	masterBody := []byte{102, 9}
	masterBody = binary.LittleEndian.AppendUint64(masterBody, bid)
	masterBody = binary.LittleEndian.AppendUint64(masterBody, aid)
	sendNamed(t, b, namedToServer(5, masterBody))
	wantMaster := []byte{6, 0, 102, 1}
	wantMaster = binary.LittleEndian.AppendUint64(wantMaster, bid)
	if got := a.nextAll(2 * time.Second); len(got) == 0 || !bytes.Equal(got[0], wantMaster) {
		t.Fatalf("Alice master announce = %x", got)
	}
	if got := b.nextAll(2 * time.Second); len(got) == 0 || !bytes.Equal(got[0], wantMaster) {
		t.Fatalf("Bob master announce = %x", got)
	}

	// Master Bob leaves; Alice becomes master and gets the handover after the leave notice.
	sendNamed(t, b, []byte{5, 0, 106})
	gotA := a.nextAll(2 * time.Second)
	wantLeft := []byte{6, 0, 105}
	wantLeft = binary.LittleEndian.AppendUint64(wantLeft, bid)
	wantLeft = append(wantLeft, 0)
	if len(gotA) < 1 || !bytes.Equal(gotA[0], wantLeft) {
		t.Fatalf("Alice leave notice = %x", gotA)
	}
	// The handover announcement is a separate reliable message.
	if len(gotA) < 2 {
		gotA = append(gotA, a.nextAll(2*time.Second)...)
	}
	wantA := []byte{6, 0, 102, 1}
	wantA = binary.LittleEndian.AppendUint64(wantA, aid)
	if len(gotA) < 2 || !bytes.Equal(gotA[1], wantA) {
		t.Fatalf("Alice master handover = %x", gotA)
	}

	// A late joiner gets the room snapshot, the cached event replay and SelfJoin control.
	c, cid := gameTestConnect2026(t, srv, key, "44", "Carol")
	cMsgs := c.nextAll(2 * time.Second)
	if len(cMsgs) != 3 {
		t.Fatalf("Carol replay = %x", cMsgs)
	}
	if binary.LittleEndian.Uint16(cMsgs[0]) != 6 || cMsgs[0][2] != 101 ||
		binary.LittleEndian.Uint64(cMsgs[0][5:]) != aid || binary.LittleEndian.Uint32(cMsgs[0][13:]) != 2 {
		t.Fatalf("Carol join response = %x", cMsgs[0])
	}
	if !bytes.Equal(cMsgs[1], wantForward) || !bytes.Equal(cMsgs[2], []byte{6, 0, 7}) {
		t.Fatalf("Carol replay order = %x", cMsgs)
	}
	if cid == bid || cid == aid {
		t.Fatalf("client ids reused: %d %d %d", aid, bid, cid)
	}
}
