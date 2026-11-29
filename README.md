# Beacon

A financial Q&A search and NLP engine, hand-written in Go, built stage by stage as a study project for the **AWS Certified Machine Learning Engineer – Associate (MLA-C02)** exam.

Beacon retrieves posts from BEIR FiQA-2018 with BM25 and dense vectors, reranks them with a learning-to-rank model, tags each query's intent and each answer's sentiment, and writes cited answers behind a guardrail. It is built locally for free (LocalStack, SageMaker local mode, Ollama), then ported to real AWS.

## Start here

**Current stage: s01 Ingest.** Read [`stages/s01_ingest/README.md`](stages/s01_ingest/README.md). Every stage folder has a brief like it: your task, one-time setup, steps that each turn a check green, the contract, what each check means, and the review questions. `.beacon/stage` names the stage you're on. The same brief is in that week's lesson.

## How the stages work

This repo works like a "build your own X" course. Every push runs the published tests for each stage up to the one named in `.beacon/stage`, against LocalStack in GitHub Actions. The run summary shows a pass/fail table for every check.

| Stage | Topic | Exam task |
|---|---|---|
| s01 | Ingest: S3, Parquet, Firehose | 1.1 |
| s02 | Text features: tokenizer, BM25, learning-to-rank features | 1.2 |
| s03 | Labels, PII and data quality | 1.3 |
| s04 | Classify four ways | 2.1–2.3 |
| s05 | Rank: OpenSearch k-NN, RRF, XGBoost learning-to-rank | 2.2–2.3 |
| s06 | Deploy: Lambda + API Gateway, endpoints, IaC | 3.1–3.2 |
| s07 | Pipeline and CI/CD | 3.3 |
| s08 | Monitor, cost, security | 4.1–4.3 |
| s09 | GenAI layer: RAG, guardrails | 2.x |
| p1 | Port data and search to real AWS (review only) | 1.1, 3.1–3.2, 4.3 |
| p2 | Port training and deployment to SageMaker AI (review only) | 2.2–2.3, 3.1, 3.3, 4.1–4.2 |
| p3 | Port the GenAI layer to Bedrock, then tear down (review only) | GenAI, 4.1, 4.3 |

Every stage is published under `stages/`: a brief (`README.md`) and black-box tests: contracts, fixtures and metric thresholds. Later stages sit there untouched until `.beacon/stage` reaches them. Their thresholds may be recalibrated before you start them. Port stages `p1`–`p3` have a brief but no tests: real AWS credentials never go into CI. **Don't edit `stages/`.** Move to the next stage by changing `.beacon/stage` once the current one is green and reviewed. Written answers for each stage go in `answers/`.

## Setup

1. Create a free LocalStack account (Hobby plan, non-commercial) and copy your auth token.
2. Add it as the repo secret `LOCALSTACK_AUTH_TOKEN` (Settings → Secrets and variables → Actions), or run `gh secret set LOCALSTACK_AUTH_TOKEN`.
3. Locally: start Docker, run `lstk start`, export the four LocalStack variables (see the stage brief), then `go run ./stages/runner`.

## Layout

```
.beacon/stage      current stage
stages/            published briefs, tests and runner (don't edit)
cmd/  internal/    your Go code
infra/  deploy/    your Terraform and deploy script (s06+)
labels/            your committed labels (s03)
artifacts/sNN/     outputs CI can't produce (LLM, Ollama, SageMaker local mode), committed for grading (s04+)
answers/           written answers per stage
```

Some checks are **local-only** (they need Ollama or a running OpenSearch). They show as SKIP in CI. Run them with `BEACON_LOCAL=1 go run ./stages/runner` and paste the output into your answers.

The first push is expected to fail. Stage s01 starts red until you write `cmd/ingest`.
