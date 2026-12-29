# uhoh

What you say when something breaks.

`uhoh` is one terminal command that shows what runs in your Kubernetes clusters, what is
broken and why. It also opens the Postgres and Redis servers inside them. It is free and
works on Linux and Mac.

![The overview of a cluster](docs/images/workspace.png)

## Try it

You need [Go](https://go.dev/dl/) 1.27.5 or newer.

```sh
go install github.com/Mohamedaslam227/uhoh/cmd/uhoh@latest
uhoh -demo    # a made-up cluster, so you need nothing else
uhoh          # the current cluster of your kubeconfig
```

If your shell can't find `uhoh`, add Go's folder to your path: `export PATH=$PATH:$(go env GOPATH)/bin`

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
