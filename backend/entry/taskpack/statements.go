package taskpack

import "unicode"

// statements counts the statements in q as SQLite reads them: what lies
// between semicolons outside string literals, quoted names and comments, and
// holds more than space and comments.
func statements(q string) int {
	n, open := 0, false // open: the statement read so far holds something
	r := []rune(q)
	for i := 0; i < len(r); i++ {
		switch c := r[i]; {
		case c == '-' && i+1 < len(r) && r[i+1] == '-':
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			i += 2
			for i+1 < len(r) && !(r[i] == '*' && r[i+1] == '/') {
				i++
			}
			i++ // onto the comment's closing /, or past the end
		case c == '\'' || c == '"' || c == '`' || c == '[':
			end := c
			if c == '[' {
				end = ']'
			}
			// A quote is doubled inside the quotes it closes; brackets are not.
			for i++; i < len(r); i++ {
				if r[i] == end {
					if end != ']' && i+1 < len(r) && r[i+1] == end {
						i++
						continue
					}
					break
				}
			}
			open = true
		case c == ';':
			if open {
				n++
			}
			open = false
		case !unicode.IsSpace(c):
			open = true
		}
	}
	if open {
		n++
	}
	return n
}
