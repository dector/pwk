package moe

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var errMoeBaseURL = errors.New("provider base URL must be an HTTP(S) URL without credentials, query, fragment, or unsupported path escapes")

// ParseProviderBase validates and canonicalizes a configured provider endpoint.
func ParseProviderBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.User != nil || strings.ContainsAny(raw, "#\\") || u.ForceQuery || u.RawQuery != "" {
		return nil, errMoeBaseURL
	}
	if u.Host, err = moeProviderHost(u); err != nil {
		return nil, err
	}
	// Fetch removes dot segments after the SDK appends an endpoint. Clean
	// the prefix as if another segment follows; do not collapse empty
	// segments as path.Clean would ("/v1//./models" is "/v1//models").
	var segments []string
	if path := u.EscapedPath(); path != "" {
		for segment := range strings.SplitSeq(path[1:], "/") {
			// Fetch recognizes encoded dots only in whole dot segments.
			switch strings.ReplaceAll(strings.ReplaceAll(segment, "%2e", "."), "%2E", ".") {
			case ".":
			case "..":
				if len(segments) > 0 {
					segments = segments[:len(segments)-1]
				}
			default:
				if strings.Contains(segment, "%") {
					return nil, errMoeBaseURL
				}
				segments = append(segments, segment)
			}
		}
	}
	u.Path, u.RawPath = "", ""
	if len(segments) > 0 {
		u.Path = "/" + strings.Join(segments, "/")
	}
	if u.EscapedPath() != u.Path {
		return nil, errMoeBaseURL
	}
	return u, nil
}

func moeProviderHost(u *url.URL) (string, error) {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" {
		return "", errMoeBaseURL
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", errMoeBaseURL
		}
		host = "[" + ip.String() + "]"
	} else if host == "" || strings.ContainsFunc(host, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) {
		return "", errMoeBaseURL
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", errMoeBaseURL
		}
		if !(u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443) {
			host += ":" + strconv.FormatUint(n, 10)
		}
	}
	return host, nil
}

// RegisterProviders records validated provider bases from the Go command writer.
// The guest has lookup only.
func (b *Backend) RegisterProviders(bases []string) {
	if len(bases) == 0 {
		return
	}
	b.providersMu.Lock()
	defer b.providersMu.Unlock()
	if b.providers == nil {
		b.providers = make(map[string]struct{})
	}
	for _, base := range bases {
		b.providers[base] = struct{}{}
	}
}

func (b *Backend) hasProvider(base string) bool {
	if base == b.base.String() {
		return true
	}
	b.providersMu.RLock()
	defer b.providersMu.RUnlock()
	_, ok := b.providers[base]
	return ok
}

func (b *Backend) allow(req *http.Request) error {
	u := req.URL
	// Fetch already normalized the path; compare it verbatim. In
	// particular, never canonicalize an escaped path into an allowed one.
	if u.User == nil && u.RawPath == "" && !u.ForceQuery && u.RawQuery == "" && u.Fragment == "" &&
		(req.Host == "" || req.Host == u.Host) {
		if host, err := moeProviderHost(u); err == nil {
			origin := u.Scheme + "://" + host
			for _, endpoint := range [...]struct{ method, suffix string }{
				{"GET", "/models"}, {"POST", "/chat/completions"}, {"POST", "/responses"},
				{"GET", "/tools"}, {"POST", "/tools/web-search"}, {"POST", "/tools/web-fetch"},
			} {
				if prefix, ok := strings.CutSuffix(u.Path, endpoint.suffix); ok && req.Method == endpoint.method && b.hasProvider(origin+prefix) {
					return nil
				}
			}
		}
	}
	return errors.New("only configured provider API endpoints are allowed")
}
