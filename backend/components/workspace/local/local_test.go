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
	env, err := Workspace{Root: root}.Open(context.Background(), mounts)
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
		_, err := Workspace{Root: t.TempDir()}.Open(context.Background(), []workspace.Mount{{Path: p}})
		if err == nil {
			t.Errorf("mount %q accepted", p)
		}
	}
	if _, err := (Workspace{Root: filepath.Join(t.TempDir(), "missing")}).Open(context.Background(), nil); err == nil {
		t.Error("missing root accepted")
	}
}

func TestMergeEnv(t *testing.T) {
	got := mergeEnv([]string{"PATH=/bin", "Api_Key=old", "KEEP=1"}, map[string]string{"API_KEY": "new"})
	slices.Sort(got)
	if want := []string{"API_KEY=new", "KEEP=1", "PATH=/bin"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
