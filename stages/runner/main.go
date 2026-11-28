// Command runner runs the published stage tests for every stage up to the
// one named in .beacon/stage, and prints a pass/fail table (also written to
// the GitHub Actions job summary when GITHUB_STEP_SUMMARY is set).
//
//	go run ./stages/runner
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type result struct{ stage, check, status, detail string }

func main() {
	raw, err := os.ReadFile(".beacon/stage")
	if err != nil {
		fmt.Fprintln(os.Stderr, "runner: run from the repo root; .beacon/stage not found:", err)
		os.Exit(2)
	}
	current := strings.TrimSpace(string(raw))

	dirs, _ := filepath.Glob("stages/s[0-9][0-9]_*")
	sort.Strings(dirs)

	var results []result
	failed := false
	for _, dir := range dirs {
		stage := filepath.Base(dir)
		if stage[:3] > current {
			continue
		}
		if setup := filepath.Join(dir, "setup.sh"); exists(setup) {
			out, err := exec.Command("bash", setup).CombinedOutput()
			if err != nil {
				failed = true
				results = append(results, result{stage, "setup.sh", "FAIL", tail(out, 15)})
				results = append(results, result{stage, "(tests)", "SKIP", "setup failed"})
				continue
			}
			results = append(results, result{stage, "setup.sh", "PASS", ""})
		}
		rs, ok := runTests(stage, "./"+dir+"/")
		results = append(results, rs...)
		failed = failed || !ok
	}

	report := render(current, results, failed)
	fmt.Print(report)
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(report)
			f.Close()
		}
	}
	if failed {
		os.Exit(1)
	}
}

// runTests runs `go test -json` for one stage and returns one row per test.
func runTests(stage, pkg string) ([]result, bool) {
	cmd := exec.Command("go", "test", "-json", "-count=1", "-timeout=10m", pkg)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()

	type event struct{ Action, Test, Output string }
	output := map[string]*strings.Builder{}
	var rows []result
	sc := bufio.NewScanner(&stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Test == "" || strings.Contains(e.Test, "/") {
			continue
		}
		if output[e.Test] == nil {
			output[e.Test] = &strings.Builder{}
		}
		switch e.Action {
		case "output":
			output[e.Test].WriteString(e.Output)
		case "pass", "fail", "skip":
			detail := ""
			if e.Action == "fail" {
				detail = tail([]byte(output[e.Test].String()), 6)
			}
			rows = append(rows, result{stage, e.Test, strings.ToUpper(e.Action), detail})
		}
	}
	if len(rows) == 0 && runErr != nil { // build error: no test events at all
		return []result{{stage, "(build)", "FAIL", tail(append(stdout.Bytes(), stderr.Bytes()...), 15)}}, false
	}
	return rows, runErr == nil
}

func render(current string, rs []result, failed bool) string {
	var b strings.Builder
	verdict := "✅ all checks passed"
	if failed {
		verdict = "❌ some checks failed"
	}
	fmt.Fprintf(&b, "## Beacon stage report: current stage `%s`, %s\n\n", current, verdict)
	b.WriteString("| Stage | Check | Result | Detail |\n|---|---|---|---|\n")
	icon := map[string]string{"PASS": "✅", "FAIL": "❌", "SKIP": "⏭️"}
	for _, r := range rs {
		d := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(r.detail), "|", "\\|"), "\n", "<br>")
		fmt.Fprintf(&b, "| %s | %s | %s %s | %s |\n", r.stage, r.check, icon[r.status], r.status, d)
	}
	b.WriteString("\n")
	return b.String()
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func tail(b []byte, n int) string {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
