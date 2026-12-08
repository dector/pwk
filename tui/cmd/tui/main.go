package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type sessionConfig struct {
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	CWD           string   `json:"cwd"`
	Tools         []string `json:"tools"`
	Skills        []string `json:"skills"`
	Mode          string   `json:"mode"`
	SystemPrompt  string   `json:"system_prompt"`
	ThinkingLevel string   `json:"thinking_level"`
}

type systemNotice struct {
	ID        string    `json:"id"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type session struct {
	UID       string         `json:"uid"`
	Title     string         `json:"title"`
	CWD       string         `json:"cwd"`
	Lifecycle string         `json:"lifecycle"`
	Config    *sessionConfig `json:"config"`
	Notices   []systemNotice `json:"notices"`
}

type sessionsLoaded struct {
	sessions []session
	err      error
}

type model struct {
	serverURL       string
	client          *http.Client
	sessions        []session
	loading         bool
	err             error
	width           int
	height          int
	offset          int
	form            *createForm
	selected        int
	selectUID       string
	chat            *chatScreen
	terminalBlurred bool
	drafts          map[string]*chatScreen
	generation      uint64
	menuUID         string
	menuTitle       string
	confirmArchive  bool
	archiving       bool
}

func (m model) Init() tea.Cmd {
	return m.fetchSessions()
}

func (m model) fetchSessions() tea.Cmd {
	return func() tea.Msg {
		response, err := m.client.Get(m.serverURL + "/sessions")
		if err != nil {
			return sessionsLoaded{err: err}
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return sessionsLoaded{err: fmt.Errorf("server returned %s", response.Status)}
		}
		// Bound memory use even if the server sends an unexpectedly large list.
		const maxBody = 8 << 20
		body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
		if err != nil {
			return sessionsLoaded{err: err}
		}
		if len(body) > maxBody {
			return sessionsLoaded{err: fmt.Errorf("session list exceeds 8 MiB")}
		}
		var sessions []session
		if err := json.Unmarshal(body, &sessions); err != nil {
			return sessionsLoaded{err: fmt.Errorf("invalid session response: %w", err)}
		}
		return sessionsLoaded{sessions: sessions}
	}
}

func (m model) pageSize() int {
	return max(1, (m.height-8)/3)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case toolResultLoaded:
		return m.updateToolResult(msg)
	case dialResult, socketEvent, writeResult:
		return m.updateSocket(msg)
	case composerAnimationTick:
		return m.updateComposerAnimation(msg)
	case tea.FocusMsg, tea.BlurMsg:
		_, m.terminalBlurred = msg.(tea.BlurMsg)
		return m, m.syncComposerAnimation()
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.keepSelectionVisible()
	case sessionCreated:
		if m.form == nil {
			return m, nil
		}
		m.form.submitting = false
		m.form.err = msg.err
		if msg.err == nil {
			m.form, m.err = nil, nil
			m.sessions = slices.Insert(m.sessions, 0, msg.session)
			m.selected = 0
			m.keepSelectionVisible()
			return m.openSession(msg.session)
		}
	case tea.PasteMsg:
		if m.chat != nil {
			m.chat.insert(msg.Content)
		} else if m.form != nil && !m.form.submitting {
			m.form.insertText(msg.Content)
		}
	case sessionArchived:
		m.archiving = false
		m.menuUID, m.menuTitle = "", ""
		m.confirmArchive = false
		m.err = msg.err
		if msg.err == nil {
			m.loading = true
			return m, m.fetchSessions()
		}
	case sessionsLoaded:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			uid := m.selectUID
			if uid == "" && m.selected < len(m.sessions) {
				uid = m.sessions[m.selected].UID
			}
			m.sessions = msg.sessions
			for i, session := range m.sessions {
				if session.UID == uid {
					m.selected = i
					break
				}
			}
			m.selectUID = ""
			m.keepSelectionVisible()
		}
	case tea.MouseWheelMsg:
		if m.chat != nil {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.scrollChatAt(msg.Y, -3)
			case tea.MouseWheelDown:
				m.scrollChatAt(msg.Y, 3)
			}
		}
	case tea.KeyPressMsg:
		if m.chat != nil {
			return m.updateChatKey(msg)
		}
		if m.form != nil {
			return m.updateCreateForm(msg)
		}
		if m.menuUID != "" {
			return m.updateSessionMenu(msg)
		}
		switch msg.String() {
		case "ctrl+o":
			if !m.loading && len(m.sessions) > 0 {
				selected := m.sessions[m.selected]
				m.menuUID, m.menuTitle = selected.UID, selected.Title
				m.confirmArchive = false
			}
		case "N":
			if !m.loading {
				cwd, err := os.Getwd()
				m.form = &createForm{cwd: cwd, cursor: len([]rune(cwd)), err: err}
			}

		case "ctrl+q", "ctrl+c":
			return m, tea.Quit
		case "r":
			if !m.loading {
				m.loading, m.err = true, nil
				return m, m.fetchSessions()
			}
		case "enter":
			if !m.loading && len(m.sessions) > 0 {
				return m.openSession(m.sessions[m.selected])
			}
		case "down", "j":
			m.selected++
			m.keepSelectionVisible()
		case "up", "k":
			m.selected--
			m.keepSelectionVisible()
		}
	}
	return m, nil
}

// Treat remote strings as text, never as terminal control sequences.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(text))
}

func (m *model) keepSelectionVisible() {
	m.selected = max(0, min(m.selected, len(m.sessions)-1))
	m.offset = min(m.offset, m.selected)
	m.offset = max(m.offset, m.selected-m.pageSize()+1)
}

func (m model) View() tea.View {
	if m.chat != nil {
		view := m.chatView()
		view.MouseMode = tea.MouseModeCellMotion
		return view
	}
	if m.form != nil {
		return m.createFormView()
	}
	s := newScreen(m.width)
	s.header("Sessions", m.serverURL)
	switch {
	case m.loading:
		s.line(s.accent("◌ Loading sessions…"))
	case m.err != nil:
		s.line(s.failure(m.err))
	case len(m.sessions) == 0:
		s.line(s.bold("No sessions yet."))
		s.line(s.muted("Press ") + s.accent("N") + s.muted(" to create your first session."))
	default:
		end := min(len(m.sessions), m.offset+m.pageSize())
		for i, session := range m.sessions[m.offset:end] {
			title := s.muted("│ ") + s.bold(plain(session.Title))
			if m.offset+i == m.selected {
				title = s.accent("› " + plain(session.Title))
			}
			s.line(title + s.muted("  ["+plain(session.UID)+"] · "+plain(session.Lifecycle)))
			s.line(s.muted("│ " + plain(session.CWD)))
			s.line("")
		}
		s.line(s.muted(fmt.Sprintf("%d–%d of %d sessions", m.offset+1, end, len(m.sessions))))
	}
	s.line("")
	if m.menuUID != "" {
		s.line(s.bold(plain(m.menuTitle)))
		switch {
		case m.archiving:
			s.line(s.muted("Archiving…"))
		case m.confirmArchive:
			s.line("Archive this session? [y/n]")
		default:
			s.line(s.accent("› Archive"))
			s.help("Enter", "select", "Esc", "cancel")
		}
	} else {
		s.help("↑/↓ jk", "select", "Enter", "open", "Ctrl+O", "menu", "N", "new session", "r", "refresh", "Ctrl+Q/Ctrl+C", "quit")
	}
	return s.view()
}

func run() error {
	serverURL := strings.TrimRight(os.Getenv("SERVER_URL"), "/")
	if serverURL == "" {
		serverURL = "http://localhost:10789"
	}
	u, err := url.Parse(serverURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("SERVER_URL must be an HTTP(S) URL without a query or fragment")
	}
	m := model{
		serverURL: serverURL,
		client:    &http.Client{Timeout: 10 * time.Second},
		loading:   true,
		width:     80,
		height:    24,
	}
	result, err := tea.NewProgram(m).Run()
	if final, ok := result.(model); ok && final.chat != nil {
		final.chat.disconnect()
	}
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
