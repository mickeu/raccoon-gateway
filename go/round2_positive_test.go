package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A downstream that reaches its deadline without a real 30-second wait.
// It executes production relay write/flush handling and confirms it stops reading.
type round2SlowWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	writes   int
}

func (w *round2SlowWriter) SetWriteDeadline(d time.Time) error { w.deadline = d; return nil }
func (w *round2SlowWriter) Write(b []byte) (int, error) {
	w.writes++
	return 0, context.DeadlineExceeded
}
func (w *round2SlowWriter) FlushError() error {
	if w.writes > 0 {
		return context.DeadlineExceeded
	}
	return nil
}

type round2CountBody struct {
	io.Reader
	reads  int
	closed bool
}

func (b *round2CountBody) Read(p []byte) (int, error) { b.reads++; return b.Reader.Read(p) }
func (b *round2CountBody) Close() error               { b.closed = true; return nil }
func TestRound2RelaySlowDownstreamStopsAndCloses(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{true: "SSE", false: "buffered"}[stream], func(t *testing.T) {
			text := `{"usage":{"prompt_tokens":1,"completion_tokens":2}}`
			if stream {
				text = "data: " + text + "\n\ndata: [DONE]\n\n"
			}
			body := &round2CountBody{Reader: strings.NewReader(text)}
			resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: body}
			w := &round2SlowWriter{ResponseRecorder: httptest.NewRecorder()}
			u := &usageAcc{}
			var code int
			if stream {
				code, _ = relayStream(w, httptest.NewRequest("POST", "/chat", nil), resp, u)
			} else {
				code, _ = relayBuffered(w, httptest.NewRequest("POST", "/chat", nil), resp, u)
			}
			if code != 499 || !body.closed || w.writes != 1 || w.deadline.IsZero() {
				t.Fatalf("write failure not bounded: code=%d closed=%t writes=%d", code, body.closed, w.writes)
			}
			if stream && u.final {
				t.Fatal("failed SSE delivery falsely finalized usage")
			}
		})
	}
}

func TestRound2SSEIncompleteUnseenAndResumedChoice(t *testing.T) {
	cases := []string{
		"data: {\"choices\":[{\"index\":1,\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":2}}\n\n",
		"data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[{\"index\":0,\"finish_reason\":null}]}\n\n",
	}
	for i, text := range cases {
		u := &usageAcc{expected: 2}
		code, _ := relayStream(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", nil), dataResponse(200, text), u)
		if code != 502 || u.final {
			t.Fatalf("case %d incorrectly complete: %d %+v", i, code, u)
		}
	}
}

func TestRound2LoginEditWaitsForInFlightAuthentication(t *testing.T) {
	p := dataSetup(t, "A")
	p.mu.Lock()
	delete(p.tokens, "A")
	p.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return dataResponse(200, `{"data":{"access_token":"synthetic-new-access","refresh_token":"synthetic-new-refresh"}}`), nil
	})
	logged := make(chan error, 1)
	go func() { _, err := p.token(context.Background(), "A"); logged <- err }()
	<-entered
	edited := make(chan error, 1)
	go func() { edited <- p.setAccounts([]byte(`{"phones":["B"],"password":"synthetic-edited"}`)) }()
	// The edit cannot publish while the old login holds authMu.
	select {
	case <-edited:
		t.Fatal("edit bypassed authentication barrier")
	default:
	}
	close(release)
	if err := <-logged; err != nil {
		t.Fatal(err)
	}
	if err := <-edited; err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	_, exists := p.tokens["A"]
	present := p.phonePresentLocked("A")
	p.mu.Unlock()
	if exists || present {
		t.Fatal("in-flight login resurrected removed account")
	}
}
