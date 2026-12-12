package harness

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// BypassProxy makes the commands a harness runs with vars reach endpoint, a
// URL, directly instead of through the proxy their environment names in
// HTTP_PROXY or HTTPS_PROXY: it adds the endpoint's host to NO_PROXY, keeping
// the hosts this process's NO_PROXY already lists. It sets no_proxy too, for
// programs that read only the lower-case name. It fails, permanently, for an
// endpoint without a host.
func BypassProxy(vars map[string]string, endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("harness: endpoint %q has no host to reach directly: %w", endpoint, ErrPermanent)
	}
	hosts := []string{u.Hostname()}
	if listed := cmp.Or(os.Getenv("NO_PROXY"), os.Getenv("no_proxy")); listed != "" {
		hosts = append(hosts, listed)
	}
	vars["NO_PROXY"] = strings.Join(hosts, ",")
	vars["no_proxy"] = vars["NO_PROXY"]
	return nil
}
