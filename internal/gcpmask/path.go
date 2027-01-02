// Package gcpmask translates protobuf field paths.
package gcpmask

import "strings"

// JSONPath turns a proto field path into its JSON form: backup_window becomes
// backupWindow.
func JSONPath(path string) string {
	head, rest, found := strings.Cut(path, "_")

	for found {
		var word string

		word, rest, found = strings.Cut(rest, "_")
		if word != "" {
			head += strings.ToUpper(word[:1]) + word[1:]
		}
	}

	return head
}
