package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
)

// keyRecordingServer 记录每次请求携带的上游 API key，并按 handler 行为应答。
func keyRecordingServer(t *testing.T, fn func(w http.ResponseWriter, key string)) (*httptest.Server, *[]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		keys = append(keys, key)
		mu.Unlock()
		fn(w, key)
	}))
	t.Cleanup(srv.Close)
	return srv, &keys, &mu
}

func okJSON(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
}

func rateLimited429(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(429)
	w.Write([]byte(`{"error":{"message":"` + msg + `","type":"rate_limit_error"}}`))
}

// multiKeyUpstream 创建一个多 key 上游（顺序即配置顺序）并返回读回后的行（含 key ID）。
func multiKeyUpstream(t *testing.T, g *Gateway, name, baseURL string, keys ...store.UpstreamKey) *store.Upstream {
	t.Helper()
	id, err := store.CreateUpstream(g.db, &store.Upstream{Name: name, BaseURL: baseURL, Format: "openai", Keys: keys})
	if err != nil {
		t.Fatalf("create upstream %s: %v", name, err)
	}
	store.AddModel(g.db, id, store.UpstreamModel{ModelName: "m"})
	u, err := store.GetUpstreamByID(g.db, id)
	if err != nil {
		t.Fatalf("load upstream %s: %v", name, err)
	}
	return u
}

// 多 key 非流式：首选 key 返回 429 → 立即换第二把 key 成功（不退避重试同一把 key），
// 命中的 key 冷却 60 秒：后续请求直接走第二把；到期后首选 key 重新参与尝试。
func TestMultiKey429RotatesAndCoolsDownNonStream(t *testing.T) {
	var k1Hits, k2Hits atomic.Int64
	srv, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		switch key {
		case "sk-k1":
			k1Hits.Add(1)
			rateLimited429(w, "key1 limited")
		case "sk-k2":
			k2Hits.Add(1)
			okJSON(w, "from-k2")
		default:
			http.Error(w, "unexpected key "+key, 500)
		}
	})
	g, k := setupAliasGateway(t)
	g.keys.ttl = 250 * time.Millisecond
	u := multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: true},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true},
	)
	body := `{"model":"mk/m","messages":[{"role":"user","content":"hi"}]}`

	// 第一次：k1 429 → 立即 k2 成功；只调用两次上游（不是单 key 路径的 3 次重试）。
	w := aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-k2") || strings.Contains(w.Body.String(), "key1 limited") {
		t.Fatalf("first request status=%d body=%s", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 1 || k2Hits.Load() != 1 {
		t.Fatalf("hits k1=%d k2=%d want 1/1", k1Hits.Load(), k2Hits.Load())
	}
	// 用量按 key 归属：k1 的失败 + k2 的成功各一条。
	records, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 2 {
		t.Fatalf("usage records=%d want 2", total)
	}
	byKey := map[int64]store.UsageRecord{}
	for _, rec := range records {
		if rec.UpstreamKeyID == nil {
			t.Fatalf("record missing upstream_key_id: %+v", rec)
		}
		byKey[*rec.UpstreamKeyID] = rec
	}
	if r := byKey[u.Keys[0].ID]; r.Status != "error" || r.ErrorCode != 429 {
		t.Fatalf("key1 record=%+v want error 429", r)
	}
	if r := byKey[u.Keys[1].ID]; r.Status != "ok" || r.TotalTokens != 2 {
		t.Fatalf("key2 record=%+v want ok tokens=2", r)
	}

	// 冷却期内第二次请求：直接跳过 k1，只调用 k2 一次且成功。
	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-k2") {
		t.Fatalf("second request status=%d body=%s", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 1 || k2Hits.Load() != 2 {
		t.Fatalf("cooling window hits k1=%d k2=%d want 1/2", k1Hits.Load(), k2Hits.Load())
	}

	// 冷却到期后 k1 重新参与尝试（再次 429 后继续切 k2）。
	time.Sleep(300 * time.Millisecond)
	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-k2") {
		t.Fatalf("post-cooldown request status=%d body=%s", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 2 || k2Hits.Load() != 3 {
		t.Fatalf("post-cooldown hits k1=%d k2=%d want 2/3", k1Hits.Load(), k2Hits.Load())
	}
}

// 全部 key 429：首次请求每把 key 只试一次并回最后一个真实 429；冷却期内不再穿透
// 上游，回合成 429（文案点明 cooling）；到期后恢复重试。
func TestMultiKeyAllRateLimitedThenCoolingRecovers(t *testing.T) {
	var hits atomic.Int64
	srv, seen, mu := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		hits.Add(1)
		rateLimited429(w, "quota exhausted")
	})
	g, k := setupAliasGateway(t)
	g.keys.ttl = 250 * time.Millisecond
	multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: true},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true},
	)
	body := `{"model":"mk/m","messages":[{"role":"user","content":"hi"}]}`

	w := aliasRequest(t, g, k.Key, body)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "quota exhausted") {
		t.Fatalf("first request status=%d body=%s, want upstream 429", w.Code, w.Body.String())
	}
	if hits.Load() != 2 {
		t.Fatalf("first request upstream hits=%d want 2 (one attempt per key)", hits.Load())
	}
	mu.Lock()
	if len(*seen) != 2 || (*seen)[0] != "sk-k1" || (*seen)[1] != "sk-k2" {
		t.Fatalf("key order=%v want [sk-k1 sk-k2]", *seen)
	}
	mu.Unlock()

	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "cooling down") {
		t.Fatalf("cooling request status=%d body=%s, want synthetic cooling 429", w.Code, w.Body.String())
	}
	if hits.Load() != 2 {
		t.Fatalf("cooling request must not reach upstream: hits=%d want 2", hits.Load())
	}

	time.Sleep(300 * time.Millisecond)
	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "quota exhausted") {
		t.Fatalf("recovered request status=%d body=%s", w.Code, w.Body.String())
	}
	if hits.Load() != 4 {
		t.Fatalf("recovered hits=%d want 4", hits.Load())
	}
}

