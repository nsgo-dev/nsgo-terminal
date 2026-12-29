package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/hostconn"
	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/osc"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	segjson "github.com/segmentio/encoding/json"
)

// SidebarTab selects the sidebar mode.
type SidebarTab string

const (
	SidebarSessions SidebarTab = "sessions"
	SidebarActivity SidebarTab = "activity"
)

// ActivitySort selects activity sorting mode.
type ActivitySort string

const (
	ActivityBySession  ActivitySort = "by_session"
	ActivityByPriority ActivitySort = "by_priority"
)

// SettingsCategory selects the active category tab in the Settings modal.
type SettingsCategory string

const (
	SettingsInterface     SettingsCategory = "interface"
	SettingsThemes        SettingsCategory = "themes"
	SettingsTerminal      SettingsCategory = "terminal"
	SettingsNotifications SettingsCategory = "notifications"
	SettingsAgents        SettingsCategory = "agents"
	SettingsHosts         SettingsCategory = "hosts"
	SettingsDevices       SettingsCategory = "devices"
	SettingsKeybindings   SettingsCategory = "keybindings"
)

// CopyModeState tracks Vim-style copy mode inside a terminal block.
type CopyModeState struct {
	Active    bool
	Mode      string // "normal", "visual", "line"
	Lines     []string
	Row       int
	Col       int
	AnchorRow int
	AnchorCol int
}

// BlockState holds live runtime state for one terminal or built-in non-terminal pane/block.
type BlockState struct {
	BlockID        string
	Label          string
	Flavor         string // ""/"terminal", "browser", "diff", "markdown", "file"
	URL            string
	FilePath       string
	DiffSource     string
	SessionID      string // the host app's name for the session, when it provides one
	Conn           *hostconn.Conn
	Link           hostconn.State
	LinkError      string
	orNew          bool // a new session will do when SessionID is gone
	Title          string
	Named          bool   // Title was given by the host app or the user and wins over the program's
	programTitle   string // what the program called itself while Named
	Pwd            string
	ShellPID       int
	GitBranch      string
	GitDirty       bool
	Unread         bool
	AgentSessionID string
	QueuedPrompts  []protocol.QueuedPrompt
	Status         protocol.ProgramStatus
	Exited         bool
	ExitCode       int
	Terminal       *terminal.Terminal
	Ref            *terminal.Ref
	OSCParser      *osc.Parser
	AgentDetector  *agent.Detector

	FindOpen     bool
	FindQuery    string
	SearchStatus terminal.SearchStatus
	CopyMode     CopyModeState
	ReadOnly     bool
	CreatedAt    time.Time
}

// WindowState represents one tab/window inside a session.
type WindowState struct {
	WindowID  string
	Label     string
	Unread    bool
	Muted     bool
	Broadcast bool
	ColorTag  string // "", "blue", "green", "amber", "rose", "purple", "cyan"
	Layout    *layout.WindowLayout
}

// SessionState represents one Weft session containing tabs/windows.
type SessionState struct {
	SessionID      string
	Label          string
	ActiveWindowID string
	Windows        []*WindowState
}

// UndoEntry captures a closed pane or tab for session.undo_close.
type UndoEntry struct {
	SessionID string
	WindowID  string
	Label     string
	IsTab     bool
	Direction layout.Direction

	// What was closed and where, when the host app provides the sessions: they may still run.
	Panes  []BlockSpec
	Window *WindowState
	Index  int
}

// Options configures a new Store instance.
type Options struct {
	ServerAddr        string
	ServerToken       string
	DemoMode          bool
	ConfigPath        string
	AppleKeys         *bool
	OnNewWindow       func()
	EnsureLocalServer func() bool

	// AppName replaces "Weft" wherever the product is named.
	AppName string
	// Defaults changes the settings a new user starts with.
	Defaults func(*Settings)
	// Localize changes the UI strings.
	Localize func(*i18n.Strings)
	// Allow tells which actions, by canonical name, exist. All do when it is nil.
	Allow func(action string) bool
	// NoAgents leaves out the detection of coding agents, NoLua the Lua configuration.
	NoAgents bool
	NoLua    bool
	Commands []HostCommand
	// Panes are the kinds of pane the host app renders, by flavor.
	Panes map[string]HostPane
	// Open provides terminal sessions instead of Weft's own backends.
	Open hostconn.OpenFunc
	// OnClose runs when a pane that may have a session of the host app was closed.
	OnClose func(*BlockState)
	// OnOrphan reports, from any goroutine, a new session that opened as the Store was closed, which no saved layout names.
	OnOrphan func(sessionID string)
	// Restore builds what the Store starts with instead of a new terminal. It may set ActiveSessionID.
	Restore func(*Store) []*SessionState
	// OnStart runs when the Store of a window is ready.
	OnStart func(*Store)
	// Embed makes the Store a component of a host app.
	Embed *Embedding
}

// Store is the central reactive state store for Weft Terminal.
type Store struct {
	cx   *core.Scope
	opts Options

	mu      sync.Mutex
	backend Backend
	unsubEv func()

	// Core reactive signals
	Rev               *core.Signal[uint64]
	StatusRev         *core.Signal[uint64]
	KeymapRev         *core.Signal[uint64]
	ActiveSessionID   *core.Signal[string]
	SidebarOpen       *core.Signal[bool]
	SidebarWidth      *core.Signal[float64]
	SidebarTab        *core.Signal[SidebarTab]
	ActivitySort      *core.Signal[ActivitySort]
	SidebarFilter     *core.Signal[string]
	PaletteOpen       *core.Signal[bool]
	SettingsOpen      *core.Signal[bool]
	SettingsCategory  *core.Signal[SettingsCategory]
	ActiveMode        *core.Signal[string]
	PendingChord      *core.Signal[[]string]
	KeyHints          *core.Signal[[]config.KeyHint]
	ToastMessage      *core.Signal[string]
	Settings          *core.Signal[Settings]
	ConnectedHostID   *core.Signal[string]
	ConnectedHostName *core.Signal[string]
	ConnectionStatus  *core.Signal[string]

	// Desktop QR Pairing & Mobile Pairing Hub signals
	PairModalOpen   *core.Signal[bool]
	PairingStatus   *core.Signal[*protocol.PairingStatus]
	PairingError    *core.Signal[string]
	MobileTab       *core.Signal[string]
	MobilePairBusy  *core.Signal[bool]
	MobilePairCode  *core.Signal[string]
	MobilePairHost  *core.Signal[string]
	MobilePairError *core.Signal[string]
	PairedHosts     *core.Signal[[]SavedPairedHost]

	// Mainstream flagship terminal drawers, overlays, snippets & inline rename
	SnippetsOpen      *core.Signal[bool]
	QuickSelectOpen   *core.Signal[bool]
	InspectorOpen     *core.Signal[bool]
	Snippets          *core.Signal[[]Snippet]
	RenamingWindowID  *core.Signal[string]
	RenamingSessionID *core.Signal[string]
	ListeningPorts    *core.Signal[[]protocol.PortInfo]
	AgentInbox        *core.Signal[[]protocol.AgentMessage]
	QuickTerminalOpen *core.Signal[bool]
	OnQuickTerminal   func()

	// Structured domain state (mutated on UI thread, notifications via Rev/StatusRev)
	Sessions          []*SessionState
	Blocks            map[string]*BlockState
	CollapsedSessions map[string]bool
	Hosts             []protocol.HostConfig
	UndoStack         []UndoEntry
	FocusHistory      []string

	// Config & Keymap engine
	configMgr          *config.Manager
	matcher            *config.Matcher
	persistedHosts     *core.Persisted[[]SavedPairedHost]
	persistedSnippets  *core.Persisted[[]Snippet]
	persistedSettings  *core.Persisted[PersistedSettings]
	paletteMemo        *core.Memo[theme.ChromePalette]
	stringsMemo        *core.Memo[i18n.Strings]
	pairCancel         context.CancelFunc
	reconnectCancel    context.CancelFunc
	lastRemoteAddr     string
	lastRemoteToken    string
	lastRemoteName     string
	remoteSyncMu       sync.Mutex
	remoteSyncPending  bool
	inFlightSyncs      atomic.Int32
	syncEpoch          atomic.Uint64
	allowRemoteControl atomic.Bool
	closed             atomic.Bool

	sessionSeq int
	tabSeq     int
	blockSeq   int
	toastSeq   uint64

	opening  *BlockState // the block whose terminal the backend is opening
	nextSpec *BlockSpec  // what the next pane shows, from OpenWith
	keyboard string      // the pane whose terminal has the keyboard focus
	opened   string      // the pane OpenWith opened

	autoFocus bool // panes of an embedded Store take the focus as they mount
	hadFocus  bool // an embedded Store had the focus before a change of this turn, which may mount its panes anew
	focusAway bool // a new tab takes the place of one that did not have the focus
}

