package redis

import (
	"context"
	"regexp"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// Tool tells uhoh how to find and open Redis and Valkey, which behave the same.
var Tool = tool.Tool{
	Name:    "redis",
	Image:   regexp.MustCompile(`(^|-)(redis|valkey)$`),
	Command: regexp.MustCompile(`(^|[\s/])(redis|valkey)-server(\s|$)`),

	Port:        6379,
	PortSetting: regexp.MustCompile(`(?:^|\s)(?:--port|redis-cli.* -p|valkey-cli.* -p)[\s=]+(\d+)`),
	TLSPort:     regexp.MustCompile(`(?:^|\s)--tls-port[\s=]+(\d+)`),
	// A running server names its process like this: "redis-server *:16379"
	RunningPort: regexp.MustCompile(`(?m)^\S*(?:redis|valkey)-server \S*:(\d+)(?:\s|$)`),

	Login: [3]string{"User (often empty)", "Password", "Database number"},

	Open: func(ctx context.Context, dial tool.DialFunc, login tool.Login) (tool.Session, error) {
		s, err := Open(ctx, dial, login)
		if err != nil {
			return nil, err // not s, because an interface with a nil inside is not nil
		}
		return s, nil
	},
	Shell:  "redis-cli -p %d",
	Prompt: "redis> ",
}
