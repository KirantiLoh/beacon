# Stage p2: Port training and deployment to SageMaker AI

> **Exam tasks 2.2, 2.3, 3.1, 3.3, 4.1 and 4.2, on real AWS** · weeks 15–16 (March) · two weekend blocks · **review-only, no CI tests**
>
> Paid services, covered by your credits. Use the smallest instance types, and stop everything the same day.

## Your task

Run the learning-to-rank model from s05 and the pipeline gate from s07 on SageMaker AI itself. You'll use the built-in XGBoost container, automatic model tuning, Model Registry, a serverless endpoint and Model Monitor. These are the services the exam asks about most, and the ones you've only run in local mode so far.

## Before you start (once)

1. The p1 setup still applies: SSO profile, LocalStack variables unset, budget alarm on.
2. Create a SageMaker execution role with access only to your bucket's `features/`, `models/` and `monitor/` prefixes. No `AmazonSageMakerFullAccess` on the role you use for training.
3. Check your service quotas for `ml.m5.large` training and for serverless endpoints in us-east-1.

## Steps

| # | Do this | Evidence in `answers/p2.md` |
|---|---|---|
| 1 | Upload the s02 features (train/dev) to S3 in the format the built-in XGBoost expects for ranking. | The S3 keys, and the first lines of one file |
| 2 | Run one training job with the built-in XGBoost, using **managed spot training** with checkpoints. | Job ARN, billable seconds vs training seconds (spot savings), final dev metric |
| 3 | Run an automatic model tuning job (≥ 8 trials, with your s05 strategy). | Tuning job ARN, best trial and its objective value |
| 4 | Register the best model in a Model Registry group `beacon-ltr`, status `PendingManualApproval`, then approve it. | Model package ARN and the approval change |
| 5 | Deploy it to a **serverless endpoint**. Invoke it with one query's features. | Endpoint config, one invocation and its latency, the cold start you saw |
| 6 | Run your s07 gate as a real SageMaker Pipeline (ConditionStep + RegisterModel). | Pipeline execution ARN and the step statuses |
| 7 | Schedule a Model Monitor data-quality job against a baseline, send some traffic, and read one report. | The baseline constraints file, and one violations report (or "no violations" and why) |
| 8 | **Tear down**: delete the endpoint, endpoint config, model, monitoring schedule, pipeline and tuning artifacts you don't need. Stop any notebook or Studio apps. | `aws sagemaker list-endpoints` and `list-monitoring-schedules` both empty, and the Cost Explorer total |
| 9 | Paste the commit link into the lesson's submit box. | |

## Contract

- Training uses the AWS built-in XGBoost image, not a custom container.
- Spot training is on, and `MaxWaitTimeInSeconds` > `MaxRuntimeInSeconds`.
- The bill for p2 stays under $10.

## Rules

- No credentials in commits. The pipeline definition and training scripts live in the repo. The outputs stay in your account until teardown.
- Keep `.beacon/stage` unchanged.

## Review questions (`answers/p2.md`)

1. Serverless vs real-time vs async vs batch transform for this model: which did you choose and what would change the answer?
2. What did spot save, and what does the checkpoint configuration protect you from?
3. Which of Model Monitor's four monitor types did you run, and which would catch a model that stays well-formed but gets worse?

## Grading

Evidence complete and matches the steps 60% · explaining the exam concepts 25% · teardown, least-privilege role and tidy code 15%.
