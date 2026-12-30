# Contributing

Bug reports, fixes and docs are welcome. For a new feature or a change in
behavior, open an issue first so we can agree on it before you write code.

Found a security problem? Don't open an issue. See [SECURITY.md](SECURITY.md).

## Make a change

1. Fork the repo and branch from the latest `main`.
2. Follow [Development](docs/development.md) to run arto and check your change.
   [AGENTS.md](AGENTS.md) has the package map and the rules.
3. Keep the change small and on one subject. Add a test when you fix a bug or
   touch a security boundary.
4. Update the docs your change makes wrong. Public docs live in `site/`.
5. Commit, run `mise run check:pr`, then open a pull request.

A pull request from a fork also runs the same checks on GitHub once a maintainer
approves the run.

Coding agents are fine. You are responsible for what you submit: read it, run it
and be ready to explain it.

## License

By contributing you agree that your work is released under the [MIT
license](LICENSE).
