# Stage s02: Features

> **Exam task 1.2, transform data and do feature engineering** (plus 1.1.9, SageMaker Feature Store) · week 3 · about one and a half weekend build blocks (6–8 h): plan two weekends if BM25 is new to you
>
> Local stand-ins: a Go batch job in place of SageMaker Processing, Parquet in S3 in place of the Feature Store offline store, and LocalStack DynamoDB in place of the online store (all free).

## Your task

Beacon ranks documents. Before any model can learn to rank, it needs a tokenizer, a baseline ranker and a feature table. Write two Go programs:

- `cmd/tokenize`: the one tokenizer every later stage uses (BM25, features, the drift monitor in s08).
- `cmd/features`: a batch job that builds a BM25 index over the corpus, writes a BM25 run for the test queries, writes an offline feature table for learning to rank (s05), and loads per-document features into an online store.

In real AWS this job would run as a SageMaker Processing job. Its outputs would go into a SageMaker Feature Store feature group: the offline store (Parquet in S3, queried with Athena) for training, and the online store (low-latency reads by record id) for serving. Here the offline store is a Parquet file and the online store is a DynamoDB table.

When you finish, every s02 check in the stage report is ✅, and `answers/s02.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. **Finish s01.** s02 reads `fiqa/corpus.parquet`, `fiqa/queries.parquet` and `fiqa/qrels.parquet` from the bucket. The runner runs s01's setup first, so they exist on every run.
2. **Start LocalStack** (`lstk start`, then `lstk status`) and point every AWS call at it, in each terminal you test from:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

3. **Move to s02.** Set `.beacon/stage` to `s02` once Claude has passed s01. Run `go run ./stages/runner`. You should see `setup.sh ❌ cmd/features does not exist yet`.

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Write `cmd/tokenize` to the tokenizer rules below. Test it with `printf '401(k)\n' \| go run ./cmd/tokenize`. | `TestTokenizerGolden` |
| 2 | Create `cmd/features`. Build a BM25 index over `title + " " + text` for every corpus doc, using the same tokenizer code. | `setup.sh` |
| 3 | Rank the top 100 docs for every query in the official **test** qrels and write **`runs/bm25_test.parquet`**. | `TestBM25Run` |
| 4 | Do the same for every query in all three splits and write **`features/ltr.parquet`**, with labels from the qrels and at least five `f_*` features. | `TestFeaturesSchema`, `TestFeaturesRows` |
| 5 | Create the DynamoDB table **`beacon-doc-features`** and write one item per corpus doc. Running the job twice must not fail. | `TestOnlineStoreTable`, `TestOnlineStoreItemCount`, `TestOnlineStoreDocLen` |
| 6 | Run `go run ./stages/runner` twice, then `lstk reset` and once more from empty. | everything, twice |
| 7 | Fill in `answers/s02.md`, including the DuckDB query over your feature table. | (reviewed by Claude) |
| 8 | Commit, push, and wait for CI to go green. Paste the commit link into the week 3 lesson's **Submit s02** box. | (reviewed by Claude) |

## Contract

### Tokenizer: `cmd/tokenize`

Reads lines on stdin. Writes one JSON array of strings per input line on stdout, in order. An empty result is `[]`.

1. Lowercase with Unicode rules.
2. A token is a maximal run of Unicode letters or decimal digits. Everything else splits: spaces, punctuation, symbols, `_`, `'`, `-`, `.`.
3. Drop the 33 Lucene English stopwords: `a an and are as at be but by for if in into is it no not of on or such that the their then there these they this to was will with`.
4. No stemming.

| In | Out |
|---|---|
| `What is a 401(k)?` | `["what","401","k"]` |
| `U.S. stocks` | `["u","s","stocks"]` |
| `Café Über` | `["café","über"]` |

All golden cases are in `testdata/tokenize.jsonl`. "Token count" below always means the length of this tokenizer's output.

### What must exist in LocalStack after `go run ./cmd/features`

