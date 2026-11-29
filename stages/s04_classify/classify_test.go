// Stage s04: Classify. Grades your committed predictions in artifacts/s04/
// against Financial PhraseBank gold that this test derives itself.
// No LocalStack needed. See README.md in this folder for the contract.
package s04

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/KirantiLoh/beacon/stages/internal/check"
)

const (
	zipURL   = "https://huggingface.co/datasets/takala/financial_phrasebank/resolve/main/data/FinancialPhraseBank-v1.0.zip"
	dataFile = "Sentences_AllAgree.txt"
	dir      = "artifacts/s04"

	allSentences = 2264 // AllAgree rows (checked 2026-11-29)
	testIDs      = 456  // rows whose SHA-1 mod 5 == 0
	minMacroF1   = 0.70 // every method
	bestMacroF1  = 0.85 // the best method
	f1Tolerance  = 0.005
)

var (
	methods = []string{"fasttext", "xgboost", "llm_zero_shot", "llm_few_shot"}
	labels  = []string{"negative", "neutral", "positive"}
)

// sentence is one PhraseBank row.
type sentence struct{ id, text, label, split string }

// phraseBank downloads (cached) the PhraseBank zip and returns every
// AllAgree row with its id and split, following the README contract.
func phraseBank(t *testing.T) []sentence {
	t.Helper()
	body := check.Download(t, zipURL)
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("PhraseBank zip: %v", err)
	}
	var raw []byte
	for _, f := range zr.File {
		if filepath.Base(f.Name) != dataFile || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s in zip: %v", f.Name, err)
		}
		raw, err = io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read %s in zip: %v", f.Name, err)
		}
	}
	if raw == nil {
		t.Fatalf("%s not found in %s", dataFile, zipURL)
	}
	// The file is latin-1: every byte is one code point.
	runes := make([]rune, len(raw))
	for i, b := range raw {
		runes[i] = rune(b)
	}
	var out []sentence
	for _, line := range strings.Split(string(runes), "\n") {
		at := strings.LastIndex(line, "@")
		if at < 0 {
			continue
		}
		text := strings.TrimSpace(line[:at])
		sum := sha1.Sum([]byte(text))
		split := "train"
		if new(big.Int).Mod(new(big.Int).SetBytes(sum[:]), big.NewInt(5)).Sign() == 0 {
			split = "test"
		}
		out = append(out, sentence{
			id:    fmt.Sprintf("pb-%04d", len(out)),
			text:  text,
			label: strings.TrimSpace(line[at+1:]),
			split: split,
		})
	}
	return out
}

// gold returns id -> label for the test split, and the set of train ids.
func gold(t *testing.T) (map[string]string, map[string]bool) {
	t.Helper()
	test, train := map[string]string{}, map[string]bool{}
	for _, s := range phraseBank(t) {
		if s.split == "test" {
			test[s.id] = s.label
		} else {
			train[s.id] = true
		}
	}
	return test, train
}

// TestPhraseBankSplit pins the reference split you must reproduce.
func TestPhraseBankSplit(t *testing.T) {
	rows := phraseBank(t)
	if len(rows) != allSentences {
		t.Fatalf("PhraseBank AllAgree has %d rows, want %d: did the source change?", len(rows), allSentences)
	}
	count := map[string]int{}
	n := 0
	for _, s := range rows {
		if s.split == "test" {
			n++
			count[s.label]++
		}
	}
	if n != testIDs {
		t.Fatalf("test split has %d rows, want %d", n, testIDs)
	}
	t.Logf("test split: %d rows, labels %v (first id pb-0000, last id %s)", n, count, rows[len(rows)-1].id)
}

func TestFastText(t *testing.T)    { macroF1(t, "fasttext", minMacroF1) }
func TestXGBoost(t *testing.T)     { macroF1(t, "xgboost", minMacroF1) }
func TestLLMZeroShot(t *testing.T) { macroF1(t, "llm_zero_shot", minMacroF1) }
func TestLLMFewShot(t *testing.T)  { macroF1(t, "llm_few_shot", minMacroF1) }

func TestBestMethod(t *testing.T) {
	test, train := gold(t)
	best, bestName := -1.0, ""
	for _, m := range methods {
		pred, err := predictions(t, m, test, train)
		if err != nil {
			t.Logf("%s: skipped (%v)", m, err)
			continue
		}
		if f := score(pred, test); f > best {
			best, bestName = f, m
		}
	}
	if bestName == "" {
		t.Fatalf("no valid prediction files in %s/ yet", dir)
	}
	if best < bestMacroF1 {
		t.Fatalf("best method is %s with macro-F1 %.4f, want >= %.2f", bestName, best, bestMacroF1)
	}
	t.Logf("best method: %s, macro-F1 %.4f", bestName, best)
}

