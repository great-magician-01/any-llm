package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

func TestRetryDelaySchedule(t *testing.T) {
	g := &Gateway{retryDelays: append([]time.Duration(nil), defaultRetryDelays[:]...)}
	err := &upstream.UpstreamError{StatusCode: 503}
	for attempt, want := range []time.Duration{3 * time.Second, 10 * time.Second} {
		got, ok := g.retryDelay(context.Background(), attempt, err)
		if !ok || got != want {
			t.Fatalf("attempt %d delay=(%v, %v), want (%v, true)", attempt, got, ok, want)
		}
	}
	if _, ok := g.retryDelay(context.Background(), len(defaultRetryDelays), err); ok {
		t.Fatal("second retry must exhaust the candidate instead of adding another delay")
	}
}

func TestWaitRetryBackoffAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitRetryBackoff(ctx, 0, nil, nil) {
		t.Fatal("an already-cancelled context must not proceed to another attempt")
	}
}

func TestRetryableUpstreamError(t *testing.T) {
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	transport := &upstream.TransportError{Err: errors.New("connection refused")}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{name: "transport", ctx: context.Background(), err: transport, want: true},
		{name: "wrapped transport", ctx: context.Background(), err: fmt.Errorf("attempt: %w", transport), want: true},
		{name: "http client timeout", ctx: context.Background(), err: &upstream.TransportError{Err: context.DeadlineExceeded}, want: true},
		{name: "caller context done", ctx: cancelledCtx, err: transport, want: false},
		{name: "caller canceled", ctx: context.Background(), err: &upstream.TransportError{Err: context.Canceled}, want: false},
		{name: "429", ctx: context.Background(), err: &upstream.UpstreamError{StatusCode: 429}, want: true},
		{name: "500", ctx: context.Background(), err: &upstream.UpstreamError{StatusCode: 500}, want: true},
		{name: "599", ctx: context.Background(), err: &upstream.UpstreamError{StatusCode: 599}, want: true},
		{name: "400", ctx: context.Background(), err: &upstream.UpstreamError{StatusCode: 400}, want: false},
		{name: "408", ctx: context.Background(), err: &upstream.UpstreamError{StatusCode: 408}, want: false},
		{name: "local decode", ctx: context.Background(), err: errors.New("decode response: invalid JSON"), want: false},
		{name: "nil", ctx: context.Background(), err: nil, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryableUpstreamError(tc.ctx, tc.err); got != tc.want {
				t.Fatalf("retryableUpstreamError()=%v want %v", got, tc.want)
			}
		})
	}
}

// 直连首次 503、第一次重试 429、第二次重试成功：中间异常只落记录，成功响应
// 不夹带错误；三条 usage 分别对应三次真实上游尝试。
func TestDirectRetriesRecoverAndRecordEveryAttempt(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"message":"first failure","type":"server_error"}}`))
		case 2:
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":{"message":"second failure","type":"rate_limit_error"}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		}
	}))
	t.Cleanup(srv.Close)

	g, k := setupAliasGateway(t)
	uid, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "flaky", BaseURL: srv.URL, APIKey: "sk", Format: "openai"})
	store.AddModel(g.db, uid, store.UpstreamModel{ModelName: "m"})
	w := aliasRequest(t, g, k.Key, `{"model":"flaky/m","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "recovered") || strings.Contains(w.Body.String(), "failure") {
		t.Fatalf("status=%d body=%s, want only the recovered response", w.Code, w.Body.String())
	}
	if calls.Load() != 3 {
		t.Fatalf("upstream calls=%d want 3", calls.Load())
	}
	records, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 3 {
		t.Fatalf("usage records=%d want 3", total)
	}
	var errorRows, okRows int
	for _, rec := range records {
		switch rec.Status {
		case "error":
			errorRows++
			if rec.ErrorCode != 429 && rec.ErrorCode != 503 {
				t.Fatalf("error record code=%d want 429 or 503", rec.ErrorCode)
			}
		case "ok":
			okRows++
			if rec.TotalTokens != 2 {
				t.Fatalf("success record tokens=%d want 2", rec.TotalTokens)
			}
		}
	}
	if errorRows != 2 || okRows != 1 {
		t.Fatalf("usage rows error/ok=%d/%d want 2/1: %+v", errorRows, okRows, records)
	}
}

