// Stage s06: Deploy. Black-box checks against the REST API that setup.sh
// deployed with your deploy/local.sh (Lambda + API Gateway via tflocal).
// See README.md in this folder for the contract.
package s06

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KirantiLoh/beacon/stages/internal/check"
	"github.com/KirantiLoh/beacon/stages/internal/lstack"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
)

const (
	apiName  = "beacon-api"
	stage    = "dev"
	function = "beacon-search"
	// BM25 (k1=0.9, b=0.4, title+text) scores 0.275 on these 100 queries;
	// k1=1.2, b=0.75 scores 0.262 (measured 2026-11-29).
	minNDCG = 0.18
	maxP95  = 5 * time.Second
)

type searchResp struct {
	Query   string `json:"query"`
	Results []struct {
		Rank  int     `json:"rank"`
		DocID string  `json:"doc_id"`
		Score float64 `json:"score"`
	} `json:"results"`
	Error string `json:"error"`
}

var (
	idOnce sync.Once
	apiID  string
	idErr  error
)

// restAPI returns the id of the single REST API named beacon-api.
func restAPI(t *testing.T) string {
	t.Helper()
	idOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var ids []string
		p := apigateway.NewGetRestApisPaginator(lstack.APIGateway(t), &apigateway.GetRestApisInput{})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx)
			if err != nil {
				idErr = fmt.Errorf("listing REST APIs: %w (is LocalStack running, and did setup.sh pass?)", err)
				return
			}
			for _, a := range page.Items {
				if aws.ToString(a.Name) == apiName {
					ids = append(ids, aws.ToString(a.Id))
				}
			}
		}
		switch len(ids) {
		case 0:
			idErr = fmt.Errorf("no REST API (API Gateway v1) named %q: check infra/ and that deploy/local.sh ran", apiName)
		case 1:
			apiID = ids[0]
		default:
			idErr = fmt.Errorf("%d REST APIs named %q: Terraform lost track of earlier ones; run `lstk reset` and redeploy", len(ids), apiName)
		}
	})
	if idErr != nil {
		t.Fatal(idErr)
	}
	return apiID
}

