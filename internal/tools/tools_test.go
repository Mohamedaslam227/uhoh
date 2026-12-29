package tools

import (
	"regexp"
	"testing"
)

// This checks what every tool needs, so a forgotten field is found here.
func TestEveryToolIsComplete(t *testing.T) {
	seen := map[string]bool{"app": true} // the name of everything we don't know
	for _, tool := range All {
		if tool.Name == "" || seen[tool.Name] {
			t.Errorf("the name %q is empty or used twice", tool.Name)
		}
		seen[tool.Name] = true
		if tool.Image == nil || tool.Open == nil || tool.Port == 0 || tool.Shell == "" || tool.Prompt == "" {
			t.Errorf("%s: Image, Open, Port, Shell and Prompt are needed", tool.Name)
		}
		for _, field := range tool.Login {
			if field == "" {
				t.Errorf("%s: a field of the login form has no name", tool.Name)
			}
		}
		for name, find := range map[string]*regexp.Regexp{"PortSetting": tool.PortSetting, "TLSPort": tool.TLSPort, "RunningPort": tool.RunningPort} {
			if find != nil && find.NumSubexp() != 1 {
				t.Errorf("%s: %s needs one group, with the port in it", tool.Name, name)
			}
		}
	}
}
