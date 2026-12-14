package huddles

import (
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestSetModelIDPreservesProviderPrefix(t *testing.T) {
	const id = "pwk/sol-6.2+auto"
	old := durable.Config{Model: "old", ThinkingLevel: "medium"}
	for option, want := range map[string]string{"model": "sol-6.2+auto", "model-id": id} {
		got, ghost, err := parseSettings("/set "+option+" "+id, old)
		if err != nil || ghost || got.Model != want || got.ThinkingLevel != old.ThinkingLevel {
			t.Fatalf("/set %s: got %+v, ghost=%v, err=%v", option, got, ghost, err)
		}
	}
}
