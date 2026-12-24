// Package bridge lends pkg/app what pkg/workspace knows about its own types, without either exporting it. pkg/workspace fills it in as it is initialized.
package bridge

import "github.com/nsgo-dev/nsgo-terminal/internal/state"

var (
	// Settings makes a workspace.Settings the defaults of a Store.
	Settings func(settings any, opts *state.Options)
	// Open makes a workspace.OpenFunc the source of the terminals of a Store.
	Open func(open any, opts *state.Options)
	// Restore makes a *workspace.Layout what a Store starts with.
	Restore func(layout any, opts *state.Options)
	// Follow calls fn with the workspace.Layout of a Store, now and whenever it changes.
	Follow func(s *state.Store, fn func(layout any))
	// PaneOf returns the workspace.Pane of blk.
	PaneOf func(blk *state.BlockState) any
)
