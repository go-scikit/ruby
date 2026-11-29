// Command crossplan prints the GitHub Actions matrix of the cross-compile lane:
// every GOOS/GOARCH pair of `go tool dist list` but plan9, which rbgo does not
// build for (go-embedded-ruby/ruby#832). Deriving the list from the toolchain
// means a new Go port is vetted from the day it appears, never silently
// skipped. Each target is vetted with every tag set in Tags, in its own job.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// Tags are the build-tag sets every target is vetted with: rbgo's default
// build and its rbgo_core build.
var Tags = []string{"", "rbgo_core"}

// Skipped are the GOOS values rbgo does not build for.
var Skipped = []string{"plan9"}

// Target is one matrix entry.
type Target struct {
	Target string `json:"target"`
	GOOS   string `json:"goos"`
	GOARCH string `json:"goarch"`
	// TagFlags are the go flags the job runs the target with, one per tag
	// set, space separated: "-tags= -tags=rbgo_core". The job loops over them,
	// so the plan, not the YAML, says what is vetted.
	TagFlags string `json:"tagflags"`
}

// Plan turns the output of `go tool dist list` into the sorted targets.
func Plan(distList string) ([]Target, error) {
	var out []Target
	for _, line := range strings.Fields(distList) {
		goos, goarch, ok := strings.Cut(line, "/")
		if !ok || goos == "" || goarch == "" {
			return nil, fmt.Errorf("malformed target %q in go tool dist list", line)
		}
		skip := false
		for _, s := range Skipped {
			skip = skip || goos == s
		}
		if !skip {
			flags := make([]string, len(Tags))
			for i, tags := range Tags {
				flags[i] = "-tags=" + tags
			}
			out = append(out, Target{line, goos, goarch, strings.Join(flags, " ")})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("go tool dist list gave no target")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out, nil
}

// distList is `go tool dist list`; a seam for tests.
var distList = func() (string, error) {
	b, err := exec.Command("go", "tool", "dist", "list").Output()
	return string(b), err
}

// run writes the matrix as a `matrix=` line, then the flat list of
// target+tags pairs the jobs will run, one per line, to log.
func run(w, log io.Writer) error {
	list, err := distList()
	if err != nil {
		return err
	}
	targets, err := Plan(list)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(struct { // plain strings: Marshal cannot fail
		Include []Target `json:"include"`
	}{targets})
	for _, t := range targets {
		for _, tags := range Tags {
			fmt.Fprintf(log, "%s [%s]\n", t.Target, tags)
		}
	}
	_, err = fmt.Fprintf(w, "matrix=%s\n", b)
	return err
}

// exit is os.Exit, a seam for tests.
var exit = os.Exit

// stderr is where main reports a failure; a seam for tests.
var stderr io.Writer = os.Stderr

func main() {
	out, log := io.Writer(os.Stdout), stderr
	if p := os.Getenv("GITHUB_OUTPUT"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			fmt.Fprintln(stderr, "crossplan: output:", err)
			exit(1)
			return
		}
		defer f.Close()
		out, log = f, os.Stdout
	}
	if err := run(out, log); err != nil {
		fmt.Fprintln(stderr, "crossplan: plan:", err)
		exit(1)
	}
}
