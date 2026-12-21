//go:build !js

package desktop

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"
)

type serverReachability uint8

const (
	serverChecking serverReachability = iota
	serverReachable
	serverUnreachable
)

func (app *desktopApp) showStartup(w *gui.Window) {
	app.serverStatuses = make(map[string]serverReachability, len(app.servers))
	w.SetView(app.startupView)
	if len(app.servers) == 0 {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	app.cancelServerChecks = cancel
	for _, server := range app.servers {
		go func() {
			status := serverUnreachable
			if pingLinkServer(ctx, server.baseURL) {
				status = serverReachable
			}
			if ctx.Err() != nil {
				return
			}
			w.QueueCommand(func(w *gui.Window) {
				if ctx.Err() == nil {
					app.serverStatuses[server.uid] = status
					w.InvalidateLayout()
				}
			})
		}()
	}
}

const linkServerPingDebounce = 300 * time.Millisecond

var linkServerPingClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (draft *linkServerDraft) editURL(text string, event gui.EventCtx) {
	if text == draft.url {
		return
	}
	draft.url = text
	if draft.cancelPing != nil {
		draft.cancelPing()
		draft.cancelPing = nil
	}
	w := event.Window
	if draft.verifiedURL != "" || draft.saveError != "" {
		draft.verifiedURL = ""
		draft.saveError = ""
		w.InvalidateLayout()
	}
	baseURL := linkServerBaseURL(text)
	if baseURL == "" {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	draft.cancelPing = cancel
	go func() {
		timer := time.NewTimer(linkServerPingDebounce)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if !pingLinkServer(ctx, baseURL) {
			return
		}
		w.QueueCommand(func(w *gui.Window) {
			// An edit can cancel this result even after the response arrived.
			if ctx.Err() == nil {
				draft.verifiedURL = baseURL
				w.InvalidateLayout()
			}
		})
	}()
}

func linkServerBaseURL(text string) string {
	text = strings.TrimSpace(text)
	if strings.ContainsAny(text, "?#") {
		return ""
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return ""
	}
	if !validLinkServerHost(u.Host, u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ""
		}
	}
	if !strings.HasPrefix(u.Host, "[") {
		u.Host = strings.ToLower(u.Host)
	}
	u.Path = ""
	return u.String()
}

var linkServerDNSLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validLinkServerHost(authority, host string) bool {
	if strings.Contains(host, ":") || strings.HasPrefix(authority, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && strings.HasPrefix(authority, "[")
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !linkServerDNSLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func pingLinkServer(ctx context.Context, baseURL string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v3/ping", nil)
	if err != nil {
		return false
	}
	resp, err := linkServerPingClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
