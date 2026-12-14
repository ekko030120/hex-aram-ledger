package protocol

import "testing"

func TestParseAndBuildHexAramURI(t *testing.T) {
	uri := BuildHexAramURI("https://hd.thewzy.com/", "ab34cd", "2468")
	got, err := ParseHexAramURI(uri)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Server != "https://hd.thewzy.com" {
		t.Fatalf("expected server https://hd.thewzy.com, got %q", got.Server)
	}
	if got.RoomCode != "AB34CD" {
		t.Fatalf("expected room AB34CD, got %q", got.RoomCode)
	}
	if got.Pin != "2468" {
		t.Fatalf("expected pin 2468, got %q", got.Pin)
	}

	// Quoted URI from Windows shell registry handoff
	quoted, err := ParseHexAramURI(`"hexaram://connect?server=127.0.0.1:8787&room=test99"`)
	if err != nil {
		t.Fatalf("unexpected quoted error: %v", err)
	}
	if quoted.Server != "http://127.0.0.1:8787" || quoted.RoomCode != "TEST99" {
		t.Fatalf("unexpected quoted parse: %+v", quoted)
	}

	if _, err := ParseHexAramURI("https://hd.thewzy.com"); err == nil {
		t.Fatal("expected error for non-hexaram scheme")
	}
	if _, err := ParseHexAramURI("hexaram://connect?room=A"); err == nil {
		t.Fatal("expected error for invalid short room code")
	}
}

func TestNormalizeServerURL(t *testing.T) {
	cases := map[string]string{
		"":                                   DefaultCloudServer,
		"hd.thewzy.com":                      "https://hd.thewzy.com",
		"https://hd.thewzy.com/?join=AB34CD": "https://hd.thewzy.com",
		"127.0.0.1:8787":                     "http://127.0.0.1:8787",
		"localhost:8787/api/health":          "http://localhost:8787",
		"192.168.1.20:8787":                  "http://192.168.1.20:8787",
		"javascript:alert(1)":                DefaultCloudServer,
	}
	for in, want := range cases {
		if got := NormalizeServerURL(in); got != want {
			t.Errorf("NormalizeServerURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtractJoinInput(t *testing.T) {
	wechat := "【海克斯大乱斗开桌统计】今晚5黑\n房号：AB34CD\n直达上桌链接：https://hd.thewzy.com/?join=AB34CD！"
	got := ExtractJoinInput(wechat)
	if got.RoomCode != "AB34CD" || got.Server != "https://hd.thewzy.com" {
		t.Fatalf("unexpected WeChat extraction: %+v", got)
	}

	direct := ExtractJoinInput("  k9x2pq  ")
	if direct.RoomCode != "K9X2PQ" {
		t.Fatalf("expected K9X2PQ, got %+v", direct)
	}

	badURL := ExtractJoinInput("https://hd.thewzy.com/")
	if badURL.RoomCode != "" {
		t.Fatalf("expected empty room code for bare URL, got %+v", badURL)
	}
}
