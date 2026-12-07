package docs

import (
	"os/exec"
	"strings"
	"testing"
)

// SECURITY.md says csaw opens no network connection of its own: the only
// traffic is the git it runs. This keeps that true by construction. The
// csaw binary may not link an HTTP client or TLS, whether through csaw's
// own code or through a dependency, so there is nothing in it that could
// make such a connection. Adding one fails this test, and the promise has
// to be rewritten before the test is.
func TestTheBinaryHasNoHTTPOrTLSClient(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go tool is not on PATH")
	}
	cmd := exec.Command(goTool, "list", "-deps", "./cmd/csaw")
	cmd.Dir = repoRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("go list -deps: %v", err)
	}
	linked := map[string]bool{}
	for _, pkg := range strings.Fields(string(out)) {
		linked[pkg] = true
	}
	if !linked["os"] {
		t.Fatalf("go list -deps did not list the binary's packages:\n%s", out)
	}
	for _, pkg := range []string{"net/http", "crypto/tls", "net/rpc", "net/smtp"} {
		if linked[pkg] {
			t.Errorf("the csaw binary links %s. SECURITY.md says csaw opens no network connection of its own", pkg)
		}
	}
}
