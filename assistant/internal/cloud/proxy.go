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
	isSocks := false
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
		} else if v := kv["socks"]; v != "" {
			candidate = v
			isSocks = true
		}
	} else {
		candidate = text
	}

	if candidate == "" {
		return nil
	}
	if !strings.Contains(candidate, "://") {
		if isSocks {
			candidate = "socks5://" + candidate
		} else {
			candidate = "http://" + candidate
		}
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Host == "" {
		return nil
	}
	return parsed
}

// shouldBypassWindowsProxy checks whether targetHost matches Windows WinINET ProxyOverride rules
// (semicolon-separated patterns such as "<local>;localhost;127.*;192.168.*;*.thewzy.com").
func shouldBypassWindowsProxy(targetHost, proxyOverride string) bool {
	host := strings.ToLower(strings.TrimSpace(targetHost))
	if host == "" || strings.TrimSpace(proxyOverride) == "" {
		return false
	}
	hostOnly := host
	if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end > 0 {
			hostOnly = host[1:end]
		}
	} else if idx := strings.LastIndex(host, ":"); idx > 0 {
		hostOnly = host[:idx]
	}

	for _, rawRule := range strings.FieldsFunc(proxyOverride, func(r rune) bool { return r == ';' || r == ',' }) {
		rule := strings.ToLower(strings.TrimSpace(rawRule))
		if rule == "" {
			continue
		}
		if rule == "<local>" {
			if !strings.Contains(hostOnly, ".") {
				return true
			}
			continue
		}
		if idx := strings.Index(rule, "://"); idx >= 0 {
			rule = rule[idx+3:]
		}
		// Match against either host:port or hostname alone
		if wildcardMatch(rule, host) || wildcardMatch(rule, hostOnly) {
			return true
		}
	}
	return false
}

// wildcardMatch supports '*' wildcards (case-insensitive, caller lowercases both).
func wildcardMatch(pattern, s string) bool {
	if pattern == "*" {
		return true
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	rem := s[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		if parts[i] == "" {
			continue
		}
		idx := strings.Index(rem, parts[i])
		if idx < 0 {
			return false
		}
		rem = rem[idx+len(parts[i]):]
	}
	last := parts[len(parts)-1]
	return strings.HasSuffix(rem, last)
}

// ResolveRemoteProxy resolves env proxy first, then Windows WinINET system proxy,
// while ALWAYS returning nil for loopback targets.
func ResolveRemoteProxy(req *http.Request) (*url.URL, error) {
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

func resolveRemoteProxy(req *http.Request) (*url.URL, error) {
	return ResolveRemoteProxy(req)
}
