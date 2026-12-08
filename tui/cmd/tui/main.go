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
	CreatedAt time.Time      `json:"created_at"`
}

type sessionsLoaded struct {
	sessions []session
	err      error
}

type model struct {
	serverURL       string
	client          *http.Client
	sessions        []session
	showArchived    bool
	archivePrefix   bool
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
	kittyLogo       bool
	kittyLogoReady  bool
	kittyLogoQueued bool
	drafts          map[string]*chatScreen
	generation      uint64
	menuUID         string
	menuTitle       string
	menuIndex       int
	confirmArchive  bool
	archiving       bool
	preview         historySelection
	git             gitStatsSelection
	workingSessions map[string]bool
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetchSessions(), m.fetchWorkingSessions())
}

func (m model) fetchSessions() tea.Cmd {
	endpoint := m.serverURL + "/sessions"
	if m.showArchived {
		endpoint += "?archived=true"
	}
	return func() tea.Msg {
		response, err := m.client.Get(endpoint)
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

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyboardEnhancementsMsg:
		// The renderer queries this in its first frame, after entering the
		// alternate screen. Upload here so the main screen can use the image.
		cmd := m.queueKittyLogo()
		return m, cmd
	case tea.RawMsg:
		if _, ok := msg.Msg.(kittyLogoUpload); ok {
			// Bubble Tea queues the upload before drawing this updated view.
			m.kittyLogoReady = true
		}
	case tea.ColorProfileMsg:
		// The placeholders need their indexed foreground color intact.
		m.kittyLogo = m.kittyLogo && msg.Profile.Convert(ansi.IndexedColor(kittyLogoID)) == ansi.IndexedColor(kittyLogoID)
	case historyWorkingTick:
		if m.chat == nil && m.form == nil {
			return m, m.fetchWorkingSessions()
		}
		return m, nextHistoryWorkingTick()
	case historyWorkingLoaded:
		wasWorking := m.selectedSessionWorking()
		m.workingSessions = msg.sessions
		var refresh tea.Cmd
		if m.chat == nil && m.form == nil && !m.loading && (wasWorking || m.selectedSessionWorking() || m.preview.Activity != nil) {
			refresh = m.requestHistoryPreview(true)
		}
		return m, tea.Batch(nextHistoryWorkingTick(), refresh)
	case historyPreviewLoaded:
		if msg.request == m.preview.request && m.preview.cancel != nil {
			refreshing := m.preview.refreshing
			m.preview.stop()
			if msg.err == nil || !refreshing {
				m.preview.historyPreview, m.preview.err = msg.preview, msg.err
			}
		}
	case gitStatsLoaded:
		if msg.request == m.git.request && m.git.cancel != nil {
			m.git.stop()
			m.git.stats = msg.stats
		}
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
			if p := m.chat.palette; p != nil {
				if p.searching {
					p.setQuery(p.query + plain(msg.Content))
				}
			} else if !m.chat.showShortcuts {
				m.chat.insert(msg.Content)
			}
		} else if m.form != nil && !m.form.submitting {
			m.form.insertText(msg.Content)
		}
	case chatArchived:
		c := m.chat
		if c == nil || c.session.UID != msg.uid || c.palette == nil || !c.palette.archiving {
			return m, nil
		}
		c.palette = nil
		if msg.err != nil {
			c.notice = msg.err.Error()
			return m, nil
		}
		c.disconnect()
		m.chat = nil
		return m.refreshHistory()
	case sessionArchived:
		m.archiving = false
		m.closeSessionMenu()
		m.err = msg.err
		if msg.err == nil {
			return m.refreshHistory()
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
			cmd := m.loadHistorySelection()
			return m, cmd
		}
	case tea.MouseWheelMsg:
		if m.chat != nil && m.chat.palette == nil {
			delta := 0
			switch msg.Button {
			case tea.MouseWheelUp:
				delta = -3
			case tea.MouseWheelDown:
				delta = 3
			}
			if m.chat.showShortcuts {
				m.scrollShortcuts(delta)
			} else if delta != 0 {
				m.scrollChatAt(msg.Y, delta)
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
		key := msg.String()
		archivePrefix := m.archivePrefix
		m.archivePrefix = false
		switch key {
		case "v":
			m.archivePrefix = !m.loading && !m.archiving && !m.showArchived
		case "a":
			if archivePrefix && !m.loading && !m.archiving {
				return m.switchHistory(true)
			}
		case "esc":
			if m.showArchived && !m.loading {
				return m.switchHistory(false)
			}
		case sessionMenuKey:
			if !m.showArchived && !m.loading && !m.archiving && len(m.sessions) > 0 {
				selected := m.sessions[m.selected]
				m.menuUID, m.menuTitle = selected.UID, selected.Title
			}
		case "N":
			if !m.loading && !m.showArchived {
				cwd, err := os.Getwd()
				m.form = &createForm{cwd: cwd, cursor: len([]rune(cwd)), err: err}
			}

		case "ctrl+q", "ctrl+c":
			m.git.stop()
			return m, tea.Quit
		case "r":
			if !m.loading {
				return m.refreshHistory()
			}
		case "enter":
			if !m.loading && len(m.sessions) > 0 {
				return m.openSession(m.sessions[m.selected])
			}
		case "down", "j", "up", "k":
			if m.loading {
				return m, nil
			}
			previous := m.selected
			if msg.String() == "down" || msg.String() == "j" {
				m.selected++
			} else {
				m.selected--
			}
			m.keepSelectionVisible()
			if m.selected != previous {
				cmd := m.loadHistorySelection()
				return m, cmd
			}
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
	m.offset = min(m.offset, m.selected, max(0, len(m.sessions)-m.pageSize()))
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
	return m.historyView()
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
		kittyLogo: kittyLogoSupported(),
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
