package protocol

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const DefaultCloudServer = "https://hd.thewzy.com"

var (
	roomCodeRegex   = regexp.MustCompile(`^[A-Z0-9]{4,16}$`)
	roomFieldRegex  = regexp.MustCompile(`房号[：:]\s*([A-Za-z0-9]{4,16})`)
	httpURLRegex    = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	schemePrefixRe  = regexp.MustCompile(`(?i)^https?://`)
	private172Re    = regexp.MustCompile(`^172\.(1[6-9]|2\d|3[01])\.`)
	nonAlphaNumRe   = regexp.MustCompile(`[^A-Za-z0-9]`)
	trailingPunctRe = regexp.MustCompile(`[,.;!?)\]"'>]+$`)
)

// ConnectParams holds parsed room binding parameters from a hexaram:// URI or pasted invite.
type ConnectParams struct {
	Server   string `json:"server"`
	RoomCode string `json:"roomCode"`
	Pin      string `json:"pin,omitempty"`
}

// NormalizeRoomCode uppercases and trims a room code.
func NormalizeRoomCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// IsValidRoomCode verifies the 4-16 uppercase alphanumeric room code rule.
func IsValidRoomCode(code string) bool {
	return roomCodeRegex.MatchString(NormalizeRoomCode(code))
}

// NormalizeServerURL normalizes a user-supplied server host/URL into a clean origin.
func NormalizeServerURL(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return DefaultCloudServer
	}
	if !schemePrefixRe.MatchString(text) {
		lower := strings.ToLower(text)
		isLocal := strings.HasPrefix(lower, "localhost") ||
			strings.HasPrefix(lower, "127.") ||
			strings.HasPrefix(lower, "192.168.") ||
			strings.HasPrefix(lower, "10.") ||
			private172Re.MatchString(lower)
		if isLocal {
			text = "http://" + text
		} else {
			text = "https://" + text
		}
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Host == "" {
		return DefaultCloudServer
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return DefaultCloudServer
	}
	return scheme + "://" + parsed.Host
}

// IsLoopbackURL returns true if the given HTTP(S) URL points to localhost / 127.0.0.1 / ::1.
func IsLoopbackURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// ParseHexAramURI parses `hexaram://connect?server=...&room=...&pin=...` URIs.
func ParseHexAramURI(raw string) (ConnectParams, error) {
	cleaned := strings.Trim(strings.TrimSpace(raw), `"'`)
	if cleaned == "" {
		return ConnectParams{}, errors.New("empty hexaram URI")
	}
	parsed, err := url.Parse(cleaned)
	if err != nil {
		return ConnectParams{}, err
	}
	if !strings.EqualFold(parsed.Scheme, "hexaram") {
		return ConnectParams{}, errors.New("unsupported URI scheme: expected hexaram://")
	}

	q := parsed.Query()
	room := NormalizeRoomCode(q.Get("room"))
	if room == "" {
		room = NormalizeRoomCode(q.Get("join"))
	}
	if room == "" {
		// Support shorthand hexaram://connect/ABCDEF or hexaram://ABCDEF
		pathRoom := strings.Trim(parsed.Path, "/")
		if IsValidRoomCode(pathRoom) {
			room = NormalizeRoomCode(pathRoom)
		} else if !strings.EqualFold(parsed.Host, "connect") && IsValidRoomCode(parsed.Host) {
			room = NormalizeRoomCode(parsed.Host)
		}
	}

	server := strings.TrimSpace(q.Get("server"))
	if server != "" {
		server = NormalizeServerURL(server)
	}
	pin := strings.TrimSpace(q.Get("pin"))
	if len(pin) > 32 {
		pin = pin[:32]
	}

	if room != "" && !IsValidRoomCode(room) {
		return ConnectParams{}, errors.New("invalid room code in hexaram URI")
	}

	return ConnectParams{
		Server:   server,
		RoomCode: room,
		Pin:      pin,
	}, nil
}

// BuildHexAramURI constructs a canonical hexaram://connect URI.
func BuildHexAramURI(server, roomCode, pin string) string {
	q := url.Values{}
	if strings.TrimSpace(server) != "" {
		q.Set("server", NormalizeServerURL(server))
	}
	if code := NormalizeRoomCode(roomCode); code != "" {
		q.Set("room", code)
	}
	if p := strings.TrimSpace(pin); p != "" {
		q.Set("pin", p)
	}
	return "hexaram://connect?" + q.Encode()
}

// ExtractJoinInput extracts room code (and optional server/pin) from hexaram:// URIs,
// web share URLs, WeChat invite text blocks, or raw room codes.
func ExtractJoinInput(raw string) ConnectParams {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ConnectParams{}
	}

	if strings.HasPrefix(strings.ToLower(trimmed), "hexaram://") {
		if p, err := ParseHexAramURI(trimmed); err == nil {
			return p
		}
	}

	// Check for embedded web share links like https://hd.thewzy.com/?join=ABCDEF
	for _, match := range httpURLRegex.FindAllString(trimmed, -1) {
		cleanURL := trailingPunctRe.ReplaceAllString(match, "")
		parsed, err := url.Parse(cleanURL)
		if err != nil {
			continue
		}
		joinCode := NormalizeRoomCode(nonAlphaNumRe.ReplaceAllString(parsed.Query().Get("join"), ""))
		if IsValidRoomCode(joinCode) {
			syncServer := strings.TrimSpace(parsed.Query().Get("syncServer"))
			srv := NormalizeServerURL(cleanURL)
			if syncServer != "" {
				srv = NormalizeServerURL(syncServer)
			}
			return ConnectParams{
				Server:   srv,
				RoomCode: joinCode,
			}
		}
	}

	if m := roomFieldRegex.FindStringSubmatch(trimmed); len(m) >= 2 {
		code := NormalizeRoomCode(m[1])
		if IsValidRoomCode(code) {
			return ConnectParams{RoomCode: code}
		}
	}

	if schemePrefixRe.MatchString(trimmed) {
		return ConnectParams{}
	}

	direct := NormalizeRoomCode(nonAlphaNumRe.ReplaceAllString(trimmed, ""))
	if IsValidRoomCode(direct) {
		return ConnectParams{RoomCode: direct}
	}
	return ConnectParams{}
}
