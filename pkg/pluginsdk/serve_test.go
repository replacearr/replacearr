package pluginsdk

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestServeProcessModes(t *testing.T) {
	switch os.Getenv("REPLACEARR_TEST_SERVE") {
	case "manifest":
		os.Args = []string{"plugin", "--manifest"}
		Serve(&stubPlugin{})
		return
	case "manifest-short":
		os.Args = []string{"plugin", "-manifest"}
		Serve(&stubPlugin{})
		return
	case "eof":
		os.Args = []string{"plugin", "ignored"}
		Serve(&stubPlugin{})
		return
	case "stdin-err":
		f, err := os.Open("/")
		if err != nil {
			os.Exit(2)
		}
		os.Stdin = f
		os.Args = []string{"plugin"}
		Serve(&stubPlugin{})
		os.Exit(2)
	}

	run := func(mode string, stdin string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestServeProcessModes$", "-test.count=1")
		cmd.Env = append(os.Environ(), "REPLACEARR_TEST_SERVE="+mode)
		if stdin != "" || mode == "eof" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		return cmd.CombinedOutput()
	}

	out, err := run("manifest", "")
	if err != nil {
		t.Fatalf("manifest: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `"id": "stub-plugin"`) {
		t.Fatalf("manifest output: %s", out)
	}

	out, err = run("manifest-short", "")
	if err != nil {
		t.Fatalf("short manifest: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `"stub-plugin"`) {
		t.Fatalf("short manifest output: %s", out)
	}

	out, err = run("eof", "")
	if err != nil {
		t.Fatalf("eof: %v\n%s", err, out)
	}

	out, err = run("stdin-err", "")
	if err == nil {
		t.Fatalf("expected serve to exit on stdin error, output: %s", out)
	}
	if !strings.Contains(string(out), "plugin rpc loop exited") {
		t.Fatalf("stdin error output: %s", out)
	}
}
