package huddles

import (
	"encoding/json"
	"io"
	"net/http"
)

func (h *Chat) sameBoot(r *http.Request) bool {
	ids := r.Header.Values("PWK-Boot-ID")
	return h.bootID != "" && len(ids) == 1 && ids[0] == h.bootID
}

// CheckCapabilities evaluates server capabilities without opening a huddle.
func (h *Chat) CheckCapabilities(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Checks []string `json:"checks"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || len(input.Checks) == 0 {
		writeError(w, http.StatusBadRequest, "body must contain a non-empty checks array")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return
	}
	results := make(map[string]bool, len(input.Checks))
	for _, check := range input.Checks {
		switch check {
		case "same_boot":
			results[check] = h.sameBoot(r)
		default:
			results[check] = false
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Results map[string]bool `json:"results"`
	}{results})
}
