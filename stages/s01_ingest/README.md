# Stage s01: Ingest

> **Exam task 1.1, collect and store data** · lesson 0003 · about one weekend build block (4–5 h)
>
> Local stand-ins: LocalStack S3 and Firehose (free), and DuckDB in place of Athena.

## Your task

Beacon needs its data in S3 before it can search anything. Write a Go program, `cmd/ingest`, that:

- loads the public **BEIR FiQA-2018** dataset into an S3 bucket as three Parquet files;
- creates a **Firehose** delivery stream that lands Beacon's query logs in the same bucket.

In real AWS, a Glue crawler would catalogue those files and Athena would query them. Here you query them with DuckDB.

When you finish, every s01 check in the stage report is ✅, and `answers/s01.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. **Start Docker.** With Docker Desktop on Windows, WSL integration must be on. Check with `docker ps`.
2. **Start LocalStack.** Run `lstk start`, then `lstk status`. It needs your free Hobby auth token. CI uses the repo secret instead.
3. **Point every AWS call at LocalStack.** Do this in each terminal you test from:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

   CI sets these same four variables. **Your code must not hard-code the endpoint:** in March the same binary runs against real AWS with the variables unset. If you skip this step, the AWS CLI and your program talk to real AWS.
4. **Check the stage report.** Run `go run ./stages/runner` from the repo root. You should see `setup.sh ❌ cmd/ingest does not exist yet`. That's the starting point.

## Steps

Work through these in order. Each step ends with the check it turns green. Run `go run ./stages/runner` after each one.

| # | Do this | Turns green |
|---|---|---|
| 1 | Create `cmd/ingest` with a `main` package that creates bucket **`beacon-data`**. Running it twice must not fail. | `setup.sh`, `TestBucketExists` |
| 2 | Download the corpus and write **`fiqa/corpus.parquet`** to the bucket, with the columns in the contract below. | `TestCorpusParquet` |
| 3 | Write **`fiqa/queries.parquet`**. | `TestQueriesParquet` |
| 4 | Download the three qrels splits and write **`fiqa/qrels.parquet`**, with one `split` column saying which file each row came from. | `TestQrelsParquet` |
| 5 | Create the Firehose delivery stream **`beacon-query-logs`** with an S3 destination of `beacon-data` and prefix `logs/`. Choose its buffering hints with the 90-second test window in mind (lesson 0003, §3). | `TestFirehoseDeliversQueryLogs` |
| 6 | Run it all again on a LocalStack that already has the data (`go run ./stages/runner` twice). It must still pass. Then `lstk reset` and run it from empty. | everything, twice |
| 7 | Query your Parquet with DuckDB: count the judged queries per split. Fill in `answers/s01.md`. | (reviewed by Claude) |
| 8 | Commit, push, and wait for CI to go green. Paste the commit link into lesson 0003's **Submit s01** box. | (reviewed by Claude) |

## Contract

### Source data

FiQA-2018 is public on Hugging Face. No account is needed:

| What | Where | Notes |
|---|---|---|
| Corpus | `BeIR/fiqa`, file `corpus/corpus-00000-of-00001.parquet` | Columns `_id`, `title`, `text`. 57,638 rows. 38 have empty `text`: keep them, because cleaning comes in s03. |
| Queries | `BeIR/fiqa`, file `queries/queries-00000-of-00001.parquet` | Columns `_id`, `text`. 6,648 rows. |
| Qrels | `BeIR/fiqa-qrels`, files `train.tsv`, `dev.tsv`, `test.tsv` | Tab-separated with a header: `query-id`, `corpus-id`, `score`. |

A file's download URL is `https://huggingface.co/datasets/<repo>/resolve/main/<file>`.

### What must exist in LocalStack after `go run ./cmd/ingest`

| Resource | Requirement |
|---|---|
| S3 bucket `beacon-data` | Exists |
| `fiqa/corpus.parquet` | `doc_id` string, `title` string, `text` string. Exactly 57,638 rows. No duplicate `doc_id`. No more empty `text` than the source has. |
| `fiqa/queries.parquet` | `query_id` string, `text` string. Exactly 6,648 rows. No duplicate `query_id`. |
| `fiqa/qrels.parquet` | `query_id` string, `doc_id` string, `score` positive int, `split` one of `train` / `dev` / `test`. All three splits present. Every `query_id` and `doc_id` exists in the files above. |
| Firehose stream `beacon-query-logs` | Delivers to `s3://beacon-data/logs/`. The test sends 20 JSON lines with `PutRecordBatch` and expects them under `logs/` within **90 s**. |

Ids are **strings** in every file, even when they look like numbers.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `setup.sh` | `go run ./cmd/ingest` exits 0 | Read the Detail column: it shows the last lines of your program's output |
| `TestBucketExists` | `HeadBucket beacon-data` succeeds | Did your program run against LocalStack? Check `AWS_ENDPOINT_URL`. |
| `TestCorpusParquet` | It's valid Parquet with the three columns, 57,638 rows, unique ids, and no lost text | The message names the missing column or the wrong count |
| `TestQueriesParquet` | Valid Parquet, two columns, 6,648 rows, unique ids | The same as above |
| `TestQrelsParquet` | Four columns, all splits present, scores > 0, every id resolves | A "not in queries/corpus" message usually means an id format mismatch |
| `TestFirehoseDeliversQueryLogs` | 20 records reach `logs/` within 90 s | The stream is missing, has the wrong destination, or its buffer is too long |

To look inside LocalStack yourself, run `aws s3 ls s3://beacon-data --recursive` and `aws firehose describe-delivery-stream --delivery-stream-name beacon-query-logs`, with the exports from "Before you start" set.

## Rules

- Write your code in `cmd/` and `internal/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete. Any Go libraries are fine. `go.mod` already has the AWS SDK v2 S3 and Firehose clients, and parquet-go, because the tests use them.
- Leave `.beacon/stage` at `s01` until Claude has reviewed the stage.

## Review questions (`answers/s01.md`)

1. Firehose vs Kinesis Data Streams vs MSK: which would you pick for Beacon's query logs, and why? Name the clue words that would change your answer.
2. In real AWS, what would Glue (Data Catalog and crawlers) and Athena do here, and what is DuckDB standing in for?
3. Why Parquet instead of CSV or JSON for this data? Name two S3 storage classes you'd use, and for which data.
4. Paste a DuckDB query over your Parquet files and its output: the number of judged queries per split.

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at three things. Is it safe to run twice? Are errors wrapped with context? Is the endpoint left to the environment rather than hard-coded?
