package permission_test

import (
	"errors"
	"slices"
	"testing"

	"permission"
)

const (
	r = permission.Read
	w = permission.Write
)

func grants(t *testing.T, pairs ...any) permission.Grants {
	t.Helper()
	var g permission.Grants
	for i := 0; i < len(pairs); i += 2 {
		g = append(g, permission.Grant{Path: pairs[i].(string), Access: pairs[i+1].(permission.Access)})
	}
	n, err := g.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestNormalize(t *testing.T) {
	g, err := permission.Grants{
		{Path: "src/./auth/", Access: w},
		{Path: "", Access: r},
		{Path: "tmp", Access: permission.None},
	}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	want := permission.Grants{{Path: "src/auth", Access: w}, {Path: ".", Access: r}}
	if !slices.Equal(g, want) {
		t.Fatalf("got %v, want %v", g, want)
	}
	for _, bad := range []string{"/etc", "../x", "a/../../x", `src\auth`} {
		if _, err := (permission.Grants{{Path: bad, Access: r}}).Normalize(); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
	if _, err := (permission.Grants{{Path: "a", Access: 7}}).Normalize(); err == nil {
		t.Error("invalid access accepted")
	}
}

func TestAccessTo(t *testing.T) {
	g := grants(t, ".", r, "src", w)
	for p, want := range map[string]permission.Access{
		"README.md":   r,
		"src":         w,
		"src/main.go": w,
		"srcfoo":      r, // a sibling with a common prefix is not inside src
	} {
		if got := g.AccessTo(p); got != want {
			t.Errorf("AccessTo(%q) = %s, want %s", p, got, want)
		}
	}
	if got := grants(t, "docs", r).AccessTo("src"); got != permission.None {
		t.Errorf("ungranted path: %s, want none", got)
	}
}

func TestIntersectAttenuates(t *testing.T) {
	delegator := grants(t, ".", r, "src", w)
	requested := grants(t, "src/auth", w, "docs", w)
	got := permission.Intersect(delegator, requested)
	want := permission.Grants{{Path: "src/auth", Access: w}, {Path: "docs", Access: r}}
	for _, g := range want {
		if !slices.Contains(got, g) {
			t.Fatalf("intersection %v lacks %v", got, g)
		}
	}
	if got.AccessTo("src/other") != permission.None {
		t.Fatal("intersection widened access")
	}
}

func TestCovers(t *testing.T) {
	mine := grants(t, ".", r, "src", w)
	if !mine.Covers(grants(t, "src/auth", w, "docs", r)) {
		t.Fatal("subset not covered")
	}
	if mine.Covers(grants(t, "docs", w)) {
		t.Fatal("write on a read-only path covered")
	}
	if grants(t, "src/auth", w).Covers(grants(t, "src", w)) {
		t.Fatal("a deeper grant covered its parent")
	}
}

func TestConflicts(t *testing.T) {
	for _, tc := range []struct {
		a, b permission.Grants
		want bool
	}{
		{grants(t, "src", w), grants(t, "src/auth", w), true},
		{grants(t, "src", w), grants(t, "docs", w), false},
		{grants(t, "src", w), grants(t, "src", r), false},
		{grants(t, ".", r), grants(t, ".", r), false},
		{grants(t, ".", w), grants(t, "x", w), true},
	} {
		if got := permission.Conflicts(tc.a, tc.b); got != tc.want {
			t.Errorf("Conflicts(%v, %v) = %v", tc.a, tc.b, got)
		}
	}
}

func TestCheckDelegation(t *testing.T) {
	p := permission.Policy{DelegateTo: []string{"worker"}, MaxChildren: 2, MaxDepth: 1}
	if err := p.CheckDelegation("worker", 0, 1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		to              string
		depth, children int
	}{
		{"boss", 0, 0},   // not allowed
		{"worker", 1, 0}, // too deep
		{"worker", 0, 2}, // too many
	} {
		if err := p.CheckDelegation(tc.to, tc.depth, tc.children); !errors.Is(err, permission.ErrDenied) {
			t.Errorf("%+v: %v, want ErrDenied", tc, err)
		}
	}
	if err := (permission.Policy{}).CheckDelegation("worker", 0, 0); !errors.Is(err, permission.ErrDenied) {
		t.Fatal("an empty policy may delegate")
	}
}

func TestLeases(t *testing.T) {
	l := permission.NewLeases()
	if err := l.Acquire("a", nil, grants(t, "src", w)); err != nil {
		t.Fatal(err)
	}
	if err := l.Acquire("b", nil, grants(t, "docs", w)); err != nil {
		t.Fatal(err)
	}
	err := l.Acquire("c", nil, grants(t, ".", w))
	var conflict *permission.ConflictError
	if !errors.As(err, &conflict) || !errors.Is(err, permission.ErrConflict) {
		t.Fatalf("writing over two writers: %v", err)
	}
	if !slices.Equal(conflict.Holders, []string{"a", "b"}) {
		t.Fatalf("holders %v, want [a b]", conflict.Holders)
	}
	if err := l.Acquire("c", nil, grants(t, "src", r)); err != nil {
		t.Fatalf("reading beside a writer: %v", err)
	}
	if err := l.Acquire("a.1", []string{"a"}, grants(t, "src/auth", w)); err != nil {
		t.Fatalf("a child writing within its parent's lease: %v", err)
	}
	if err := l.Acquire("a.2", []string{"a"}, grants(t, "src/auth/token", w)); !errors.Is(err, permission.ErrConflict) {
		t.Fatalf("overlapping siblings: %v", err)
	}
	l.Release("a.1")
	if err := l.Acquire("a.2", []string{"a"}, grants(t, "src/auth/token", w)); err != nil {
		t.Fatalf("after the sibling released: %v", err)
	}
}

func TestRelated(t *testing.T) {
	if !permission.Related("a.1", []string{"a"}, "a", nil) || !permission.Related("a", nil, "a.1.1", []string{"a", "a.1"}) {
		t.Fatal("an ancestor and its descendant are related")
	}
	if permission.Related("a.1", []string{"a"}, "a.2", []string{"a"}) {
		t.Fatal("siblings are not related")
	}
}
