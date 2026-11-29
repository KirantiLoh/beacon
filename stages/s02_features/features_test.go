// Stage s02: Features. Black-box checks of your tokenizer (cmd/tokenize), the
// BM25 run, the offline feature table and the online DynamoDB store, after
// setup.sh has run your `go run ./cmd/features`. See README.md for the contract.
package s02

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/parquet-go/parquet-go"
)

const (
	runKey      = "runs/bm25_test.parquet"
	featuresKey = "features/ltr.parquet"
	table       = "beacon-doc-features"
	corpusRows  = 57638
	maxPerQuery = 100
	// BM25 (k1=0.9, b=0.4) over title+" "+text scores 0.2348 on FiQA test.
	minNDCG = 0.22
	// The same BM25 puts a relevant doc in the top 100 for 69.9% of the 648
	// test queries (71.3% with k1=1.2, b=0.75). Measured 2026-11-29.
	minTestRecallQueries = 0.65
	// Test-split candidates must be the same BM25 top 100 as the run file.
	minRunOverlap = 0.95
)

// stopwords is Lucene's English stop set (33 words).
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an and are as at be but by for if in into is it no not of on or such that the their then there these they this to was will with") {
		stopwords[w] = true
	}
}

// refTokens is the contract tokenizer, used to grade doc_len and f_doc_len.
func refTokens(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !stopwords[w] {
			out = append(out, w)
		}
	}
	return out
}

func TestTokenizerGolden(t *testing.T) {
	f, err := os.Open("testdata/tokenize.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type golden struct {
		In  string   `json:"in"`
		Out []string `json:"out"`
	}
	var cases []golden
	var stdin strings.Builder
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var g golden
		if err := json.Unmarshal(sc.Bytes(), &g); err != nil {
			t.Fatalf("testdata/tokenize.jsonl: %v", err)
		}
		cases = append(cases, g)
		stdin.WriteString(g.In + "\n")
	}
	bin := build(t, "./cmd/tokenize")
	stdout, stderr, code := run(t, 2*time.Minute, stdin.String(), bin)
	if code != 0 {
		t.Fatalf("cmd/tokenize exited %d: %s", code, stderr)
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d output lines for %d input lines: write exactly one JSON array per input line", len(lines), len(cases))
	}
	for i, g := range cases {
		line := strings.TrimSpace(lines[i])
		var got []string
		if !strings.HasPrefix(line, "[") || json.Unmarshal([]byte(line), &got) != nil {
			t.Errorf("input %q: output %q is not a JSON array of strings (an empty result is [])", g.In, line)
			continue
		}
		if !slices.Equal(got, g.Out) {
			t.Errorf("input %q: got %q, want %q", g.In, got, g.Out)
		}
	}
}

func TestBM25Run(t *testing.T) {
	body := check.GetS3(t, runKey)
	wantKinds(t, runKey, body, map[string]parquet.Kind{
		"query_id": parquet.ByteArray, "doc_id": parquet.ByteArray, "rank": parquet.Int32, "score": parquet.Double,
	})
	_, cols := check.Parquet(t, runKey, body, "query_id", "doc_id", "rank", "score")
	type hit struct {
		doc   string
		rank  int
		score float64
	}
	byQuery := map[string][]hit{}
	for i, q := range cols["query_id"] {
		r, _ := strconv.Atoi(cols["rank"][i])
		s, _ := strconv.ParseFloat(cols["score"][i], 64)
		if math.IsNaN(s) || math.IsInf(s, 0) {
			t.Fatalf("row %d: score is %v", i, s)
		}
		byQuery[q] = append(byQuery[q], hit{cols["doc_id"][i], r, s})
	}
	_, corpus := check.ParquetS3(t, "fiqa/corpus.parquet", "doc_id")
	docs := set(corpus["doc_id"])
	qrels := check.FiQAQrels(t, "test")
	run := map[string][]string{}
	for q := range qrels {
		hits := byQuery[q]
		if len(hits) == 0 {
			t.Fatalf("test query %q has no rows: every query in the official test qrels needs a ranking", q)
		}
		if len(hits) > maxPerQuery {
			t.Fatalf("query %q has %d rows, want at most %d", q, len(hits), maxPerQuery)
		}
		sort.Slice(hits, func(i, j int) bool { return hits[i].rank < hits[j].rank })
		seen := map[string]bool{}
		for i, h := range hits {
			if h.rank != i+1 {
				t.Fatalf("query %q: ranks are not 1..%d without gaps (position %d has rank %d)", q, len(hits), i+1, h.rank)
			}
			if i > 0 && h.score > hits[i-1].score {
				t.Fatalf("query %q: score rises from rank %d (%v) to rank %d (%v)", q, i, hits[i-1].score, i+1, h.score)
			}
			if !docs[h.doc] {
				t.Fatalf("query %q: doc_id %q is not in fiqa/corpus.parquet", q, h.doc)
			}
			if seen[h.doc] {
				t.Fatalf("query %q: doc_id %q appears twice", q, h.doc)
			}
			seen[h.doc] = true
			run[q] = append(run[q], h.doc)
		}
	}
	got := check.NDCG(run, qrels, 10)
	t.Logf("BM25 nDCG@10 on %d test queries = %.4f", len(qrels), got)
	if got < minNDCG {
		t.Fatalf("nDCG@10 = %.4f, want >= %.2f. Check that you index title + \" \" + text with the contract tokenizer, and your idf and length normalisation", got, minNDCG)
	}
}

