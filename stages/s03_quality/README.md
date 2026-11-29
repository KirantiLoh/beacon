# Stage s03: Quality

> **Exam task 1.3, ensure data integrity and prepare data for modeling** · week 4 · about one and a half weekend build blocks (6–7 h), including about 1.5 h of labelling
>
> Local stand-ins: a Go cleaner and regex PII redaction in place of Amazon Comprehend PII detection, a Go quality gate in place of Glue Data Quality, and Label Studio in place of SageMaker Ground Truth (all free). Ground Truth, Comprehend and Clarify are theory this week.

## Your task

Real data is dirty. Before Beacon trains anything on the FiQA corpus, it needs clean rows, no personal data, a gate that blocks bad data from flowing downstream, and a small labelled set. Build three things and commit one:

- `cmd/clean`: drops empty and duplicate docs, redacts PII, and writes a report.
- `cmd/qualitygate`: checks a Parquet file against data-quality rules written in DQDL style (the Glue Data Quality rule language) and exits non-zero when any rule fails.
- `labels/intents.jsonl`: intent labels for at least 150 FiQA queries, made by you in Label Studio.

In real AWS, Comprehend's `DetectPiiEntities` (or a Glue job's sensitive-data detection) would find the PII. A Glue Data Quality ruleset would gate the table, and a Ground Truth labelling job would produce the labels. Clarify would measure bias in them before training.

