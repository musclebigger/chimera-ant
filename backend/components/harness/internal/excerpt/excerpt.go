// Package excerpt shortens command output for error messages.
package excerpt

import "strings"

// Tail returns at most the last n bytes of b as trimmed text.
func Tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}
