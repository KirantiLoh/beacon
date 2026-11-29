# Stage s07: Pipeline

> **Exam task 3.3, automate and orchestrate ML workflows (CI/CD)** · weeks 9–10 · about two weekend build blocks (8–10 h): one for the Step Functions gate, one for the SageMaker Pipelines version and the answers
>
> Local stand-ins: LocalStack Step Functions and DynamoDB (free) in place of SageMaker Pipelines and Model Registry; SageMaker Pipelines local mode for the same gate. Model Registry, MWAA, CodePipeline/CodeBuild and deployment guardrails are theory this week.

## Your task

A new LTR model should replace the old one only when it is clearly better. Build that gate:

- a DynamoDB table, `beacon-model-registry`, that stands in for SageMaker Model Registry;
- a Step Functions **Standard** state machine, `beacon-ltr-pipeline`, that reads a candidate's metrics, compares them with the best approved model, and records the decision as a new registry version.

Both go in `infra/` and deploy through your `deploy/local.sh`. There is no new `setup.sh`: the s06 setup reruns your script, so it picks up everything you add.

Then build the same gate as a **SageMaker Pipelines** pipeline in local mode and paste its run into `answers/s07.md`.

When you finish, every s07 check in the stage report is ✅, and `answers/s07.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. **LocalStack and the four variables**, as in s01. In each terminal:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

2. **s06 is green.** Set `.beacon/stage` to `s07` and run `go run ./stages/runner`. s06 should pass and the s07 checks should fail with "no state machine named beacon-ltr-pipeline". That's the starting point.
3. **For step 6 only:** a Python environment with the SageMaker Python SDK, and Docker running. Pipelines local mode needs a `LocalPipelineSession` (the AWS docs page "Run pipelines using local mode" shows it). Record the SDK version you used in your answers.

## Steps

Work through these in order. Run `go run ./stages/runner` after each one.

| # | Do this | Turns green |
|---|---|---|
| 1 | Add the table `beacon-model-registry` to `infra/`. | `TestRegistryTable` |
| 2 | Add the state machine `beacon-ltr-pipeline` (type Standard) and its execution role. A single Pass state is enough for now. | `TestStateMachine` |
| 3 | Read `candidate_uri` from S3 and validate it. A bad candidate fails the execution before anything is written. | `TestGateRejectsBadInput` |
| 4 | Read the registry, decide, write the new version, and return the decision. | `TestGate` |
| 5 | Run it all again (`go run ./stages/runner` twice). Then `lstk reset` and run it from empty. | everything, twice |
| 6 | Build the same gate as a SageMaker Pipelines pipeline in local mode (see "Pipelines local mode" below). Run it twice: once Approved, once Rejected. | (reviewed by Claude) |
| 7 | Fill in `answers/s07.md`. | (reviewed by Claude) |
| 8 | Commit, push, and wait for CI to go green. Paste the commit link into the week 10 lesson's **Submit s07** box. | (reviewed by Claude) |

## Contract

### What must exist in LocalStack

| Resource | Requirement |
|---|---|
| DynamoDB `beacon-model-registry` | Partition key `model_group` (S), sort key `version` (N). |
| State machine `beacon-ltr-pipeline` | Type `STANDARD`. Each execution finishes in under 2 minutes. |

### Execution input and `metrics.json`

```json
{"candidate_uri": "s3://beacon-data/models/candidates/<id>/metrics.json"}
```

`metrics.json` is valid when it is a JSON object with `model_id` (non-empty string), `ndcg_at_10` (a JSON number) and `artifact_uri` (non-empty string). Extra fields are allowed.

### The gate (model group `beacon-ltr`)

| Situation | Decision |
|---|---|
| No version of `beacon-ltr` is `Approved` yet | `Approved` |
| `ndcg_at_10` ≥ best Approved `ndcg_at_10` + **0.005** | `Approved` |
| Anything else (worse, equal, or better by less than 0.005) | `Rejected` |

Every valid candidate writes **one new item**, Approved or Rejected:

| Attribute | Type | Value |
|---|---|---|
| `model_group` | S | `beacon-ltr` |
| `version` | N | highest existing version for the group + 1 (1 for the first) |
| `status` | S | `Approved` or `Rejected` |
| `model_id`, `artifact_uri` | S | copied from `metrics.json` |
| `ndcg_at_10` | N | copied from `metrics.json` |

Extra attributes (a timestamp, the execution ARN) are fine.

The execution **succeeds** with output `{"decision": "Approved", "version": 7}` (or `"Rejected"`).

A missing `metrics.json`, a file that isn't JSON, or a missing or non-numeric field → the execution **fails** (status `FAILED`) and writes nothing.

How the states do their work is your choice: Step Functions' AWS SDK service integrations for S3 and DynamoDB, a Lambda task, or a mix. Say which and why in your answers.

### Reruns

The registry keeps growing: the tests never delete items, and neither should you. Each test run reads the current best Approved first and builds its candidates relative to it.

### Pipelines local mode (step 6)

Local mode supports Processing, Training, Transform, Condition and Fail steps, and Model steps that only create a model. It does **not** support model registration. So build:

- a step that evaluates the candidate and writes the metrics as a JSON property file;
- a condition step with the same rule as above;
- on Approved, a model step that creates a model; on Rejected, a fail step.

Write down the registration step you would add on real SageMaker (model package group, approval status) instead of running it. Local mode pulls container images: a public image avoids an ECR login. Paste both runs' step list and statuses into your answers.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `TestRegistryTable` | The table exists with keys `model_group` (S) and `version` (N) | The message shows the keys it found |
| `TestStateMachine` | `beacon-ltr-pipeline` exists and is `STANDARD` | "no state machine": did `deploy/local.sh` apply your new `infra/`? |
| `TestGate` | Reads the registry. Uploads a candidate at best Approved + 0.01 (or 0.30 on an empty registry) → `Approved`, version max+1. Then one at that new best + 0.003 → `Rejected`, version max+1. Checks each item's attributes | "+0.003 Approved" means the margin is missing. A wrong version usually means you counted items instead of taking the max. For an execution that fails, run `aws stepfunctions get-execution-history --execution-arn <arn>` |
| `TestGateRejectsBadInput` | A missing file, non-JSON, no `ndcg_at_10`, and `ndcg_at_10` as a string: each execution is `FAILED` and the highest version is unchanged | "SUCCEEDED" means a bad candidate slipped through. "version went from N to N+1" means you wrote before validating |

Every execution the tests start gets up to 2 minutes. After that the test stops it and fails.

## Rules

- Write your code in `cmd/`, `internal/`, `infra/` and `deploy/`, and the Pipelines script anywhere outside `stages/` (for example `pipelines/`). **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete.
- No hard-coded endpoints or account ids. Build ARNs from Terraform references.
- Leave `.beacon/stage` at `s07` until Claude has reviewed the stage.

## Review questions (`answers/s07.md`)

1. SageMaker Pipelines vs Step Functions vs Amazon MWAA: when does each win? Give the clue words for each.
2. SageMaker Model Registry: what are the three approval statuses, and how does changing a model package to `Approved` trigger a deployment (which event, which service reacts)?
3. Deployment strategies for a SageMaker endpoint: blue/green with all-at-once, canary and linear traffic shifting, plus auto-rollback on CloudWatch alarms. Which would you use for the LTR re-ranker, and why?
4. Where would CodePipeline and CodeBuild fit around this gate? Sketch the flow from a git push to a model in production.
5. Paste your SageMaker Pipelines local-mode output for both runs, the SDK version, and the registration step you would add on real SageMaker.

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at four things. Is everything validated before anything is written? Is the new version written with a condition, so two executions at once can't both take the same version? Is the state machine's role least-privilege (one bucket prefix, one table)? Is the 0.005 margin defined in one place?
