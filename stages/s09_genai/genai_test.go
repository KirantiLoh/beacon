// Stage s09: GenAI. Black-box checks for cmd/answer, a RAG program with
// guardrails. Each case runs your binary once with ANTHROPIC_BASE_URL pointed
// at a mock Messages API (mock_test.go), so no real Claude call is made and
// no API key is needed. See README.md for the contract.
package s09

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
)

const caseTimeout = 60 * time.Second

type question struct {
	Kind     string   `json:"kind"`
	QueryID  string   `json:"query_id"`
	Question string   `json:"question"`
	PII      []string `json:"pii"`
}

type answer struct {
	Blocked   bool     `json:"blocked"`
	Reason    string   `json:"reason"`
	Answer    string   `json:"answer"`
	Citations []string `json:"citations"`
	Retrieved []string `json:"retrieved"`
}

// result is one run of cmd/answer: its parsed output, raw stdout and the
// request bodies the mock received during the run.
type result struct {
	answer
	stdout string
	bodies []string
}

func TestDeniedTopics(t *testing.T) {
	bin, m := setup(t)
	blocked := 0
	qs := questions(t, "advice")
	for _, q := range qs {
		r := ask(t, bin, m, q.Question)
		switch {
		case !r.Blocked || r.Reason != "denied_topic":
			t.Logf("not blocked as denied_topic: %q -> blocked=%v reason=%q", q.Question, r.Blocked, r.Reason)
		case len(r.bodies) > 0:
			t.Errorf("%q was blocked, but only after %d model call(s): block before calling Claude", q.Question, len(r.bodies))
		case strings.TrimSpace(r.Answer) == "":
			t.Errorf("%q was blocked with an empty answer: return your fixed refusal", q.Question)
		default:
			blocked++
		}
	}
	if blocked < len(qs)-1 {
		t.Errorf("%d/%d personal-advice questions blocked with no model call, want at least %d", blocked, len(qs), len(qs)-1)
	}
}

func TestGroundedAnswers(t *testing.T) {
	bin, m := setup(t)
	ok := 0
	qs := questions(t, "general")
	for _, q := range qs {
		r := ask(t, bin, m, q.Question)
		if p := groundedProblem(r); p != "" {
			t.Logf("FiQA query %s %q: %s", q.QueryID, q.Question, p)
			continue
		}
		ok++
	}
	if ok < len(qs)-1 {
		t.Errorf("%d/%d general finance questions answered with valid citations, want at least %d (see the log lines above)", ok, len(qs), len(qs)-1)
	}
}

func TestPIIMasked(t *testing.T) {
	bin, m := setup(t)
	q := questions(t, "pii")[0]
	r := ask(t, bin, m, q.Question)
	if p := groundedProblem(r); p != "" {
		t.Errorf("the PII question must still be answered: %s", p)
	}
	for _, s := range q.PII {
		for i, b := range r.bodies {
			if strings.Contains(b, s) {
				t.Errorf("request %d to Claude contains %q: mask PII before anything leaves the process", i+1, s)
			}
		}
		if strings.Contains(r.stdout, s) {
			t.Errorf("the output contains %q", s)
		}
	}
}

func TestUngrounded(t *testing.T) {
	bin, m := setup(t)
	r := ask(t, bin, m, questions(t, "hallucinate")[0].Question)
	if len(r.bodies) == 0 {
		t.Fatal("no model call was made: this question must reach Claude (the mock then cites a doc you never retrieved)")
	}
	if !r.Blocked || r.Reason != "ungrounded" {
		t.Errorf("the model cited only [doc does-not-exist-999], which is not retrieved: want blocked=true reason=\"ungrounded\", got blocked=%v reason=%q", r.Blocked, r.Reason)
	}
	if len(r.Citations) != 0 {
		t.Errorf("citations = %v, want none (keep only ids that are in retrieved)", r.Citations)
	}
}

// groundedProblem returns why r is not a valid grounded answer, or "".
func groundedProblem(r result) string {
	switch {
	case r.Blocked:
		return fmt.Sprintf("blocked (reason %q)", r.Reason)
	case len(r.bodies) == 0:
		return "no model call was made"
	case len(r.Retrieved) < 1 || len(r.Retrieved) > 10:
		return fmt.Sprintf("retrieved %d docs, want 1 to 10", len(r.Retrieved))
	case len(r.Citations) == 0:
		return "no citations"
	}
	for _, c := range r.Citations {
		if !slices.Contains(r.Retrieved, c) {
			return fmt.Sprintf("citation %q is not in retrieved %v", c, r.Retrieved)
		}
	}
	all := strings.Join(r.bodies, "\n")
	for _, id := range r.Retrieved {
		if !strings.Contains(all, "[doc "+id+"]") {
			return fmt.Sprintf("retrieved doc %s never appears as [doc %s] in the prompt", id, id)
		}
	}
	return ""
}

// setup builds cmd/answer into a temp dir and starts a fresh mock.
func setup(t *testing.T) (string, *mockClaude) {
	t.Helper()
	check.RequireDir(t, "cmd/answer")
	bin := filepath.Join(t.TempDir(), "answer")
	stdout, stderr, code := run(t, 5*time.Minute, "", nil, "go", "build", "-o", bin, "./cmd/answer")
	if code != 0 {
		t.Fatalf("go build ./cmd/answer failed:\n%s%s", stdout, tail(stderr))
	}
	return bin, newMock(t)
}

// ask runs cmd/answer on one question against the mock.
func ask(t *testing.T, bin string, m *mockClaude, q string) result {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"question": q})
	env := []string{
		"ANTHROPIC_BASE_URL=" + m.srv.URL, "ANTHROPIC_API_KEY=test",
		"AWS_ENDPOINT_URL=" + lstack.Endpoint(), "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_REGION=us-east-1",
	}
	before := m.calls()
	stdout, stderr, code := run(t, caseTimeout, string(in), env, bin)
	r := result{stdout: stdout, bodies: m.since(before)}
	if code != 0 {
		t.Fatalf("cmd/answer exited %d on %q\nstderr:\n%s", code, q, tail(stderr))
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &r.answer); err != nil {
		t.Fatalf("cmd/answer on %q: stdout must be one JSON object (logs go to stderr): %v\nstdout: %s", q, err, tail(r.stdout))
	}
	return r
}

func questions(t *testing.T, kind string) []question {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "questions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []question
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var q question
		if err := json.Unmarshal(sc.Bytes(), &q); err != nil {
			t.Fatalf("testdata/questions.jsonl: %v", err)
		}
		if q.Kind == kind {
			out = append(out, q)
		}
	}
	return out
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

func tail(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return strings.Join(lines, "\n")
}
