# Stage s04: Classify

> **Exam tasks 2.1 choose a modelling approach, 2.2 train and refine, 2.3 evaluate** · week 6 · about one weekend build block (4–5 h)
>
> Local stand-ins: fastText for SageMaker BlazingText, the open-source XGBoost library for SageMaker's built-in XGBoost, and the Claude API (`claude-haiku-5-5`) for Bedrock. All free except a few cents of API calls.

## Your task

Beacon tags financial news sentences as **negative**, **neutral** or **positive**. Solve the same task four ways and compare them the way the exam does: on quality, cost, latency and effort.

| Method | What it is | Real AWS service it stands in for |
|---|---|---|
| `fasttext` | fastText supervised classifier | SageMaker BlazingText (text classification mode) |
| `xgboost` | Bag-of-words or TF-IDF features, then XGBoost | SageMaker built-in XGBoost |
| `llm_zero_shot` | Claude with instructions only | Bedrock prompting |
| `llm_few_shot` | Claude with instructions plus labelled examples from **train** | Bedrock prompting |

Each method predicts the 456 test sentences. You commit the predictions under `artifacts/s04/`. CI can't call Claude or train your models, so it grades the committed files against gold labels that the test builds from the source dataset.

When you finish, every s04 check in the stage report is ✅, and `answers/s04.md` answers the review questions.

## Before you start (once)

1. **No LocalStack needed for this stage.** The runner still runs it after s01–s03, so keep LocalStack up for the full report. If you test from a terminal, the usual exports still apply:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

2. **Set `ANTHROPIC_API_KEY`** in the terminal you run the LLM methods from. Use model `claude-haiku-5-5` for both LLM methods. Never commit the key.
3. **Install Python tooling** for fastText and XGBoost (for example `uv`). These two methods can be Python. Write the LLM classifier in Go with the Anthropic Go SDK, because in March you swap its client for the Bedrock one.
4. **Check the stage report.** Run `go test ./stages/s04_classify/`. `TestPhraseBankSplit` is green from the start: it is the split you must reproduce. Everything else fails with "does not exist yet". That's the starting point.

**Licence.** Financial PhraseBank (Malo et al., 2014) is licensed CC BY-NC-SA 3.0: non-commercial use, with attribution. Don't commit the dataset. Commit only your predictions (ids and labels).

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Download the dataset, build the ids and the train/test split exactly as in the contract. Confirm you get 456 test rows: 62 negative, 279 neutral, 115 positive. | `TestPhraseBankSplit` (already green: match it) |
| 2 | Train fastText on train, predict test, write `artifacts/s04/fasttext.csv`. With default hyperparameters it scored about 0.52 when we measured it. Tune on a slice of train, never on test. | `TestFastText` |
| 3 | Train XGBoost on bag-of-words or TF-IDF features of train. Write `artifacts/s04/xgboost.csv`. | `TestXGBoost` |
| 4 | Zero-shot: ask Claude for one label per test sentence. Make the output easy to parse, and handle a reply that isn't one of the three labels. Write `artifacts/s04/llm_zero_shot.csv`. | `TestLLMZeroShot` |
| 5 | Few-shot: the same, plus a handful of labelled examples picked from **train**. Write `artifacts/s04/llm_few_shot.csv`. | `TestLLMFewShot`, `TestBestMethod` |
| 6 | Time each method's training and prediction. Work out the API cost from the token counts in the responses. Write `artifacts/s04/summary.json`. | `TestSummary` |
| 7 | Fill in `answers/s04.md`. | (reviewed by Claude) |
| 8 | Commit, push, and wait for CI to go green. Paste the commit link into the week-6 lesson's **Submit s04** box. | (reviewed by Claude) |

## Contract

### Source data

| What | Where | Notes |
|---|---|---|
| Financial PhraseBank v1.0 | `https://huggingface.co/datasets/takala/financial_phrasebank/resolve/main/data/FinancialPhraseBank-v1.0.zip` | Use `FinancialPhraseBank-v1.0/Sentences_AllAgree.txt` only: 2,264 sentences on which every annotator agreed. |

The file is **latin-1** (ISO-8859-1), not UTF-8, with CRLF line endings. Each line is `sentence@label`. Labels are `negative`, `neutral`, `positive`.

### Ids and split

