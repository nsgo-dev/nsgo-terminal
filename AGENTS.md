# Weft

Weft is a persistent server-client terminal multiplexer built with NSGo. Read [ARCHITECTURE.md](ARCHITECTURE.md) before coding.

## Principles

- Stay pure Go with zero cgo across macOS, Windows, Linux, Android arm64 and Web/WASM.
- Never touch the user's live server socket (`<UserCacheDir>/weft/server.sock`, such as `~/Library/Caches/weft/server.sock` on macOS) in tests or experiments. Isolate with `--socket`, `WEFT_SOCKET` and temporary directories.
- Report NSGo framework bugs or missing capabilities to `nsgo-dev/nsgo`, fix them upstream and update `go.mod`, instead of working around them here.

## Working with the user

- A request to prepare a release or edit documents does not authorize tagging or publishing; only an explicit request to publish a named version does.

## Verification

Run the commands in [README Development](README.md#development); `make test-all` is the baseline before handing off. Run `make test-macos` when a change affects how the desktop app looks.

## Documentation

- Update a document only when a fact its reader needs changes, and repair documents you touch instead of only appending.
- Write only what code and comments cannot show: purpose, boundaries and reasons, not names, fields, defaults or step-by-step behavior. Avoid labels that restate a heading or value.
- Keep each document within its budget (README 16 KiB, ARCHITECTURE.md 12 KiB, AGENTS.md 4 KiB) and trim it before handing off when it is over.
- Record user-visible outcomes as one-sentence bullets (≤120 characters, with references such as `(#12 by @alice)`) in a kebab-case fragment under `changelog.d/`, never directly in `CHANGELOG.md`.
- Group related PRs into one fragment. At release time, rewrite `CHANGELOG.md` from the fragments as one flat release section.
- Keep `README.md` and `docs/readme/README.zh-CN.md` equivalent, and `docs/public/en` and `docs/public/zh` page for page. Everything else, including code comments, is English.
- Do not keep roadmap files; track planned work in GitHub Issues.
- Keep documentation on the code branch and reconcile it during merges.
