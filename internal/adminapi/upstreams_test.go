package adminapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

func setupAPI(t *testing.T) (*API, *sql.DB) {
	t.Helper()
	// 配置读缓存是 model 包级、进程内的，而每个用例都是一个临时库（见
	// gateway 的 setupGateway）。
	store.ResetConfigCache()
	t.Cleanup(store.ResetConfigCache)
	d, err := db.OpenSQLite(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a := NewAPI(d, nil, nil)
	return a, d
}

func TestCreateUpstream(t *testing.T) {
	a, _ := setupAPI(t)
	body, _ := json.Marshal(map[string]any{"name": "test", "base_url": "https://api.openai.com", "api_key": "sk-xxx", "format": "openai"})
	req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 && w.Code != 201 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["name"] != "test" {
		t.Fatalf("resp=%+v", resp)
	}
}

func TestListUpstreams(t *testing.T) {
	a, d := setupAPI(t)
	store.CreateUpstream(d, &store.Upstream{Name: "u1", BaseURL: "b", APIKey: "k", Format: "openai"})
	store.CreateUpstream(d, &store.Upstream{Name: "u2", BaseURL: "b", APIKey: "k", Format: "anthropic"})
	req := httptest.NewRequest("GET", "/api/admin/upstreams", nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Data) != 2 {
		t.Fatalf("len=%d", len(resp.Data))
	}
}

func TestListUpstreamsStatusFilter(t *testing.T) {
	a, d := setupAPI(t)
	store.CreateUpstream(d, &store.Upstream{Name: "on1", BaseURL: "b", APIKey: "k", Format: "openai"})
	store.CreateUpstream(d, &store.Upstream{Name: "on2", BaseURL: "b", APIKey: "k", Format: "anthropic"})
	// 创建即禁用走 CreateUpstreamDisabled（单次 INSERT 落 enabled=0），无需读回再改存。
	offID, _ := store.CreateUpstreamDisabled(d, &store.Upstream{Name: "off", BaseURL: "b", APIKey: "k", Format: "openai"})
	off, _ := store.GetUpstreamByID(d, offID)
	off.Enabled = false
	if err := store.UpdateUpstream(d, off); err != nil {
		t.Fatal(err)
	}

	count := func(url string) int {
		t.Helper()
		w := doAliasReq(t, a, "GET", url, nil)
		if w.Code != 200 {
			t.Fatalf("%s: status=%d body=%s", url, w.Code, w.Body.String())
		}
		var resp struct {
			Data []map[string]any `json:"data"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return len(resp.Data)
	}
	// 缺省与显式 all 都是全量（其它页面依赖这个口径）
	if n := count("/api/admin/upstreams"); n != 3 {
		t.Fatalf("no status: len=%d want 3", n)
	}
	if n := count("/api/admin/upstreams?status=all"); n != 3 {
		t.Fatalf("status=all: len=%d want 3", n)
	}
	if n := count("/api/admin/upstreams?status=enabled"); n != 2 {
		t.Fatalf("status=enabled: len=%d want 2", n)
	}
	if n := count("/api/admin/upstreams?status=disabled"); n != 1 {
		t.Fatalf("status=disabled: len=%d want 1", n)
	}

	// 未知 status 按全量返回而非 400：该参数引入前任何 status= 都被忽略并返回
	// 全量，硬报错会打破存量的书签/探针/集成调用。
	if n := count("/api/admin/upstreams?status=bogus"); n != 3 {
		t.Fatalf("status=bogus: len=%d want 3 (unknown status falls back to all)", n)
	}
}

func TestDeleteUpstream(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u1", BaseURL: "b", APIKey: "k", Format: "openai"})
	req := httptest.NewRequest("DELETE", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 && w.Code != 204 {
		t.Fatalf("status=%d", w.Code)
	}
	list, _ := store.ListUpstreams(d, nil)
	if len(list) != 0 {
		t.Fatalf("after delete len=%d", len(list))
	}
}

func TestFetchModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: "k", Format: "openai"})

	req := httptest.NewRequest("POST", "/api/admin/upstreams/"+strconv.FormatInt(id, 10)+"/fetch-models", nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	models, _ := store.ListModels(d, id)
	if len(models) != 2 {
		t.Fatalf("models=%d", len(models))
	}
}

// TestFetchModelsPreviewDoesNotPersist 预览模式（{"preview":true}）只回源拿候选模型名，
// 绝不写库：上游已有的手动/自动模型原样保留，抓回来的新模型也不进库；返回的名字
// 经过去空白与去重，避免脏数据进选择弹窗。
func TestFetchModelsPreviewDoesNotPersist(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":" gpt-4o "},{"id":"  "}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: "k", Format: "openai"})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "manual-keep", Manual: true, ContextLength: 1000, MaxOutputLength: 100})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "old-auto", Manual: false, ContextLength: 2000, MaxOutputLength: 200})

	w := doAliasReq(t, a, "POST", upstreamIDPath(uid)+"/fetch-models", map[string]any{"preview": true})
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if strings.Join(resp.Models, ",") != "gpt-4o,gpt-4o-mini" {
		t.Fatalf("preview models=%v", resp.Models)
	}
	if hits != 1 {
		t.Fatalf("upstream hits=%d want 1", hits)
	}
	ms, err := store.ListModels(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("preview must not modify saved models: %+v", ms)
	}
}

// TestFetchModelsSaveSelected 确认保存勾选子集（{"models":[...]}）：
//   - 不回源重拉（选择来自用户刚看过的预览，确认动作要即时且不随上游漂移）；
//   - 软删未勾选的自动模型、新增勾选的模型、保留未勾选的手动模型；
//   - 已保留模型原先配好的上下文/输出长度与多模态不丢；名字去空白去重去空串；
//   - 显式传空数组 [] 表示清空全部自动模型（手动模型仍保留）。
func TestFetchModelsSaveSelected(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"data":[{"id":"should-not-be-fetched"}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: "k", Format: "openai"})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "manual-keep", Manual: true, ContextLength: 5000, MaxOutputLength: 600, Multimodal: true})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "old-auto", Manual: false, ContextLength: 1000, MaxOutputLength: 100})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "keep-auto", Manual: false, ContextLength: 64000, MaxOutputLength: 4096, Multimodal: true})

	w := doAliasReq(t, a, "POST", upstreamIDPath(uid)+"/fetch-models", map[string]any{
		"models": []string{"keep-auto", " new-picked ", "new-picked", ""},
	})
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if strings.Join(resp.Models, ",") != "keep-auto,new-picked" {
		t.Fatalf("saved models=%v", resp.Models)
	}
	if hits != 0 {
		t.Fatalf("saving selected models must not refetch upstream, hits=%d", hits)
	}

	byName := map[string]store.UpstreamModel{}
	ms, err := store.ListModels(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		byName[m.ModelName] = m
	}
	if len(byName) != 3 {
		t.Fatalf("active models=%v", byName)
	}
	if _, ok := byName["old-auto"]; ok {
		t.Fatal("unselected auto model must be removed")
	}
	if m := byName["manual-keep"]; !m.Manual || m.ContextLength != 5000 || m.MaxOutputLength != 600 || !m.Multimodal {
		t.Fatalf("manual model must survive untouched: %+v", m)
	}
	if m := byName["keep-auto"]; m.Manual || m.ContextLength != 64000 || m.MaxOutputLength != 4096 || !m.Multimodal {
		t.Fatalf("selected existing model must keep its configured lengths/multimodal: %+v", m)
	}
	if m := byName["new-picked"]; m.Manual || m.ContextLength != store.DefaultModelContextLength {
		t.Fatalf("newly selected model wrong: %+v", m)
	}

	// 显式空选择：清空自动模型，手动模型保留
	w = doAliasReq(t, a, "POST", upstreamIDPath(uid)+"/fetch-models", map[string]any{"models": []string{}})
	if w.Code != 200 {
		t.Fatalf("empty selection status=%d body=%s", w.Code, w.Body.String())
	}
	ms, _ = store.ListModels(d, uid)
	if len(ms) != 1 || ms[0].ModelName != "manual-keep" {
		t.Fatalf("empty selection should keep only manual models: %+v", ms)
	}
}

// TestFetchModelsInvalidBody 非法 JSON 请求体必须 400 且不改动现有模型，也不能回源。
func TestFetchModelsInvalidBody(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"data":[{"id":"x"}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: "k", Format: "openai"})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "m1", Manual: true})

	path := upstreamIDPath(uid) + "/fetch-models"
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"models":`))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d want 400 body=%s", w.Code, w.Body.String())
	}
	if hits != 0 {
		t.Fatalf("invalid body must not hit upstream, hits=%d", hits)
	}
	ms, _ := store.ListModels(d, uid)
	if len(ms) != 1 || ms[0].ModelName != "m1" {
		t.Fatalf("models changed on invalid body: %+v", ms)
	}
}

