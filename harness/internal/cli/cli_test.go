package cli

import (
	"slices"
	"testing"
)

func TestMergeEnv(t *testing.T) {
	got := MergeEnv([]string{"PATH=/bin", "Api_Key=old", "KEEP=1"}, map[string]string{"API_KEY": "new"})
	slices.Sort(got)
	want := []string{"API_KEY=new", "KEEP=1", "PATH=/bin"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
