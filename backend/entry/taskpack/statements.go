package taskpack

import "unicode"

// scan reads q as SQLite tokenizes it, as far as telling its statements
// apart takes: it counts the statements (what lies between semicolons
// outside string literals, quoted names and comments, and holds more than
// space and comments), and says the first parameter q names, if any, as ?,
// ?1, :name, @name, $name or #name. A query is sent with no parameter, and
// inside a TCL-style one, such as $x(...), SQLite reads no quote: a quote
// there would hide a semicolon from this count, so such a query is refused
// on its parameter before it is counted.
func scan(q string) (statements int, parameter string) {
	open := false // the statement read so far holds something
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
		case c == '?' || c == ':' || c == '@' || c == '$' || c == '#':
			end := i + 1
			for end < len(r) && (r[end] == '_' || unicode.IsLetter(r[end]) || unicode.IsDigit(r[end])) {
				end++
			}
			return statements, string(r[i:end])
		case c == ';':
			if open {
				statements++
			}
			open = false
		case !unicode.IsSpace(c):
			open = true
		}
	}
	if open {
		statements++
	}
	return statements, ""
}
