// Stage s03: Quality. Black-box checks of your cleaner (cmd/clean), PII
// redaction, quality gate (cmd/qualitygate) and committed intent labels, after
// setup.sh has run `go run ./cmd/clean`. See README.md for the contract.
package s03

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/parquet-go/parquet-go"
)

const (
	sourceKey = "fiqa/corpus.parquet"
	cleanKey  = "clean/corpus.parquet"
	// FiQA docs whose text is empty after trimming (checked 2026-11-29).
	sourceEmpty = 38
)

var placeholders = []string{"EMAIL", "PHONE", "SSN", "CARD"}

var allowedIntents = []string{"invest", "retirement", "tax", "debt", "banking", "insurance", "business", "other"}

var gateRules = []string{`RowCount > 0`, `IsComplete "doc_id"`, `IsUnique "doc_id"`, `IsComplete "text"`, `ColumnLength "text" <= 100000`}

type report struct {
	RowsIn           *int           `json:"rows_in"`
	RowsOut          *int           `json:"rows_out"`
	DroppedEmpty     *int           `json:"dropped_empty"`
	DroppedDuplicate *int           `json:"dropped_duplicate"`
	Redactions       map[string]int `json:"redactions"`
}

type doc struct {
	DocID string `parquet:"doc_id"`
	Title string `parquet:"title"`
	Text  string `parquet:"text"`
}

func TestCleanReport(t *testing.T) {
	r := readReport(t, "clean/corpus.report.json")
	_, src := check.ParquetS3(t, sourceKey, "doc_id", "title", "text")
	kept := expectedKept(src)
	if *r.RowsIn != len(src["doc_id"]) {
		t.Errorf("rows_in = %d, want %d", *r.RowsIn, len(src["doc_id"]))
	}
	if *r.DroppedEmpty != sourceEmpty {
		t.Errorf("dropped_empty = %d, want %d", *r.DroppedEmpty, sourceEmpty)
	}
	if *r.RowsOut != len(kept) {
		t.Errorf("rows_out = %d, want %d (the number of distinct non-empty trimmed texts)", *r.RowsOut, len(kept))
	}
	if *r.RowsIn != *r.RowsOut+*r.DroppedEmpty+*r.DroppedDuplicate {
		t.Errorf("rows_in (%d) != rows_out (%d) + dropped_empty (%d) + dropped_duplicate (%d)", *r.RowsIn, *r.RowsOut, *r.DroppedEmpty, *r.DroppedDuplicate)
	}
}

func TestCleanCorpus(t *testing.T) {
	_, src := check.ParquetS3(t, sourceKey, "doc_id", "title", "text")
	body := check.GetS3(t, cleanKey)
	wantStrings(t, cleanKey, body, "doc_id", "title", "text")
	_, out := check.Parquet(t, cleanKey, body, "doc_id", "title", "text")
	kept := expectedKept(src)
	srcTitle, srcText := map[string]string{}, map[string]string{}
	for i, id := range src["doc_id"] {
		srcTitle[id], srcText[id] = src["title"][i], src["text"][i]
	}
	if len(out["doc_id"]) != len(kept) {
		t.Fatalf("%s has %d rows, want %d", cleanKey, len(out["doc_id"]), len(kept))
	}
	seen := map[string]bool{}
	for i, id := range out["doc_id"] {
		if !kept[id] {
			t.Fatalf("doc_id %q should have been dropped: empty text, or a later copy of a duplicate text (keep the first in input order)", id)
		}
		if seen[id] {
			t.Fatalf("doc_id %q appears twice", id)
		}
		seen[id] = true
		if strings.TrimSpace(out["text"][i]) == "" {
			t.Fatalf("doc_id %q has empty text", id)
		}
		if out["title"][i] != srcTitle[id] {
			t.Fatalf("doc_id %q: title changed from %q to %q: only text is redacted", id, srcTitle[id], out["title"][i])
		}
	}
	// Every redaction leaves exactly one placeholder, so the report must add up.
	r := readReport(t, "clean/corpus.report.json")
	for _, p := range placeholders {
		before, after := 0, 0
		for id := range kept {
			before += strings.Count(srcText[id], "["+p+"]")
		}
		for _, s := range out["text"] {
			after += strings.Count(s, "["+p+"]")
		}
		if after-before != r.Redactions[p] {
			t.Errorf("report says %d %s redactions, but the output has %d new [%s] placeholders", r.Redactions[p], p, after-before, p)
		}
	}
}

