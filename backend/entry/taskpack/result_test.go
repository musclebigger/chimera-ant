package taskpack

import (
	"database/sql/driver"
	"testing"
)

// TestARowIsPutTogetherFromItsPartsInTheirPlaces: the parts of a row are put
// in their places, in whatever order they come.
func TestARowIsPutTogetherFromItsPartsInTheirPlaces(t *testing.T) {
	r := &result{maxRows: 10, maxBytes: 1000, parts: 3}
	for _, part := range []int{2, 0, 1} {
		r.takePart(part, []driver.Value{int64(2 * part), int64(2*part + 1)})
	}
	r.takePart(1, []driver.Value{"c", "d"})
	r.takePart(0, []driver.Value{"a", "b"})
	r.takePart(2, []driver.Value{"e", nil})
	if got, want := r.text(), "0\t1\t2\t3\t4\t5\na\tb\tc\td\te\tNULL\n（共 2 行）\n"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// TestAPrefixIsCutWhereACharacterBegins: a prefix is cut where a character
// begins, none cut in two; in what is not UTF-8, where no character begins,
// at its length.
func TestAPrefixIsCutWhereACharacterBegins(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want string
	}{
		{"abc", 2, "ab"},
		{"abc", 5, "abc"},
		{"abc", 0, ""},
		{"a数", 2, "a"},
		{"数", 2, ""},
		{"\x80\x80\x80\x80", 2, "\x80\x80"},
	} {
		if got := prefix(c.s, c.n); got != c.want {
			t.Errorf("prefix(%q, %d) = %q, want %q", c.s, c.n, got, c.want)
		}
	}
}
