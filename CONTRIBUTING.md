# Contributing

Thanks for helping. Fork the repo, make your change on a branch, and open a pull request. Only the maintainer merges to `main`.

## Setup

    make test
    make oracle

You need Go 1.22 or newer. `make test` runs the tests with `-race`, which needs cgo on some platforms, and needs no network. `make oracle` downloads protoc 29.3 (SHA-256 checked) and installs the pinned protoc-gen-go, protoc-gen-go-grpc, stringer and controller-gen into a temporary directory; it needs curl, unzip and network access, and runs on Linux and macOS. `make lint` also needs Node and Claude Code. The dev container in `.devcontainer/` sets up Go, Node and Claude Code.

## Pull requests
- PRs go through an automatic check before a person reads them: changes over 30 lines need a linked open issue (`Closes #<number>`), code changes need tests, `make test` must pass, and a PR can have at most 800 changed lines.
- Keep each one to a single change, with tests.
- A new check, or a change to what counts as stale, needs edits in `tests/oracle_test.go` that the real generator confirms, and `make oracle` passing.
- A new input needs tests that its empty, garbage, cut-off and error-output versions exit 3.
- Files in `examples/` and `tests/` are made up or copied from open-source projects with their license kept.
- If README output changes, paste it from a real run; `tests/readme_test.go` checks it.
- Update `ROADMAP.md` and docs when relevant.
- Releases are automatic: a merge that changes what users install becomes a new version with its changelog line taken from the PR title, so write a title that says what changed for users. Edit `CHANGELOG.md` yourself only if you want different wording. Docs and CI changes wait for the next one.

## Working with AI agents
Agents are welcome. `CLAUDE.md` and `AGENTS.md` have the project's instructions, and `.claude/commands/` has common tasks. Say in your PR that an agent helped, and review the result yourself before submitting. You're responsible for what you submit.

By contributing, you agree that your work is licensed under the MIT License.
