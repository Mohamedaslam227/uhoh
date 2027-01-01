// uhoh shows your infrastructure in one place.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/x/term"
	"k8s.io/klog/v2"

	"github.com/Mohamedaslam227/uhoh/internal/app"
	"github.com/Mohamedaslam227/uhoh/internal/config"
	"github.com/Mohamedaslam227/uhoh/internal/demo"
	"github.com/Mohamedaslam227/uhoh/internal/history"
	"github.com/Mohamedaslam227/uhoh/internal/theme"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	contextName := flag.String("context", "", "kubeconfig context (default: the current one)")
	namespace := flag.String("n", "", "namespace (default: all)")
	fake := flag.Bool("demo", false, "show a made-up cluster, to try uhoh without one")
	readOnly := flag.Bool("readonly", false, "change nothing in the cluster: no restart, edit, delete or shell")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()

	if *showVersion {
		fmt.Println("uhoh", versionText())
		return nil
	}
	themes, err := theme.All(config.ThemeFolder())
	if err != nil { // the other themes still work
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	settings := config.Load()
	opts := app.Options{
		Context: *contextName, Namespace: *namespace,
		Layout: settings.Layout, Colours: settings.Colours, Themes: themes,
		ReadOnly: *readOnly || settings.ReadOnly, Quiet: settings.Quiet,
		Save: func(layout, colours string, quiet bool) error {
			now := config.Load() // it may have changed since the start
			now.Layout, now.Colours, now.Quiet = layout, colours, quiet
			return config.Save(now)
		},
	}
	if *fake {
		opts.Cluster, opts.Context = "demo", ""
		opts.History = demo.NewHistory(time.Now())
		opts.OpenTool = demo.OpenTool
		return app.Run(context.Background(), demo.New(time.Now()), opts)
	}

	if file, err := history.Open(); err == nil {
		opts.History = file
	}
	cluster, err := kubernetes.Connect(*contextName)
	if err != nil {
		return err
	}

	// In a terminal, open the screen. In a pipe, such as "uhoh | grep", print text.
	if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		// The Kubernetes library writes its own messages, which would break the screen.
		klog.LogToStderr(false)
		klog.SetOutput(io.Discard)
		contexts, err := kubernetes.Contexts()
		if err != nil {
			return err
		}
		opts.Cluster, opts.Contexts = cluster.Name, contexts
		opts.Connect = func(name string) (app.Source, error) { return kubernetes.Connect(name) }
		return app.Run(context.Background(), cluster, opts)
	}
	return printPods(cluster, *namespace)
}

var version string // set when a release is built

// versionText is the release, or the commit it was built from.
func versionText() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}

func printPods(cluster *kubernetes.Cluster, namespace string) error {
	// Give up after 15 seconds instead of hanging on a dead cluster.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pods, err := cluster.ListPods(ctx, namespace)
	if err != nil {
		return err
	}

	fmt.Printf("%s: %d pods\n\n", cluster.Name, len(pods))
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "NAMESPACE\tNAME\tREADY\tSTATE\tRESTARTS\tKIND")
	for _, p := range pods {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%d\t%s\n", p.Namespace, p.Name, p.Ready, p.State, p.Restarts, p.Kind)
	}
	return table.Flush()
}
