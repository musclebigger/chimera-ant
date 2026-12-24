package taskpack_test

import (
	"context"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// privateBytes is the memory the process has of its own, as Windows counts
// it: the Go heap and SQLite's alike.
func privateBytes() uint64 {
	var counters struct {
		cb                                                 uint32
		pageFaultCount                                     uint32
		peakWorkingSetSize, workingSetSize                 uintptr
		quotaPeakPagedPoolUsage, quotaPagedPoolUsage       uintptr
		quotaPeakNonPagedPoolUsage, quotaNonPagedPoolUsage uintptr
		pagefileUsage, peakPagefileUsage                   uintptr
	}
	counters.cb = uint32(unsafe.Sizeof(counters))
	process, _ := syscall.GetCurrentProcess()
	syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(uintptr(process), uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
	return uint64(counters.pagefileUsage)
}

// TestAQueryKeepsItsRowsOutOfMemory: what a query keeps of its rows while it
// runs, here 300 MB to sort, to make whole and to tell apart, goes to
// temporary files, not to the server's memory.
func TestAQueryKeepsItsRowsOutOfMemory(t *testing.T) {
	dir := fixture(t, 3, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 120, "max_rows": 5, "max_result_bytes": 2000, "max_queries": 100}
	})
	env := open(t, dir, everyFixtureSource)
	const rows = "WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 300000) "
	for _, sql := range []string{
		rows + "SELECT x, hex(randomblob(500)) AS h FROM n ORDER BY h",
		rows + ", m AS MATERIALIZED (SELECT x, hex(randomblob(500)) AS h FROM n) SELECT count(*), max(h) FROM m",
		rows + "SELECT count(DISTINCT x || hex(randomblob(500))) FROM n",
	} {
		before := privateBytes()
		most := before
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, err := env.Query(context.Background(), sql); err != nil { // not t.Fatal: not the test's goroutine
				t.Error(err)
			}
		}()
	watch:
		for {
			select {
			case <-done:
				break watch
			case <-time.After(10 * time.Millisecond):
				most = max(most, privateBytes())
			}
		}
		if grew := (most - before) >> 20; grew > 200 {
			t.Errorf("%.120s: the process grew by %d MiB", sql[len(rows):], grew)
		}
	}
}
