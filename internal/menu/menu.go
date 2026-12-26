// Package menu builds native menus and buttons from the actions a Store allows.
package menu

import (
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// Item is a menu item that runs action, or nothing when the host app turned the action off. shortcut is the default one; an embedded Store shows the one its host bound.
func Item(store *state.Store, label, shortcut, action string, args map[string]any) desktop.MenuItem {
	if !store.Allowed(action) {
		return desktop.MenuItem{}
	}
	// The terminal itself handles the keys of copy and paste.
	if store.Embedded() && action != "pane.copy" && action != "pane.paste" {
		shortcut = store.Shortcut(action, args)
	}
	return desktop.MenuItem{Label: label, Shortcut: shortcut, OnSelect: func() { store.Dispatch(action, args) }}
}

// Checked is item with a check mark while on.
func Checked(item desktop.MenuItem, on bool) desktop.MenuItem {
	item.Checked = on
	return item
}

// Disabled is item grayed out while off.
func Disabled(item desktop.MenuItem, off bool) desktop.MenuItem {
	item.Disabled = off
	return item
}

// Commands are the host app's own items for the pane blockID, after a separator.
func Commands(store *state.Store, blockID string) []desktop.MenuItem {
	var items []desktop.MenuItem
	for _, cmd := range store.Commands() {
		if len(items) == 0 {
			items = append(items, desktop.MenuItem{Separator: true})
		}
		items = append(items, desktop.MenuItem{Label: cmd.Title(), Shortcut: cmd.Shortcut, Disabled: cmd.Disabled != nil && cmd.Disabled(store.Blocks[blockID]), OnSelect: func() {
			store.Dispatch(cmd.Action, map[string]any{"block_id": blockID})
		}})
	}
	return items
}

// Tidy removes the items that were turned off and the separators this leaves without a purpose.
func Tidy(items []desktop.MenuItem) []desktop.MenuItem {
	out := make([]desktop.MenuItem, 0, len(items))
	separator := false
	for _, it := range items {
		if it.Separator {
			separator = len(out) > 0
			continue
		}
		if it.Label == "" && it.Role == core.MenuRoleNone {
			continue
		}
		if separator {
			out = append(out, desktop.MenuItem{Separator: true})
			separator = false
		}
		out = append(out, it)
	}
	return out
}

// Only is node, which runs action, or nothing when the host app turned the action off.
func Only(store *state.Store, action string, node core.Node) core.Node {
	if !store.Allowed(action) {
		return core.Group{}
	}
	return node
}
