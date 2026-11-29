// Package check holds helpers shared by the stage tests: reading Parquet
// from LocalStack S3, downloading public datasets (cached), FiQA qrels,
// nDCG, committed artifact files, and running the learner's commands.
package check

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/parquet-go/parquet-go"
)

// Bucket is Beacon's data bucket, created in s01.
const Bucket = "beacon-data"

// LocalOnly skips the test unless BEACON_LOCAL=1. Use it for checks that need
// something CI can't provide (Ollama, SageMaker local mode, a running OpenSearch).
// The stage brief tells the learner to paste the local output into answers/.
func LocalOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("BEACON_LOCAL") != "1" {
		t.Skip("local-only check: run with BEACON_LOCAL=1 on your laptop and paste the output into your answers file")
	}
}

// RepoRoot returns the repository root (the directory holding go.mod).
func RepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// GetS3 downloads s3://beacon-data/<key> from LocalStack.
func GetS3(t *testing.T, key string) []byte {
	t.Helper()
	out, err := lstack.S3(t).GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(Bucket), Key: aws.String(key)})
	if err != nil {
		t.Fatalf("s3://%s/%s: %v", Bucket, key, err)
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		t.Fatalf("reading s3://%s/%s: %v", Bucket, key, err)
	}
	return b
}

// PutS3 uploads body to s3://beacon-data/<key> in LocalStack.
func PutS3(t *testing.T, key string, body []byte) {
	t.Helper()
	if _, err := lstack.S3(t).PutObject(context.Background(), &s3.PutObjectInput{
		Bucket: aws.String(Bucket), Key: aws.String(key), Body: bytes.NewReader(body),
	}); err != nil {
		t.Fatalf("put s3://%s/%s: %v", Bucket, key, err)
	}
}

// Parquet parses body and returns its row count and the named columns as
// strings (ints and floats formatted with strconv). It fails the test if a
// column is missing. name is used in messages only.
func Parquet(t *testing.T, name string, body []byte, columns ...string) (int64, map[string][]string) {
	t.Helper()
	f, err := parquet.OpenFile(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("%s is not valid Parquet: %v", name, err)
	}
	idx := map[int]string{}
	for _, c := range columns {
		leaf, ok := f.Schema().Lookup(c)
		if !ok {
			t.Fatalf("%s: missing column %q", name, c)
		}
		idx[leaf.ColumnIndex] = c
	}
	cols := map[string][]string{}
	for _, rg := range f.RowGroups() {
		rows := rg.Rows()
		buf := make([]parquet.Row, 256)
		for {
			n, err := rows.ReadRows(buf)
			for _, row := range buf[:n] {
				for _, v := range row {
					if c, ok := idx[v.Column()]; ok {
						cols[c] = append(cols[c], ValueString(v))
					}
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: reading rows: %v", name, err)
			}
		}
		rows.Close()
	}
	return f.NumRows(), cols
}

// ParquetS3 is Parquet over s3://beacon-data/<key>.
func ParquetS3(t *testing.T, key string, columns ...string) (int64, map[string][]string) {
	t.Helper()
	return Parquet(t, "s3://"+Bucket+"/"+key, GetS3(t, key), columns...)
}

// ValueString formats a Parquet value as a string.
func ValueString(v parquet.Value) string {
	switch v.Kind() {
	case parquet.ByteArray, parquet.FixedLenByteArray:
		return string(v.ByteArray())
	case parquet.Int32:
		return strconv.FormatInt(int64(v.Int32()), 10)
	case parquet.Int64:
		return strconv.FormatInt(v.Int64(), 10)
	case parquet.Float:
		return strconv.FormatFloat(float64(v.Float()), 'g', -1, 32)
	case parquet.Double:
		return strconv.FormatFloat(v.Double(), 'g', -1, 64)
	case parquet.Boolean:
		return strconv.FormatBool(v.Boolean())
	default:
		return v.String()
	}
}

// Download fetches a public URL, caching it under the user cache dir so CI
// reruns and local runs don't hit the network every time.
func Download(t *testing.T, url string) []byte {
	t.Helper()
	sum := sha256.Sum256([]byte(url))
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "beacon-stages", hex.EncodeToString(sum[:8])+"-"+filepath.Base(url))
	if b, err := os.ReadFile(path); err == nil {
		return b
	}
	cli := &http.Client{Timeout: 5 * time.Minute}
	var body []byte
	for attempt := 1; ; attempt++ {
		resp, err := cli.Get(url)
		if err == nil && resp.StatusCode == http.StatusOK {
			body, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil {
				break
			}
		} else if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("HTTP %s", resp.Status)
		}
		if attempt == 3 {
			t.Fatalf("download %s: %v", url, err)
		}
		time.Sleep(time.Duration(attempt) * 2 * time.Second)
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, body, 0o644)
	return body
}