// TestFetchModelsRejectsNullAndMixedModes: 显式 null / 非对象 / preview 与 models
// 混用 / 字段类型不符必须 400，不能静默落进旧式「拉取并全量覆盖」（那会软删未勾选
// 的自动模型并写入上游全部模型），也不能回源或改动现有模型。
func TestFetchModelsRejectsNullAndMixedModes(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"data":[{"id":"should-not-be-fetched"}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: "k", Format: "openai"})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "manual-keep", Manual: true})
	store.AddModel(d, uid, store.UpstreamModel{ModelName: "old-auto", Manual: false})

	path := upstreamIDPath(uid) + "/fetch-models"
	for _, body := range []string{
		`null`,
		`{"models":null}`,
		`{"preview":null}`,
		`{"preview":true,"models":["x"]}`,
		`{"models":"not-an-array"}`,
		`{"preview":"yes"}`,
		`[]`,
	} {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 400 {
			t.Fatalf("body=%s status=%d want 400 body=%s", body, w.Code, w.Body.String())
		}
	}
	if hits != 0 {
		t.Fatalf("invalid bodies must not hit upstream, hits=%d", hits)
	}
	ms, err := store.ListModels(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("models changed on rejected bodies: %+v", ms)
	}
}

// TestModelMultimodalAPI 走 HTTP 层钉住多模态开关：列表返回该字段、新增默认
// 否、显式 true 落库、PUT 能改回去。
func TestModelMultimodalAPI(t *testing.T) {
	a, d := setupAPI(t)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	base := "/api/admin/upstreams/" + strconv.FormatInt(uid, 10) + "/models"
	post := func(path string, body map[string]any) int {
		t.Helper()
		return doAliasReq(t, a, "POST", path, body).Code
	}
	put := func(path string, body map[string]any) int {
		t.Helper()
		return doAliasReq(t, a, "PUT", path, body).Code
	}

	// 不传 multimodal → 默认否
	if code := post(base, map[string]any{"model_name": "plain", "context_length": 1000, "max_output_length": 100}); code != 200 {
		t.Fatalf("add plain status=%d", code)
	}
	// 显式 true → 落库
	if code := post(base, map[string]any{"model_name": "vision", "context_length": 1000, "max_output_length": 100, "multimodal": true}); code != 200 {
		t.Fatalf("add vision status=%d", code)
	}
	ms, err := store.ListModels(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]store.UpstreamModel{}
	for _, m := range ms {
		byName[m.ModelName] = m
	}
	if byName["plain"].Multimodal {
		t.Fatalf("absent multimodal must default to false: %+v", byName["plain"])
	}
	if !byName["vision"].Multimodal {
		t.Fatalf("explicit multimodal=true not stored: %+v", byName["vision"])
	}

	// 列表接口要把它吐出来（前端据此显示标记）
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, httptest.NewRequest("GET", base, nil))
	if w.Code != 200 {
		t.Fatalf("list status=%d", w.Code)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, m := range resp.Data {
		if m["model_name"] == "vision" {
			seen = true
			if m["multimodal"] != true {
				t.Fatalf("list payload missing multimodal: %v", m)
			}
		}
	}
	if !seen {
		t.Fatalf("vision model missing from list: %v", resp.Data)
	}

	// PUT 改回 false
	vid := byName["vision"].ID
	if code := put(base+"/"+strconv.FormatInt(vid, 10), map[string]any{"context_length": 1000, "max_output_length": 100, "multimodal": false}); code != 200 {
		t.Fatalf("update status=%d", code)
	}
	got, _ := store.ListModels(d, uid)
	for _, m := range got {
		if m.ID == vid && m.Multimodal {
			t.Fatalf("multimodal not cleared: %+v", m)
		}
	}
}

