package postgres

import (
	"context"
	_ "embed"
	"fmt"
	"regexp"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

//go:embed inside.sh
var insideScript string

// Tool tells uhoh how to find and open Postgres.
var Tool = tool.Tool{
	Name:    "postgres",
	Image:   regexp.MustCompile(`(^|-)(postgres|postgresql|postgis|timescaledb|timescaledb-ha|pgvector)$`),
	Command: regexp.MustCompile(`^(\S*/)?postgres(\s|$)|docker-entrypoint\.sh postgres(\s|$)`),

	Port:        5432,
	PortSetting: regexp.MustCompile(`(?:^|\s)(?:-p\s*|(?:-c\s*|--)port\s*=\s*)(\d+)`),
	PortEnv:     "PGPORT",

	// The names that the postgres and bitnami images use.
	UserEnv:      []string{"POSTGRES_USER", "POSTGRESQL_USERNAME"},
	DatabaseEnv:  []string{"POSTGRES_DB", "POSTGRESQL_DATABASE"},
	Login:        [3]string{"User", "Password", "Database"},
	DefaultUser:  "postgres",
	InsideScript: insideScript,

	Open: func(ctx context.Context, dial tool.DialFunc, login tool.Login) (tool.Session, error) {
		s, err := Open(ctx, dial, login)
		if err != nil {
			return nil, err // not s, because an interface with a nil inside is not nil
		}
		return s, nil
	},
	Shell:        "psql",
	Prompt:       "psql> ",
	CanQuery:     true,
	ImageWarning: versionJump,
}

var majorVersion = regexp.MustCompile(`:v?(\d+)`)

// versionJump warns about the one image change that stops a database.
func versionJump(before, after string) string {
	if before == after {
		return ""
	}
	old, next := majorVersion.FindStringSubmatch(before), majorVersion.FindStringSubmatch(after)
	switch {
	case old == nil || next == nil:
		return "I can't tell the Postgres version. A jump such as 16 to 17 will not start on the old data"
	case old[1] != next[1]:
		return fmt.Sprintf("Postgres %s to %s will NOT start on the old data without an upgrade", old[1], next[1])
	}
	return ""
}
