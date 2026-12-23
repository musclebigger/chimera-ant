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
