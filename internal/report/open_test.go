package report

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// helperEnv tells this test binary, run again as a child, to stand in for
// a system opener: no test runs the real one, which would start a browser.
const helperEnv = "CSAW_REPORT_TEST_OPENER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "opens":
		os.Exit(0)
	case "fails":
		os.Exit(3)
	case "stays":
		// Long next to the wait in the test, short enough to be gone
		// soon after it.
		time.Sleep(4 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestStartReportsAnOpenerThatFailsAndDoesNotWaitForOneThatStays(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(helperEnv, "opens")
	if err := start(self, nil, 30*time.Second); err != nil {
		t.Errorf("an opener that ends well: %v", err)
	}

	t.Setenv(helperEnv, "fails")
	if err := start(self, nil, 30*time.Second); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("an opener that fails: %v, want its exit status", err)
	}

	// One that is still running is taken to be the browser, and left.
	t.Setenv(helperEnv, "stays")
	began := time.Now()
	if err := start(self, nil, 150*time.Millisecond); err != nil {
		t.Errorf("an opener that stays: %v", err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("start waited %v for a program that stays", took)
	}

	t.Setenv(helperEnv, "")
	missing := filepath.Join(t.TempDir(), "no-such-opener")
	if err := start(missing, nil, time.Second); err == nil || !strings.Contains(err.Error(), "run "+missing) {
		t.Errorf("an opener that is not there: %v", err)
	}
}

func TestOpenerCommand(t *testing.T) {
	// A path with a space, an ampersand and a quote in it: one argument,
	// as it is, to a program that no shell stands in front of.
	path := `/tmp/my reports/a&b "c".html`
	cases := []struct {
		goos string
		name string
		args []string
	}{
		{"darwin", "open", []string{path}},
		{"linux", "xdg-open", []string{path}},
		{"freebsd", "xdg-open", []string{path}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", path}},
	}
	for _, tc := range cases {
		name, args, err := OpenerCommand(tc.goos, path)
		if err != nil || name != tc.name || !reflect.DeepEqual(args, tc.args) {
			t.Errorf("OpenerCommand(%s) = %q %q, %v; want %q %q", tc.goos, name, args, err, tc.name, tc.args)
		}
	}
	if name, args, err := OpenerCommand("plan9", path); err == nil || name != "" || args != nil {
		t.Errorf("OpenerCommand(plan9) = %q %q, %v; want an error", name, args, err)
	}
	// This system is one csaw knows how to open a file on.
	if _, _, err := OpenerCommand(runtime.GOOS, path); err != nil {
		t.Errorf("OpenerCommand(%s): %v", runtime.GOOS, err)
	}
}
