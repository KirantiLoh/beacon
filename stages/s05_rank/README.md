# Stage s05: Rank

> **Exam tasks 2.2 train and refine (tuning, embedding optimisation), 2.3 evaluate (retrieval accuracy)** · week 7 · about two weekend build blocks (8–10 h): embedding the corpus takes a while on a laptop
>
> Local stand-ins: Ollama embeddings for Amazon Titan Text Embeddings, LocalStack OpenSearch k-NN for Amazon OpenSearch Service vector search, the open-source XGBoost library for SageMaker's built-in XGBoost, and your own tuning loop for SageMaker Automatic Model Tuning (AMT).

## Your task

In s02 you built BM25. Now beat it three ways and measure each one on the official FiQA test judgments:

| Run | What it is |
|---|---|
| `bm25` | Your s02 BM25, top 10 per query |
| `dense` | Embedding search: embed every corpus doc and every query with an Ollama embedding model, rank by vector similarity |
| `hybrid` | Reciprocal Rank Fusion (RRF) of your `bm25` and `dense` rankings |
| `ltr` | Learning to rank: XGBoost with a ranking objective (`rank:ndcg` or `rank:pairwise`) over your s02 features plus a dense-similarity feature. Train on `train`, tune on `dev`, predict `test` once. |

You also load the embeddings into an OpenSearch k-NN index, the way Beacon serves vector search in production.

CI has no Ollama, so you commit the four run files and your tuning log under `artifacts/s05/`. The test grades them against the official qrels it downloads itself.

When you finish, every s05 check in the stage report is ✅ (`TestOpenSearchIndex` shows ⏭️ in CI; run it locally), and `answers/s05.md` answers the review questions.

## Before you start (once)

1. **LocalStack running, with s01–s03 done.** `TestRunDocIDsInCorpus` reads `fiqa/corpus.parquet` (s01) and the OpenSearch check reads `clean/corpus.parquet` (s03). The usual exports:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

2. **Ollama reachable from WSL** with an embedding model pulled. `nomic-embed-text` is a good default; any embedding model is allowed. Read its model card: some models expect a task prefix on queries and documents, and skipping it costs nDCG.
3. **Check the stage report.** Run `go test ./stages/s05_rank/`. Every check fails with "does not exist yet". That's the starting point.

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Export the top 10 of your s02 BM25 run for every test query to `artifacts/s05/bm25.csv`. | `TestBM25Run`, `TestRunDocIDsInCorpus` |
| 2 | Embed the corpus (title + " " + text) and the test queries. Keep the vectors on disk so you embed only once. Write the top 10 by similarity to `artifacts/s05/dense.csv`. | `TestDenseRun` |
| 3 | Create the OpenSearch domain `beacon-search` in LocalStack and an index `beacon-docs` with a k-NN vector field `embedding`. Index every doc in `clean/corpus.parquet` with its vector. | `TestOpenSearchIndex` (local only: `BEACON_LOCAL=1`) |
| 4 | Fuse `bm25` and `dense` with RRF. Write `artifacts/s05/hybrid.csv`. | `TestHybridRun` |
| 5 | Add a dense-similarity feature to your s02 candidates (`features/ltr.parquet`). Train an XGBoost ranker on `train`. | (nothing yet) |
| 6 | Tune it: at least 8 trials, each scored by nDCG@10 on `dev`. Log them in `artifacts/s05/tuning.json`. | `TestTuning` |
| 7 | Retrain with the best trial's parameters, rank the test candidates once, write `artifacts/s05/ltr.csv`. | `TestLTRRun` |
| 8 | Run `BEACON_LOCAL=1 go test -v -run TestOpenSearchIndex ./stages/s05_rank/` and paste the output into `answers/s05.md`. Fill in the rest. | (reviewed by Claude) |
| 9 | Commit, push, and wait for CI to go green. Paste the commit link into the week-7 lesson's **Submit s05** box. | (reviewed by Claude) |

## Contract

### Run files

Every run file is a CSV with header `query_id,doc_id,rank`:

| Rule | Detail |
|---|---|
| Queries | Every query in the official FiQA **test** qrels (648 queries), and no others |
| Rows | Exactly 10 per query, ranks 1..10, each rank once, no doc twice for the same query |
| Ids | Strings, exactly as in `fiqa/queries.parquet` and `fiqa/corpus.parquet`. Every `doc_id` must exist in the corpus. |

| File | Run |
|---|---|
| `artifacts/s05/bm25.csv` | Your s02 BM25 |
| `artifacts/s05/dense.csv` | Ollama embeddings, any model |
| `artifacts/s05/hybrid.csv` | RRF of bm25 and dense |
| `artifacts/s05/ltr.csv` | XGBoost ranker, trained on train, tuned on dev |

