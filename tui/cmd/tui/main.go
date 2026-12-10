package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"pwk/tui/internal/fantail"
)

type huddleConfig struct {
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	CWD           string   `json:"cwd"`
	ProjectName   string   `json:"project_name"`
	ProjectUUID   string   `json:"project_uuid"`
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

type huddle struct {
	UID            string         `json:"uid"`
	Title          string         `json:"title"`
	CWD            string         `json:"cwd"`
	Lifecycle      string         `json:"lifecycle"`
	Completed      bool           `json:"completed"`
	ParentUID      string         `json:"parent_uid"`
	ChildCount     int            `json:"child_count"`
	Archived       bool           `json:"archived"`
	Headless       bool           `json:"headless"`
	NeedsAttention bool           `json:"needs_attention"`
	Config         *huddleConfig  `json:"config"`
	ProjectWarning string         `json:"project_warning"`
	Notices        []systemNotice `json:"notices"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	hasMessages    *bool          // Known from a history preview or chat snapshot.
}

type huddlesLoaded struct {
	huddles []huddle
	err     error
}

type model struct {
	config             userConfig
	serverURL          string
	client             *http.Client
	huddles            []huddle
	subHuddleTrail     []subHuddleScope
	historyCandidates  []huddle // After repo/headless filtering, before attention and drafts.
	showArchived       bool
	showCompleted      bool
	showActiveOnly     bool
	draftsOnly         bool
	includeDraftOnly   bool
	showHeadless       bool
	headlessOnly       bool
	repoRoot           string
	showAllRepos       bool
	noRepoNotice       bool
	viewPrefix         bool
	historyDirty       bool
	historyMotto       string
	loading            bool
	err                error
	width              int
	height             int
	offset             int
	form               *createForm
	rename             *renameDialog
	selected           int
	selectUID          string
	chat               *chatScreen
	gitloom            *gitloomView
	blackout           blackoutState
	terminalBlurred    bool
	kittyLogo          bool
	kittyLogoReady     bool
	kittyMainLogoReady bool
	kittyLogoTries     uint8
	kittyLogoEpoch     uint64
	kittyLogoFailed    bool
	fantailEnabled     bool
	fantail            fantail.Animation
	drafts             map[string]*chatScreen
	draftStore         draftStore
	savedDrafts        map[string]string
	draftRecovery      bool
	generation         uint64
	menuUID            string
	generalMenu        bool
	menuGo             bool
	menuIndex          int
	confirmArchive     bool
	archiving          bool
	preview            historySelection
	git                gitStatsSelection
	workingHuddles     map[string]bool
	failedHuddles      map[string]bool
	queuedPrompts      map[string]int

	sidebarWidthPreference int

	rateLimitTickPending  bool
	usageLimitTickPending bool
}

func (m model) Init() tea.Cmd {
	var sync tea.Cmd
	if m.draftStore != "" {
		sync = nextDraftSyncTick()
	}
	var logo tea.Cmd
	if m.kittyLogo {
		// If the terminal never answers the initial keyboard query, try the upload anyway.
		logo = (kittyLogoTimeout{}).wait()
	}
	return tea.Batch(m.fetchHuddles(), m.fetchWorkingHuddles(), sync, logo)
}

func (m model) fetchHuddles() tea.Cmd {
	query := url.Values{}
	if parent := m.subHuddleParent(); parent != "" {
		query.Set("parent_uid", parent)
		query.Set("archived", "all")
	} else {
		query.Set("top_level", "true")
		if m.showArchived {
			query.Set("archived", "true")
		} else if m.showCompleted {
			query.Set("completed", "true")
		}
	}
	endpoint := m.serverURL + "/huddles?" + query.Encode()
	var openDrafts map[string]string
	if m.subHuddleParent() == "" && !m.showArchived && !m.showCompleted {
		openDrafts = make(map[string]string, len(m.drafts))
		for uid, chat := range m.drafts {
			openDrafts[uid] = chat.draft
		}
	}
	return func() tea.Msg {
		huddles, err := fetchHuddleList(context.Background(), m.client, endpoint)
		if err != nil {
			return huddlesLoaded{err: err}
		}
		if openDrafts != nil {
			drafts, _ := m.draftStore.index()
			if drafts == nil {
				drafts = openDrafts
			} else {
				for uid, draft := range openDrafts {
					drafts[uid] = draft
				}
			}
			m.checkDraftHistories(huddles, drafts)
		}
		return huddlesLoaded{huddles: huddles}
	}
}

func fetchHuddleList(ctx context.Context, client *http.Client, endpoint string) ([]huddle, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server returned %s", response.Status)
	}
	// Bound memory use even if the server sends an unexpectedly large list.
	const maxBody = 8 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("huddle list exceeds 8 MiB")
	}
	var huddles []huddle
	if err := json.Unmarshal(body, &huddles); err != nil {
		return nil, fmt.Errorf("invalid huddle response: %w", err)
	}
	return huddles, nil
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
	m.selected = max(0, min(m.selected, len(m.huddles)-1))
	m.offset = min(m.offset, m.selected, max(0, len(m.huddles)-m.pageSize()))
	m.offset = max(m.offset, m.selected-m.pageSize()+1)
}

func (m model) View() tea.View {
	if m.blackout.active {
		return m.blackoutView()
	}
	if m.gitloom != nil {
		view := m.gitloom.child.View()
		view.AltScreen, view.ReportFocus = true, true
		return view
	}
	if m.chat != nil {
		if m.chat.draftReview != nil {
			return m.draftReviewView()
		}
		if peek := m.chat.subHuddlePeek(); peek != nil {
			return m.subHuddlePeekView(peek)
		}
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
	if args := os.Args[1:]; len(args) > 0 {
		var path string
		var err error
		switch args[0] {
		case "+init":
			noUUID := len(args) == 2 && args[1] == "--no.uuid"
			if len(args) != 1 && !noUUID {
				return fmt.Errorf("usage: %s +init [--no.uuid]", os.Args[0])
			}
			path, err = initProjectConfig(noUUID)
		case "+config":
			if len(args) != 1 {
				return fmt.Errorf("usage: %s +config", os.Args[0])
			}
			path, err = initUserConfig()
		default:
			options, err := parseHeadlessArgs(args)
			if err != nil {
				return fmt.Errorf("%w\nusage: %s [-p PROMPT [-m MODEL[,r=LEVEL]] [--json] [--in HUDDLE_ID] | +init [--no.uuid] | +config]", err, os.Args[0])
			}
			return runHeadlessCommand(options)
		}
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	}

	serverURL, config, client, err := loadClientConfig()
	if err != nil {
		return err
	}
	store, err := newDraftStore(serverURL)
	if err != nil {
		return err
	}
	m := model{
		config:         config,
		serverURL:      serverURL,
		historyMotto:   pickStartupMotto(),
		repoRoot:       currentRepoRoot(),
		client:         client,
		draftStore:     store,
		loading:        true,
		kittyLogo:      kittyLogoSupported(),
		fantailEnabled: true, // Temporary animation preview.
		width:          80,
		height:         24,
	}
	result, err := tea.NewProgram(m).Run()
	if final, ok := result.(model); ok {
		final.closeGitloom()
		if final.chat != nil {
			final.chat.closeChatSubHuddles()
			final.chat.disconnect()
		}
		final.flushDrafts()
		for _, c := range final.drafts {
			if c.draftDirty {
				final.saveDraft(c)
				err = errors.Join(err, c.draftErr)
			}
		}
	}
	return err
}

func loadClientConfig() (string, userConfig, *http.Client, error) {
	serverURL := strings.TrimRight(os.Getenv("SERVER_URL"), "/")
	if serverURL == "" {
		serverURL = "http://localhost:10789"
	}
	u, err := url.Parse(serverURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", userConfig{}, nil, fmt.Errorf("SERVER_URL must be an HTTP(S) URL without a query or fragment")
	}
	config, err := loadUserConfig()
	if err != nil {
		return "", userConfig{}, nil, err
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: protocolTransport{}}
	return serverURL, config, client, nil
}

func main() {
	if err := run(); err != nil {
		var reported reportedHeadlessError
		if !errors.As(err, &reported) {
			fmt.Fprintln(os.Stderr, err)
		}
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		os.Exit(1)
	}
}
