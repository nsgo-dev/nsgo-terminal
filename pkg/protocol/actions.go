package protocol

import "strings"

// DesktopWindowActions lists native window operations, distinct from session windows (tabs).
func DesktopWindowActions() []ActionSpec {
	return []ActionSpec{
		{Name: "client.window.new", Description: "Open a new desktop window"},
		{Name: "client.window.close", Description: "Close the desktop window"},
		{Name: "client.window.maximize", Description: "Maximize without entering full screen"},
		{Name: "client.window.restore", Description: "Restore the window from maximized size"},
		{Name: "client.window.maximize.toggle", Description: "Toggle maximization"},
		{Name: "client.window.minimize", Description: "Minimize the desktop window"},
		{Name: "client.window.fullscreen.toggle", Description: "Toggle full screen"},
		{Name: "client.window.fullscreen.on", Description: "Enter full screen"},
		{Name: "client.window.fullscreen.off", Description: "Exit full screen"},
	}
}

// LayoutActions is shared by the server and the GUI client.
func LayoutActions() []ActionSpec {
	actions := []ActionSpec{
		{Name: "client.tab.new", Description: "Create a tab"},
		{Name: "client.tab.close", Description: "Close a tab"},
		{Name: "client.tab.rename", Description: "Rename a tab", Args: map[string]any{"label": "string", "window_id": "optional"}},
		{Name: "client.tab.next", Description: "Focus the next tab"},
		{Name: "client.tab.previous", Description: "Focus the previous tab"},
		{Name: "client.tab.goto", Description: "Select a tab by 1-based index"},
		{Name: "client.tab.move.backward", Description: "Move the active tab backward"},
		{Name: "client.tab.move.forward", Description: "Move the active tab forward"},
		{Name: "pane.focus_next", Description: "Focus the next pane"},
		{Name: "pane.focus_previous", Description: "Focus the previous pane"},
	}
	for _, dir := range []string{"left", "right", "up", "down", "auto"} {
		actions = append(actions, ActionSpec{Name: "pane.split." + dir, Description: "Split pane " + dir})
		if dir != "auto" {
			actions = append(actions, ActionSpec{Name: "pane.focus." + dir, Description: "Focus pane " + dir})
		}
	}
	return actions
}

// DirectionalAction expands shortcuts without changing the caller's argument map.
func DirectionalAction(action string, args map[string]any) (string, map[string]any) {
	suffix, pane := strings.CutPrefix(action, "pane.")
	op, dir, ok := strings.Cut(suffix, ".")
	if !pane || !ok || (op != "split" && op != "focus") {
		return action, args
	}
	switch dir {
	case "left", "right", "up", "down":
	case "auto":
		if op != "split" {
			return action, args
		}
	default:
		return action, args
	}
	params := make(map[string]any, len(args)+1)
	for k, v := range args {
		params[k] = v
	}
	params["direction"] = dir
	return "pane." + op, params
}