// NewStore initializes a Store bound to cx, booting either ClientBackend or LocalBackend.
func NewStore(cx *core.Scope, opts Options) *Store {
	var (
		persistedHosts    *core.Persisted[[]SavedPairedHost]
		persistedSnippets *core.Persisted[[]Snippet]
		savedHosts        []SavedPairedHost
		savedSnippets     []Snippet
	)
	if opts.Embed == nil {
		persistedHosts = core.NewPersisted[[]SavedPairedHost](cx, "weft.paired_hosts", nil, core.PersistOptions{Version: 1})
		savedHosts = append(savedHosts, persistedHosts.GetUntracked()...)
		persistedSnippets = core.NewPersisted[[]Snippet](cx, "weft.snippets", DefaultSnippets(), core.PersistOptions{Version: 1})
		savedSnippets = append(savedSnippets, persistedSnippets.GetUntracked()...)
		if len(savedSnippets) == 0 {
			savedSnippets = DefaultSnippets()
		}
	}

	initSettings := DefaultSettings()
	if opts.Defaults != nil {
		opts.Defaults(&initSettings)
	}
	initSidebarWidth := DefaultSidebarWidth
	var persistedSettings *core.Persisted[PersistedSettings]
	if !opts.DemoMode && opts.Embed == nil {
		persistedSettings = core.NewPersisted[PersistedSettings](cx, "weft.settings", initSettings.ToPersisted(DefaultSidebarWidth), core.PersistOptions{Version: 1})
		defaults := initSettings
		initSettings, initSidebarWidth = ApplyPersisted(persistedSettings.GetUntracked())
		initSettings.CustomDark, initSettings.CustomDarkFor = defaults.CustomDark, defaults.CustomDarkFor
		initSettings.CustomLight, initSettings.CustomLightFor = defaults.CustomLight, defaults.CustomLightFor
	}

	s := &Store{
		cx:                cx,
		opts:              opts,
		Rev:               core.NewSignal(cx, uint64(0)),
		StatusRev:         core.NewSignal(cx, uint64(0)),
		KeymapRev:         core.NewSignal(cx, uint64(0)),
		ActiveSessionID:   core.NewSignal(cx, ""),
		SidebarOpen:       core.NewSignal(cx, true),
		SidebarWidth:      core.NewSignal(cx, initSidebarWidth),
		SidebarTab:        core.NewSignal(cx, SidebarSessions),
		ActivitySort:      core.NewSignal(cx, ActivityBySession),
		SidebarFilter:     core.NewSignal(cx, ""),
		PaletteOpen:       core.NewSignal(cx, false),
		SettingsOpen:      core.NewSignal(cx, false),
		SettingsCategory:  core.NewSignal(cx, SettingsInterface),
		ActiveMode:        core.NewSignal(cx, ""),
		PendingChord:      core.NewSignalFunc[[]string](cx, nil, nil),
		KeyHints:          core.NewSignalFunc[[]config.KeyHint](cx, nil, nil),
		ToastMessage:      core.NewSignal(cx, ""),
		Settings:          core.NewSignalFunc(cx, initSettings, nil),
		ConnectedHostID:   core.NewSignal(cx, "local"),
		ConnectedHostName: core.NewSignal(cx, "Local"),
		ConnectionStatus:  core.NewSignal(cx, "connected"),

		PairModalOpen:     core.NewSignal(cx, false),
		PairingStatus:     core.NewSignalFunc[*protocol.PairingStatus](cx, nil, nil),
		PairingError:      core.NewSignal(cx, ""),
		MobileTab:         core.NewSignal(cx, "terminal"),
		MobilePairBusy:    core.NewSignal(cx, false),
		MobilePairCode:    core.NewSignal(cx, ""),
		MobilePairHost:    core.NewSignal(cx, ""),
		MobilePairError:   core.NewSignal(cx, ""),
		PairedHosts:       core.NewSignalFunc(cx, savedHosts, nil),
		persistedHosts:    persistedHosts,
		SnippetsOpen:      core.NewSignal(cx, false),
		QuickSelectOpen:   core.NewSignal(cx, false),
		InspectorOpen:     core.NewSignal(cx, false),
		Snippets:          core.NewSignalFunc(cx, savedSnippets, nil),
		persistedSnippets: persistedSnippets,
		persistedSettings: persistedSettings,
		RenamingWindowID:  core.NewSignal(cx, ""),
		RenamingSessionID: core.NewSignal(cx, ""),
		ListeningPorts:    core.NewSignalFunc[[]protocol.PortInfo](cx, nil, nil),
		AgentInbox:        core.NewSignalFunc[[]protocol.AgentMessage](cx, nil, nil),
		QuickTerminalOpen: core.NewSignal(cx, false),

		Blocks:            make(map[string]*BlockState),
		CollapsedSessions: make(map[string]bool),
		Hosts: []protocol.HostConfig{
			{HostID: "local", Name: "Local", Kind: "local", Address: "local"},
		},
	}

	s.allowRemoteControl.Store(initSettings.AllowRemoteControl)

	s.paletteMemo = core.NewMemo(cx, func() theme.ChromePalette {
		st := s.Settings.Get()
		dark := s.IsDark()
		return theme.ComputeFrom(s.cx, dark, st.TerminalTheme(dark), st.TintWithTheme)
	})
	s.stringsMemo = core.NewMemo(cx, func() i18n.Strings {
		return s.localize(i18n.Resolve(s.cx, s.Settings.Get().Language))
	})

	if opts.Embed != nil {
		s.applyConfigSnapshot(&config.Snapshot{Bindings: opts.Embed.Bindings})
		s.useBackend(s.newLocalBackend(s.opts.DemoMode), "local")
		s.startSessions("")
		cx.Cleanup(s.Close)
		return s
	}

	s.initConfig()
	s.initBackend()

	// Route native OS notification clicks straight to the originating agent pane.
	cx.OnNotificationPress(func(id string) {
		if strings.HasPrefix(id, "weft-block:") {
			blkID := strings.TrimPrefix(id, "weft-block:")
			s.post(func() {
				s.FocusBlock(blkID)
				if !s.isDesktopEnv() {
					s.MobileTab.Set("terminal")
				}
			})
		}
	})

	// On phone/mobile viewports without an active remote server connection, land on Devices
	// pairing hub; if a paired host is already saved (and not in demo/test mode), auto-reconnect.
	if !s.isDesktopEnv() && !s.IsRemoteConnected() && s.Allowed(ActionHosts) {
		s.MobileTab.Set("devices")
		if !s.opts.DemoMode && len(savedHosts) > 0 {
			h := savedHosts[0]
			go func() {
				_ = s.ConnectRemote(h.Endpoint, h.Token, h.Name)
			}()
		}
	}

	cx.Cleanup(func() {
		s.Close()
	})
	if opts.OnStart != nil {
		opts.OnStart(s)
	}
	return s
}

func (s *Store) initConfig() {
	if s.opts.NoLua {
		s.applyConfigSnapshot(&config.Snapshot{Bindings: config.DefaultBindingsWith(s.isAppleKeys())})
		return
	}
	var cfgOpts []config.Option
	if s.opts.AppleKeys != nil {
		cfgOpts = append(cfgOpts, config.WithAppleKeys(*s.opts.AppleKeys))
	}
	cfgPath := s.opts.ConfigPath
	if cfgPath == "" && s.opts.DemoMode {
		// In demo/test mode, don't read a developer's personal ~/.config/weft/init.lua.
		cfgPath = filepath.Join(os.TempDir(), "weft-test-nonexistent-init.lua")
	}
	s.configMgr = config.NewManager(cfgPath, cfgOpts...)
	snap, err := s.configMgr.Reload()
	if err != nil || snap == nil {
		snap = &config.Snapshot{
			Path:     s.configMgr.Path(),
			Bindings: config.DefaultBindings(),
			Modes:    map[string]config.ModeConfig{},
			Actions:  map[string]config.ActionSpec{},
			Settings: map[string]any{},
		}
	}
	s.applyConfigSnapshot(snap)
}

func (s *Store) applyConfigSnapshot(snap *config.Snapshot) {
	enriched := snap
	if s.opts.Embed == nil {
		enriched = enrichDefaultChords(s.withCommands(snap), s.isAppleKeys())
	}
	if s.matcher == nil {
		s.matcher = config.NewMatcherWith(enriched, s.isAppleKeys())
	} else {
		s.matcher.Update(enriched)
	}
	st := core.Untracked(s.cx, s.Settings.Get)
	st.ApplyLuaSettings(enriched.Settings)
	st.ConfigPath = enriched.Path
	st.ConfigGeneration = enriched.Generation
	st.ConfigHash = enriched.Hash
	st.KeyBindings = append([]config.Binding(nil), enriched.Bindings...)
	s.Settings.Set(st)
	s.KeymapRev.Update(func(v uint64) uint64 { return v + 1 })
	s.bumpStatus()
}

func (s *Store) isAppleKeys() bool {
	if s.opts.AppleKeys != nil {
		return *s.opts.AppleKeys
	}
	return config.DefaultAppleKeys()
}

// enrichDefaultChords ensures standard Weft prefix chords (ctrl+a ...) and repeat mode
// exist alongside pkg/config defaults when not explicitly overridden by user init.lua.
func enrichDefaultChords(snap *config.Snapshot, apple bool) *config.Snapshot {
	cp := snap.Clone()
	if cp.Modes == nil {
		cp.Modes = map[string]config.ModeConfig{}
	}
	if cp.Actions == nil {
		cp.Actions = map[string]config.ActionSpec{}
	}
	if _, ok := cp.Modes["repeat"]; !ok {
		cp.Modes["repeat"] = config.ModeConfig{Name: "repeat", Exclusive: true, Source: "builtin"}
	}
	existing := make(map[string]bool, len(cp.Bindings))
	for _, b := range cp.Bindings {
		existing[b.Key] = true
	}

	type chordSpec struct {
		key    string
		action string
		title  string
		args   map[string]any
	}
	chords := []chordSpec{
		{key: "ctrl+a h", action: "pane.focus", title: "Focus Left", args: map[string]any{"direction": "left"}},
		{key: "ctrl+a j", action: "pane.focus", title: "Focus Down", args: map[string]any{"direction": "down"}},
		{key: "ctrl+a k", action: "pane.focus", title: "Focus Up", args: map[string]any{"direction": "up"}},
		{key: "ctrl+a l", action: "pane.focus", title: "Focus Right", args: map[string]any{"direction": "right"}},
		{key: "ctrl+a |", action: "pane.split", title: "Split Right", args: map[string]any{"direction": "right"}},
		{key: "ctrl+a -", action: "pane.split", title: "Split Down", args: map[string]any{"direction": "down"}},
		{key: "ctrl+a z", action: "pane.zoom", title: "Zoom Pane"},
		{key: "ctrl+a x", action: "pane.close", title: "Close Pane"},
		{key: "ctrl+a b", action: "pane.balance", title: "Balance Splits"},
		{key: "ctrl+a s", action: "pane.swap_next", title: "Swap Pane"},
		{key: "ctrl+a f", action: "pane.float", title: "Float Pane"},
		{key: "ctrl+a r", action: "pane.readonly.toggle", title: "Toggle Read-Only Lock"},
		{key: "ctrl+a B", action: "pane.broadcast.toggle", title: "Toggle Broadcast Input"},
		{key: "shift+mod+s", action: "client.snippets.toggle", title: "Snippets"},
		{key: "shift+mod+o", action: "client.quick_select.toggle", title: "Quick Select"},
		{key: "shift+mod+u", action: "client.unread.next", title: "Jump to Next Unread Agent"},
		{key: "alt+mod+i", action: "client.inspector.toggle", title: "Terminal Inspector"},
		{key: "alt+shift+mod+i", action: "pane.broadcast.toggle", title: "Broadcast Input"},
		{key: "ctrl+a c", action: "client.tab.new", title: "New Tab"},
		{key: "ctrl+a n", action: "client.tab.next", title: "Next Tab"},
		{key: "ctrl+a p", action: "client.tab.previous", title: "Previous Tab"},
		{key: "ctrl+a [", action: "pane.copy_mode.enter", title: "Copy Mode"},
		{key: "ctrl+a ctrl+r", action: "client.mode.enter", title: "Repeat Mode", args: map[string]any{"mode": "repeat"}},
		{key: "repeat/h", action: "pane.resize", title: "Resize Left", args: map[string]any{"direction": "left", "amount": 0.05}},
		{key: "repeat/j", action: "pane.resize", title: "Resize Down", args: map[string]any{"direction": "down", "amount": 0.05}},
		{key: "repeat/k", action: "pane.resize", title: "Resize Up", args: map[string]any{"direction": "up", "amount": 0.05}},
		{key: "repeat/l", action: "pane.resize", title: "Resize Right", args: map[string]any{"direction": "right", "amount": 0.05}},
		{key: "repeat/escape", action: "client.mode.exit", title: "Exit Mode"},
	}

	for _, c := range chords {
		ks, err := config.ParseKeySpecWith(c.key, apple)
		if err != nil {
			continue
		}
		canon := ks.Canonical()
		if existing[canon] {
			continue
		}
		cp.Bindings = append(cp.Bindings, config.Binding{
			Key:     canon,
			Display: ks.Display(),
			Mode:    ks.Mode,
			Strokes: ks.Strokes,
			Action:  c.action,
			Args:    c.args,
			Source:  "builtin",
			RawKey:  c.key,
		})
		if _, hasAct := cp.Actions[c.action]; !hasAct && c.title != "" {
			cp.Actions[c.action] = config.ActionSpec{Name: c.action, Title: c.title}
		}
	}
	return cp
}

