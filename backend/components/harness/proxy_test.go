package harness_test

import (
	"errors"
	"testing"

	"harness"
)

func TestBypassProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "localhost,.internal")
	vars := map[string]string{}
	if err := harness.BypassProxy(vars, "https://ark.example.com:8443/api/v3"); err != nil {
		t.Fatal(err)
	}
	if want := "ark.example.com,localhost,.internal"; vars["NO_PROXY"] != want || vars["no_proxy"] != want {
		t.Fatalf("NO_PROXY %q, no_proxy %q; want %q", vars["NO_PROXY"], vars["no_proxy"], want)
	}

	t.Setenv("NO_PROXY", "")
	vars = map[string]string{}
	if err := harness.BypassProxy(vars, "https://ark.example.com"); err != nil || vars["NO_PROXY"] != "ark.example.com" {
		t.Fatalf("without a NO_PROXY of its own: %q, %v", vars["NO_PROXY"], err)
	}

	for _, bad := range []string{"", "not a url", "/v1"} {
		if err := harness.BypassProxy(map[string]string{}, bad); !errors.Is(err, harness.ErrPermanent) {
			t.Errorf("endpoint %q: %v, want a permanent failure", bad, err)
		}
	}
}
