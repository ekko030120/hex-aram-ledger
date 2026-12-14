package lcu

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func writeServerWSFrame(w io.Writer, fin bool, opcode byte, payload []byte) error {
	b0 := opcode & 0x0f
	if fin {
		b0 |= 0x80
	}
	if _, err := w.Write([]byte{b0}); err != nil {
		return err
	}
	n := len(payload)
	switch {
	case n < 126:
		_, err := w.Write([]byte{byte(n)})
		if err != nil {
			return err
		}
	default:
		var hdr [3]byte
		hdr[0] = 126
		binary.BigEndian.PutUint16(hdr[1:], uint16(n))
		if _, err := w.Write(hdr[:]); err != nil {
			return err
		}
	}
	_, err := w.Write(payload)
	return err
}

func readClientMaskedFrame(r *bufio.Reader) (byte, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode := hdr[0] & 0x0f
	plen := int(hdr[1] & 0x7f)
	if plen == 126 {
		var ext [2]byte
		_, _ = io.ReadFull(r, ext[:])
		plen = int(binary.BigEndian.Uint16(ext[:]))
	}
	var mask [4]byte
	_, _ = io.ReadFull(r, mask[:])
	buf := make([]byte, plen)
	_, err := io.ReadFull(r, buf)
	for i := range buf {
		buf[i] ^= mask[i%4]
	}
	return opcode, buf, err
}

