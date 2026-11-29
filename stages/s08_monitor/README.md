# Stage s08: Monitor

> **Exam tasks 4.1–4.3, monitor, secure and keep costs down** · weeks 11–12 · about two weekend build blocks (8–10 h)
>
> Local stand-ins: a Go drift watchdog in place of SageMaker Model Monitor, plus LocalStack CloudWatch, EventBridge, KMS and IAM (all free).

## Your task

Beacon is live. Now it has to notice when its traffic changes, react to that, and be locked down. Build three things:

- **`cmd/watchdog`**, a drift detector. It compares the query-length distribution of recent query logs with a baseline, using the Population Stability Index (PSI), and publishes the result to CloudWatch.
- **A drift loop.** A CloudWatch alarm on that metric, and an EventBridge rule that starts the s07 retraining pipeline when the alarm fires.
- **A security baseline.** The data bucket is encrypted with your own KMS key and blocks public access, and every Beacon IAM role passes a least-privilege lint.

In real AWS, Model Monitor would run a data-quality job on a schedule against a baseline from training data. Your watchdog is the same idea with one feature.

When you finish, every s08 check in the stage report is ✅ (or skipped with the message described below), and `answers/s08.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. s01–s07 pass. `.beacon/stage` says `s08`.
2. Start LocalStack (`lstk start`) and point every AWS call at it:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

3. There is no new `setup.sh`. The s06 setup reruns your `deploy/local.sh`, so the alarm, rule, key and policies go in `infra/` next to the s06 and s07 resources.
4. Run `go run ./stages/runner`. The s08 checks fail with "does not exist yet" or "not found". That's the starting point.

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Build `cmd/watchdog`: read the baseline Parquet and every object under the current prefix, compute PSI as the contract says, and print the result. Reuse your s02 tokenizer. | `TestWatchdogPSI` |
| 2 | Make the watchdog publish the PSI to CloudWatch, namespace `Beacon`, metric `QueryLengthPSI`. | `TestPSIMetricInCloudWatch` |
| 3 | Add the alarm `beacon-query-drift` to `infra/`. | `TestDriftAlarm` |
| 4 | Add the EventBridge rule `beacon-drift-retrain`, its target (the s07 state machine) and a role EventBridge can assume. | `TestDriftRule`, `TestDriftTriggersPipeline` |
| 5 | Create a KMS key with alias `alias/beacon-data` and make it the bucket's default encryption. | `TestBucketEncryption` |
| 6 | Turn on all four Block Public Access settings for the bucket. | `TestBlockPublicAccess` |
| 7 | Tighten every `beacon-*` role until the lint passes. Expect to rewrite some s06/s07 policies. | `TestIAMLeastPrivilege` |
| 8 | Run the runner twice in a row, then `lstk reset` and run it from empty. It must pass every time. | everything, twice |
| 9 | Fill in `answers/s08.md`. Commit, push, wait for CI, and paste the commit link into the lesson's **Submit s08** box. | (reviewed by Claude) |

## Contract

### `cmd/watchdog`

```bash
go run ./cmd/watchdog -baseline s3://beacon-data/<key> -current s3://beacon-data/<prefix>
```

| Input | Format |
|---|---|
| `-baseline` | One Parquet file with a string column `text`, one query per row |
| `-current` | Every object under the prefix. Each holds JSON lines, one object per line, with a string field `query`. Other fields may be present. |

**PSI of query length:**

- Query length = the number of tokens under the s02 tokenizer: Unicode lowercase; tokens are maximal runs of Unicode letters or decimal digits; drop the 33 Lucene English stopwords; no stemming.
- Six bins by length: `1–3`, `4–6`, `7–9`, `10–14`, `15–24`, `25+`. A query with 0 tokens counts in the first bin.
- For each bin, b = baseline share and c = current share. Floor both at 0.0001 (so an empty bin counts as 0.0001).
- PSI = Σ over bins of (c − b) · ln(c / b).

**Output and side effects:**

- The last line on stdout is `{"psi": <number>, "drift": <bool>}`, where drift = psi > 0.2. Logs go to stderr.
- It calls `PutMetricData` with namespace `Beacon`, metric `QueryLengthPSI`, value = psi. Dimensions are up to you, but the alarm must use the same ones.
- It exits 0, drift or not. A non-zero exit means the watchdog itself broke.

**Test data.** The test uploads its own fixtures to `s3://beacon-data/fixtures/s08/`, so it never depends on your earlier outputs:

| Fixture | What | Reference PSI |
|---|---|---|
| `baseline.parquet` | All 5,500 FiQA **train** queries (official qrels), built by the test from Hugging Face | |
| `nodrift/` (2 objects) | 216 FiQA test queries | 0.0092 |
| `drift/` (2 objects) | 250 long queries, each two FiQA dev queries pasted together | 3.8373 |

