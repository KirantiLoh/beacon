// Stage s07: Pipeline. Black-box checks against the model registry table and
// the Step Functions gate that your deploy/local.sh deployed (the s06 setup.sh
// reruns it). See README.md in this folder for the contract.
package s07

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
)

const (
	table      = "beacon-model-registry"
	machine    = "beacon-ltr-pipeline"
	group      = "beacon-ltr"
	margin     = 0.005 // a candidate must beat the best Approved by this much
	execWait   = 2 * time.Minute
	firstScore = 0.30 // candidate score when the registry has no Approved version
)

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestRegistryTable(t *testing.T) {
	out, err := lstack.DynamoDB(t).DescribeTable(ctx(t), &dynamodb.DescribeTableInput{TableName: aws.String(table)})
	if err != nil {
		t.Fatalf("DynamoDB table %q: %v (is LocalStack running, and did setup.sh pass?)", table, err)
	}
	types := map[string]ddbtypes.ScalarAttributeType{}
	for _, a := range out.Table.AttributeDefinitions {
		types[aws.ToString(a.AttributeName)] = a.AttributeType
	}
	keys := map[ddbtypes.KeyType]string{}
	for _, k := range out.Table.KeySchema {
		keys[k.KeyType] = aws.ToString(k.AttributeName)
	}
	if keys[ddbtypes.KeyTypeHash] != "model_group" || types["model_group"] != ddbtypes.ScalarAttributeTypeS {
		t.Errorf("partition key must be model_group (S); got %q (%s)", keys[ddbtypes.KeyTypeHash], types[keys[ddbtypes.KeyTypeHash]])
	}
	if keys[ddbtypes.KeyTypeRange] != "version" || types["version"] != ddbtypes.ScalarAttributeTypeN {
		t.Errorf("sort key must be version (N); got %q (%s)", keys[ddbtypes.KeyTypeRange], types[keys[ddbtypes.KeyTypeRange]])
	}
}

func TestStateMachine(t *testing.T) {
	out, err := lstack.SFN(t).DescribeStateMachine(ctx(t), &sfn.DescribeStateMachineInput{StateMachineArn: aws.String(machineARN(t))})
	if err != nil {
		t.Fatalf("DescribeStateMachine %q: %v", machine, err)
	}
	if out.Type != sfntypes.StateMachineTypeStandard {
		t.Errorf("state machine %q is %s, want STANDARD (Express has no DescribeExecution history and is at-least-once)", machine, out.Type)
	}
}

