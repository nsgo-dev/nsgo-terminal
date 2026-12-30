package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Built-in client mode action names handled by Matcher.
const (
	ActionModeEnter   = "client.mode.enter"
	ActionModeExit    = "client.mode.exit"
	ActionModeExitAll = "client.mode.exit_all"
)

// MatchStatus describes the outcome of feeding a key stroke into Matcher.
type MatchStatus int

const (
	// MatchNone indicates the key did not match any binding and should pass
	// through to the focused terminal PTY.
	MatchNone MatchStatus = iota
	// MatchPending indicates the stroke extended a multi-stroke chord prefix and
	// the matcher is waiting for a subsequent stroke.
	MatchPending
	// MatchAction indicates a complete binding matched and should be dispatched.
	MatchAction
	// MatchConsumed indicates the key was swallowed without dispatching an action
	// (e.g. an exclusive mode absorbed an unbound key, a mode's blocked list
	// caught the key, or a pending chord was cancelled by a non-matching stroke).
	MatchConsumed
)

// String returns a human-readable status label.
func (s MatchStatus) String() string {
	switch s {
	case MatchNone:
		return "none"
	case MatchPending:
		return "pending"
	case MatchAction:
		return "action"
	case MatchConsumed:
		return "consumed"
	default:
		return fmt.Sprintf("MatchStatus(%d)", int(s))
	}
}

// KeyHint describes a valid next stroke from a pending chord prefix or active
// mode for rendering in a Key Sequence Hints HUD.
type KeyHint struct {
	Stroke  string `json:"stroke"`
	Display string `json:"display"`
	Action  string `json:"action,omitempty"`
	Label   string `json:"label,omitempty"`
	IsGroup bool   `json:"is_group,omitempty"`
}

