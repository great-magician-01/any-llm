package adminapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/great-magician-01/any-llm/internal/store"
)

func upstreamReq(t *testing.T, a *API, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	return w
}

// 管理端多 key：创建返回掩码密钥；只带 enabled 的 PATCH 不动 key 列表；
// 带 keys 的更新支持「回传掩码沿用库存密钥 / 改限额 / 新增 / 省略即软删」。
func TestUpstreamKeysAdminCreateUpdateMaskAndPatch(t *testing.T) {
	a, d := setupAPI(t)
	w := upstreamReq(t, a, "POST", "/api/admin/upstreams", map[string]any{
		"name": "mk", "base_url": "https://x", "format": "openai",
		"keys": []map[string]any{
			{"api_key": "sk-real-key-1111", "enabled": true, "daily_token_limit": 100, "monthly_token_limit": 200},
			{"api_key": "sk-real-key-2222", "enabled": false, "daily_token_limit": 5, "monthly_token_limit": 6},
		},
	})
	if w.Code != 200 {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID     int64               `json:"id"`
		APIKey string              `json:"api_key"`
		Keys   []store.UpstreamKey `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v body=%s", err, w.Body.String())
	}
	if created.ID == 0 || len(created.Keys) != 2 {
		t.Fatalf("created=%+v", created)
	}
	if created.APIKey == "sk-real-key-1111" || !strings.Contains(created.APIKey, "****") {
		t.Fatalf("top-level api_key must be masked, got %q", created.APIKey)
	}
	for i, k := range created.Keys {
		if k.APIKey == "sk-real-key-1111" || k.APIKey == "sk-real-key-2222" || !strings.Contains(k.APIKey, "****") {
			t.Fatalf("keys[%d].api_key must be masked, got %q", i, k.APIKey)
		}
	}
	masked1 := created.Keys[0].APIKey

	stored, err := store.GetUpstreamByID(d, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Keys) != 2 || stored.Keys[0].APIKey != "sk-real-key-1111" || !stored.Keys[0].Enabled ||
		stored.Keys[0].DailyTokenLimit != 100 || stored.Keys[0].MonthlyTokenLimit != 200 ||
		stored.Keys[1].APIKey != "sk-real-key-2222" || stored.Keys[1].Enabled || stored.Keys[1].DailyTokenLimit != 5 {
		t.Fatalf("stored keys=%+v", stored.Keys)
	}
	if stored.APIKey != "sk-real-key-1111" || stored.Keys[0].ID <= 0 {
		t.Fatalf("mirror/id bad: mirror=%q keys=%+v", stored.APIKey, stored.Keys)
	}
	firstID, secondID := stored.Keys[0].ID, stored.Keys[1].ID

	// 仅启用开关 PATCH（不带 keys 字段）不得改动 key 列表。
	w = upstreamReq(t, a, "PUT", "/api/admin/upstreams/"+strconv.FormatInt(created.ID, 10), map[string]any{"enabled": true})
	if w.Code != 200 {
		t.Fatalf("patch enabled status=%d body=%s", w.Code, w.Body.String())
	}
	afterPatch, _ := store.GetUpstreamByID(d, created.ID)
	if len(afterPatch.Keys) != 2 || afterPatch.Keys[0].ID != firstID || afterPatch.Keys[1].ID != secondID ||
		afterPatch.Keys[0].DailyTokenLimit != 100 || afterPatch.Keys[1].Enabled {
		t.Fatalf("PATCH without keys must keep keys intact: %+v", afterPatch.Keys)
	}

	// keys 更新：回传掩码沿用 k1 密钥并改限额；省略 k2（软删）；新增 k3。
	w = upstreamReq(t, a, "PUT", "/api/admin/upstreams/"+strconv.FormatInt(created.ID, 10), map[string]any{
		"keys": []map[string]any{
			{"id": firstID, "api_key": masked1, "enabled": true, "daily_token_limit": 150, "monthly_token_limit": 250},
			{"api_key": "sk-real-key-3333", "enabled": true, "daily_token_limit": 10, "monthly_token_limit": 20},
		},
	})
	if w.Code != 200 {
		t.Fatalf("update keys status=%d body=%s", w.Code, w.Body.String())
	}
	var updated struct {
		APIKey string              `json:"api_key"`
		Keys   []store.UpstreamKey `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update: %v body=%s", err, w.Body.String())
	}
	if len(updated.Keys) != 2 || updated.Keys[0].ID != firstID || updated.Keys[0].APIKey != masked1 || updated.Keys[1].ID <= 0 {
		t.Fatalf("updated response keys=%+v", updated.Keys)
	}
	if !strings.Contains(updated.Keys[1].APIKey, "****") || updated.Keys[1].APIKey == "sk-real-key-3333" {
		t.Fatalf("new key secret must be masked in response: %q", updated.Keys[1].APIKey)
	}
	stored2, _ := store.GetUpstreamByID(d, created.ID)
	if len(stored2.Keys) != 2 {
		t.Fatalf("stored2 keys=%+v", stored2.Keys)
	}
	if stored2.Keys[0].ID != firstID || stored2.Keys[0].APIKey != "sk-real-key-1111" ||
		stored2.Keys[0].DailyTokenLimit != 150 || stored2.Keys[0].MonthlyTokenLimit != 250 {
		t.Fatalf("existing key after masked update=%+v", stored2.Keys[0])
	}
	if stored2.Keys[1].APIKey != "sk-real-key-3333" || stored2.Keys[1].DailyTokenLimit != 10 {
		t.Fatalf("new key after update=%+v", stored2.Keys[1])
	}
	if stored2.APIKey != "sk-real-key-1111" {
		t.Fatalf("mirror after update=%q", stored2.APIKey)
	}
	var active int
	if err := d.QueryRow(`SELECT is_active FROM upstream_keys WHERE id=?`, secondID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatalf("omitted key must be soft-deleted, is_active=%d", active)
	}
}

