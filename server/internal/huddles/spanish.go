package huddles

import "strings"

const spanishGuidance = "Help me learn Spanish: In each reply, replace five words with their Spanish\n" +
	"equivalents across three prose sentences. Format each as *palabra*.\n" +
	"Leave code unchanged. In short replies, use fewer Spanish words rather than\n" +
	"adding sentences just to meet the target. After all other content, repeat the\n" +
	"Spanish words and their English translations in one Markdown blockquote, using\n" +
	"the format `palabra` (word) and the order in which the words first appeared."

const spanishSection = "<pwk-spanish>\n" + spanishGuidance + "\n</pwk-spanish>\n\n"

var legacySpanishBlock = "- " + strings.ReplaceAll(spanishGuidance, "\n", "\n  ")

// Started huddles have a frozen copy of AGENTS.md. Migrate only the exact old
// rule in the home guidance, leaving project files and the rest of the prompt intact.
func legacySpanishOffset(prompt string) int {
	const homeHeader = "\n\n--- \"~/AGENTS.md\" ---\n\n"
	_, home, found := strings.Cut(prompt, homeHeader)
	if !found {
		return -1
	}
	base := len(prompt) - len(home)
	home, _, _ = strings.Cut(home, "\n\n--- ")
	home, _, _ = strings.Cut(home, skillCatalogIntro)
	if strings.HasPrefix(home, legacySpanishBlock+"\n") || home == legacySpanishBlock {
		return base
	}
	if offset := strings.Index(home+"\n", "\n"+legacySpanishBlock+"\n"); offset >= 0 {
		return base + offset + 1
	}
	return -1
}

func spanishEnabled(prompt string) bool {
	return strings.HasPrefix(prompt, spanishSection) || legacySpanishOffset(prompt) >= 0
}

func withSpanish(prompt string, enabled bool) string {
	prompt = strings.TrimPrefix(prompt, spanishSection)
	if i := legacySpanishOffset(prompt); i >= 0 {
		prompt = prompt[:i] + strings.TrimPrefix(prompt[i+len(legacySpanishBlock):], "\n")
	}
	if enabled {
		return spanishSection + prompt
	}
	return prompt
}
