# Contributing to ai-agent

Thanks for taking the time to contribute! This document describes how to set up a
development environment, the code conventions we follow, and how to submit changes.

## Code of Conduct

By participating in this project you agree to abide by our
[Code of Conduct](./CODE_OF_CONDUCT.md). Please report unacceptable behaviour to
the maintainers.

## Reporting issues

- **Bugs**: open an issue with steps to reproduce, expected vs. actual behaviour,
  your OS and `ai-agent` version (`ai-agent --version` once available, or the `VERSION` file).
- **Security vulnerabilities**: do **not** open a public issue. Follow
  [`SECURITY.md`](./SECURITY.md).

## Development setup

Requirements:

- Go **1.24+**
- `make`, `git`
- (optional) `bubblewrap` for sandbox tests
- (optional) `golangci-lint` for linting

```bash
cd ai-agent
make deps
make build
make test
```

To iterate on the agent end-to-end:

```bash
make run-agent
```

## Branching & commits

- Base feature branches off `main`.
- Use descriptive branch names (`feat/...`, `fix/...`, `docs/...`).
- Prefer small, focused commits. Conventional Commits style is encouraged but not
  enforced:

  ```
  feat(agent): add tool-call retry on transient errors
  fix(sandbox): close stderr pipe on early exit
  docs(readme): clarify install steps
  ```

## Principles

1. **Focused scope**: one PR should address one class of problem; avoid unrelated
   formatting or large-scale renames.
2. **Buildable**: run the checks below before submitting.
3. **No secrets**: do not commit real API keys, internal hostnames, or production tokens.
4. **License consistency**: new files follow the repository [`LICENSE`](./LICENSE); if you
   import third-party code, update [`NOTICE`](./NOTICE).

## Code conventions

- `gofmt`/`goimports` clean (`make fmt`).
- No new lint warnings (`make lint`).
- All exported identifiers must have GoDoc comments.
- Tests live next to the code (`*_test.go`); long-running and integration
  tests are gated by build tags or env variables.
- Don't commit real API keys, internal hostnames, or production tokens. Anything
  matching those will be rejected.

## Tests

Before opening a PR please run:

```bash
make fmt
make lint
make test
```

Changes touching the sandbox or shell execution paths also have integration
and e2e tests that only run inside a bubblewrap (`bwrap`) jail; they skip
unless `SANDBOX_TEST_BWRAP=1` is set and the suite is executed inside that
jail.

## Pull requests

1. Create a feature branch from `main`.
2. Make your changes with tests.
3. Run the commands above.
4. Open a pull request against `main`. Fill in the description: motivation,
   summary of changes, screenshots/log excerpts where relevant.
5. A maintainer will review. Expect at least one round of feedback.
6. Squash-merge is the default; keep the final commit message clean.

## License of contributions

By submitting a contribution you agree to license it under the same terms as this
project: **GNU General Public License v2.0** (see [`LICENSE`](./LICENSE)), consistent
with the upstream ocai-agent project (GPL-2.0).
