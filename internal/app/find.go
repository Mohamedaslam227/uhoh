package app

import "strings"

// filter returns the items whose name matches the find text. It works for any
// type T, because the caller says how to get the name of an item.
func filter[T any](items []T, query string, name func(T) string) []T {

	var found []T
	for _, item := range items {
		if matches(name(item), query) {
			found = append(found, item)
		}
	}
	return found
}

func matches(name, query string) bool {
	name = strings.ToLower(name)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(name, word) {
			return false
		}
	}
	return true
}