- Keep only lines that contain `@`. Split each line at its **last** `@`.
- **id** = `pb-` + the 0-based position among those lines, as 4 digits: `pb-0000` … `pb-2263`.
- **sentence** = the text before the `@`, decoded from latin-1, with leading and trailing whitespace trimmed.
- **split**: take the SHA-1 of the sentence's **UTF-8** bytes and read the 20-byte digest as an unsigned big-endian integer. If it is divisible by 5, the row is `test`. Otherwise it is `train`.
- That gives 1,808 train and 456 test rows. If you read the file as UTF-8, or hash the raw latin-1 bytes, some sentences hash differently and your counts drift.

Five sentences appear twice in the file. They get different ids but always land in the same split, so they can't leak between train and test.

### What you commit

| File | Requirement |
|---|---|
| `artifacts/s04/fasttext.csv` | Header `id,label`. Every test id exactly once. No train ids. Labels exactly `negative`, `neutral` or `positive` (lowercase). |
| `artifacts/s04/xgboost.csv` | The same. |
| `artifacts/s04/llm_zero_shot.csv` | The same. |
| `artifacts/s04/llm_few_shot.csv` | The same. Few-shot examples come from train only. |
| `artifacts/s04/summary.json` | One entry per method, as below. All numbers ≥ 0. |

```json
{
  "fasttext":      {"macro_f1": 0.0, "train_seconds": 0.0, "predict_seconds": 0.0, "cost_usd": 0.0},
  "xgboost":       {"macro_f1": 0.0, "train_seconds": 0.0, "predict_seconds": 0.0, "cost_usd": 0.0},
  "llm_zero_shot": {"macro_f1": 0.0, "train_seconds": 0.0, "predict_seconds": 0.0, "cost_usd": 0.0},
  "llm_few_shot":  {"macro_f1": 0.0, "train_seconds": 0.0, "predict_seconds": 0.0, "cost_usd": 0.0}
}
```

`macro_f1` is the unweighted mean of the three per-class F1 scores on test. Use 0 for `train_seconds` when a method has no training step, and for `cost_usd` when it runs on your laptop.

### Thresholds

| Check | Bar |
|---|---|
| Every method | macro-F1 ≥ 0.70 |
| Your best method | macro-F1 ≥ 0.85 |
| Every `macro_f1` in summary.json | within 0.005 of the score the test computes from your CSV |

For scale: always predicting `neutral` scores 0.25. A plain TF-IDF + logistic regression scores about 0.86.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `TestPhraseBankSplit` | The reference: 2,264 rows, 456 test rows | The download failed or the source changed. Rerun; tell Claude if it persists. |
| `TestFastText` | fasttext.csv covers the test ids exactly, labels are valid, macro-F1 ≥ 0.70 | The message names the bad row, the first missing id, or the per-class F1 |
| `TestXGBoost` | The same for xgboost.csv | The same |
| `TestLLMZeroShot` | The same for llm_zero_shot.csv | A "train id" or "unknown id" message means your split or id numbering differs from the contract |
| `TestLLMFewShot` | The same for llm_few_shot.csv | The same |
| `TestBestMethod` | The best valid method reaches macro-F1 ≥ 0.85 | Look at the per-class F1 in the logs to see which class drags it down |
| `TestSummary` | summary.json has all four methods with all four numbers, and each macro_f1 matches the CSV | Recompute macro_f1 on exactly the rows you committed |

## Rules

- Commit predictions, not models or data. Your training and prompting code can live anywhere outside `stages/`, for example `cmd/` for the Go LLM classifier and `ml/s04/` for Python.
- Never look at test labels while you tune. Use a validation slice of train.
- Few-shot examples come from train. List their ids in your answers.
- Write it by hand, with no AI autocomplete. **Don't edit `stages/`**: CI runs the published copy.
- Leave `.beacon/stage` at `s04` until Claude has reviewed the stage.

## Review questions (`answers/s04.md`)

1. **When each wins.** Fill in the table for Comprehend custom classification, BlazingText, fine-tuning a foundation model, and Bedrock prompting: accuracy, cost, latency and effort, plus the exam clue words that point to each.
2. **Why macro-F1, not accuracy?** Use this dataset's label counts in your answer.
3. **Your best method's confusion matrix** on test (rows = gold, columns = predicted). Which class is worst, and why do you think so?
4. **Built-in algorithms.** Which SageMaker built-in algorithm fits text classification, which fits tabular classification or regression, and which fits ranking? When would Linear Learner beat XGBoost? (Baseline miss Q9.)
5. Paste `artifacts/s04/summary.json` and your few-shot example ids.

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at three things. Is the test split kept out of tuning and few-shot selection? Does the LLM classifier handle a malformed reply, a rate limit and a retry without crashing or silently dropping rows? Are timing and cost measured, not guessed?
