package tool

import (
	"context"
	"regexp"
)

// Tool describes one kind of server that uhoh can open, such as Postgres. A new
// tool is a new folder in internal/tools with one of these, and one line in
// internal/tools/tools.go. Nothing else needs to know about it.
type Tool struct {
	// Name is shown in the lists, such as "postgres".
	Name string

	// How to recognise it. Image is compared with the last part of the image name,
	// without the version: "postgis" for "registry.example.com/team/postgis:18".
	// Command is compared with the whole start command, for images with a name
	// that says nothing. It may be nil.
	Image, Command *regexp.Regexp

	// Port is the usual one. The others find the port that a server really uses,
	// and may be empty. Each expression has one group, with the number in it.
	Port        int
	PortSetting *regexp.Regexp // in the start command or a health check
	TLSPort     *regexp.Regexp // the same, for when the normal port is 0
	PortEnv     string         // an environment variable
	RunningPort *regexp.Regexp // in the names of the processes in the container

	// The environment variables that say how the server was made. Never put one here
	// that holds a password.
	UserEnv, DatabaseEnv []string

	// Login is what the three fields of the login form are called.
	Login       [3]string
	DefaultUser string

	// InsideScript is a shell script that connects to the server from inside its
	// container, for servers that trust that. It gets the port as $1. First it prints
	// one line: uhoh, the user, the database and the port, with tabs between them.
	// After that, its input and output are the connection. Leave it empty if the
	// normal port is enough.
	InsideScript string

	// Open connects. Return a *LoginError when the server wants a login.
	Open func(ctx context.Context, dial DialFunc, login Login) (Session, error)

	Shell    string // what to type in the pod yourself. %d is the port, if it is there.
	Prompt   string // in front of the command that shows the same as a page
	CanQuery bool   // Load understands Request.Query

	// ImageWarning says what can go wrong when the image changes, or "". It may be nil.
	ImageWarning func(before, after string) string
}