When you finish, every s03 check in the stage report is ✅, and `answers/s03.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. **Finish s02.** s03 reads `fiqa/corpus.parquet` and `fiqa/queries.parquet` from s01. The runner runs the earlier setups first.
2. **Start LocalStack** (`lstk start`, then `lstk status`) and point every AWS call at it, in each terminal you test from:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

3. **Install Label Studio** (`pip install label-studio` or its Docker image) and check that `label-studio start` opens in your browser.
4. **Move to s03.** Set `.beacon/stage` to `s03` once Claude has passed s02. Run `go run ./stages/runner`. You should see `setup.sh ❌ cmd/clean does not exist yet`.

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Create `cmd/clean`. Read the corpus, drop empty and duplicate texts, write `clean/corpus.parquet` and its report (no redaction yet). | `setup.sh`, `TestCleanReport` |
| 2 | Add PII redaction for the four types in the contract. Run it on the fixture rows in `testdata/pii.jsonl` until every case passes. | `TestPIIRedaction`, `TestCleanCorpus` |
| 3 | Create `cmd/qualitygate` with the five rules below. | `TestQualityGateCleanCorpus`, `TestQualityGateGoodFixture`, `TestQualityGateBadFixture` |
| 4 | Export at least 150 queries from `fiqa/queries.parquet` (sample across topics), label them in Label Studio with the intents below, and commit the export as `labels/intents.jsonl`. | `TestIntentLabels` |
| 5 | Run `go run ./stages/runner` twice, then `lstk reset` and once more from empty. | everything, twice |
| 6 | Fill in `answers/s03.md`. | (reviewed by Claude) |
| 7 | Commit, push, and wait for CI to go green. Paste the commit link into the week 4 lesson's **Submit s03** box. | (reviewed by Claude) |

## Contract

### Cleaner: `go run ./cmd/clean [-in s3://beacon-data/<key>] [-out s3://beacon-data/<key>]`

Defaults: `-in s3://beacon-data/fiqa/corpus.parquet`, `-out s3://beacon-data/clean/corpus.parquet`. In this order:

1. Drop rows whose `text` is empty after trimming whitespace.
2. Drop exact duplicate texts. Compare trimmed text. Keep the first occurrence in input order.
3. Redact PII in `text`. `doc_id` and `title` pass through unchanged.

The output has the same schema as the input (`doc_id`, `title`, `text`, all strings). Next to it, write `<out without .parquet>.report.json` (so `clean/corpus.report.json`):

```json
{"rows_in": 0, "rows_out": 0, "dropped_empty": 0, "dropped_duplicate": 0,
 "redactions": {"EMAIL": 0, "PHONE": 0, "SSN": 0, "CARD": 0}}
```

`redactions` counts placeholders written, one per redacted match. Include all four keys, even at 0.

On the real corpus: rows_in 57,638, dropped_empty 38, rows_out **57,598** (the distinct non-empty trimmed texts), so dropped_duplicate 2.

### PII

Replace each match with its placeholder:

| Placeholder | What it matches |
|---|---|
| `[EMAIL]` | Email addresses |
| `[PHONE]` | US phone numbers: `(555) 123-4567`, `555-123-4567`, `555.123.4567`, `+1 555 123 4567` |
| `[SSN]` | US Social Security numbers: `123-45-6789` |
| `[CARD]` | Card numbers of 13–19 digits, contiguous or in groups split by spaces or dashes, that pass the Luhn check |

These must survive untouched: `$5,000`, `401(k)`, `2019-03-04`, `Q3 2020`, `1.5%`, `account 12345`, `ISIN US0378331005`, and a 16-digit number that fails the Luhn check. The fixture `testdata/pii.jsonl` has every case: `absent` strings must be gone from the output and `present` strings (placeholders and controls) must remain.

### Quality gate: `go run ./cmd/qualitygate -in s3://beacon-data/<key>`

Prints one JSON object on stdout and nothing else:

```json
{"passed": false, "rules": [{"name": "IsUnique \"doc_id\"", "passed": false, "detail": "1 duplicate value"}]}
```

Exit 0 if every rule passed, 1 if not. The rule names must be exactly these strings:

| Rule | Passes when |
|---|---|
| `RowCount > 0` | The file has at least one row |
| `IsComplete "doc_id"` | No `doc_id` is empty |
| `IsUnique "doc_id"` | No `doc_id` appears twice |
| `IsComplete "text"` | No `text` is empty after trimming |
| `ColumnLength "text" <= 100000` | No `text` is longer than 100,000 characters |

`detail` is free text for humans. Extra rules of your own are fine.

### Intent labels: `labels/intents.jsonl`

One JSON object per line, `{"query_id": "...", "intent": "..."}`, one line per query. At least 150 queries from `fiqa/queries.parquet`, at least 5 distinct intents used, and no intent on more than 60% of the rows. Pick the intent that fits the question's main goal:

| Intent | Use it for |
|---|---|
| `invest` | Choosing, buying, holding or valuing investments: stocks, funds, ETFs, bonds, options, crypto |
| `retirement` | Saving for or living on retirement: 401(k), IRA, Roth, pensions |
| `tax` | How income, gains or accounts are taxed; filing, deductions, tax forms |
| `debt` | Loans, mortgages, credit cards, student debt, credit scores |
| `banking` | Bank accounts, transfers, cheques, fees, currency exchange, payments |
| `insurance` | Health, life, car, home or other insurance, and claims |
| `business` | Running a company or being self-employed: bookkeeping, payroll, incorporation, invoicing |
| `other` | Anything else: budgeting, careers, economics, general questions |

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `setup.sh` | `go run ./cmd/clean` exits 0 on the real corpus | Read the Detail column: it shows the last lines of your program's output |
| `TestCleanReport` | The report's keys, rows_in, dropped_empty = 38, rows_out = distinct non-empty texts (computed by the test from the s01 corpus), and the counts add up | Trim before comparing; keep the first copy, not the last |
| `TestCleanCorpus` | String columns, exactly the expected doc_ids kept, no empty text, titles unchanged, and the report's redaction counts equal the new placeholders in the output | A wrong doc_id means you kept a later duplicate |
| `TestPIIRedaction` | The test uploads `testdata/pii.jsonl` as `fixtures/s03/pii.parquet`, runs your cleaner with `-in`/`-out`, and checks every `absent` and `present` string, plus the fixture's report | The message names the row, the string and your output |
| `TestQualityGateCleanCorpus` | `clean/corpus.parquet` passes every rule, exit 0 | Read the `detail` of the failing rule |
| `TestQualityGateGoodFixture` | A small good file (one text exactly 100,000 characters long) passes, exit 0 | Check the `<=` boundary |
| `TestQualityGateBadFixture` | A file with a duplicate id, an empty id, a blank text and a 100,001-character text exits 1, with exactly those four rules failed and `RowCount > 0` passed | Rule names must match the table exactly |
| `TestIntentLabels` | ≥ 150 distinct known query_ids, allowed intents only, ≥ 5 intents, none over 60% | The message names the line |

To look inside LocalStack yourself: `aws s3 cp s3://beacon-data/clean/corpus.report.json -` with the exports from "Before you start" set.

## Rules

- Write your code in `cmd/` and `internal/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete. Any Go libraries are fine.
- Label the intents yourself. Don't use an LLM to pre-label them: s04 and s09 compare against LLMs, and that comparison means nothing if the labels came from one.
- Keep the endpoint out of your code, as in s01.
- Leave `.beacon/stage` at `s03` until Claude has reviewed the stage.

## Review questions (`answers/s03.md`)

1. Design this labelling job in SageMaker Ground Truth. Which workforce (Mechanical Turk, private, or vendor) and why? How many workers per item, and how are their answers consolidated? Would automated data labeling (active learning) help at 150 items, or at 6,648? What would Augmented AI (A2I) add?
2. Clarify computes pre-training bias metrics. Name the two metrics below, give their formulas, and compute both by hand for this table. Say what each value means.

   | Facet group | Queries | Labelled `tax` |
   |---|---|---|
   | a: mentions a US account type (401(k), IRA, HSA…) | 120 | 48 |
   | d: no US account type | 30 | 6 |

   Metric 1 compares how many samples each group has (Class Imbalance, CI). Metric 2 compares the positive-label rates of the two groups (Difference in Proportions of Labels, DPL).
3. Comprehend PII detection vs your regexes: what does each catch and miss (names and addresses, context, languages)? What do redaction and masking modes look like in Comprehend, and where in the pipeline would you call it (Glue job, Lambda on S3 events, Firehose transformation)?
4. Glue Data Quality (DQDL rulesets, recommendations, results in CloudWatch and EventBridge) vs Deequ on EMR or Spark vs your gate: when would you pick each? How would a failed gate stop a pipeline in AWS?

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at three things. Are the PII patterns readable and each one tested by a fixture row? Is cleaning one pass whose report counts come from the same code that drops and redacts rows? Does the gate keep rules as data (a name, a check, a detail) rather than a chain of if-statements?
