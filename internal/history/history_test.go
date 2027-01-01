package history

import (
	"os"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if all, err := f.Load(); len(all) != 0 || err != nil {
		t.Errorf("first run: %v %v", all, err)
	}
	first := Entry{Time: time.Now().UTC().Truncate(time.Second), Cluster: "prod", Namespace: "shop", What: "Restart deployment/web", Command: "kubectl rollout restart deployment/web -n shop"}
	second := Entry{Time: first.Time, Cluster: "prod", What: "Delete pod/a", Command: "kubectl delete pod/a", Failed: true}
	if err := f.Add(first); err != nil {
		t.Fatal(err)
	}
	// Half a line, as after a full disk.
	file, _ := os.OpenFile(f.Where(), os.O_APPEND|os.O_WRONLY, 0)
	file.WriteString("{\"time\n")
	file.Close()
	if err := f.Add(second); err != nil {
		t.Fatal(err)
	}
	all, err := f.Load()
	if err != nil || len(all) != 2 || all[0] != second || all[1] != first {
		t.Errorf("got %+v %v", all, err)
	}
	if info, _ := os.Stat(f.Where()); info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v", info.Mode())
	}
}
