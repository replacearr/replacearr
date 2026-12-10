# Contributing to Replacearr

Replacearr uses GitHub issues and pull requests. Questions, bug reports, and enhancement requests belong in the [issue tracker](https://github.com/replacearr/replacearr/issues). Code changes are proposed as pull requests against `main`.

Security vulnerabilities are not handled in public issues. Follow [SECURITY.md](SECURITY.md).

## Contribution process

1. Open an issue for a bug or a larger change so the approach can be discussed. Small fixes can go straight to a pull request.
2. Fork the repository and create a branch from `main`.
3. Make the change. Keep it focused on one problem.
4. Add or update automated tests when the change adds or fixes behavior.
5. Open a pull request. Describe what changed and how you tested it.
6. A maintainer reviews the pull request. Address review comments with new commits. The pull request is merged after the required CI checks pass.

`main` is protected. Direct pushes and force-pushes are rejected. Pull requests must pass the `Test` job and the CodeQL `Analyze (go)` and `Analyze (javascript-typescript)` jobs.

## Requirements for an acceptable contribution

- Go code is formatted with `gofmt`. The language is memory-safe; CI runs `go vet ./...` and `go test -race ./...`. Fix vet findings and race failures before requesting review.
- TypeScript in `web/` typechecks with `strict` mode. Run `npm run typecheck` in `web/`.
- New or changed behavior needs an automated test in a neighboring `_test.go` file, or a frontend typecheck when the change is types-only. Major new functionality is not merged without tests. This is the project test policy, and recent work follows it (for example the auth, native API, and download-client test suites).
- Do not commit secrets, `.env` files, `./config/`, or database files. Passwords are bcrypt hashes. API keys stored by the server are SHA-256 of high-entropy random values, not the raw key. `make hooks` enables a gitleaks pre-commit hook (`.githooks/pre-commit`); `make start` enables the same hook in the dev container. CI runs `gitleaks detect` on full history. Bypass the hook for one commit with `git commit --no-verify`.
- Match the surrounding style. Backend notes live in `.cursor/rules/`; the public plugin API is `pkg/pluginsdk` only.
- User-facing text and review discussion are in English.

## How to run the tests

Local development uses the container stack so media paths match production:

```bash
make start
make test      # go test -race ./... and the web typecheck
make stop
```

`make test` also runs `go vet`. GitHub Actions runs the same checks on every pull request: [.github/workflows/ci.yml](.github/workflows/ci.yml).

CodeQL static analysis runs on pull requests and on `main`: [.github/workflows/codeql.yml](.github/workflows/codeql.yml). Confirmed medium or higher exploitable findings are fixed before release. Alerts that are not exploitable (operator-configured download-client and indexer URLs, library paths, extraction regular expressions) are triaged and dismissed with a reason.

## Reporting bugs

Include the Replacearr version, what you expected, what happened, and steps to reproduce. The public archive of reports and responses is the [issue tracker](https://github.com/replacearr/replacearr/issues).
