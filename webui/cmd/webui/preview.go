package main

import (
	"log"
	"net/http"

	pwkapi "github.com/dector/pwk/api"
	"github.com/dector/pwk/webui/internal/pages"
	"github.com/starfederation/datastar-go/datastar"
)

func huddlePreview(client *pwkapi.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		preview, err := client.HistoryExcerpts(r.Context(), r.PathValue("uid"))
		if r.Context().Err() != nil {
			return
		}
		var problem string
		if err != nil {
			log.Printf("load huddle preview: %v", err)
			problem = "Could not load the huddle preview."
		}

		sse := datastar.NewSSE(w, r)
		if err := sse.PatchElementTempl(pages.HuddlePreview(preview, problem)); err != nil && r.Context().Err() == nil {
			log.Printf("send huddle preview: %v", err)
		}
	}
}
