// Package kubernetes reads pods and other resources from a cluster.
package kubernetes

import (
	"fmt"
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
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create client for %q: %w", contextName, err)
	}
	return &Cluster{Name: contextName, client: client, rest: client.CoreV1().RESTClient(), config: config}, nil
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