// TestGate runs the gate twice against whatever the registry already holds:
// a clear improvement must be Approved, then a gain smaller than the margin
// must be Rejected. Both must write a new version.
func TestGate(t *testing.T) {
	maxV, best, ok := registry(t)
	score := firstScore
	if ok {
		score = math.Round(best*1e4)/1e4 + 0.01
	}
	if score+0.003 > 1 {
		t.Fatalf("the best Approved %s is already %.4f, too close to 1.0 for this test: run `lstk reset` and redeploy", group, best)
	}

	steps := []struct {
		name, want string
		score      float64
	}{
		{"improvement", "Approved", score},
		// +0.003 is below the 0.005 margin: "better than best" is not enough.
		{"within margin", "Rejected", math.Round((score+0.003)*1e4) / 1e4},
	}
	for _, s := range steps {
		id := fmt.Sprintf("s07-%d", time.Now().UnixNano())
		metrics := map[string]any{"model_id": id, "ndcg_at_10": s.score, "artifact_uri": "s3://beacon-data/models/candidates/" + id + "/model.json"}
		body, _ := json.Marshal(metrics)
		key := "models/candidates/" + id + "/metrics.json"
		check.PutS3(t, key, body)

		status, output, cause := execute(t, `{"candidate_uri":"s3://beacon-data/`+key+`"}`)
		if status != sfntypes.ExecutionStatusSucceeded {
			t.Fatalf("%s (ndcg_at_10 %.4f): execution %s, want SUCCEEDED; %s", s.name, s.score, status, cause)
		}
		var res struct {
			Decision string  `json:"decision"`
			Version  float64 `json:"version"`
		}
		if err := json.Unmarshal([]byte(output), &res); err != nil {
			t.Fatalf("%s: execution output %q is not {\"decision\":...,\"version\":...}: %v", s.name, output, err)
		}
		wantV := maxV + 1
		if res.Decision != s.want || res.Version != float64(wantV) {
			t.Fatalf("%s (ndcg_at_10 %.4f, best Approved %s): output %s, want decision %q version %d", s.name, s.score, bestStr(best, ok), output, s.want, wantV)
		}

		item := getItem(t, wantV)
		if item == nil {
			t.Fatalf("%s: no registry item %s/%d after the execution", s.name, group, wantV)
		}
		if got := attrS(item, "status"); got != s.want {
			t.Errorf("%s: item status %q, want %q", s.name, got, s.want)
		}
		if got := attrS(item, "model_id"); got != id {
			t.Errorf("%s: item model_id %q, want %q", s.name, got, id)
		}
		if got := attrS(item, "artifact_uri"); got != metrics["artifact_uri"] {
			t.Errorf("%s: item artifact_uri %q, want %q", s.name, got, metrics["artifact_uri"])
		}
		if got, err := strconv.ParseFloat(attrN(item, "ndcg_at_10"), 64); err != nil || math.Abs(got-s.score) > 1e-9 {
			t.Errorf("%s: item ndcg_at_10 %q, want %v (a Number attribute)", s.name, attrN(item, "ndcg_at_10"), s.score)
		}

		maxV = wantV
		if s.want == "Approved" {
			best, ok = s.score, true
		}
	}
}

// TestGateRejectsBadInput checks that a bad candidate fails the execution and
// writes nothing.
func TestGateRejectsBadInput(t *testing.T) {
	id := fmt.Sprintf("s07-bad-%d", time.Now().UnixNano())
	cases := []struct{ name, body string }{
		{"missing metrics.json", ""},
		{"not JSON", "ndcg=0.9"},
		{"no ndcg_at_10", `{"model_id":"` + id + `","artifact_uri":"s3://beacon-data/x"}`},
		{"ndcg_at_10 is a string", `{"model_id":"` + id + `","ndcg_at_10":"0.9","artifact_uri":"s3://beacon-data/x"}`},
	}
	for i, c := range cases {
		key := fmt.Sprintf("models/candidates/%s-%d/metrics.json", id, i)
		if c.body != "" {
			check.PutS3(t, key, []byte(c.body))
		}
		before, _, _ := registry(t)
		status, output, _ := execute(t, `{"candidate_uri":"s3://beacon-data/`+key+`"}`)
		if status != sfntypes.ExecutionStatusFailed {
			t.Errorf("%s: execution %s (output %s), want FAILED", c.name, status, output)
		}
		if after, _, _ := registry(t); after != before {
			t.Errorf("%s: registry went from version %d to %d; a bad candidate must write nothing", c.name, before, after)
		}
	}
}

var (
	arnOnce sync.Once
	arn     string
	arnErr  error
)

func machineARN(t *testing.T) string {
	t.Helper()
	arnOnce.Do(func() {
		p := sfn.NewListStateMachinesPaginator(lstack.SFN(t), &sfn.ListStateMachinesInput{})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx(t))
			if err != nil {
				arnErr = fmt.Errorf("listing state machines: %w (is LocalStack running, and did setup.sh pass?)", err)
				return
			}
			for _, m := range page.StateMachines {
				if aws.ToString(m.Name) == machine {
					arn = aws.ToString(m.StateMachineArn)
					return
				}
			}
		}
		arnErr = fmt.Errorf("no state machine named %q: add it to infra/ and rerun deploy/local.sh", machine)
	})
	if arnErr != nil {
		t.Fatal(arnErr)
	}
	return arn
}

