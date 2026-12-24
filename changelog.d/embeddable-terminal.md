### Added

- Build your own terminal app in a few lines of Go with the new `pkg/app`.
- Place terminals with tabs, splits and your own sessions in any NSGo app with `pkg/workspace`.

### Changed

- Breaking: Go packages are now imported from `github.com/nsgo-dev/nsgo-terminal/pkg/...`.
- Breaking: Give `weft tab move` and `weft session move` a position with `--index`, `--before` or `--after`.

### Removed

- Breaking: Remove bare zero-based positions from `weft tab move` and `weft session move`.
- Breaking: Remove `--to-session` from `weft tab move`; use `--to SESSION --focus`.
- Breaking: Stop checking for Weft apps too old to report their window actions.