| Resource | Requirement |
|---|---|
| `runs/bm25_test.parquet` | `query_id` string, `doc_id` string, `rank` int32, `score` double. Every query in the official FiQA **test** qrels (648). At most 100 rows per query, ranks 1, 2, 3… with no gaps, scores non-increasing with rank, no doc twice per query, every doc_id in the corpus. Index `title + " " + text`. |
| `features/ltr.parquet` | `query_id` string, `doc_id` string, `split` string (`train`, `dev` or `test`), `label` int32, and double feature columns named `f_*`. Required: `f_bm25`, `f_doc_len` (token count of `title + " " + text`), `f_query_len` (token count of the query), plus at least two more `f_*` of your choice. |
| ↳ candidates | For every query in the official qrels of all three splits (6,648), its BM25 top 100. `label` is the qrel score for judged pairs and 0 otherwise. No NaN or Inf anywhere. Test-split candidates are the same docs as the BM25 run: never add gold docs by hand. |
| DynamoDB `beacon-doc-features` | Partition key `doc_id` (S), no sort key. One item per corpus doc (57,638). Each item has `doc_len` (N), the token count of `title + " " + text`. Add more attributes if you like. |

The BM25 parameters are yours to choose. Reference points on FiQA test: k1=0.9, b=0.4 (Lucene/Anserini defaults) gives nDCG@10 = 0.235; k1=1.2, b=0.75 gives 0.238. Either clears the bar.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `setup.sh` | `go run ./cmd/features` exits 0 | Read the Detail column: it shows the last lines of your program's output |
| `TestTokenizerGolden` | Every golden case in `testdata/tokenize.jsonl`, one output line per input line | The message shows the input, your tokens and the expected tokens |
| `TestBM25Run` | Types, all 648 test queries, rank and score order, doc ids exist, **nDCG@10 ≥ 0.22** | Low nDCG: check the idf formula, length normalisation, and that the title is indexed |
| `TestFeaturesSchema` | Column types, the three required features, at least five `f_*` columns in all | The message names the column and its type |
| `TestFeaturesRows` | Every qrels query present with the right split, ≤ 100 candidates, labels match the official qrels, all features finite, **≥ 65% of test queries have a relevant doc among their candidates**, test candidates match the BM25 run (≥ 95%), and `f_doc_len` matches the contract tokenizer | A label mismatch usually means an id format problem (ids are strings) |
| `TestOnlineStoreTable` | The table exists with partition key `doc_id` (S) only | Check the key schema |
| `TestOnlineStoreItemCount` | A full scan counts 57,638 items | Did every batch write succeed? Retry unprocessed items. |
| `TestOnlineStoreDocLen` | For 20 docs picked deterministically from the corpus, `doc_len` equals the contract token count | Your feature job and your tokenizer disagree: use one tokenizer for both |

To look inside LocalStack yourself: `aws dynamodb describe-table --table-name beacon-doc-features`, `aws dynamodb get-item --table-name beacon-doc-features --key '{"doc_id":{"S":"3"}}'`, and DuckDB over a downloaded copy of the Parquet files.

## Rules

- Write your code in `cmd/` and `internal/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete. Write BM25 yourself rather than importing a search library: the point is to know what k1 and b do.
- Keep the endpoint out of your code, as in s01. `go.mod` already has the DynamoDB client.
- Leave `.beacon/stage` at `s02` until Claude has reviewed the stage.

## Review questions (`answers/s02.md`)

1. SageMaker Processing vs SageMaker Data Wrangler vs Glue DataBrew: which would you use for this feature job in real AWS, and why? Name the clue words that would point to each.
2. Feature Store online store vs offline store: what each is for, how they stay in sync, and how your DynamoDB table and Parquet file stand in for them. What does the online store need that your table doesn't have yet (think event time, record identifier, TTL)?
3. Which k1 and b did you pick? Explain what each one controls, and what you saw when you changed them.
4. Paste a DuckDB query over `features/ltr.parquet` and its output: the label distribution per split (rows, positives, positive rate). What does it tell you about class imbalance for s05?

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at three things. Is there exactly one tokenizer, shared by `cmd/tokenize` and `cmd/features`? Is the job safe to run twice (table exists, files overwritten)? Are DynamoDB batch writes retried when items come back unprocessed?
