### Security

- Breaking: Require a paired device or a token for every TCP and WebSocket connection, also on the same computer. (#38 by @oneo-me)
- Breaking: Refuse web pages unless `--allow-origin` or `WEFT_ALLOW_ORIGIN` lists the origin that serves them. (#38 by @oneo-me)
- Update both the app and the CLI, then run `weft server stop`, since a running server keeps the old behavior. (#38 by @oneo-me)
- Limit wrong pairing codes, and keep the server's token out of the process list. (#38 by @oneo-me)

### Fixed

- Send the token when the CLI connects to a `tcp://` server. (#38 by @oneo-me)
- Tell why the app could not connect to a server instead of opening a local shell without a word. (#38 by @oneo-me)
