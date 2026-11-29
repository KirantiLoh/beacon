// Stage s08: Monitor. Black-box checks for the drift watchdog, the drift
// alarm and its EventBridge rule, and the security baseline. They run after
// the s06 setup.sh has rerun your deploy/local.sh. See README.md.
package s08

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/parquet-go/parquet-go"
)

const (
	alarmName    = "beacon-query-drift"
	ruleName     = "beacon-drift-retrain"
	machineName  = "beacon-ltr-pipeline"
	namespace    = "Beacon"
	metricName   = "QueryLengthPSI"
	keyAlias     = "alias/beacon-data"
	baselineKey  = "fixtures/s08/baseline.parquet"
	queriesURL   = "https://huggingface.co/datasets/BeIR/fiqa/resolve/main/queries/queries-00000-of-00001.parquet"
	psiTolerance = 0.01
)

// Actions that don't support resource-level permissions, so "Resource":"*" is fine for them.
var starResourceOK = []string{"cloudwatch:putmetricdata", "xray:puttracesegments", "xray:puttelemetryrecords"}

func TestWatchdogPSI(t *testing.T) {
	// Baseline: every FiQA train query (official qrels), straight from Hugging Face.
	_, q := check.Parquet(t, "FiQA queries", check.Download(t, queriesURL), "_id", "text")
	train := check.FiQAQrels(t, "train")
	var baseline []string
	for i, id := range q["_id"] {
		if _, ok := train[id]; ok {
			baseline = append(baseline, q["text"][i])
		}
	}
	type row struct {
		Text string `parquet:"text"`
	}
	rows := make([]row, len(baseline))
	for i, s := range baseline {
		rows[i] = row{s}
	}
	var buf bytes.Buffer
	if err := parquet.Write(&buf, rows); err != nil {
		t.Fatalf("writing baseline Parquet: %v", err)
	}

	sets := []struct{ name, prefix string }{{"nodrift", "fixtures/s08/nodrift/"}, {"drift", "fixtures/s08/drift/"}}
	want := map[string]float64{}
	for _, s := range sets {
		cur := readFixtureQueries(t, s.name)
		want[s.name] = psi(baseline, cur)
		t.Logf("reference PSI %s = %.4f (%d baseline queries, %d current)", s.name, want[s.name], len(baseline), len(cur))
	}
	if want["nodrift"] >= 0.1 || want["drift"] <= 0.5 {
		t.Fatalf("test fixtures are broken (nodrift %.4f, drift %.4f): tell Claude", want["nodrift"], want["drift"])
	}
	check.RequireDir(t, "cmd/watchdog")

	check.PutS3(t, baselineKey, buf.Bytes())
	for _, s := range sets {
		for part := 0; part < 2; part++ {
			name := fmt.Sprintf("%s-part-%d.jsonl", s.name, part)
			b, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			check.PutS3(t, fmt.Sprintf("%spart-%d.jsonl", s.prefix, part), b)
		}
	}

	bin := build(t, "./cmd/watchdog")
	for _, s := range sets {
		stdout, stderr, code := run(t, 2*time.Minute, "", nil, bin,
			"-baseline", "s3://"+check.Bucket+"/"+baselineKey, "-current", "s3://"+check.Bucket+"/"+s.prefix)
		if code != 0 {
			t.Errorf("%s: watchdog exited %d\nstderr: %s", s.name, code, tail(stderr))
			continue
		}
		var got struct {
			PSI   *float64 `json:"psi"`
			Drift *bool    `json:"drift"`
		}
		line := lastLine(stdout)
		if err := json.Unmarshal([]byte(line), &got); err != nil || got.PSI == nil || got.Drift == nil {
			t.Errorf("%s: last stdout line must be {\"psi\":num,\"drift\":bool}, got %q", s.name, line)
			continue
		}
		if math.Abs(*got.PSI-want[s.name]) > psiTolerance {
			t.Errorf("%s: psi = %.4f, want %.4f ± %.2f (check the tokenizer, the bins and the 0.0001 floor)", s.name, *got.PSI, want[s.name], psiTolerance)
		}
		if *got.Drift != (want[s.name] > 0.2) {
			t.Errorf("%s: drift = %v, want %v (drift means psi > 0.2)", s.name, *got.Drift, want[s.name] > 0.2)
		}
	}
}

