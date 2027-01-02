package main

// Dissonance voice protocol for the 2026 client (20260323.14). Ported from
// the MIT-licensed Tachyon server (src/voice_2026.cpp, Copyright (c) 2026
// djdevin). The 2026 client has a codec blob in its handshake and ClientState,
// builds its own roster state from listening-room deltas and expects error
// type 6 on a wrong session.

import (
	"bytes"
	"encoding/binary"
	"slices"
)

type voice2026State struct {
	name  string
	id    uint16
	codec []byte
	rooms []string
}

func voice2026Type(b []byte) (byte, bool) {
	if len(b) < 3 || len(b) > dissMaxPacket || b[0] != 0x8b || b[1] != 0xc7 {
		return 0, false
	}
	return b[2], true
}

func voice2026Session(b []byte) (uint32, bool) {
	if _, ok := voice2026Type(b); !ok || len(b) < 7 {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[3:]), true
}

func voice2026Header(t byte, session uint32) []byte {
	b := []byte{0x8b, 0xc7, t}
	return binary.BigEndian.AppendUint32(b, session)
}

func voice2026PutText(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)+1))
	return append(b, s...)
}

func voice2026ReadText(b []byte, p *int) (string, bool) {
	if *p+2 > len(b) {
		return "", false
	}
	n := int(binary.BigEndian.Uint16(b[*p:]))
	*p += 2
	if n == 0 {
		return "", false
	}
	n--
	if *p+n > len(b) {
		return "", false
	}
	s := string(b[*p : *p+n])
	*p += n
	return s, true
}

// voice2026Handshake parses a HandshakeRequest: codec(9) + name.
func voice2026Handshake(b []byte) (name string, codec []byte, ok bool) {
	t, ok := voice2026Type(b)
	if !ok || t != dissHandshakeRequest {
		return "", nil, false
	}
	p := 3
	if p+9 > len(b) {
		return "", nil, false
	}
	codec = append([]byte(nil), b[p:p+9]...)
	p += 9
	name, ok = voice2026ReadText(b, &p)
	if !ok || name == "" || p != len(b) {
		return "", nil, false
	}
	return name, codec, true
}

func voice2026ReadState(b []byte) (voice2026State, bool) {
	var st voice2026State
	t, ok := voice2026Type(b)
	if !ok || t != dissClientState {
		return st, false
	}
	if _, ok := voice2026Session(b); !ok {
		return st, false
	}
	p := 7
	st.name, ok = voice2026ReadText(b, &p)
	if !ok {
		return st, false
	}
	if p+2 > len(b) {
		return st, false
	}
	st.id = binary.BigEndian.Uint16(b[p:])
	p += 2
	if p+9 > len(b) {
		return st, false
	}
	st.codec = append([]byte(nil), b[p:p+9]...)
	p += 9
	if p+2 > len(b) {
		return st, false
	}
	n := int(binary.BigEndian.Uint16(b[p:]))
	p += 2
	if n > 256 {
		return st, false
	}
	for i := 0; i < n; i++ {
		room, ok := voice2026ReadText(b, &p)
		if !ok {
			return st, false
		}
		st.rooms = append(st.rooms, room)
	}
	if p != len(b) {
		return st, false
	}
	return st, true
}

func voice2026WriteState(session uint32, st voice2026State) []byte {
	b := voice2026Header(dissClientState, session)
	b = voice2026PutText(b, st.name)
	b = binary.BigEndian.AppendUint16(b, st.id)
	b = append(b, st.codec...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(st.rooms)))
	for _, room := range st.rooms {
		b = voice2026PutText(b, room)
	}
	return b
}

func voice2026Delta(b []byte, id uint16) (add bool, room string, ok bool) {
	t, ok := voice2026Type(b)
	if !ok || t != dissDeltaChannelState || len(b) < 12 || b[7] > 1 {
		return false, "", false
	}
	p := 8
	if p+2 > len(b) || binary.BigEndian.Uint16(b[p:]) != id {
		return false, "", false
	}
	p += 2
	room, ok = voice2026ReadText(b, &p)
	if !ok || p != len(b) {
		return false, "", false
	}
	return b[7] == 1, room, true
}

type voice2026Relay struct {
	recipients []uint16
	inner      []byte
	reliable   bool
}

