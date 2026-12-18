# Changelog fragments

Each pull request with a user-visible change adds one kebab-case Markdown file here, such as `keep-caret-after-paste.md`. Releases collect the fragments into `CHANGELOG.md` and delete them.

```markdown
### Fixed

- Keep the caret after a paste on Linux. (#12 by @alice)
```

- Use only the `###` headings `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed` and `Security`.
- Write one sentence per bullet, starting with a verb, within 120 characters, and end it with its references.
- Record what users notice, not refactors, tests, CI or docs. Prefix breaking changes with `Breaking:`.
- Extend an existing fragment for follow-up work on the same capability instead of adding another.