The test computes the reference PSI itself and accepts yours within **±0.01**. The baseline has no query of 25+ tokens, so the 0.0001 floor matters: get it exactly right.

### Drift loop (in `infra/`)

| Resource | Requirement |
|---|---|
| CloudWatch alarm `beacon-query-drift` | Metric `Beacon` / `QueryLengthPSI`, same dimensions as the watchdog publishes, threshold `0.2`, `GreaterThanThreshold` |
| EventBridge rule `beacon-drift-retrain` | Event pattern: `source` `aws.cloudwatch`, `detail-type` `CloudWatch Alarm State Change`, `resources` = the alarm's ARN, `detail.state.value` `ALARM` |
| Rule target | The state machine `beacon-ltr-pipeline` (s07), with a `RoleArn`. Name that role `beacon-...` so the IAM lint covers it. |

The end-to-end check sets the alarm to OK, then ALARM, and waits up to 60 s for a new execution of `beacon-ltr-pipeline`. The alarm event isn't a valid pipeline input, so that execution may fail. That's fine: the check only looks for it to start. If LocalStack doesn't deliver the event, the check is **skipped** with a message, not failed. The wiring checks cover that case.

### Security

| Resource | Requirement |
|---|---|
| Bucket `beacon-data` default encryption | `aws:kms` with the key behind `alias/beacon-data`. SSE-S3 or the AWS-managed `aws/s3` key doesn't count. |
| Bucket Block Public Access | All four settings true |
| Every IAM role named `beacon-*` (at least one) | Inline and customer-managed policies: no `"Action": "*"` and no `"<service>:*"`. No `"Resource": "*"`, except for actions that have no resource-level permissions: `cloudwatch:PutMetricData`, `xray:PutTraceSegments`, `xray:PutTelemetryRecords`. No attached AWS managed policy whose name contains `FullAccess` or `AdministratorAccess`. |

Only `Allow` statements are linted. Prefix wildcards like `s3:Get*` pass the lint, but you should still be able to defend them in review.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `TestWatchdogPSI` | Both fixture sets: exit 0, the JSON line, psi within 0.01 of the reference, the right drift flag | A small error is usually the tokenizer or a bin edge. A large error on `drift` is usually the floor. |
| `TestPSIMetricInCloudWatch` | `Beacon/QueryLengthPSI` exists and has a datapoint above 0.5 from the last 15 minutes | The watchdog didn't call PutMetricData, or sent it to the wrong namespace or name |
| `TestDriftAlarm` | Alarm metric, threshold, comparison, and dimensions that match a published metric | The message names the field |
| `TestDriftRule` | Event pattern fields, target ARN, target role | The message names the missing field. Patterns match on lists: `["ALARM"]`. |
| `TestDriftTriggersPipeline` | Alarm → EventBridge → a new pipeline execution within 60 s | Skipped if LocalStack drops the event. Failing means a prerequisite (alarm, state machine) is missing. |
| `TestBucketEncryption` | Default encryption is aws:kms with the `alias/beacon-data` key | The message says what the bucket uses instead |
| `TestBlockPublicAccess` | All four flags are true | |
| `TestIAMLeastPrivilege` | The lint above, over every `beacon-*` role | Each message names the role, the policy and the action |

To look yourself: `aws cloudwatch list-metrics --namespace Beacon`, `aws cloudwatch describe-alarms --alarm-names beacon-query-drift`, `aws events describe-rule --name beacon-drift-retrain`, `aws s3api get-bucket-encryption --bucket beacon-data`.

## Rules

- Write your code in `cmd/`, `internal/`, `infra/` and `deploy/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete.
- Everything must be safe to rerun: the runner applies `infra/` on every run.
- No hard-coded endpoint. In March the same watchdog and the same `infra/` run against real AWS.
- Leave `.beacon/stage` at `s08` until Claude has reviewed the stage.

## Review questions (`answers/s08.md`)

1. Name SageMaker Model Monitor's four monitor types. Which one does your watchdog imitate, what does it need as a baseline, and how would you schedule it in real AWS?
2. A Lambda behind API Gateway is slow on some requests. When would you reach for X-Ray, CloudTrail, or CloudWatch Lambda Insights? Give the clue words for each.
3. Write the KMS key policy for `alias/beacon-data`: who administers the key, and which roles may use it? Then design the VPC endpoints that let Beacon's Lambda reach S3, DynamoDB, KMS and CloudWatch without going over the internet. Say which endpoints are gateway and which are interface.
4. Make a cost table for Beacon on real AWS: hosting each model (Lambda, a real-time endpoint, a serverless endpoint, batch transform), plus training. Where would Savings Plans help, and where would managed spot training help?

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at four things. Does the watchdog read every object under the prefix, and handle an empty prefix with a clear error? Are the metric and alarm dimensions consistent? Is every policy scoped to the ARNs it needs? Is the key and encryption config in `infra/`, not set by hand?
