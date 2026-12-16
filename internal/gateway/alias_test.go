package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

// okUpstreamServer 返回一个固定应答指定文本的 OpenAI 格式假上游。
func okUpstreamServer(t *testing.T, text string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// failUpstreamServer 返回一个恒以给定状态码报错的假上游。
func failUpstreamServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(`{"error":{"message":"boom","type":"server_error"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setupAliasGateway(t *testing.T) (*Gateway, *store.ExtKey) {
	t.Helper()
	g, d := setupGateway(t)
	k, _ := store.CreateExtKey(d, "test", "", 0, 0, 0, nil)
	g.client = upstream.NewClient(http.DefaultClient)
	return g, k
}

func aliasRequest(t *testing.T, g *Gateway, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

// 别名解析：无 / 的固定模型名路由到绑定的上游与真实模型。
func TestAliasRouting(t *testing.T) {
	srv := okUpstreamServer(t, "from-alias")
	g, k := setupAliasGateway(t)
	d := g.db
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "oai", BaseURL: srv.URL, APIKey: "sk", Format: "openai"})
	if _, err := store.CreateAlias(d, &store.ModelAlias{Name: "fixed-gpt", Bindings: []store.AliasBinding{{UpstreamID: uid, ModelName: "gpt-4o"}}}); err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed-gpt","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "from-alias") {
		t.Fatalf("body=%s", w.Body.String())
	}
	// 用量记录记实际上游模型
	records, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 1 || records[0].Model != "gpt-4o" || records[0].UpstreamName != "oai" || records[0].Status != "ok" {
		t.Fatalf("records=%+v total=%d", records, total)
	}
}

// 多配置：网关只解析 active_profile 的绑定；一键切换后下一个请求立即走新配置
// （缓存由 store 写路径逐出，无需重启/TTL）。
func TestAliasActiveProfileRoutingAndSwitch(t *testing.T) {
	peak := okUpstreamServer(t, "from-peak")
	valley := okUpstreamServer(t, "from-valley")
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "peak", BaseURL: peak.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "valley", BaseURL: valley.URL, APIKey: "sk", Format: "openai"})
	id, err := store.CreateAlias(d, &store.ModelAlias{Name: "fixed", ActiveProfile: "峰期", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "peak-model", Profile: "峰期"},
		{UpstreamID: uid2, ModelName: "valley-model", Profile: "谷期"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-peak") {
		t.Fatalf("peak: status=%d body=%s", w.Code, w.Body.String())
	}

	if err := store.SetAliasActiveProfile(d, id, "谷期"); err != nil {
		t.Fatal(err)
	}
	w = aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-valley") {
		t.Fatalf("valley: status=%d body=%s", w.Code, w.Body.String())
	}

	// usage 记录的是实际被调用的上游模型
	records, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 2 {
		t.Fatalf("usage records=%d want 2", total)
	}
	models := map[string]bool{}
	for _, r := range records {
		models[r.Model] = true
	}
	if !models["peak-model"] || !models["valley-model"] {
		t.Fatalf("usage models=%+v", models)
	}
}

// 当前生效配置的绑定全部不可用 → 404（不回落到另一套配置）；切到另一套后恢复。
func TestAliasActiveProfileNoFallback(t *testing.T) {
	peak := okUpstreamServer(t, "from-peak")
	valley := okUpstreamServer(t, "from-valley")
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "peak", BaseURL: peak.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "valley", BaseURL: valley.URL, APIKey: "sk", Format: "openai"})
	id, err := store.CreateAlias(d, &store.ModelAlias{Name: "fixed", ActiveProfile: "峰期", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "peak-model", Profile: "峰期"},
		{UpstreamID: uid2, ModelName: "valley-model", Profile: "谷期"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	u1, _ := store.GetUpstreamByID(d, uid1)
	u1.Enabled = false
	if err := store.UpdateUpstream(d, u1); err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 404 || strings.Contains(w.Body.String(), "from-valley") {
		t.Fatalf("must not fall back to another profile: status=%d body=%s", w.Code, w.Body.String())
	}

	if err := store.SetAliasActiveProfile(d, id, "谷期"); err != nil {
		t.Fatal(err)
	}
	w = aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-valley") {
		t.Fatalf("after switch: status=%d body=%s", w.Code, w.Body.String())
	}
}

// 非流式故障转移：首选候选 500 先重试 2 次，耗尽后切到第二候选；每次尝试各记一条 usage。
func TestAliasFailoverNonStream(t *testing.T) {
	bad := failUpstreamServer(t, 500)
	good := okUpstreamServer(t, "from-second")
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "bad", BaseURL: bad.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "good", BaseURL: good.URL, APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "from-second") {
		t.Fatalf("body=%s", w.Body.String())
	}
	records, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 4 {
		t.Fatalf("usage records=%d want 4 (3 error+ok)", total)
	}
	var errRec, okRec int
	for _, r := range records {
		switch {
		case r.Status == "error" && r.UpstreamName == "bad" && r.Model == "m1":
			errRec++
		case r.Status == "ok" && r.UpstreamName == "good" && r.Model == "m2" && r.TotalTokens == 2:
			okRec++
		}
	}
	if errRec != 3 || okRec != 1 {
		t.Fatalf("records=%+v", records)
	}
}

// 流式故障转移：首选候选失败并重试 2 次后，客户端透明地收到第二候选的流。
func TestAliasFailoverStream(t *testing.T) {
	bad := failUpstreamServer(t, 500)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hi\"}}]}\n\n"))
		f.Flush()
		w.Write([]byte("data: [DONE]\n\n"))
		f.Flush()
	}))
	defer good.Close()

	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "bad", BaseURL: bad.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "good", BaseURL: good.URL, APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"content":"Hi"`) || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatalf("stream body=%s", w.Body.String())
	}
	// 不得包含带内错误帧（故障转移对客户端透明）
	var sawErr bool
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, `"error"`) {
			sawErr = true
		}
	}
	if sawErr {
		t.Fatalf("stream contains error frame: %s", w.Body.String())
	}
	_, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 4 {
		t.Fatalf("usage records=%d want 4", total)
	}
}

