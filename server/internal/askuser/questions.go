package askuser

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/dector/kdly"
)

const Tool = "ask_user"
const AnswerPrefix = "Answers to question batch #"

type Question struct {
	Prompt      string   `json:"prompt"`
	Options     []string `json:"options"`
	Recommended []int    `json:"recommended,omitempty"` // Zero-based option indexes.
	Reason      string   `json:"reason,omitempty"`
	Assumptions []string `json:"assumptions,omitempty"`
}

func Validate(input string) error {
	questions, err := Parse(input)
	if err != nil {
		return err
	}
	for i, q := range questions {
		if q.Reason == "" {
			return fmt.Errorf("question %d needs at least one recommended option and a short reason", i+1)
		}
	}
	return nil
}

// Parse also accepts saved questions from before recommendations were required.
func Parse(input string) ([]Question, error) {
	if len(input) > 8<<10 {
		return nil, errors.New("question KDL must be at most 8 KiB")
	}
	doc, err := kdly.NewParser().WithNoTypeAnnotations().Parse(input)
	if err != nil {
		return nil, errors.New("invalid question KDL v2")
	}
	if len(doc.Nodes) == 0 {
		return nil, errors.New("include at least one question")
	}
	questions := make([]Question, 0, len(doc.Nodes))
	for i, node := range doc.Nodes {
		q, err := parseQuestion(node)
		if err != nil {
			return nil, fmt.Errorf("question %d: %w", i+1, err)
		}
		questions = append(questions, q)
	}
	return questions, nil
}

func parseQuestion(node kdly.Node) (Question, error) {
	prompt, ok := label(node)
	if node.Name != "question" || !ok || len(node.Properties) != 0 {
		return Question{}, errors.New("use a question node with quoted text")
	}
	q := Question{Prompt: prompt}
	seen := map[string]bool{}
	for _, child := range node.Children {
		text, ok := label(child)
		if !ok || len(child.Children) != 0 {
			return Question{}, errors.New("option, reason, and assumption nodes need nonempty single-line text")
		}
		switch child.Name {
		case "option":
			key := strings.ToLower(text)
			if seen[key] || key == "custom" {
				return Question{}, errors.New("option labels must be distinct; Custom is reserved")
			}
			if len(child.Properties) != 0 {
				p := child.Properties[0]
				if len(child.Properties) != 1 || p.Key != "recommended" || p.Value.Type != kdly.ValueTypeBoolean {
					return Question{}, errors.New("mark recommended options with recommended=#true")
				}
				if p.Value.Value == "true" {
					q.Recommended = append(q.Recommended, len(q.Options))
				}
			}
			seen[key] = true
			q.Options = append(q.Options, text)
		case "reason":
			if len(child.Properties) != 0 || q.Reason != "" {
				return Question{}, errors.New("use one reason node with only its text")
			}
			q.Reason = text
		case "assumption":
			if len(child.Properties) != 0 || len(q.Assumptions) >= 3 {
				return Question{}, errors.New("use up to three assumption nodes with only their text")
			}
			q.Assumptions = append(q.Assumptions, text)
		default:
			return Question{}, errors.New("use only option, reason, and assumption nodes inside a question")
		}
	}
	if len(q.Options) == 0 {
		return Question{}, errors.New("include at least one option")
	}
	if q.Reason != "" || len(q.Recommended) > 0 || len(q.Assumptions) > 0 {
		if q.Reason == "" || len(q.Recommended) == 0 {
			return Question{}, errors.New("include at least one recommended option and a short reason")
		}
	}
	return q, nil
}

func label(node kdly.Node) (string, bool) {
	if len(node.Arguments) != 1 || node.Arguments[0].Type != kdly.ValueTypeString {
		return "", false
	}
	value := strings.TrimSpace(node.Arguments[0].Value)
	return value, value != "" && strings.IndexFunc(value, unicode.IsControl) == -1
}