func TestPIIRedaction(t *testing.T) {
	type piiCase struct {
		DocID   string   `json:"doc_id"`
		Title   string   `json:"title"`
		Text    string   `json:"text"`
		Absent  []string `json:"absent"`
		Present []string `json:"present"`
	}
	var cases []piiCase
	readJSONL(t, "testdata/pii.jsonl", func(line []byte) error {
		var c piiCase
		err := json.Unmarshal(line, &c)
		cases = append(cases, c)
		return err
	})
	var rows []doc
	for _, c := range cases {
		rows = append(rows, doc{c.DocID, c.Title, c.Text})
	}
	bin := build(t, "./cmd/clean")
	putParquet(t, "fixtures/s03/pii.parquet", rows)
	if _, stderr, code := run(t, 2*time.Minute, bin, "-in", "s3://beacon-data/fixtures/s03/pii.parquet", "-out", "s3://beacon-data/fixtures/s03/pii.clean.parquet"); code != 0 {
		t.Fatalf("cmd/clean on the PII fixture exited %d:\n%s", code, stderr)
	}
	_, out := check.ParquetS3(t, "fixtures/s03/pii.clean.parquet", "doc_id", "text")
	got := map[string]string{}
	for i, id := range out["doc_id"] {
		got[id] = out["text"][i]
	}
	for _, c := range cases {
		text, ok := got[c.DocID]
		if !ok {
			t.Errorf("%s: row missing from the output", c.DocID)
			continue
		}
		for _, a := range c.Absent {
			if strings.Contains(text, a) {
				t.Errorf("%s: %q should be redacted, output is %q", c.DocID, a, text)
			}
		}
		for _, p := range c.Present {
			if !strings.Contains(text, p) {
				t.Errorf("%s: %q should remain, output is %q", c.DocID, p, text)
			}
		}
	}
	r := readReport(t, "fixtures/s03/pii.clean.report.json")
	if *r.RowsIn != len(rows) || *r.RowsOut != len(rows) {
		t.Errorf("fixture report: rows_in=%d rows_out=%d, want %d and %d (no empty or duplicate rows in it)", *r.RowsIn, *r.RowsOut, len(rows), len(rows))
	}
	for _, p := range placeholders {
		n := 0
		for _, s := range got {
			n += strings.Count(s, "["+p+"]")
		}
		if n != r.Redactions[p] {
			t.Errorf("fixture report says %d %s redactions, output has %d [%s] placeholders", r.Redactions[p], p, n, p)
		}
	}
}

func TestQualityGateCleanCorpus(t *testing.T) {
	bin := build(t, "./cmd/qualitygate")
	failed := gate(t, bin, cleanKey, 0)
	if len(failed) > 0 {
		t.Fatalf("%s failed rules %v, want all passed", cleanKey, failed)
	}
}

func TestQualityGateGoodFixture(t *testing.T) {
	bin := build(t, "./cmd/qualitygate")
	putParquet(t, "fixtures/s03/dq_good.parquet", []doc{
		{"g1", "", "Is a Roth IRA worth it?"},
		{"g2", "Title", "How are dividends taxed?"},
		{"g3", "", strings.Repeat("x", 100000)},
	})
	if failed := gate(t, bin, "fixtures/s03/dq_good.parquet", 0); len(failed) > 0 {
		t.Fatalf("good fixture failed rules %v, want all passed", failed)
	}
}

func TestQualityGateBadFixture(t *testing.T) {
	bin := build(t, "./cmd/qualitygate")
	putParquet(t, "fixtures/s03/dq_bad.parquet", []doc{
		{"b1", "", "A normal row."},
		{"b1", "", "Same id as the row above."},
		{"", "", "This row has no id."},
		{"b3", "", "   "},
		{"b4", "", strings.Repeat("y", 100001)},
	})
	failed := gate(t, bin, "fixtures/s03/dq_bad.parquet", 1)
	want := []string{`IsComplete "doc_id"`, `IsUnique "doc_id"`, `IsComplete "text"`, `ColumnLength "text" <= 100000`}
	slices.Sort(want)
	if !slices.Equal(failed, want) {
		t.Fatalf("bad fixture: failed rules %q, want exactly %q", failed, want)
	}
}

func TestIntentLabels(t *testing.T) {
	path := filepath.Join(check.RepoRoot(t), "labels", "intents.jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("labels/intents.jsonl: %v (export your Label Studio labels and commit them; see the brief)", err)
	}
	_, q := check.ParquetS3(t, "fiqa/queries.parquet", "query_id")
	queries := map[string]bool{}
	for _, id := range q["query_id"] {
		queries[id] = true
	}
	counts := map[string]int{}
	seen := map[string]bool{}
	readJSONL(t, path, func(line []byte) error {
		var l struct {
			QueryID string `json:"query_id"`
			Intent  string `json:"intent"`
		}
		if err := json.Unmarshal(line, &l); err != nil {
			return err
		}
		if !queries[l.QueryID] {
			return fmt.Errorf("query_id %q is not in fiqa/queries.parquet", l.QueryID)
		}
		if seen[l.QueryID] {
			return fmt.Errorf("query_id %q is labelled twice", l.QueryID)
		}
		if !slices.Contains(allowedIntents, l.Intent) {
			return fmt.Errorf("query_id %q: intent %q is not one of %v", l.QueryID, l.Intent, allowedIntents)
		}
		seen[l.QueryID] = true
		counts[l.Intent]++
		return nil
	})
	t.Logf("%d labels: %v", len(seen), counts)
	if len(seen) < 150 {
		t.Errorf("%d labelled queries, want at least 150", len(seen))
	}
	if len(counts) < 5 {
		t.Errorf("%d distinct intents used, want at least 5", len(counts))
	}
	for intent, n := range counts {
		if float64(n) > 0.6*float64(len(seen)) {
			t.Errorf("intent %q has %d of %d labels (> 60%%): sample queries more widely", intent, n, len(seen))
		}
	}
}

