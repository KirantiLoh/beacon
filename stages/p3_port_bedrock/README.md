# Stage p3: Port the GenAI layer to Amazon Bedrock

> **Domain 2 GenAI skills, 4.1 and 4.3, on real AWS** · week 17 (March) · one weekend block · **review-only, no CI tests**
>
> Paid services, covered by your credits. This is the last stage: everything is torn down at the end.

## Your task

Swap s09's Anthropic API client for Bedrock, and rebuild the guardrails and retrieval with the managed services: a Bedrock Knowledge Base on S3 Vectors with Titan embeddings, and a Bedrock Guardrail. Then run a Bedrock RAG evaluation job. Compare each managed piece with the one you built by hand.

## Before you start (once)

1. The p1 setup still applies.
2. In the Bedrock console, enable model access for Claude Haiku and a Titan text embeddings model in us-east-1.
3. Check the Bedrock pricing page for both models and S3 Vectors, and write your expected cost in `answers/p3.md` before you start.

## Steps

| # | Do this | Evidence in `answers/p3.md` |
|---|---|---|
| 1 | Switch `cmd/answer` to the Anthropic SDK's Bedrock client. Same prompts, same citation parsing. | One answer with citations, and the Bedrock model id you called |
| 2 | Create a Knowledge Base over the cleaned corpus (s03) with an **S3 Vectors** index and Titan embeddings. Pick a chunking strategy. | KB id, data source sync status, the chunking settings and why |
| 3 | Create a Guardrail: a denied topic for personal investment advice, a sensitive-information filter (mask PII), and contextual grounding checks. Attach it. | Guardrail id/version, and one blocked and one masked example |
| 4 | Answer the same 20 test questions with the KB (RetrieveAndGenerate) and with your own RAG. | A table: question, both answers' citations |
| 5 | Run a Bedrock RAG evaluation job on those 20 (retrieve-and-generate metrics). | The job id, and the faithfulness, citation precision and correctness scores for both systems |
| 6 | **Tear down** the KB, vector bucket and index, Guardrail, evaluation outputs, and everything from p1 and p2 that's still there. | `aws bedrock-agent list-knowledge-bases` empty, `aws s3vectors list-vector-buckets` empty, and the final Cost Explorer total for March |
| 7 | Paste the commit link into the lesson's submit box. | |

## Contract

- Same questions, same scoring for both systems, so the comparison is fair.
- The total March bill across p1–p3 stays within your credits. Paste it.

## Rules

- No credentials in commits. Model ids and resource ids in answers are fine.
- After this stage, nothing tagged `project=beacon` exists in the account.

## Review questions (`answers/p3.md`)

1. Managed KB vs your RAG: where did each win, on quality, cost, control and effort?
2. Which Guardrail policy did each of your s09 checks map to, and what did the managed version catch that yours missed (or the reverse)?
3. If Beacon had to answer in under 1 second at 50 requests per second, what would you change?

## Grading

Evidence complete and matches the steps 60% · explaining the exam concepts 25% · complete teardown and tidy code 15%.
