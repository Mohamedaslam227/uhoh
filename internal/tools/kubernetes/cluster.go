// Package kubernetes reads pods and other resources from a cluster.
package kubernetes

import (
	"fmt"
	"os"
	"slices"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Cluster is a connection to one Kubernetes cluster.
type Cluster struct {
	Name   string // the kubeconfig context name
	client kubernetes.Interface
	rest   rest.Interface // for requests the typed client has no function for
	config *rest.Config
}

// Connect prepares a client for a kubeconfig context. An empty name means the
// current context. It does not contact the cluster yet.
func Connect(contextName string) (*Cluster, error) {
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{CurrentContext: contextName},
	)

	raw, err := loader.RawConfig()
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	if contextName == "" {
		contextName = raw.CurrentContext
	}

	config, err := loader.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("use context %q: %w", contextName, err)
	}
	if config.ExecProvider != nil {
		// Login helpers, such as GKE's, must not read keys meant for our screen.
		config.ExecProvider.StdinUnavailable = true
		config.ExecProvider.StdinUnavailableMessage = "log in from a normal terminal first"
	}
	noticeDeadConnections()
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create client for %q: %w", contextName, err)
	}
	return &Cluster{Name: contextName, client: client, rest: client.CoreV1().RESTClient(), config: config}, nil
}

// noticeDeadConnections finds out within about 10 seconds that a connection died
// without a word, for example after sleep or a VPN change. The Kubernetes library
// needs 45 seconds, and until then the logs just stand still. It can only be set
// this way, and your own values win.
func noticeDeadConnections() {
	for name, seconds := range map[string]string{
		"HTTP2_READ_IDLE_TIMEOUT_SECONDS": "5", // silent for this long: ask if it is there
		"HTTP2_PING_TIMEOUT_SECONDS":      "5", // how long the answer may take
	} {
		if os.Getenv(name) == "" {
			os.Setenv(name, seconds)
		}
	}
}

// Contexts lists the clusters in the kubeconfig, sorted by name.
func Contexts() ([]string, error) {
	config, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	var names []string
	for name := range config.Contexts {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}