// expectedKept returns the doc_ids the cleaner must keep: non-empty trimmed
// text, first occurrence of each trimmed text in input order.
func expectedKept(src map[string][]string) map[string]bool {
	kept, texts := map[string]bool{}, map[string]bool{}
	for i, id := range src["doc_id"] {
		s := strings.TrimSpace(src["text"][i])
		if s == "" || texts[s] {
			continue
		}
		texts[s] = true
		kept[id] = true
	}
	return kept
}

// gate runs the quality gate on s3://beacon-data/<key>, checks the exit code
// and output shape, and returns the sorted names of the required rules that failed.
func gate(t *testing.T, bin, key string, wantCode int) []string {
	t.Helper()
	stdout, stderr, code := run(t, 2*time.Minute, bin, "-in", "s3://beacon-data/"+key)
	var res struct {
		Passed *bool `json:"passed"`
		Rules  []struct {
			Name   string `json:"name"`
			Passed bool   `json:"passed"`
			Detail string `json:"detail"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || res.Passed == nil {
		t.Fatalf("qualitygate on %s: stdout is not the contract JSON (exit %d): %v\nstdout: %s\nstderr: %s", key, code, err, stdout, stderr)
	}
	if code != wantCode {
		t.Fatalf("qualitygate on %s exited %d, want %d\nstdout: %s", key, code, wantCode, stdout)
	}
	if *res.Passed != (wantCode == 0) {
		t.Fatalf("qualitygate on %s: passed=%v but exit code %d", key, *res.Passed, code)
	}
	byName := map[string]bool{}
	for _, r := range res.Rules {
		byName[r.Name] = r.Passed
	}
	var failed []string
	for _, name := range gateRules {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("qualitygate on %s: rule %q missing from the output (names must match exactly)", key, name)
		}
		if !p {
			failed = append(failed, name)
		}
	}
	slices.Sort(failed)
	return failed
}

func readReport(t *testing.T, key string) report {
	t.Helper()
	var r report
	if err := json.Unmarshal(check.GetS3(t, key), &r); err != nil {
		t.Fatalf("%s is not valid JSON: %v", key, err)
	}
	if r.RowsIn == nil || r.RowsOut == nil || r.DroppedEmpty == nil || r.DroppedDuplicate == nil || r.Redactions == nil {
		t.Fatalf("%s: want rows_in, rows_out, dropped_empty, dropped_duplicate and redactions", key)
	}
	for _, p := range placeholders {
		if _, ok := r.Redactions[p]; !ok {
			t.Fatalf("%s: redactions has no %q count (report 0 if none)", key, p)
		}
	}
	return r
}

func readJSONL(t *testing.T, path string, each func([]byte) error) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		if err := each(sc.Bytes()); err != nil {
			t.Fatalf("%s line %d: %v", filepath.Base(path), n, err)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func putParquet(t *testing.T, key string, rows []doc) {
	t.Helper()
	var buf bytes.Buffer
	if err := parquet.Write(&buf, rows); err != nil {
		t.Fatalf("write fixture %s: %v", key, err)
	}
	check.PutS3(t, key, buf.Bytes())
}

// wantStrings fails if a column is missing or isn't a string column.
func wantStrings(t *testing.T, name string, body []byte, cols ...string) {
	t.Helper()
	f, err := parquet.OpenFile(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("%s is not valid Parquet: %v", name, err)
	}
	for _, c := range cols {
		leaf, ok := f.Schema().Lookup(c)
		if !ok {
			t.Fatalf("%s: missing column %q", name, c)
		}
		if k := leaf.Node.Type().Kind(); k != parquet.ByteArray {
			t.Fatalf("%s: column %q has type %s, want string", name, c, k)
		}
	}
}

// build compiles the learner's command into a temp dir.
func build(t *testing.T, pkg string) string {
	t.Helper()
	check.RequireDir(t, strings.TrimPrefix(pkg, "./"))
	bin := filepath.Join(t.TempDir(), filepath.Base(pkg))
	if _, stderr, code := run(t, 3*time.Minute, "go", "build", "-o", bin, pkg); code != 0 {
		t.Fatalf("go build %s failed:\n%s", pkg, stderr)
	}
	return bin
}

// run runs a command from the repo root with a timeout and returns stdout,
// stderr and the exit code (-1 if it could not start).
func run(t *testing.T, timeout time.Duration, name string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = check.RepoRoot(t)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%s timed out after %s", filepath.Base(name), timeout)
	}
	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return out.String(), errb.String(), code
}