func TestSummary(t *testing.T) {
	path := filepath.Join(check.RepoRoot(t), dir, "summary.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s/summary.json: %v (commit it; see the stage brief)", dir, err)
	}
	type stats struct {
		MacroF1        *float64 `json:"macro_f1"`
		TrainSeconds   *float64 `json:"train_seconds"`
		PredictSeconds *float64 `json:"predict_seconds"`
		CostUSD        *float64 `json:"cost_usd"`
	}
	var sum map[string]stats
	if err := json.Unmarshal(b, &sum); err != nil {
		t.Fatalf("%s/summary.json is not the expected JSON object: %v", dir, err)
	}
	test, train := gold(t)
	for _, m := range methods {
		s, ok := sum[m]
		if !ok {
			t.Errorf("summary.json: no entry for %q", m)
			continue
		}
		fields := map[string]*float64{"macro_f1": s.MacroF1, "train_seconds": s.TrainSeconds, "predict_seconds": s.PredictSeconds, "cost_usd": s.CostUSD}
		bad := false
		for name, v := range fields {
			if v == nil || *v < 0 || math.IsNaN(*v) {
				t.Errorf("summary.json: %s.%s is missing or negative", m, name)
				bad = true
			}
		}
		if bad {
			continue
		}
		pred, err := predictions(t, m, test, train)
		if err != nil {
			t.Errorf("%s: cannot check macro_f1: %v", m, err)
			continue
		}
		if got := score(pred, test); math.Abs(got-*s.MacroF1) > f1Tolerance {
			t.Errorf("summary.json: %s.macro_f1 = %.4f, but %s.csv scores %.4f against the gold", m, *s.MacroF1, m, got)
		}
	}
}

// macroF1 validates one method's file and checks its macro-F1.
func macroF1(t *testing.T, method string, min float64) {
	t.Helper()
	test, train := gold(t)
	pred, err := predictions(t, method, test, train)
	if err != nil {
		t.Fatal(err)
	}
	f := score(pred, test)
	if f < min {
		t.Fatalf("%s macro-F1 = %.4f, want >= %.2f (per class: %s)", method, f, min, perClass(pred, test))
	}
	t.Logf("%s macro-F1 = %.4f (per class: %s)", method, f, perClass(pred, test))
}

// predictions reads artifacts/s04/<method>.csv and checks it covers every
// test id exactly once with a valid label.
func predictions(t *testing.T, method string, test map[string]string, train map[string]bool) (map[string]string, error) {
	t.Helper()
	rel := filepath.Join(dir, method+".csv")
	if _, err := os.Stat(filepath.Join(check.RepoRoot(t), rel)); err != nil {
		return nil, fmt.Errorf("%s does not exist yet: commit your predictions (see stages/s04_classify/README.md)", rel)
	}
	valid := map[string]bool{}
	for _, l := range labels {
		valid[l] = true
	}
	pred := map[string]string{}
	for i, row := range check.ReadCSV(t, rel, "id", "label") {
		id, label := strings.TrimSpace(row["id"]), strings.TrimSpace(row["label"])
		switch {
		case train[id]:
			return nil, fmt.Errorf("%s row %d: %s is a train id; predict the test split only", rel, i+2, id)
		case test[id] == "":
			return nil, fmt.Errorf("%s row %d: unknown id %q (ids look like pb-0042)", rel, i+2, id)
		case pred[id] != "":
			return nil, fmt.Errorf("%s row %d: id %s appears twice", rel, i+2, id)
		case !valid[label]:
			return nil, fmt.Errorf("%s row %d: label %q is not one of %v", rel, i+2, label, labels)
		}
		pred[id] = label
	}
	if len(pred) != len(test) {
		var missing []string
		for id := range test {
			if pred[id] == "" {
				missing = append(missing, id)
			}
		}
		sort.Strings(missing)
		return nil, fmt.Errorf("%s covers %d of %d test ids; first missing: %s", rel, len(pred), len(test), missing[0])
	}
	return pred, nil
}

// f1 returns per-class F1 = 2TP / (2TP + FP + FN), in the order of labels.
func f1(pred, gold map[string]string) []float64 {
	out := make([]float64, len(labels))
	for i, l := range labels {
		tp, fp, fn := 0, 0, 0
		for id, g := range gold {
			p := pred[id]
			switch {
			case p == l && g == l:
				tp++
			case p == l:
				fp++
			case g == l:
				fn++
			}
		}
		if d := 2*tp + fp + fn; d > 0 {
			out[i] = float64(2*tp) / float64(d)
		}
	}
	return out
}

func score(pred, gold map[string]string) float64 {
	total := 0.0
	for _, v := range f1(pred, gold) {
		total += v
	}
	return total / float64(len(labels))
}

func perClass(pred, gold map[string]string) string {
	var parts []string
	for i, v := range f1(pred, gold) {
		parts = append(parts, fmt.Sprintf("%s %.3f", labels[i], v))
	}
	return strings.Join(parts, ", ")
}
