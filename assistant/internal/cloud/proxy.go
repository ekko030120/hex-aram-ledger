package cloud

import (
	"net/http"
	"net/url"
	"strings"

	"hex-aram-assistant/internal/protocol"
)

// parseWindowsProxyServer parses WinINET ProxyServer strings such as:
//   - "127.0.0.1:7892"
//   - "http://127.0.0.1:7892"
//   - "http=127.0.0.1:7890;https=127.0.0.1:7891"
func parseWindowsProxyServer(raw, targetScheme string) *url.URL {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil
	}
	scheme := strings.ToLower(strings.TrimSpace(targetScheme))
	if scheme == "" {
		scheme = "https"
	}

	candidate := ""
	if strings.Contains(text, "=") {
		kv := make(map[string]string)
		for _, part := range strings.Split(text, ";") {
			part = strings.TrimSpace(part)
			if idx := strings.Index(part, "="); idx > 0 {
				k := strings.ToLower(strings.TrimSpace(part[:idx]))
				v := strings.TrimSpace(part[idx+1:])
				if v != "" {
					kv[k] = v
				}
			}
		}
		if v := kv[scheme]; v != "" {
			candidate = v
		} else if v := kv["https"]; v != "" {
			candidate = v
		} else if v := kv["http"]; v != "" {
			candidate = v
		}
	} else {
		candidate = text
	}

	if candidate == "" {
		return nil
	}
	if !strings.Contains(candidate, "://") {
		candidate = "http://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Host == "" {
		return nil
	}
	return parsed
}

// resolveRemoteProxy resolves env proxy first, then Windows WinINET system proxy,
// while ALWAYS returning nil for loopback targets.
func resolveRemoteProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if protocol.IsLoopbackURL(req.URL.String()) {
		return nil, nil
	}
	if p, err := http.ProxyFromEnvironment(req); err == nil && p != nil {
		return p, nil
	}
	return readWindowsSystemProxy(req)
}
