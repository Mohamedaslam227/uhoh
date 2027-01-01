# Add a page or a layout

The screen is in [internal/app](../internal/app). It uses
[Bubble Tea](https://github.com/charmbracelet/bubbletea). `Model` is everything the screen
remembers. A key or new data changes the `Model`, and then the screen is drawn again.

## A page about pods

The sidebar pages "Databases", "Right-sizing", "Check-up" and "Security" are pod views: tables
with one row for each pod, or for each group of pods. To add one, write a function that makes the
rows, and add it to `podViews` in [views.go](../internal/app/views.go):

```go
{group: "Advice", title: "Restarting", columns: podColumns, rows: Model.restartingRows, command: "kubectl get pods", podTable: true},
```

```go
// restartingRows are only the pods that restarted.
func (m Model) restartingRows() []deskRow {
	pods := slices.DeleteFunc(m.podsShown(), func(p kubernetes.Pod) bool { return p.Restarts == 0 })
	return m.podTable(pods)
}
```

`group` is the heading in the sidebar. Finding, opening, logs, actions and `:` then work by themselves.
[sizing.go](../internal/app/sizing.go) shows a page with its own columns.

If you need something the cluster knows but `uhoh` doesn't read yet, add a method to `Source` in
[app.go](../internal/app/app.go), and write it in
[internal/tools/kubernetes](../internal/tools/kubernetes) and in
[internal/demo](../internal/demo). Call it from a `tea.Cmd`, never while drawing.

## A layout

A layout decides how the whole screen is arranged. There are two: `workspace`, with a sidebar and
tables, and `map`, with blocks. `t` goes to the next one.

Add yours to `layouts` in [layouts.go](../internal/app/layouts.go), and put its code in its own
file. The fields of `layout` say what it must do, and
[map.go](../internal/app/map.go) is the smaller example. Logs, databases and changes cover the
whole screen, so they work in every layout.

## Which file?

| File | Has |
|---|---|
| `app.go` | the `Model`, start and messages |
| `keys.go` | keys that work everywhere |
| `workspace*.go`, `map.go` | the layouts |
| `sidebar.go` | the sidebar, and which groups are folded |
| `since.go` | the last change before a problem |
| `room.go` | how full each node is |
| `views.go`, `sizing.go`, `checkup.go`, `security.go` | pod views |
| `logs*.go` | logs |
| `data*.go` | the pages of a tool |
| `change.go` | actions, the preview and `y` |
| `paper.go`, `done.go`, `report.go` | pages to read: the history and the incident report |
| `alert.go` | the sound when something starts to fail |
| `check.go` | `uhoh check`, without a screen |
| `picker.go` | the box behind `:` |

## Check it

`go test ./internal/app` draws every layout in three sizes and opens every pod view, also yours.
