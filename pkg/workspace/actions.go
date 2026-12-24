package workspace

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
)

// Direction is the side of a pane.
type Direction string

const (
	Left  Direction = "left"
	Right Direction = "right"
	Up    Direction = "up"
	Down  Direction = "down"
)

// Action is something the user can do in a workspace.
type Action string

const (
	NewTab      Action = "new-tab"
	CloseTab    Action = "close-tab"
	NextTab     Action = "next-tab"
	PreviousTab Action = "previous-tab"
	RenameTab   Action = "rename-tab"

	SplitRight Action = "split-right"
	SplitDown  Action = "split-down"
	SplitLeft  Action = "split-left"
	SplitUp    Action = "split-up"
	ClosePane  Action = "close-pane"
	// UndoClose opens what was closed last. A pane gets the session it had if that still runs, else a new one.
	UndoClose     Action = "undo-close"
	FocusNext     Action = "focus-next"
	FocusPrevious Action = "focus-previous"
	FocusLeft     Action = "focus-left"
	FocusRight    Action = "focus-right"
	FocusUp       Action = "focus-up"
	FocusDown     Action = "focus-down"
	GrowLeft      Action = "grow-left"
	GrowRight     Action = "grow-right"
	GrowUp        Action = "grow-up"
	GrowDown      Action = "grow-down"
	Balance       Action = "balance"
	SwapNext      Action = "swap-next"
	SwapPrevious  Action = "swap-previous"
	Zoom          Action = "zoom"

	FloatPane        Action = "float-pane"
	NewFloating      Action = "new-floating"
	MinimizeFloating Action = "minimize-floating"

	Find         Action = "find"
	FindNext     Action = "find-next"
	FindPrevious Action = "find-previous"
	CopyMode     Action = "copy-mode"
	QuickSelect  Action = "quick-select"

	Broadcast Action = "broadcast"
	ReadOnly  Action = "read-only"

	Copy           Action = "copy"
	Paste          Action = "paste"
	SelectAll      Action = "select-all"
	CopyScrollback Action = "copy-scrollback"
	Clear          Action = "clear"
	Reset          Action = "reset"
	PreviousPrompt Action = "previous-prompt"
	NextPrompt     Action = "next-prompt"
	FontIncrease   Action = "font-increase"
	FontDecrease   Action = "font-decrease"
	FontReset      Action = "font-reset"
)

// SelectTabAt is the action that shows the nth tab, from 1 to 9.
func SelectTabAt(n int) Action { return Action(fmt.Sprintf("select-tab-%d", n)) }

// Feature is a part of a workspace that Options.Disable can turn off.
type Feature uint32

const (
	// FeatureTabBar is the row of tabs, for an app that lists them itself with Workspace.Tabs. The action RenameTab goes with it, as its text field is in that row: use Workspace.RenameTab.
	FeatureTabBar Feature = 1 << iota
	// FeatureTabs leaves a single tab, with its bar.
	FeatureTabs
	FeatureSplits
	FeatureFloating
	FeatureFind
	FeatureCopyMode
	FeatureQuickSelect
	FeatureZoom
	FeatureBroadcast
	FeatureReadOnly
	// FeatureContextMenu is the menu of a pane or tab.
	FeatureContextMenu
	// FeatureFontSize is changing the font size with the keyboard.
	FeatureFontSize
)

type actionSpec struct {
	name    string
	args    map[string]any
	key     string // the default shortcut
	feature Feature
}

func toward(dir string) map[string]any { return map[string]any{"direction": dir} }

func grow(dir string) map[string]any { return map[string]any{"direction": dir, "amount": 0.05} }

