package factory_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"factory"
	"harness"
	"permission"
)

const (
	read  = permission.Read
	write = permission.Write
)

// showMounts replies with the mounts its environment was opened with, as
// "ro:path" / "rw:path" separated by spaces, a path in a tree other than the
// workspace prefixed with "tree:".
var showMounts = fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
	var parts []string
	for _, m := range req.Env.(*fakeEnv).setup.Mounts {
		mode := "rw:"
		if m.ReadOnly {
			mode = "ro:"
		}
		if m.Tree != "" {
			mode += m.Tree + ":"
		}
		parts = append(parts, mode+m.Path)
	}
	return harness.Response{Output: []byte(strings.Join(parts, " "))}, nil
})

func TestRunGetsItsPolicyAsMounts(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "coder", showMounts)
	register(t, reg, "stranger", showMounts)
	u := build(t, factory.Assembly{Harnesses: reg, Policies: map[string]permission.Policy{
		"coder": {Files: permission.Grants{{Path: "src", Access: write}, {Path: ".", Access: read}}},
	}})
	if got := output(t, u, "coder"); got != "ro:. rw:src" {
		t.Fatalf("coder mounts %q", got)
	}
	if got := output(t, u, "stranger"); got != "" {
		t.Fatalf("an instance without a policy got mounts %q", got)
	}
}

// TestFilesAreThePolicysWorkspaceAccess: what an instance may access in the
// workspace, cleaned, and nothing of its warehouses.
func TestFilesAreThePolicysWorkspaceAccess(t *testing.T) {
	u := build(t, factory.Assembly{
		Harnesses:  harness.NewRegistry(),
		Warehouses: map[string]string{"coder": "mine"},
		Policies: map[string]permission.Policy{"coder": {
			Files:      permission.Grants{{Path: "./src/", Access: write}, {Path: "docs", Access: permission.None}},
			Warehouses: permission.Grants{{Path: "theirs", Access: write}},
		}},
	})
	if got, want := u.Files("coder"), (permission.Grants{{Path: "src", Access: write}}); !slices.Equal(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	if got := u.Files("stranger"); len(got) != 0 {
		t.Fatalf("an instance without a policy has files %v", got)
	}
}

func TestMalformedPolicyFailsBuild(t *testing.T) {
	_, err := factory.Build(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Policies:  map[string]permission.Policy{"x": {Files: permission.Grants{{Path: "../etc", Access: read}}}},
	})
	if err == nil {
		t.Fatal("a policy reaching outside the workspace was accepted")
	}
}