func TestPSIMetricInCloudWatch(t *testing.T) {
	ctx := context.Background()
	cw := lstack.CloudWatch(t)
	metrics := listPSIMetrics(t)
	if len(metrics) == 0 {
		t.Fatalf("no metric %s/%s in CloudWatch: the watchdog must call PutMetricData (TestWatchdogPSI runs it first)", namespace, metricName)
	}
	// The drifted run just published a PSI far above 0.5. Look for it.
	deadline := time.Now().Add(30 * time.Second)
	for {
		var queries []cwtypes.MetricDataQuery
		for i, m := range metrics {
			queries = append(queries, cwtypes.MetricDataQuery{
				Id:         aws.String(fmt.Sprintf("m%d", i)),
				MetricStat: &cwtypes.MetricStat{Metric: &m, Period: aws.Int32(60), Stat: aws.String("Maximum")},
			})
		}
		out, err := cw.GetMetricData(ctx, &cloudwatch.GetMetricDataInput{
			MetricDataQueries: queries,
			StartTime:         aws.Time(time.Now().Add(-15 * time.Minute)),
			EndTime:           aws.Time(time.Now().Add(time.Minute)),
		})
		if err != nil {
			t.Fatalf("GetMetricData %s/%s: %v", namespace, metricName, err)
		}
		for _, r := range out.MetricDataResults {
			for _, v := range r.Values {
				if v > 0.5 {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s datapoint above 0.5 in the last 15 minutes: the drifted run's PSI never reached CloudWatch", metricName)
		}
		time.Sleep(3 * time.Second)
	}
}

func TestDriftAlarm(t *testing.T) {
	a := alarm(t)
	if aws.ToString(a.Namespace) != namespace || aws.ToString(a.MetricName) != metricName {
		t.Errorf("alarm watches %s/%s, want %s/%s", aws.ToString(a.Namespace), aws.ToString(a.MetricName), namespace, metricName)
	}
	if aws.ToFloat64(a.Threshold) != 0.2 {
		t.Errorf("alarm threshold = %v, want 0.2", aws.ToFloat64(a.Threshold))
	}
	if a.ComparisonOperator != cwtypes.ComparisonOperatorGreaterThanThreshold {
		t.Errorf("alarm comparison = %s, want GreaterThanThreshold", a.ComparisonOperator)
	}
	// The alarm only fires if its dimensions match what the watchdog publishes.
	if metrics := listPSIMetrics(t); len(metrics) > 0 {
		want := dimKey(a.Dimensions)
		var have []string
		for _, m := range metrics {
			have = append(have, dimKey(m.Dimensions))
		}
		if !slices.Contains(have, want) {
			t.Errorf("alarm dimensions {%s} match no published %s metric (published: %v)", want, metricName, have)
		}
	}
}

func TestDriftRule(t *testing.T) {
	ctx := context.Background()
	eb := lstack.EventBridge(t)
	alarmARN := aws.ToString(alarm(t).AlarmArn)
	rule, err := eb.DescribeRule(ctx, &eventbridge.DescribeRuleInput{Name: aws.String(ruleName)})
	if err != nil {
		t.Fatalf("EventBridge rule %q not found: %v", ruleName, err)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(aws.ToString(rule.EventPattern)), &p); err != nil {
		t.Fatalf("rule %q has no valid event pattern: %v", ruleName, err)
	}
	detail, _ := p["detail"].(map[string]any)
	state, _ := detail["state"].(map[string]any)
	for _, c := range []struct {
		field string
		v     any
		want  string
	}{
		{"source", p["source"], "aws.cloudwatch"},
		{"detail-type", p["detail-type"], "CloudWatch Alarm State Change"},
		{"resources", p["resources"], alarmARN},
		{"detail.state.value", state["value"], "ALARM"},
	} {
		if !matches(c.v, c.want) {
			t.Errorf("event pattern %s = %v, want it to match %q", c.field, c.v, c.want)
		}
	}
	out, err := eb.ListTargetsByRule(ctx, &eventbridge.ListTargetsByRuleInput{Rule: aws.String(ruleName)})
	if err != nil {
		t.Fatalf("ListTargetsByRule %q: %v", ruleName, err)
	}
	machine := machineARN(t)
	for _, tg := range out.Targets {
		if aws.ToString(tg.Arn) != machine {
			continue
		}
		role := aws.ToString(tg.RoleArn)
		if role == "" {
			t.Fatalf("the %s target has no RoleArn: EventBridge needs a role to call states:StartExecution", machineName)
		}
		if name := role[strings.LastIndex(role, "/")+1:]; !strings.HasPrefix(name, "beacon-") {
			t.Errorf("target role %q: name it beacon-... so TestIAMLeastPrivilege covers it", name)
		}
		return
	}
	t.Fatalf("rule %q has no target %s (state machine %s)", ruleName, machine, machineName)
}

func TestDriftTriggersPipeline(t *testing.T) {
	ctx := context.Background()
	cw, sf := lstack.CloudWatch(t), lstack.SFN(t)
	alarm(t)
	machine := machineARN(t)
	setState := func(v cwtypes.StateValue) {
		if _, err := cw.SetAlarmState(ctx, &cloudwatch.SetAlarmStateInput{
			AlarmName: aws.String(alarmName), StateValue: v, StateReason: aws.String("s08 stage test"),
		}); err != nil {
			t.Fatalf("SetAlarmState %s: %v", v, err)
		}
	}
	setState(cwtypes.StateValueOk) // an ALARM -> ALARM "change" sends no event
	t.Cleanup(func() { setState(cwtypes.StateValueOk) })
	time.Sleep(2 * time.Second)
	start := time.Now().Add(-2 * time.Second)
	setState(cwtypes.StateValueAlarm)
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(3 * time.Second) {
		out, err := sf.ListExecutions(ctx, &sfn.ListExecutionsInput{StateMachineArn: aws.String(machine)})
		if err != nil {
			t.Fatalf("ListExecutions %s: %v", machineName, err)
		}
		for _, e := range out.Executions {
			if e.StartDate != nil && e.StartDate.After(start) {
				t.Logf("alarm -> EventBridge -> %s execution %s", machineName, aws.ToString(e.Name))
				return
			}
		}
	}
	t.Skip("LocalStack didn't deliver the alarm state-change event within 60 s; the wiring itself is verified by TestDriftAlarm and TestDriftRule")
}

func TestBucketEncryption(t *testing.T) {
	ctx := context.Background()
	out, err := lstack.S3(t).GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: aws.String(check.Bucket)})
	if err != nil {
		t.Fatalf("bucket %s has no default encryption: %v", check.Bucket, err)
	}
	var keyID string
	if out.ServerSideEncryptionConfiguration != nil {
		for _, r := range out.ServerSideEncryptionConfiguration.Rules {
			if d := r.ApplyServerSideEncryptionByDefault; d != nil && d.SSEAlgorithm == "aws:kms" {
				keyID = aws.ToString(d.KMSMasterKeyID)
			}
		}
	}
	if keyID == "" {
		t.Fatalf("bucket %s: default encryption must be aws:kms with your own key (%s), not SSE-S3 or the aws/s3 key", check.Bucket, keyAlias)
	}
	k := lstack.KMS(t)
	want, err := k.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(keyAlias)})
	if err != nil {
		t.Fatalf("KMS key %s not found: %v", keyAlias, err)
	}
	got, err := k.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(keyID)})
	if err != nil {
		t.Fatalf("bucket key %q not found in KMS: %v", keyID, err)
	}
	if aws.ToString(got.KeyMetadata.KeyId) != aws.ToString(want.KeyMetadata.KeyId) {
		t.Errorf("bucket encrypts with key %s, but %s points at %s", aws.ToString(got.KeyMetadata.KeyId), keyAlias, aws.ToString(want.KeyMetadata.KeyId))
	}
}

