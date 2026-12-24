package protocol

import (
	"encoding/json"
	"time"
)

// Layer kinds.
const (
	LayerKindTiled    = "tiled"
	LayerKindFloating = "floating"
)

// Layout split axes.
const (
	AxisHorizontal = "horizontal"
	AxisVertical   = "vertical"
)

// Program status states reported via OSC 7501 or OSC 9;4.
const (
	ProgramStateIdle    = "idle"
	ProgramStateWorking = "working"
	ProgramStateBlocked = "blocked"
	ProgramStateError   = "error"
	ProgramStateDone    = "done"
)

// Principal identifies an authenticated caller or owner.
type Principal struct {
	ID       string            `json:"id"`
	Name     string            `json:"name,omitempty"`
	Kind     string            `json:"kind,omitempty"`
	Roles    []string          `json:"roles,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// ClientInfo describes a connecting client's identity and capabilities.
type ClientInfo struct {
	Name         string            `json:"name,omitempty"`
	Version      string            `json:"version,omitempty"`
	Platform     string            `json:"platform,omitempty"`
	Kind         string            `json:"kind,omitempty"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// ClientRecord represents an active connected client tracked by the server.
type ClientRecord struct {
	ClientID    string     `json:"client_id"`
	SessionID   string     `json:"session_id,omitempty"`
	Principal   *Principal `json:"principal,omitempty"`
	Info        ClientInfo `json:"info"`
	Transport   string     `json:"transport,omitempty"`
	RemoteAddr  string     `json:"remote_addr,omitempty"`
	ConnectedAt time.Time  `json:"connected_at"`
	LastSeenAt  time.Time  `json:"last_seen_at,omitempty"`
}

// WhoAmI is returned by the caller identity inspection RPC.
type WhoAmI struct {
	ClientID  string     `json:"client_id"`
	SessionID string     `json:"session_id,omitempty"`
	Principal *Principal `json:"principal,omitempty"`
	Info      ClientInfo `json:"info,omitempty"`
}

// ServerVersion holds server build and protocol version metadata.
type ServerVersion struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	BuildDate string `json:"build_date,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	GoVersion string `json:"go_version,omitempty"`
}

// ServerStatus summarizes runtime health and counters for the Weft daemon.
type ServerStatus struct {
	Running       bool          `json:"running"`
	PID           int           `json:"pid,omitempty"`
	SocketPath    string        `json:"socket_path,omitempty"`
	ListenAddrs   []string      `json:"listen_addrs,omitempty"`
	StartedAt     time.Time     `json:"started_at"`
	UptimeSeconds int64         `json:"uptime_seconds"`
	SessionCount  int           `json:"session_count"`
	ClientCount   int           `json:"client_count"`
	BlockCount    int           `json:"block_count"`
	Version       ServerVersion `json:"version"`
}

// SessionSummary provides lightweight metadata when listing sessions.
type SessionSummary struct {
	SessionID      string    `json:"session_id"`
	Label          string    `json:"label,omitempty"`
	Revision       uint64    `json:"revision"`
	ActiveWindowID string    `json:"active_window_id,omitempty"`
	WindowCount    int       `json:"window_count"`
	BlockCount     int       `json:"block_count"`
	ClientCount    int       `json:"client_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
}

// SessionView is the full serialized snapshot of a Weft session.
type SessionView struct {
	Revision       uint64       `json:"revision"`
	SessionID      string       `json:"session_id"`
	Label          string       `json:"label,omitempty"`
	ActiveWindowID string       `json:"active_window_id,omitempty"`
	Windows        []WindowView `json:"windows"`
}

// WindowView describes a window (tab) within a session.
type WindowView struct {
	WindowID       string      `json:"window_id"`
	Label          string      `json:"label,omitempty"`
	FocusedBlockID string      `json:"focused_block_id,omitempty"`
	ZoomedBlockID  string      `json:"zoomed_block_id,omitempty"`
	Muted          bool        `json:"muted,omitempty"`
	Unread         bool        `json:"unread,omitempty"`
	Layers         []LayerView `json:"layers"`
}

