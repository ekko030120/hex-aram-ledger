package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/engine"
)

func TestLocalSecurityGuardBlocksCrossOriginCSRFAndBadHost(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	handler := withLocalSecurityGuard(inner, 24680)

	// 1. Same-origin POST from 127.0.0.1:24680 allowed
	req1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/bind", strings.NewReader(`{}`))
	req1.Host = "127.0.0.1:24680"
	req1.Header.Set("Origin", "http://127.0.0.1:24680")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 for same-origin POST, got %d", rec1.Code)
	}

	// 2. Native Go handoff POST without Origin allowed
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/connect-uri", strings.NewReader(`{}`))
	req2.Host = "127.0.0.1:24680"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for headerless native loopback POST, got %d", rec2.Code)
	}

	// 3. Cross-origin CSRF POST from malicious website blocked with 403
	req3 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/elevate", strings.NewReader(`{}`))
	req3.Host = "127.0.0.1:24680"
	req3.Header.Set("Origin", "https://evil.example")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin CSRF POST, got %d", rec3.Code)
	}

	// 4. DNS rebinding Host header blocked with 403
	req4 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:24680/api/status", nil)
	req4.Host = "evil.rebind.example:24680"
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS-rebinding Host, got %d", rec4.Code)
	}
}

func TestDamageHTTPWorkflowAndAssetProxyEndpoints(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := buildHandler(ctx, eng, 24680, cancel)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load 5p demo
	rec := doReq(http.MethodPost, "/api/damage/demo", `{"preset":"5p","openVote":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/demo failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Players) != 5 || snap.ActiveVote == nil || snap.ActiveRound == nil {
		t.Fatalf("unexpected demo state: players=%d vote=%v round=%v", len(snap.Players), snap.ActiveVote != nil, snap.ActiveRound != nil)
	}

	// 2. Cast final YES vote to approve active demo vote
	var pendingVoter string
	for _, v := range snap.ActiveVote.Voters {
		if v.Choice == damage.ChoicePending {
			pendingVoter = v.PlayerID
			break
		}
	}
	recVote := doReq(http.MethodPost, "/api/damage/vote/cast", `{"voterId":"`+pendingVoter+`","approve":true}`)
	if recVote.Code != http.StatusOK {
		t.Fatalf("vote cast failed: %d %s", recVote.Code, recVote.Body.String())
	}
	var afterVote damage.StateSnapshot
	_ = json.Unmarshal(recVote.Body.Bytes(), &afterVote)
	if afterVote.ActiveVote == nil || afterVote.ActiveVote.Status != damage.VoteApproved {
		t.Fatalf("expected approved vote, got %+v", afterVote.ActiveVote)
	}

	// 3. Favicon served cleanly; offline backdrop returns 204; bad icon ID returns 400
	if r := doReq(http.MethodGet, "/favicon.png", ""); r.Code != http.StatusOK || r.Body.Len() == 0 {
		t.Fatalf("expected embedded favicon.png 200, got %d len=%d", r.Code, r.Body.Len())
	}
	if r := doReq(http.MethodGet, "/api/lcu-asset/backdrop", ""); r.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for offline backdrop, got %d", r.Code)
	}
	if r := doReq(http.MethodGet, "/api/lcu-asset/profile-icon/abc", ""); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-numeric profile icon id, got %d", r.Code)
	}
}
