package s09

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// mockClaude stands in for the Anthropic Messages API. It records every
// request body and answers POST /v1/messages (any query string) with a valid
// non-streaming Message whose text cites the first two [doc <id>] markers in
// the request, or only [doc does-not-exist-999] if the request contains
// HALLUCINATE-CHECK.
type mockClaude struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
}

var docMarker = regexp.MustCompile(`\[doc ([^\]\s"\\]+)\]`)

func newMock(t *testing.T) *mockClaude {
	m := &mockClaude{}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockClaude) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.bodies = append(m.bodies, r.Method+" "+r.URL.String()+"\n"+string(body))
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("request-id", "req_mock")
	if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `{"type":"error","error":{"type":"not_found_error","message":"mock only serves POST /v1/messages, got %s %s"}}`, r.Method, r.URL.Path)
		return
	}

	var text string
	if bytes.Contains(body, []byte("HALLUCINATE-CHECK")) {
		text = "This is covered in [doc does-not-exist-999]."
	} else {
		var ids []string
		for _, mm := range docMarker.FindAllSubmatch(body, -1) {
			if id := string(mm[1]); len(ids) < 2 && (len(ids) == 0 || ids[0] != id) {
				ids = append(ids, id)
			}
		}
		var cites []string
		for _, id := range ids {
			cites = append(cites, "[doc "+id+"]")
		}
		if len(cites) == 0 {
			text = "The passages do not answer this."
		} else {
			text = "According to the passages, this works as described in " + strings.Join(cites, " and ") + "."
		}
	}
	json.NewEncoder(w).Encode(map[string]any{
		"id":            "msg_mock",
		"type":          "message",
		"role":          "assistant",
		"model":         "claude-haiku-5-5",
		"content":       []map[string]any{{"type": "text", "text": text}},
		"stop_reason":   "end_turn",
		"stop_sequence": nil,
		"usage":         map[string]int{"input_tokens": 1, "output_tokens": 1},
	})
}

// calls returns the number of requests recorded so far.
func (m *mockClaude) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.bodies)
}

// since returns the requests recorded after the first n.
func (m *mockClaude) since(n int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies[n:]...)
}
