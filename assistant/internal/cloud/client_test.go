package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestCloudClientPushTelemetryAndIngest(t *testing.T) {
	var gotPin string
	var gotTelemetry LiveTelemetryPayload
	var gotIngest MatchIngestPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/TEST01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "TEST01",
				"hasPin":   true,
				"status":   "open",
				"room":     map[string]any{"name": "测试桌"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/TEST01/verify-pin":
			if r.Header.Get("X-Room-Pin") != "2468" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"message": "口令错误"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/TEST01/live-telemetry":
			gotPin = r.Header.Get("X-Room-Pin")
			_ = json.NewDecoder(r.Body).Decode(&gotTelemetry)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/TEST01/ingest":
			gotPin = r.Header.Get("X-Room-Pin")
			_ = json.NewDecoder(r.Body).Decode(&gotIngest)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"duplicate": false,
				"ingest":    map[string]any{"id": "ing_demo_1"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient()
	ctx := context.Background()

	summary, err := client.VerifyRoom(ctx, srv.URL, "test01", "2468")
	if err != nil {
		t.Fatalf("VerifyRoom failed: %v", err)
	}
	if summary.Room.Name != "测试桌" {
		t.Fatalf("unexpected room name: %q", summary.Room.Name)
	}

	if _, err := client.VerifyRoom(ctx, srv.URL, "test01", ""); err == nil {
		t.Fatal("expected VerifyRoom error when room hasPin=true and pin is empty")
	}
	if _, err := client.VerifyRoom(ctx, srv.URL, "test01", "wrong"); err == nil {
		t.Fatal("expected VerifyRoom error for wrong pin")
	}

	demoLive := BuildDemoLiveTelemetry(1)
	if err := client.PushLiveTelemetry(ctx, srv.URL, "test01", "2468", demoLive); err != nil {
		t.Fatalf("PushLiveTelemetry failed: %v", err)
	}
	if gotPin != "2468" || len(gotTelemetry.Players) != 5 || gotTelemetry.Players[0].Floor != 1 {
		t.Fatalf("unexpected telemetry pushed: pin=%q payload=%+v", gotPin, gotTelemetry)
	}
	if gotTelemetry.DamageAvailable {
		t.Fatal("demo live telemetry should honestly mark DamageAvailable=false")
	}

	demoIngest := BuildDemoMatchIngest()
	resp, err := client.PushMatchIngest(ctx, srv.URL, "test01", "2468", demoIngest)
	if err != nil {
		t.Fatalf("PushMatchIngest failed: %v", err)
	}
	if resp.Duplicate || resp.Ingest.ID != "ing_demo_1" {
		t.Fatalf("unexpected ingest response: %+v", resp)
	}
	if len(gotIngest.Players) != 5 || gotIngest.Players[0].Damage != 58420 || len(gotIngest.BannedAugmentsDetected) != 1 {
		t.Fatalf("unexpected ingest payload: %+v", gotIngest)
	}
}

func TestParseWindowsProxyServer(t *testing.T) {
	p1 := parseWindowsProxyServer("127.0.0.1:7892", "https")
	if p1 == nil || p1.String() != "http://127.0.0.1:7892" {
		t.Fatalf("expected http://127.0.0.1:7892, got %v", p1)
	}
	p2 := parseWindowsProxyServer("http=127.0.0.1:7890;https=127.0.0.1:7891", "https")
	if p2 == nil || p2.String() != "http://127.0.0.1:7891" {
		t.Fatalf("expected http://127.0.0.1:7891, got %v", p2)
	}
	p3 := parseWindowsProxyServer("socks=127.0.0.1:10808", "https")
	if p3 == nil || p3.String() != "socks5://127.0.0.1:10808" {
		t.Fatalf("expected socks5://127.0.0.1:10808, got %v", p3)
	}
	if parseWindowsProxyServer("", "https") != nil {
		t.Fatal("empty proxy string should return nil")
	}

	override := "localhost;127.*;192.168.*;https://*.thewzy.com,<local>"
	if !shouldBypassWindowsProxy("hd.thewzy.com", override) {
		t.Fatal("expected wildcard *.thewzy.com to bypass proxy")
	}
	if !shouldBypassWindowsProxy("192.168.1.50:8787", override) {
		t.Fatal("expected 192.168.* to bypass proxy")
	}
	if !shouldBypassWindowsProxy("intranet:8080", override) {
		t.Fatal("expected <local> single-label hostname to bypass proxy")
	}
	if shouldBypassWindowsProxy("github.com", override) {
		t.Fatal("did not expect github.com to bypass proxy")
	}
}

func TestCloudClientFallsBackDirectlyWhenProxyFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	client := NewClient()
	// Simulate a dead proxy on remoteHTTP while directHTTP connects cleanly to srv
	client.remoteHTTP = &http.Client{
		Transport: &http.Transport{
			Proxy: func(r *http.Request) (*url.URL, error) {
				return url.Parse("http://127.0.0.1:1")
			},
		},
	}
	// Pass a non-loopback serverURL label so doRequest exercises the remoteHTTP -> directHTTP fallback
	resp, err := client.doRequest(context.Background(), "https://hd.thewzy.com", http.MethodGet, srv.URL+"/health", nil, "")
	if err != nil {
		t.Fatalf("expected direct fallback to succeed when proxy fails, got %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from direct fallback, got %d", resp.StatusCode)
	}
}
