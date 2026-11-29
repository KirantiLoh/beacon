# Stage s06: Deploy

> **Exam tasks 3.1 and 3.2, choose deployment infrastructure and create it with code** · week 8 · about two weekend build blocks (8–10 h): one for Terraform and the Lambda, one for search quality and latency
>
> Local stand-ins: LocalStack Lambda and API Gateway REST (free), Terraform through `tflocal`. SageMaker endpoints (real-time, serverless, async) and batch transform are theory this week.

## Your task

Beacon's BM25 search becomes a public API. Build it as code:

- a Go **Lambda** function, `beacon-search`, that answers search queries over the FiQA corpus;
- a **REST API** (API Gateway v1), `beacon-api`, with a stage `dev` and one route, `GET /search`;
- the Terraform for both in `infra/`, and a script, `deploy/local.sh`, that builds the function and applies the Terraform to LocalStack.

In March the same `infra/` deploys to real AWS with `terraform` instead of `tflocal`. Write it with that in mind.

When you finish, every s06 check in the stage report is ✅, and `answers/s06.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. **LocalStack and the four variables**, as in s01. In each terminal:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

2. **Install Terraform** (HashiCorp's apt repo, for Ubuntu on WSL):

   ```bash
   wget -O- https://apt.releases.hashicorp.com/gpg | sudo gpg --dearmor -o /usr/share/keyrings/hashicorp-archive-keyring.gpg
   echo "deb [signed-by=/usr/share/keyrings/hashicorp-archive-keyring.gpg] https://apt.releases.hashicorp.com $(lsb_release -cs) main" | sudo tee /etc/apt/sources.list.d/hashicorp.list
   sudo apt update && sudo apt install terraform
   terraform version
   ```

3. **Install tflocal**, the wrapper that points Terraform's AWS provider at LocalStack:

   ```bash
   sudo apt install pipx && pipx ensurepath   # skip if you have pipx
   pipx install terraform-local
   tflocal version
   ```

   `tflocal` takes the same arguments as `terraform`. CI installs both the same way (see `.github/workflows/stage.yml`).

4. **Check the stage report.** Set `.beacon/stage` to `s06` and run `go run ./stages/runner`. You should see `setup.sh ❌ deploy/local.sh does not exist yet`. That's the starting point.

## Steps

Work through these in order. Run `go run ./stages/runner` after each one.

| # | Do this | Turns green |
|---|---|---|
| 1 | Write `deploy/local.sh` (contract below) and a minimal `infra/` with only the AWS provider. Run it twice. | `setup.sh`, `TestNoDrift` |
| 2 | Add the Lambda `beacon-search` and its execution role. A handler that returns a fixed 200 is enough for now. | (nothing yet) |
| 3 | Add the REST API `beacon-api`: resource `/search`, method `GET`, Lambda proxy integration, a deployment and the stage `dev`. Give API Gateway permission to invoke the function. | `TestAPIExists` |
| 4 | Validate `q` and `k` and return 400s. | `TestBadRequests` |
| 5 | Load the corpus from S3 and answer with BM25 (your s02 tokenizer and scorer). | `TestSearchSchema`, `TestSearchQuality` |
| 6 | Size the function: memory, timeout, and how much work happens per request vs once per environment. | `TestLoadSmoke` |
| 7 | Run it all again (`go run ./stages/runner` twice). Then `lstk reset` and run it from empty. | everything, twice |
| 8 | Fill in `answers/s06.md`. | (reviewed by Claude) |
| 9 | Commit, push, and wait for CI to go green. Paste the commit link into the week 8 lesson's **Submit s06** box. | (reviewed by Claude) |

## Contract

### `deploy/local.sh`

`setup.sh` runs `bash deploy/local.sh` from the repo root, with the four variables set. The script must:

1. Build the Lambda for Linux. Go runs on Lambda's OS-only runtime, `provided.al2023`: the executable must be named `bootstrap`, built for `GOOS=linux` with `CGO_ENABLED=0`, for the architecture you declare on the function (`x86_64` matches CI and WSL), and zipped.
2. Run `tflocal init -input=false` and then `tflocal apply -auto-approve -input=false` in `infra/`.
3. Exit non-zero on any failure (`set -euo pipefail`), never prompt, and be safe to rerun: a second run changes nothing.

Keep Terraform state out of git: ignore `.terraform/` and `*.tfstate*`. CI starts LocalStack empty on every run, so a committed state file would describe resources that don't exist.

### What must exist in LocalStack

| Resource | Requirement |
|---|---|
| Lambda `beacon-search` | Runtime `provided.al2023`. The default timeout (3 s) and memory (128 MB) are too small for an index over 57,638 docs: choose your own. |
| REST API `beacon-api` | Exactly one with that name. Resource `/search`, method `GET`, integration of type `AWS_PROXY` with `beacon-search`. |
| Stage `dev` | Deployed, so the API serves traffic. |

Inside a LocalStack Lambda, `AWS_ENDPOINT_URL` is already set to LocalStack, so the function reads `s3://beacon-data` with the same code that runs on real AWS. Keep S3 path-style, as in s01. Index `fiqa/corpus.parquet` or your `clean/corpus.parquet` from s03, title + " " + text.