// FiQAQrels returns the official BEIR FiQA-2018 relevance judgments for split
// ("train", "dev" or "test") as query_id -> doc_id -> score, straight from
// Hugging Face, so grading never depends on the learner's own files.
func FiQAQrels(t *testing.T, split string) map[string]map[string]int {
	t.Helper()
	body := Download(t, "https://huggingface.co/datasets/BeIR/fiqa-qrels/resolve/main/"+split+".tsv")
	r := csv.NewReader(bytes.NewReader(body))
	r.Comma = '\t'
	recs, err := r.ReadAll()
	if err != nil {
		t.Fatalf("parse qrels %s: %v", split, err)
	}
	q := map[string]map[string]int{}
	for _, rec := range recs[1:] { // header: query-id corpus-id score
		s, _ := strconv.Atoi(rec[2])
		if q[rec[0]] == nil {
			q[rec[0]] = map[string]int{}
		}
		q[rec[0]][rec[1]] = s
	}
	return q
}

// NDCG returns mean nDCG@k over every query in qrels. run maps query_id to
// doc_ids in rank order; a query missing from run scores 0.
func NDCG(run map[string][]string, qrels map[string]map[string]int, k int) float64 {
	if len(qrels) == 0 {
		return 0
	}
	total := 0.0
	for q, rel := range qrels {
		dcg := 0.0
		for i, d := range run[q] {
			if i == k {
				break
			}
			dcg += float64(rel[d]) / math.Log2(float64(i+2))
		}
		var gains []int
		for _, g := range rel {
			gains = append(gains, g)
		}
		sort.Sort(sort.Reverse(sort.IntSlice(gains)))
		idcg := 0.0
		for i, g := range gains {
			if i == k {
				break
			}
			idcg += float64(g) / math.Log2(float64(i+2))
		}
		if idcg > 0 {
			total += dcg / idcg
		}
	}
	return total / float64(len(qrels))
}

// ReadCSV reads a committed CSV file (path relative to the repo root) with a
// header row and returns one map per row. It fails the test if a required
// column is missing.
func ReadCSV(t *testing.T, rel string, required ...string) []map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(RepoRoot(t), rel))
	if err != nil {
		t.Fatalf("%s: %v (commit this file; see the stage brief)", rel, err)
	}
	recs, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatalf("%s: not valid CSV: %v", rel, err)
	}
	if len(recs) == 0 {
		t.Fatalf("%s is empty", rel)
	}
	header := recs[0]
	pos := map[string]int{}
	for i, h := range header {
		pos[strings.TrimSpace(h)] = i
	}
	for _, c := range required {
		if _, ok := pos[c]; !ok {
			t.Fatalf("%s: missing column %q in header %v", rel, c, header)
		}
	}
	var rows []map[string]string
	for _, rec := range recs[1:] {
		m := map[string]string{}
		for name, i := range pos {
			if i < len(rec) {
				m[name] = rec[i]
			}
		}
		rows = append(rows, m)
	}
	return rows
}

// Run runs a command from the repo root with the current environment plus
// extra ("K=V"), feeding stdin. It returns stdout, stderr and the exit code
// (-1 if it could not start).
func Run(t *testing.T, stdin string, extraEnv []string, name string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = RepoRoot(t)
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return out.String(), errb.String(), code
}

// RequireDir fails the test with a pointer to the brief if the learner's
// directory (relative to the repo root) does not exist yet.
func RequireDir(t *testing.T, rel string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(RepoRoot(t), rel)); err != nil {
		t.Fatalf("%s does not exist yet: build it (see this stage's README.md)", rel)
	}
}
