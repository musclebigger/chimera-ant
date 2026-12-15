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

func TestCheckContact(t *testing.T) {
	p := permission.Policy{Contacts: []string{"worker"}}
	if err := p.CheckContact("worker"); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckContact("boss"); !errors.Is(err, permission.ErrDenied) {
		t.Fatalf("contacting an agent not listed: %v, want ErrDenied", err)
	}
	if err := (permission.Policy{}).CheckContact("worker"); !errors.Is(err, permission.ErrDenied) {
		t.Fatal("an empty policy may contact")
	}
}