func voice2026ReadRelay(b []byte, expectedSession uint32, id uint16) (voice2026Relay, bool) {
	var r voice2026Relay
	t, ok := voice2026Type(b)
	if !ok || (t != dissServerRelayReliable && t != dissServerRelayUnrel) {
		return r, false
	}
	session, ok := voice2026Session(b)
	if !ok || session != expectedSession || len(b) < 10 || b[7] > 64 {
		return r, false
	}
	p := 8
	for i := 0; i < int(b[7]); i++ {
		if p+2 > len(b) {
			return r, false
		}
		target := binary.BigEndian.Uint16(b[p:])
		p += 2
		if !slices.Contains(r.recipients, target) {
			r.recipients = append(r.recipients, target)
		}
	}
	if p+2 > len(b) {
		return r, false
	}
	length := int(binary.BigEndian.Uint16(b[p:]))
	p += 2
	if length != len(b)-p {
		return r, false
	}
	r.inner = append([]byte(nil), b[p:]...)
	it, ok := voice2026Type(r.inner)
	if !ok || (it != dissVoiceData && it != dissTextData) {
		return r, false
	}
	is, ok := voice2026Session(r.inner)
	if !ok || is != expectedSession {
		return r, false
	}
	off := 7
	if it == dissTextData {
		off = 8 // recipient-type byte precedes the sender id
	}
	if len(r.inner) < off+2 || binary.BigEndian.Uint16(r.inner[off:]) != id {
		return r, false
	}
	r.reliable = t == dissServerRelayReliable
	return r, true
}

// dissReceive2026 handles one Dissonance packet from an approved 2026 peer.
func (s *voiceServer) dissReceive2026(from *tachyonPeer, p []byte) {
	t, ok := voice2026Type(p)
	if !ok {
		return
	}
	if t == dissHandshakeRequest {
		name, codec, ok := voice2026Handshake(p)
		if !ok {
			return
		}
		if from.dissID != 0 && (from.voiceName != name || !bytes.Equal(from.voiceCodec, codec)) {
			return
		}
		from.voiceName = name
		from.voiceCodec = codec
		s.dissHandshake(from)
		for _, other := range s.dissRoommates(from) {
			if other.clientState != nil {
				s.dissSend(from, other.clientState, true)
			}
		}
		return
	}
	if from.dissID == 0 {
		return
	}
	session := s.dissSession(from.room)
	sess, ok := voice2026Session(p)
	if !ok {
		return
	}
	if sess != session {
		s.dissSend(from, voice2026Header(6, session), true) // ErrorWrongSession
		return
	}
	if s.tachyon.idOwner[from.dissID] != from {
		return
	}
	switch t {
	case dissClientState:
		st, ok := voice2026ReadState(p)
		if !ok || st.id != from.dissID || st.name != from.voiceName || !bytes.Equal(st.codec, from.voiceCodec) {
			return
		}
		from.clientState = append([]byte(nil), p...)
		for _, other := range s.dissRoommates(from) {
			s.dissSend(other, from.clientState, true)
		}
	case dissDeltaChannelState:
		add, room, ok := voice2026Delta(p, from.dissID)
		if !ok {
			return
		}
		st := voice2026State{name: from.voiceName, id: from.dissID, codec: from.voiceCodec}
		if from.clientState != nil {
			if last, ok := voice2026ReadState(from.clientState); ok {
				st = last
			}
		}
		rooms := make([]string, 0, len(st.rooms)+1)
		for _, r := range st.rooms {
			if r != room {
				rooms = append(rooms, r)
			}
		}
		if add {
			rooms = append(rooms, room)
		}
		if len(rooms) > 256 {
			return
		}
		st.name = from.voiceName
		st.id = from.dissID
		st.codec = from.voiceCodec
		st.rooms = rooms
		from.clientState = voice2026WriteState(session, st)
		for _, other := range s.dissRoommates(from) {
			s.dissSend(other, p, true)
		}
	case dissServerRelayReliable, dissServerRelayUnrel:
		r, ok := voice2026ReadRelay(p, session, from.dissID)
		if !ok {
			return
		}
		for _, id := range r.recipients {
			to := s.tachyon.idOwner[id]
			if to == nil || to == from || to.room != from.room {
				continue
			}
			s.dissSend(to, r.inner, r.reliable)
		}
	}
}