func (s *Store) initBackend() {
	if s.opts.ServerAddr != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cb, err := DialClientBackend(ctx, s.opts.ServerAddr, s.opts.ServerToken)
		cancel()
		if err == nil {
			s.useBackend(cb, s.opts.ServerAddr)
			if s.bootstrapFromRemote(cb) {
				return
			}
		} else {
			// What opens instead looks just like the server's shell.
			s.notifyFor(fmt.Sprintf("Not connected to %s: %v", s.opts.ServerAddr, err), 15*time.Second)
		}
	}
	s.useBackend(s.newLocalBackend(s.opts.DemoMode), "local")
	s.startSessions("Main")
}

func (s *Store) useBackend(b Backend, hostID string) {
	if s.unsubEv != nil {
		s.unsubEv()
		s.unsubEv = nil
	}
	s.mu.Lock()
	old := s.backend
	s.backend = b
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	// Treat the embedded desktop local Unix daemon as "local" in host selectors.
	displayHostID := hostID
	if s.opts.ServerAddr != "" && hostID == s.opts.ServerAddr && strings.HasPrefix(hostID, "unix://") {
		displayHostID = "local"
		s.ConnectedHostName.Set("Local")
	}
	s.ConnectedHostID.Set(displayHostID)
	s.ListeningPorts.Set(nil)
	if b.Connected() {
		s.ConnectionStatus.Set("connected")
	} else {
		s.ConnectionStatus.Set("disconnected")
	}

	if cb, ok := b.(*ClientBackend); ok {
		isDesktop := s.cx.Env().Desktop()
		cb.SetOnClientPerform(func(req client.ClientPerformRequest) (any, error) {
			return s.handleClientPerform(req, isDesktop)
		})
	}
	if rs, ok := b.(RemoteSyncer); ok {
		ch, unsub := rs.SubscribeEvents()
		s.unsubEv = unsub
		go s.consumeRemoteEvents(b, ch)
		go s.loadRemoteHosts(rs)
	}
}

func (s *Store) handleClientPerform(req client.ClientPerformRequest, isDesktop bool) (any, error) {
	// Remote Control Guard: refuse incoming remote UI actions when disabled by user.
	if !s.allowRemoteControl.Load() {
		s.post(func() {
			s.Notify("Blocked remote UI action (" + req.Action + ") — enable Remote Control in Settings")
		})
		return nil, fmt.Errorf("remote control is disabled on this client")
	}
	if strings.HasPrefix(req.Action, "client.window.") {
		if !isDesktop {
			return nil, fmt.Errorf("window actions need a desktop client")
		}
		supported := false
		for _, spec := range protocol.DesktopWindowActions() {
			if req.Action == spec.Name {
				supported = true
				break
			}
		}
		if !supported {
			return nil, fmt.Errorf("unsupported desktop action %q", req.Action)
		}
	}
	switch req.Action {
	case "client.actions.list":
		actions := protocol.LayoutActions()
		for _, name := range []string{
			"client.tab.close_others", "client.tab.move", "client.tab.mute", "client.tab.unread", "client.tab.duplicate", "client.tab.color",
			"session.new", "session.select", "session.next", "session.previous", "session.rename", "session.close", "session.undo_close",
			"pane.split", "pane.focus", "pane.zoom", "pane.resize", "pane.balance", "pane.close", "pane.close_others", "pane.float", "pane.undo_close",
			"client.palette.toggle", "client.sidebar.toggle", "client.settings", "client.notify", "client.url.open", "client.file.open",
			"pane.find", "ui.sidebar.toggle", "ui.palette.toggle", "ui.settings.open", "ui.font.increase", "ui.font.decrease", "ui.font.reset",
			"pane.copy", "pane.paste", "pane.select_all", "pane.copy_mode.enter", "pane.copy_mode.exit", "pane.new_floating", "pane.minimize_floating",
			"client.find.open", "client.find.close", "client.find.next", "client.find.previous", "client.find.toggle", "client.quick_terminal.toggle",
			"client.font.increase", "client.font.decrease", "client.font.reset", "client.pair_device", "client.config.reload",
		} {
			actions = append(actions, protocol.ActionSpec{Name: name})
		}
		if isDesktop {
			actions = append(actions, protocol.ActionSpec{Name: "window.create"})
			actions = append(actions, protocol.DesktopWindowActions()...)
		}
		return actions, nil
	case "client.url.open":
		u := strArg(req.Args, "url", "")
		if u != "" {
			s.post(func() { s.cx.OpenURL(u, nil) })
		}
		return map[string]any{"ok": true, "opened": u}, nil
	case "client.file.open":
		p := strArg(req.Args, "path", "")
		if p != "" {
			s.post(func() { s.cx.OpenFile(core.SharedFile{Path: p}, nil) })
		}
		return map[string]any{"ok": true, "opened": p}, nil
	case "client.notify":
		msg := strArg(req.Args, "message", "")
		if msg != "" {
			s.post(func() { s.Notify(msg) })
		}
		return map[string]any{"ok": true}, nil
	default:
		s.post(func() { s.Dispatch(req.Action, req.Args) })
		return map[string]any{"ok": true, "dispatched": req.Action}, nil
	}
}

func (s *Store) loadRemoteHosts(rs RemoteSyncer) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	remoteHosts, err := rs.SyncListHosts(ctx)
	if err != nil || len(remoteHosts) == 0 {
		return
	}
	s.post(func() {
		seen := map[string]bool{}
		merged := []protocol.HostConfig{
			{HostID: "local", Name: "Local", Kind: "local", Address: "local"},
		}
		seen["local"] = true
		for _, h := range remoteHosts {
			if h.HostID == "" || seen[h.HostID] {
				continue
			}
			seen[h.HostID] = true
			merged = append(merged, h)
		}
		for _, h := range s.Hosts {
			if h.HostID == "" || seen[h.HostID] {
				continue
			}
			seen[h.HostID] = true
			merged = append(merged, h)
		}
		s.Hosts = merged
		s.bump()
	})
}

func (s *Store) bootstrapFromRemote(rs RemoteSyncer) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	views, err := rs.Bootstrap(ctx)
	if err != nil || len(views) == 0 {
		return false
	}
	s.applyRemoteViews(views)
	if sess := s.ActiveSession(); sess != nil && len(sess.Windows) == 0 {
		s.Dispatch("client.tab.new", nil)
	}
	return true
}

func (s *Store) applyRemoteViews(views []protocol.SessionView) {
	s.disposeAllBlocks()
	s.Sessions = nil
	for _, sv := range views {
		sess := s.sessionFromView(sv)
		s.Sessions = append(s.Sessions, sess)
	}
	if len(s.Sessions) > 0 {
		s.ActiveSessionID.Set(s.Sessions[0].SessionID)
	}
	s.bump()
}

func (s *Store) disposeAllBlocks() {
	for id, blk := range s.Blocks {
		if blk != nil && blk.Terminal != nil {
			_ = blk.Terminal.Close()
		}
		delete(s.Blocks, id)
	}
}

func (s *Store) sessionFromView(sv protocol.SessionView) *SessionState {
	sess := &SessionState{
		SessionID:      sv.SessionID,
		Label:          sv.Label,
		ActiveWindowID: sv.ActiveWindowID,
	}
	if sess.Label == "" {
		sess.Label = "Session"
	}
	for _, wv := range sv.Windows {
		sess.Windows = append(sess.Windows, s.windowFromView(wv))
	}
	if sess.ActiveWindowID == "" && len(sess.Windows) > 0 {
		sess.ActiveWindowID = sess.Windows[0].WindowID
	}
	return sess
}

func (s *Store) windowFromView(wv protocol.WindowView) *WindowState {
	win := &WindowState{
		WindowID: wv.WindowID,
		Label:    wv.Label,
		Unread:   wv.Unread,
		Muted:    wv.Muted,
	}
	if win.Label == "" {
		win.Label = "Tab"
	}
	var tiled *layout.Layer
	var floating []*layout.Layer
	for _, lv := range wv.Layers {
		for _, bv := range lv.Blocks {
			if _, exists := s.Blocks[bv.BlockID]; !exists {
				var blk *BlockState
				if bv.Flavor != "" && bv.Flavor != "terminal" {
					blk = s.createSpecialBlockWithID(bv.BlockID, bv.Flavor, bv.Label, bv.URL, bv.FilePath, bv.DiffSource, bv.Pwd)
				} else {
					blk = s.createBlockWithID(bv.BlockID, bv.Label)
				}
				if bv.Title != "" {
					blk.Title = bv.Title
				}
				if bv.Pwd != "" {
					blk.Pwd = bv.Pwd
				}
				if bv.GitBranch != "" {
					blk.GitBranch = bv.GitBranch
					blk.GitDirty = bv.GitDirty
				}
				if bv.Status != nil && !s.opts.NoAgents {
					blk.Status = *bv.Status
				}
				if bv.QueuedPrompts > 0 {
					s.refreshBlockPromptQueueAsync("", bv.BlockID)
				}
			}
		}
		l := &layout.Layer{
			LayerID:   lv.LayerID,
			Kind:      lv.Kind,
			Bounds:    lv.Bounds,
			Minimized: lv.Minimized,
			ZIndex:    lv.ZIndex,
			Tree:      &layout.Tree{Root: nodeFromView(lv.Layout)},
		}
		if lv.Kind == protocol.LayerKindFloating {
			floating = append(floating, l)
		} else {
			tiled = l
		}
	}
	if tiled == nil {
		blk := s.newBlock("shell")
		tiled = &layout.Layer{
			LayerID: protocol.NewLayerID(),
			Kind:    protocol.LayerKindTiled,
			Bounds:  [4]float64{0, 0, 1, 1},
			Tree:    layout.NewTree(blk.BlockID),
		}
	}
	win.Layout = &layout.WindowLayout{
		Tiled:          tiled,
		Floating:       floating,
		FocusedBlockID: wv.FocusedBlockID,
		ZoomedBlockID:  wv.ZoomedBlockID,
	}
	if win.Layout.FocusedBlockID == "" && tiled.Tree != nil {
		if id := tiled.Tree.FirstBlockID(); id != "" {
			win.Layout.FocusedBlockID = id
		}
	}
	return win
}

