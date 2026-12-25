// Command fetch downloads the files of the external test task packages in
// the datasets named on the command line (all of them, when none is named)
// in backend/entry/packages, and checks every file against its package's
// metadata. A dataset is a directory of packages, each a Harbor task; a file
// is downloaded once, into packages/.cache, and linked from there into every
// package that has it. Run it from backend/entry.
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

const (
	// packages is where the datasets are, from backend/entry.
	packages = "packages"
	// cache is where each file is downloaded once.
	cache = "packages/.cache"
)

func main() {
	datasets := os.Args[1:]
	if len(datasets) == 0 {
		entries, err := os.ReadDir(packages)
		if err != nil {
			fail(err)
		}
		for _, e := range entries {
			if e.IsDir() && e.Name() != filepath.Base(cache) {
				datasets = append(datasets, e.Name())
			}
		}
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	for _, dataset := range datasets {
		tasks, err := filepath.Glob(filepath.Join(packages, dataset, "*", "task.toml"))
		if err != nil {
			fail(err)
		}
		if len(tasks) == 0 {
			fail(fmt.Errorf("%s: no task in %s", dataset, filepath.Join(packages, dataset)))
		}
		for _, config := range tasks {
			dir := filepath.Dir(config)
			name := dataset + "/" + filepath.Base(dir)
			err := taskpack.Fetch(context.Background(), client, dir, cache, func(path string) { fmt.Printf("%s: downloading %s\n", name, path) })
			if err == nil {
				err = taskpack.Verify(dir)
			}
			if err != nil {
				fail(err)
			}
			fmt.Printf("%s: complete\n", name)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
