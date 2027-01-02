package main

// Dissonance server role for the 2025 client, after the MIT-licensed Tachyon
// server (Copyright (c) 2026 djdevin). It rides in an NGO NamedMessage:
//
//	[kind u16 LE][length i32 LE][magic u16 BE 0x8BC7][type u8][fields, BE]
//
// The server assigns ids, shares ClientState within a room instance and
// unwraps ServerRelay so the SENDER chooses who hears it. It never decodes audio.

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
)

const (
	namedDissonanceToServer = 1
	namedDissonanceToClient = 2
)

var (
	hashNamedMessage = xxHash32([]byte("Unity.Netcode.NamedMessage"), 0)
	hashTimeSync     = xxHash32([]byte("Unity.Netcode.TimeSyncMessage"), 0)
)

const (
	dissClientState         = 1
	dissVoiceData           = 2
	dissTextData            = 3
	dissHandshakeRequest    = 4
	dissHandshakeResponse   = 5
	dissServerRelayReliable = 7
	dissServerRelayUnrel    = 8
	dissDeltaChannelState   = 9
	dissRemoveClient        = 10

	dissMagic     = 0x8BC7
	dissMaxPacket = 16384
)

func dissPacket(kind byte, session uint32) []byte {
	b := binary.BigEndian.AppendUint16(nil, dissMagic)
	return binary.BigEndian.AppendUint32(append(b, kind), session)
}

func (s *voiceServer) dissSession(room int) uint32 {
	id := s.tachyon.sessions[room]
	for id == 0 {
		var b [4]byte
		_, _ = rand.Read(b[:])
		id = binary.BigEndian.Uint32(b[:])
		s.tachyon.sessions[room] = id
	}
	return id
}

func (s *voiceServer) dissSend(to *tachyonPeer, packet []byte, reliable bool) {
	msg := binary.LittleEndian.AppendUint16(nil, namedDissonanceToClient)
	msg = binary.LittleEndian.AppendUint32(msg, uint32(len(packet)))
	s.sendMessage(to, hashNamedMessage, append(msg, packet...), reliable)
}

// dissRoommates lists the other handshaken peers in the same room instance.
func (s *voiceServer) dissRoommates(peer *tachyonPeer) []*tachyonPeer {
	var out []*tachyonPeer
	for _, p := range s.tachyon.peers {
		if p != peer && p.dissID != 0 && p.room == peer.room {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *tachyonPeer) int { return int(a.dissID) - int(b.dissID) })
	return out
}

func (s *voiceServer) dissReceive(from *tachyonPeer, msg []byte) {
	if len(msg) < 6 || binary.LittleEndian.Uint16(msg) != namedDissonanceToServer {
		return
	}
	n := int(binary.LittleEndian.Uint32(msg[2:]))
	if n < 3 || n > dissMaxPacket || n > len(msg)-6 {
		return
	}
	p := msg[6 : 6+n]
	if binary.BigEndian.Uint16(p) != dissMagic {
		return
	}
	if from.v2026 {
		s.dissReceive2026(from, p)
		return
	}
	if p[2] == dissHandshakeRequest {
		s.dissHandshake(from)
		return
	}
	// Everything else needs a handshake and this room's session.
	if from.dissID == 0 || len(p) < 7 || binary.BigEndian.Uint32(p[3:]) != s.dissSession(from.room) {
		return
	}
	switch p[2] {
	case dissClientState:
		// name is u16 (byteCount+1) + bytes, then the player id.
		if len(p) < 9 {
			return
		}
		at := 9 + max(int(binary.BigEndian.Uint16(p[7:]))-1, 0)
		if len(p) < at+2 || binary.BigEndian.Uint16(p[at:]) != from.dissID {
			return // can't claim someone else's id
		}
		from.clientState = append([]byte(nil), p...)
		for _, other := range s.dissRoommates(from) {
			s.dissSend(other, from.clientState, true)
			if other.clientState != nil {
				s.dissSend(from, other.clientState, true)
			}
		}
	case dissServerRelayReliable, dissServerRelayUnrel:
		s.dissRelay(from, p)
	case dissDeltaChannelState:
		if len(p) >= 10 && binary.BigEndian.Uint16(p[8:]) == from.dissID {
			for _, other := range s.dissRoommates(from) {
				s.dissSend(other, p, true)
			}
		}
	}
}

func (s *voiceServer) dissHandshake(from *tachyonPeer) {
	st := &s.tachyon
	if from.dissID == 0 {
		if from.account != "" {
			from.dissID = st.idByAccount[from.account]
		}
		if from.dissID == 0 {
			// Ids wrap; skip any a connected peer still holds.
			for st.nextDissID++; st.nextDissID == 0 || st.idOwner[st.nextDissID] != nil; st.nextDissID++ {
				if st.nextDissID == 0 {
					clear(st.idByAccount)
				}
			}
			from.dissID = st.nextDissID
			if from.account != "" {
				st.idByAccount[from.account] = from.dissID
			}
		}
		st.idOwner[from.dissID] = from
	}
	resp := dissPacket(dissHandshakeResponse, s.dissSession(from.room))
	resp = binary.BigEndian.AppendUint16(resp, from.dissID)
	resp = append(resp, 0, 0, 0, 0, 0, 0) // empty client, room and listener lists
	s.dissSend(from, resp, true)
	fmt.Printf("[diss] peer %d account=%q id=%d room=%d\n", from.peerID, from.account, from.dissID, from.room)
}

// ServerRelay: session, count u8, ids, length u16, inner VoiceData/TextData.
// Only the inner packet is delivered.
func (s *voiceServer) dissRelay(from *tachyonPeer, p []byte) {
	if len(p) < 8 {
		return
	}
	count, at := int(p[7]), 8
	if count > 64 || len(p) < at+count*2+2 {
		return
	}
	var ids []uint16
	for i := 0; i < count; i++ {
		if id := binary.BigEndian.Uint16(p[at:]); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		at += 2
	}
	size := int(binary.BigEndian.Uint16(p[at:]))
	inner := p[at+2:]
	if size != len(inner) || size < 9 || binary.BigEndian.Uint16(inner) != dissMagic ||
		binary.BigEndian.Uint32(inner[3:]) != s.dissSession(from.room) {
		return
	}
	sender := 7
	switch inner[2] {
	case dissVoiceData:
	case dissTextData:
		sender = 8 // recipient-type byte precedes the sender id
	default:
		return
	}
	if len(inner) < sender+2 || binary.BigEndian.Uint16(inner[sender:]) != from.dissID {
		return // forged sender
	}
	for _, id := range ids {
		if to := s.tachyon.idOwner[id]; to != nil && to != from && to.room == from.room {
			s.dissSend(to, inner, p[2] == dissServerRelayReliable)
		}
	}
}

// dissRemove tells the room a player left, unless a newer connection has
// already taken over the id in that same room.
func (s *voiceServer) dissRemove(peer *tachyonPeer) {
	if peer.dissID == 0 {
		return
	}
	if owner := s.tachyon.idOwner[peer.dissID]; owner == peer {
		delete(s.tachyon.idOwner, peer.dissID)
	} else if owner != nil && owner.room == peer.room {
		return
	}
	pkt := binary.BigEndian.AppendUint16(dissPacket(dissRemoveClient, s.dissSession(peer.room)), peer.dissID)
	for _, other := range s.dissRoommates(peer) {
		s.dissSend(other, pkt, true)
	}
}