func nodeFromView(v *protocol.LayoutNodeView) *layout.Node {
	if v == nil {
		return nil
	}
	if v.BlockID != "" {
		return &layout.Node{BlockID: v.BlockID}
	}
	return &layout.Node{
		Axis:   layout.Axis(v.Axis),
		Ratio:  v.Ratio,
		First:  nodeFromView(v.First),
		Second: nodeFromView(v.Second),
	}
}

func (s *Store) consumeRemoteEvents(owner Backend, ch <-chan protocol.Event) {
	for ev := range ch {
		ev := ev
		s.post(func() {
			s.handleRemoteEvent(ev)
		})
	}
	// Event stream closed: if this backend is still active and store isn't shutting down,
	// mark disconnected and kick off automatic exponential-backoff reconnect.
	if s.closed.Load() {
		return
	}
	s.post(func() {
		s.mu.Lock()
		stillActive := s.backend == owner
		s.mu.Unlock()
		if !stillActive || s.closed.Load() {
			return
		}
		s.ConnectionStatus.Set("disconnected")
		s.startAutoReconnect()
	})
}

// goSync executes an async local-to-server structural RPC while holding an
// in-flight barrier and advancing syncEpoch so no stale pre-mutation SyncAttachAll
// snapshot can ever overwrite newer local state.
func (s *Store) goSync(fn func()) {
	s.syncEpoch.Add(1)
	s.inFlightSyncs.Add(1)
	go func() {
		defer s.inFlightSyncs.Add(-1)
		fn()
	}()
}

func (s *Store) scheduleRemoteSync() {
	s.remoteSyncMu.Lock()
	if s.remoteSyncPending {
		s.remoteSyncMu.Unlock()
		return
	}
	s.remoteSyncPending = true
	s.remoteSyncMu.Unlock()

	time.AfterFunc(45*time.Millisecond, func() {
		if s.inFlightSyncs.Load() > 0 {
			s.remoteSyncMu.Lock()
			s.remoteSyncPending = false
			s.remoteSyncMu.Unlock()
			s.scheduleRemoteSync()
			return
		}
		s.remoteSyncMu.Lock()
		s.remoteSyncPending = false
		s.remoteSyncMu.Unlock()
		if s.closed.Load() {
			return
		}
		s.mu.Lock()
		rs, ok := s.backend.(RemoteSyncer)
		s.mu.Unlock()
		if !ok {
			return
		}
		epoch := s.syncEpoch.Load()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		views, err := rs.SyncAttachAll(ctx)
		cancel()
		if err != nil {
			return
		}
		// Discard snapshot if any local mutation started during AttachAll.
		if s.inFlightSyncs.Load() > 0 || s.syncEpoch.Load() != epoch {
			s.scheduleRemoteSync()
			return
		}
		s.post(func() {
			if s.closed.Load() || s.inFlightSyncs.Load() > 0 || s.syncEpoch.Load() != epoch {
				return
			}
			s.reconcileRemoteViews(views)
		})
	})
}

// reconcileRemoteViews updates Sessions/Windows/Layouts to match the authoritative server
// snapshot while reusing existing live BlockState terminals/MirrorConns in place.
func (s *Store) reconcileRemoteViews(views []protocol.SessionView) {
	if len(views) == 0 {
		// All sessions were destroyed remotely; replace orphaned UI state with a fresh session.
		s.disposeAllBlocks()
		s.Sessions = nil
		s.CreateSession("Main")
		return
	}
	// Always refresh block metadata; only rebuild Session/Window layout when structure changed
	// so self-originated GUI actions never trigger redundant layout/animation resets.
	metaChanged := false
	for _, sv := range views {
		for _, wv := range sv.Windows {
			for _, lv := range wv.Layers {
				for _, bv := range lv.Blocks {
					if blk := s.Blocks[bv.BlockID]; blk != nil {
						if bv.Title != "" && blk.Title != bv.Title {
							blk.Title = bv.Title
							metaChanged = true
						}
						if bv.Pwd != "" && blk.Pwd != bv.Pwd {
							blk.Pwd = bv.Pwd
							metaChanged = true
						}
						if blk.GitBranch != bv.GitBranch || blk.GitDirty != bv.GitDirty {
							blk.GitBranch = bv.GitBranch
							blk.GitDirty = bv.GitDirty
							metaChanged = true
						}
						if bv.URL != "" && blk.URL != bv.URL {
							blk.URL = bv.URL
							metaChanged = true
						}
						if bv.FilePath != "" && blk.FilePath != bv.FilePath {
							blk.FilePath = bv.FilePath
							metaChanged = true
						}
						if bv.DiffSource != "" && blk.DiffSource != bv.DiffSource {
							blk.DiffSource = bv.DiffSource
							metaChanged = true
						}
						if bv.Status != nil && !s.opts.NoAgents && (blk.Status.State != bv.Status.State || blk.Status.Message != bv.Status.Message || blk.Status.Label != bv.Status.Label) {
							blk.Status = *bv.Status
							metaChanged = true
						}
						if bv.QueuedPrompts != len(blk.QueuedPrompts) {
							s.refreshBlockPromptQueueAsync(sv.SessionID, bv.BlockID)
						}
					}
				}
			}
		}
	}
	if remoteLayoutMatches(s.Sessions, views) {
		if metaChanged {
			s.bumpStatus()
		}
		return
	}

	prevSessID := core.Untracked(s.cx, s.ActiveSessionID.Get)
	prevSessions := make(map[string]*SessionState, len(s.Sessions))
	prevWins := make(map[string]*WindowState)
	for _, sess := range s.Sessions {
		prevSessions[sess.SessionID] = sess
		for _, w := range sess.Windows {
			prevWins[w.WindowID] = w
		}
	}
	seenBlocks := make(map[string]bool)
	nextSessions := make([]*SessionState, 0, len(views))
	hasPrevSess := false

	for _, sv := range views {
		fresh := s.sessionFromView(sv)
		sess := prevSessions[sv.SessionID]
		if sess == nil {
			sess = fresh
		} else {
			sess.Label = fresh.Label
			sess.ActiveWindowID = fresh.ActiveWindowID
			mergedWins := make([]*WindowState, 0, len(fresh.Windows))
			for wIdx, fw := range fresh.Windows {
				if existingW := prevWins[fw.WindowID]; existingW != nil {
					existingW.Label = fw.Label
					existingW.Unread = fw.Unread
					existingW.Muted = fw.Muted
					if wIdx >= len(sv.Windows) || !windowLayoutMatches(existingW, sv.Windows[wIdx]) {
						existingW.Layout = fw.Layout
					}
					mergedWins = append(mergedWins, existingW)
				} else {
					mergedWins = append(mergedWins, fw)
				}
			}
			sess.Windows = mergedWins
		}
		if sess.SessionID == prevSessID {
			hasPrevSess = true
		}
		markSeen := func(bid string) bool {
			seenBlocks[bid] = true
			return true
		}
		for _, w := range sess.Windows {
			if w.Layout == nil {
				continue
			}
			if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
				w.Layout.Tiled.Tree.ForEachBlock(markSeen)
			}
			for _, layer := range w.Layout.Floating {
				if layer.Tree != nil {
					layer.Tree.ForEachBlock(markSeen)
				}
			}
		}
		nextSessions = append(nextSessions, sess)
	}

	// Dispose blocks removed on the server.
	for id, blk := range s.Blocks {
		if !seenBlocks[id] {
			if blk != nil && blk.Terminal != nil {
				_ = blk.Terminal.Close()
			}
			delete(s.Blocks, id)
		}
	}

	s.Sessions = nextSessions
	if !hasPrevSess && len(s.Sessions) > 0 {
		s.ActiveSessionID.Set(s.Sessions[0].SessionID)
	}
	s.bump()
}

func remoteLayoutMatches(cur []*SessionState, views []protocol.SessionView) bool {
	if len(cur) != len(views) {
		return false
	}
	for i, sv := range views {
		sess := cur[i]
		if sess == nil || sess.SessionID != sv.SessionID || sess.Label != sv.Label || len(sess.Windows) != len(sv.Windows) {
			return false
		}
		if sv.ActiveWindowID != "" && sess.ActiveWindowID != sv.ActiveWindowID {
			return false
		}
		for j, wv := range sv.Windows {
			if !windowLayoutMatches(sess.Windows[j], wv) {
				return false
			}
		}
	}
	return true
}

func windowLayoutMatches(w *WindowState, wv protocol.WindowView) bool {
	if w == nil || w.WindowID != wv.WindowID || w.Label != wv.Label || w.Layout == nil {
		return false
	}
	if wv.FocusedBlockID != "" && w.Layout.FocusedBlockID != wv.FocusedBlockID {
		return false
	}
	if w.Layout.ZoomedBlockID != wv.ZoomedBlockID {
		return false
	}
	var tiledView *protocol.LayoutNodeView
	floatCount := 0
	for k := range wv.Layers {
		if wv.Layers[k].Kind == protocol.LayerKindFloating {
			floatCount++
		} else {
			tiledView = wv.Layers[k].Layout
		}
	}
	if len(w.Layout.Floating) != floatCount {
		return false
	}
	var curRoot *layout.Node
	if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
		curRoot = w.Layout.Tiled.Tree.Root
	}
	return layoutNodeMatches(curRoot, tiledView)
}

func layoutNodeMatches(n *layout.Node, v *protocol.LayoutNodeView) bool {
	if n == nil && v == nil {
		return true
	}
	if n == nil || v == nil {
		return false
	}
	if n.BlockID != v.BlockID || string(n.Axis) != v.Axis {
		return false
	}
	diff := n.Ratio - v.Ratio
	if diff < 0 {
		diff = -diff
	}
	if diff > 0.01 {
		return false
	}
	return layoutNodeMatches(n.First, v.First) && layoutNodeMatches(n.Second, v.Second)
}

