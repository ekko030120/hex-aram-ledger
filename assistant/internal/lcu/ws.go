package lcu

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	// Soft cap for buffering a WS text/binary message in memory. Frames larger than this
	// (e.g. giant /lol-store or /lol-collections events on global OnJsonApiEvent) are
	// cleanly drained and skipped WITHOUT disconnecting the WebSocket.
	wsMaxBufferBytes = 16 << 20
	// Hard sanity cap to guard against corrupted 64-bit length headers.
	wsMaxDrainBytes = 256 << 20
)

// wsAllowedURITokens are fast byte-level URI prefilter tokens (without leading '/' so both
// "/lol-..." and "lol-..." match before calling json.Unmarshal).
var wsAllowedURITokens = [][]byte{
	[]byte("lol-lobby/v2/lobby"),
	[]byte("lol-gameflow/v1/gameflow-phase"),
	[]byte("lol-gameflow/v1/session"),
	[]byte("lol-champ-select/v1/session"),
	[]byte("lol-end-of-game/v1/eog-stats-block"),
	[]byte("lol-end-of-game/v1/gameclient-eog-stats-block"),
	[]byte("lol-summoner/v1/current-summoner"),
}

// MatchesAllowedWSFrame performs a zero-allocation byte substring check against the allowlist
// BEFORE calling json.Unmarshal so multi-MB unrelated frames are skipped in microseconds.
func MatchesAllowedWSFrame(raw []byte) bool {
	if len(raw) < 16 {
		return false
	}
	for _, tok := range wsAllowedURITokens {
		if bytes.Contains(raw, tok) {
			return true
		}
	}
	return false
}

// NormalizeEventURI ensures a consistent leading slash on LCU WAMP event URIs.
func NormalizeEventURI(uri string) string {
	u := strings.TrimSpace(uri)
	if u == "" {
		return ""
	}
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	return u
}

// IsAllowedWSEventURI checks exact normalized URI membership against the engine allowlist.
func IsAllowedWSEventURI(uri string) bool {
	u := NormalizeEventURI(uri)
	switch {
	case u == "/lol-lobby/v2/lobby" || strings.HasPrefix(u, "/lol-lobby/v2/lobby/"):
		return true
	case u == "/lol-gameflow/v1/gameflow-phase":
		return true
	case u == "/lol-gameflow/v1/session":
		return true
	case u == "/lol-champ-select/v1/session":
		return true
	case u == "/lol-end-of-game/v1/eog-stats-block":
		return true
	case u == "/lol-end-of-game/v1/gameclient-eog-stats-block":
		return true
	case u == "/lol-summoner/v1/current-summoner":
		return true
	default:
		return false
	}
}

// WSEvent represents a decoded LCU WAMP JSON API event (`[8, topic, payload]`).
type WSEvent struct {
	Topic     string          `json:"topic"`
	URI       string          `json:"uri"`
	EventType string          `json:"eventType"`
	Data      json.RawMessage `json:"data"`
}

// WSClient is a minimal, zero-dependency RFC 6455 WebSocket client for LCU loopback events.
type WSClient struct {
	conn    net.Conn
	br      *bufio.Reader
	writeMu sync.Mutex
	closed  chan struct{}
	once    sync.Once
}

// DialWS connects directly to wss://127.0.0.1:<port>/ (or ws:// if protocol=="http")
// bypassing any OS/env HTTP proxy.
func DialWS(ctx context.Context, creds Credentials) (*WSClient, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", creds.Port)
	return dialWSAddr(ctx, addr, creds.Protocol, creds.Password)
}

