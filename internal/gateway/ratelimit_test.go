package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
)

// 滑动窗口单元行为：达到上限即拒、旧请求滑出后恢复、按 key 隔离、改限即时生效。
func TestRPMLimiterWindow(t *testing.T) {
	l := newRPMLimiter()
	k1 := &store.ExtKey{ID: 1, RPMLimit: 2}
	k2 := &store.ExtKey{ID: 2, RPMLimit: 2}
	t0 := time.Now()

	if !l.allow(k1, t0) || !l.allow(k1, t0.Add(time.Second)) {
		t.Fatal("前两个请求应放行")
	}
	if l.allow(k1, t0.Add(2*time.Second)) {
		t.Fatal("窗口内第 3 个请求应拒绝")
	}
	// 被拒的请求不计数：再拒一次不延长封禁。
	if l.allow(k1, t0.Add(3*time.Second)) {
		t.Fatal("被拒的请求不应计入窗口")
	}
	// 按 key 隔离：k2 与 k1 的窗口互不影响。
	if !l.allow(k2, t0.Add(3*time.Second)) || !l.allow(k2, t0.Add(4*time.Second)) {
		t.Fatal("其它 key 的窗口应独立")
	}
	// 61 秒后最早的请求滑出窗口，名额恢复。
	if !l.allow(k1, t0.Add(61*time.Second)) {
		t.Fatal("旧请求滑出窗口后应恢复放行")
	}
}

// 0 = 不限：不放行任何计数，多少请求都过。
func TestRPMLimiterZeroUnlimited(t *testing.T) {
	l := newRPMLimiter()
	k := &store.ExtKey{ID: 1, RPMLimit: 0}
	now := time.Now()
	for i := 0; i < 100; i++ {
		if !l.allow(k, now) {
			t.Fatalf("rpm_limit=0 应不限，第 %d 个请求被拒", i+1)
		}
	}
	if len(l.wins) != 0 {
		t.Fatalf("不限的 key 不应留下窗口条目，got %d", len(l.wins))
	}
}

// 改限即时生效：调大立即多放行；调小后窗口内已计数的请求继续占名额直到滑出。
func TestRPMLimiterLimitChange(t *testing.T) {
	l := newRPMLimiter()
	k := &store.ExtKey{ID: 1, RPMLimit: 1}
	t0 := time.Now()
	if !l.allow(k, t0) {
		t.Fatal("首个请求应放行")
	}
	if l.allow(k, t0.Add(time.Second)) {
		t.Fatal("达到上限应拒绝")
	}
	k.RPMLimit = 3 // 管理端调大：下一个请求即生效
	if !l.allow(k, t0.Add(2*time.Second)) {
		t.Fatal("调大上限后应立即放行")
	}
	k.RPMLimit = 1 // 调小：已计数的请求占名额直到滑出
	if l.allow(k, t0.Add(3*time.Second)) {
		t.Fatal("调小上限后窗口内已计数的请求应继续占名额")
	}
	// 窗口内最晚的请求在 t0+2s：t0+63s 时全部滑出，名额恢复。
	if !l.allow(k, t0.Add(63*time.Second)) {
		t.Fatal("全部滑出后应恢复放行")
	}
}

// HTTP 层：超限回 429 rate_limit_error，且 /v1/models 与完成端点共用同一窗口。
func TestExtKeyRPMLimitExceeded(t *testing.T) {
	g, d := setupGateway(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 2, nil)

	// model 故意写成无斜杠的非法名：RPM 检查在 400 之前，请求计数但不触达
	// 派发（测试网关没有上游客户端）。
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"nonexistent"}`))
		req.Header.Set("Authorization", "Bearer "+k.Key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		return w
	}
	// 前两个请求通过 RPM 检查（落到模型名 400，只要不是 429）。
	for i := 0; i < 2; i++ {
		if w := post(); w.Code != 400 {
			t.Fatalf("第 %d 个请求应为模型名 400: status=%d body=%s", i+1, w.Code, w.Body.String())
		}
	}
	// 第三个请求被 RPM 拒绝。
	if w := post(); w.Code != 429 || !strings.Contains(w.Body.String(), "rate_limit_error") {
		t.Fatalf("超限应 429 rate_limit_error: status=%d body=%s", w.Code, w.Body.String())
	}
	// /v1/models 共用同一窗口：此刻同样被拒。
	req := httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+k.Key)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 429 {
		t.Fatalf("/v1/models 应共用 RPM 窗口: status=%d", w.Code)
	}
}

// HTTP 层：rpm_limit=0（默认）不限。
func TestExtKeyRPMZeroUnlimited(t *testing.T) {
	g, d := setupGateway(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest("GET", "/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+k.Key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("第 %d 个请求 status=%d want 200", i+1, w.Code)
		}
	}
}