func (s *Store) remoteClientID() string {
	s.mu.Lock()
	rs, ok := s.backend.(RemoteSyncer)
	s.mu.Unlock()
	if !ok {
		return ""
	}
	return rs.ClientID()
}

func (s *Store) handleRemoteEvent(ev protocol.Event) {
	switch ev.Type {
	case "session.created", "session.destroyed", "session.updated",
		"window.created", "window.closed", "window.focused", "window.updated",
		"block.created", "block.closed", "block.focused",
		"layout.changed":
		if ev.OriginClientID != "" && ev.OriginClientID == s.remoteClientID() {
			return
		}
		s.scheduleRemoteSync()
	case "config.reloaded":
		if s.configMgr != nil {
			if snap, err := s.configMgr.Reload(); err == nil && snap != nil {
				s.applyConfigSnapshot(snap)
			}
		}
	case "block.status_changed", "terminal.status", "block.status", "program.status":
		if ev.BlockID == "" || len(ev.Data) == 0 {
			return
		}
		var st protocol.ProgramStatus
		if err := segjson.Unmarshal(ev.Data, &st); err == nil {
			s.UpdateBlockStatus(ev.BlockID, st)
		}
	case "block.queue_changed":
		if ev.BlockID != "" {
			s.refreshBlockPromptQueueAsync(ev.SessionID, ev.BlockID)
		}
	case "agent.message":
		if len(ev.Data) == 0 {
			return
		}
		var msg protocol.AgentMessage
		if err := segjson.Unmarshal(ev.Data, &msg); err == nil && msg.Text != "" {
			s.AddAgentMessage(msg)
		}
	case "block.title_changed", "terminal.title":
		if blk := s.Blocks[ev.BlockID]; blk != nil {
			var payload struct {
				Title string `json:"title"`
			}
			if err := segjson.Unmarshal(ev.Data, &payload); err == nil && payload.Title != "" && blk.Title != payload.Title {
				blk.Title = payload.Title
				s.bumpStatus()
			}
		}
	case "block.pwd_changed", "terminal.pwd":
		if blk := s.Blocks[ev.BlockID]; blk != nil {
			var payload struct {
				Pwd string `json:"pwd"`
			}
			if err := segjson.Unmarshal(ev.Data, &payload); err == nil && payload.Pwd != "" && blk.Pwd != payload.Pwd {
				blk.Pwd = payload.Pwd
				s.bumpStatus()
			}
		}
	case "block.notification":
		if ev.BlockID == "" || len(ev.Data) == 0 {
			return
		}
		var n protocol.TerminalNotification
		if err := segjson.Unmarshal(ev.Data, &n); err == nil {
			msg := n.Body
			if n.Title != "" && msg != "" {
				msg = n.Title + ": " + msg
			} else if n.Title != "" {
				msg = n.Title
			}
			if msg != "" && core.Untracked(s.cx, s.Settings.Get).ShowSystemNotifications {
				s.Notify(msg)
				s.showOSNotification(ev.BlockID, n.Title, n.Body)
			}
			if w := s.findWindowByBlock(ev.BlockID); w != nil && s.ActiveWindow() != w {
				w.Unread = true
				s.refreshBadge()
				s.bump()
			}
		}
	case "block.exited":
		if ev.BlockID == "" {
			return
		}
		var payload struct {
			ExitCode int `json:"exit_code"`
		}
		if len(ev.Data) > 0 {
			_ = segjson.Unmarshal(ev.Data, &payload)
		}
		s.handleBlockExit(ev.BlockID, payload.ExitCode)
	case protocol.EventPairingRequested:
		tr := s.Strings()
		msg := tr.ConfirmPairing
		if len(ev.Data) > 0 {
			var req protocol.PendingPairRequest
			if err := segjson.Unmarshal(ev.Data, &req); err == nil && req.DeviceName != "" {
				if req.Code != "" {
					msg = fmt.Sprintf("%s %s (%s)", tr.PairRequestFrom, req.DeviceName, req.Code)
				} else {
					msg = fmt.Sprintf("%s %s", tr.PairRequestFrom, req.DeviceName)
				}
			}
		}
		s.Notify(msg)
		s.RefreshPairingStatus()
	case protocol.EventPairingOpened,
		protocol.EventPairingConfirmed,
		protocol.EventPairingRejected,
		protocol.EventPairingClosed,
		protocol.EventPairingRemoved:
		s.RefreshPairingStatus()
	}
}

// Close releases all open terminals, config VM, and backend connections.
func (s *Store) Close() {
	s.closed.Store(true)
	s.stopAutoReconnect()
	s.CancelMobilePair()
	if s.unsubEv != nil {
		s.unsubEv()
		s.unsubEv = nil
	}
	for _, blk := range s.Blocks {
		if blk.Terminal != nil {
			_ = blk.Terminal.Close()
		}
		if blk.Conn != nil && blk.SessionID == "" && s.opts.OnOrphan != nil {
			if id := blk.Conn.SessionID(); id != "" {
				s.opts.OnOrphan(id)
			}
		}
	}
	if s.configMgr != nil {
		s.configMgr.Close()
	}
	if s.backend != nil {
		_ = s.backend.Close()
	}
}

// Scope returns the store's owning core.Scope.
func (s *Store) Scope() *core.Scope { return s.cx }

// Matcher returns the active key chord / modal keymap matcher.
func (s *Store) Matcher() *config.Matcher { return s.matcher }

// ConfigManager returns the Lua configuration manager.
func (s *Store) ConfigManager() *config.Manager { return s.configMgr }

// Strings returns localized UI strings for the active language setting.
func (s *Store) Strings() i18n.Strings {
	if s.stringsMemo != nil {
		return s.stringsMemo.Get()
	}
	return s.localize(i18n.Resolve(s.cx, s.Settings.Get().Language))
}

// IsDark reports whether Weft is currently rendering in dark mode.
func (s *Store) IsDark() bool {
	scheme := s.Settings.Get().ColorScheme
	switch scheme {
	case "dark":
		return true
	case "light":
		return false
	default:
		if s.cx != nil {
			return s.cx.Env().Dark()
		}
		return true
	}
}

// ActiveThemeName returns the active Ghostty theme name for the current color scheme.
func (s *Store) ActiveThemeName() string {
	st := s.Settings.Get()
	if s.IsDark() {
		return st.DarkTheme
	}
	return st.LightTheme
}

// Palette returns the memoized theme-tinted Weft chrome palette.
func (s *Store) Palette() theme.ChromePalette {
	if s.paletteMemo != nil {
		return s.paletteMemo.Get()
	}
	st := s.Settings.Get()
	dark := s.IsDark()
	return theme.ComputeFrom(s.cx, dark, st.TerminalTheme(dark), st.TintWithTheme)
}

// PassKeys returns all key strokes the terminal view should forward to Weft.
func (s *Store) PassKeys() []string {
	if s.matcher == nil {
		return nil
	}
	return s.matcher.PassKeys()
}

func (s *Store) post(fn func()) {
	if s.cx != nil {
		s.cx.Post(fn)
	}
}

func (s *Store) bump() {
	s.holdFocus()
	s.Rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (s *Store) bumpStatus() {
	s.StatusRev.Update(func(v uint64) uint64 { return v + 1 })
}

// BumpStatus notifies subscribers that live block metadata (URL, title, status, Git) changed.
func (s *Store) BumpStatus() { s.bumpStatus() }

// Notify shows a brief non-intrusive toast message.
func (s *Store) Notify(msg string) { s.notifyFor(msg, 2400*time.Millisecond) }

func (s *Store) notifyFor(msg string, visible time.Duration) {
	s.toastSeq++
	seq := s.toastSeq
	s.ToastMessage.Set(msg)
	go func() {
		time.Sleep(visible)
		s.post(func() {
			if s.toastSeq == seq {
				s.ToastMessage.Set("")
			}
		})
	}()
}

// ActiveSession returns the currently selected session.
func (s *Store) ActiveSession() *SessionState {
	id := s.ActiveSessionID.Get()
	for _, sess := range s.Sessions {
		if sess.SessionID == id {
			return sess
		}
	}
	if len(s.Sessions) > 0 {
		return s.Sessions[0]
	}
	return nil
}

// ActiveWindow returns the active window/tab of the active session.
func (s *Store) ActiveWindow() *WindowState {
	sess := s.ActiveSession()
	if sess == nil {
		return nil
	}
	for _, w := range sess.Windows {
		if w.WindowID == sess.ActiveWindowID {
			return w
		}
	}
	if len(sess.Windows) > 0 {
		return sess.Windows[0]
	}
	return nil
}

// ActiveBlock returns the currently focused block of the active window.
func (s *Store) ActiveBlock() *BlockState {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return nil
	}
	if blk := s.Blocks[win.Layout.FocusedBlockID]; blk != nil {
		return blk
	}
	if win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil {
		if id := win.Layout.Tiled.Tree.FirstBlockID(); id != "" {
			return s.Blocks[id]
		}
	}
	return nil
}

// newBlock allocates a new BlockState with a live terminal and OSC parser.
func (s *Store) newBlock(label string) *BlockState {
	if s.opts.Embed != nil {
		return s.newEmbeddedBlock()
	}
	s.blockSeq++
	if label == "" {
		label = fmt.Sprintf("shell %d", s.blockSeq)
	}
	if s.opts.Open != nil {
		spec := s.takeSpec()
		if spec.Title == "" {
			spec.Title = label
		}
		return s.NewBlockFrom(spec.BlockID, spec)
	}
	return s.createBlockWithID(protocol.NewBlockID(), label)
}

func (s *Store) createBlockWithID(blockID, label string) *BlockState {
	return s.createBlockFrom(blockID, label, BlockSpec{Dir: "~"})
}