func dialWSAddr(ctx context.Context, addr, proto, password string) (*WSClient, error) {
	dialer := &net.Dialer{
		Timeout:   3 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	var conn net.Conn
	var err error
	if proto == "http" {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	} else {
		rawConn, dErr := dialer.DialContext(ctx, "tcp", addr)
		if dErr != nil {
			return nil, dErr
		}
		tlsConn := tls.Client(rawConn, &tls.Config{
			InsecureSkipVerify: true, // Loopback Riot self-signed cert only
		})
		if dl, ok := ctx.Deadline(); ok {
			_ = tlsConn.SetDeadline(dl)
		} else {
			_ = tlsConn.SetDeadline(time.Now().Add(4 * time.Second))
		}
		if hErr := tlsConn.HandshakeContext(ctx); hErr != nil {
			_ = rawConn.Close()
			return nil, hErr
		}
		_ = tlsConn.SetDeadline(time.Time{})
		conn = tlsConn
	}
	if err != nil {
		return nil, err
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	secKey := base64.StdEncoding.EncodeToString(keyBytes)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("riot:"+password))

	reqText := fmt.Sprintf(
		"GET / HTTP/1.1\r\n"+
			"Host: %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: %s\r\n"+
			"Sec-WebSocket-Version: 13\r\n"+
			"Authorization: %s\r\n"+
			"\r\n",
		addr,
		secKey,
		auth,
	)

	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err := io.WriteString(conn, reqText); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 64*1024)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	_ = conn.SetDeadline(time.Time{})

	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, fmt.Errorf("LCU WebSocket upgrade failed: HTTP %d", resp.StatusCode)
	}

	expectedAccept := computeWSAccept(secKey)
	if got := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Accept")); got != expectedAccept {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid Sec-WebSocket-Accept header")
	}

	return &WSClient{
		conn:   conn,
		br:     br,
		closed: make(chan struct{}),
	}, nil
}

func computeWSAccept(secKey string) string {
	h := sha1.Sum([]byte(secKey + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// Subscribe sends an LCU WAMP subscribe message `[5, topic]`.
func (w *WSClient) Subscribe(topic string) error {
	payload, err := json.Marshal([]any{5, topic})
	if err != nil {
		return err
	}
	return w.writeFrame(0x1, payload)
}

// Close closes the underlying WebSocket connection cleanly.
func (w *WSClient) Close() error {
	var err error
	w.once.Do(func() {
		close(w.closed)
		_ = w.writeFrame(0x8, nil)
		err = w.conn.Close()
	})
	return err
}

func (w *WSClient) writeFrame(opcode byte, payload []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}

	var header bytes.Buffer
	header.WriteByte(0x80 | (opcode & 0x0f)) // FIN=1

	plen := len(payload)
	switch {
	case plen < 126:
		header.WriteByte(0x80 | byte(plen)) // MASK=1
	case plen <= 65535:
		header.WriteByte(0x80 | 126)
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(plen))
		header.Write(b[:])
	default:
		header.WriteByte(0x80 | 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(plen))
		header.Write(b[:])
	}
	header.Write(mask[:])

	masked := make([]byte, plen)
	for i := 0; i < plen; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}

	_ = w.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if _, err := w.conn.Write(header.Bytes()); err != nil {
		return err
	}
	if plen > 0 {
		if _, err := w.conn.Write(masked); err != nil {
			return err
		}
	}
	return nil
}

