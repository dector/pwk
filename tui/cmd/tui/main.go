package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/dector/pwk/api"

	"pwk/tui/internal/fantail"
)

type huddleConfig = pwkapi.HuddleConfig

type wireHuddle = pwkapi.Huddle

type huddle struct {
	wireHuddle
	hasMessages *bool // Known from a history preview or chat snapshot.
}

type huddlesLoaded struct {
	request uint64
	huddles []huddle
	drafts  draftIndex
	err     error

	// Non-nil for the follow-up classification, not a replacement list.
	draftHistories *draftHistoriesLoaded
}

type model struct {
	config               userConfig
	templates            promptTemplates
	serverURL            string
	client               *pwkapi.Client
	huddles              []huddle
	subHuddleTrail       []subHuddleScope
	historyCandidates    []huddle // After repo/headless filtering, before attention and drafts.
	historyLoadRequest   uint64
	draftHistoryCancel   context.CancelFunc
	showArchived         bool
	showCompleted        bool
	showActiveOnly       bool
	draftsOnly           bool
	includeDraftOnly     bool
	showHeadless         bool
	headlessOnly         bool
	repoRoot             string
	launchCWD            string
	launchDir            string
	localProjectName     string
	showAllRepos         bool
	noRepoNotice         bool
	viewPrefix           bool
	historyDirty         bool
	historyMotto         string
	historyNotice        string
	loading              bool
	err                  error
	terminalSize         tea.WindowSizeMsg
	width                int // Layout dimensions; may be smaller than terminalSize.
	height               int
	offset               int
	form                 *createForm
	rename               *renameDialog
	selected             int
	selectUID            string
	chat                 *chatScreen
	terminalStatus       bool
	recentHuddles        []string
	attentionQueue       []string
	gitloom              *gitloomView
	gitloomNotice        string
	blackout             blackoutState
	terminalBlurred      bool
	kittyLogo            bool
	kittyLogoReady       bool
	kittyMainLogoReady   bool
	kittyLogoTries       uint8
	kittyLogoEpoch       uint64
	kittyLogoFailed      bool
	fantailEnabled       bool
	vimModeEnabled       bool
	editorDisabled       bool
	fantail              fantail.Animation
	drafts               map[string]*chatScreen
	draftStore           draftStore
	draftWrites          draftWrites
	savedDrafts          map[string]string
	draftRecovery        bool
	generation           uint64
	menuUID              string
	generalMenu          bool
	menuLevel            historyMenuLevel
	menuIndex            int
	archiving            bool
	settingHeadless      bool
	preview              historySelection
	previewWatch         *previewWatchSelection
	git                  gitStatsSelection
	workingHuddles       map[string]bool
	failedHuddles        map[string]bool
	queuedPrompts        map[string]int
	statusDisconnected   bool
	historyActivityView  *pwkapi.HuddleActivity
	historyAttention     map[string]bool
	localHuddleAttention map[string]bool

	focusView              bool
	sidebarWidthPreference int

	rateLimitTickPending     bool
	chatCountdownTickPending bool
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
	return tea.Batch(m.fetchHuddles(), sync, logo)
}

func (m model) fetchHuddles() tea.Cmd {
	options := pwkapi.ListHuddlesOptions{}
	if parent := m.subHuddleParent(); parent != "" {
		options.ParentUID = parent
		options.Archived = pwkapi.ArchivedAll
	} else {
		options.TopLevel = true
		if m.showArchived {
			options.Archived = pwkapi.ArchivedOnly
		} else if m.showCompleted {
			options.Completed = true
		}
	}
	current := options.TopLevel && !m.showArchived && !m.showCompleted
	client, store, request := m.client, m.draftStore, m.historyLoadRequest
	return func() tea.Msg {
		huddles, err := fetchHuddleList(context.Background(), client, options)
		return huddlesLoaded{
			request: request, huddles: huddles, err: err,
			drafts: store.index(current && err != nil),
		}
	}
}

func fetchHuddleList(ctx context.Context, client *pwkapi.Client, options pwkapi.ListHuddlesOptions) ([]huddle, error) {
	items, err := client.ListHuddles(ctx, options)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return nil, nil
	}
	huddles := make([]huddle, len(items))
	for i, item := range items {
		huddles[i].wireHuddle = item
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
	view := m.placeView(m.screenView())
	if m.terminalStatus {
		view.ProgramStatus = m.programStatus()
		if c := m.chat; c != nil {
			view.WindowTitle = strings.TrimSpace(plain(c.huddle.Title))
		}
	}
	return view
}

