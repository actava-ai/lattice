# Contributing

Thanks for looking. Lattice is built by the ACTAVA team on [fleet](https://github.com/sturlabragason/fleet) by Sturla Bragason. A maintainer reviews every change, so a few rules keep that quick.

- **Open an issue first** for anything bigger than a typo or a one-file fix. Say what you want to change and why. A large PR without an issue may be closed.
- **Bugs**: use the bug form. It asks for `lattice version`, `lattice doctor` output, the tool and profile, and your tmux version.
- **Questions** ("how do I…"): open a discussion, not an issue.

## Working on the code

```sh
make build                # bin/lattice
make lint                 # golangci-lint v2 on the lines you changed
make test                 # every package
go test ./internal/<pkg>/ # one package
lattice spawn --fake a1   # try a change with a fake agent, no tokens spent
```

- Go, standard library and the Charm libraries only. One package per component, each with tests.
- Tests use the fake agent and `lattice-test-*` tmux sockets only: never your own tmux server, never a real agent, so they spend no tokens.
- Wrap errors with context (`fmt.Errorf("open inbox: %w", err)`); code that does I/O takes a `context.Context` first.
- Keep functions short and files under 500 lines; `make lint` must be clean on the lines you change.
- Release notes are written when a version is cut, so a pull request does not edit [CHANGELOG.md](CHANGELOG.md).
- One logical change per commit, with a conventional subject (`feat:`, `fix:`, `docs:`).

Security problems: see [SECURITY.md](SECURITY.md), not a public issue.