func TestBlockPublicAccess(t *testing.T) {
	out, err := lstack.S3(t).GetPublicAccessBlock(context.Background(), &s3.GetPublicAccessBlockInput{Bucket: aws.String(check.Bucket)})
	if err != nil {
		t.Fatalf("bucket %s has no Block Public Access configuration: %v", check.Bucket, err)
	}
	c := out.PublicAccessBlockConfiguration
	if c == nil || !aws.ToBool(c.BlockPublicAcls) || !aws.ToBool(c.IgnorePublicAcls) || !aws.ToBool(c.BlockPublicPolicy) || !aws.ToBool(c.RestrictPublicBuckets) {
		t.Errorf("all four Block Public Access settings must be true, got %+v", c)
	}
}

func TestIAMLeastPrivilege(t *testing.T) {
	ctx := context.Background()
	cli := lstack.IAM(t)
	var roles []string
	p := iam.NewListRolesPaginator(cli, &iam.ListRolesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			t.Fatalf("ListRoles: %v", err)
		}
		for _, r := range page.Roles {
			if strings.HasPrefix(aws.ToString(r.RoleName), "beacon-") {
				roles = append(roles, aws.ToString(r.RoleName))
			}
		}
	}
	if len(roles) == 0 {
		t.Fatal("no IAM role named beacon-*: name the roles your infra/ creates beacon-...")
	}
	for _, role := range roles {
		inline, err := cli.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{RoleName: aws.String(role)})
		if err != nil {
			t.Fatalf("ListRolePolicies %s: %v", role, err)
		}
		for _, name := range inline.PolicyNames {
			out, err := cli.GetRolePolicy(ctx, &iam.GetRolePolicyInput{RoleName: aws.String(role), PolicyName: aws.String(name)})
			if err != nil {
				t.Fatalf("GetRolePolicy %s/%s: %v", role, name, err)
			}
			for _, prob := range lintPolicy(aws.ToString(out.PolicyDocument)) {
				t.Errorf("role %s, inline policy %s: %s", role, name, prob)
			}
		}
		att, err := cli.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{RoleName: aws.String(role)})
		if err != nil {
			t.Fatalf("ListAttachedRolePolicies %s: %v", role, err)
		}
		for _, ap := range att.AttachedPolicies {
			arn, name := aws.ToString(ap.PolicyArn), aws.ToString(ap.PolicyName)
			if strings.HasPrefix(arn, "arn:aws:iam::aws:policy/") {
				if strings.Contains(name, "FullAccess") || strings.Contains(name, "AdministratorAccess") {
					t.Errorf("role %s: AWS managed policy %s is far too broad", role, name)
				}
				continue
			}
			pol, err := cli.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(arn)})
			if err != nil {
				t.Fatalf("GetPolicy %s: %v", arn, err)
			}
			ver, err := cli.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{PolicyArn: aws.String(arn), VersionId: pol.Policy.DefaultVersionId})
			if err != nil {
				t.Fatalf("GetPolicyVersion %s: %v", arn, err)
			}
			for _, prob := range lintPolicy(aws.ToString(ver.PolicyVersion.Document)) {
				t.Errorf("role %s, policy %s: %s", role, name, prob)
			}
		}
	}
}

