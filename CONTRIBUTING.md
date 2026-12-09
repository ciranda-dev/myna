# Contributing to Myna

Thank you for helping with Myna. Bug reports, feature ideas, documentation fixes and pull requests are all welcome. Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Report a bug or ask for a feature

Use the issue forms: open a new issue and pick "Bug report" or "Feature request". Search the existing issues first. A bug report needs the version you use, your system, the steps to reproduce it and what you expected. Remove keys, tokens, names and addresses from any logs before you paste them. For a question, see [SUPPORT.md](SUPPORT.md).

Do not report a security problem in a public issue. Use the [private report](https://github.com/ciranda-dev/myna/security/advisories/new) (see also [SECURITY.md](SECURITY.md)).

## Set up

You need Go (the version in `go.mod`), Node.js with npm, and the Wails 3 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`). Clone your fork and run the checks in the repository folder:

```sh
go vet ./...
go test ./...
wails3 build
```

`wails3 dev` runs the app with live reload. [STRUCTURE.md](STRUCTURE.md) says where the code lives.

## Conventions

- Commit messages and pull request titles follow [Conventional Commits](https://www.conventionalcommits.org): `type(scope): description`, in English, imperative and lowercase, with no period at the end. Types: `feat`, `fix`, `docs`, `refactor`, `test`, `perf`, `ci`, `chore`. A breaking change uses `feat!` (or another type with `!`) or a `BREAKING CHANGE:` footer.
- A change in behavior comes with a test.
- Write simple, idiomatic Go and use the standard library first. No layers or abstractions before a second real use needs them.
- Comments only for a non-obvious reason, in one line.
- Write English in code, comments, errors, tests and commit messages. No em dashes.
- Do not add a dependency without asking first: open an issue.
- Never commit a `replace` directive in `go.mod`.
- Tests never read or write outside a temporary directory, and use `127.0.0.1` only.
- Never commit key files (`*.key`), `.env` files, tokens, client secrets or recovery words.

## Send a pull request

1. Fork the repository and create a branch named `type/short-description`, for example `fix/handle-empty-input` or `docs/clarify-install`.
2. Keep the pull request small and about one thing. For a big change, open an issue first and agree on the approach before you write the code.
3. Make the checks above pass.
4. Record every user-visible change in `CHANGELOG.md` under `[Unreleased]`.
5. Fill in the pull request template.

## License

Myna is licensed under the [GNU Affero General Public License v3.0](LICENSE). Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in the work by you shall be licensed under the same license, without any additional terms or conditions.

"Myna" and its logo are trademarks of Ciranda. A fork must use another name and logo.

## Status

Myna is in early development. Issues and pull requests are read as time allows, and a response time is not guaranteed.