// invokeURL is LocalStack's path-based execute-api URL, which needs no DNS:
// <endpoint>/_aws/execute-api/<id>/<stage>/<path>.
func invokeURL(t *testing.T, query url.Values) string {
	u := strings.TrimRight(lstack.Endpoint(), "/") + "/_aws/execute-api/" + restAPI(t) + "/" + stage + "/search"
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func get(cli *http.Client, u string) (int, searchResp, string, error) {
	resp, err := cli.Get(u)
	if err != nil {
		return 0, searchResp{}, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, searchResp{}, "", err
	}
	var r searchResp
	if err := json.Unmarshal(body, &r); err != nil {
		return resp.StatusCode, r, string(body), fmt.Errorf("body is not JSON: %.200s", body)
	}
	return resp.StatusCode, r, string(body), nil
}

// search calls the API and fails the test on transport errors or bad JSON.
func search(t *testing.T, q url.Values) (int, searchResp) {
	t.Helper()
	code, r, _, err := get(&http.Client{Timeout: 2 * time.Minute}, invokeURL(t, q))
	if err != nil {
		t.Fatalf("GET /search?%s: %v", q.Encode(), err)
	}
	return code, r
}

func TestAPIExists(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cli := lstack.APIGateway(t)
	id := restAPI(t)
	if _, err := cli.GetStage(ctx, &apigateway.GetStageInput{RestApiId: aws.String(id), StageName: aws.String(stage)}); err != nil {
		t.Fatalf("REST API %q has no stage %q: %v", apiName, stage, err)
	}
	res, err := cli.GetResources(ctx, &apigateway.GetResourcesInput{RestApiId: aws.String(id), Limit: aws.Int32(500)})
	if err != nil {
		t.Fatalf("GetResources: %v", err)
	}
	for _, r := range res.Items {
		if aws.ToString(r.Path) != "/search" {
			continue
		}
		m, err := cli.GetMethod(ctx, &apigateway.GetMethodInput{RestApiId: aws.String(id), ResourceId: r.Id, HttpMethod: aws.String("GET")})
		if err != nil {
			t.Fatalf("/search has no GET method: %v", err)
		}
		if m.MethodIntegration == nil || !strings.Contains(aws.ToString(m.MethodIntegration.Uri), ":function:"+function) {
			uri := ""
			if m.MethodIntegration != nil {
				uri = aws.ToString(m.MethodIntegration.Uri)
			}
			t.Fatalf("GET /search must integrate with Lambda %q; integration URI is %q", function, uri)
		}
		return
	}
	t.Fatalf("REST API %q has no /search resource", apiName)
}

func TestSearchSchema(t *testing.T) {
	_, c := check.ParquetS3(t, "fiqa/corpus.parquet", "doc_id")
	docs := make(map[string]bool, len(c["doc_id"]))
	for _, d := range c["doc_id"] {
		docs[d] = true
	}
	cases := []struct {
		k     string
		wantN int
	}{{"", 10}, {"1", 1}, {"5", 5}, {"50", 50}}
	for _, tc := range cases {
		q := url.Values{"q": {"how do I pay less tax on my 401(k) withdrawals?"}}
		if tc.k != "" {
			q.Set("k", tc.k)
		}
		code, r := search(t, q)
		if code != http.StatusOK {
			t.Fatalf("GET /search?%s: status %d (error %q), want 200", q.Encode(), code, r.Error)
		}
		if r.Query != q.Get("q") {
			t.Errorf("k=%q: query = %q, want the q you were sent, %q", tc.k, r.Query, q.Get("q"))
		}
		if len(r.Results) != tc.wantN {
			t.Errorf("k=%q: %d results, want %d", tc.k, len(r.Results), tc.wantN)
		}
		for i, res := range r.Results {
			if res.Rank != i+1 {
				t.Errorf("k=%q: result %d has rank %d, want %d", tc.k, i, res.Rank, i+1)
			}
			if i > 0 && res.Score > r.Results[i-1].Score {
				t.Errorf("k=%q: score rises at rank %d (%g > %g)", tc.k, res.Rank, res.Score, r.Results[i-1].Score)
			}
			if !docs[res.DocID] {
				t.Errorf("k=%q: doc_id %q is not in fiqa/corpus.parquet", tc.k, res.DocID)
			}
		}
	}
}

func TestBadRequests(t *testing.T) {
	cases := map[string]url.Values{
		"no q":    {},
		"empty q": {"q": {""}},
		"blank q": {"q": {"   "}},
		"k=0":     {"q": {"roth ira"}, "k": {"0"}},
		"k=51":    {"q": {"roth ira"}, "k": {"51"}},
		"k=-3":    {"q": {"roth ira"}, "k": {"-3"}},
		"k=abc":   {"q": {"roth ira"}, "k": {"abc"}},
		"k=2.5":   {"q": {"roth ira"}, "k": {"2.5"}},
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		code, r := search(t, cases[name])
		if code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, code)
		} else if strings.TrimSpace(r.Error) == "" {
			t.Errorf(`%s: 400 body needs a non-empty "error" field`, name)
		}
	}
}

func TestSearchQuality(t *testing.T) {
	qrels := check.FiQAQrels(t, "test")
	ids := make([]string, 0, len(qrels))
	for q := range qrels {
		ids = append(ids, q)
	}
	sort.Strings(ids) // string order, like the ids in the Parquet files
	ids = ids[:100]

	_, qc := check.ParquetS3(t, "fiqa/queries.parquet", "query_id", "text")
	text := map[string]string{}
	for i, id := range qc["query_id"] {
		text[id] = qc["text"][i]
	}

	sub := map[string]map[string]int{}
	run := map[string][]string{}
	for _, id := range ids {
		sub[id] = qrels[id]
		if text[id] == "" {
			t.Fatalf("test query %s is missing from fiqa/queries.parquet (s01)", id)
		}
		code, r := search(t, url.Values{"q": {text[id]}, "k": {"10"}})
		if code != http.StatusOK {
			t.Fatalf("query %s %q: status %d (error %q)", id, text[id], code, r.Error)
		}
		for _, res := range r.Results {
			run[id] = append(run[id], res.DocID)
		}
	}
	got := check.NDCG(run, sub, 10)
	t.Logf("nDCG@10 over the first 100 FiQA test queries = %.4f (need >= %.2f)", got, minNDCG)
	if got < minNDCG {
		t.Errorf("nDCG@10 = %.4f, want >= %.2f: is the Lambda indexing title + text, and tokenizing like s02?", got, minNDCG)
	}
}