// LayerView describes either the tiled base layer or a floating layer inside a window.
type LayerView struct {
	LayerID   string          `json:"layer_id"`
	Kind      string          `json:"kind"`
	Bounds    [4]float64      `json:"bounds"`
	Minimized bool            `json:"minimized,omitempty"`
	ZIndex    int             `json:"z_index"`
	Layout    *LayoutNodeView `json:"layout,omitempty"`
	Blocks    []BlockView     `json:"blocks,omitempty"`
}

// LayoutNodeView is a serialized node of a binary split tree with computed normalized rect.
type LayoutNodeView struct {
	Rect    [4]float64      `json:"rect"`
	BlockID string          `json:"block_id,omitempty"`
	Axis    string          `json:"axis,omitempty"`
	Ratio   float64         `json:"ratio,omitempty"`
	First   *LayoutNodeView `json:"first,omitempty"`
	Second  *LayoutNodeView `json:"second,omitempty"`
}

// HostFlavorPrefix starts the flavor of a pane that an app built on Weft renders itself, such as "app:monitor". A server only keeps its place in the layout.
const HostFlavorPrefix = "app:"

// BlockView describes a terminal or custom block hosted inside a layer.
type BlockView struct {
	BlockID        string         `json:"block_id"`
	Label          string         `json:"label,omitempty"`
	CreatorName    string         `json:"creator_name,omitempty"`
	Flavor         string         `json:"flavor,omitempty"`
	HostID         string         `json:"host_id,omitempty"`
	Owner          string         `json:"owner,omitempty"`
	Title          string         `json:"title,omitempty"`
	Pwd            string         `json:"pwd,omitempty"`
	GitBranch      string         `json:"git_branch,omitempty"`
	GitDirty       bool           `json:"git_dirty,omitempty"`
	Exited         bool           `json:"exited,omitempty"`
	ExitCode       *int           `json:"exit_code,omitempty"`
	Status         *ProgramStatus `json:"status,omitempty"`
	AgentSessionID string         `json:"agent_session_id,omitempty"`
	QueuedPrompts  int            `json:"queued_prompts,omitempty"`
	Ports          []PortInfo     `json:"ports,omitempty"`
	URL            string         `json:"url,omitempty"`
	FilePath       string         `json:"file_path,omitempty"`
	DiffSource     string         `json:"diff_source,omitempty"`
	Cols           int            `json:"cols,omitempty"`
	Rows           int            `json:"rows,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

// QueuedPrompt represents a user or agent prompt queued to submit to a pane when ready.
type QueuedPrompt struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AgentMessage represents an inter-agent or user-to-agent message delivered to a block inbox.
type AgentMessage struct {
	ID        string    `json:"id"`
	From      string    `json:"from,omitempty"`
	TargetID  string    `json:"target_id"`
	ReplyTo   string    `json:"reply_to,omitempty"`
	Text      string    `json:"text"`
	Read      bool      `json:"read,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// BlockCreatorInfo describes a registered block creator.
type BlockCreatorInfo struct {
	Name        string         `json:"name"`
	Flavor      string         `json:"flavor,omitempty"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema,omitempty"`
	BuiltIn     bool           `json:"built_in,omitempty"`
}

// ActionSpec describes a named action invocable via keybindings or CLI.
type ActionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Args        map[string]any `json:"args,omitempty"`
}

// KeyBindingSpec describes a single keybinding entry in a mode.
type KeyBindingSpec struct {
	Key         string         `json:"key"`
	Mode        string         `json:"mode,omitempty"`
	Action      string         `json:"action"`
	Args        map[string]any `json:"args,omitempty"`
	Description string         `json:"description,omitempty"`
}

// ModeSpec describes a keymap mode and its bindings.
type ModeSpec struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Bindings    []KeyBindingSpec `json:"bindings,omitempty"`
}

// KeymapResponse is returned when querying active modes and keybindings.
type KeymapResponse struct {
	ActiveMode string           `json:"active_mode,omitempty"`
	Modes      []ModeSpec       `json:"modes"`
	Bindings   []KeyBindingSpec `json:"bindings,omitempty"`
}