// 别名首选候选首次失败后，同请求重试成功：内层重试不能被自己写入的冷却
// 跳过；成功清冷却，下一请求仍先命中首选，而不是无谓故障转移。
func TestAliasRetryRecoveryClearsCooldown(t *testing.T) {
	var firstCalls atomic.Int64
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if firstCalls.Add(1) == 1 {
			w.WriteHeader(500)
			_, _ = w.Write([]byte(`{"error":{"message":"temporary alias failure","type":"server_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"from-first-recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(first.Close)
	second := okUpstreamServer(t, "from-second")

	g, k := setupAliasGateway(t)
	uid1, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "first", BaseURL: first.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "second", BaseURL: second.URL, APIKey: "sk", Format: "openai"})
	_, err := store.CreateAlias(g.db, &store.ModelAlias{Name: "fixed-retry", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"fixed-retry","messages":[{"role":"user","content":"hi"}]}`
	for i := 1; i <= 2; i++ {
		w := aliasRequest(t, g, k.Key, body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "from-first-recovered") {
			t.Fatalf("request %d status=%d body=%s", i, w.Code, w.Body.String())
		}
		if len(g.fail.until) != 0 {
			t.Fatalf("request %d left cooldown entries after retry recovery: %+v", i, g.fail.until)
		}
	}
	if firstCalls.Load() != 3 {
		t.Fatalf("first candidate calls=%d want 3 (error+retry success, then next request success)", firstCalls.Load())
	}
	_, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 3 {
		t.Fatalf("usage records=%d want 3 (error+ok, then ok)", total)
	}
}

// 上游在回任何 HTTP 头之前断开连接，属于 TransportError；直连必须在同一候选
// 上重试，而不是把本地响应解码错误或别的本地错误纳入重试范围。
func TestDirectNetworkErrorRetries(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			_, _ = io.Copy(io.Discard, r.Body)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"network-recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(srv.Close)

	g, k := setupAliasGateway(t)
	uid, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "network", BaseURL: srv.URL, APIKey: "sk", Format: "openai"})
	store.AddModel(g.db, uid, store.UpstreamModel{ModelName: "m"})
	w := aliasRequest(t, g, k.Key, `{"model":"network/m","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "network-recovered") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("upstream calls=%d want 2", calls.Load())
	}
	_, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 2 {
		t.Fatalf("usage records=%d want 2 (transport error+ok)", total)
	}
}

func TestNonRetryableFailuresSingleAttempt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		wantStatus int
	}{
		{name: "http 400", status: 400, body: `{"error":{"message":"bad request","type":"invalid_request_error"}}`, wantStatus: 400},
		{name: "response decode", status: 200, body: `{not-json`, wantStatus: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			g, k := setupAliasGateway(t)
			uid, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "one", BaseURL: srv.URL, APIKey: "sk", Format: "openai"})
			store.AddModel(g.db, uid, store.UpstreamModel{ModelName: "m"})
			w := aliasRequest(t, g, k.Key, `{"model":"one/m","messages":[{"role":"user","content":"hi"}]}`)
			if w.Code != tc.wantStatus || calls.Load() != 1 {
				t.Fatalf("status=%d calls=%d, want status=%d calls=1; body=%s", w.Code, calls.Load(), tc.wantStatus, w.Body.String())
			}
			_, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
			if total != 1 {
				t.Fatalf("usage records=%d want 1", total)
			}
		})
	}
}

// 首次失败后进入一小时退避，便于确定请求正在等待而不是调用上游。此时并发槽
// 必须已经释放；取消客户端 context 要立即结束请求，且不能再发起第二次调用。
func TestRetryBackoffClientCancelReleasesSlot(t *testing.T) {
	firstHit := make(chan struct{})
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(firstHit)
		}
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":{"message":"boom","type":"server_error"}}`))
	}))
	t.Cleanup(srv.Close)

	g, k := setupAliasGateway(t)
	g.retryDelays = []time.Duration{time.Hour, time.Hour}
	uid, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "slow-retry", BaseURL: srv.URL, APIKey: "sk", Format: "openai", MaxConcurrent: 1})
	store.AddModel(g.db, uid, store.UpstreamModel{ModelName: "m"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"slow-retry/m","messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+k.Key)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		g.ServeHTTP(w, req)
		close(done)
	}()

	select {
	case <-firstHit:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream was never called")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		metrics := g.conc.snapshot()
		if len(metrics) == 1 && metrics[0].UpstreamID == uid && metrics[0].InFlight == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("concurrency slot was not released before backoff: %+v", metrics)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not stop promptly when backoff was canceled")
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls=%d want 1 after canceled backoff", calls.Load())
	}
	_, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 1 {
		t.Fatalf("usage records=%d want only the completed failed attempt", total)
	}
}

// 流式首次 503 后进入真实的一小段退避：等待期间必须继续向客户端发 keep-alive，
// 第二次调用建立成功后只转发成功流，不把第一次异常写成带内错误帧。
func TestStreamRetryBackoffKeepsAlive(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"message":"temporary","type":"server_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"stream-recovered\"}}]}\n\n"))
		f.Flush()
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		f.Flush()
	}))
	t.Cleanup(srv.Close)

	g, k := setupAliasGateway(t)
	g.retryDelays = []time.Duration{1200 * time.Millisecond, 0}
	uid, _ := store.CreateUpstream(g.db, &store.Upstream{Name: "stream-retry", BaseURL: srv.URL, APIKey: "sk", Format: "openai"})
	store.AddModel(g.db, uid, store.UpstreamModel{ModelName: "m"})
	w := aliasRequest(t, g, k.Key, `{"model":"stream-retry/m","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "stream-recovered") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("status=%d body=%s", w.Code, body)
	}
	if calls.Load() != 2 {
		t.Fatalf("upstream calls=%d want 2", calls.Load())
	}
	if strings.Count(body, ": kp") == 0 {
		t.Fatalf("no keep-alive was sent during stream retry backoff: %q", body)
	}
	if strings.Contains(body, "temporary") {
		t.Fatalf("intermediate upstream error leaked into successful stream: %q", body)
	}
	_, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 2 {
		t.Fatalf("usage records=%d want 2 (error+ok)", total)
	}
}