// execute starts the pipeline and polls until it stops, for at most execWait.
// It returns the final status, the output, and the error and cause if any.
func execute(t *testing.T, input string) (sfntypes.ExecutionStatus, string, string) {
	t.Helper()
	cli := lstack.SFN(t)
	start, err := cli.StartExecution(ctx(t), &sfn.StartExecutionInput{
		StateMachineArn: aws.String(machineARN(t)),
		Name:            aws.String(fmt.Sprintf("s07-check-%d", time.Now().UnixNano())),
		Input:           aws.String(input),
	})
	if err != nil {
		t.Fatalf("StartExecution: %v", err)
	}
	deadline := time.Now().Add(execWait)
	for {
		d, err := cli.DescribeExecution(ctx(t), &sfn.DescribeExecutionInput{ExecutionArn: start.ExecutionArn})
		if err != nil {
			t.Fatalf("DescribeExecution: %v", err)
		}
		if d.Status != sfntypes.ExecutionStatusRunning && d.Status != sfntypes.ExecutionStatusPendingRedrive {
			return d.Status, aws.ToString(d.Output), fmt.Sprintf("error %q cause %q", aws.ToString(d.Error), aws.ToString(d.Cause))
		}
		if time.Now().After(deadline) {
			_, _ = cli.StopExecution(ctx(t), &sfn.StopExecutionInput{ExecutionArn: start.ExecutionArn, Cause: aws.String("s07 test timeout")})
			t.Fatalf("execution %s still RUNNING after %v (input %s); stopped it", aws.ToString(start.ExecutionArn), execWait, input)
		}
		time.Sleep(time.Second)
	}
}

// registry returns the highest version for the group, and the best Approved
// ndcg_at_10 (ok=false when nothing is Approved yet).
func registry(t *testing.T) (maxV int, best float64, ok bool) {
	t.Helper()
	p := dynamodb.NewQueryPaginator(lstack.DynamoDB(t), &dynamodb.QueryInput{
		TableName:                 aws.String(table),
		KeyConditionExpression:    aws.String("model_group = :g"),
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{":g": &ddbtypes.AttributeValueMemberS{Value: group}},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx(t))
		if err != nil {
			t.Fatalf("query %s for %s: %v", table, group, err)
		}
		for _, it := range page.Items {
			v, err := strconv.Atoi(attrN(it, "version"))
			if err != nil {
				t.Fatalf("registry item has a non-integer version %q", attrN(it, "version"))
			}
			maxV = max(maxV, v)
			if attrS(it, "status") != "Approved" {
				continue
			}
			s, err := strconv.ParseFloat(attrN(it, "ndcg_at_10"), 64)
			if err != nil {
				t.Fatalf("registry item %s/%d: ndcg_at_10 %q is not a Number", group, v, attrN(it, "ndcg_at_10"))
			}
			if !ok || s > best {
				best, ok = s, true
			}
		}
	}
	return maxV, best, ok
}

func getItem(t *testing.T, version int) map[string]ddbtypes.AttributeValue {
	t.Helper()
	out, err := lstack.DynamoDB(t).GetItem(ctx(t), &dynamodb.GetItemInput{
		TableName: aws.String(table),
		Key: map[string]ddbtypes.AttributeValue{
			"model_group": &ddbtypes.AttributeValueMemberS{Value: group},
			"version":     &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(version)},
		},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		t.Fatalf("GetItem %s/%d: %v", group, version, err)
	}
	return out.Item
}

func attrS(it map[string]ddbtypes.AttributeValue, k string) string {
	if v, ok := it[k].(*ddbtypes.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func attrN(it map[string]ddbtypes.AttributeValue, k string) string {
	if v, ok := it[k].(*ddbtypes.AttributeValueMemberN); ok {
		return v.Value
	}
	return ""
}

func bestStr(best float64, ok bool) string {
	if !ok {
		return "none"
	}
	return strconv.FormatFloat(best, 'f', 4, 64)
}