func TestFeaturesSchema(t *testing.T) {
	body := check.GetS3(t, featuresKey)
	wantKinds(t, featuresKey, body, map[string]parquet.Kind{
		"query_id": parquet.ByteArray, "doc_id": parquet.ByteArray, "split": parquet.ByteArray, "label": parquet.Int32,
		"f_bm25": parquet.Double, "f_doc_len": parquet.Double, "f_query_len": parquet.Double,
	})
	feats := featureColumns(t, body)
	for _, c := range feats {
		wantKinds(t, featuresKey, body, map[string]parquet.Kind{c: parquet.Double})
	}
	if len(feats) < 5 {
		t.Fatalf("found feature columns %v: want f_bm25, f_doc_len, f_query_len plus at least 2 more f_* columns of your own", feats)
	}
}

func TestFeaturesRows(t *testing.T) {
	body := check.GetS3(t, featuresKey)
	feats := featureColumns(t, body)
	_, cols := check.Parquet(t, featuresKey, body, append([]string{"query_id", "doc_id", "split", "label", "f_doc_len"}, feats...)...)

	split := map[string]map[string]map[string]int{}
	for _, s := range []string{"train", "dev", "test"} {
		split[s] = check.FiQAQrels(t, s)
	}
	perQuery := map[string]map[string]bool{}
	querySplit := map[string]string{}
	hasPositive := map[string]bool{}
	for i, q := range cols["query_id"] {
		d, s := cols["doc_id"][i], cols["split"][i]
		qrels, ok := split[s]
		if !ok {
			t.Fatalf("row %d: split %q, want train, dev or test", i, s)
		}
		if prev, ok := querySplit[q]; ok && prev != s {
			t.Fatalf("query %q appears with split %q and %q", q, prev, s)
		}
		querySplit[q] = s
		if qrels[q] == nil {
			t.Fatalf("row %d: query %q is not in the official %s qrels", i, q, s)
		}
		if perQuery[q] == nil {
			perQuery[q] = map[string]bool{}
		}
		if perQuery[q][d] {
			t.Fatalf("query %q: doc %q appears twice", q, d)
		}
		perQuery[q][d] = true
		label, err := strconv.Atoi(cols["label"][i])
		if err != nil || label != qrels[q][d] {
			t.Fatalf("query %q doc %q: label %q, want %d (the qrel score, or 0 if unjudged)", q, d, cols["label"][i], qrels[q][d])
		}
		if label > 0 {
			hasPositive[q] = true
		}
		for _, c := range feats {
			v, err := strconv.ParseFloat(cols[c][i], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("row %d (query %q doc %q): %s = %q, want a finite number", i, q, d, c, cols[c][i])
			}
		}
	}
	for s, qrels := range split {
		for q := range qrels {
			n := len(perQuery[q])
			if n == 0 {
				t.Fatalf("%s query %q has no candidate rows: every query in the official qrels needs its BM25 top %d", s, q, maxPerQuery)
			}
			if n > maxPerQuery {
				t.Fatalf("query %q has %d candidates, want at most %d", q, n, maxPerQuery)
			}
		}
	}

	test := split["test"]
	pos := 0
	for q := range test {
		if hasPositive[q] {
			pos++
		}
	}
	frac := float64(pos) / float64(len(test))
	t.Logf("%.1f%% of test queries have a relevant doc among their candidates", 100*frac)
	if frac < minTestRecallQueries {
		t.Errorf("only %.1f%% of test queries have a relevant doc among their candidates, want >= %.0f%%: are the candidates really the BM25 top %d?", 100*frac, 100*minTestRecallQueries, maxPerQuery)
	}

	// No injected positives: test candidates are the BM25 run's documents.
	_, rcols := check.ParquetS3(t, runKey, "query_id", "doc_id")
	runDocs := map[string]map[string]bool{}
	for i, q := range rcols["query_id"] {
		if runDocs[q] == nil {
			runDocs[q] = map[string]bool{}
		}
		runDocs[q][rcols["doc_id"][i]] = true
	}
	inRun, total := 0, 0
	for q := range test {
		for d := range perQuery[q] {
			total++
			if runDocs[q][d] {
				inRun++
			}
		}
	}
	if overlap := float64(inRun) / float64(total); overlap < minRunOverlap {
		t.Errorf("only %.1f%% of test-split candidates are in %s, want >= %.0f%%: test candidates must be the BM25 top %d, never gold docs added by hand", 100*overlap, runKey, 100*minRunOverlap, maxPerQuery)
	}

	// f_doc_len follows the contract tokenizer.
	ref := refDocLens(t)
	checked := map[string]bool{}
	for i, d := range cols["doc_id"] {
		if len(checked) == 200 {
			break
		}
		if checked[d] {
			continue
		}
		checked[d] = true
		v, _ := strconv.ParseFloat(cols["f_doc_len"][i], 64)
		if want, ok := ref[d]; !ok || v != float64(want) {
			t.Fatalf("doc %q: f_doc_len = %v, want %d tokens of title + \" \" + text under the contract tokenizer", d, v, want)
		}
	}
}