// 校验错误：重复 key / 负限额 / 新 key 空或掩码 / 未知 key id 都回 400；旧版 api_key 路径仍可用。
func TestUpstreamKeysAdminValidationAndLegacy(t *testing.T) {
	a, d := setupAPI(t)
	create := func(body map[string]any) *httptest.ResponseRecorder {
		return upstreamReq(t, a, "POST", "/api/admin/upstreams", body)
	}
	badBodies := []map[string]any{
		{"name": "d1", "base_url": "https://x", "format": "openai", "keys": []map[string]any{{"api_key": "dup", "enabled": true}, {"api_key": "dup", "enabled": true}}},
		{"name": "d2", "base_url": "https://x", "format": "openai", "keys": []map[string]any{{"api_key": "k", "daily_token_limit": -1}}},
		{"name": "d3", "base_url": "https://x", "format": "openai", "keys": []map[string]any{{"api_key": "k", "monthly_token_limit": -1}}},
		{"name": "d4", "base_url": "https://x", "format": "openai", "keys": []map[string]any{{"api_key": "", "enabled": true}}},
		{"name": "d5", "base_url": "https://x", "format": "openai", "keys": []map[string]any{{"api_key": "sk-x****9999", "enabled": true}}},
	}
	for i, body := range badBodies {
		if w := create(body); w.Code != 400 {
			t.Fatalf("bad create %d status=%d body=%s want 400", i, w.Code, w.Body.String())
		}
	}
	if list, _ := store.ListUpstreams(d, nil); len(list) != 0 {
		t.Fatalf("invalid creates must not persist rows: %+v", list)
	}

	// 旧版只传 api_key：兼容为单 key 列表。
	w := create(map[string]any{"name": "legacy", "base_url": "https://x", "api_key": "sk-legacy-1234", "format": "openai"})
	if w.Code != 200 {
		t.Fatalf("legacy create status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-legacy-1234") {
		t.Fatalf("legacy create leaked real key: %s", w.Body.String())
	}
	var lr struct {
		ID   int64               `json:"id"`
		Keys []store.UpstreamKey `json:"keys"`
	}
	json.Unmarshal(w.Body.Bytes(), &lr)
	if len(lr.Keys) != 1 || lr.Keys[0].ID <= 0 {
		t.Fatalf("legacy created keys=%+v", lr.Keys)
	}
	stored, _ := store.GetUpstreamByID(d, lr.ID)
	if len(stored.Keys) != 1 || stored.Keys[0].APIKey != "sk-legacy-1234" || !stored.Keys[0].Enabled {
		t.Fatalf("legacy stored keys=%+v", stored.Keys)
	}

	path := "/api/admin/upstreams/" + strconv.FormatInt(lr.ID, 10)
	// 未知 key id / 新 key 用掩码 / 重复 id 都是 400。
	for _, keys := range [][]map[string]any{
		{{"id": 999999, "api_key": "sk-new-real"}},
		{{"api_key": "sk-a****b-c"}},
		{{"id": lr.Keys[0].ID, "api_key": "sk-new-real-1"}, {"id": lr.Keys[0].ID, "api_key": "sk-new-real-2"}},
	} {
		if w := upstreamReq(t, a, "PUT", path, map[string]any{"keys": keys}); w.Code != 400 {
			t.Fatalf("bad update keys=%v status=%d body=%s want 400", keys, w.Code, w.Body.String())
		}
	}

	// 旧版 api_key 更新：替换唯一 key。
	w = upstreamReq(t, a, "PUT", path, map[string]any{"api_key": "sk-updated-9999"})
	if w.Code != 200 {
		t.Fatalf("legacy update status=%d body=%s", w.Code, w.Body.String())
	}
	after, _ := store.GetUpstreamByID(d, lr.ID)
	if len(after.Keys) != 1 || after.Keys[0].APIKey != "sk-updated-9999" {
		t.Fatalf("legacy update keys=%+v", after.Keys)
	}
}

// 配置导出的 keys 是真密钥（备份可还原）；导入到全新实例后 key 顺序/启用/限额/
// 密钥完全还原；旧文件（无 keys 字段）按单 key 处理；显式 keys: [] 清空 key。
func TestUpstreamKeysConfigExportImportRoundTrip(t *testing.T) {
	a1, d1 := setupAPI(t)
	if _, err := store.CreateUpstream(d1, &store.Upstream{Name: "mk", BaseURL: "https://x", Format: "openai", Keys: []store.UpstreamKey{
		{APIKey: "sk-export-key-1111", Enabled: true, DailyTokenLimit: 11, MonthlyTokenLimit: 22},
		{APIKey: "sk-export-key-2222", Enabled: false, DailyTokenLimit: 33, MonthlyTokenLimit: 44},
	}}); err != nil {
		t.Fatal(err)
	}
	w := getConfig(t, a1, "/api/admin/config/export")
	if w.Code != 200 {
		t.Fatalf("export status=%d body=%s", w.Code, w.Body.String())
	}
	exported := append([]byte(nil), w.Body.Bytes()...)
	var cf configFile
	if err := json.Unmarshal(exported, &cf); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if len(cf.Upstreams) != 1 || cf.Upstreams[0].Keys == nil || len(*cf.Upstreams[0].Keys) != 2 {
		t.Fatalf("exported upstreams=%+v", cf.Upstreams)
	}
	if cf.Upstreams[0].APIKey != "sk-export-key-1111" {
		t.Fatalf("legacy api_key mirror=%q want primary key", cf.Upstreams[0].APIKey)
	}
	ek := *cf.Upstreams[0].Keys
	if ek[0].APIKey != "sk-export-key-1111" || !ek[0].Enabled || ek[0].DailyTokenLimit != 11 || ek[0].MonthlyTokenLimit != 22 ||
		ek[1].APIKey != "sk-export-key-2222" || ek[1].Enabled || ek[1].DailyTokenLimit != 33 || ek[1].MonthlyTokenLimit != 44 {
		t.Fatalf("exported keys=%+v", ek)
	}

	// 导入到全新实例（直接把导出的 JSON 作为请求体）。
	a2, d2 := setupAPI(t)
	req := httptest.NewRequest("POST", "/api/admin/config/import", bytes.NewReader(exported))
	w = httptest.NewRecorder()
	a2.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("import status=%d body=%s", w.Code, w.Body.String())
	}
	imported, err := store.GetUpstreamByName(d2, "mk")
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Keys) != 2 ||
		imported.Keys[0].APIKey != "sk-export-key-1111" || !imported.Keys[0].Enabled || imported.Keys[0].DailyTokenLimit != 11 || imported.Keys[0].MonthlyTokenLimit != 22 ||
		imported.Keys[1].APIKey != "sk-export-key-2222" || imported.Keys[1].Enabled || imported.Keys[1].DailyTokenLimit != 33 || imported.Keys[1].MonthlyTokenLimit != 44 {
		t.Fatalf("imported keys=%+v", imported.Keys)
	}
	if imported.APIKey != "sk-export-key-1111" {
		t.Fatalf("imported mirror=%q", imported.APIKey)
	}

	// 旧版文件没有 keys 字段：api_key 按单 key 导入。
	a3, d3 := setupAPI(t)
	w = postConfig(t, a3, "/api/admin/config/import", map[string]any{
		"version": 2,
		"upstreams": []map[string]any{
			{"name": "old", "base_url": "https://o", "api_key": "sk-legacy-1234", "format": "openai"},
		},
		"aliases": []any{},
	})
	if w.Code != 200 {
		t.Fatalf("legacy import status=%d body=%s", w.Code, w.Body.String())
	}
	old, err := store.GetUpstreamByName(d3, "old")
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Keys) != 1 || old.Keys[0].APIKey != "sk-legacy-1234" || !old.Keys[0].Enabled {
		t.Fatalf("legacy imported keys=%+v", old.Keys)
	}

	// 再次导入同一上游但 keys 显式为空数组：清空全部 key。
	w = postConfig(t, a3, "/api/admin/config/import", map[string]any{
		"version": 2,
		"upstreams": []map[string]any{
			{"name": "old", "base_url": "https://o", "api_key": "sk-legacy-1234", "format": "openai", "keys": []any{}},
		},
		"aliases": []any{},
	})
	if w.Code != 200 {
		t.Fatalf("clear keys import status=%d body=%s", w.Code, w.Body.String())
	}
	cleared, _ := store.GetUpstreamByName(d3, "old")
	if len(cleared.Keys) != 0 || cleared.APIKey != "" {
		t.Fatalf("cleared keys=%+v mirror=%q", cleared.Keys, cleared.APIKey)
	}

	// 非法 keys（重复/负限额）整体 400，不落库。
	for i, keys := range []any{
		[]map[string]any{{"api_key": "x", "enabled": true}, {"api_key": "x", "enabled": false}},
		[]map[string]any{{"api_key": "y", "enabled": true, "daily_token_limit": -1}},
	} {
		w = postConfig(t, a3, "/api/admin/config/import", map[string]any{
			"version": 2,
			"upstreams": []map[string]any{
				{"name": "badcfg" + strconv.Itoa(i), "base_url": "https://b", "api_key": "", "format": "openai", "keys": keys},
			},
			"aliases": []any{},
		})
		if w.Code != 400 {
			t.Fatalf("invalid import %d status=%d body=%s want 400", i, w.Code, w.Body.String())
		}
	}
}

var _ = http.MethodGet
