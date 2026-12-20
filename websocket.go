package main

// Minimal RFC 6455 websocket server (stdlib only): handshake, text/binary
// frames, fragmentation reassembly, ping->pong, close. Enough for the
// SignalR hub used by /notify.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type WSConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func UpgradeWS(w http.ResponseWriter, r *http.Request) (*WSConn, error) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking unsupported", 500)
		return nil, fmt.Errorf("hijack unsupported")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "bad handshake", 400)
		return nil, fmt.Errorf("missing key")
	}
	h := sha1.New()
	h.Write([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(h.Sum(nil))
	conn, bufrw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	b.WriteString("Upgrade: websocket\r\n")
	b.WriteString("Connection: Upgrade\r\n")
	b.WriteString("Sec-WebSocket-Accept: " + accept + "\r\n")
	// Echo subprotocol if client asked for one (SignalR uses plain ws).
	if proto := r.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
		first := strings.Split(proto, ",")[0]
		b.WriteString("Sec-WebSocket-Protocol: " + strings.TrimSpace(first) + "\r\n")
	}
	b.WriteString("\r\n")
	if _, err := bufrw.WriteString(b.String()); err != nil {
		conn.Close()
		return nil, err
	}
	if err := bufrw.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	return &WSConn{conn: conn, br: bufrw.Reader}, nil
}

func (c *WSConn) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	var hdr []byte
	hdr = append(hdr, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	if _, err := c.conn.Write(hdr); err != nil {
		return err
	}
	if n > 0 {
		_, err := c.conn.Write(payload)
		return err
	}
	return nil
}

// SendText sends one unfragmented text frame.
func (c *WSConn) SendText(s string) error { return c.writeFrame(0x1, []byte(s)) }

func (c *WSConn) SendClose() error { return c.writeFrame(0x8, nil) }

// SendCloseCode sends a close frame with a status code (e.g. 1002, 4401).
func (c *WSConn) SendCloseCode(code int) error {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], uint16(code))
	return c.writeFrame(0x8, b[:])
}

func (c *WSConn) Close() error { return c.conn.Close() }

// ReadMessage returns (opcode, payload) for a complete data message,
// reassembling fragments and answering pings automatically.
// Returns error on close/EOF. opcode is 0x1 text or 0x2 binary.
func (c *WSConn) ReadMessage() (byte, []byte, error) {
	var assembled []byte
	var msgOp byte
	fragmented := false
	for {
		op, payload, fin, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch op {
		case 0x8: // close
			_ = c.SendClose()
			return op, payload, fmt.Errorf("websocket closed")
		case 0x9: // ping
			_ = c.writeFrame(0xA, payload)
			continue
		case 0xA: // pong
			continue
		case 0x0: // continuation
			if !fragmented {
				return 0, nil, fmt.Errorf("unexpected continuation")
			}
			assembled = append(assembled, payload...)
			if fin {
				return msgOp, assembled, nil
			}
		case 0x1, 0x2:
			if fin {
				return op, payload, nil
			}
			fragmented = true
			msgOp = op
			assembled = append(assembled, payload...)
		default:
			return 0, nil, fmt.Errorf("unknown opcode %d", op)
		}
	}
}

func (c *WSConn) readFrame() (byte, []byte, bool, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return 0, nil, false, err
	}
	fin := hdr[0]&0x80 != 0
	op := hdr[0] & 0x0f
	masked := hdr[1]&0x80 != 0
	length := uint64(hdr[1] & 0x7f)
	if length == 126 {
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return 0, nil, false, err
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	} else if length == 127 {
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return 0, nil, false, err
		}
		length = binary.BigEndian.Uint64(b[:])
	}
	if length > 64<<20 {
		return 0, nil, false, fmt.Errorf("frame too large")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, mask[:]); err != nil {
			return 0, nil, false, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return 0, nil, false, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return op, payload, fin, nil
}

// SetDeadline sets a read/write deadline in seconds from now (0 clears).
func (c *WSConn) SetDeadline(sec int) {
	if sec <= 0 {
		_ = c.conn.SetDeadline(time.Time{})
	} else {
		_ = c.conn.SetDeadline(time.Now().Add(time.Duration(sec) * time.Second))
	}
}
