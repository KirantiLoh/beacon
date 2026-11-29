// Stage s05: Rank. Grades your committed run files in artifacts/s05/ against
// the official FiQA test qrels, checks your tuning log, and (local only)
// your OpenSearch k-NN index. See README.md in this folder for the contract.
package s05

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	dir      = "artifacts/s05"
	depth    = 10 // rows per query in every run file
	minBM25  = 0.22
	minDense = 0.25
	minGain  = 0.03 // hybrid and ltr must beat bm25 by this much
	domain   = "beacon-search"
	index    = "beacon-docs"
)

var runs = []string{"bm25", "dense", "hybrid", "ltr"}

func TestBM25Run(t *testing.T) {
	n := ndcg(t, "bm25")
	atLeast(t, "bm25", n, minBM25, "the s02 bar")
}

func TestDenseRun(t *testing.T) {
	n := ndcg(t, "dense")
	atLeast(t, "dense", n, minDense, "")
}

func TestHybridRun(t *testing.T) {
	bm25 := prerequisite(t, "bm25")
	n := ndcg(t, "hybrid")
	atLeast(t, "hybrid", n, bm25+minGain, fmt.Sprintf("bm25 %.4f + %.2f", bm25, minGain))
}

func TestLTRRun(t *testing.T) {
	// Not gated on hybrid: LTR reranks BM25 candidates, so its recall is capped
	// by BM25's while hybrid also pulls in dense-only hits. Compared in answers/s05.md.
	bm25 := prerequisite(t, "bm25")
	n := ndcg(t, "ltr")
	atLeast(t, "ltr", n, bm25+minGain, fmt.Sprintf("bm25 %.4f + %.2f", bm25, minGain))
}

// TestRunDocIDsInCorpus checks every doc_id in your run files against
// s3://beacon-data/fiqa/corpus.parquet from s01.
func TestRunDocIDsInCorpus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := lstack.S3(t).HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(check.Bucket), Key: aws.String("fiqa/corpus.parquet")}); err != nil {
		t.Fatalf("can't read s3://%s/fiqa/corpus.parquet (%v): start LocalStack (lstk start) and run go run ./stages/runner so s01 loads the corpus first", check.Bucket, err)
	}
	_, cols := check.ParquetS3(t, "fiqa/corpus.parquet", "doc_id")
	corpus := make(map[string]bool, len(cols["doc_id"]))
	for _, id := range cols["doc_id"] {
		corpus[id] = true
	}
	qrels := check.FiQAQrels(t, "test")
	checked := 0
	for _, name := range runs {
		run, err := loadRun(t, name, qrels)
		if err != nil {
			t.Logf("%s: skipped (%v)", name, err)
			continue
		}
		checked++
		for q, docs := range run {
			for _, d := range docs {
				if !corpus[d] {
					t.Errorf("%s.csv: query %s ranks doc_id %q, which is not in fiqa/corpus.parquet", name, q, d)
					break
				}
			}
		}
	}
	if checked == 0 {
		t.Fatalf("no valid run files in %s/ yet", dir)
	}
}

func TestTuning(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(check.RepoRoot(t), dir, "tuning.json"))
	if err != nil {
		t.Fatalf("%s/tuning.json: %v (commit it; see stages/s05_rank/README.md)", dir, err)
	}
	var tun struct {
		Strategy string `json:"strategy"`
		Trials   []struct {
			Params map[string]any `json:"params"`
			Dev    *float64       `json:"dev_ndcg_at_10"`
		} `json:"trials"`
		BestIndex *int `json:"best_index"`
	}
	if err := json.Unmarshal(b, &tun); err != nil {
		t.Fatalf("%s/tuning.json is not the expected JSON object: %v", dir, err)
	}
	switch tun.Strategy {
	case "bayesian", "random", "grid", "hyperband":
	default:
		t.Errorf("strategy = %q, want one of bayesian, random, grid, hyperband", tun.Strategy)
	}
	if len(tun.Trials) < 8 {
		t.Fatalf("%d trials, want at least 8", len(tun.Trials))
	}
	best := math.Inf(-1)
	for i, tr := range tun.Trials {
		if len(tr.Params) == 0 {
			t.Errorf("trial %d has no params", i)
		}
		if tr.Dev == nil || *tr.Dev < 0 || *tr.Dev > 1 {
			t.Fatalf("trial %d: dev_ndcg_at_10 is missing or outside [0, 1]", i)
		}
		best = math.Max(best, *tr.Dev)
	}
	if tun.BestIndex == nil || *tun.BestIndex < 0 || *tun.BestIndex >= len(tun.Trials) {
		t.Fatalf("best_index is missing or out of range [0, %d)", len(tun.Trials))
	}
	if got := *tun.Trials[*tun.BestIndex].Dev; got != best {
		t.Errorf("best_index %d has dev_ndcg_at_10 %.4f, but the best trial has %.4f", *tun.BestIndex, got, best)
	}
}