// 多 key 流式：k1 429 后立即换 k2，客户端只看到 keep-alive 与 k2 的正常 SSE 流；
// 后续请求冷却期内直接用 k2。
func TestMultiKey429RotatesStream(t *testing.T) {
	var k1Hits, k2Hits atomic.Int64
	srv, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		switch key {
		case "sk-k1":
			k1Hits.Add(1)
			rateLimited429(w, "stream key1 limited")
		case "sk-k2":
			k2Hits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			f := w.(http.Flusher)
			w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"stream-k2\"}}]}\n\n"))
			f.Flush()
			w.Write([]byte("data: [DONE]\n\n"))
			f.Flush()
		default:
			http.Error(w, "unexpected key", 500)
		}
	})
	g, k := setupAliasGateway(t)
	u := multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: true},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true},
	)
	body := `{"model":"mk/m","messages":[{"role":"user","content":"hi"}],"stream":true}`

	w := aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "stream-k2") || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatalf("first stream status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "rate_limit_error") || strings.Contains(w.Body.String(), "stream key1 limited") {
		t.Fatalf("stream must not expose key1 error frame: %s", w.Body.String())
	}
	if k1Hits.Load() != 1 || k2Hits.Load() != 1 {
		t.Fatalf("stream hits k1=%d k2=%d want 1/1", k1Hits.Load(), k2Hits.Load())
	}
	records, total, _ := store.UsageRecordsList(g.db, 1, 10, "")
	if total != 2 {
		t.Fatalf("stream usage records=%d want 2", total)
	}
	byKey := map[int64]store.UsageRecord{}
	for _, rec := range records {
		if rec.UpstreamKeyID == nil {
			t.Fatalf("stream record missing upstream_key_id: %+v", rec)
		}
		byKey[*rec.UpstreamKeyID] = rec
	}
	if r := byKey[u.Keys[0].ID]; r.Status != "error" || r.ErrorCode != 429 || !r.Stream {
		t.Fatalf("key1 stream record=%+v want error 429 stream", r)
	}
	if r := byKey[u.Keys[1].ID]; r.Status != "ok" || !r.Stream {
		// 该假上游 SSE 未带 usage，tokens 为 0 正常；关键在状态与 key 归属。
		t.Fatalf("key2 stream record=%+v want ok stream", r)
	}

	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "stream-k2") {
		t.Fatalf("second stream status=%d body=%s", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 1 || k2Hits.Load() != 2 {
		t.Fatalf("stream cooling hits k1=%d k2=%d want 1/2", k1Hits.Load(), k2Hits.Load())
	}
}

// 多 key 上游的 429 只冷却单把 key，不得把整个候选（别名链里的上游+模型）打进
// failureCache：后续请求仍应优先用同一候选的健康 key，而不是跳到下一候选。
func TestMultiKey429DoesNotCoolAliasCandidate(t *testing.T) {
	var aK1, aK2, bHits atomic.Int64
	srvA, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		if key == "sk-a1" {
			aK1.Add(1)
			rateLimited429(w, "a1 limited")
			return
		}
		aK2.Add(1)
		okJSON(w, "from-a")
	})
	srvB, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		bHits.Add(1)
		okJSON(w, "from-b")
	})
	g, k := setupAliasGateway(t)
	ua := multiKeyUpstream(t, g, "a", srvA.URL,
		store.UpstreamKey{APIKey: "sk-a1", Enabled: true},
		store.UpstreamKey{APIKey: "sk-a2", Enabled: true},
	)
	ub := multiKeyUpstream(t, g, "b", srvB.URL, store.UpstreamKey{APIKey: "sk-b1", Enabled: true})
	store.CreateAlias(g.db, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: ua.ID, ModelName: "m"},
		{UpstreamID: ub.ID, ModelName: "m"},
	}})
	body := `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`
	for i := 1; i <= 2; i++ {
		w := aliasRequest(t, g, k.Key, body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "from-a") {
			t.Fatalf("request %d status=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	if aK1.Load() != 1 || aK2.Load() != 2 || bHits.Load() != 0 {
		t.Fatalf("hits a-k1=%d a-k2=%d b=%d want 1/2/0 (per-key cooldown must not mark whole candidate failed)", aK1.Load(), aK2.Load(), bHits.Load())
	}
}

// key 级日 token 限额：超限的 key 被跳过、换下一把；全部 key 超限时回 429 且不调用上游。
func TestPerKeyTokenLimitSkipsExhaustedKeys(t *testing.T) {
	var k1Hits, k2Hits atomic.Int64
	srv, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		if key == "sk-k1" {
			k1Hits.Add(1)
		} else {
			k2Hits.Add(1)
		}
		okJSON(w, "ok-"+key)
	})
	g, k := setupAliasGateway(t)
	u := multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: true, DailyTokenLimit: 100},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true, DailyTokenLimit: 100},
	)
	body := `{"model":"mk/m","messages":[{"role":"user","content":"hi"}]}`

	seedUsage := func(keyID int64, total int) {
		t.Helper()
		kid := keyID
		uid := u.ID
		if err := store.InsertUsage(g.db, &store.UsageRecord{
			UpstreamID: &uid, UpstreamKeyID: &kid, UpstreamName: u.Name, Model: "m",
			InFormat: "openai", UpFormat: "openai", TotalTokens: total,
			PromptTokens: total, Status: "ok", CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// k1 已用满日限额：首个请求应跳过 k1 直接用 k2。
	seedUsage(u.Keys[0].ID, 100)
	w := aliasRequest(t, g, k.Key, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ok-sk-k2") {
		t.Fatalf("status=%d body=%s want routed to k2", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 0 || k2Hits.Load() != 1 {
		t.Fatalf("hits k1=%d k2=%d want 0/1", k1Hits.Load(), k2Hits.Load())
	}
	// k2 也用满：全部 key 超限 → 429 且不再调用上游。
	seedUsage(u.Keys[1].ID, 100)
	w = aliasRequest(t, g, k.Key, body)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "daily token limit exceeded for upstream API key") {
		t.Fatalf("status=%d body=%s want per-key limit 429", w.Code, w.Body.String())
	}
	if k1Hits.Load() != 0 || k2Hits.Load() != 1 {
		t.Fatalf("over-limit request must not reach upstream: hits k1=%d k2=%d", k1Hits.Load(), k2Hits.Load())
	}
}

// 多月 token 限额同样生效；流式路径在全部 key 超限时头部未 flush，回干净 429。
func TestPerKeyMonthlyLimitAndStreamClean429(t *testing.T) {
	srv, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) { okJSON(w, "should-not-happen") })
	g, k := setupAliasGateway(t)
	u := multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: true, MonthlyTokenLimit: 50},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true, MonthlyTokenLimit: 50},
	)
	for i := range u.Keys {
		kid := u.Keys[i].ID
		uid := u.ID
		if err := store.InsertUsage(g.db, &store.UsageRecord{
			UpstreamID: &uid, UpstreamKeyID: &kid, UpstreamName: u.Name, Model: "m",
			InFormat: "openai", UpFormat: "openai", TotalTokens: 50, PromptTokens: 50,
			Status: "ok", CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	w := aliasRequest(t, g, k.Key, `{"model":"mk/m","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "monthly token limit exceeded for upstream API key") {
		t.Fatalf("stream all-keys-limited status=%d body=%s want clean 429", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
		t.Fatalf("clean 429 must not be SSE: content-type=%q", ct)
	}
}

// 禁用的 key 被跳过，可用 key 按配置顺序稳定优先使用（不轮询）。
func TestMultiKeySkipsDisabledAndUsesConfigOrder(t *testing.T) {
	var k2, k3 atomic.Int64
	srv, _, _ := keyRecordingServer(t, func(w http.ResponseWriter, key string) {
		if key == "sk-k2" {
			k2.Add(1)
		} else if key == "sk-k3" {
			k3.Add(1)
		}
		okJSON(w, "ok-"+key)
	})
	g, k := setupAliasGateway(t)
	multiKeyUpstream(t, g, "mk", srv.URL,
		store.UpstreamKey{APIKey: "sk-k1", Enabled: false},
		store.UpstreamKey{APIKey: "sk-k2", Enabled: true},
		store.UpstreamKey{APIKey: "sk-k3", Enabled: true},
	)
	body := `{"model":"mk/m","messages":[{"role":"user","content":"hi"}]}`
	for i := 0; i < 2; i++ {
		w := aliasRequest(t, g, k.Key, body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "ok-sk-k2") {
			t.Fatalf("request %d status=%d body=%s want k2", i, w.Code, w.Body.String())
		}
	}
	if k2.Load() != 2 || k3.Load() != 0 {
		t.Fatalf("hits k2=%d k3=%d want 2/0", k2.Load(), k3.Load())
	}
}

// keyCooldown 单元测试：mark/down/到期自动清理/隐式 key(<=0) 不记录。
func TestKeyCooldownTTL(t *testing.T) {
	c := newKeyCooldown()
	now := time.Now()
	c.mark(1, 0, now)
	if c.down(1, 0, now) {
		t.Fatal("implicit key id<=0 must never enter cooldown")
	}
	c.mark(1, 7, now)
	if !c.down(1, 7, now.Add(time.Second)) {
		t.Fatal("marked key should be down inside TTL")
	}
	if c.down(1, 8, now) {
		t.Fatal("other key of same upstream must not be down")
	}
	if c.down(2, 7, now) {
		t.Fatal("same key id on other upstream must not be down")
	}
	if c.down(1, 7, now.Add(keyCooldownTTL)) {
		t.Fatal("key should leave cooldown at TTL boundary")
	}
	if len(c.until) != 0 {
		t.Fatalf("expired entry should be evicted, got %d", len(c.until))
	}
}
