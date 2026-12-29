package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	oldLines  = 6000 // from before the demo started
	betweenMs = 700
)

// StreamLogs sends old lines and then a new one now and then. Line i is always the
// same, as in a real log.
func (c *Cluster) StreamLogs(ctx context.Context, q kubernetes.LogQuery, out kubernetes.LogOutput) {
	w, _ := of(q.Namespace, q.Pod)
	write := writerOf(w)
	when := func(i int) time.Time {
		return c.started.Add(time.Duration(i-oldLines) * betweenMs * time.Millisecond)
	}
	newest := oldLines + int(time.Since(c.started).Milliseconds()/betweenMs)
	i := 0
	if q.Tail >= 0 {
		i = max(0, newest-q.Tail+1)
	}
	out.Status("", false)
	for ; ; i++ {
		if wait := time.Until(when(i)); wait > 0 {
			if q.Previous {
				return
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		out.Line(when(i), write(i, when(i)))
	}
}

// writerOf gives every workload its own log format, so all of them can be tried.
func writerOf(w workload) func(i int, at time.Time) string {
	level := func(i int) string {
		switch {
		case i%47 == 0 || w.state != "" && i%9 == 0:
			return "error"
		case i%13 == 0:
			return "warn"
		case i%5 == 0:
			return "debug"
		}
		return "info"
	}
	message := func(i int) string {
		switch level(i) {
		case "error":
			return fmt.Sprintf("order %d failed: connection refused", 1000+i)
		case "warn":
			return fmt.Sprintf("slow answer: %d ms", 800+i%700)
		case "debug":
			return fmt.Sprintf("cache hit for product %d", i%300)
		}
		return fmt.Sprintf("order %d accepted", 1000+i)
	}
	switch {
	case w.kind == "postgres":
		return func(i int, at time.Time) string {
			stamp := at.UTC().Format("2006-01-02 15:04:05.000 UTC")
			if i%47 == 0 {
				return stamp + ` [71] ERROR:  duplicate key value violates unique constraint "orders_pkey"`
			}
			return fmt.Sprintf("%s [71] LOG:  checkpoint complete: wrote %d buffers", stamp, i%900)
		}
	case w.kind == "redis":
		return func(i int, at time.Time) string {
			return fmt.Sprintf("1:M %s * Background saving terminated with success, %d changes", at.UTC().Format("02 Jan 2006 15:04:05.000"), i%200)
		}
	case w.name == "checkout" || w.name == "ledger":
		return func(i int, at time.Time) string {
			return fmt.Sprintf(`{"time":%q,"level":%q,"msg":%q,"trace_id":"%08x"}`, at.UTC().Format(time.RFC3339Nano), level(i), message(i), i*7919)
		}
	case w.name == "gateway":
		return func(i int, _ time.Time) string {
			status := 200
			if level(i) == "error" {
				status = 502
			}
			return fmt.Sprintf(`192.0.2.%d - "GET /products/%d HTTP/1.1" %d %d`, i%250, i%300, status, 500+i%4000)
		}
	}
	return func(i int, at time.Time) string {
		return fmt.Sprintf("time=%s level=%s msg=%q user=%d", at.UTC().Format(time.RFC3339), level(i), message(i), i%80)
	}
}