// HostConfig describes a local or remote Weft host target.
type HostConfig struct {
	HostID     string            `json:"host_id"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind,omitempty"`
	Address    string            `json:"address,omitempty"`
	Token      string            `json:"token,omitempty"`
	User       string            `json:"user,omitempty"`
	Port       int               `json:"port,omitempty"`
	Identity   string            `json:"identity,omitempty"`
	SocketPath string            `json:"socket_path,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

// ProgramStatus holds agent/program progress reported via OSC 7501 or OSC 9;4.
type ProgramStatus struct {
	App       string    `json:"app,omitempty"`
	State     string    `json:"state"`
	ID        string    `json:"id,omitempty"`
	Label     string    `json:"label,omitempty"`
	Message   string    `json:"message,omitempty"`
	Progress  *float64  `json:"progress,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ResumeRecord captures session resume metadata reported via OSC 7577.
type ResumeRecord struct {
	Command   []string          `json:"command,omitempty"`
	Dir       string            `json:"dir,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Chosen    bool              `json:"chosen,omitempty"`
	Trusted   bool              `json:"trusted,omitempty"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// TerminalNotification represents a notification emitted via OSC 9 or OSC 777.
type TerminalNotification struct {
	Title     string    `json:"title,omitempty"`
	Body      string    `json:"body,omitempty"`
	Urgency   string    `json:"urgency,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// TerminalModes snapshots active DEC/ANSI terminal modes for a block.
type TerminalModes struct {
	AltScreen          bool `json:"alt_screen,omitempty"`
	BracketedPaste     bool `json:"bracketed_paste,omitempty"`
	ApplicationCursor  bool `json:"application_cursor,omitempty"`
	ApplicationKeypad  bool `json:"application_keypad,omitempty"`
	AutoWrap           bool `json:"auto_wrap,omitempty"`
	CursorVisible      bool `json:"cursor_visible,omitempty"`
	FocusReporting     bool `json:"focus_reporting,omitempty"`
	MouseTracking      int  `json:"mouse_tracking,omitempty"`
	MouseSGR           bool `json:"mouse_sgr,omitempty"`
	SynchronizedOutput bool `json:"synchronized_output,omitempty"`
	KittyKeyboardFlags int  `json:"kitty_keyboard_flags,omitempty"`
}

// PortInfo describes a listening network port owned by a process inside a block.
type PortInfo struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol,omitempty"`
	Address  string `json:"address,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Process  string `json:"process,omitempty"`
	BlockID  string `json:"block_id,omitempty"`
}

// ProcessInfo describes a process running inside a block.
type ProcessInfo struct {
	PID     int      `json:"pid"`
	PPID    int      `json:"ppid,omitempty"`
	Name    string   `json:"name,omitempty"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Cwd     string   `json:"cwd,omitempty"`
	User    string   `json:"user,omitempty"`
	State   string   `json:"state,omitempty"`
}

// Event represents a sequenced pub/sub notification from the Weft server.
type Event struct {
	Seq            uint64          `json:"seq"`
	Type           string          `json:"type"`
	SessionID      string          `json:"session_id,omitempty"`
	WindowID       string          `json:"window_id,omitempty"`
	BlockID        string          `json:"block_id,omitempty"`
	ClientID       string          `json:"client_id,omitempty"`
	OriginClientID string          `json:"origin_client_id,omitempty"`
	Timestamp      time.Time       `json:"timestamp"`
	Data           json.RawMessage `json:"data,omitempty"`
}

// MethodDoc describes an RPC method for `api list` and `api describe`.
type MethodDoc struct {
	Name         string         `json:"name"`
	Summary      string         `json:"summary,omitempty"`
	Description  string         `json:"description,omitempty"`
	Category     string         `json:"category,omitempty"`
	Streaming    bool           `json:"streaming,omitempty"`
	ParamsSchema map[string]any `json:"params_schema,omitempty"`
	ResultSchema map[string]any `json:"result_schema,omitempty"`
	Examples     []string       `json:"examples,omitempty"`
}
