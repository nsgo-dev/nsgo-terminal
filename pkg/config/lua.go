package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// DefaultEvalTimeout bounds Lua config loading and action execution so a
// runaway script can never hang the Weft app or server.
const DefaultEvalTimeout = 5 * time.Second

// Binding represents an effective keybinding in the Weft keymap.
type Binding struct {
	Key     string         `json:"key"`
	Display string         `json:"display"`
	Mode    string         `json:"mode,omitempty"`
	Strokes []string       `json:"strokes"`
	Action  string         `json:"action"`
	Args    map[string]any `json:"args,omitempty"`
	Source  string         `json:"source,omitempty"`
	RawKey  string         `json:"raw_key,omitempty"`
}

// ModeConfig configures a named keymap mode registered via `weft.mode`.
type ModeConfig struct {
	Name      string   `json:"name"`
	Exclusive bool     `json:"exclusive"`
	Blocked   []string `json:"blocked,omitempty"`
	Source    string   `json:"source,omitempty"`
}

// ActionArgSpec describes an argument accepted by a Lua-defined action.
type ActionArgSpec struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Default     any    `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// ActionSpec describes a custom action registered via `weft.action`.
type ActionSpec struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Category    string          `json:"category,omitempty"`
	Description string          `json:"description,omitempty"`
	Args        []ActionArgSpec `json:"args,omitempty"`
	Source      string          `json:"source,omitempty"`
	HasRunner   bool            `json:"has_runner"`
}

// ActionContext carries active client/session context into a Lua action's
// `run(ctx, args)` callback.
type ActionContext struct {
	SessionID string         `json:"session_id,omitempty"`
	TabID     string         `json:"tab_id,omitempty"`
	PaneID    string         `json:"pane_id,omitempty"`
	Mode      string         `json:"mode,omitempty"`
	ClientID  string         `json:"client_id,omitempty"`
	Extra     map[string]any `json:"extra,omitempty"`
}

// CallFunc invokes a Weft RPC method on behalf of `weft.call(method, params)`.
type CallFunc func(method string, params map[string]any) (any, error)

// QueueFunc enqueues a client action on behalf of `weft.client.queue(action, args)`.
type QueueFunc func(action string, args map[string]any)

// HostBridge connects Lua actions to the hosting Weft client/server runtime.
type HostBridge struct {
	Call  CallFunc
	Queue QueueFunc
}

// Snapshot is an immutable view of a loaded or validated Weft configuration.
type Snapshot struct {
	Path       string                `json:"path"`
	Exists     bool                  `json:"exists"`
	Hash       string                `json:"hash"`
	Generation uint64                `json:"generation"`
	Bindings   []Binding             `json:"bindings"`
	Modes      map[string]ModeConfig `json:"modes"`
	Actions    map[string]ActionSpec `json:"actions"`
	Settings   map[string]any        `json:"settings"`
	Warnings   []string              `json:"warnings,omitempty"`
	apple      bool
}

// Clone returns a deep copy of the snapshot so callers cannot mutate manager state.
func (s *Snapshot) Clone() *Snapshot {
	if s == nil {
		return nil
	}
	cp := &Snapshot{
		Path:       s.Path,
		Exists:     s.Exists,
		Hash:       s.Hash,
		Generation: s.Generation,
		Bindings:   make([]Binding, len(s.Bindings)),
		Modes:      make(map[string]ModeConfig, len(s.Modes)),
		Actions:    make(map[string]ActionSpec, len(s.Actions)),
		Settings:   cloneAnyMap(s.Settings),
		apple:      s.apple,
	}
	for i, b := range s.Bindings {
		cp.Bindings[i] = cloneBinding(b)
	}
	for k, m := range s.Modes {
		mc := m
		if len(m.Blocked) > 0 {
			mc.Blocked = append([]string(nil), m.Blocked...)
		}
		cp.Modes[k] = mc
	}
	for k, a := range s.Actions {
		ac := a
		if len(a.Args) > 0 {
			ac.Args = make([]ActionArgSpec, len(a.Args))
			for i, arg := range a.Args {
				arg.Default = cloneAny(arg.Default)
				ac.Args[i] = arg
			}
		}
		cp.Actions[k] = ac
	}
	if len(s.Warnings) > 0 {
		cp.Warnings = append([]string(nil), s.Warnings...)
	}
	return cp
}

// BindingMap returns the active bindings keyed by their canonical key string.
func (s *Snapshot) BindingMap() map[string]Binding {
	out := make(map[string]Binding, len(s.Bindings))
	for _, b := range s.Bindings {
		out[b.Key] = cloneBinding(b)
	}
	return out
}

// FindBinding looks up an active binding by any valid key specification string.
func (s *Snapshot) FindBinding(keySpec string) (Binding, bool) {
	ks, err := ParseKeySpecWith(keySpec, s.apple)
	if err != nil {
		return Binding{}, false
	}
	canon := ks.Canonical()
	for _, b := range s.Bindings {
		if b.Key == canon {
			return cloneBinding(b), true
		}
	}
	return Binding{}, false
}

// NewMatcher builds a stateful Matcher from this snapshot using the snapshot's
// AppleKeys setting.
func (s *Snapshot) NewMatcher() *Matcher {
	return NewMatcherWith(s, s.apple)
}

// Option configures a Manager or Check call.
type Option func(*options)

type options struct {
	apple       bool
	appleSet    bool
	timeout     time.Duration
	useDefaults bool
}

func resolveOptions(opts []Option) options {
	o := options{
		apple:       DefaultAppleKeys(),
		timeout:     DefaultEvalTimeout,
		useDefaults: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// WithAppleKeys overrides platform detection for resolving "mod" ("cmd" when
// true, "ctrl" when false).
func WithAppleKeys(apple bool) Option {
	return func(o *options) {
		o.apple = apple
		o.appleSet = true
	}
}

// WithEvalTimeout sets the maximum duration allowed for Lua config loading and
// individual action runs.
func WithEvalTimeout(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.timeout = d
		}
	}
}

// WithDefaults controls whether DefaultBindings are pre-populated before
// evaluating `init.lua`. Defaults to true.
func WithDefaults(enabled bool) Option {
	return func(o *options) {
		o.useDefaults = enabled
	}
}

// DefaultConfigPath returns the Weft config file path, honoring:
// 1. WEFT_CONFIG environment variable
// 2. On Windows: %AppData%\weft\init.lua
// 3. On Unix/macOS: $XDG_CONFIG_HOME/weft/init.lua or ~/.config/weft/init.lua
func DefaultConfigPath() string {
	if env := strings.TrimSpace(os.Getenv("WEFT_CONFIG")); env != "" {
		return env
	}
	return AppConfigPath("weft")
}

// AppConfigPath returns where an app named dir, such as one built with pkg/app, has its configuration file: beside Weft's own, with the name of the app in place of weft.
func AppConfigPath(dir string) string {
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("AppData")); appData != "" {
			return filepath.Join(appData, dir, "init.lua")
		}
		if base, err := os.UserConfigDir(); err == nil && base != "" {
			return filepath.Join(base, dir, "init.lua")
		}
		return filepath.Join(dir, "init.lua")
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, dir, "init.lua")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", dir, "init.lua")
	}
	return filepath.Join(".config", dir, "init.lua")
}

// DefaultBindings returns the built-in Weft default keybindings normalized for
// the current platform.
func DefaultBindings() []Binding {
	return DefaultBindingsWith(DefaultAppleKeys())
}

// DefaultBindingsWith returns the built-in Weft default keybindings normalized
// with explicit AppleKeys control.
func DefaultBindingsWith(apple bool) []Binding {
	type defSpec struct {
		key    string
		action string
		args   map[string]any
	}
	specs := []defSpec{
		{key: "mod+t", action: "tab.create"},
		{key: "mod+r", action: "tab.rename"},
		{key: "mod+w", action: "pane.close"},
		{key: "shift+mod+w", action: "tab.close"},
		{key: "mod+d", action: "pane.split", args: map[string]any{"direction": "right"}},
		{key: "shift+mod+d", action: "pane.split", args: map[string]any{"direction": "down"}},
		{key: "shift+mod+z", action: "pane.zoom"},
		{key: "mod+b", action: "ui.sidebar.toggle"},
		{key: "mod+f", action: "pane.find"},
		{key: "shift+mod+p", action: "ui.palette.toggle"},
		{key: "mod+k", action: "ui.palette.toggle"},
		{key: "mod+,", action: "ui.settings.open"},
		{key: "mod+=", action: "ui.font.increase"},
		{key: "mod+-", action: "ui.font.decrease"},
		{key: "mod+0", action: "ui.font.reset"},
		{key: "mod+n", action: "window.create"},
		{key: "shift+mod+[", action: "tab.prev"},
		{key: "shift+mod+]", action: "tab.next"},
		{key: "mod+[", action: "pane.focus", args: map[string]any{"direction": "prev"}},
		{key: "mod+]", action: "pane.focus", args: map[string]any{"direction": "next"}},
		{key: "shift+mod+t", action: "pane.undo_close"},
		{key: "alt+mod+left", action: "pane.focus", args: map[string]any{"direction": "left"}},
		{key: "alt+mod+right", action: "pane.focus", args: map[string]any{"direction": "right"}},
		{key: "alt+mod+up", action: "pane.focus", args: map[string]any{"direction": "up"}},
		{key: "alt+mod+down", action: "pane.focus", args: map[string]any{"direction": "down"}},
	}
	for i := 1; i <= 9; i++ {
		specs = append(specs, defSpec{
			key:    fmt.Sprintf("mod+%d", i),
			action: "tab.select",
			args:   map[string]any{"index": i},
		})
	}

	out := make([]Binding, 0, len(specs))
	for _, s := range specs {
		ks, err := ParseKeySpecWith(s.key, apple)
		if err != nil {
			continue
		}
		out = append(out, Binding{
			Key:     ks.Canonical(),
			Display: ks.Display(),
			Mode:    ks.Mode,
			Strokes: ks.Strokes,
			Action:  s.action,
			Args:    cloneAnyMap(s.args),
			Source:  "builtin",
			RawKey:  s.key,
		})
	}
	return out
}

// Manager owns a live sandboxed Lua 5.1 configuration state, supports atomic
// reloads with generation tracking, and executes Lua-defined actions.
type Manager struct {
	mu       sync.Mutex
	path     string
	opts     options
	state    *luaRuntime
	snapshot *Snapshot
	gen      uint64
}

type luaRuntime struct {
	L       *lua.LState
	runners map[string]*lua.LFunction
	bridge  *HostBridge
}

// NewManager creates a Manager configured for path (defaulting to
// DefaultConfigPath when path is empty). Call Reload to load from disk.
func NewManager(path string, opts ...Option) *Manager {
	if path == "" {
		path = DefaultConfigPath()
	}
	return &Manager{
		path: path,
		opts: resolveOptions(opts),
	}
}

// LoadFile creates a Manager for path and immediately loads and evaluates the
// configuration file.
func LoadFile(path string, opts ...Option) (*Manager, *Snapshot, error) {
	m := NewManager(path, opts...)
	snap, err := m.Reload()
	if err != nil {
		return nil, nil, err
	}
	return m, snap, nil
}

// LoadString creates a Manager backed by an in-memory Lua configuration string.
func LoadString(source, name string, opts ...Option) (*Manager, *Snapshot, error) {
	if name == "" {
		name = "init.lua"
	}
	m := &Manager{
		path: name,
		opts: resolveOptions(opts),
	}
	rt, snap, err := evalLuaConfig([]byte(source), name, true, 1, m.opts)
	if err != nil {
		return nil, nil, err
	}
	m.state = rt
	m.snapshot = snap
	m.gen = 1
	return m, snap.Clone(), nil
}

// Check validates a Weft configuration file on disk without retaining a live Lua
// runtime, returning a structured Snapshot report. If the file does not exist,
// Exists is false and default bindings are returned with no error.
func Check(path string, opts ...Option) (*Snapshot, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	resolved := resolveOptions(opts)
	data, exists, err := readConfigFile(path)
	if err != nil {
		return nil, err
	}
	rt, snap, err := evalLuaConfig(data, path, exists, 1, resolved)
	if err != nil {
		return nil, err
	}
	if rt != nil && rt.L != nil {
		rt.L.Close()
	}
	return snap, nil
}

// Reload reads the config file from disk, validates and evaluates it in a fresh
// sandboxed Lua VM, increments Generation on success, and atomically replaces
// the active runtime. On error, the previous runtime remains active.
func (m *Manager) Reload() (*Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, exists, err := readConfigFile(m.path)
	if err != nil {
		return nil, err
	}

	nextGen := m.gen + 1
	rt, snap, err := evalLuaConfig(data, m.path, exists, nextGen, m.opts)
	if err != nil {
		return nil, err
	}

	if m.state != nil && m.state.L != nil {
		m.state.L.Close()
	}
	m.state = rt
	m.snapshot = snap
	m.gen = nextGen
	return snap.Clone(), nil
}

// Snapshot returns a deep copy of the currently active configuration snapshot.
func (m *Manager) Snapshot() *Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshot.Clone()
}

// Path returns the configured file path (or chunk name for LoadString).
func (m *Manager) Path() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.path
}

// Close releases the underlying Lua VM resources.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != nil && m.state.L != nil {
		m.state.L.Close()
		m.state = nil
	}
}

// ExecuteLuaAction invokes a custom action's Lua `run(ctx, args)` function with
// bounded execution and full Go <-> Lua table conversion.
func (m *Manager) ExecuteLuaAction(name string, ctx ActionContext, args map[string]any, host HostBridge) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == nil || m.state.L == nil {
		return fmt.Errorf("config runtime is not loaded")
	}
	fn, ok := m.state.runners[name]
	if !ok || fn == nil {
		return fmt.Errorf("lua action %q not found or has no run function", name)
	}

	L := m.state.L
	evalCtx, cancel := context.WithTimeout(context.Background(), m.opts.timeout)
	defer cancel()
	L.SetContext(evalCtx)
	defer L.SetContext(context.Background())

	m.state.bridge = &host
	defer func() {
		m.state.bridge = nil
	}()

	ctxVal := actionContextToLua(L, ctx)
	argsVal := goToLua(L, args)
	if argsVal == lua.LNil {
		argsVal = L.NewTable()
	}

	err := L.CallByParam(lua.P{
		Fn:      fn,
		NRet:    0,
		Protect: true,
	}, ctxVal, argsVal)
	if err != nil {
		return fmt.Errorf("lua action %q failed: %w", name, err)
	}
	return nil
}

func readConfigFile(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read config %q: %w", path, err)
	}
	return data, true, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type evalCollector struct {
	apple       bool
	bindings    []Binding
	bindingIdx  map[string]int
	modes       map[string]ModeConfig
	actions     map[string]ActionSpec
	runners     map[string]*lua.LFunction
	settings    map[string]any
	warnings    []string
}

func newEvalCollector(opts options) *evalCollector {
	c := &evalCollector{
		apple:      opts.apple,
		bindingIdx: make(map[string]int),
		modes:      make(map[string]ModeConfig),
		actions:    make(map[string]ActionSpec),
		runners:    make(map[string]*lua.LFunction),
		settings:   make(map[string]any),
	}
	if opts.useDefaults {
		for _, b := range DefaultBindingsWith(opts.apple) {
			c.bindingIdx[b.Key] = len(c.bindings)
			c.bindings = append(c.bindings, b)
		}
	}
	return c
}

func (c *evalCollector) upsertBinding(b Binding) {
	if idx, ok := c.bindingIdx[b.Key]; ok {
		c.bindings[idx] = b
		return
	}
	c.bindingIdx[b.Key] = len(c.bindings)
	c.bindings = append(c.bindings, b)
}

func (c *evalCollector) removeBinding(canonKey string) bool {
	idx, ok := c.bindingIdx[canonKey]
	if !ok {
		return false
	}
	c.bindings = append(c.bindings[:idx], c.bindings[idx+1:]...)
	delete(c.bindingIdx, canonKey)
	for i := idx; i < len(c.bindings); i++ {
		c.bindingIdx[c.bindings[i].Key] = i
	}
	return true
}

func (c *evalCollector) validate() {
	// Warn if a binding references a mode that was never declared via weft.mode.
	undeclared := make(map[string]bool)
	for _, b := range c.bindings {
		if b.Mode != "" {
			if _, ok := c.modes[b.Mode]; !ok && !undeclared[b.Mode] {
				undeclared[b.Mode] = true
				c.warnings = append(c.warnings, fmt.Sprintf("mode %q used by binding %q was not declared with weft.mode", b.Mode, b.Display))
			}
		}
	}

	// Warn on prefix conflicts within the same mode (e.g. both "ctrl+a" and "ctrl+a c" bound).
	byMode := make(map[string]map[string]Binding)
	for _, b := range c.bindings {
		if byMode[b.Mode] == nil {
			byMode[b.Mode] = make(map[string]Binding)
		}
		byMode[b.Mode][strings.Join(b.Strokes, " ")] = b
	}
	for _, m := range byMode {
		for _, b := range m {
			if len(b.Strokes) <= 1 {
				continue
			}
			for n := 1; n < len(b.Strokes); n++ {
				prefix := strings.Join(b.Strokes[:n], " ")
				if conflict, ok := m[prefix]; ok {
					c.warnings = append(c.warnings, fmt.Sprintf("key prefix conflict: %q (%s) shadows longer chord %q (%s)", conflict.Display, conflict.Source, b.Display, b.Source))
				}
			}
		}
	}
}

func evalLuaConfig(data []byte, path string, exists bool, gen uint64, opts options) (*luaRuntime, *Snapshot, error) {
	c := newEvalCollector(opts)

	L := newSandboxedLuaState()
	rt := &luaRuntime{
		L:       L,
		runners: c.runners,
	}
	registerWeftAPI(L, c, rt)

	if exists && len(data) > 0 {
		evalCtx, cancel := context.WithTimeout(context.Background(), opts.timeout)
		defer cancel()
		L.SetContext(evalCtx)

		fn, err := L.Load(strings.NewReader(string(data)), path)
		if err != nil {
			L.Close()
			return nil, nil, fmt.Errorf("parse lua config %q: %w", path, err)
		}
		L.Push(fn)
		if err := L.PCall(0, 0, nil); err != nil {
			L.Close()
			return nil, nil, fmt.Errorf("eval lua config %q: %w", path, err)
		}
		L.SetContext(context.Background())
	}

	c.validate()

	snap := &Snapshot{
		Path:       path,
		Exists:     exists,
		Hash:       sha256Hex(data),
		Generation: gen,
		Bindings:   c.bindings,
		Modes:      c.modes,
		Actions:    c.actions,
		Settings:   c.settings,
		Warnings:   c.warnings,
		apple:      opts.apple,
	}
	return rt, snap, nil
}

// newSandboxedLuaState opens only safe Lua 5.1 stdlib modules (base, table,
// string, math, and read-only os.getenv/clock/time/difftime/date).
func newSandboxedLuaState() *lua.LState {
	L := lua.NewState(lua.Options{
		SkipOpenLibs:    true,
		CallStackSize:   128,
		RegistrySize:    1024 * 20,
		RegistryMaxSize: 1024 * 64,
	})

	openSafeLib := func(name string, fn lua.LGFunction) {
		L.Push(L.NewFunction(fn))
		L.Push(lua.LString(name))
		L.Call(1, 0)
	}

	openSafeLib(lua.BaseLibName, lua.OpenBase)
	openSafeLib(lua.TabLibName, lua.OpenTable)
	openSafeLib(lua.StringLibName, lua.OpenString)
	openSafeLib(lua.MathLibName, lua.OpenMath)
	openSafeLib(lua.OsLibName, lua.OpenOs)

	// Remove unsafe base functions that access files, modules, or arbitrary bytecode/chunks.
	for _, blocked := range []string{
		"dofile",
		"loadfile",
		"load",
		"loadstring",
		"require",
		"module",
		"newproxy",
		"collectgarbage",
		"_printregs",
	} {
		L.SetGlobal(blocked, lua.LNil)
	}

	// Replace print so Lua scripts never corrupt stdout (e.g. JSON CLI output).
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		return 0
	}))

	// Restrict os module to read-only time and environment helpers.
	if osTbl, ok := L.GetGlobal(lua.OsLibName).(*lua.LTable); ok {
		for _, blocked := range []string{
			"execute",
			"exit",
			"remove",
			"rename",
			"setenv",
			"setlocale",
			"tmpname",
		} {
			osTbl.RawSetString(blocked, lua.LNil)
		}
	}

	return L
}

func registerWeftAPI(L *lua.LState, c *evalCollector, rt *luaRuntime) {
	weftTbl := L.NewTable()
	clientTbl := L.NewTable()

	// weft.bind(keySpec, actionName, argsTable?)
	L.SetField(weftTbl, "bind", L.NewFunction(func(L *lua.LState) int {
		rawKey := L.CheckString(1)
		actionName := strings.TrimSpace(L.CheckString(2))
		if actionName == "" {
			L.ArgError(2, "action name must not be empty")
			return 0
		}

		var args map[string]any
		if L.GetTop() >= 3 && L.Get(3) != lua.LNil {
			tbl := L.CheckTable(3)
			args = luaTableToMap(tbl, map[*lua.LTable]bool{})
		}

		ks, err := ParseKeySpecWith(rawKey, c.apple)
		if err != nil {
			L.ArgError(1, err.Error())
			return 0
		}

		c.upsertBinding(Binding{
			Key:     ks.Canonical(),
			Display: ks.Display(),
			Mode:    ks.Mode,
			Strokes: ks.Strokes,
			Action:  actionName,
			Args:    args,
			Source:  formatLuaWhere(L.Where(1)),
			RawKey:  rawKey,
		})
		return 0
	}))

	// weft.unbind(keySpec)
	L.SetField(weftTbl, "unbind", L.NewFunction(func(L *lua.LState) int {
		rawKey := L.CheckString(1)
		ks, err := ParseKeySpecWith(rawKey, c.apple)
		if err != nil {
			L.ArgError(1, err.Error())
			return 0
		}
		c.removeBinding(ks.Canonical())
		return 0
	}))

	// weft.mode(name, optsTable?)
	L.SetField(weftTbl, "mode", L.NewFunction(func(L *lua.LState) int {
		name := strings.TrimSpace(L.CheckString(1))
		if !isValidModeName(name) {
			L.ArgError(1, fmt.Sprintf("invalid mode name %q", name))
			return 0
		}
		name = strings.ToLower(name)

		cfg := ModeConfig{
			Name:   name,
			Source: formatLuaWhere(L.Where(1)),
		}
		if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
			optsTbl := L.CheckTable(2)
			if v := optsTbl.RawGetString("exclusive"); v != lua.LNil {
				cfg.Exclusive = lua.LVAsBool(v)
			}
			if v := optsTbl.RawGetString("blocked"); v != lua.LNil {
				blockedTbl, ok := v.(*lua.LTable)
				if !ok {
					L.ArgError(2, "mode.blocked must be a table of key strokes")
					return 0
				}
				n := blockedTbl.Len()
				for i := 1; i <= n; i++ {
					item := blockedTbl.RawGetInt(i)
					str, ok := item.(lua.LString)
					if !ok {
						L.ArgError(2, fmt.Sprintf("mode.blocked[%d] must be a string", i))
						return 0
					}
					norm, err := NormalizeStrokeWith(string(str), c.apple)
					if err != nil {
						L.ArgError(2, fmt.Sprintf("mode.blocked[%d]: %v", i, err))
						return 0
					}
					cfg.Blocked = append(cfg.Blocked, norm)
				}
			}
		}

		c.modes[name] = cfg
		return 0
	}))

	// weft.action(specTable)
	L.SetField(weftTbl, "action", L.NewFunction(func(L *lua.LState) int {
		specTbl := L.CheckTable(1)
		nameVal := specTbl.RawGetString("name")
		nameStr, ok := nameVal.(lua.LString)
		if !ok || strings.TrimSpace(string(nameStr)) == "" {
			L.ArgError(1, "action spec requires a non-empty string 'name'")
			return 0
		}
		name := strings.TrimSpace(string(nameStr))

		spec := ActionSpec{
			Name:        name,
			Title:       luaOptionalString(specTbl.RawGetString("title")),
			Category:    luaOptionalString(specTbl.RawGetString("category")),
			Description: luaOptionalString(specTbl.RawGetString("description")),
			Source:      formatLuaWhere(L.Where(1)),
		}

		if argsVal := specTbl.RawGetString("args"); argsVal != lua.LNil {
			argsTbl, ok := argsVal.(*lua.LTable)
			if !ok {
				L.ArgError(1, "action.args must be a table")
				return 0
			}
			spec.Args = parseActionArgSpecs(argsTbl)
		}

		if runVal := specTbl.RawGetString("run"); runVal != lua.LNil {
			fn, ok := runVal.(*lua.LFunction)
			if !ok {
				L.ArgError(1, "action.run must be a function")
				return 0
			}
			spec.HasRunner = true
			c.runners[name] = fn
		}

		c.actions[name] = spec
		return 0
	}))

	// weft.setting(key, value) and alias weft.set(key, value)
	setFn := L.NewFunction(func(L *lua.LState) int {
		key := strings.TrimSpace(L.CheckString(1))
		if key == "" {
			L.ArgError(1, "setting key must not be empty")
			return 0
		}
		val := luaToGo(L.Get(2), map[*lua.LTable]bool{})
		c.settings[key] = val
		return 0
	})
	L.SetField(weftTbl, "setting", setFn)
	L.SetField(weftTbl, "set", setFn)

	// weft.call(method, paramsTable?)
	L.SetField(weftTbl, "call", L.NewFunction(func(L *lua.LState) int {
		method := strings.TrimSpace(L.CheckString(1))
		if method == "" {
			L.ArgError(1, "method must not be empty")
			return 0
		}
		if rt.bridge == nil || rt.bridge.Call == nil {
			L.RaiseError("weft.call(%q): no host bridge available", method)
			return 0
		}
		params := map[string]any{}
		if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
			tbl := L.CheckTable(2)
			params = luaTableToMap(tbl, map[*lua.LTable]bool{})
		}
		res, err := rt.bridge.Call(method, params)
		if err != nil {
			L.RaiseError("weft.call(%q): %v", method, err)
			return 0
		}
		L.Push(goToLua(L, res))
		return 1
	}))

	// weft.client.queue(actionName, argsTable?)
	L.SetField(clientTbl, "queue", L.NewFunction(func(L *lua.LState) int {
		actionName := strings.TrimSpace(L.CheckString(1))
		if actionName == "" {
			L.ArgError(1, "action name must not be empty")
			return 0
		}
		if rt.bridge == nil || rt.bridge.Queue == nil {
			L.RaiseError("weft.client.queue(%q): no host bridge available", actionName)
			return 0
		}
		var args map[string]any
		if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
			tbl := L.CheckTable(2)
			args = luaTableToMap(tbl, map[*lua.LTable]bool{})
		}
		rt.bridge.Queue(actionName, args)
		return 0
	}))

	L.SetField(weftTbl, "client", clientTbl)
	L.SetGlobal("weft", weftTbl)
}

func formatLuaWhere(where string) string {
	s := strings.TrimSpace(where)
	s = strings.TrimSuffix(s, ":")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	idx := strings.LastIndexByte(s, ':')
	if idx < 0 {
		return filepath.Base(s)
	}
	file := strings.TrimPrefix(s[:idx], "@")
	line := s[idx+1:]
	return filepath.Base(file) + ":" + line
}

func luaOptionalString(v lua.LValue) string {
	if s, ok := v.(lua.LString); ok {
		return string(s)
	}
	return ""
}

func parseActionArgSpecs(tbl *lua.LTable) []ActionArgSpec {
	var specs []ActionArgSpec
	// Support array form: { { name = "x", type = "string", required = true }, ... }
	if tbl.Len() > 0 {
		for i := 1; i <= tbl.Len(); i++ {
			item := tbl.RawGetInt(i)
			switch v := item.(type) {
			case *lua.LTable:
				arg := ActionArgSpec{
					Name:        luaOptionalString(v.RawGetString("name")),
					Type:        luaOptionalString(v.RawGetString("type")),
					Required:    lua.LVAsBool(v.RawGetString("required")),
					Default:     luaToGo(v.RawGetString("default"), map[*lua.LTable]bool{}),
					Description: luaOptionalString(v.RawGetString("description")),
				}
				if arg.Name != "" {
					specs = append(specs, arg)
				}
			case lua.LString:
				specs = append(specs, ActionArgSpec{Name: string(v)})
			}
		}
		return specs
	}

	// Support map form: { name = { type = "string", required = true } } or { name = "string" }
	var keys []string
	raw := make(map[string]lua.LValue)
	tbl.ForEach(func(k, v lua.LValue) {
		if ks, ok := k.(lua.LString); ok {
			keys = append(keys, string(ks))
			raw[string(ks)] = v
		}
	})
	sort.Strings(keys)
	for _, k := range keys {
		switch v := raw[k].(type) {
		case *lua.LTable:
			specs = append(specs, ActionArgSpec{
				Name:        k,
				Type:        luaOptionalString(v.RawGetString("type")),
				Required:    lua.LVAsBool(v.RawGetString("required")),
				Default:     luaToGo(v.RawGetString("default"), map[*lua.LTable]bool{}),
				Description: luaOptionalString(v.RawGetString("description")),
			})
		case lua.LString:
			specs = append(specs, ActionArgSpec{
				Name: k,
				Type: string(v),
			})
		}
	}
	return specs
}

func actionContextToLua(L *lua.LState, ctx ActionContext) *lua.LTable {
	tbl := L.NewTable()
	if ctx.SessionID != "" {
		tbl.RawSetString("session_id", lua.LString(ctx.SessionID))
	}
	if ctx.TabID != "" {
		tbl.RawSetString("tab_id", lua.LString(ctx.TabID))
	}
	if ctx.PaneID != "" {
		tbl.RawSetString("pane_id", lua.LString(ctx.PaneID))
	}
	if ctx.Mode != "" {
		tbl.RawSetString("mode", lua.LString(ctx.Mode))
	}
	if ctx.ClientID != "" {
		tbl.RawSetString("client_id", lua.LString(ctx.ClientID))
	}
	for k, v := range ctx.Extra {
		tbl.RawSetString(k, goToLua(L, v))
	}
	return tbl
}

func luaTableToMap(tbl *lua.LTable, seen map[*lua.LTable]bool) map[string]any {
	out := make(map[string]any)
	if tbl == nil || seen[tbl] {
		return out
	}
	seen[tbl] = true
	defer delete(seen, tbl)

	tbl.ForEach(func(k, v lua.LValue) {
		out[k.String()] = luaToGo(v, seen)
	})
	return out
}

func luaToGo(v lua.LValue, seen map[*lua.LTable]bool) any {
	switch x := v.(type) {
	case *lua.LNilType:
		return nil
	case lua.LBool:
		return bool(x)
	case lua.LNumber:
		f := float64(x)
		if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && f >= math.MinInt && f <= math.MaxInt {
			return int(f)
		}
		return f
	case lua.LString:
		return string(x)
	case *lua.LTable:
		if seen[x] {
			return nil
		}
		seen[x] = true
		defer delete(seen, x)

		if isLuaArray(x) {
			n := x.Len()
			arr := make([]any, n)
			for i := 1; i <= n; i++ {
				arr[i-1] = luaToGo(x.RawGetInt(i), seen)
			}
			return arr
		}
		m := make(map[string]any)
		x.ForEach(func(k, val lua.LValue) {
			m[k.String()] = luaToGo(val, seen)
		})
		return m
	default:
		return v.String()
	}
}

func isLuaArray(tbl *lua.LTable) bool {
	maxIdx := 0
	count := 0
	allIntKeys := true
	tbl.ForEach(func(k, _ lua.LValue) {
		count++
		num, ok := k.(lua.LNumber)
		if !ok {
			allIntKeys = false
			return
		}
		f := float64(num)
		if f < 1 || math.Trunc(f) != f {
			allIntKeys = false
			return
		}
		idx := int(f)
		if idx > maxIdx {
			maxIdx = idx
		}
	})
	return allIntKeys && count > 0 && maxIdx == count
}

func goToLua(L *lua.LState, v any) lua.LValue {
	if v == nil {
		return lua.LNil
	}
	switch x := v.(type) {
	case lua.LValue:
		return x
	case bool:
		return lua.LBool(x)
	case string:
		return lua.LString(x)
	case int:
		return lua.LNumber(x)
	case int8:
		return lua.LNumber(x)
	case int16:
		return lua.LNumber(x)
	case int32:
		return lua.LNumber(x)
	case int64:
		return lua.LNumber(x)
	case uint:
		return lua.LNumber(x)
	case uint8:
		return lua.LNumber(x)
	case uint16:
		return lua.LNumber(x)
	case uint32:
		return lua.LNumber(x)
	case uint64:
		return lua.LNumber(x)
	case float32:
		return lua.LNumber(x)
	case float64:
		return lua.LNumber(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return lua.LNumber(f)
		}
		return lua.LString(x.String())
	case map[string]any:
		tbl := L.NewTable()
		for k, val := range x {
			tbl.RawSetString(k, goToLua(L, val))
		}
		return tbl
	case []any:
		tbl := L.CreateTable(len(x), 0)
		for i, item := range x {
			tbl.RawSetInt(i+1, goToLua(L, item))
		}
		return tbl
	case []string:
		tbl := L.CreateTable(len(x), 0)
		for i, item := range x {
			tbl.RawSetInt(i+1, lua.LString(item))
		}
		return tbl
	}

	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return lua.LNil
		}
		rv = rv.Elem()
	}

	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		tbl := L.CreateTable(rv.Len(), 0)
		for i := 0; i < rv.Len(); i++ {
			tbl.RawSetInt(i+1, goToLua(L, rv.Index(i).Interface()))
		}
		return tbl
	case reflect.Map:
		tbl := L.NewTable()
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			tbl.RawSetString(k, goToLua(L, iter.Value().Interface()))
		}
		return tbl
	case reflect.Struct:
		tbl := L.NewTable()
		rt := rv.Type()
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if !f.IsExported() {
				continue
			}
			name := f.Name
			if tag := f.Tag.Get("json"); tag != "" {
				parts := strings.Split(tag, ",")
				if parts[0] == "-" {
					continue
				}
				if parts[0] != "" {
					name = parts[0]
				}
			}
			tbl.RawSetString(name, goToLua(L, rv.Field(i).Interface()))
		}
		return tbl
	default:
		return lua.LString(fmt.Sprint(v))
	}
}

func cloneBinding(b Binding) Binding {
	cp := b
	if len(b.Strokes) > 0 {
		cp.Strokes = append([]string(nil), b.Strokes...)
	}
	cp.Args = cloneAnyMap(b.Args)
	return cp
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		cp := make([]any, len(x))
		for i, item := range x {
			cp[i] = cloneAny(item)
		}
		return cp
	default:
		return v
	}
}