// 全部候选失败：按最后一个错误映射回客户端格式。后续请求可以冷却并跳过
// 前面的候选，但最后一个候选仍必须实际调用，不能改回合成的 cooldown 错误。
func TestAliasAllCandidatesFail(t *testing.T) {
	bad1, bad1Hits := countingFailServer(t, 500)
	bad2, bad2Hits := countingFailServer(t, 429)
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "bad1", BaseURL: bad1.URL, APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "bad2", BaseURL: bad2.URL, APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})

	body := `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`
	for i := 1; i <= 2; i++ {
		w := aliasRequest(t, g, k.Key, body)
		if w.Code != 429 || !strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "failure cooldown") {
			t.Fatalf("request %d status=%d want last candidate's original 429, body=%s", i, w.Code, w.Body.String())
		}
	}
	if bad1Hits.Load() != 3 || bad2Hits.Load() != 6 {
		t.Fatalf("upstream hits=(%d, %d), want (3, 6): first retries then cools down, last retries on every request", bad1Hits.Load(), bad2Hits.Load())
	}
	// 第一次两候选各 3 条 error；第二次首选冷却跳过，末尾再记 3 条。
	_, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 9 {
		t.Fatalf("usage records=%d want 9 (3+3, then final candidate 3)", total)
	}
}

