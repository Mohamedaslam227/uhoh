// Package tools lists every kind of server that uhoh can open.
package tools

import (
	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools/postgres"
	"github.com/Mohamedaslam227/uhoh/internal/tools/redis"
)

// All is every tool. Add yours here. When two fit the same container, the first wins.
var All = []tool.Tool{
	postgres.Tool,
	redis.Tool,
}

// Named finds a tool by its name.
func Named(name string) (tool.Tool, bool) {
	for _, t := range All {
		if t.Name == name {
			return t, true
		}
	}
	return tool.Tool{}, false
}
