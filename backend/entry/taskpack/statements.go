package taskpack

import "unicode"

// scan reads q as SQLite tokenizes it, as far as telling its statements
// apart takes: it counts the statements (what lies between semicolons
// outside string literals, quoted names and comments, and holds more than
// space and comments), gives the first one's text without the semicolon
// that ends it and what follows, and says the first parameter q names, if
// any, as ?, ?1, :name, @name, $name or #name. A query is sent with no parameter, and
// inside a TCL-style one, such as $x(...), SQLite reads no quote: a quote
// there would hide a semicolon from this count, so such a query is refused
// on its parameter before it is counted.
func scan(q string) (statements int, first, parameter string) {
	open := false // the statement read so far holds something
	r := []rune(q)
	start, end := 0, len(r) // where the first statement begins and ends
	for i := 0; i < len(r); i++ {
		switch c := r[i]; {
		case c == '-' && i+1 < len(r) && r[i+1] == '-':
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			from := i
			i += 2
			for i+1 < len(r) && !(r[i] == '*' && r[i+1] == '/') {
				i++
			}
			if i+1 >= len(r) {
				// Never closed, it runs to the query's end, as SQLite reads
				// it: the first statement's text ends before it, so that
				// what is written after that text is no comment of its.
				if statements == 0 {
					end = from
				}
				i = len(r)
				continue
			}
			i++ // onto the comment's closing /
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
		// $ is also a letter of names, as in a$b: a parameter only where a
		// token starts. ?, :, @ and # are no letters of names.
		case c == '?' || c == ':' || c == '@' || c == '#' || c == '$' && (i == 0 || !nameLetter(r[i-1])):
			stop := i + 1
			for stop < len(r) && (r[stop] == '_' || unicode.IsLetter(r[stop]) || unicode.IsDigit(r[stop])) {
				stop++
			}
			return statements, "", string(r[i:stop])
		case c == ';':
			switch {
			case open && statements == 0:
				end = i
				statements++
			case open:
				statements++
			case statements == 0:
				start = i + 1 // an empty statement before the first
			}
			open = false
		case !unicode.IsSpace(c):
			open = true
		}
	}
	if open {
		statements++
	}
	return statements, string(r[start:end]), ""
}

// nameLetter says whether SQLite reads c as part of a name: a letter, a
// digit, _, $, or any character beyond ASCII.
func nameLetter(c rune) bool {
	return c == '_' || c == '$' || c >= 0x80 || unicode.IsLetter(c) || unicode.IsDigit(c)
}
