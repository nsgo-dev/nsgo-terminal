// Package launch decides, as an app starts, which server it shows: from its command line and environment on desktops, from the address of the page on the web.
package launch

import "strings"

// App is what starting depends on.
type App struct {
	// ID names the app's directories and environment variables.
	ID      string
	Version string
	// ServerCommand is an installed program whose "server start" runs the persistent server, so that it is shared with a command line tool and outlives updates of the app. The app starts its own executable as the server when it is empty.
	ServerCommand string
	// Listen is the address where the server accepts other devices, or empty for none.
	Listen string
	// Standalone runs terminals in the app itself.
	Standalone bool
}

// Env returns the name of an environment variable of the app.
func (a App) Env(name string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || r == '.' {
			return '_'
		}
		return r
	}, a.ID)) + "_" + name
}