func (m model) programStatus() *tea.ProgramStatus {
	status := tea.ProgramStatus{App: "pwk", State: tea.ProgramStateIdle}
	if c := m.chat; c != nil {
		switch {
		case !c.ready:
			return nil // No current state while connecting or disconnected.
		case c.hasAnswerableQuestions():
			status.State = tea.ProgramStateBlocked
			status.Kind = tea.ProgramStatusKindQuestion
			status.Message = "Waiting for an answer in PWK"
		case c.composerBusy():
			status.State = tea.ProgramStateWorking
		}
	}
	return &status
}

func (m model) screenView() tea.View {
	if m.blackout.active {
		return m.blackoutView()
	}
	if m.gitloom != nil && m.gitloom.child != nil {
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
	args := os.Args[1:]
	vimModeEnabled, editorDisabled := true, false
features:
	for len(args) > 0 {
		switch args[0] {
		case "+f.vmod", "-f.vmod":
			vimModeEnabled = args[0] != "-f.vmod"
		case "+f.editor", "-f.editor":
			editorDisabled = args[0] == "-f.editor"
		default:
			break features
		}
		args = args[1:]
	}
	if len(args) > 0 {
		var path string
		var err error
		switch args[0] {
		case "ai":
			if len(args) != 1 {
				return fmt.Errorf("usage: %s ai", os.Args[0])
			}
			_, err := fmt.Fprint(os.Stdout, aiGuide)
			return err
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
				return fmt.Errorf("%w\nusage: %s [-p PROMPT [-m MODEL[,r=LEVEL]] [--json] [--in HUDDLE_ID] [--no-headless] [--title TITLE] | ai | +init [--no.uuid] | +config | -f.vmod | -f.editor]", err, os.Args[0])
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
	templates, err := loadPromptTemplates()
	if err != nil {
		return err
	}
	store, err := newDraftStore(serverURL)
	if err != nil {
		return err
	}
	repoRoot := currentRepoRoot()
	cwd, _ := os.Getwd()
	m := model{
		config:           config,
		templates:        templates,
		serverURL:        serverURL,
		historyMotto:     pickStartupMotto(),
		repoRoot:         repoRoot,
		launchCWD:        cwd,
		launchDir:        plain(homeRelativePath(cwd)),
		localProjectName: localProjectName(cwd, repoRoot),
		client:           client,
		draftStore:       store,
		loading:          true,
		kittyLogo:        kittyLogoSupported(),
		terminalStatus:   term.IsTerminal(os.Stdout.Fd()),
		fantailEnabled:   true, // Temporary animation preview.
		vimModeEnabled:   vimModeEnabled,
		editorDisabled:   editorDisabled,
		focusView:        true,
		width:            80,
		height:           24,
	}
	selection := &previewWatchSelection{changed: make(chan struct{}, 1)}
	m.previewWatch = selection
	statusCtx, stopStatus := context.WithCancel(context.Background())
	program := tea.NewProgram(m, tea.WithContext(statusCtx))
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		runStatusStream(statusCtx, client, selection, program.Send)
	}()
	result, err := program.Run()
	if m.terminalStatus {
		// Bubble Tea leaves program status in place when its renderer exits.
		_, _ = fmt.Fprint(os.Stdout, ansi.ClearProgramStatus)
	}
	stopStatus()
	<-statusDone
	if final, ok := result.(model); ok {
		final.stopDraftHistoryLoad()
		final.closeGitloom()
		if final.chat != nil {
			final.chat.closeComposerEditor()
			final.chat.closeChatSubHuddles()
			final.chat.disconnect()
		}
		err = errors.Join(err, final.shutdownDrafts())
	}
	return err
}

func loadClientConfig() (string, userConfig, *pwkapi.Client, error) {
	serverURL := strings.TrimRight(os.Getenv("SERVER_URL"), "/")
	if serverURL == "" {
		serverURL = "http://localhost:10789"
	}
	client, err := pwkapi.NewClient(serverURL, nil)
	if err != nil {
		return "", userConfig{}, nil, fmt.Errorf("SERVER_URL must be an HTTP(S) URL without a query or fragment")
	}
	config, err := loadUserConfig()
	if err != nil {
		return "", userConfig{}, nil, err
	}
	switch preset := os.Getenv("PWK_DEFAULT_PRESET"); preset {
	case "":
	case "bare", "basic":
		config.DefaultPreset = preset
	default:
		return "", userConfig{}, nil, fmt.Errorf("PWK_DEFAULT_PRESET must be bare or basic")
	}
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