func TestLoadSmoke(t *testing.T) {
	queries := []string{"roth ira", "capital gains tax on stocks", "should I pay off my mortgage early",
		"how does a credit score work", "index funds vs etfs", "what is a 1099 form",
		"inflation and savings accounts", "buying a house with student loans", "dividend reinvestment", "llc vs sole proprietorship"}
	// Build URLs here: invokeURL may t.Fatal, which must not run in a worker goroutine.
	urls := make([]string, len(queries))
	for i, q := range queries {
		urls[i] = invokeURL(t, url.Values{"q": {q}, "k": {"10"}})
	}
	u := func(i int) string { return urls[i%len(urls)] }

	// Warm-up: one untimed burst at the same concurrency, so every Lambda
	// environment the timed run uses has already had its cold start.
	burst := func(n int, timeout time.Duration) ([]time.Duration, []string) {
		cli := &http.Client{Timeout: timeout}
		lat := make([]time.Duration, n)
		errs := make([]string, n)
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < 10; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					start := time.Now()
					code, r, body, err := get(cli, u(i))
					lat[i] = time.Since(start)
					switch {
					case err != nil:
						errs[i] = err.Error()
					case code != http.StatusOK:
						errs[i] = fmt.Sprintf("status %d: %s %.120s", code, r.Error, body)
					}
				}
			}()
		}
		for i := 0; i < n; i++ {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		return lat, errs
	}
	if _, errs := burst(10, 2*time.Minute); firstErr(errs) != "" {
		t.Fatalf("warm-up burst (10 concurrent requests): %s", firstErr(errs))
	}

	lat, errs := burst(100, 30*time.Second)
	bad := 0
	for _, e := range errs {
		if e != "" {
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("%d of 100 requests failed; first: %s", bad, firstErr(errs))
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p50, p95 := lat[49], lat[94]
	t.Logf("100 requests at concurrency 10: p50 %v, p95 %v, max %v", p50.Round(time.Millisecond), p95.Round(time.Millisecond), lat[99].Round(time.Millisecond))
	if p95 >= maxP95 {
		t.Errorf("p95 latency %v, want < %v: is the index rebuilt on every request instead of once per environment?", p95, maxP95)
	}
}

func firstErr(errs []string) string {
	for _, e := range errs {
		if e != "" {
			return e
		}
	}
	return ""
}

func TestNoDrift(t *testing.T) {
	check.RequireDir(t, "infra")
	if _, err := exec.LookPath("tflocal"); err != nil {
		if os.Getenv("CI") == "true" {
			t.Fatal("tflocal is not on PATH in CI: check .github/workflows/stage.yml")
		}
		t.Skip("tflocal is not on PATH: install it (see README.md, Before you start) to run the drift check locally; CI always runs it")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tflocal", "plan", "-detailed-exitcode", "-input=false", "-no-color", "-lock=false")
	cmd.Dir = filepath.Join(check.RepoRoot(t), "infra")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return
	}
	tail := string(out)
	if len(tail) > 3000 {
		tail = "..." + tail[len(tail)-3000:]
	}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Fatalf("tflocal plan took longer than 5 minutes:\n%s", tail)
	case errors.As(err, &ee) && ee.ExitCode() == 2:
		t.Fatalf("drift: `tflocal plan` in infra/ wants to change something right after deploy/local.sh applied it. Every apply must converge:\n%s", tail)
	default:
		t.Fatalf("tflocal plan failed (%v):\n%s", err, tail)
	}
}
