package main

// 2026 Tachyon gameplay and voice glue: NamedMessage dispatch for kinds 1
// (Dissonance), 3 (proxied room events) and 5 (room operations), approval
// room scoping, and batching of the join replay. Ported from the
// MIT-licensed Tachyon server (src/game_dispatch.cpp, Copyright (c) 2026
// djdevin).

import (
	"encoding/binary"
	"fmt"
)

const gameReplayBatchBytes = 1300

type gameReplay struct {
	msgs  []mlapiMessage
	bytes int
}

// tachyonNamed2026 handles one NamedMessage from an approved 2026 client.
// msg starts with the u16 named kind, followed by that kind's framing.
func (s *voiceServer) tachyonNamed2026(peer *tachyonPeer, msg []byte, reliable bool) {
	if len(msg) < 2 || len(msg) > rrMaxRoomMessage+2 {
		return
	}
	kind := binary.LittleEndian.Uint16(msg)
	body := msg[2:]
	switch kind {
	case 1:
		s.gameNamedVoice(peer, msg, body)
	case 3:
		if !peer.gameJoined || s.tachyon.game == nil {
			return
		}
		ev, err := rrReadEvent(body)
		if err != nil {
			if s.cfg.LogPackets {
				fmt.Printf("[game] peer %d bad event: %v\n", peer.peerID, err)
			}
			return
		}
		if _, err := s.tachyon.game.event(peer.clientID, ev, reliable); err != nil && s.cfg.LogPackets {
			fmt.Printf("[game] peer %d event rejected: %v\n", peer.peerID, err)
		}
	case 5:
		s.gameNamedOp(peer, body)
	}
}

func (s *voiceServer) gameNamedVoice(peer *tachyonPeer, msg, body []byte) {
	if len(body) < 4 {
		return
	}
	n := int(int32(binary.LittleEndian.Uint32(body)))
	if n < 3 || n > dissMaxPacket || n != len(body)-4 {
		return
	}
	packet := body[4:]
	if !peer.gameJoined {
		// Hold a voice handshake sent before the room join completes; the
		// client sends the join right after approval.
		if typ, ok := voice2026Type(packet); ok && typ == dissHandshakeRequest {
			peer.pendingVoice = append([]byte(nil), msg...)
		}
		return
	}
	s.dissReceive2026(peer, packet)
}

func (s *voiceServer) gameNamedOp(peer *tachyonPeer, body []byte) {
	if len(body) == 0 || s.tachyon.game == nil {
		return
	}
	switch body[0] {
	case 100: // join
		if peer.gameJoined || len(body) < 6 {
			return
		}
		player, err := rrReadJoin(body, peer.clientID, peer.account)
		if err != nil {
			if s.cfg.LogPackets {
				fmt.Printf("[game] peer %d bad join: %v\n", peer.peerID, err)
			}
			return
		}
		// Re-resolve every join; approval's instance can be stale after a room switch.
		room := s.tachyon.lookupRoom(peer.account)
		if room <= 0 {
			s.tachyonKick(peer, "no room")
			return
		}
		peer.room = room
		peer.replay = &gameReplay{}
		if err := s.tachyon.game.join(room, *player, true); err != nil {
			peer.replay = nil
			if s.cfg.LogPackets {
				fmt.Printf("[game] peer %d join failed: %v\n", peer.peerID, err)
			}
			s.tachyonKick(peer, "join failed")
			return
		}
		s.flushGameReplay(peer)
		peer.replay = nil
		peer.gameJoined = true
		fmt.Printf("[game] peer %d account=%q joined room=%d\n", peer.peerID, peer.account, room)
		if held := peer.pendingVoice; held != nil {
			peer.pendingVoice = nil
			s.tachyonNamed2026(peer, held, true)
		}
	case 102, 103: // room or player properties
		if !peer.gameJoined {
			return
		}
		if _, err := s.tachyon.game.properties(peer.clientID, body); err != nil && s.cfg.LogPackets {
			fmt.Printf("[game] peer %d properties rejected: %v\n", peer.peerID, err)
		}
	case 106: // leave
		s.gameLeave(peer)
		s.dissRemove(peer)
		peer.dissID = 0
		peer.clientState = nil
		peer.voiceName = ""
		peer.voiceCodec = nil
		peer.pendingVoice = nil
	}
}

// gameLeave removes a peer from its room, if joined.
func (s *voiceServer) gameLeave(peer *tachyonPeer) {
	if s.tachyon.game != nil && peer.gameJoined {
		s.tachyon.game.leave(peer.clientID)
	}
	peer.gameJoined = false
	peer.pendingVoice = nil
	peer.replay = nil
}

// gameSendTo delivers one named-message body to a client from the room relay.
func (s *voiceServer) gameSendTo(clientID uint64, payload []byte, reliable bool) {
	var peer *tachyonPeer
	for _, p := range s.tachyon.peers {
		if p.clientID == clientID && p.approved {
			peer = p
			break
		}
	}
	if peer == nil {
		return
	}
	if reliable && peer.replay != nil {
		idx := versionIndexOf(peer.msgVersions, hashNamedMessage)
		if idx < 0 {
			return
		}
		if len(peer.replay.msgs) > 0 && peer.replay.bytes+len(payload)+8 > gameReplayBatchBytes {
			s.flushGameReplay(peer)
		}
		peer.replay.msgs = append(peer.replay.msgs, mlapiMessage{typeIdx: idx, payload: append([]byte(nil), payload...)})
		peer.replay.bytes += len(payload) + 8
		return
	}
	if reliable || len(payload) > 900 {
		s.sendMessage(peer, hashNamedMessage, payload, true)
		return
	}
	s.sendMessage(peer, hashNamedMessage, payload, false)
}

func (s *voiceServer) flushGameReplay(peer *tachyonPeer) {
	if peer.replay == nil || len(peer.replay.msgs) == 0 {
		return
	}
	batch := buildBatch(peer.replay.msgs)
	peer.replay.msgs = nil
	peer.replay.bytes = 0
	s.tachyonSendReliable(peer, batch)
}
