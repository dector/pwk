package main

import "net/http"

// Keep in sync with the TUI. Bump only for breaking changes to HTTP or chat.
const (
	protocolVersionHeader = "PWK-Protocol-Version"
	protocolVersion       = "1"
)

func requireProtocolVersion(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(protocolVersionHeader, protocolVersion)
		w.Header().Add("Vary", protocolVersionHeader)
		versions := r.Header.Values(protocolVersionHeader)
		if len(versions) != 1 || versions[0] != protocolVersion {
			http.Error(w, "Incompatible protocol: server requires "+protocolVersionHeader+": "+protocolVersion+". Update the older client or server.", http.StatusConflict)
			return
		}
		next.ServeHTTP(w, r)
	})
}