// TestOpenSearchIndex is local only: LocalStack's OpenSearch is too slow to
// start in CI. Paste its output into answers/s05.md.
func TestOpenSearchIndex(t *testing.T) {
	check.LocalOnly(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := lstack.OpenSearch(t).DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: aws.String(domain)})
	if err != nil {
		t.Fatalf("OpenSearch domain %q not found: %v", domain, err)
	}
	st := out.DomainStatus
	if st == nil || st.Endpoint == nil || *st.Endpoint == "" || aws.ToBool(st.Processing) {
		t.Fatalf("domain %q has no endpoint yet (still being created?); wait and rerun", domain)
	}
	ep := *st.Endpoint
	if !strings.Contains(ep, "://") {
		ep = "http://" + ep
	}
	t.Logf("domain endpoint: %s", ep)

	var mapping map[string]struct {
		Mappings struct {
			Properties map[string]struct {
				Type      string `json:"type"`
				Dimension int    `json:"dimension"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	getJSON(t, ep+"/"+index+"/_mapping", &mapping)
	for name, m := range mapping {
		f, ok := m.Mappings.Properties["embedding"]
		if !ok || f.Type != "knn_vector" || f.Dimension <= 0 {
			t.Errorf("index %s: field embedding = %+v, want type knn_vector with a dimension", name, f)
		} else {
			t.Logf("index %s: embedding is knn_vector, dimension %d", name, f.Dimension)
		}
	}

	var settings map[string]struct {
		Settings struct {
			Index struct {
				KNN any `json:"knn"`
			} `json:"index"`
		} `json:"settings"`
	}
	getJSON(t, ep+"/"+index+"/_settings", &settings)
	for name, s := range settings {
		if fmt.Sprint(s.Settings.Index.KNN) != "true" {
			t.Errorf("index %s: index.knn = %v, want true", name, s.Settings.Index.KNN)
		}
	}

	var count struct {
		Count int64 `json:"count"`
	}
	getJSON(t, ep+"/"+index+"/_count", &count)
	rows, _ := check.ParquetS3(t, "clean/corpus.parquet", "doc_id")
	if count.Count != rows {
		t.Errorf("index %s has %d docs, clean/corpus.parquet has %d rows", index, count.Count, rows)
	} else {
		t.Logf("index %s: %d docs, matching clean/corpus.parquet", index, count.Count)
	}
}

// ndcg validates artifacts/s05/<name>.csv and returns its nDCG@10 on test.
func ndcg(t *testing.T, name string) float64 {
	t.Helper()
	qrels := check.FiQAQrels(t, "test")
	run, err := loadRun(t, name, qrels)
	if err != nil {
		t.Fatal(err)
	}
	n := check.NDCG(run, qrels, depth)
	t.Logf("%s nDCG@10 = %.4f over %d test queries", name, n, len(qrels))
	return n
}

// prerequisite returns another run's nDCG@10, failing with a clear message
// if that run isn't valid yet.
func prerequisite(t *testing.T, name string) float64 {
	t.Helper()
	qrels := check.FiQAQrels(t, "test")
	run, err := loadRun(t, name, qrels)
	if err != nil {
		t.Fatalf("this check compares against %s.csv, which isn't valid yet: %v", name, err)
	}
	return check.NDCG(run, qrels, depth)
}

func atLeast(t *testing.T, name string, got, want float64, what string) {
	t.Helper()
	if what != "" {
		what = " (" + what + ")"
	}
	if got < want {
		t.Errorf("%s nDCG@10 = %.4f, want >= %.4f%s", name, got, want, what)
	}
}

// loadRun reads artifacts/s05/<name>.csv and checks it has exactly ranks
// 1..10 for every test query and nothing else. It returns doc_ids in rank order.
func loadRun(t *testing.T, name string, qrels map[string]map[string]int) (map[string][]string, error) {
	t.Helper()
	rel := filepath.Join(dir, name+".csv")
	if _, err := os.Stat(filepath.Join(check.RepoRoot(t), rel)); err != nil {
		return nil, fmt.Errorf("%s does not exist yet: commit your run file (see stages/s05_rank/README.md)", rel)
	}
	run := map[string][]string{}
	for i, row := range check.ReadCSV(t, rel, "query_id", "doc_id", "rank") {
		q, d := strings.TrimSpace(row["query_id"]), strings.TrimSpace(row["doc_id"])
		r, err := strconv.Atoi(strings.TrimSpace(row["rank"]))
		switch {
		case qrels[q] == nil:
			return nil, fmt.Errorf("%s row %d: query_id %q is not a FiQA test query", rel, i+2, q)
		case err != nil || r < 1 || r > depth:
			return nil, fmt.Errorf("%s row %d: rank %q is not an integer in 1..%d", rel, i+2, row["rank"], depth)
		case d == "":
			return nil, fmt.Errorf("%s row %d: empty doc_id", rel, i+2)
		}
		if run[q] == nil {
			run[q] = make([]string, depth)
		}
		if run[q][r-1] != "" {
			return nil, fmt.Errorf("%s row %d: query %s has rank %d twice", rel, i+2, q, r)
		}
		for _, seen := range run[q] {
			if seen == d {
				return nil, fmt.Errorf("%s row %d: query %s ranks doc %s twice", rel, i+2, q, d)
			}
		}
		run[q][r-1] = d
	}
	for q := range qrels {
		docs := run[q]
		if docs == nil {
			return nil, fmt.Errorf("%s: test query %s is missing (every one of the %d test queries needs %d rows)", rel, q, len(qrels), depth)
		}
		for r, d := range docs {
			if d == "" {
				return nil, fmt.Errorf("%s: query %s has no rank %d", rel, q, r+1)
			}
		}
	}
	return run, nil
}

// getJSON GETs url and decodes the JSON body into v, failing on any error.
func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	cli := &http.Client{Timeout: 30 * time.Second}
	resp, err := cli.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %.300s", url, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("GET %s: unexpected JSON: %v", url, err)
	}
}
