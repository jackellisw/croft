# Work on Croft

Read [the plan](docs/plan.md) first. The rules that every change has to keep are in [CLAUDE.md](CLAUDE.md), and the reasons behind larger choices are in [docs/decisions](docs/decisions).

## Build it

You need Linux, Go (the version in `go.mod`) and Node.js 26.

```sh
cd web && npm ci && npm run build && cd ..
go build ./cmd/croft
```

The page is part of the program, so build it first.

## Test it

```sh
go test -race ./...
golangci-lint run
cd web && npm run lint && npm test
```

None of these are meant to reach your Docker. To be sure, set `DOCKER_HOST=unix:///nonexistent` first. The page's tests need Chromium, which `npx playwright install --only-shell chromium` downloads.

The files in `web/tests/*.json` are answers that Croft really gives. Don't edit them by hand. If you changed an answer, build the page and run `go test ./web -update`.

## The rig

The rig starts real apps, breaks one thing, and checks that Croft names the cause.

**Never run it where you have a real stack.** It creates and removes containers. Use a virtual machine that has nothing else in it. The rig refuses to start beside a container it didn't make.

```sh
CROFT_RIG=1 go test -tags rig -count=1 -v -timeout 28m -run '^TestFaults$' ./rig
```

The apps need a lot of disk, so run a few tests at a time. `.github/workflows/ci.yml` shows which ones go together. [What was tested](docs/tested.md) lists the tests that still have to run for the first time.

## Add an app

An app is one file, `packs/<app>/pack.yaml`. [The pack format](docs/packs.md) explains it.

1. Read the app's own API docs or source, and link what you read at the top of the file.
2. Write a test with answers that the app really gives.
3. Write the pack.
4. Add the app to the rig.

If you want to put an app's name in `internal` or `cmd`, the pack format is missing something. Open an issue about that.

## Send a change

- One pull request does one thing.
- Write the test or the fault first, then the code.
- Say what changed and why, in plain words.
- Don't weaken a test to make it pass. If you think it is wrong, say so.
- Say why, if you add a dependency.
- Agree on a picture of a new screen before you build it.
- Write a short file in `docs/decisions` for a choice that others have to live with.

By sending a change, you agree that it is under the [Apache 2.0 licence](LICENSE).
