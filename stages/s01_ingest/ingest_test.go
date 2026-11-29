// Stage s01: Ingest. Black-box checks against LocalStack after setup.sh has
// run your `go run ./cmd/ingest`. See README.md in this folder for the contract.
package s01

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	fhtypes "github.com/aws/aws-sdk-go-v2/service/firehose/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/parquet-go/parquet-go"
)

const (
	bucket      = "beacon-data"
	stream      = "beacon-query-logs"
	corpusRows  = 57638 // BEIR FiQA-2018 corpus
	queriesRows = 6648  // BEIR FiQA-2018 queries (train + dev + test)
	// FiQA docs whose text is empty in the source (checked 2026-11-29).
	sourceEmptyText = 38
)

func TestBucketExists(t *testing.T) {
	if _, err := lstack.S3(t).HeadBucket(context.Background(), &s3.HeadBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatalf("bucket %q not found in LocalStack: %v", bucket, err)
	}
}

func TestCorpusParquet(t *testing.T) {
	n, cols := readParquet(t, "fiqa/corpus.parquet", "doc_id", "title", "text")
	if n != corpusRows {
		t.Errorf("corpus rows = %d, want %d", n, corpusRows)
	}
	if dup := firstDuplicate(cols["doc_id"]); dup != "" {
		t.Errorf("doc_id %q appears more than once", dup)
	}
	// The source has 38 docs with empty text. Keep them here; cleaning is s03's job.
	empty := 0
	for _, s := range cols["text"] {
		if strings.TrimSpace(s) == "" {
			empty++
		}
	}
	if empty > sourceEmptyText {
		t.Errorf("%d corpus rows have empty text, the source has only %d: text is being lost", empty, sourceEmptyText)
	}
}

func TestQueriesParquet(t *testing.T) {
	n, cols := readParquet(t, "fiqa/queries.parquet", "query_id", "text")
	if n != queriesRows {
		t.Errorf("queries rows = %d, want %d", n, queriesRows)
	}
	if dup := firstDuplicate(cols["query_id"]); dup != "" {
		t.Errorf("query_id %q appears more than once", dup)
	}
}

func TestQrelsParquet(t *testing.T) {
	n, cols := readParquet(t, "fiqa/qrels.parquet", "query_id", "doc_id", "score", "split")
	if n == 0 {
		t.Fatal("qrels.parquet is empty")
	}
	splits := map[string]int{}
	for _, s := range cols["split"] {
		splits[s]++
	}
	for _, want := range []string{"train", "dev", "test"} {
		if splits[want] == 0 {
			t.Errorf("no qrels rows with split=%q (got %v)", want, splits)
		}
	}
	for i, s := range cols["score"] {
		if v, err := strconv.Atoi(s); err != nil || v <= 0 {
			t.Fatalf("row %d: score %q is not a positive integer", i, s)
		}
	}
	// Referential integrity: every judged query and doc must exist.
	_, q := readParquet(t, "fiqa/queries.parquet", "query_id")
	_, c := readParquet(t, "fiqa/corpus.parquet", "doc_id")
	qs, cs := set(q["query_id"]), set(c["doc_id"])
	for i := range cols["query_id"] {
		if !qs[cols["query_id"][i]] {
			t.Fatalf("qrels row %d: query_id %q not in queries.parquet", i, cols["query_id"][i])
		}
		if !cs[cols["doc_id"][i]] {
			t.Fatalf("qrels row %d: doc_id %q not in corpus.parquet", i, cols["doc_id"][i])
		}
	}
}

func TestFirehoseDeliversQueryLogs(t *testing.T) {
	ctx := context.Background()
	marker := fmt.Sprintf("s01-check-%d", time.Now().UnixNano())
	var recs []fhtypes.Record
	for i := 0; i < 20; i++ {
		line := fmt.Sprintf(`{"query":"test query %d","marker":%q,"ts":%d}`+"\n", i, marker, time.Now().Unix())
		recs = append(recs, fhtypes.Record{Data: []byte(line)})
	}
	if _, err := lstack.Firehose(t).PutRecordBatch(ctx, &firehose.PutRecordBatchInput{
		DeliveryStreamName: aws.String(stream), Records: recs,
	}); err != nil {
		t.Fatalf("PutRecordBatch to %q: %v", stream, err)
	}
	cli := lstack.S3(t)
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		out, err := cli.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String("logs/")})
		if err == nil {
			for _, o := range out.Contents {
				if body := get(t, *o.Key); bytes.Contains(body, []byte(marker)) {
					return
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatalf("records sent to %q never showed up under s3://%s/logs/ within 90s", stream, bucket)
}

// readParquet downloads key and returns its row count and the named columns
// as strings. It fails the test if a column is missing.
func readParquet(t *testing.T, key string, columns ...string) (int64, map[string][]string) {
	t.Helper()
	return parseParquet(t, key, get(t, key), columns...)
}

func parseParquet(t *testing.T, key string, body []byte, columns ...string) (int64, map[string][]string) {
	t.Helper()
	f, err := parquet.OpenFile(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("%s is not valid Parquet: %v", key, err)
	}
	idx := map[int]string{}
	for _, name := range columns {
		leaf, ok := f.Schema().Lookup(name)
		if !ok {
			t.Fatalf("%s: missing column %q", key, name)
		}
		idx[leaf.ColumnIndex] = name
	}
	cols := map[string][]string{}
	for _, rg := range f.RowGroups() {
		rows := rg.Rows()
		buf := make([]parquet.Row, 256)
		for {
			n, err := rows.ReadRows(buf)
			for _, row := range buf[:n] {
				for _, v := range row {
					if name, ok := idx[v.Column()]; ok {
						cols[name] = append(cols[name], str(v))
					}
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: reading rows: %v", key, err)
			}
		}
		rows.Close()
	}
	return f.NumRows(), cols
}

func str(v parquet.Value) string {
	switch v.Kind() {
	case parquet.ByteArray, parquet.FixedLenByteArray:
		return string(v.ByteArray())
	case parquet.Int32:
		return strconv.FormatInt(int64(v.Int32()), 10)
	case parquet.Int64:
		return strconv.FormatInt(v.Int64(), 10)
	default:
		return v.String()
	}
}

func get(t *testing.T, key string) []byte {
	t.Helper()
	out, err := lstack.S3(t).GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		t.Fatalf("s3://%s/%s: %v", bucket, key, err)
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		t.Fatalf("reading s3://%s/%s: %v", bucket, key, err)
	}
	return b
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func firstDuplicate(xs []string) string {
	seen := make(map[string]bool, len(xs))
	for _, x := range xs {
		if seen[x] {
			return x
		}
		seen[x] = true
	}
	return ""
}
