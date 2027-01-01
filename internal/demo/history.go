package demo

import (
	"slices"
	"sync"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/history"
)

// History is made up, and stays in memory. The demo never writes to your real one.
type History struct {
	mu      sync.Mutex
	entries []history.Entry // newest first
}

func NewHistory(now time.Time) *History {
	return &History{entries: []history.Entry{
		{Time: now.Add(-20 * time.Minute), Cluster: "demo", Namespace: "payments", What: "Restart deployment/fraud-check", Command: "kubectl rollout restart deployment/fraud-check -n payments --context demo"},
		{Time: now.Add(-26 * time.Hour), Cluster: "demo", Namespace: "shop", What: "Scale to 5 deployment/checkout", Command: "kubectl scale deployment/checkout -n shop --replicas=5 --context demo", Failed: true},
		{Time: now.Add(-27 * time.Hour), Cluster: "staging", Namespace: "shop", What: "Open a shell in pod/checkout-0", Command: "kubectl exec -it checkout-0 -n shop -c app -- sh --context staging"},
	}}
}

func (h *History) Add(e history.Entry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = slices.Insert(h.entries, 0, e)
	return nil
}

func (h *History) Load() ([]history.Entry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.entries), nil
}

func (h *History) Where() string { return "memory (the demo writes no file)" }
