# Contributing

Thank you for helping. Small pull requests are welcome, also for words and colours.

## Start

You need [Go](https://go.dev/dl/) 1.27.5 or newer. You don't need a cluster.

```sh
git clone https://github.com/Mohamedaslam227/uhoh
cd uhoh
go run ./cmd/uhoh -demo
go test ./...
```

## What do you want to add?

| You want to add | Where | Guide |
|---|---|---|
| Colours | one YAML file in [internal/theme/themes](internal/theme/themes) | [Themes](docs/themes.md) |
| A database or another server | a folder in [internal/tools](internal/tools) | [Tools](docs/tools.md) |
| A page in the sidebar about pods | [internal/app/views.go](internal/app/views.go) | [Pages and layouts](docs/pages.md) |
| Another way to arrange the screen | [internal/app/layouts.go](internal/app/layouts.go) | [Pages and layouts](docs/pages.md) |
| A Kubernetes resource in the sidebar | `Resources` in [resources.go](internal/tools/kubernetes/resources.go) | One line. Custom resources already work with `:` |
| A log format | [internal/logline](internal/logline) | Add an example to the test first, then make it pass |

For something bigger, please open an issue first, so we can agree before you spend time on it.

## Where things are

```
cmd/uhoh/              starts the program
internal/app/          the screen
internal/theme/        colours
internal/tool/         what a tool, such as Postgres, must offer
internal/tools/        the tools, and the list of them
    kubernetes/        everything that talks to a cluster
    postgres/  redis/
internal/classify/     works out what a container really is
internal/logline/      finds the level and the message in a log line
internal/logstore/     keeps a log in a temporary file and searches it
internal/config/       your settings
internal/demo/         the made-up cluster
```

## Rules

These keep `uhoh` fast and safe. A pull request that breaks one can't be merged.

1. **The screen never waits.** Everything that uses the network runs in a `tea.Cmd` or a
   goroutine, with a time limit.
2. **Load only what is on screen**, and stop it when the user leaves. Every goroutine must
   end when its context is cancelled.
3. **Never write a password** to a file, a log or an error message.
4. **Only `Apply` changes a cluster**, after a preview and `y`. Tools for databases only read.
5. **Don't show a guess as a fact.** Say "unknown", or add a question mark.
6. **Clean text from outside** before you show it, because it can hold codes that control the
   terminal.
7. **Red, yellow and green only mean health**, and always come with a different shape.

Use plain, short words on the screen and in comments.

## Before you open a pull request

```sh
gofmt -l .            # must print nothing
go vet ./...
go test -race ./...
```

- Add a test for what you changed.
- If the screen changed, add a screenshot. Use `-demo`, so no names of your own servers are in it.
- New libraries need a good reason, so explain it.

Tests for Redis start a real server if `redis-server` is installed, and are skipped otherwise.
Tests with a real Postgres need Docker. The commands are above `TestPostgres` in
[postgres_test.go](internal/tools/postgres/postgres_test.go) and
above `TestPostgresInsideThePod` in [socket_test.go](internal/tools/kubernetes/socket_test.go). GitHub runs all of them for you.

## Make a release

Only for maintainers. A tag builds everything, puts it on the releases page and updates
Homebrew:

```sh
git tag v0.2.0
git push origin v0.2.0
```

By contributing you agree that your work is published under the [MIT license](LICENSE).
