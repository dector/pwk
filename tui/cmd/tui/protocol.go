package main

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Keep in sync with the server. Bump only for breaking changes to HTTP or chat.
const (
	protocolVersionHeader = "PWK-Protocol-Version"
	protocolVersion       = "1"
)

// Both API requests and WebSocket handshakes use this transport.
type protocolTransport struct{}

func (protocolTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set(protocolVersionHeader, protocolVersion)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// A proxy can redirect before the request reaches PWK. Check the final response.
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if res.Header.Get("Location") != "" {
			return res, nil
		}
	}
	versions := res.Header.Values(protocolVersionHeader)
	if len(versions) == 1 && versions[0] == protocolVersion {
		return res, nil
	}
	res.Body.Close()
	if len(versions) == 0 {
		return nil, fmt.Errorf("cannot verify protocol %s: server did not send %s; check the server URL or update the server", protocolVersion, protocolVersionHeader)
	}
	if len(versions) != 1 {
		return nil, fmt.Errorf("cannot verify protocol %s: server sent multiple %s headers", protocolVersion, protocolVersionHeader)
	}
	return nil, fmt.Errorf("incompatible protocol: client uses %s, server uses %q; update the older client or server", protocolVersion, versions[0])
}

func isLoopbackServer(serverURL string) bool {
	u, err := url.Parse(serverURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// serverURL is validated at startup.
func huddleSocketURL(serverURL, uid string) string {
	u, _ := url.Parse(serverURL)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	return u.String() + "/huddles/" + url.PathEscape(uid) + "/connect"
}