// 别名存在但绑定全部不可用（上游已删）→ 404。
func TestAliasNoAvailableBindings(t *testing.T) {
	g, k := setupAliasGateway(t)
	d := g.db
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "oai", BaseURL: "http://127.0.0.1:1", APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{{UpstreamID: uid, ModelName: "m"}}})
	if err := store.DeleteUpstream(d, uid); err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[]}`)
	if w.Code != 404 {
		t.Fatalf("status=%d want 404, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "no available bindings") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

// 首选候选上游日限额超限：dispatch 前跳过，直接用第二候选（不记失败 usage）。
func TestAliasCandidateSkippedByUpstreamLimit(t *testing.T) {
	good := okUpstreamServer(t, "from-second")
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "limited", BaseURL: "http://127.0.0.1:1", APIKey: "sk", Format: "openai", DailyTokenLimit: 10})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "good", BaseURL: good.URL, APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})
	store.InsertUsage(d, &store.UsageRecord{UpstreamID: &uid1, UpstreamName: "limited", Model: "m1", InFormat: "openai", UpFormat: "openai", TotalTokens: 10, Status: "ok"})

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-second") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	// 限额跳过不产生 error usage：只有预置的 1 条 + 成功的 1 条
	_, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 2 {
		t.Fatalf("usage records=%d want 2 (pre-seeded + ok)", total)
	}
}

// 首选候选上游被禁用：解析时直接跳过（不 dispatch、不记失败 usage），落到第二候选。
func TestAliasCandidateDisabledFallback(t *testing.T) {
	good := okUpstreamServer(t, "from-second")
	g, k := setupAliasGateway(t)
	d := g.db
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "off", BaseURL: "http://127.0.0.1:1", APIKey: "sk", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "good", BaseURL: good.URL, APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{
		{UpstreamID: uid1, ModelName: "m1"},
		{UpstreamID: uid2, ModelName: "m2"},
	}})
	u, _ := store.GetUpstreamByID(d, uid1)
	u.Enabled = false
	if err := store.UpdateUpstream(d, u); err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-second") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	// 禁用跳过不产生 usage：只有成功的 1 条
	_, total, _ := store.UsageRecordsList(d, 1, 10, "")
	if total != 1 {
		t.Fatalf("usage records=%d want 1 (ok only, disabled candidate never dispatched)", total)
	}
}

// 别名候选全部被禁用 → 404 no available bindings（与全部删除一致）。
func TestAliasAllCandidatesDisabled(t *testing.T) {
	g, k := setupAliasGateway(t)
	d := g.db
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "oai", BaseURL: "http://127.0.0.1:1", APIKey: "sk", Format: "openai"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed", Bindings: []store.AliasBinding{{UpstreamID: uid, ModelName: "m"}}})
	u, _ := store.GetUpstreamByID(d, uid)
	u.Enabled = false
	if err := store.UpdateUpstream(d, u); err != nil {
		t.Fatal(err)
	}

	w := aliasRequest(t, g, k.Key, `{"model":"fixed","messages":[]}`)
	if w.Code != 404 {
		t.Fatalf("status=%d want 404, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "no available bindings") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

// /v1/models 包含有可用绑定的别名。
func TestModelsEndpointIncludesAliases(t *testing.T) {
	g, d := setupGateway(t)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "oai", BaseURL: "b", APIKey: "k", Format: "openai"})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "gpt-4o"})
	store.CreateAlias(d, &store.ModelAlias{Name: "fixed-gpt", Bindings: []store.AliasBinding{{UpstreamID: uid, ModelName: "gpt-4o"}}})
	// 无可用绑定的别名不出现
	store.CreateAlias(d, &store.ModelAlias{Name: "empty-alias", Bindings: nil})
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)

	req := httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+k.Key)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	ids := map[string]bool{}
	for _, m := range resp.Data {
		ids[m.ID] = true
	}
	if !ids["oai/gpt-4o"] || !ids["fixed-gpt"] {
		t.Fatalf("ids=%+v", ids)
	}
	if ids["empty-alias"] {
		t.Fatalf("empty alias should not be listed: %+v", ids)
	}
}

// 别名优先于直连拆分：精确匹配命中别名时按别名路由。
func TestAliasPrecedenceOverDirectFormat(t *testing.T) {
	aliasSrv := okUpstreamServer(t, "from-alias")
	directSrv := okUpstreamServer(t, "from-direct")
	g, k := setupAliasGateway(t)
	d := g.db
	uidA, _ := store.CreateUpstream(d, &store.Upstream{Name: "a", BaseURL: aliasSrv.URL, APIKey: "sk", Format: "openai"})
	uidB, _ := store.CreateUpstream(d, &store.Upstream{Name: "b", BaseURL: directSrv.URL, APIKey: "sk", Format: "openai"})
	store.AddModel(d, uidB, store.UpstreamModel{ModelName: "m"})
	// 别名名称带 /，遮蔽直连路由 "b/m"
	store.CreateAlias(d, &store.ModelAlias{Name: "b/m", Bindings: []store.AliasBinding{{UpstreamID: uidA, ModelName: "x"}}})

	w := aliasRequest(t, g, k.Key, `{"model":"b/m","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-alias") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