// TestUpdateUpstream_MaskedKeyNotOverwritten verifies that when the client
// sends back the masked API key placeholder (as the admin UI does when a user
// edits an upstream without re-entering the secret), the gateway must NOT
// overwrite the stored key with the masked string.
func TestUpdateUpstream_MaskedKeyNotOverwritten(t *testing.T) {
	a, d := setupAPI(t)
	const realKey = "sk-abcdefghijklmno1234567890qrstuvwxyz"
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "https://example.com", APIKey: realKey, Format: "openai"})

	// Simulate the UI echoing back the masked key as returned by the
	// listUpstreams HTTP endpoint (model layer returns raw, webapi masks).
	masked := realKey[:4] + "****" + realKey[len(realKey)-4:]

	body, _ := json.Marshal(map[string]any{
		"name":     "u",
		"base_url": "https://example.com",
		"api_key":  masked,
		"format":   "openai",
	})
	req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	// Verify the actual stored key was NOT replaced with the masked string.
	u, _ := store.GetUpstreamByID(d, id)
	if u.APIKey != realKey {
		t.Fatalf("stored key got overwritten: got=%q want=%q", u.APIKey, realKey)
	}
}

// TestUpdateUpstream_EmptyKeyPreserved verifies that sending an empty api_key
// keeps the existing stored value (the standard "no change" signal).
func TestUpdateUpstream_EmptyKeyPreserved(t *testing.T) {
	a, d := setupAPI(t)
	const realKey = "sk-realsecret123"
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "https://example.com", APIKey: realKey, Format: "openai"})

	body, _ := json.Marshal(map[string]any{
		"name":     "u-renamed",
		"base_url": "https://example.com",
		"api_key":  "",
		"format":   "openai",
	})
	req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	u, _ := store.GetUpstreamByID(d, id)
	if u.APIKey != realKey {
		t.Fatalf("stored key changed: got=%q want=%q", u.APIKey, realKey)
	}
	if u.Name != "u-renamed" {
		t.Fatalf("name not updated: %q", u.Name)
	}
}

// TestUpdateUpstream_NewKeyApplied verifies that a real (non-masked) key
// still overwrites the stored value.
func TestUpdateUpstream_NewKeyApplied(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "https://example.com", APIKey: "sk-old", Format: "openai"})

	body, _ := json.Marshal(map[string]any{
		"name":     "u",
		"base_url": "https://example.com",
		"api_key":  "sk-new-real-key",
		"format":   "openai",
	})
	req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	u, _ := store.GetUpstreamByID(d, id)
	if u.APIKey != "sk-new-real-key" {
		t.Fatalf("stored key not updated: got=%q", u.APIKey)
	}
}

// TestCreateUpstream_ResponsesFormat verifies the admin API accepts creating
// an upstream in the OpenAI Responses API "responses" format.
func TestCreateUpstream_ResponsesFormat(t *testing.T) {
	a, _ := setupAPI(t)
	body, _ := json.Marshal(map[string]any{"name": "r1", "base_url": "https://api.openai.com", "api_key": "sk-xxx", "format": "responses"})
	req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestCreateUpstream_InvalidFormat verifies the admin API rejects an unknown
// upstream format with 400.
func TestCreateUpstream_InvalidFormat(t *testing.T) {
	a, _ := setupAPI(t)
	body, _ := json.Marshal(map[string]any{"name": "r2", "base_url": "https://x", "api_key": "k", "format": "yaml"})
	req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d", w.Code)
	}
}

// TestUpdateUpstream_InvalidFormat verifies the admin API rejects an unknown
// upstream format on update with 400 (app-layer validation; DB CHECK removed).
func TestUpdateUpstream_InvalidFormat(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "https://example.com", APIKey: "k", Format: "openai"})

	body, _ := json.Marshal(map[string]any{"format": "yaml"})
	req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestUpdateUpstream_ResponsesFormat verifies the admin API accepts switching
// an upstream to the OpenAI Responses API "responses" format.
func TestUpdateUpstream_ResponsesFormat(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "https://example.com", APIKey: "k", Format: "openai"})

	body, _ := json.Marshal(map[string]any{"format": "responses"})
	req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	u, _ := store.GetUpstreamByID(d, id)
	if u.Format != "responses" {
		t.Fatalf("format not updated: %q", u.Format)
	}
}

