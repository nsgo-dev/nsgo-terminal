package app

import "github.com/nsgo-dev/nsgo-terminal/internal/state"

// Feature is a part of the app that Options.Disable can turn off.
type Feature uint32

const (
	// FeaturePairing is letting phones and other computers join, by QR code or pairing link. Links have the scheme weft:, which the app must declare in nsgo.yaml to open them. Without it the server listens on its local socket only.
	FeaturePairing Feature = 1 << iota
	// FeatureHosts is connecting to servers on other computers.
	FeatureHosts
	// FeatureAgents is following coding agents: their state, activity list, prompt queue and hooks.
	FeatureAgents
	// FeatureSettings is the settings screen.
	FeatureSettings
	// FeatureConfigFile is the Lua configuration file.
	FeatureConfigFile
	FeatureSnippets
	FeatureRecipes
	FeatureInspector
	FeatureStatusBar
	// FeatureQuickTerminal is the panel a global shortcut drops down, and the tray icon.
	FeatureQuickTerminal
	// FeatureViewers are the built-in browser, diff and file panes.
	FeatureViewers
)

var featureActions = map[Feature][]string{
	FeaturePairing:       {"client.pair_device"},
	FeatureHosts:         {state.ActionHosts},
	FeatureAgents:        {"client.settings.agents", "client.sidebar.activity.toggle", "client.unread.next", "pane.quick_reply"},
	FeatureSettings:      {"client.settings", "client.settings.agents"},
	FeatureConfigFile:    {"client.config.reload"},
	FeatureSnippets:      {"client.snippets.toggle"},
	FeatureRecipes:       {"client.recipe.open", "client.recipe.save"},
	FeatureInspector:     {"client.inspector.toggle"},
	FeatureStatusBar:     {"client.statusbar.toggle"},
	FeatureQuickTerminal: {"client.quick_terminal.toggle"},
	FeatureViewers:       {"client.browser.open", "client.diff.open", "client.markdown.open", "client.file.open_pane"},
}

// allow tells which of Weft's actions the app has.
func allow(disabled Feature) func(string) bool {
	off := map[string]bool{}
	for feature, actions := range featureActions {
		if disabled&feature == 0 {
			continue
		}
		for _, action := range actions {
			off[action] = true
		}
	}
	return func(action string) bool { return !off[action] }
}