func (s *Store) createBlockFrom(blockID, label string, spec BlockSpec) *BlockState {
	blk := &BlockState{
		BlockID:   blockID,
		SessionID: spec.SessionID,
		orNew:     spec.OrNew,
		Label:     label,
		Title:     label,
		Pwd:       spec.Dir,
		Status:    protocol.ProgramStatus{State: protocol.ProgramStateIdle},
		Ref:       &terminal.Ref{},
		CreatedAt: time.Now(),
	}
	if s.opts.NoAgents || s.opts.Embed != nil {
		blk.Terminal = s.openTerminalForBlock(blk)
		s.Blocks[blockID] = blk
		return blk
	}
	blk.AgentDetector = agent.NewDetector(func(st protocol.ProgramStatus) {
		s.post(func() {
			s.UpdateBlockStatus(blockID, st)
		})
	})
	blk.OSCParser = osc.NewParser(osc.Callbacks{
		OnStatus:   blk.AgentDetector.FeedExplicitStatus,
		OnProgress: blk.AgentDetector.FeedOSC9Progress,
		OnNotification: func(n protocol.TerminalNotification) {
			blk.AgentDetector.FeedNotification(n)
			s.post(func() {
				if b := s.Blocks[blockID]; b != nil {
					if active := s.ActiveBlock(); active == nil || active.BlockID != blockID {
						b.Unread = true
						s.bumpStatus()
					}
				}
				if core.Untracked(s.cx, s.Settings.Get).ShowSystemNotifications {
					msg := n.Body
					if n.Title != "" && msg != "" {
						msg = n.Title + ": " + msg
					} else if n.Title != "" {
						msg = n.Title
					}
					if msg != "" {
						s.Notify(msg)
					}
				}
			})
		},
		OnAgentProtocol: func(ev osc.AgentProtocolEvent) {
			if ev.SessionID != "" {
				s.post(func() {
					if b := s.Blocks[blockID]; b != nil {
						b.AgentSessionID = ev.SessionID
					}
				})
			}
			blk.AgentDetector.FeedOSC26(ev.Agent, ev.State, ev.SessionID, ev.Message, ev.Progress)
		},
		OnDir: func(dir string) {
			s.post(func() {
				if b := s.Blocks[blockID]; b != nil && dir != "" && b.Pwd != dir {
					b.Pwd = dir
					s.bumpStatus()
					s.refreshBlockGitAsync(blockID, dir)
				}
			})
		},
		OnTitle: func(title string) {
			blk.AgentDetector.FeedTitle(title)
			s.post(func() {
				s.programTitled(blockID, title)
			})
		},
		OnShellPID: func(pid int) {
			if pid <= 0 {
				return
			}
			s.post(func() {
				if b := s.Blocks[blockID]; b != nil && b.ShellPID == 0 {
					b.ShellPID = pid
				}
			})
		},
	})

	blk.Terminal = s.openTerminalForBlock(blk)
	s.Blocks[blockID] = blk
	return blk
}

func (s *Store) openTerminalForBlock(blk *BlockState) *terminal.Terminal {
	if blk == nil || s.backend == nil {
		return nil
	}
	blockID := blk.BlockID
	isLocal := s.backend.Kind() != "remote"
	cb := BlockCallbacks{
		OnTitle: func(id, title string) {
			if isLocal && blk.AgentDetector != nil {
				blk.AgentDetector.FeedTitle(title)
			}
			s.post(func() {
				s.programTitled(id, title)
			})
		},
		OnDir: func(id, dir string) {
			s.post(func() {
				if b := s.Blocks[id]; b != nil && dir != "" && b.Pwd != dir {
					b.Pwd = dir
					s.bumpStatus()
					s.refreshBlockGitAsync(id, dir)
				}
			})
		},
		OnExit: func(id string, code int) {
			s.post(func() {
				s.handleBlockExit(id, code)
			})
		},
		OnBell: func(id string) {
			if isLocal && blk.AgentDetector != nil {
				blk.AgentDetector.FeedBell()
			}
			if e := s.opts.Embed; e != nil && e.OnBell != nil {
				s.post(func() {
					if b := s.Blocks[id]; b != nil {
						e.OnBell(b)
					}
				})
			}
		},
		OnNotification: func(id, title, body string) {
			// Weft's own terminals report notifications through OSCParser.
			if e := s.opts.Embed; e != nil && e.OnNotification != nil {
				s.post(func() {
					if b := s.Blocks[id]; b != nil {
						e.OnNotification(b, title, body)
					}
				})
			}
		},
		OnCommandMark: func(id string, mark terminal.CommandMark) {
			if isLocal && blk.AgentDetector != nil {
				blk.AgentDetector.FeedCommandMark(agent.MarkKind(mark.Kind), mark.Command, mark.ExitCode, mark.HasExitCode)
			}
		},
		OnSearch: func(id string, st terminal.SearchStatus) {
			s.post(func() {
				if b := s.Blocks[id]; b != nil {
					b.SearchStatus = st
					s.bumpStatus()
				}
			})
		},
	}
	if isLocal {
		// Remote Weft server runs OSCParser + agent.Detector on the true raw PTY stream
		// and pushes authoritative block.status_changed events, so remote panes leave OnOutput nil.
		cb.OnOutput = func(id string, data []byte) {
			if blk.OSCParser != nil {
				blk.OSCParser.Feed(data)
			}
			if blk.AgentDetector != nil {
				blk.AgentDetector.FeedOutput(data)
			}
		}
	}
	settings := core.Untracked(s.cx, s.Settings.Get)
	s.opening = blk
	defer func() { s.opening = nil }()
	term, err := s.backend.OpenBlockTerminal(context.Background(), blockID, settings, cb)
	if err != nil {
		return nil
	}
	return term
}

func (s *Store) findWindowByBlock(blockID string) *WindowState {
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout != nil && w.Layout.FindLayer(blockID) != nil {
				return w
			}
		}
	}
	return nil
}

// UpdateBlockStatus updates a block's OSC 7501 program status and marks background tabs unread if appropriate.
func (s *Store) UpdateBlockStatus(blockID string, st protocol.ProgramStatus) {
	blk := s.Blocks[blockID]
	if blk == nil || s.opts.NoAgents {
		return
	}
	prevState := blk.Status.State
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now()
	}
	blk.Status = st
	// Mark background tab/block unread and notify OS when an agent transitions to blocked/error/done.
	if st.State == protocol.ProgramStateBlocked || st.State == protocol.ProgramStateError || st.State == protocol.ProgramStateDone {
		activeWin := s.ActiveWindow()
		activeBlk := s.ActiveBlock()
		if activeBlk == nil || activeBlk.BlockID != blockID {
			blk.Unread = true
		}
		inBackground := false
		for _, sess := range s.Sessions {
			for _, w := range sess.Windows {
				if w.Layout != nil && w.Layout.FindLayer(blockID) != nil {
					if !w.Muted && (activeWin == nil || activeWin.WindowID != w.WindowID) {
						w.Unread = true
						inBackground = true
					}
				}
			}
		}
		if prevState != st.State && inBackground {
			prefs := core.Untracked(s.cx, s.Settings.Get)
			shouldNotify := prefs.ShowSystemNotifications &&
				((st.State == protocol.ProgramStateBlocked && prefs.StatusBlocked) ||
					(st.State == protocol.ProgramStateError && prefs.StatusError) ||
					(st.State == protocol.ProgramStateDone && prefs.StatusDone))
			if shouldNotify {
				title := st.Label
				if title == "" {
					title = blk.Title
				}
				if title == "" {
					title = s.AppName()
				}
				body := st.Message
				if body == "" {
					switch st.State {
					case protocol.ProgramStateBlocked:
						body = s.Strings().StatusBlocked
					case protocol.ProgramStateError:
						body = s.Strings().StatusError
					default:
						body = s.Strings().StatusDone
					}
				}
				s.showOSNotification(blockID, title, body)
			}
		}
	}
	s.refreshBadge()
	s.bumpStatus()
	if st.State == protocol.ProgramStateDone || st.State == protocol.ProgramStateIdle {
		s.flushLocalPromptQueue(blockID)
	}
}

func (s *Store) showOSNotification(blockID, title, body string) {
	if s.cx == nil || s.opts.DemoMode || s.opts.Embed != nil {
		return
	}
	if title == "" {
		title = s.AppName()
	}
	_ = s.cx.ShowNotification(core.Notification{
		ID:    "weft-block:" + blockID,
		Title: title,
		Body:  body,
	}, nil)
}

func (s *Store) refreshBadge() {
	if s.cx == nil || s.opts.DemoMode || s.opts.Embed != nil {
		return
	}
	count := 0
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Unread && !w.Muted {
				count++
			}
		}
	}
	s.cx.SetBadge(count)
}

// WindowStatus computes the highest-priority OSC 7501 status among all blocks in a window.
func (s *Store) WindowStatus(w *WindowState) protocol.ProgramStatus {
	if w == nil || w.Layout == nil {
		return protocol.ProgramStatus{State: protocol.ProgramStateIdle}
	}
	best := protocol.ProgramStatus{State: protocol.ProgramStateIdle}
	bestPrio := 0
	visit := func(bid string) bool {
		blk := s.Blocks[bid]
		if blk == nil {
			return true
		}
		p := statusPriority(blk.Status.State)
		if p > bestPrio {
			bestPrio = p
			best = blk.Status
		}
		return true
	}
	if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
		w.Layout.Tiled.Tree.ForEachBlock(visit)
	}
	for _, layer := range w.Layout.Floating {
		if layer.Tree != nil {
			layer.Tree.ForEachBlock(visit)
		}
	}
	return best
}

// ActivityItem represents an active (non-idle) block for the Sidebar Activity tab.
type ActivityItem struct {
	SessionID    string
	SessionLabel string
	WindowID     string
	WindowLabel  string
	Block        *BlockState
	Priority     int
}

// ActiveItems returns all blocks with non-idle OSC 7501 statuses, sorted by the active sort mode.
func (s *Store) ActiveItems() []ActivityItem {
	var out []ActivityItem
	st := s.Settings.Get()
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout == nil {
				continue
			}
			visit := func(bid string) bool {
				blk := s.Blocks[bid]
				if blk == nil || !statusEnabled(st, blk.Status.State) {
					return true
				}
				out = append(out, ActivityItem{
					SessionID:    sess.SessionID,
					SessionLabel: sess.Label,
					WindowID:     w.WindowID,
					WindowLabel:  w.Label,
					Block:        blk,
					Priority:     statusPriority(blk.Status.State),
				})
				return true
			}
			if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
				w.Layout.Tiled.Tree.ForEachBlock(visit)
			}
			for _, layer := range w.Layout.Floating {
				if layer.Tree != nil {
					layer.Tree.ForEachBlock(visit)
				}
			}
		}
	}
	if s.ActivitySort.Get() == ActivityByPriority {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Priority != out[j].Priority {
				return out[i].Priority > out[j].Priority
			}
			return out[i].Block.Status.UpdatedAt.After(out[j].Block.Status.UpdatedAt)
		})
	}
	return out
}

func statusPriority(state string) int {
	switch state {
	case protocol.ProgramStateError:
		return 5
	case protocol.ProgramStateBlocked:
		return 4
	case protocol.ProgramStateWorking:
		return 3
	case protocol.ProgramStateDone:
		return 2
	default:
		return 0
	}
}

