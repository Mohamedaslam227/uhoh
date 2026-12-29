<h1><img src="docs/images/logo.svg" alt="uhoh" width="300"></h1>

What you say when something breaks.

`uhoh` is one terminal command that shows what runs in your Kubernetes clusters, what is
broken and why. It also opens the Postgres and Redis servers inside them. It is free and
works on Linux and Mac.

![The overview of a cluster](docs/images/workspace.png)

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
| `-version` | the version, for a bug report |

In a pipe, such as `uhoh | grep checkout`, it prints the pods as text.

## What it does

- **Overview:** problems first, in plain words, with recent changes and warnings under them.
- **Every resource**, also custom ones, with facts, events, YAML and history.
- **Logs** that open at once and follow live. They are easy to read whatever the format, and
  you can search them without losing a line. Open a Deployment to read all its pods together.
- **Connected:** which Services reach a pod, and which ConfigMaps and Secrets it needs or misses.
- **Right-sizing:** what pods use, compared with what they ask for.
- **Postgres and Redis or Valkey:** tables and rows, slow queries, locks, streams, keys and
  more. It only reads. It finds the port, and asks for a password only if the server wants one.
- **Changes:** restart, scale, change an image, go back to an older version, or edit.

## Keys

| Key | Does |
|---|---|
| `↑` `↓` `enter` `esc` | move, open, back |
| `/` | find in what you see |
| `:` | go to anything: a page, namespace, cluster or pod |
| `l` | logs |
| `n` | next problem |
| `a` | actions |
| `t` | switch the layout: workspace or map |
| `T` | choose other colours |
| `?` | all keys |

The bottom of the screen always shows the keys that work now, and the matching `kubectl`
command.

![The map](docs/images/map.png)
![Logs](docs/images/logs.png)

## Is it safe?

- Nothing in your cluster changes until you have seen the difference and pressed `y`.
- Passwords stay in memory until you quit. They are never written to disk.
- The values of Secrets are not read in lists and details.
- Nothing is installed in your cluster, and `uhoh` sends nothing to anyone else.
- To open Postgres without a password, it runs a small script in the pod, as `kubectl exec`
  does. You can read it: [inside.sh](internal/tools/postgres/inside.sh).

CPU and memory need [metrics-server](https://github.com/kubernetes-sigs/metrics-server) in
the cluster.

## Contribute

New colours need no Go at all, and a new database type is one folder. You don't need a cluster
to work on it. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