// MatchResult is returned by Matcher.Feed.
type MatchResult struct {
	Status  MatchStatus    `json:"status"`
	Mode    string         `json:"mode,omitempty"`
	Prefix  []string       `json:"prefix,omitempty"`
	Hints   []KeyHint      `json:"hints,omitempty"`
	Action  string         `json:"action,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	Binding *Binding       `json:"binding,omitempty"`
}

type trieNode struct {
	binding  *Binding
	children map[string]*trieNode
	hints    []KeyHint
	hintsSet bool
}

// Matcher is a thread-safe stateful key chord and modal keymap engine.
type Matcher struct {
	mu          sync.Mutex
	apple       bool
	roots       map[string]*trieNode
	defaultRoot *trieNode
	modes       map[string]ModeConfig
	blockedSets map[string]map[string]bool
	actions     map[string]ActionSpec

	modeStack     []string
	pending       []string
	pendingNode   *trieNode
	passKeysCache []string
	passKeysValid bool
}

// NewMatcher constructs a Matcher from snap using the current platform's
// AppleKeys default (or the snapshot's own setting if created via Snapshot.NewMatcher).
func NewMatcher(snap *Snapshot) *Matcher {
	apple := DefaultAppleKeys()
	if snap != nil {
		apple = snap.apple
	}
	return NewMatcherWith(snap, apple)
}

// NewMatcherWith constructs a Matcher from snap with an explicit AppleKeys flag.
func NewMatcherWith(snap *Snapshot, apple bool) *Matcher {
	m := &Matcher{
		apple: apple,
	}
	m.loadLocked(snap)
	return m
}

// Update atomically replaces the matcher's keymap and mode definitions from a
// reloaded Snapshot, clearing any in-flight chord prefix. Modes currently on
// the stack that still exist remain active; removed modes are pruned.
func (m *Matcher) Update(snap *Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked(snap)
	m.pending = nil
	m.pendingNode = nil
	m.passKeysValid = false

	if len(m.modeStack) > 0 {
		kept := m.modeStack[:0]
		for _, mode := range m.modeStack {
			if _, ok := m.modes[mode]; ok {
				kept = append(kept, mode)
			} else if _, hasBindings := m.roots[mode]; hasBindings {
				kept = append(kept, mode)
			}
		}
		m.modeStack = kept
	}
}

func (m *Matcher) loadLocked(snap *Snapshot) {
	m.roots = make(map[string]*trieNode)
	m.defaultRoot = nil
	m.modes = make(map[string]ModeConfig)
	m.blockedSets = make(map[string]map[string]bool)
	m.actions = make(map[string]ActionSpec)
	m.passKeysValid = false

	if snap == nil {
		return
	}

	for name, cfg := range snap.Modes {
		mc := cfg
		if len(cfg.Blocked) > 0 {
			mc.Blocked = append([]string(nil), cfg.Blocked...)
			set := make(map[string]bool, len(cfg.Blocked))
			for _, k := range cfg.Blocked {
				if norm, err := NormalizeStrokeWith(k, m.apple); err == nil {
					set[norm] = true
				}
			}
			m.blockedSets[name] = set
		}
		m.modes[name] = mc
	}

	for name, spec := range snap.Actions {
		m.actions[name] = spec
	}

	for _, b := range snap.Bindings {
		if len(b.Strokes) == 0 {
			continue
		}
		root := m.roots[b.Mode]
		if root == nil {
			root = &trieNode{}
			m.roots[b.Mode] = root
		}
		node := root
		for _, stroke := range b.Strokes {
			if node.children == nil {
				node.children = make(map[string]*trieNode)
			}
			child := node.children[stroke]
			if child == nil {
				child = &trieNode{}
				node.children[stroke] = child
			}
			node = child
		}
		bc := cloneBinding(b)
		node.binding = &bc
	}
	m.defaultRoot = m.roots[""]
}

// IsModeAction reports whether action is one of the built-in client mode
// transition actions (`client.mode.enter`, `client.mode.exit`,
// `client.mode.exit_all`).
func IsModeAction(action string) bool {
	switch action {
	case ActionModeEnter, ActionModeExit, ActionModeExitAll:
		return true
	default:
		return false
	}
}

// ActiveMode returns the currently active mode name, or "" for default mode.
func (m *Matcher) ActiveMode() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeModeLocked()
}

func (m *Matcher) activeModeLocked() string {
	if len(m.modeStack) == 0 {
		return ""
	}
	return m.modeStack[len(m.modeStack)-1]
}

// ModeStack returns a copy of the active mode stack from bottom to top.
func (m *Matcher) ModeStack() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.modeStack) == 0 {
		return nil
	}
	return append([]string(nil), m.modeStack...)
}

// EnterMode pushes mode onto the active mode stack (no-op if empty or already
// at the top of the stack) and clears any pending chord prefix.
func (m *Matcher) EnterMode(mode string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enterModeLocked(mode)
}

func (m *Matcher) enterModeLocked(mode string) {
	name := strings.ToLower(strings.TrimSpace(mode))
	if name == "" {
		return
	}
	m.pending = nil
	m.pendingNode = nil
	m.passKeysValid = false
	if len(m.modeStack) > 0 && m.modeStack[len(m.modeStack)-1] == name {
		return
	}
	m.modeStack = append(m.modeStack, name)
}

// ExitMode pops the top mode from the mode stack and clears any pending chord.
// Returns true if a mode was popped.
func (m *Matcher) ExitMode() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exitModeLocked()
}

func (m *Matcher) exitModeLocked() bool {
	m.pending = nil
	m.pendingNode = nil
	m.passKeysValid = false
	if len(m.modeStack) == 0 {
		return false
	}
	m.modeStack = m.modeStack[:len(m.modeStack)-1]
	return true
}

// ExitAllModes clears the entire mode stack back to default mode ("") and
// resets any pending chord.
func (m *Matcher) ExitAllModes() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.modeStack = nil
	m.pending = nil
	m.pendingNode = nil
	m.passKeysValid = false
}

// ApplyModeAction handles built-in `client.mode.enter`, `client.mode.exit`, and
// `client.mode.exit_all` actions programmatically (e.g. from `weft.client.queue`
// or the command palette). Returns true if action was a built-in mode action.
func (m *Matcher) ApplyModeAction(action string, args map[string]any) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applyModeActionLocked(action, args)
}

func (m *Matcher) applyModeActionLocked(action string, args map[string]any) bool {
	switch action {
	case ActionModeEnter:
		var target string
		if args != nil {
			if v, ok := args["mode"].(string); ok && v != "" {
				target = v
			} else if v, ok := args["name"].(string); ok && v != "" {
				target = v
			}
		}
		if target != "" {
			m.enterModeLocked(target)
		}
		return true
	case ActionModeExit:
		m.exitModeLocked()
		return true
	case ActionModeExitAll:
		m.modeStack = nil
		m.pending = nil
		m.pendingNode = nil
		m.passKeysValid = false
		return true
	default:
		return false
	}
}

// ResetPending cancels any in-flight multi-stroke chord prefix (for example on
// chord timeout, window blur, or manual cancel).
func (m *Matcher) ResetPending() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = nil
	m.pendingNode = nil
	m.passKeysValid = false
}

// PendingPrefix returns a copy of the pending chord strokes, or nil if none.
func (m *Matcher) PendingPrefix() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pending) == 0 {
		return nil
	}
	return append([]string(nil), m.pending...)
}

// PendingHints returns the sorted next-stroke hints for the active pending
// chord, or nil if no chord is pending.
func (m *Matcher) PendingHints() []KeyHint {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingNode == nil {
		return nil
	}
	return m.collectHintsLocked(m.pendingNode)
}

// ModeHints returns the sorted top-level hints for the currently active mode.
func (m *Matcher) ModeHints() []KeyHint {
	m.mu.Lock()
	defer m.mu.Unlock()
	root := m.roots[m.activeModeLocked()]
	if root == nil {
		return nil
	}
	return m.collectHintsLocked(root)
}

// Feed processes a single key stroke against the active mode and pending chord
// state. Built-in `client.mode.*` bindings automatically update the mode stack
// while still returning MatchAction so the UI can reflect the transition.
func (m *Matcher) Feed(stroke string) MatchResult {
	m.mu.Lock()
	defer m.mu.Unlock()

	curMode := m.activeModeLocked()
	var activeRoot *trieNode
	if curMode == "" {
		activeRoot = m.defaultRoot
	} else {
		activeRoot = m.roots[curMode]
	}

	// Fast path: all trie keys are canonical, so a direct lookup hit avoids
	// running NormalizeStrokeWith on already-canonical keystrokes.
	if len(m.pending) > 0 && m.pendingNode != nil {
		if child := m.pendingNode.children[stroke]; child != nil {
			return m.resolveNodeLocked(child, stroke)
		}
	} else if activeRoot != nil {
		if child := activeRoot.children[stroke]; child != nil {
			return m.resolveNodeLocked(child, stroke)
		}
		if curMode == "" && isAlreadyCanonicalSingleKey(stroke) {
			return MatchResult{Status: MatchNone}
		}
	} else if curMode == "" && isAlreadyCanonicalSingleKey(stroke) {
		return MatchResult{Status: MatchNone}
	}

	norm, err := NormalizeStrokeWith(stroke, m.apple)
	if err != nil {
		return MatchResult{
			Status: MatchNone,
			Mode:   curMode,
		}
	}

	// Case 1: Continue or cancel an in-flight multi-stroke chord.
	if len(m.pending) > 0 && m.pendingNode != nil {
		child := m.pendingNode.children[norm]
		if child == nil {
			m.pending = nil
			m.pendingNode = nil
			m.passKeysValid = false
			return MatchResult{
				Status: MatchConsumed,
				Mode:   curMode,
			}
		}
		return m.resolveNodeLocked(child, norm)
	}

	// Case 2: Look up first stroke in the active mode's trie (only needed when norm changed).
	if norm != stroke && activeRoot != nil {
		if child := activeRoot.children[norm]; child != nil {
			return m.resolveNodeLocked(child, norm)
		}
	}

	// Case 3: Active non-default mode with no matching binding.
	if curMode != "" {
		cfg := m.modes[curMode]
		if cfg.Exclusive {
			return MatchResult{
				Status: MatchConsumed,
				Mode:   curMode,
			}
		}
		if blocked := m.blockedSets[curMode]; blocked[norm] {
			return MatchResult{
				Status: MatchConsumed,
				Mode:   curMode,
			}
		}
		// Non-exclusive mode falls through to default-mode bindings.
		if m.defaultRoot != nil {
			if child := m.defaultRoot.children[norm]; child != nil {
				return m.resolveNodeLocked(child, norm)
			}
		}
	}

	// Case 4: Unmatched; pass key through to terminal PTY.
	return MatchResult{
		Status: MatchNone,
		Mode:   curMode,
	}
}

func isAlreadyCanonicalSingleKey(s string) bool {
	if len(s) == 1 {
		b := s[0]
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
	}
	switch s {
	case "escape", "enter", "backspace", "delete", "space", "tab",
		"up", "down", "left", "right",
		"home", "end", "pageup", "pagedown", "insert":
		return true
	}
	return false
}

func (m *Matcher) resolveNodeLocked(node *trieNode, normStroke string) MatchResult {
	if node.binding != nil {
		if len(m.pending) > 0 || m.pendingNode != nil {
			m.pending = nil
			m.pendingNode = nil
			m.passKeysValid = false
		}

		bCopy := cloneBinding(*node.binding)
		if IsModeAction(bCopy.Action) {
			m.applyModeActionLocked(bCopy.Action, bCopy.Args)
		}
		return MatchResult{
			Status:  MatchAction,
			Mode:    m.activeModeLocked(),
			Action:  bCopy.Action,
			Args:    bCopy.Args,
			Binding: &bCopy,
		}
	}

	// Prefix node with children: stay pending and return hints for the HUD.
	m.pending = append(m.pending, normStroke)
	m.pendingNode = node
	m.passKeysValid = false
	return MatchResult{
		Status: MatchPending,
		Mode:   m.activeModeLocked(),
		Prefix: append([]string(nil), m.pending...),
		Hints:  m.collectHintsLocked(node),
	}
}

func (m *Matcher) collectHintsLocked(node *trieNode) []KeyHint {
	if node == nil || len(node.children) == 0 {
		return nil
	}
	if node.hintsSet {
		return slices.Clone(node.hints)
	}
	keys := make([]string, 0, len(node.children))
	for k := range node.children {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	hints := make([]KeyHint, 0, len(keys))
	for _, k := range keys {
		child := node.children[k]
		h := KeyHint{
			Stroke:  k,
			Display: FormatStrokeDisplay(k),
		}
		if child.binding != nil {
			h.Action = child.binding.Action
			if spec, ok := m.actions[child.binding.Action]; ok && spec.Title != "" {
				h.Label = spec.Title
			} else {
				h.Label = child.binding.Action
			}
		} else {
			h.IsGroup = true
			h.Label = "+prefix"
		}
		hints = append(hints, h)
	}
	node.hints = hints
	node.hintsSet = true
	return slices.Clone(hints)
}

// PassKeys returns the sorted, deduplicated set of single-stroke keys that the
// terminal view should leave to the app (`base/terminal.View.PassKeys`) so they
// are intercepted before reaching the PTY.
func (m *Matcher) PassKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.passKeysValid {
		return slices.Clone(m.passKeysCache)
	}

	seen := make(map[string]bool)
	addRoot := func(root *trieNode) {
		if root == nil {
			return
		}
		for stroke := range root.children {
			seen[stroke] = true
		}
	}

	if len(m.pending) > 0 && m.pendingNode != nil {
		addRoot(m.pendingNode)
		seen["escape"] = true
	} else {
		curMode := m.activeModeLocked()
		addRoot(m.roots[curMode])
		if curMode != "" {
			for k := range m.blockedSets[curMode] {
				seen[k] = true
			}
			if !m.modes[curMode].Exclusive {
				addRoot(m.roots[""])
			}
		}
	}

	if len(seen) == 0 {
		m.passKeysCache = nil
		m.passKeysValid = true
		return nil
	}
	out := make([]string, 0, len(seen))
	for stroke := range seen {
		out = append(out, stroke)
	}
	sort.Strings(out)
	m.passKeysCache = out
	m.passKeysValid = true
	return slices.Clone(out)
}