func (w *WSClient) readNextMessage() ([]byte, error) {
	var msgBuf bytes.Buffer
	var msgOpcode byte
	discarding := false

	for {
		var hdr [2]byte
		if _, err := io.ReadFull(w.br, hdr[:]); err != nil {
			return nil, err
		}
		fin := (hdr[0] & 0x80) != 0
		opcode := hdr[0] & 0x0f
		masked := (hdr[1] & 0x80) != 0
		plen := uint64(hdr[1] & 0x7f)

		switch plen {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return nil, err
			}
			plen = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return nil, err
			}
			plen = binary.BigEndian.Uint64(ext[:])
		}

		if plen > wsMaxDrainBytes {
			return nil, errors.New("websocket frame exceeds 256MB hard cap")
		}

		var maskKey [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, maskKey[:]); err != nil {
				return nil, err
			}
		}

		// Control frames can be interleaved even while draining an oversized message
		if opcode == 0x8 || opcode == 0x9 || opcode == 0xA {
			if plen > 125 {
				return nil, errors.New("websocket control frame exceeds 125 bytes")
			}
			ctrl := make([]byte, plen)
			if plen > 0 {
				if _, err := io.ReadFull(w.br, ctrl); err != nil {
					return nil, err
				}
				if masked {
					for i := range ctrl {
						ctrl[i] ^= maskKey[i%4]
					}
				}
			}
			switch opcode {
			case 0x8: // Close
				return nil, io.EOF
			case 0x9: // Ping -> reply Pong
				_ = w.writeFrame(0xA, ctrl)
			case 0xA: // Pong
			}
			continue
		}

		// Determine if this data/continuation frame should be drained without buffering
		willOverflow := false
		switch opcode {
		case 0x1, 0x2:
			willOverflow = plen > wsMaxBufferBytes
		case 0x0:
			willOverflow = discarding || (msgOpcode != 0 && uint64(msgBuf.Len())+plen > wsMaxBufferBytes)
		}

		if willOverflow {
			if plen > 0 {
				if _, err := io.CopyN(io.Discard, w.br, int64(plen)); err != nil {
					return nil, err
				}
			}
			msgBuf.Reset()
			if fin {
				discarding = false
				msgOpcode = 0
			} else {
				discarding = true
				if opcode == 0x1 || opcode == 0x2 {
					msgOpcode = opcode
				}
			}
			continue
		}

		data := make([]byte, plen)
		if plen > 0 {
			if _, err := io.ReadFull(w.br, data); err != nil {
				return nil, err
			}
			if masked {
				for i := range data {
					data[i] ^= maskKey[i%4]
				}
			}
		}

		switch opcode {
		case 0x1, 0x2: // Text / Binary start
			msgOpcode = opcode
			discarding = false
			msgBuf.Reset()
			msgBuf.Write(data)
			if fin {
				return msgBuf.Bytes(), nil
			}
		case 0x0: // Continuation
			if msgOpcode == 0 {
				continue
			}
			msgBuf.Write(data)
			if fin {
				return msgBuf.Bytes(), nil
			}
		}
	}
}

// ParseWAMPEvent decodes an LCU WAMP event frame `[8, topic, {"uri":...,"eventType":...,"data":...}]`.
func ParseWAMPEvent(raw []byte) (*WSEvent, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' {
		return nil, false
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(trimmed, &arr); err != nil || len(arr) < 3 {
		return nil, false
	}
	var msgType int
	if err := json.Unmarshal(arr[0], &msgType); err != nil || msgType != 8 {
		return nil, false
	}
	var topic string
	if err := json.Unmarshal(arr[1], &topic); err != nil {
		return nil, false
	}
	var body struct {
		URI       string          `json:"uri"`
		EventType string          `json:"eventType"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(arr[2], &body); err != nil {
		return nil, false
	}
	return &WSEvent{
		Topic:     topic,
		URI:       NormalizeEventURI(body.URI),
		EventType: body.EventType,
		Data:      body.Data,
	}, true
}

// Listen subscribes globally to `OnJsonApiEvent`, applies a fast byte-level URI allowlist
// prefilter before JSON decoding, and streams allowlisted events until ctx cancels or disconnect.
func (w *WSClient) Listen(ctx context.Context, out chan<- WSEvent) error {
	if err := w.Subscribe("OnJsonApiEvent"); err != nil {
		return err
	}

	go func() {
		select {
		case <-ctx.Done():
			_ = w.Close()
		case <-w.closed:
		}
	}()

	for {
		msg, err := w.readNextMessage()
		if err != nil {
			return err
		}
		if !MatchesAllowedWSFrame(msg) {
			continue
		}
		ev, ok := ParseWAMPEvent(msg)
		if !ok || !IsAllowedWSEventURI(ev.URI) {
			continue
		}
		select {
		case out <- *ev:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
