# Contributing to RunNet

Thanks for wanting to help out! Bug reports, fixes and new features are all welcome.

## The GitHub repo is a read-only mirror

The GitHub repository is only a **read-only mirror**. Issues, pull requests and discussions opened there will not be seen or merged.

All development happens on the main repository:

**https://code.recuni.org/rec.run/RunNet/**

Please open issues and pull requests there.

## Reporting bugs

Open an issue on [code.recuni.org](https://code.recuni.org/rec.run/RunNet/) and include:

- What you expected to happen and what actually happened
- The client build you're using and how it's patched, if relevant
- Relevant server logs, and `Player.log` for client-side problems
- The endpoint involved and the response it returned, if you know it

Please don't post secrets such as JWT secrets, Photon app IDs, webhook URLs or anyone's account data.

## Suggesting features

Open an issue describing what you'd like and why. For larger changes, it's best to discuss the idea first so nobody spends time on something that won't fit.

## Submitting changes

1. Fork the repository on [code.recuni.org](https://code.recuni.org/rec.run/RunNet/).
2. Create a branch for your change.
3. Make your changes and test them against a running server.
4. Open a pull request with a clear description of what it changes and why.

Keep pull requests focused. One fix or feature per PR is much easier to review than a bundle of unrelated changes.

### Setup

You need [Go](https://go.dev/dl/) 1.23 or newer.

```sh
git clone https://code.recuni.org/rec.run/RunNet
cd RunNet
go build -o recrun .
./recrun
```

See the [README](README.md) and [DEPLOYING.md](DEPLOYING.md) for configuration.

### Before you submit

```sh
gofmt -l .
go vet ./...
go test ./...
```

`gofmt -l .` should print nothing.

### Code guidelines

- **Standard library only.** RunNet has no third-party dependencies, so please don't add any.
- **Use the storage layer.** All persistent data goes through `storage.go` so writes stay atomic. Don't write to `data/` directly.
- **Stay wire-compatible.** Routes should match the response shapes of the original API, since the real client is picky. When in doubt, check the OpenAPI specs in `specs/`.
- **Follow existing patterns.** Each service has its own `routes_<service>.go` file. Match the style of the code around your change.
- **Don't commit secrets.** Files such as `photon.json`, `voice.json`, `admin.json` and `discord.json` are gitignored on purpose. Add or update the `.example.json` template instead.

## License

By contributing, you agree that your contributions will be licensed under the project's [GNU General Public License v3.0](LICENSE).