### Tuning log `artifacts/s05/tuning.json`

```json
{
  "strategy": "random",
  "trials": [
    {"params": {"max_depth": 6, "eta": 0.1}, "dev_ndcg_at_10": 0.0}
  ],
  "best_index": 0
}
```

- `strategy`: one of `bayesian`, `random`, `grid`, `hyperband` (the AMT strategies).
- `trials`: at least 8, each with non-empty `params` and its `dev_ndcg_at_10` in [0, 1].
- `best_index`: the 0-based index of the trial with the highest `dev_ndcg_at_10`. It's the one you used for `ltr.csv`.

### OpenSearch (local only)

| Resource | Requirement |
|---|---|
| Domain `beacon-search` | Exists in LocalStack and has an endpoint. The test finds it with `DescribeDomain`. |
| Index `beacon-docs` | Setting `index.knn` = true. Field `embedding` of type `knn_vector` with your model's dimension. |
| Doc count | Equals the row count of `clean/corpus.parquet` from s03 |

### Thresholds (nDCG@10, official FiQA test qrels)

| Run | Bar | Where the bar comes from |
|---|---|---|
| bm25 | ≥ 0.22 | Our reference BM25 (k1 = 0.9, b = 0.4, the s02 tokenizer) scores 0.235 |
| dense | ≥ 0.25 | Published FiQA scores for small open embedding models are well above this |
| hybrid | ≥ bm25 + 0.03 | Fusion should add what BM25 misses |
| ltr | ≥ bm25 + 0.03 | A trained ranker should beat the BM25 order it reranks. It isn't required to beat hybrid: it only reorders BM25's candidates, while hybrid also brings in documents only the dense run found. Review question 2 asks you to explain your result. |

Your own bm25 number is the baseline for the last two rows, so a stronger BM25 raises the bar.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `TestBM25Run` | bm25.csv follows the run-file rules; nDCG@10 ≥ 0.22 | The message names the first bad row or missing query |
| `TestDenseRun` | dense.csv follows the rules; nDCG@10 ≥ 0.25 | Check the model card for query/document prefixes, and that you embed title + text |
| `TestHybridRun` | hybrid.csv follows the rules; beats your bm25 by 0.03 | Fuse ranks, not raw scores; fuse deeper lists than the top 10 |
| `TestLTRRun` | ltr.csv follows the rules; ≥ bm25 + 0.03 | Is the dense feature in? Did you group rows by query? Is dev nDCG in tuning.json much higher than test (leakage)? |
| `TestRunDocIDsInCorpus` | Every doc_id in your valid run files exists in `fiqa/corpus.parquet` | "can't read" means LocalStack is down or s01 hasn't run: `lstk start`, then `go run ./stages/runner` |
| `TestTuning` | tuning.json: a known strategy, ≥ 8 trials, best_index really is the best | The message names the field |
| `TestOpenSearchIndex` | Local only. The domain, the k-NN mapping and setting, the doc count | A first-time domain takes minutes to come up in LocalStack; rerun when `DescribeDomain` shows an endpoint |

## Rules

- Never use test qrels to train or tune. Train on `train`, choose with `dev`, look at `test` once per run.
- Commit run files and the tuning log, not embeddings or models (they are large; `.gitignore` already skips Parquet).
- Write it by hand, with no AI autocomplete. **Don't edit `stages/`**: CI runs the published copy.
- Leave `.beacon/stage` at `s05` until Claude has reviewed the stage.

## Review questions (`answers/s05.md`)

1. **Tuning strategy.** SageMaker AMT offers Bayesian, random, grid and Hyperband. Which did you use, and which would you pick for a 2-hour budget with 6 hyperparameters? Explain early stopping and warm start, and when each saves money.
2. **RRF vs LTR.** When is a fixed fusion rule good enough, and when is a trained ranker worth the extra pipeline? What does LTR need that RRF doesn't? Did your LTR beat your hybrid? Explain the result using the recall@100 of the candidates each one ranks.
3. **XGBoost objective.** Which objective did you use (`rank:ndcg`, `rank:pairwise`, or another), and why? What does query grouping do?
4. **Metrics.** nDCG@10 vs MRR vs recall@100: what each measures, and which one matters for (a) a search results page, (b) the retriever feeding a RAG prompt, (c) a candidate generator feeding a reranker.
5. **Your numbers.** A table of nDCG@10 for the four runs and the best trial's dev score.
6. **OpenSearch.** Paste the output of the local-only check.

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at three things. Is the test split kept out of training and tuning? Are embeddings computed once and cached, with the model name recorded? Does the indexing job batch its writes and survive a rerun without duplicating docs?