func TestOnlineStoreTable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := lstack.DynamoDB(t).DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String(table)})
	if err != nil {
		t.Fatalf("DynamoDB table %q: %v", table, err)
	}
	ks := out.Table.KeySchema
	if len(ks) != 1 || aws.ToString(ks[0].AttributeName) != "doc_id" || ks[0].KeyType != ddbtypes.KeyTypeHash {
		t.Fatalf("%s key schema = %+v, want only a partition (HASH) key doc_id", table, ks)
	}
	for _, a := range out.Table.AttributeDefinitions {
		if aws.ToString(a.AttributeName) == "doc_id" && a.AttributeType != ddbtypes.ScalarAttributeTypeS {
			t.Fatalf("doc_id has attribute type %s, want S (ids are strings)", a.AttributeType)
		}
	}
}

func TestOnlineStoreItemCount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	p := dynamodb.NewScanPaginator(lstack.DynamoDB(t), &dynamodb.ScanInput{TableName: aws.String(table), Select: ddbtypes.SelectCount})
	n := 0
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		n += int(page.Count)
	}
	if n != corpusRows {
		t.Fatalf("%s has %d items, want %d (one per corpus doc)", table, n, corpusRows)
	}
}

func TestOnlineStoreDocLen(t *testing.T) {
	ref := refDocLens(t)
	ids := make([]string, 0, len(ref))
	for id := range ref {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	cli := lstack.DynamoDB(t)
	for i := 0; i < 20; i++ {
		id := ids[i*len(ids)/20]
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := cli.GetItem(ctx, &dynamodb.GetItemInput{
			TableName: aws.String(table), Key: map[string]ddbtypes.AttributeValue{"doc_id": &ddbtypes.AttributeValueMemberS{Value: id}},
		})
		cancel()
		if err != nil {
			t.Fatalf("GetItem %s doc_id=%q: %v", table, id, err)
		}
		if out.Item == nil {
			t.Fatalf("doc_id %q is not in %s", id, table)
		}
		n, ok := out.Item["doc_len"].(*ddbtypes.AttributeValueMemberN)
		if !ok {
			t.Fatalf("doc_id %q: doc_len is missing or not a number (N)", id)
		}
		got, err := strconv.ParseFloat(n.Value, 64)
		if err != nil || got != float64(ref[id]) {
			t.Fatalf("doc_id %q: doc_len = %s, want %d tokens of title + \" \" + text under the contract tokenizer", id, n.Value, ref[id])
		}
	}
}

// refDocLens returns doc_id -> token count of title+" "+text, read from the
// s01 corpus in LocalStack.
func refDocLens(t *testing.T) map[string]int {
	t.Helper()
	_, c := check.ParquetS3(t, "fiqa/corpus.parquet", "doc_id", "title", "text")
	m := make(map[string]int, len(c["doc_id"]))
	for i, id := range c["doc_id"] {
		m[id] = len(refTokens(c["title"][i] + " " + c["text"][i]))
	}
	return m
}

// featureColumns returns the top-level f_* column names, sorted.
func featureColumns(t *testing.T, body []byte) []string {
	t.Helper()
	f, err := parquet.OpenFile(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("%s is not valid Parquet: %v", featuresKey, err)
	}
	var out []string
	for _, fl := range f.Schema().Fields() {
		if strings.HasPrefix(fl.Name(), "f_") {
			out = append(out, fl.Name())
		}
	}
	sort.Strings(out)
	return out
}

// wantKinds fails if a column is missing or has the wrong physical type.
func wantKinds(t *testing.T, name string, body []byte, want map[string]parquet.Kind) {
	t.Helper()
	f, err := parquet.OpenFile(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("%s is not valid Parquet: %v", name, err)
	}
	for col, k := range want {
		leaf, ok := f.Schema().Lookup(col)
		if !ok {
			t.Fatalf("%s: missing column %q", name, col)
		}
		if got := leaf.Node.Type().Kind(); got != k {
			t.Fatalf("%s: column %q has type %s, want %s", name, col, got, k)
		}
	}
}

// build compiles the learner's command into a temp dir.
func build(t *testing.T, pkg string) string {
	t.Helper()
	check.RequireDir(t, strings.TrimPrefix(pkg, "./"))
	bin := filepath.Join(t.TempDir(), filepath.Base(pkg))
	if _, stderr, code := run(t, 3*time.Minute, "", "go", "build", "-o", bin, pkg); code != 0 {
		t.Fatalf("go build %s failed:\n%s", pkg, stderr)
	}
	return bin
}

// run runs a command from the repo root with a timeout and returns stdout,
// stderr and the exit code (-1 if it could not start or timed out).
func run(t *testing.T, timeout time.Duration, stdin, name string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = check.RepoRoot(t)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%s timed out after %s", name, timeout)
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

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}