### `GET /search`

| Request | Response |
|---|---|
| `q` = query text, non-empty after trimming. `k` = integer 1–50, default 10. | `200` `{"query": "<q as sent>", "results": [{"rank": 1, "doc_id": "...", "score": 12.3}, ...]}` |
| | Exactly `k` results, or fewer only when fewer docs match. Ranks are 1, 2, 3, ... Scores never increase down the list. Every `doc_id` is in `fiqa/corpus.parquet`. |
| `q` missing, empty or blank; `k` not an integer, < 1 or > 50 | `400` `{"error": "<what was wrong>"}` |

Bodies are JSON. With proxy integration your handler sets the status code itself.

### Invoke URL

The tests find the API id by name and call LocalStack's path-based URL, which needs no DNS:

```text
$AWS_ENDPOINT_URL/_aws/execute-api/<api-id>/dev/search?q=roth+ira&k=5
```

LocalStack also serves `http://<api-id>.execute-api.localhost.localstack.cloud:4566/dev/search` (host-based, the format LocalStack recommends). The older `$AWS_ENDPOINT_URL/restapis/<api-id>/dev/_user_request_/search` is deprecated since LocalStack 4.0. Find the id with:

```bash
aws apigateway get-rest-apis --query "items[?name=='beacon-api'].id" --output text
```

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `setup.sh` | `bash deploy/local.sh` exits 0 | Read the Detail column: it shows the last lines of the build or `tflocal` output |
| `TestAPIExists` | One REST API `beacon-api` with stage `dev`, and `GET /search` integrates with `beacon-search` | "no stage": you created the deployment but not the stage. "2 REST APIs": state was lost; `lstk reset` and redeploy |
| `TestBadRequests` | Missing, empty and blank `q`; `k` of 0, 51, -3, `abc`, `2.5`: each returns 400 with a non-empty `error` | The message names the case |
| `TestSearchSchema` | No `k`, and k = 1, 5, 50: the right count, ranks, falling scores, real doc ids, `query` echoed | A 502 or 500 means the handler panicked or returned a malformed proxy response: check the function's logs (`aws logs tail /aws/lambda/beacon-search`) |
| `TestSearchQuality` | nDCG@10 ≥ **0.18** over the first 100 FiQA test queries (ids sorted as strings, `10034` up to `2183`; text from `fiqa/queries.parquet`; gold from the official qrels) | BM25 with k1=0.9, b=0.4 over title + text scores 0.275 here. Below 0.18 usually means text is missing from the index or the tokenizer differs from s02 |
| `TestLoadSmoke` | After a warm-up burst of 10 concurrent requests, 100 requests at concurrency 10 all return 200, with p95 < **5 s** | Slow p95 means work is repeated per request. A failed warm-up means the cold start took too long or ran out of memory |
| `TestNoDrift` | `tflocal plan -detailed-exitcode` in `infra/` exits 0 right after `deploy/local.sh` applied it | Exit 2 means the plan wants changes: look for values that change on every run (timestamps, unstable zip hashes). It skips on your laptop if `tflocal` is not on PATH; CI always runs it |

## Rules

- Write your code in `cmd/`, `internal/`, `infra/` and `deploy/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete. Any Go libraries and Terraform providers are fine.
- No hard-coded endpoints or account ids in `infra/` or the Lambda: `tflocal` handles LocalStack, plain `terraform` handles real AWS in March.
- Leave `.beacon/stage` at `s06` until Claude has reviewed the stage.

## Review questions (`answers/s06.md`)

1. For each Beacon model (BM25 search, the s04 sentiment classifier, the s05 LTR re-ranker, a nightly re-score of the whole corpus), pick a SageMaker inference option: real-time, serverless, asynchronous or batch transform. Give the clue words that decide each (baseline Q17).
2. Lambda vs a SageMaker real-time endpoint for BM25: compare cost at idle, scaling, payload and time limits, and model size limits. When would you move to SageMaker?
3. Cold starts: what happens in the init phase, your `TestLoadSmoke` p50 and p95, how long the first request after a deploy took, and when provisioned concurrency (or SnapStart, or SageMaker serverless's provisioned concurrency) is worth paying for.
4. Terraform vs CloudFormation vs CDK: what each is, and which the exam expects for "infrastructure as code on AWS with minimal effort".
5. How does this `infra/` port to real AWS in March? List what changes (provider config, state backend, IAM, the Lambda permission's source ARN) and what stays the same.

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at five things. Does `deploy/local.sh` converge on a rerun? Is the Lambda role least-privilege (read one bucket, write its own logs)? Is the Lambda permission scoped to this API? Is the index built once per environment, not per request? Would `infra/` apply to real AWS without edits beyond variables?