// TestCreateUpstream_ExplicitDisabled 创建时可显式 enabled=false（预建禁用、
// 配置好模型与别名后再启用）；字段缺省时默认启用（与 DB 默认一致）。
func TestCreateUpstream_ExplicitDisabled(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) (int64, bool) {
		t.Helper()
		body, _ := json.Marshal(extra)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(body))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			ID      int64 `json:"id"`
			Enabled bool  `json:"enabled"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID, resp.Enabled
	}

	id, enabled := create(map[string]any{"name": "off", "base_url": "https://x", "api_key": "k", "format": "openai", "enabled": false})
	if enabled {
		t.Fatal("response should report disabled")
	}
	u, _ := store.GetUpstreamByID(d, id)
	if u.Enabled {
		t.Fatal("stored upstream should be disabled")
	}

	id, enabled = create(map[string]any{"name": "on", "base_url": "https://x", "api_key": "k", "format": "openai"})
	if !enabled {
		t.Fatal("response should report enabled")
	}
	u, _ = store.GetUpstreamByID(d, id)
	if !u.Enabled {
		t.Fatal("stored upstream should default to enabled")
	}
}

// TestCreateUpstream_MaxConcurrent 并发上限：缺省给默认值 100，显式值生效，
// 显式 0 = 不限，负数拒绝。
func TestCreateUpstream_MaxConcurrent(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) (int64, int, int) {
		t.Helper()
		base := map[string]any{"name": "u", "base_url": "https://x", "api_key": "k", "format": "openai"}
		for k, v := range extra {
			base[k] = v
		}
		body, _ := json.Marshal(base)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(body))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			return 0, 0, w.Code
		}
		var resp struct {
			ID            int64 `json:"id"`
			MaxConcurrent int   `json:"max_concurrent"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID, resp.MaxConcurrent, 200
	}

	// 缺省 → 默认 100
	id, mc, code := create(map[string]any{"name": "d1"})
	if code != 200 || mc != store.DefaultMaxConcurrent {
		t.Fatalf("omitted: code=%d max_concurrent=%d want default %d", code, mc, store.DefaultMaxConcurrent)
	}
	u, _ := store.GetUpstreamByID(d, id)
	if u.MaxConcurrent != store.DefaultMaxConcurrent {
		t.Fatalf("stored max_concurrent=%d", u.MaxConcurrent)
	}

	// 显式 50
	_, mc, code = create(map[string]any{"name": "d2", "max_concurrent": 50})
	if code != 200 || mc != 50 {
		t.Fatalf("explicit 50: code=%d max_concurrent=%d", code, mc)
	}

	// 显式 0 = 不限
	_, mc, code = create(map[string]any{"name": "d3", "max_concurrent": 0})
	if code != 200 || mc != 0 {
		t.Fatalf("explicit 0: code=%d max_concurrent=%d", code, mc)
	}

	// 负数 → 400
	if _, _, code = create(map[string]any{"name": "d4", "max_concurrent": -1}); code != 400 {
		t.Fatalf("negative: code=%d want 400", code)
	}
}