func statusEnabled(st Settings, state string) bool {
	switch state {
	case protocol.ProgramStateWorking:
		return st.StatusWorking
	case protocol.ProgramStateBlocked:
		return st.StatusBlocked
	case protocol.ProgramStateError:
		return st.StatusError
	case protocol.ProgramStateDone:
		return st.StatusDone
	default:
		return false
	}
}

// CreateSession adds a new session with an initial tab and terminal block, and selects it.
func (s *Store) CreateSession(label string) *SessionState {
	s.sessionSeq++
	if strings.TrimSpace(label) == "" {
		label = fmt.Sprintf("Session %d", s.sessionSeq)
	}
	if rs, ok := s.backend.(RemoteSyncer); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		sv, err := rs.SyncCreateSession(ctx, label)
		cancel()
		if err != nil || sv == nil {
			if err != nil {
				s.Notify(err.Error())
			}
			return nil
		}
		sess := s.sessionFromView(*sv)
		s.Sessions = append(s.Sessions, sess)
		s.ActiveSessionID.Set(sess.SessionID)
		if w := s.ActiveWindow(); w != nil && w.Layout != nil {
			s.recordFocus(w.Layout.FocusedBlockID)
			s.focusBlockRef(w.Layout.FocusedBlockID)
		}
		s.bump()
		return sess
	}
	if s.opts.Embed != nil {
		win := s.newEmbeddedWindow()
		sess := &SessionState{SessionID: protocol.NewSessionID(), ActiveWindowID: win.WindowID, Windows: []*WindowState{win}}
		s.Sessions = append(s.Sessions, sess)
		s.ActiveSessionID.Set(sess.SessionID)
		s.bump()
		return sess
	}
	blk := s.newBlock("zsh")
	winID := protocol.NewWindowID()
	s.tabSeq++
	win := &WindowState{
		WindowID: winID,
		Label:    fmt.Sprintf("Tab %d", s.tabSeq),
		Layout:   layout.NewWindowLayout(protocol.NewLayerID(), blk.BlockID),
	}
	sess := &SessionState{
		SessionID:      protocol.NewSessionID(),
		Label:          label,
		ActiveWindowID: winID,
		Windows:        []*WindowState{win},
	}
	s.Sessions = append(s.Sessions, sess)
	s.ActiveSessionID.Set(sess.SessionID)
	s.recordFocus(blk.BlockID)
	s.bump()
	return sess
}

// SelectSession activates a session by ID.
func (s *Store) SelectSession(sessionID string) {
	for _, sess := range s.Sessions {
		if sess.SessionID == sessionID {
			s.ActiveSessionID.Set(sessionID)
			if w := s.ActiveWindow(); w != nil {
				w.Unread = false
				if w.Layout != nil {
					s.focusBlockRef(w.Layout.FocusedBlockID)
				}
			}
			s.bump()
			return
		}
	}
}

// SelectWindow activates a specific tab inside a session.
func (s *Store) SelectWindow(sessionID, windowID string) {
	for _, sess := range s.Sessions {
		if sess.SessionID != sessionID {
			continue
		}
		for _, w := range sess.Windows {
			if w.WindowID == windowID {
				sess.ActiveWindowID = windowID
				w.Unread = false
				s.refreshBadge()
				s.ActiveSessionID.Set(sessionID)
				if w.Layout != nil {
					s.focusBlockRef(w.Layout.FocusedBlockID)
				}
				s.bump()
				if rs, ok := s.backend.(RemoteSyncer); ok {
					go func() { _ = rs.SyncFocusWindow(context.Background(), sessionID, windowID) }()
				}
				return
			}
		}
	}
}

// FocusBlock focuses blockID (switching session/window if needed).
func (s *Store) FocusBlock(blockID string) {
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout != nil && w.Layout.FindLayer(blockID) != nil {
				sess.ActiveWindowID = w.WindowID
				w.Unread = false
				if blk := s.Blocks[blockID]; blk != nil {
					blk.Unread = false
				}
				w.Layout.FocusedBlockID = blockID
				s.ActiveSessionID.Set(sess.SessionID)
				s.recordFocus(blockID)
				s.focusBlockRef(blockID)
				s.bump()
				if rs, ok := s.backend.(RemoteSyncer); ok {
					sid := sess.SessionID
					go func() { _ = rs.SyncFocusBlock(context.Background(), sid, blockID) }()
				}
				return
			}
		}
	}
}

func (s *Store) focusBlockRef(blockID string) {
	if blockID == "" || s.focusAway {
		return
	}
	if blk := s.Blocks[blockID]; blk != nil && blk.Ref != nil {
		blk.Ref.Focus()
	}
	// Newly mounted panes (after split / new tab / new session) bind their Ref on commit;
	// post a follow-up focus so keyboard input lands directly in the new terminal.
	s.post(func() {
		if s.HasModalOpen() {
			return
		}
		if w := s.ActiveWindow(); w != nil && w.Layout != nil && w.Layout.FocusedBlockID == blockID {
			if blk := s.Blocks[blockID]; blk != nil && blk.Ref != nil && !blk.FindOpen && !blk.CopyMode.Active && !blk.ReadOnly {
				blk.Ref.Focus()
			}
		}
	})
}

// FocusActiveTerminal returns keyboard focus to the currently active terminal pane.
func (s *Store) FocusActiveTerminal() {
	if w := s.ActiveWindow(); w != nil && w.Layout != nil {
		s.focusBlockRef(w.Layout.FocusedBlockID)
	}
}

// handleBlockExit marks a block exited and smoothly auto-closes clean-exit shells
// when other panes or tabs remain (matching Ghostty / Rex behavior).
func (s *Store) handleBlockExit(id string, code int) {
	b := s.Blocks[id]
	if b == nil {
		return
	}
	if b.Exited {
		if code != 0 && b.ExitCode == 0 {
			b.ExitCode = code
			s.bumpStatus()
		}
		return
	}
	b.Exited = true
	b.ExitCode = code
	s.bumpStatus()
	s.bump()
	if e := s.opts.Embed; e != nil {
		if e.OnExit != nil {
			e.OnExit(b)
		}
		if e.KeepExited || s.Blocks[id] != b {
			return
		}
	}

	if s.opts.DemoMode || code != 0 {
		return
	}
	// Clean exit (code 0): auto-close if it's a floating pane, one of multiple panes,
	// or a tab in a multi-tab session. Keep the final pane open with Restart/Close bar.
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout == nil {
				continue
			}
			layer := w.Layout.FindLayer(id)
			if layer == nil {
				continue
			}
			if layer.Kind == protocol.LayerKindFloating {
				s.closePaneInWindow(sess, w, id)
				return
			}
			if layer.Tree != nil && layer.Tree.HasMultipleBlocks() {
				s.closePaneInWindow(sess, w, id)
				return
			}
			if len(sess.Windows) > 1 {
				s.closeTabInSession(sess, w.WindowID)
				return
			}
			return
		}
	}
}

// RestartBlock replaces an exited pane with a fresh live shell in place.
func (s *Store) RestartBlock(blockID string) {
	if blockID == "" {
		return
	}
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	layer := win.Layout.FindLayer(blockID)
	if layer == nil || layer.Tree == nil {
		return
	}
	if _, isRemote := s.backend.(RemoteSyncer); !isRemote {
		// Standalone/local mode: reopen terminal in place on the same block.
		blk := s.Blocks[blockID]
		if blk == nil {
			return
		}
		if blk.Terminal != nil {
			_ = blk.Terminal.Close()
		}
		blk.Exited = false
		blk.ExitCode = 0
		blk.SessionID, blk.Conn = "", nil
		blk.Link, blk.LinkError = hostconn.Connecting, ""
		blk.Terminal = s.openTerminalForBlock(blk)
		s.focusBlockRef(blockID)
		s.bump()
		return
	}
	// Remote server mode: if multiple panes exist, split & close the exited pane in place;
	// if sole pane in tab, open a fresh tab with the same label and close the old tab.
	if layer.Tree.HasMultipleBlocks() {
		win.Layout.FocusedBlockID = blockID
		s.splitPane(layout.DirRight)
		s.closePane(blockID)
		return
	}
	oldLabel := win.Label
	oldWinID := win.WindowID
	s.newTab(oldLabel)
	if s.ActiveWindow() != nil && s.ActiveWindow().WindowID != oldWinID {
		s.closeTab(oldWinID)
	}
}

// CommitSplitRatio persists a finished split-divider drag ratio to the remote server.
func (s *Store) CommitSplitRatio(windowID, path string, ratio float64) {
	rs, ok := s.backend.(RemoteSyncer)
	if !ok {
		return
	}
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.WindowID == windowID && w.Layout != nil {
				sid := sess.SessionID
				bid := w.Layout.FocusedBlockID
				s.goSync(func() {
					_ = rs.SyncSetSplitRatio(context.Background(), sid, windowID, bid, path, ratio)
				})
				return
			}
		}
	}
}

func (s *Store) recordFocus(blockID string) {
	if blockID == "" {
		return
	}
	if len(s.FocusHistory) > 0 && s.FocusHistory[len(s.FocusHistory)-1] == blockID {
		return
	}
	s.FocusHistory = append(s.FocusHistory, blockID)
	if len(s.FocusHistory) > 64 {
		s.FocusHistory = s.FocusHistory[len(s.FocusHistory)-64:]
	}
}

// SetSplitRatio updates a tiled split divider ratio in real time.
func (s *Store) SetSplitRatio(windowID, path string, ratio float64) {
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.WindowID == windowID && w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
				if err := w.Layout.Tiled.Tree.SetSplitRatio(path, ratio); err == nil {
					s.bump()
				}
				return
			}
		}
	}
}

// ToggleSessionCollapsed toggles a session group's collapse state in the sidebar.
func (s *Store) ToggleSessionCollapsed(sessionID string) {
	s.CollapsedSessions[sessionID] = !s.CollapsedSessions[sessionID]
	s.bump()
}

// AddHost registers a remote host target.
func (s *Store) AddHost(name, address string) {
	s.AddHostWithToken(name, address, "")
}

// AddHostWithToken registers a remote host target with an optional bearer token.
func (s *Store) AddHostWithToken(name, address, token string) {
	name = strings.TrimSpace(name)
	address = strings.TrimSpace(address)
	token = strings.TrimSpace(token)
	if address == "" {
		return
	}
	if name == "" {
		name = address
	}
	host := protocol.HostConfig{
		HostID:  protocol.NewHostID(),
		Name:    name,
		Kind:    "remote",
		Address: address,
		Token:   token,
	}
	s.Hosts = append(s.Hosts, host)
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		go func() { _ = rs.SyncPutHost(context.Background(), host) }()
	}
}

