package factory_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"factory"
	"harness"
	"orchestrator"
	"permission"
)

const wh = factory.WarehouseTree

// showDirs replies with the directories outside its working directory it was
// given, as "ro:path" / "rw:path" separated by spaces.
var showDirs = fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
	var parts []string
	for _, d := range req.Dirs {
		mode := "ro:"
		if d.Write {
			mode = "rw:"
		}
		parts = append(parts, mode+d.Path)
	}
	return harness.Response{Output: []byte(strings.Join(parts, " "))}, nil
})

func TestOwnWarehouseAndGrantedOnes(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "mounts", showMounts)
	register(t, reg, "dirs", showDirs)
	register(t, reg, "prompt", showPrompt)
	policy := permission.Policy{
		Files:      permission.Grants{{Path: "src", Access: write}},
		Warehouses: permission.Grants{{Path: "theirs", Access: read}},
	}
	e := assemble(t, factory.Assembly{
		Workspace:  fakeWorkspace{},
		Harnesses:  reg,
		Warehouses: map[string]string{"mounts": "mine", "dirs": "mine", "prompt": "mine"},
		Policies:   map[string]permission.Policy{"mounts": policy, "dirs": policy, "prompt": policy},
	})
	if got, want := output(t, e, "mounts"), "rw:src rw:"+wh+":mine ro:"+wh+":theirs"; got != want {
		t.Fatalf("mounts %q, want %q", got, want)
	}
	// The harness learns where the warehouses are, as the environment locates
	// them, so that it can let its agent reach them.
	if got, want := output(t, e, "dirs"), "rw:/"+wh+"/mine ro:/"+wh+"/theirs"; got != want {
		t.Fatalf("dirs %q, want %q", got, want)
	}
	// The agent learns it too, and which warehouse is its own.
	guide := output(t, e, "prompt")
	for _, want := range []string{
		`/` + wh + `/mine — your own warehouse "mine", read-write`,
		`/` + wh + `/theirs — warehouse "theirs", read-only`,
		"README.md",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, guide)
		}
	}
}

func TestWarehouseGuideFollowsBoundPrompt(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "agent", showPrompt)
	e := assemble(t, factory.Assembly{
		Workspace:  fakeWorkspace{},
		Harnesses:  reg,
		Prompts:    library(t, map[string]string{"role.md": "You write."}),
		Bind:       map[string][]string{"agent": {"role"}},
		Warehouses: map[string]string{"agent": "mine"},
	})
	if got := output(t, e, "agent"); !strings.HasPrefix(got, "You write.\n\n# Warehouses\n") {
		t.Fatalf("system prompt %q: want the bound prompt, then the warehouse guide", got)
	}
}

func TestDelegateKeepsItsOwnWarehouseButGrantedOnesAreNarrowed(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "boss", delegateTo("worker"))
	register(t, reg, "worker", showMounts)
	e := assemble(t, factory.Assembly{
		Workspace:  fakeWorkspace{},
		Harnesses:  reg,
		Warehouses: map[string]string{"boss": "boss-wh", "worker": "worker-wh"},
		Policies: map[string]permission.Policy{
			// The boss may not see the worker's warehouse, nor "secret".
			"boss": {DelegateTo: []string{"worker"}, Warehouses: permission.Grants{{Path: "shared", Access: read}}},
			"worker": {Warehouses: permission.Grants{
				{Path: "shared", Access: write}, // the boss only reads it: read
				{Path: "secret", Access: read},  // the boss lacks it: gone
				{Path: "boss-wh", Access: read}, // the boss owns it: kept
			}},
		},
	}, orchestrator.WithConcurrency(2))
	want := fmt.Sprintf("ro:%[1]s:boss-wh ro:%[1]s:shared rw:%[1]s:worker-wh", wh)
	if got := output(t, e, "boss"); got != want {
		t.Fatalf("worker mounts %q, want %q", got, want)
	}
}

func TestWarehouseWritersDoNotWait(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	reg := harness.NewRegistry()
	register(t, reg, "holder", fn(func(context.Context, harness.Request) (harness.Response, error) {
		close(started)
		<-release
		return harness.Response{}, nil
	}))
	register(t, reg, "writer", showMounts)
	e := assemble(t, factory.Assembly{
		Workspace:  fakeWorkspace{},
		Harnesses:  reg,
		Warehouses: map[string]string{"holder": "busy"},
		Policies:   map[string]permission.Policy{"writer": {Warehouses: permission.Grants{{Path: "busy", Access: write}}}},
	}, orchestrator.WithConcurrency(2))
	if _, err := e.Submit(factory.Assign(orchestrator.Task{ID: "holder"}, "holder")); err != nil {
		t.Fatal(err)
	}
	<-started
	defer close(release)
	if got := output(t, e, "writer"); got != "rw:"+wh+":busy" {
		t.Fatalf("writer mounts %q", got)
	}
}

func TestMalformedWarehousesFailNew(t *testing.T) {
	for name, a := range map[string]factory.Assembly{
		"nested name":   {Warehouses: map[string]string{"x": "a/b"}},
		"parent name":   {Warehouses: map[string]string{"x": ".."}},
		"empty name":    {Warehouses: map[string]string{"x": ""}},
		"every one":     {Policies: map[string]permission.Policy{"x": {Warehouses: permission.Grants{{Path: ".", Access: read}}}}},
		"escaping path": {Policies: map[string]permission.Policy{"x": {Warehouses: permission.Grants{{Path: "../x", Access: read}}}}},
	} {
		a.Workspace, a.Harnesses = fakeWorkspace{}, harness.NewRegistry()
		if _, err := factory.New(a); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
