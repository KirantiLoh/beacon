# Stage p1: Port the data and search layer to real AWS

> **Exam tasks 1.1, 3.1, 3.2 and 4.3, on real AWS** · week 14 (March) · one weekend block · **review-only, no CI tests**
>
> Paid services, covered by your new-account credits. Keep the $5 budget alarm on.

## Your task

Run what you built in s01, s02, s06 and s08 on real AWS, then tear it all down. Nothing new to invent. You'll see where LocalStack and the real services differ, and you'll do the paid parts you've only had as theory: a Glue crawler and Athena.

**Never put AWS credentials in CI or in the repo.** CI keeps testing against LocalStack. This stage is graded from the evidence you paste.

## Before you start (once)

1. Your AWS account has a $5 AWS Budgets alarm, and MFA on the root user. Don't use the root user for this work.
2. Create an IAM Identity Center user (or an IAM user with a permission set you can delete later) and log in with `aws configure sso`. Keep the profile name, for example `beacon`.
3. In every terminal for this stage, unset the LocalStack variables (`unset AWS_ENDPOINT_URL AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY`) and set `AWS_PROFILE=beacon AWS_REGION=us-east-1`.
4. Check that you're talking to real AWS: `aws sts get-caller-identity` shows your account id, not `000000000000`.

## Steps

| # | Do this | Evidence in `answers/p1.md` |
|---|---|---|
| 1 | Point `infra/` at real AWS: same Terraform, real provider, a remote-free local state file. Use a globally unique bucket name (for example `beacon-data-<account-id>`) and read it from a variable. | `terraform plan` summary (resources to add) |
| 2 | `terraform apply`. Run `cmd/ingest` against real AWS. | `aws s3 ls s3://<bucket>/fiqa/` output, and the bucket's KMS encryption setting |
| 3 | Create a Glue crawler over `fiqa/` and run it once. | Crawler run status, and the tables and columns it created in the Data Catalog |
| 4 | In Athena, count judged queries per split. Then use CTAS to write a partitioned Parquet copy of `logs/`. | The query ids, and **data scanned** for each. Compare the bytes scanned on JSON vs Parquet |
| 5 | Send 20 records to the real Firehose stream. | The S3 keys they landed under, and the delay you saw versus your buffering hints |
| 6 | Call the real API Gateway `/search` endpoint. | `curl` output, and the Lambda's cold-start duration from CloudWatch Logs |
| 7 | **Tear down**: `terraform destroy`, delete the crawler, Glue database, Athena workgroup results and any log groups. | `terraform destroy` summary, and `aws resourcegroupstaggingapi get-resources` showing nothing tagged `project=beacon` |
| 8 | Paste the commit link into the lesson's submit box. | |

## Contract

- Everything is created by Terraform from `infra/`, except the crawler and Athena queries if you choose to run those from the console. Say which.
- Tag every resource `project=beacon` so teardown is provable.
- The bill for p1 stays under $2. Paste the Cost Explorer daily total for the days you worked.

## Rules

- No AWS credentials, account ids or ARNs with secrets in commits. ARNs and account ids in `answers/p1.md` are fine. Access keys never are.
- Keep `.beacon/stage` unchanged: port stages don't run in CI.

## Review questions (`answers/p1.md`)

1. Name three things that behaved differently from LocalStack, and why.
2. Bytes scanned by Athena, JSON vs Parquet: what you measured and what it would cost at $5/TB.
3. What would you change before this ran in production: encryption, VPC endpoints, IAM?

## Grading

Evidence complete and matches the steps 60% · explaining the exam concepts 25% · teardown and tidy Terraform 15%.
