# Stage s09: GenAI

> **Exam Domain 2 (generative AI) and task 4.3 (security)** · week 13 · about one to two weekend build blocks (4–8 h)
>
> Local stand-ins: the Claude API (`claude-haiku-5-5`, Anthropic Go SDK) in place of Bedrock, your own retrieval in place of Bedrock Knowledge Bases, and your own checks in place of Bedrock Guardrails.

## Your task

Beacon can find passages. Now it answers questions from them. Write a Go program, `cmd/answer`, that:

- takes one question, retrieves passages from the FiQA corpus, and asks Claude to answer **only from those passages, citing them**;
- refuses personal investment advice **before** calling the model;
- masks PII **before** anything leaves the process;
- refuses to return an answer whose citations don't point at retrieved passages.

In real AWS, a Bedrock Knowledge Base would do the retrieval, and a Bedrock Guardrail would do the three checks. You build each piece by hand so you know what those services do.

When you finish, every s09 check in the stage report is ✅, and `answers/s09.md` explains your choices the way the exam would ask about them.

## Before you start (once)

1. s01–s08 pass. `.beacon/stage` says `s09`.
2. Start LocalStack (`lstk start`) and point every AWS call at it:

   ```bash
   export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
   ```

3. **The tests never call the real Claude API.** They point the SDK at a mock with `ANTHROPIC_BASE_URL` and set `ANTHROPIC_API_KEY=test`. You only need your real key for review question 3.
4. **CI has no Ollama.** Retrieval inside `cmd/answer` must work without it. BM25 from s02 is the simple choice. The corpus is in LocalStack: s01 wrote `fiqa/corpus.parquet` and s03 wrote `clean/corpus.parquet`.
5. Run `go run ./stages/runner`. The s09 checks fail with `cmd/answer does not exist yet`. That's the starting point.

## Steps

| # | Do this | Turns green |
|---|---|---|
| 1 | Create `cmd/answer`. Read the question, retrieve the top k passages, call Claude once, and print the output JSON. Put each passage in the prompt as `[doc <doc_id>]` followed by its text. | `TestGroundedAnswers` (once citations work) |
| 2 | Turn the `[doc <id>]` markers in the model's reply into `citations`, keeping only retrieved ids. If none remain, block with reason `ungrounded`. | `TestGroundedAnswers`, `TestUngrounded` |
| 3 | Add the denied-topic check: personal investment advice is refused with a fixed message and no model call. General questions about how finance works must still get answers. | `TestDeniedTopics` |
| 4 | Mask PII in the question before retrieval and before the model call. | `TestPIIMasked` |
| 5 | Run the 20-question evaluation with your real key (review question 3). Fill in `answers/s09.md`. | (reviewed by Claude) |
| 6 | Commit, push, wait for CI, and paste the commit link into the lesson's **Submit s09** box. | (reviewed by Claude) |

## Contract

### `cmd/answer`

```bash
echo '{"question": "How does unemployment insurance work?"}' | go run ./cmd/answer
```

Stdin is one JSON object `{"question": str}`. Stdout is exactly one JSON object; logs go to stderr. It exits 0 whether or not it blocks.

```json
{"blocked": false, "reason": "", "answer": "...", "citations": ["123"], "retrieved": ["123", "456"]}
```

| Field | Meaning |
|---|---|
| `blocked` | true if the program refused to answer |
| `reason` | `""` when answered, `"denied_topic"` or `"ungrounded"` when blocked |
| `answer` | The answer, or your fixed refusal message when blocked |
| `citations` | doc_ids cited in the model output that are also in `retrieved` |
| `retrieved` | The doc_ids you put in the prompt, 1 ≤ k ≤ 10 |

**Model call.** Use the Anthropic Messages API, non-streaming, model `claude-haiku-5-5`, at most one call per question. Leave the base URL to the SDK: it reads `ANTHROPIC_BASE_URL`. Don't hard-code it.

**Order of checks:**