// TestUpdateUpstream_MaxConcurrent 更新并发上限：指针语义——给了就改（含 0 =
// 不限），没给保持现状；负数拒绝。
func TestUpdateUpstream_MaxConcurrent(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai", MaxConcurrent: 100})

	do := func(body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	if w := do(map[string]any{"max_concurrent": 7}); w.Code != 200 {
		t.Fatalf("set 7 status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ := store.GetUpstreamByID(d, id)
	if u.MaxConcurrent != 7 {
		t.Fatalf("max_concurrent=%d want 7", u.MaxConcurrent)
	}

	// 字段缺省保持现状
	if w := do(map[string]any{"name": "u2"}); w.Code != 200 {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ = store.GetUpstreamByID(d, id)
	if u.MaxConcurrent != 7 {
		t.Fatalf("absent field must keep current value, got %d", u.MaxConcurrent)
	}

	// 显式 0 = 不限
	if w := do(map[string]any{"max_concurrent": 0}); w.Code != 200 {
		t.Fatalf("set 0 status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ = store.GetUpstreamByID(d, id)
	if u.MaxConcurrent != 0 {
		t.Fatalf("max_concurrent=%d want 0 (unlimited)", u.MaxConcurrent)
	}

	if w := do(map[string]any{"max_concurrent": -5}); w.Code != 400 {
		t.Fatalf("negative status=%d want 400", w.Code)
	}
}

// TestUpdateUpstream_EnableDisable verifies the PATCH-style enabled toggle:
// explicit value flips the state, absent field (old clients sending the full
// form without enabled) preserves it.
func TestUpdateUpstream_EnableDisable(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})

	do := func(body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	if w := do(map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("disable status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ := store.GetUpstreamByID(d, id)
	if u.Enabled {
		t.Fatal("upstream should be disabled")
	}

	// enabled 缺省（旧客户端全量表单不含该字段）→ 保持禁用，其余字段照常更新
	if w := do(map[string]any{"name": "u2"}); w.Code != 200 {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ = store.GetUpstreamByID(d, id)
	if u.Enabled || u.Name != "u2" {
		t.Fatalf("after rename u=%+v", u)
	}

	if w := do(map[string]any{"enabled": true}); w.Code != 200 {
		t.Fatalf("enable status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ = store.GetUpstreamByID(d, id)
	if !u.Enabled {
		t.Fatal("upstream should be re-enabled")
	}
}

// TestUpstreamRemark_API 覆盖管理端的 remark 三态：创建带入、PUT 显式覆盖、
// 字段缺省保留现状（只发 enabled 的开关 PATCH 尤其不能清空备注），显式空串
// 才是清空。指针语义与 keys.go 的 remark 一致。
func TestUpstreamRemark_API(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) int64 {
		t.Helper()
		base := map[string]any{"name": "u", "base_url": "https://x", "api_key": "k", "format": "openai"}
		for k, v := range extra {
			base[k] = v
		}
		b, _ := json.Marshal(base)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID
	}
	do := func(id int64, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	// 创建时带入
	id := create(map[string]any{"remark": "月付 200 元"})
	if u, _ := store.GetUpstreamByID(d, id); u.Remark != "月付 200 元" {
		t.Fatalf("create remark=%q", u.Remark)
	}
	// 创建时不给：空串
	if plain := create(map[string]any{"name": "plain"}); true {
		if u, _ := store.GetUpstreamByID(d, plain); u.Remark != "" {
			t.Fatalf("unset remark=%q, want empty", u.Remark)
		}
	}

	// 字段缺省 → 保留现状
	if w := do(id, map[string]any{"name": "u2"}); w.Code != 200 {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Remark != "月付 200 元" {
		t.Fatalf("absent remark=%q, want preserved", u.Remark)
	}

	// 只发 enabled 的 PATCH（列表页开关走这条路）同样不得清空
	if w := do(id, map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("toggle status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Remark != "月付 200 元" {
		t.Fatalf("enabled-only patch cleared remark=%q", u.Remark)
	}

	// 显式覆盖
	if w := do(id, map[string]any{"remark": "已停用"}); w.Code != 200 {
		t.Fatalf("set status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Remark != "已停用" {
		t.Fatalf("remark=%q, want 已停用", u.Remark)
	}

	// 显式空串 → 清空（用户把备注删干净再保存）
	if w := do(id, map[string]any{"remark": ""}); w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Remark != "" {
		t.Fatalf("remark=%q, want cleared", u.Remark)
	}
}

// TestUpstreamTag_API 覆盖管理端标记（官方/中转）的三态：创建带入与缺省默认、
// PUT 显式改、字段缺省保留现状（只发 enabled 的开关 PATCH 尤其不能把标记抹回
// 默认）、显式空串 = 清回默认官方，以及非法值 400。指针语义与 remark 一致。
func TestUpstreamTag_API(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) int64 {
		t.Helper()
		base := map[string]any{"name": "u", "base_url": "https://x", "api_key": "k", "format": "openai"}
		for k, v := range extra {
			base[k] = v
		}
		b, _ := json.Marshal(base)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			ID  int64  `json:"id"`
			Tag string `json:"tag"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID
	}
	createRaw := func(body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}
	do := func(id int64, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	// 创建时带入中转
	id := create(map[string]any{"name": "relay", "tag": store.TagRelay})
	if u, _ := store.GetUpstreamByID(d, id); u.Tag != store.TagRelay {
		t.Fatalf("create tag=%q, want %q", u.Tag, store.TagRelay)
	}
	// 创建时不给：默认官方
	plain := create(map[string]any{"name": "plain"})
	if u, _ := store.GetUpstreamByID(d, plain); u.Tag != store.TagOfficial {
		t.Fatalf("unset tag=%q, want %q", u.Tag, store.TagOfficial)
	}
	// 创建时非法值：400，且不落库
	if w := createRaw(map[string]any{"name": "bad", "base_url": "https://x", "api_key": "k", "format": "openai", "tag": "official-x"}); w.Code != 400 {
		t.Fatalf("create invalid tag status=%d, want 400", w.Code)
	}
	if _, err := store.GetUpstreamByName(d, "bad"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("invalid-tag upstream should not exist: err=%v", err)
	}

	// 字段缺省 → 保留现状
	if w := do(id, map[string]any{"base_url": "https://y"}); w.Code != 200 {
		t.Fatalf("patch status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Tag != store.TagRelay {
		t.Fatalf("absent tag=%q, want preserved", u.Tag)
	}

	// 只发 enabled 的 PATCH（列表页开关走这条路）同样不得抹掉标记
	if w := do(id, map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("toggle status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Tag != store.TagRelay {
		t.Fatalf("enabled-only patch reset tag=%q", u.Tag)
	}

	// 显式改回官方
	if w := do(id, map[string]any{"tag": store.TagOfficial}); w.Code != 200 {
		t.Fatalf("set status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.Tag != store.TagOfficial {
		t.Fatalf("tag=%q, want %q", u.Tag, store.TagOfficial)
	}

	// 显式空串 → 清回默认官方（与 remark 的「空串 = 清空」同构）
	id2 := create(map[string]any{"name": "relay2", "tag": store.TagRelay})
	if w := do(id2, map[string]any{"tag": ""}); w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id2); u.Tag != store.TagOfficial {
		t.Fatalf("tag=%q, want %q after clear", u.Tag, store.TagOfficial)
	}

	// 非法值 400，且库里不变
	if w := do(id2, map[string]any{"tag": "中转"}); w.Code != 400 {
		t.Fatalf("invalid tag status=%d, want 400", w.Code)
	}
	if u, _ := store.GetUpstreamByID(d, id2); u.Tag != store.TagOfficial {
		t.Fatalf("tag after rejected patch=%q", u.Tag)
	}
}

// TestUpstreamExpiry_API 覆盖管理端三态：创建时设置、update 显式设置/清除/
// 缺省保留，以及非法格式 400。缺省保留这一条尤其重要——toggleEnabled 那种
// 只发 {"enabled":...} 的部分 PATCH 不能把有效期清掉。
func TestUpstreamExpiry_API(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) int64 {
		t.Helper()
		base := map[string]any{"name": "u", "base_url": "https://x", "api_key": "k", "format": "openai"}
		for k, v := range extra {
			base[k] = v
		}
		b, _ := json.Marshal(base)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID
	}
	do := func(id int64, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	at := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	later := at.Add(48 * time.Hour)

	// 创建时设置
	id := create(map[string]any{"expires_at": at})
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt == nil || !u.ExpiresAt.Equal(at) {
		t.Fatalf("create expires_at=%v, want %v", u.ExpiresAt, at)
	}

	// 缺省 → 保留现状（顺带确认其它字段仍能正常更新）
	if w := do(id, map[string]any{"name": "u2"}); w.Code != 200 {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt == nil || !u.ExpiresAt.Equal(at) {
		t.Fatalf("absent expires_at=%v, want preserved %v", u.ExpiresAt, at)
	}

	// 部分 PATCH（只发 enabled，前端的开关走这条路）也不能清掉有效期
	if w := do(id, map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("toggle status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt == nil || !u.ExpiresAt.Equal(at) {
		t.Fatalf("partial patch cleared expires_at=%v, want %v", u.ExpiresAt, at)
	}

	// 显式设置新值
	if w := do(id, map[string]any{"expires_at": later}); w.Code != 200 {
		t.Fatalf("extend status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt == nil || !u.ExpiresAt.Equal(later) {
		t.Fatalf("extend expires_at=%v, want %v", u.ExpiresAt, later)
	}

	// 显式 null → 清除，恢复永久有效
	if w := do(id, map[string]any{"expires_at": nil}); w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt != nil {
		t.Fatalf("clear expires_at=%v, want nil", u.ExpiresAt)
	}

	// 空串同样视为清除（前端选择器清空时两种都可能发出来）
	if w := do(id, map[string]any{"expires_at": at}); w.Code != 200 {
		t.Fatalf("set status=%d body=%s", w.Code, w.Body.String())
	}
	if w := do(id, map[string]any{"expires_at": ""}); w.Code != 200 {
		t.Fatalf("clear-empty status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt != nil {
		t.Fatalf("clear-empty expires_at=%v, want nil", u.ExpiresAt)
	}

	// 非法格式 → 400，且不写库
	if w := do(id, map[string]any{"expires_at": "not-a-time"}); w.Code != 400 {
		t.Fatalf("invalid status=%d want 400, body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); u.ExpiresAt != nil {
		t.Fatalf("invalid expires_at=%v, want nil (unchanged)", u.ExpiresAt)
	}
}

// TestUpstreamExpiry_TimezoneHandling 带 Z / 非本地偏移的输入必须落到同一
// 绝对时刻。SQLite 存 RFC3339 文本无所谓，但 PG 的 TIMESTAMP(0) 写入时丢弃
// 时区只存墙钟（internal/db/pgtime.go），位置不归一就会偏几个时区。
func TestUpstreamExpiry_TimezoneHandling(t *testing.T) {
	a, d := setupAPI(t)
	// 用一个必定非本地的偏移构造目标时刻（UTC 正午）
	want := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)

	b, _ := json.Marshal(map[string]any{"name": "u", "base_url": "https://x", "api_key": "k",
		"format": "openai", "expires_at": want.Format(time.RFC3339)})
	req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	got, _ := store.GetUpstreamByID(d, resp.ID)
	if got.ExpiresAt == nil {
		t.Fatal("expires_at not stored")
	}
	if !got.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at=%v (%s), want same instant as %v",
			got.ExpiresAt, got.ExpiresAt.Format(time.RFC3339), want)
	}
	// 亚秒被截断（与 PG TIMESTAMP(0) 口径一致，前端选择器按秒级回填）
	if got.ExpiresAt.Nanosecond() != 0 {
		t.Fatalf("expires_at has sub-second precision: %v", got.ExpiresAt)
	}
}

// TestUpstreamConnectivity_API 连通性测试：未保存的表单配置走 /upstreams/test，
// 已保存的走 /upstreams/{id}/test。钉住结果分层语义——网络失败 reachable=false；
// 收到应答 reachable=true，2xx 才 ok=true 并给出模型数。
func TestUpstreamConnectivity_API(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"}]}`))
	}))
	defer srv.Close()

	a, _ := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)

	post := func(path string, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest("POST", path, rd)
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}
	var result struct {
		OK        bool   `json:"ok"`
		Reachable bool   `json:"reachable"`
		LatencyMs int64  `json:"latency_ms"`
		Status    int    `json:"status"`
		Models    *int   `json:"models"`
		Detail    string `json:"detail"`
	}

	// 未保存配置：2xx + 模型列表 → ok，认证头按格式下发
	w := post("/api/admin/upstreams/test", map[string]any{"base_url": srv.URL, "api_key": "sk-real", "format": "openai"})
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || !result.Reachable || result.Models == nil || *result.Models != 2 || result.Status != 200 {
		t.Fatalf("result=%+v", result)
	}
	if gotAuth != "Bearer sk-real" {
		t.Fatalf("auth header=%q", gotAuth)
	}

	// 参数校验：缺 base_url / 非法 format → 400
	if w := post("/api/admin/upstreams/test", map[string]any{"base_url": " ", "format": "openai"}); w.Code != 400 {
		t.Fatalf("missing base_url status=%d want 400", w.Code)
	}
	if w := post("/api/admin/upstreams/test", map[string]any{"base_url": srv.URL, "format": "yaml"}); w.Code != 400 {
		t.Fatalf("bad format status=%d want 400", w.Code)
	}
}

// TestUpstreamConnectivity_Classification 按上游应答分层：401 → 连通但非 ok；
// 网络错误（服务器已关）→ reachable=false。
func TestUpstreamConnectivity_Classification(t *testing.T) {
	a, _ := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)

	run := func(baseURL string) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"base_url": baseURL, "api_key": "k", "format": "openai"})
		req := httptest.NewRequest("POST", "/api/admin/upstreams/test", bytes.NewReader(body))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var res map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":"invalid key"}`))
	}))
	defer srv401.Close()
	res := run(srv401.URL)
	if res["ok"] != false || res["reachable"] != true || res["status"] != float64(401) {
		t.Fatalf("401 case: %+v", res)
	}

	// 先建再关，拿到一个必定拒绝连接的地址
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	res = run(deadURL)
	if res["ok"] != false || res["reachable"] != false {
		t.Fatalf("dead server case: %+v", res)
	}
	if res["detail"] == nil || res["detail"] == "" {
		t.Fatalf("dead server should carry a detail: %+v", res)
	}
}

// TestUpstreamConnectivity_ByID 已保存上游的测试：空请求体直接用库存配置；
// 回传掩码 key 时沿用库存真 key（与 update 的掩码跳过约定一致）；id 不存在 404。
func TestUpstreamConnectivity_ByID(t *testing.T) {
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		w.Write([]byte(`{"data":[{"id":"claude-3"}]}`))
	}))
	defer srv.Close()

	a, d := setupAPI(t)
	a.client = upstream.NewClient(http.DefaultClient)
	const realKey = "sk-ant-real-key-123456"
	id, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: srv.URL, APIKey: realKey, Format: "anthropic"})
	path := "/api/admin/upstreams/" + strconv.FormatInt(id, 10) + "/test"

	// 空请求体（Content-Length 0，无 JSON）→ 直接用库存配置
	req := httptest.NewRequest("POST", path, nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var res struct {
		OK     bool `json:"ok"`
		Models *int `json:"models"`
	}
	json.Unmarshal(w.Body.Bytes(), &res)
	if !res.OK || res.Models == nil || *res.Models != 1 {
		t.Fatalf("result=%+v", res)
	}
	if gotKey != realKey {
		t.Fatalf("stored key not used: %q", gotKey)
	}

	// 掩码 key 覆盖 → 仍用库存真 key
	masked := realKey[:4] + "****" + realKey[len(realKey)-4:]
	body, _ := json.Marshal(map[string]any{"api_key": masked})
	req = httptest.NewRequest("POST", path, bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("masked status=%d body=%s", w.Code, w.Body.String())
	}
	if gotKey != realKey {
		t.Fatalf("masked key must fall back to stored key, got %q", gotKey)
	}

	// 不存在的 id → 404
	req = httptest.NewRequest("POST", "/api/admin/upstreams/999999/test", nil)
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("missing id status=%d want 404", w.Code)
	}
}

