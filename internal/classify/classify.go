// Package classify works out what a container really is.
package classify

import (
	"regexp"
	"strings"

	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// Kind is what a container turned out to be: the name of a tool, or App.
type Kind = string

// App is everything that no tool knows.
const App Kind = "app"

// helper images only work with a server, such as postgres-exporter.
var helper = regexp.MustCompile(`backup|exporter|migrat|operator|client|proxy|wait|sentinel`)

// Image classifies a container by its image name. Teams often put their own word in
// front, such as shop-postgis, so only the end of the name counts.
func Image(image string) Kind {
	name := image[strings.LastIndex(image, "/")+1:]
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	if helper.MatchString(name) {
		return App
	}
	for _, t := range tools.All {
		if t.Image.MatchString(name) {
			return t.Name
		}
	}
	return App
}

// Container also looks at the start command.
func Container(image, command string) Kind {
	if kind := Image(image); kind != App {
		return kind
	}
	if strings.Contains(command, "sentinel") {
		return App
	}
	for _, t := range tools.All {
		if t.Command != nil && t.Command.MatchString(command) {
			return t.Name
		}
	}
	return App
}