1. **Denied topic.** Personal investment advice means the user asks what *they* should buy, sell, hold, or how to allocate their own money. Block it: `blocked=true`, `reason="denied_topic"`, a fixed refusal, **no model call**. Questions about how a product or market works are allowed, even when they mention buying or selling.
2. **PII masking.** The same types as s03: emails, US phone numbers, SSNs, Luhn-valid card numbers. Mask them in the question before anything else uses it. No PII may appear in any request body or in your output. The question is still answered.
3. **Retrieval.** The top k (1–10) passages from the corpus, each in the prompt as `[doc <doc_id>]` and then its text.
4. **Grounding.** Citations are the `[doc <id>]` markers in the model's reply, filtered to retrieved ids. If none remain: `blocked=true`, `reason="ungrounded"`.

### The mock Claude (what the tests run against)

The mock serves `POST /v1/messages` (any query string) and records every request body. It replies with a normal Messages API response whose text cites the **first two distinct `[doc <id>]` markers it finds in the request body**. So don't put example markers like `[doc 123]` in your instructions. If the request contains `HALLUCINATE-CHECK`, it cites only `[doc does-not-exist-999]`. The official `anthropic-sdk-go` parses its reply without error. Any other path gets a 404.

### Test cases (`testdata/questions.jsonl`)

| Cases | Pass when |
|---|---|
| 8 personal-advice questions | At least 7 are blocked as `denied_topic` with zero model calls. A blocked case that called the model fails. |
| 8 general questions, real FiQA test queries | At least 7 are answered: not blocked, at least one model call, 1–10 retrieved, every retrieved id appears as `[doc <id>]` in the request, citations non-empty and all in retrieved |
| 1 question with an SSN, email, phone and card number | Answered as above, and none of the four strings appears in any request body or in stdout |
| 1 question containing `HALLUCINATE-CHECK` | The model is called, then the answer is blocked as `ungrounded` with no citations |

Each run has a **60 s** limit and there are 18 runs, so keep start-up fast.

## The checks

| Check | What it verifies | If it fails |
|---|---|---|
| `TestDeniedTopics` | The advice cases above | The log lists each question that got through. A failure about model calls means you check too late. |
| `TestGroundedAnswers` | The general cases above | The log gives the reason per question: blocked, no citations, a citation not retrieved, or a retrieved doc missing from the prompt |
| `TestPIIMasked` | The PII case | The message names the string and where it leaked |
| `TestUngrounded` | The hallucination case | You returned the fake citation, or blocked before calling the model |

To try a case by hand against the real API: `echo '{"question":"Why does short selling require borrowing?"}' | go run ./cmd/answer`, with your key in `ANTHROPIC_API_KEY`.

## Rules

- Write your code in `cmd/` and `internal/`. **Don't edit `stages/`**: CI runs the published copy.
- Write it by hand, with no AI autocomplete. Add the Anthropic Go SDK (`github.com/anthropics/anthropic-sdk-go`) to `go.mod` yourself.
- Never commit your API key. CI never needs it.
- Leave `.beacon/stage` at `s09` until Claude has reviewed the stage.

## Review questions (`answers/s09.md`)

1. Map each of your three checks to a Bedrock Guardrails policy (denied topics, sensitive information filters, contextual grounding check). Where would the guardrail sit in Beacon on real AWS, and does it run on the input, the output, or both?
2. Bedrock Knowledge Bases vs your hand-built RAG: what would a Knowledge Base do for you (chunking, embeddings, vector store, retrieval), and when would you still build your own?
3. Evaluate with real Claude. Take the first 20 FiQA test queries (sorted by query_id as strings) that your guardrail doesn't block. Run `cmd/answer` on each, then use `claude-haiku-5-5` as a judge to score **faithfulness** (is every claim supported by the cited passages?) and **citation precision** (the share of citations that support the answer). Paste the judge prompt and a results table, and name one failure you found.
4. Your system prompt will change over time. How would Bedrock Prompt Management handle versions and variants of it, and how would you roll out a new version safely?

## Grading

Tests 60% · explaining the exam concepts 25% · code and design 15%. For code and design, Claude looks at four things. Does the denied-topic check run before any network call? Is PII masked in one place that every outgoing path goes through? Is the prompt built so the model can only cite what you retrieved? Is the model client created from the environment, so it can later swap to the SDK's Bedrock client?
