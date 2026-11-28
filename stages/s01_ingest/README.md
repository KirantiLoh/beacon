# Stage s01: Ingest

**Exam task 1.1: collect and store data.** Local stand-ins: LocalStack S3 + Firehose, and DuckDB as your Athena.

## Contract

`setup.sh` runs `go run ./cmd/ingest` with `AWS_ENDPOINT_URL` pointing at LocalStack. Starting from an empty LocalStack, your ingester must:

1. Create the S3 bucket **`beacon-data`**.
2. Download BEIR **FiQA-2018** (corpus, queries, and the train/dev/test relevance judgments) from its public source, such as Hugging Face `BeIR/fiqa` and `BeIR/fiqa-qrels`.
3. Write three Parquet files:

| Key | Columns | Rows |
|---|---|---|
| `fiqa/corpus.parquet` | `doc_id` (string), `title` (string), `text` (string, non-empty) | 57,638, no duplicate ids |
| `fiqa/queries.parquet` | `query_id` (string), `text` (string) | 6,648, no duplicate ids |
| `fiqa/qrels.parquet` | `query_id` (string), `doc_id` (string), `score` (positive int), `split` (`train` / `dev` / `test`) | every id must exist in the files above |

4. Create the Firehose delivery stream **`beacon-query-logs`** that delivers to `s3://beacon-data/logs/`.

The tests send 20 JSON log lines to the stream and expect them in `logs/` within 90 seconds.

## Run it locally

```bash
localstack start -d          # needs LOCALSTACK_AUTH_TOKEN (free Hobby plan)
go run ./stages/runner
```

## Claude review (paste the commit link into the lesson)

Answer these in `answers/s01.md`:

1. Firehose vs Kinesis Data Streams vs MSK: which would you pick for Beacon's query logs, and why?
2. In real AWS, what would Glue (Data Catalog and crawlers) and Athena do here, and what does DuckDB stand in for?
3. Why Parquet instead of CSV or JSON for this data? Name two S3 storage classes you'd use, and for which data.
4. Paste a DuckDB query over your Parquet and its output: the number of judged queries per split.
