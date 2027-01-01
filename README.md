<h1><img src="docs/images/logo.svg" alt="uhoh" width="300"></h1>

**What you say when something breaks.** See and manage your Kubernetes clusters, and the
Postgres and Redis servers in them, from one terminal command.

[![test](https://github.com/Mohamedaslam227/uhoh/actions/workflows/test.yml/badge.svg)](https://github.com/Mohamedaslam227/uhoh/actions/workflows/test.yml)
[![release](https://img.shields.io/github/v/release/Mohamedaslam227/uhoh)](https://github.com/Mohamedaslam227/uhoh/releases/latest)
[![license](https://img.shields.io/github/license/Mohamedaslam227/uhoh)](LICENSE)

`uhoh` starts with what is broken and says it in plain words: "keeps crashing and restarting",
not only `CrashLoopBackOff`. From there you open the logs, see what changed, look into the
database and fix it, without leaving the terminal. It is free and works on Linux and Mac.

![The overview of a cluster](docs/images/workspace.png)

**[Install](#install)** · **[Start](#start)** · **[What it does](#what-it-does)** · **[Keys](#keys)** · **[Settings](#settings)** · **[Is it safe?](#is-it-safe)** · **[Contribute](#contribute)**

## Install

**Homebrew**, on Mac or Linux:

```sh
brew tap Mohamedaslam227/uhoh https://github.com/Mohamedaslam227/uhoh
brew trust --formula mohamedaslam227/uhoh/uhoh
brew install uhoh
```

The second line is for new versions of Homebrew, which ask you to trust everything that is not
in their own list. If yours doesn't know `trust`, skip it.

**One command**, on Mac or Linux. It checks the download and puts `uhoh` in `~/.local/bin`
([read it first](install.sh)):

```sh
curl -fsSL https://raw.githubusercontent.com/Mohamedaslam227/uhoh/main/install.sh | sh
```

**Packages** for Debian and Ubuntu (`.deb`), Fedora and Red Hat (`.rpm`), Alpine (`.apk`), and
the plain program are on the
[releases page](https://github.com/Mohamedaslam227/uhoh/releases/latest). For example:

```sh
sudo apt install ./uhoh_linux_amd64.deb   # Debian, Ubuntu
sudo dnf install ./uhoh_linux_amd64.rpm   # Fedora, Red Hat
sudo apk add --allow-untrusted ./uhoh_linux_amd64.apk   # Alpine
```

**Update** with `brew update && brew upgrade uhoh`, or run the install command again.
**Remove** with `brew uninstall uhoh`, or delete `~/.local/bin/uhoh`.

## Start

```sh
uhoh -demo    # a made-up cluster, to look around
uhoh          # the current cluster of your kubeconfig
```

| Option | |
|---|---|
| `-context NAME` | another cluster of your kubeconfig |
| `-n NAMESPACE` | only one namespace |
| `-demo` | the made-up cluster |
| `-readonly` | look, but change nothing: no restart, edit, delete or shell |
| `-wait 5m` | only for `uhoh check` |
| `-version` | the version, for a bug report |

`uhoh` reads the same kubeconfig as `kubectl`, and shows what your account may see. In a pipe,
such as `uhoh | grep checkout`, it prints the pods as text.

**In a script or CI,** `uhoh check` has no screen. It lists what is broken and ends with 1, or with 0
if nothing is. 2 means that it could not look at everything. After a deployment, give it some time:

```sh
uhoh check -n shop -wait 5m
```

**Good to have:**

- [metrics-server](https://github.com/kubernetes-sigs/metrics-server) in the cluster, for CPU and
  memory. Everything else works without it.
- `kubectl` on your computer, only to open a shell in a pod.

## What it does

### Finds the problem

- **Overview:** what needs attention, who uses the most CPU and memory, and the newest changes and
  warnings.
- **Alert:** your terminal rings when an app starts to fail while `uhoh` is open. `:` and then `alerts`
  turns it off.
- **Every resource** in the cluster, also custom ones, with facts, events, YAML and history.
- **Connected:** which Services and Ingresses reach a pod, and which ConfigMaps, Secrets and volumes
  it needs. Missing ones stand out.
- **Changes:** one list of what changed and when, from Deployments and Helm.
- **The last change before a problem:** such as "started 4m after: shop:1 → shop:2". It never claims
  that the change is the cause.
- **Incident report:** press `a` on a pod for a Markdown report with its state, a timeline, the last
  change, and what went wrong in the log. You read it first, and then save or copy it. Passwords,
  keys and e-mail addresses are hidden, as far as `uhoh` can recognise them.
- **Right-sizing:** what pods use, compared with what they ask for.
- **Check-up:** settings that can cause trouble later: no memory limit, no health check, only one
  copy, or an image without a fixed version.
- **Services nobody answers:** Services without a ready pod stand on top, and on the overview.
- **Stuck rollouts:** new versions that don't start, with the reason, also while the old pods still
  work.
- **CronJobs that failed or are late,** with the last time they worked.
- **Nodes in trouble:** low on disk, memory or process numbers, or with almost full memory.
- **Free room on each node:** what is not promised to a pod yet, next to what is really used.
- **Security:** pods that control their node, open its files or network, or run as root.
- **Many clusters:** press `c` to switch. Your kubeconfig stays as it is.

### Makes logs readable

![Logs](docs/images/logs.png)

- The last lines show at once, then new ones follow live. Older ones load behind them.
- A silent pod says so (`nothing written for 3h`), and a dead connection is noticed in about 10 seconds.
- `uhoh` finds the level and the message in JSON, `key=value` and other common formats, and puts
  the rest behind them in grey. `v` shows the original line.
- `/` finds a word without hiding the other lines, `e` shows only errors and warnings, and `p`
  shows the log from before the last restart.
- `ctrl+r` while you type after `/` switches to regular expressions: `timeout|refused` finds both words.
- `s` puts similar lines together and counts them, such as `order # failed: connection refused`,
  812 times, with the first and the last time. `enter` shows just those lines.
- `S` saves the log to a file: all loaded lines, or only the ones you filtered.
- Press `l` on a Deployment, Service or Job to read all its pods as one log.

### Opens your databases

![Databases in the cluster](docs/images/databases.png)

`uhoh` recognises Postgres, Redis and Valkey pods and finds their port. Press Enter to open one.
You need no other program and no port to forward. It asks for a password only if the server wants
one.

| | You see |
|---|---|
| **Postgres** | tables with their rows and structure, databases, slow queries, connections, unused indexes, how far replicas are behind, and your own queries with `e` |
| **Redis and Valkey** | streams and their groups, keys in folders, the biggest keys, keys that never expire, databases, the slow log and clients |

It only reads. Slow queries need the `pg_stat_statements` extension in Postgres.

### Fixes it

Press `a` to restart, scale, change an image, go back to an old version, edit the YAML in your own
editor, open a shell, forward a port or delete a pod. For a change you first see the difference and
the risks, such as a Postgres version that can't read the old data. Only `y` does it.

`:` and then `history` shows what you did with `uhoh`: when, in which cluster, and the `kubectl`
command for it.

### Fits you

`t` switches between two layouts: the workspace you saw above, and a map with one block for every
pod.

![The map](docs/images/map.png)

## Keys

| Key | Does |
|---|---|
| `↑` `↓` `enter` `esc` | move, open, back |
| `←` | go to the sidebar. There, `pgup` and `pgdn` go to the other groups |
| `/` | find in what you see |
| `:` | go to anything: a page, namespace, cluster or pod |
| `n` `N` | next or previous problem |
| `f` | choose a namespace |
| `c` | switch the cluster |
| `l` | logs |
| `a` | actions |
| `s` | sort pods by problems, CPU, memory, restarts or age |
| `t` | switch the layout |
| `T` | choose other colours |
| `?` | all keys |
| `q` | quit |

The bottom of the screen always shows the keys that work now, and the matching `kubectl` command.

## Settings

`uhoh` remembers your layout and colours in `~/.config/uhoh/config.yaml`. There is nothing to set up.

It comes with four themes: catppuccin, gruvbox, nord and high-contrast, each for dark and light
terminals. To make your own, put a file with colours in `~/.config/uhoh/themes`.
[Here is how](docs/themes.md).

## Is it safe?

- Nothing in your cluster changes until you have seen the difference and pressed `y`. With `uhoh -readonly`, or `readonly: true` in `~/.config/uhoh/config.yaml`, nothing can
  be changed at all.
- Passwords stay in memory until you quit. They are never written to disk.
- The values of Secrets are not read in lists and details.
- Nothing is installed in your cluster, and `uhoh` sends nothing to anyone else.
- To open Postgres without a password, it runs a small script in the pod, as `kubectl exec`
  does. You can read it: [inside.sh](internal/tools/postgres/inside.sh).
- What you change is written to `~/.local/state/uhoh/history.jsonl`, only on your computer. It has
  the command, but no values from before or after.
- Logs are kept in a temporary file that only your user can read, until you leave the page. A log
  you save yourself with `S` stays, and may contain whatever your app wrote.

Did you find a safety problem? Please [report it privately](SECURITY.md).

## Contribute

You don't need a cluster to help: `uhoh -demo` has a made-up one.

- **Colours:** one YAML file, no Go needed. [Themes](docs/themes.md)
- **A new database type:** one folder. [Tools](docs/tools.md)
- **A new page or layout:** [Pages and layouts](docs/pages.md)
- **A problem or an idea:** [open an issue](https://github.com/Mohamedaslam227/uhoh/issues/new/choose)

Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