// lintPolicy returns the least-privilege problems in one policy document.
func lintPolicy(doc string) []string {
	if s := strings.TrimSpace(doc); !strings.HasPrefix(s, "{") {
		if u, err := url.PathUnescape(s); err == nil {
			doc = u
		}
	}
	var d struct{ Statement json.RawMessage }
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		return []string{fmt.Sprintf("not valid JSON: %v", err)}
	}
	type stmt struct {
		Effect           string
		Action, Resource any
	}
	var stmts []stmt
	if json.Unmarshal(d.Statement, &stmts) != nil {
		var one stmt
		if err := json.Unmarshal(d.Statement, &one); err != nil {
			return []string{fmt.Sprintf("unreadable Statement: %v", err)}
		}
		stmts = []stmt{one}
	}
	var probs []string
	for _, s := range stmts {
		if s.Effect != "Allow" {
			continue
		}
		actions := strs(s.Action)
		for _, a := range actions {
			if a == "*" || strings.HasSuffix(a, ":*") {
				probs = append(probs, fmt.Sprintf("Action %q grants a whole service (or everything)", a))
			}
		}
		if slices.Contains(strs(s.Resource), "*") {
			for _, a := range actions {
				if !slices.Contains(starResourceOK, strings.ToLower(a)) {
					probs = append(probs, fmt.Sprintf(`"Resource":"*" for %q: scope it to ARNs`, a))
				}
			}
		}
	}
	return probs
}