var actions = func() map[Action]actionSpec {
	m := map[Action]actionSpec{
		NewTab:      {name: "client.tab.new", key: "mod+t", feature: FeatureTabs},
		CloseTab:    {name: "client.tab.close", key: "shift+mod+w", feature: FeatureTabs},
		NextTab:     {name: "client.tab.next", key: "shift+mod+]", feature: FeatureTabs},
		PreviousTab: {name: "client.tab.previous", key: "shift+mod+[", feature: FeatureTabs},
		RenameTab:   {name: "client.tab.rename", key: "mod+r", feature: FeatureTabs | FeatureTabBar},

		SplitRight:    {name: "pane.split", args: toward("right"), key: "mod+d", feature: FeatureSplits},
		SplitDown:     {name: "pane.split", args: toward("down"), key: "shift+mod+d", feature: FeatureSplits},
		SplitLeft:     {name: "pane.split", args: toward("left"), feature: FeatureSplits},
		SplitUp:       {name: "pane.split", args: toward("up"), feature: FeatureSplits},
		ClosePane:     {name: "pane.close", key: "mod+w"},
		UndoClose:     {name: "session.undo_close", key: "shift+mod+t"},
		FocusNext:     {name: "pane.focus", args: toward("next"), key: "mod+]"},
		FocusPrevious: {name: "pane.focus", args: toward("prev"), key: "mod+["},
		FocusLeft:     {name: "pane.focus", args: toward("left"), key: "alt+mod+left"},
		FocusRight:    {name: "pane.focus", args: toward("right"), key: "alt+mod+right"},
		FocusUp:       {name: "pane.focus", args: toward("up"), key: "alt+mod+up"},
		FocusDown:     {name: "pane.focus", args: toward("down"), key: "alt+mod+down"},
		GrowLeft:      {name: "pane.resize", args: grow("left"), feature: FeatureSplits},
		GrowRight:     {name: "pane.resize", args: grow("right"), feature: FeatureSplits},
		GrowUp:        {name: "pane.resize", args: grow("up"), feature: FeatureSplits},
		GrowDown:      {name: "pane.resize", args: grow("down"), feature: FeatureSplits},
		Balance:       {name: "pane.balance", feature: FeatureSplits},
		SwapNext:      {name: "pane.swap_next", feature: FeatureSplits},
		SwapPrevious:  {name: "pane.swap_prev", feature: FeatureSplits},
		Zoom:          {name: "pane.zoom", key: "shift+mod+z", feature: FeatureZoom},

		FloatPane:        {name: "pane.float", feature: FeatureFloating},
		NewFloating:      {name: "pane.new_floating", feature: FeatureFloating},
		MinimizeFloating: {name: "pane.minimize_floating", feature: FeatureFloating},

		Find:         {name: "client.find.open", key: "mod+f", feature: FeatureFind},
		FindNext:     {name: "client.find.next", feature: FeatureFind},
		FindPrevious: {name: "client.find.previous", feature: FeatureFind},
		CopyMode:     {name: "pane.copy_mode.enter", feature: FeatureCopyMode},
		QuickSelect:  {name: "client.quick_select.toggle", key: "shift+mod+o", feature: FeatureQuickSelect},

		Broadcast: {name: "pane.broadcast.toggle", feature: FeatureBroadcast},
		ReadOnly:  {name: "pane.readonly.toggle", feature: FeatureReadOnly},

		Copy:           {name: "pane.copy"},
		Paste:          {name: "pane.paste"},
		SelectAll:      {name: "pane.select_all"},
		CopyScrollback: {name: "pane.scrollback.copy"},
		Clear:          {name: "weft.terminal.clear"},
		Reset:          {name: "weft.terminal.reset"},
		PreviousPrompt: {name: "client.prompt.previous"},
		NextPrompt:     {name: "client.prompt.next"},
		FontIncrease:   {name: "client.font.increase", key: "mod+=", feature: FeatureFontSize},
		FontDecrease:   {name: "client.font.decrease", key: "mod+-", feature: FeatureFontSize},
		FontReset:      {name: "client.font.reset", key: "mod+0", feature: FeatureFontSize},
	}
	for n := 1; n <= 9; n++ {
		m[SelectTabAt(n)] = actionSpec{name: "client.tab.goto", args: map[string]any{"index": n}, key: fmt.Sprintf("mod+%d", n), feature: FeatureTabs}
	}
	return m
}()

// parts are the internal actions of a feature that have no Action of their own.
var parts = map[string]Feature{
	"client.find.close":     FeatureFind,
	"pane.copy_mode.exit":   FeatureCopyMode,
	"pane.broadcast.send":   FeatureBroadcast,
	"client.tab.duplicate":  FeatureTabs,
	"client.tab.color":      FeatureTabs,
	"client.tab.mute":       FeatureTabs,
	"client.tab.unread":     FeatureTabs,
	"client.tab.move":       FeatureTabs,
	state.ActionContextMenu: FeatureContextMenu,
}

// allow tells which of Weft's actions a component has. What belongs to a whole app, such as sessions, settings and pairing, is not among them.
func allow(disabled Feature) func(string) bool {
	allowed := map[string]bool{}
	for _, spec := range actions {
		allowed[spec.name] = disabled&spec.feature == 0
	}
	for name, feature := range parts {
		allowed[name] = disabled&feature == 0
	}
	return func(action string) bool { return allowed[action] }
}

func commandAction(id string) string { return "command:" + id }

// CheckShortcut reports what is wrong with a shortcut. A workspace leaves out those it cannot read.
func CheckShortcut(keys string) error {
	_, err := config.ParseKeySpec(keys)
	return err
}

// bindings resolves the shortcuts of a workspace. Where two actions have the same keys, a command wins over a replaced shortcut and that over a default one.
func bindings(opts Options, apple bool) []config.Binding {
	byKeys := map[string]config.Binding{}
	bind := func(keys, name string, args map[string]any) {
		if strings.TrimSpace(keys) == "" {
			return
		}
		spec, err := config.ParseKeySpecWith(keys, apple)
		if err != nil {
			return
		}
		byKeys[spec.Canonical()] = config.Binding{
			Key: spec.Canonical(), Display: spec.Display(), Mode: spec.Mode, Strokes: spec.Strokes,
			Action: name, Args: args, RawKey: keys,
		}
	}
	for _, replaced := range []bool{false, true} {
		for _, action := range slices.Sorted(maps.Keys(actions)) {
			spec := actions[action]
			keys, ok := opts.Shortcuts[action]
			if ok != replaced || opts.Disable&spec.feature != 0 || (!replaced && opts.NoDefaultShortcuts) {
				continue
			}
			if !replaced {
				keys = spec.key
			}
			bind(keys, spec.name, spec.args)
		}
	}
	for _, cmd := range opts.Commands {
		bind(cmd.Shortcut, commandAction(cmd.ID), nil)
	}
	out := make([]config.Binding, 0, len(byKeys))
	for _, keys := range slices.Sorted(maps.Keys(byKeys)) {
		out = append(out, byKeys[keys])
	}
	return out
}