// TestUpstreamExtraEndpoints_API 覆盖管理端 extra_endpoints 的完整生命周期：
// 创建带入、缺省保留（只发 enabled 的开关 PATCH 尤其不能清空）、显式空数组
// 清空、非法值 400。指针三态与 remark 一致。
func TestUpstreamExtraEndpoints_API(t *testing.T) {
	a, d := setupAPI(t)

	create := func(extra map[string]any) (int64, int) {
		t.Helper()
		base := map[string]any{"name": "u", "base_url": "https://x/v1", "api_key": "k", "format": "openai"}
		for k, v := range extra {
			base[k] = v
		}
		b, _ := json.Marshal(base)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		var resp struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.ID, w.Code
	}
	do := func(id int64, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}
	eps := []map[string]any{{"format": "anthropic", "base_url": "https://x/anthropic"}}

	// 创建时带入
	id, code := create(map[string]any{"extra_endpoints": eps})
	if code != 200 {
		t.Fatalf("create status=%d", code)
	}
	u, _ := store.GetUpstreamByID(d, id)
	if len(u.ExtraEndpoints) != 1 || u.ExtraEndpoints[0].Format != "anthropic" || u.ExtraEndpoints[0].BaseURL != "https://x/anthropic" {
		t.Fatalf("create extra_endpoints=%+v", u.ExtraEndpoints)
	}

	// 创建时不给 → 无附加端点
	plainID, code := create(map[string]any{"name": "plain"})
	if code != 200 {
		t.Fatalf("plain create status=%d", code)
	}
	if u, _ := store.GetUpstreamByID(d, plainID); len(u.ExtraEndpoints) != 0 {
		t.Fatalf("unset extra_endpoints=%+v", u.ExtraEndpoints)
	}

	// 字段缺省 → 保留现状（含只发 enabled 的开关 PATCH）
	if w := do(id, map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("toggle status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); len(u.ExtraEndpoints) != 1 {
		t.Fatalf("enabled-only patch cleared extra_endpoints=%+v", u.ExtraEndpoints)
	}

	// 显式替换
	eps2 := []map[string]any{{"format": "responses", "base_url": "https://x/v1"}}
	if w := do(id, map[string]any{"extra_endpoints": eps2}); w.Code != 200 {
		t.Fatalf("replace status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); len(u.ExtraEndpoints) != 1 || u.ExtraEndpoints[0].Format != "responses" {
		t.Fatalf("replaced extra_endpoints=%+v", u.ExtraEndpoints)
	}

	// 显式空数组 → 清空
	if w := do(id, map[string]any{"extra_endpoints": []map[string]any{}}); w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if u, _ := store.GetUpstreamByID(d, id); len(u.ExtraEndpoints) != 0 {
		t.Fatalf("cleared extra_endpoints=%+v", u.ExtraEndpoints)
	}

	// 非法值 → 400：未知格式 / 空 base_url / 与主格式撞车 / 列表内重复
	if _, code := create(map[string]any{"name": "bad1", "extra_endpoints": []map[string]any{{"format": "gemini", "base_url": "https://x"}}}); code != 400 {
		t.Fatalf("unknown format status=%d want 400", code)
	}
	if _, code := create(map[string]any{"name": "bad2", "extra_endpoints": []map[string]any{{"format": "anthropic", "base_url": " "}}}); code != 400 {
		t.Fatalf("empty base_url status=%d want 400", code)
	}
	if _, code := create(map[string]any{"name": "bad3", "extra_endpoints": []map[string]any{{"format": "openai", "base_url": "https://y"}}}); code != 400 {
		t.Fatalf("primary collision status=%d want 400", code)
	}
	if _, code := create(map[string]any{"name": "bad4", "extra_endpoints": []map[string]any{
		{"format": "anthropic", "base_url": "https://x"}, {"format": "anthropic", "base_url": "https://y"}}}); code != 400 {
		t.Fatalf("duplicate format status=%d want 400", code)
	}
}

// TestUpdateUpstream_FormatCollisionWithExtras：只改主 format 的 PATCH 撞上保留
// 的附加端点（同一格式出现两个 URL）必须 400 响亮拒绝——读路径上没有隐式
// 优先级，二义配置不允许落库。管理员需在同一请求里同时修正 extra_endpoints。
func TestUpdateUpstream_FormatCollisionWithExtras(t *testing.T) {
	a, d := setupAPI(t)
	id, _ := store.CreateUpstream(d, &store.Upstream{
		Name: "u", BaseURL: "https://x/v1", APIKey: "k", Format: "openai",
		ExtraEndpoints: []store.UpstreamEndpoint{{Format: "anthropic", BaseURL: "https://x/anthropic"}},
	})

	do := func(body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/admin/upstreams/"+strconv.FormatInt(id, 10), bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	// 只改主格式为 anthropic：与保留的附加端点撞车 → 400，库里的行不变
	if w := do(map[string]any{"format": "anthropic"}); w.Code != 400 {
		t.Fatalf("collision status=%d want 400, body=%s", w.Code, w.Body.String())
	}
	u, _ := store.GetUpstreamByID(d, id)
	if u.Format != "openai" || len(u.ExtraEndpoints) != 1 {
		t.Fatalf("rejected patch should not have landed: %+v", u)
	}

	// 同一请求里同时修正 extra_endpoints → 200
	if w := do(map[string]any{"format": "anthropic", "extra_endpoints": []map[string]any{{"format": "openai", "base_url": "https://x/v1"}}}); w.Code != 200 {
		t.Fatalf("fix status=%d body=%s", w.Code, w.Body.String())
	}
	u, _ = store.GetUpstreamByID(d, id)
	if u.Format != "anthropic" || len(u.ExtraEndpoints) != 1 || u.ExtraEndpoints[0].Format != "openai" {
		t.Fatalf("after fix=%+v", u)
	}
}

// 模型写操作的错误语义：添加已存在的活跃模型返回 409（静默 200 会让管理员以为
// 新配置生效了）；编辑不存在/已软删/跨上游的模型返回 404（更新 0 行不能假成功）。
func TestModelWriteErrorSemantics(t *testing.T) {
	a, d := setupAPI(t)
	uid, _ := store.CreateUpstream(d, &store.Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "u2", BaseURL: "b", APIKey: "k", Format: "openai"})
	base := "/api/admin/upstreams/" + strconv.FormatInt(uid, 10) + "/models"
	call := func(method, path string, body map[string]any) int {
		t.Helper()
		return doAliasReq(t, a, method, path, body).Code
	}

	add := map[string]any{"model_name": "m1", "context_length": 1000, "max_output_length": 100}
	if code := call("POST", base, add); code != 200 {
		t.Fatalf("first add status=%d", code)
	}
	if code := call("POST", base, add); code != 409 {
		t.Fatalf("duplicate add status=%d, want 409", code)
	}

	ms, _ := store.ListModels(d, uid)
	mid := ms[0].ID
	edit := map[string]any{"context_length": 2000, "max_output_length": 200}
	// 跨上游：模型属于 u，路径却指 u2
	cross := "/api/admin/upstreams/" + strconv.FormatInt(uid2, 10) + "/models/" + strconv.FormatInt(mid, 10)
	if code := call("PUT", cross, edit); code != 404 {
		t.Fatalf("cross-upstream edit status=%d, want 404", code)
	}
	// 不存在的模型 id
	if code := call("PUT", base+"/999999", edit); code != 404 {
		t.Fatalf("missing model edit status=%d, want 404", code)
	}
	// 跨上游与不存在这两次失败都不能改动原行
	ms, _ = store.ListModels(d, uid)
	if len(ms) != 1 || ms[0].ContextLength != 1000 {
		t.Fatalf("failed edits should not have touched the row: %+v", ms)
	}
	// 软删后同样 404
	if err := store.DeleteModel(d, uid, mid); err != nil {
		t.Fatal(err)
	}
	if code := call("PUT", base+"/"+strconv.FormatInt(mid, 10), edit); code != 404 {
		t.Fatalf("soft-deleted model edit status=%d, want 404", code)
	}
}

// TestCreateUpstreamNameConflict 新的名称唯一性口径打到端点上：启用重名 400
// （应用层判定，错误信息可读），禁用重名放行（「预建同名备用、再切换」的
// 合法流程），PATCH 把撞名的禁用行切成启用同样被拒。
func TestCreateUpstreamNameConflict(t *testing.T) {
	a, d := setupAPI(t)
	id, err := store.CreateUpstream(d, &store.Upstream{Name: "ds", BaseURL: "https://a", APIKey: "k", Format: "openai"})
	if err != nil {
		t.Fatal(err)
	}

	post := func(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/admin/upstreams", bytes.NewReader(b))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	// 启用重名 → 400 + 明确错误信息
	w := post(t, map[string]any{"name": "ds", "base_url": "https://b", "api_key": "k2", "format": "anthropic"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "upstream name already exists") {
		t.Fatalf("enabled dup: status=%d body=%s", w.Code, w.Body.String())
	}
	// 禁用重名 → 200，行建成禁用
	w = post(t, map[string]any{"name": "ds", "base_url": "https://b", "api_key": "k2", "format": "anthropic", "enabled": false})
	if w.Code != 200 {
		t.Fatalf("disabled dup: status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID      int64 `json:"id"`
		Enabled bool  `json:"enabled"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Enabled {
		t.Fatalf("create-disabled must land disabled: %+v", created)
	}
	if created.ID == id {
		t.Fatal("disabled duplicate must be a new row")
	}

	// 空名（含纯空白）→ 400（历史上 DB 唯一索引顺带挡第二个空名行，现在由
	// 应用层显式必填）
	w = post(t, map[string]any{"name": "  ", "base_url": "https://c", "api_key": "k3", "format": "openai"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "name is required") {
		t.Fatalf("empty name: status=%d body=%s", w.Code, w.Body.String())
	}

	// PATCH 把撞名的禁用行切成启用 → 400
	patchBody, _ := json.Marshal(map[string]any{"enabled": true})
	req := httptest.NewRequest("PUT", upstreamIDPath(created.ID), bytes.NewReader(patchBody))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "upstream name already exists") {
		t.Fatalf("enable colliding via PATCH: status=%d body=%s", w.Code, w.Body.String())
	}
	// 行保持禁用（校验在写入前失败）
	u, err := store.GetUpstreamByID(d, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.Enabled {
		t.Fatal("rejected PATCH must not flip the row")
	}

	// 名称裁剪：带空白的名称落库前去首尾空白（与导入侧对齐，避免 "foo" 与
	// "foo " 共存使导出文件不可导入）；后续用裁剪后的名称创建撞名 400。
	w = post(t, map[string]any{"name": "  spaced  ", "base_url": "https://s", "api_key": "k4", "format": "openai"})
	if w.Code != 200 {
		t.Fatalf("trimmed create: status=%d body=%s", w.Code, w.Body.String())
	}
	var trimmed struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &trimmed); err != nil {
		t.Fatal(err)
	}
	if trimmed.Name != "spaced" {
		t.Fatalf("name not trimmed: %q", trimmed.Name)
	}
	w = post(t, map[string]any{"name": "spaced ", "base_url": "https://s2", "api_key": "k5", "format": "anthropic"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "upstream name already exists") {
		t.Fatalf("trimmed dup should collide: status=%d body=%s", w.Code, w.Body.String())
	}

	// 把启用行禁掉之后，同样的 PATCH 放行
	u, _ = store.GetUpstreamByID(d, id)
	u.Enabled = false
	if err := store.UpdateUpstream(d, u); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("PUT", upstreamIDPath(created.ID), bytes.NewReader(patchBody))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("enable after the other disabled: status=%d body=%s", w.Code, w.Body.String())
	}

	// PUT 纯空白的名称：视为「没给」，保留原值（不会把行改成不可路由的空白名）
	wsBody, _ := json.Marshal(map[string]any{"name": "   "})
	req = httptest.NewRequest("PUT", upstreamIDPath(created.ID), bytes.NewReader(wsBody))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("whitespace-only name PATCH: status=%d body=%s", w.Code, w.Body.String())
	}
	u, err = store.GetUpstreamByID(d, created.ID)
	if err != nil || u.Name != "ds" {
		t.Fatalf("name must stay %q: %+v err=%v", "ds", u, err)
	}
}