func TestLCUWebSocketHandshakeSubscribeAndEvents(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	subsReceived := make(chan string, 10)
	pongReceived := make(chan string, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("riot:testpass"))
		if req.Header.Get("Authorization") != wantAuth {
			_, _ = io.WriteString(conn, "HTTP/1.1 401 Unauthorized\r\n\r\n")
			return
		}
		accept := computeWSAccept(req.Header.Get("Sec-WebSocket-Key"))
		_, _ = io.WriteString(conn,
			"HTTP/1.1 101 Switching Protocols\r\n"+
				"Upgrade: websocket\r\n"+
				"Connection: Upgrade\r\n"+
				"Sec-WebSocket-Accept: "+accept+"\r\n\r\n")

		// Read single global WAMP subscribe frame `[5,"OnJsonApiEvent"]`
		_, payload, err := readClientMaskedFrame(br)
		if err != nil {
			return
		}
		subsReceived <- string(payload)

		// Send Ping -> expect Pong
		_ = writeServerWSFrame(conn, true, 0x9, []byte("hb"))
		op, pongData, err := readClientMaskedFrame(br)
		if err == nil && op == 0xA {
			pongReceived <- string(pongData)
		}

		// Send unrelated store event -> must be skipped by byte prefilter
		unrelated := `[8,"OnJsonApiEvent",{"uri":"/lol-store/v1/catalog","eventType":"Update","data":{"items":[1,2,3]}}]`
		_ = writeServerWSFrame(conn, true, 0x1, []byte(unrelated))

		// Send sub-path of current-summoner (NOT exact allowlist) -> must be skipped
		subSumm := `[8,"OnJsonApiEvent",{"uri":"/lol-summoner/v1/current-summoner/rerollPoints","eventType":"Update","data":{"currentPoints":250}}]`
		_ = writeServerWSFrame(conn, true, 0x1, []byte(subSumm))

		// Send a fragmented WAMP EndOfGame phase event WITHOUT leading slash -> must normalize leading '/'
		part1 := `[8,"OnJsonApiEvent",`
		part2 := `{"uri":"lol-gameflow/v1/gameflow-phase","eventType":"Update","data":"EndOfGame"}]`
		_ = writeServerWSFrame(conn, false, 0x1, []byte(part1))
		_ = writeServerWSFrame(conn, true, 0x0, []byte(part2))

		time.Sleep(100 * time.Millisecond)
		_ = writeServerWSFrame(conn, true, 0x8, nil)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ws, err := dialWSAddr(ctx, ln.Addr().String(), "http", "testpass")
	if err != nil {
		t.Fatalf("dialWSAddr failed: %v", err)
	}
	defer ws.Close()

	events := make(chan WSEvent, 4)
	go func() {
		_ = ws.Listen(ctx, events)
	}()

	// Verify single global OnJsonApiEvent subscription
	select {
	case sub := <-subsReceived:
		if sub != `[5,"OnJsonApiEvent"]` {
			t.Fatalf("expected global [5,\"OnJsonApiEvent\"] subscribe frame, got: %s", sub)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for subscribe frame")
	}

	// Verify Pong reply
	select {
	case pong := <-pongReceived:
		if pong != "hb" {
			t.Fatalf("unexpected pong payload: %q", pong)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for pong")
	}

	// Verify fragmented WAMP event decoded with normalized leading '/'
	select {
	case ev := <-events:
		if ev.URI != "/lol-gameflow/v1/gameflow-phase" || string(ev.Data) != `"EndOfGame"` {
			t.Fatalf("unexpected WAMP event: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for WAMP event")
	}
}

func writeServerWSLargeFrameHeader(w io.Writer, fin bool, opcode byte, plen uint64) error {
	b0 := opcode & 0x0f
	if fin {
		b0 |= 0x80
	}
	var hdr [10]byte
	hdr[0] = b0
	hdr[1] = 127
	binary.BigEndian.PutUint64(hdr[2:], plen)
	_, err := w.Write(hdr[:])
	return err
}

func TestLCUWebSocketDrainsOversizedFrameWithoutDisconnectingAndPrefilterAllowlist(t *testing.T) {
	// Unit-test allowlist & prefilter helpers directly
	allowed := []string{
		"/lol-lobby/v2/lobby",
		"/lol-lobby/v2/lobby/members",
		"lol-gameflow/v1/gameflow-phase",
		"/lol-gameflow/v1/session",
		"/lol-champ-select/v1/session",
		"/lol-end-of-game/v1/eog-stats-block",
		"/lol-end-of-game/v1/gameclient-eog-stats-block",
		"/lol-summoner/v1/current-summoner",
	}
	for _, u := range allowed {
		if !IsAllowedWSEventURI(u) {
			t.Fatalf("expected allowlisted URI %q to be allowed", u)
		}
	}
	denied := []string{
		"/lol-store/v1/catalog",
		"/lol-collections/v1/inventories/123/skins",
		"/lol-summoner/v1/current-summoner/rerollPoints",
		"/lol-chat/v1/conversations",
	}
	for _, u := range denied {
		if IsAllowedWSEventURI(u) {
			t.Fatalf("expected non-allowlisted URI %q to be rejected", u)
		}
	}

	// Stream an >16MB unrelated frame followed by a real allowlisted event over loopback WS
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		accept := computeWSAccept(req.Header.Get("Sec-WebSocket-Key"))
		_, _ = io.WriteString(conn,
			"HTTP/1.1 101 Switching Protocols\r\n"+
				"Upgrade: websocket\r\n"+
				"Connection: Upgrade\r\n"+
				"Sec-WebSocket-Accept: "+accept+"\r\n\r\n")

		// Consume subscribe frame
		_, _, _ = readClientMaskedFrame(br)

		// Send a 17MB (>16MB cap) single frame without allocating 17MB in test
		const giantLen = (16 << 20) + 1024
		_ = writeServerWSLargeFrameHeader(conn, true, 0x1, giantLen)
		chunk := []byte(strings.Repeat("x", 64*1024))
		rem := giantLen
		for rem > 0 {
			n := len(chunk)
			if rem < n {
				n = rem
			}
			if _, err := conn.Write(chunk[:n]); err != nil {
				return
			}
			rem -= n
		}

		// Immediately follow with an allowlisted gameflow session event — WS MUST stay alive!
		after := `[8,"OnJsonApiEvent",{"uri":"/lol-gameflow/v1/session","eventType":"Update","data":{"gameData":{"gameId":77889900}}}]`
		_ = writeServerWSFrame(conn, true, 0x1, []byte(after))
		time.Sleep(100 * time.Millisecond)
		_ = writeServerWSFrame(conn, true, 0x8, nil)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	ws, err := dialWSAddr(ctx, ln.Addr().String(), "http", "pw")
	if err != nil {
		t.Fatalf("dialWSAddr failed: %v", err)
	}
	defer ws.Close()

	events := make(chan WSEvent, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- ws.Listen(ctx, events)
	}()

	select {
	case ev := <-events:
		if ev.URI != "/lol-gameflow/v1/session" || !strings.Contains(string(ev.Data), "77889900") {
			t.Fatalf("unexpected post-giant-frame event: %+v", ev)
		}
	case err := <-errCh:
		t.Fatalf("WS Listen exited early on >16MB frame: %v", err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for event after >16MB frame")
	}
}
