// Command fetch downloads the external test task packages named on the command
// line (all of them, when none is named) into backend/entry/packages, and
// checks every file against its package's manifest. Run it from
// backend/entry.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"entry/taskpack"
)

// packages is where the packages are, from backend/entry.
const packages = "packages"

func main() {
	names := os.Args[1:]
	if len(names) == 0 {
		entries, err := os.ReadDir(packages)
		if err != nil {
			fail(err)
		}
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join(packages, e.Name(), "package.json")); e.IsDir() && err == nil {
				names = append(names, e.Name())
			}
		}
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	for _, name := range names {
		dir := filepath.Join(packages, name)
		err := taskpack.Fetch(context.Background(), client, dir, func(path string) { fmt.Printf("%s: downloading %s\n", name, path) })
		if err == nil {
			err = taskpack.Verify(dir)
		}
		if err != nil {
			fail(err)
		}
		fmt.Printf("%s: complete\n", name)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