// SendQuickReply writes a quick approval/control reply (e.g. "y\r", "n\r", "\x1b", "\x03")
// directly to the target pane (or active pane when blockID is empty) and informs the detector.
func (s *Store) SendQuickReply(blockID, payload string) {
	if blockID == "" {
		if blk := s.ActiveBlock(); blk != nil {
			blockID = blk.BlockID
		}
	}
	blk := s.Blocks[blockID]
	if blk == nil || blk.Terminal == nil || blk.ReadOnly {
		return
	}
	blk.Terminal.Send([]byte(payload))
	if blk.AgentDetector != nil {
		blk.AgentDetector.FeedInput([]byte(payload))
	}
	s.FocusBlock(blockID)
}

func (s *Store) setLastRemoteTarget(addr, token, name string) {
	s.mu.Lock()
	s.lastRemoteAddr = strings.TrimSpace(addr)
	s.lastRemoteToken = strings.TrimSpace(token)
	s.lastRemoteName = strings.TrimSpace(name)
	s.mu.Unlock()
}

func (s *Store) stopAutoReconnect() {
	s.mu.Lock()
	if s.reconnectCancel != nil {
		s.reconnectCancel()
		s.reconnectCancel = nil
	}
	s.mu.Unlock()
}

func (s *Store) startAutoReconnect() {
	if s.opts.DemoMode || s.closed.Load() {
		return
	}
	s.mu.Lock()
	addr := s.lastRemoteAddr
	token := s.lastRemoteToken
	name := s.lastRemoteName
	localUnix := false
	if addr == "" && s.opts.ServerAddr != "" && strings.HasPrefix(s.opts.ServerAddr, "unix://") {
		addr = s.opts.ServerAddr
		token = s.opts.ServerToken
		name = "Local"
		localUnix = true
	}
	if addr == "" {
		s.mu.Unlock()
		return
	}
	if s.reconnectCancel != nil {
		s.reconnectCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.reconnectCancel = cancel
	s.mu.Unlock()

	go func() {
		delays := []time.Duration{400 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}
		for attempt := 0; ; attempt++ {
			wait := delays[min(attempt, len(delays)-1)]
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if s.closed.Load() {
				return
			}
			if localUnix {
				if s.reconnectLocalServer(addr, token) == nil {
					return
				}
				continue
			}
			if err := s.ConnectRemote(addr, token, name); err == nil {
				return
			}
		}
	}()
}

// reconnectLocalServer restarts the local unix server (when EnsureLocalServer is provided),
// re-dials it, and restores live terminal streams so panes never stay stranded on [Disconnected].
func (s *Store) reconnectLocalServer(addr, token string) error {
	if s.opts.EnsureLocalServer != nil {
		_ = s.opts.EnsureLocalServer()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	cb, err := DialClientBackend(ctx, addr, token)
	cancel()
	if err != nil {
		return err
	}
	done := make(chan struct{})
	s.post(func() {
		defer close(done)
		if s.closed.Load() {
			_ = cb.Close()
			return
		}
		s.stopAutoReconnect()
		s.useBackend(cb, addr)
		s.ConnectedHostID.Set("local")
		s.ConnectedHostName.Set("Local")
		if !s.bootstrapFromRemote(cb) {
			s.disposeAllBlocks()
			s.Sessions = nil
			s.CreateSession("Main")
		}
		s.Notify("Reconnected to Local")
		s.bump()
	})
	<-done
	return nil
}

// ReconnectNow immediately attempts to reconnect to the last remote host or local server.
func (s *Store) ReconnectNow() {
	s.stopAutoReconnect()
	s.mu.Lock()
	addr := s.lastRemoteAddr
	token := s.lastRemoteToken
	name := s.lastRemoteName
	s.mu.Unlock()
	if addr == "" && s.opts.ServerAddr != "" && strings.HasPrefix(s.opts.ServerAddr, "unix://") {
		go func() {
			_ = s.reconnectLocalServer(s.opts.ServerAddr, s.opts.ServerToken)
		}()
		return
	}
	if addr == "" {
		hosts := core.Untracked(s.cx, s.PairedHosts.Get)
		if len(hosts) > 0 {
			addr, token, name = hosts[0].Endpoint, hosts[0].Token, hosts[0].Name
		}
	}
	if addr == "" {
		return
	}
	go func() {
		_ = s.ConnectRemote(addr, token, name)
	}()
}

// HasLastRemote reports whether a remote host target is known for one-tap reconnection.
func (s *Store) HasLastRemote() bool {
	s.mu.Lock()
	has := s.lastRemoteAddr != ""
	s.mu.Unlock()
	return has || len(core.Untracked(s.cx, s.PairedHosts.Get)) > 0
}

// RemoveHost removes a non-local host configuration.
func (s *Store) RemoveHost(hostID string) {
	if hostID == "local" {
		return
	}
	kept := s.Hosts[:0]
	for _, h := range s.Hosts {
		if h.HostID != hostID {
			kept = append(kept, h)
		}
	}
	s.Hosts = kept
	if s.ConnectedHostID.Get() == hostID {
		s.ConnectHost("local")
	}
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		go func() { _ = rs.SyncRemoveHost(context.Background(), hostID) }()
	}
}

// ConnectHost switches the active backend to the selected host (local or remote).
func (s *Store) ConnectHost(hostID string) {
	s.stopAutoReconnect()
	if hostID == "local" {
		s.setLastRemoteTarget("", "", "")
		if s.opts.ServerAddr != "" {
			s.ConnectionStatus.Set("connecting")
			addr := s.opts.ServerAddr
			token := s.opts.ServerToken
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cb, err := DialClientBackend(ctx, addr, token)
				cancel()
				s.post(func() {
					if err == nil {
						s.useBackend(cb, addr)
						s.ConnectedHostID.Set("local")
						s.ConnectedHostName.Set("Local")
						if !s.bootstrapFromRemote(cb) {
							s.disposeAllBlocks()
							s.Sessions = nil
							s.CreateSession("Main")
						}
						s.Notify("Connected to Local")
						s.bump()
						return
					}
					s.disposeAllBlocks()
					s.Sessions = nil
					s.useBackend(s.newLocalBackend(s.opts.DemoMode), "local")
					s.ConnectedHostName.Set("Local")
					s.CreateSession("Main")
					s.Notify("Connected to Local")
					s.bump()
				})
			}()
			return
		}
		s.disposeAllBlocks()
		s.Sessions = nil
		s.useBackend(s.newLocalBackend(s.opts.DemoMode), "local")
		s.ConnectedHostName.Set("Local")
		s.CreateSession("Main")
		s.Notify("Connected to Local")
		s.bump()
		return
	}
	var target *protocol.HostConfig
	for i := range s.Hosts {
		if s.Hosts[i].HostID == hostID {
			target = &s.Hosts[i]
			break
		}
	}
	if target == nil {
		return
	}
	s.ConnectionStatus.Set("connecting")
	addr := target.Address
	token := target.Token
	name := target.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cb, err := DialClientBackend(ctx, addr, token)
		cancel()
		s.post(func() {
			if err != nil {
				s.ConnectionStatus.Set("disconnected")
				s.Notify(fmt.Sprintf("Failed to connect to %s: %v", name, err))
				return
			}
			s.setLastRemoteTarget(addr, token, name)
			s.useBackend(cb, hostID)
			s.ConnectedHostName.Set(name)
			_ = s.bootstrapFromRemote(cb)
			s.Notify("Connected to " + name)
			s.bump()
		})
	}()
}

// UpdateSettings atomically replaces settings and propagates cursor/appearance changes.
func (s *Store) UpdateSettings(fn func(*Settings)) {
	st := core.Untracked(s.cx, s.Settings.Get)
	prevCursor := st.CursorStyle
	prevScheme := st.ColorScheme
	fn(&st)
	s.allowRemoteControl.Store(st.AllowRemoteControl)
	s.holdFocus()
	s.Settings.Set(st)
	if st.CursorStyle != prevCursor {
		cs := st.TerminalCursorStyle()
		for _, blk := range s.Blocks {
			if blk.Terminal != nil {
				blk.Terminal.SetCursor(cs)
			}
		}
	}
	if st.ColorScheme != prevScheme && s.cx != nil && s.opts.Embed == nil {
		switch st.ColorScheme {
		case "dark":
			s.cx.SetAppearance(core.AppearanceDark)
		case "light":
			s.cx.SetAppearance(core.AppearanceLight)
		default:
			s.cx.SetAppearance(core.AppearanceSystem)
		}
	}
	s.persistSettings(st, core.Untracked(s.cx, s.SidebarWidth.Get))
	s.bumpStatus()
}

// SetSidebarWidth updates the docked sidebar width within [MinSidebarWidth, MaxSidebarWidth].
func (s *Store) SetSidebarWidth(w float64, commit bool) {
	if w < MinSidebarWidth {
		w = MinSidebarWidth
	}
	if w > MaxSidebarWidth {
		w = MaxSidebarWidth
	}
	s.SidebarWidth.Set(w)
	if commit {
		s.persistSettings(core.Untracked(s.cx, s.Settings.Get), w)
	}
}

// NotifyGridResize triggers lightweight status/inspector updates when a terminal grid resizes.
func (s *Store) NotifyGridResize() {
	s.bumpStatus()
}

func (s *Store) persistSettings(st Settings, sidebarWidth float64) {
	if s.persistedSettings != nil {
		s.persistedSettings.Set(st.ToPersisted(sidebarWidth))
	}
}

// ApplyPendingChord updates the Key Sequence Hints HUD signals from a Matcher result.
func (s *Store) SyncMatcherHUD() {
	if s.matcher == nil {
		return
	}
	s.holdFocus()
	s.ActiveMode.Set(s.matcher.ActiveMode())
	prefix := s.matcher.PendingPrefix()
	s.PendingChord.Set(prefix)
	if len(prefix) > 0 {
		s.KeyHints.Set(s.matcher.PendingHints())
	} else if s.matcher.ActiveMode() != "" {
		s.KeyHints.Set(s.matcher.ModeHints())
	} else {
		s.KeyHints.Set(nil)
	}
	s.KeymapRev.Update(func(v uint64) uint64 { return v + 1 })
}

// HasModalOpen reports whether Palette, Settings, or Pair Device modal is open.
func (s *Store) HasModalOpen() bool {
	return s.PaletteOpen.Get() || s.SettingsOpen.Get() || s.PairModalOpen.Get() ||
		s.SnippetsOpen.Get() || s.QuickSelectOpen.Get() ||
		s.RenamingWindowID.Get() != "" || s.RenamingSessionID.Get() != ""
}
