package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanDropsPlan9AndKeepsTheRest(t *testing.T) {
	got, err := Plan("plan9/386\nlinux/amd64\nandroid/arm64\nplan9/amd64\njs/wasm\n")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range got {
		names = append(names, x.Target)
	}
	if strings.Join(names, " ") != "android/arm64 js/wasm linux/amd64" {
		t.Fatalf("targets = %v", names)
	}
	if got[2].GOOS != "linux" || got[2].GOARCH != "amd64" {
		t.Fatalf("%+v", got[2])
	}
	for _, bad := range []string{"", "plan9/386", "linux", "/amd64", "linux/"} {
		if _, err := Plan(bad); err == nil {
			t.Errorf("Plan(%q) accepted", bad)
		}
	}
}

// The union of the matrix's targets and tag sets is exactly what the old
// serial loop covered: every `go tool dist list` pair but plan9, times both
// tag sets. The real toolchain's list is used.
func TestMatrixCoversTheOldLoop(t *testing.T) {
	var out, log bytes.Buffer
	if err := run(&out, &log); err != nil {
		t.Fatal(err)
	}
	line, ok := strings.CutPrefix(strings.TrimSpace(out.String()), "matrix=")
	if !ok {
		t.Fatalf("output %q", out.String())
	}
	var m struct{ Include []Target }
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, x := range m.Include {
		// What the job runs: the flags the matrix entry carries.
		for _, flag := range strings.Fields(x.TagFlags) {
			have[x.Target+" ["+strings.TrimPrefix(flag, "-tags=")+"]"] = true
		}
	}
	want := map[string]bool{}
	list, err := distList()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(list) { // the old loop: grep -v '^plan9/'
		if !strings.HasPrefix(f, "plan9/") {
			for _, tags := range []string{"", "rbgo_core"} {
				want[f+" ["+tags+"]"] = true
			}
		}
	}
	if len(have) != len(want) || len(want) < 80 {
		t.Fatalf("matrix covers %d pairs, the old loop %d", len(have), len(want))
	}
	for k := range want {
		if !have[k] {
			t.Errorf("matrix misses %s", k)
		}
	}
	if got := strings.Count(log.String(), "\n"); got != len(want) {
		t.Errorf("logged %d pairs, want %d", got, len(want))
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestRunFailures(t *testing.T) {
	saved := distList
	defer func() { distList = saved }()
	// A failing go tool dist list fails run even when it printed a valid list.
	distList = func() (string, error) { return "linux/amd64", errors.New("no go") }
	if err := run(&bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Error("run ignored a failing go tool dist list")
	}
	distList = func() (string, error) { return "linux", nil }
	if err := run(&bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Error("run accepted a malformed list")
	}
	distList = func() (string, error) { return "linux/amd64", nil }
	if err := run(failWriter{}, &bytes.Buffer{}); err == nil {
		t.Error("run ignored a failing writer")
	}
}

func TestMain_(t *testing.T) {
	code := 0
	var msg bytes.Buffer
	exit = func(c int) { code = c }
	stderr = &msg
	defer func() { exit, stderr = os.Exit, os.Stderr }()
	// GITHUB_OUTPUT: the matrix is appended to the file.
	f := filepath.Join(t.TempDir(), "out")
	t.Setenv("GITHUB_OUTPUT", f)
	main()
	b, err := os.ReadFile(f)
	if err != nil || !strings.HasPrefix(string(b), "matrix=") || code != 0 {
		t.Fatalf("output %q, err %v, code %d", b, err, code)
	}
	// An unwritable GITHUB_OUTPUT exits 1.
	t.Setenv("GITHUB_OUTPUT", filepath.Join(t.TempDir(), "missing", "out"))
	main()
	if code != 1 || !strings.HasPrefix(msg.String(), "crossplan: output: ") || strings.Count(msg.String(), "\n") != 1 {
		t.Fatalf("code %d, stderr %q", code, &msg)
	}
	msg.Reset()
	// Without it the matrix goes to stdout; a failing plan exits 1.
	t.Setenv("GITHUB_OUTPUT", "")
	code = 0
	saved := distList
	defer func() { distList = saved }()
	distList = func() (string, error) { return "", errors.New("no go") }
	main()
	if code != 1 || !strings.HasPrefix(msg.String(), "crossplan: plan: ") {
		t.Fatalf("code %d, stderr %q", code, &msg)
	}
}