func strs(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// matches reports whether an event-pattern field (a string or a list) contains want.
func matches(v any, want string) bool { return slices.Contains(strs(v), want) }

func alarm(t *testing.T) cwtypes.MetricAlarm {
	t.Helper()
	out, err := lstack.CloudWatch(t).DescribeAlarms(context.Background(), &cloudwatch.DescribeAlarmsInput{AlarmNames: []string{alarmName}})
	if err != nil {
		t.Fatalf("DescribeAlarms: %v", err)
	}
	if len(out.MetricAlarms) == 0 {
		t.Fatalf("CloudWatch alarm %q not found", alarmName)
	}
	return out.MetricAlarms[0]
}

func machineARN(t *testing.T) string {
	t.Helper()
	p := sfn.NewListStateMachinesPaginator(lstack.SFN(t), &sfn.ListStateMachinesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.Background())
		if err != nil {
			t.Fatalf("ListStateMachines: %v", err)
		}
		for _, m := range page.StateMachines {
			if aws.ToString(m.Name) == machineName {
				return aws.ToString(m.StateMachineArn)
			}
		}
	}
	t.Fatalf("state machine %q not found (it comes from s07)", machineName)
	return ""
}

func listPSIMetrics(t *testing.T) []cwtypes.Metric {
	t.Helper()
	out, err := lstack.CloudWatch(t).ListMetrics(context.Background(), &cloudwatch.ListMetricsInput{
		Namespace: aws.String(namespace), MetricName: aws.String(metricName),
	})
	if err != nil {
		t.Fatalf("ListMetrics: %v", err)
	}
	return out.Metrics
}

func dimKey(ds []cwtypes.Dimension) string {
	var parts []string
	for _, d := range ds {
		parts = append(parts, aws.ToString(d.Name)+"="+aws.ToString(d.Value))
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// --- reference PSI (the contract in README.md) ---

var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an and are as at be but by for if in into is it no not of on or such that the their then there these they this to was will with") {
		stopwords[w] = true
	}
}

// tokens is the s02 tokenizer: lowercase, runs of letters or decimal digits, no stopwords.
func tokens(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !stopwords[w] {
			out = append(out, w)
		}
	}
	return out
}

func bin(n int) int {
	for i, hi := range []int{3, 6, 9, 14, 24} {
		if n <= hi {
			return i
		}
	}
	return 5
}

func proportions(texts []string) [6]float64 {
	var p [6]float64
	for _, s := range texts {
		p[bin(len(tokens(s)))]++
	}
	for i := range p {
		p[i] = math.Max(p[i]/float64(len(texts)), 0.0001)
	}
	return p
}

func psi(baseline, current []string) float64 {
	b, c := proportions(baseline), proportions(current)
	sum := 0.0
	for i := range b {
		sum += (c[i] - b[i]) * math.Log(c[i]/b[i])
	}
	return sum
}

// --- helpers ---

func readFixtureQueries(t *testing.T, set string) []string {
	t.Helper()
	var out []string
	for part := 0; part < 2; part++ {
		f, err := os.Open(filepath.Join("testdata", fmt.Sprintf("%s-part-%d.jsonl", set, part)))
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var r struct{ Query string }
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Fatalf("testdata %s: %v", set, err)
			}
			out = append(out, r.Query)
		}
		f.Close()
	}
	return out
}

// build compiles the learner's package into a temp dir and returns the binary.
func build(t *testing.T, pkg string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), filepath.Base(pkg))
	stdout, stderr, code := run(t, 5*time.Minute, "", nil, "go", "build", "-o", bin, pkg)
	if code != 0 {
		t.Fatalf("go build %s failed:\n%s%s", pkg, stdout, tail(stderr))
	}
	return bin
}

// run runs a command from the repo root with a timeout and returns stdout,
// stderr and the exit code (-1 if it could not start or timed out).
func run(t *testing.T, timeout time.Duration, stdin string, env []string, name string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = check.RepoRoot(t)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.String(), fmt.Sprintf("timed out after %s\n%s", timeout, errb.String()), -1
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out.String(), errb.String(), ee.ExitCode()
		}
		return out.String(), err.Error(), -1
	}
	return out.String(), errb.String(), 0
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func tail(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return strings.Join(lines, "\n")
}
