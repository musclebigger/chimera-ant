package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"workspace"
)

// The test binary doubles as the command under test: with HELPER set it acts
// as the helper process instead of running tests.
func TestMain(m *testing.M) {
	switch os.Getenv("HELPER") {
	case "report":
		wd, _ := os.Getwd()
		in, _ := io.ReadAll(os.Stdin)
		fmt.Printf("%s|%s|%s", wd, os.Getenv("GREETING"), in)
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "lines":
		fmt.Println("one")
		fmt.Println("two")
		fmt.Print("tail-no-newline")
		os.Exit(0)
	case "fail":
		fmt.Fprint(os.Stderr, "something broke")
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func open(t *testing.T, mounts ...workspace.Mount) (string, workspace.Env) {
	t.Helper()
	root := t.TempDir()
	env, err := Workspace{Root: root}.Open(context.Background(), workspace.Setup{Mounts: mounts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { env.Close() })
	return root, env
}

func TestRunInRoot(t *testing.T) {
	root, env := open(t)
	out, err := env.Run(context.Background(), os.Args[0], nil,
		map[string]string{"HELPER": "report", "GREETING": "hi"}, []byte("input"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := root + "|hi|input"; string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestRunStreamsLines(t *testing.T) {
	_, env := open(t)
	var got []string
	out, err := env.Run(context.Background(), os.Args[0], nil,
		map[string]string{"HELPER": "lines"}, nil,
		func(line []byte) { got = append(got, string(line)) })
	if err != nil {
		t.Fatal(err)
	}
	// Every line is reported as it arrives, the final one without a newline.
	if want := []string{"one", "two", "tail-no-newline"}; !slices.Equal(got, want) {
		t.Fatalf("streamed %q, want %q", got, want)
	}
	// The complete output is still returned intact.
	if want := "one\ntwo\ntail-no-newline"; string(out) != want {
		t.Fatalf("output %q, want %q", out, want)
	}
}

func TestRunFailureCarriesStderr(t *testing.T) {
	_, env := open(t)
	_, err := env.Run(context.Background(), os.Args[0], nil, map[string]string{"HELPER": "fail"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "something broke") {
		t.Fatalf("err %v, want stderr in it", err)
	}
}

func TestRunCancelStopsCommand(t *testing.T) {
	_, env := open(t)
	cause := errors.New("stop now")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(200*time.Millisecond, func() { cancel(cause) })
	began := time.Now()
	_, err := env.Run(ctx, os.Args[0], nil, map[string]string{"HELPER": "sleep"}, nil, nil)
	if !errors.Is(err, cause) {
		t.Fatalf("err %v, want the cancellation cause", err)
	}
	if d := time.Since(began); d > 10*time.Second {
		t.Fatalf("cancellation took %v", d)
	}
}

func TestScratchFiles(t *testing.T) {
	_, env := open(t)
	if err := env.WriteFile("cfg/settings.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	data, err := env.ReadFile("cfg/settings.json")
	if err != nil || string(data) != "{}" {
		t.Fatalf("read %q, %v", data, err)
	}
	p := env.Path("cfg/settings.json")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("Path does not locate the file: %v", err)
	}
	if err := env.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Close left the scratch space behind")
	}
}

func TestWritableMountIsCreated(t *testing.T) {
	root, _ := open(t,
		workspace.Mount{Path: "src/auth"},
		workspace.Mount{Path: "docs", ReadOnly: true},
	)
	if info, err := os.Stat(filepath.Join(root, "src", "auth")); err != nil || !info.IsDir() {
		t.Fatalf("writable mount not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a read-only mount must not be created")
	}
}

func TestOpenRejectsEscapingMounts(t *testing.T) {
	for _, p := range []string{"../x", "/etc", `src\auth`} {
		_, err := Workspace{Root: t.TempDir()}.Open(context.Background(), workspace.Setup{Mounts: []workspace.Mount{{Path: p}}})
		if err == nil {
			t.Errorf("mount %q accepted", p)
		}
	}
	if _, err := (Workspace{Root: filepath.Join(t.TempDir(), "missing")}).Open(context.Background(), workspace.Setup{}); err == nil {
		t.Error("missing root accepted")
	}
}

func TestMountsInOtherTrees(t *testing.T) {
	root, data := t.TempDir(), t.TempDir()
	env, err := Workspace{Root: root, Trees: map[string]string{"data": data}}.Open(context.Background(), workspace.Setup{Mounts: []workspace.Mount{
		{Tree: "data", Path: "mine"},
		{Tree: "data", Path: "theirs", ReadOnly: true},
		{Path: "src"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	if info, err := os.Stat(filepath.Join(data, "mine")); err != nil || !info.IsDir() {
		t.Fatalf("writable mount in a tree not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "theirs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a read-only mount in a tree must not be created")
	}
	if _, err := os.Stat(filepath.Join(root, "mine")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a tree's mount landed in the workspace")
	}
	for _, tc := range []struct{ tree, path, want string }{
		{"data", "mine", filepath.Join(data, "mine")},
		{"data", ".", data},
		{"", "src", filepath.Join(root, "src")},
		{"elsewhere", "x", ""},
	} {
		if got := env.Locate(tc.tree, tc.path); got != tc.want {
			t.Errorf("Locate(%q, %q) = %q, want %q", tc.tree, tc.path, got, tc.want)
		}
	}
}

func TestOpenRejectsBadTrees(t *testing.T) {
	ws := Workspace{Root: t.TempDir(), Trees: map[string]string{"gone": filepath.Join(t.TempDir(), "missing")}}
	for _, m := range []workspace.Mount{{Tree: "unknown", Path: "x"}, {Tree: "gone", Path: "x"}} {
		if _, err := ws.Open(context.Background(), workspace.Setup{Mounts: []workspace.Mount{m}}); err == nil {
			t.Errorf("mount in tree %q accepted", m.Tree)
		}
	}
	// A tree no mount uses is not looked at.
	env, err := ws.Open(context.Background(), workspace.Setup{Mounts: []workspace.Mount{{Path: "src"}}})
	if err != nil {
		t.Fatalf("an unused missing tree failed Open: %v", err)
	}
	env.Close()
}

func TestHomeOutlastsTheRun(t *testing.T) {
	ws := Workspace{Root: t.TempDir(), Homes: t.TempDir()}
	open := func(home string) workspace.Env {
		t.Helper()
		env, err := ws.Open(context.Background(), workspace.Setup{Home: home})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	first := open("conv/a")
	if err := first.WriteFile("state/notes.txt", []byte("kept")); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(ws.Homes, "conv", "a", "state", "notes.txt"); first.Path("state/notes.txt") != want {
		t.Errorf("Path = %q, want %q", first.Path("state/notes.txt"), want)
	}

	again := open("conv/a")
	defer again.Close()
	if got, err := again.ReadFile("state/notes.txt"); err != nil || string(got) != "kept" {
		t.Fatalf("the home lost what the last run left: %q, %v", got, err)
	}
	other := open("conv/b")
	defer other.Close()
	if _, err := other.ReadFile("state/notes.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("another home shares the scratch space: %v", err)
	}
}

func TestOpenRejectsBadHomes(t *testing.T) {
	for _, tc := range []struct {
		ws   Workspace
		home string
	}{
		{Workspace{Root: t.TempDir()}, "a"},
		{Workspace{Root: t.TempDir(), Homes: t.TempDir()}, "."},
		{Workspace{Root: t.TempDir(), Homes: t.TempDir()}, "../a"},
		{Workspace{Root: t.TempDir(), Homes: t.TempDir()}, `a\b`},
	} {
		if env, err := tc.ws.Open(context.Background(), workspace.Setup{Home: tc.home}); err == nil {
			env.Close()
			t.Errorf("home %q accepted with Homes %q", tc.home, tc.ws.Homes)
		}
	}
}

func TestMergeEnv(t *testing.T) {
	got := mergeEnv([]string{"PATH=/bin", "Api_Key=old", "KEEP=1"}, map[string]string{"API_KEY": "new"})
	slices.Sort(got)
	if want := []string{"API_KEY=new", "KEEP=1", "PATH=/bin"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
