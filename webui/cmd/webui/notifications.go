package main

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	apiv2 "github.com/dector/pwk/api/v2"
)

func desktopNotifications(client *apiv2.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		browser, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer browser.CloseNow()
		ctx, cancel := context.WithCancel(browser.CloseRead(r.Context()))
		defer cancel()

		dialCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		upstream, err := client.ConnectNotifications(dialCtx, apiv2.ReplyReady, apiv2.RunFailed)
		stop()
		if err != nil {
			_ = browser.Close(websocket.StatusTryAgainLater, "notification server unavailable")
			return
		}
		defer upstream.Close()
		write := func(frame any) error {
			writeCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			defer stop()
			return wsjson.Write(writeCtx, browser, frame)
		}
		if write(struct {
			Ready bool `json:"ready"`
		}{true}) != nil {
			return
		}

		// The server's pings stop at the relay. Keep the browser hop alive too.
		go func() {
			heartbeat := time.NewTicker(20 * time.Second)
			defer heartbeat.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-heartbeat.C:
					pingCtx, stop := context.WithTimeout(ctx, 5*time.Second)
					err := browser.Ping(pingCtx)
					stop()
					if err != nil {
						cancel()
						return
					}
				}
			}
		}()

		for {
			event, err := upstream.Read(ctx)
			if err != nil || write(event) != nil {
				return
			}
		}
	}
}
