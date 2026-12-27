package adminapi

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/great-magician-01/any-llm/internal/store"
)

func TestCreateKey(t *testing.T) {
	a, d := setupAPI(t)
	body, _ := json.Marshal(map[string]any{"label": "my-key", "remark": "for tests"})
	req := httptest.NewRequest("POST", "/api/admin/keys", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	key, _ := resp["key"].(string)
	if !strings.HasPrefix(key, "sk-all-") {
		t.Fatalf("key=%q", key)
	}
	if resp["label"] != "my-key" || resp["remark"] != "for tests" {
		t.Fatalf("label/remark not echoed: %v", resp)
	}
	list, _ := store.ListExtKeys(d)
	if len(list) != 1 || list[0].Label != "my-key" || list[0].Remark != "for tests" {
		t.Fatalf("persisted=%+v", list)
	}
}

func TestCreateKeyInvalidJSON(t *testing.T) {
	a, d := setupAPI(t)
	// 截断的 body 必须 400，而不是按零值静默建出无名 key
	req := httptest.NewRequest("POST", "/api/admin/keys", strings.NewReader(`{"label":"prod"`))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("truncated body status=%d want 400", w.Code)
	}
	// 类型错误（allowed_models 传字符串）同样 400，不得当成「不限模型」落库
	req = httptest.NewRequest("POST", "/api/admin/keys", strings.NewReader(`{"label":"prod","allowed_models":"gpt"}`))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("wrong-type body status=%d want 400", w.Code)
	}
	if list, _ := store.ListExtKeys(d); len(list) != 0 {
		t.Fatalf("rejected bodies must not persist: %+v", list)
	}
}

func TestKeyNameUnique(t *testing.T) {
	a, d := setupAPI(t)
	store.CreateExtKey(d, "taken", "", 0, 0, 0, nil)

	// 建同名 key：400，且不落库
	body, _ := json.Marshal(map[string]any{"label": "taken"})
	req := httptest.NewRequest("POST", "/api/admin/keys", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "already exists") {
		t.Fatalf("duplicate label status=%d body=%s", w.Code, w.Body.String())
	}
	if list, _ := store.ListExtKeys(d); len(list) != 1 {
		t.Fatalf("rejected duplicate must not insert: len=%d", len(list))
	}

	// 改成占用中的名字：400，原名保留
	other, _ := store.CreateExtKey(d, "other", "", 0, 0, 0, nil)
	body, _ = json.Marshal(map[string]any{"label": "taken"})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(other.ID, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("rename onto taken label status=%d body=%s", w.Code, w.Body.String())
	}
	if got, _ := store.GetExtKeyByID(d, other.ID); got.Label != "other" {
		t.Fatalf("rejected rename persisted: label=%q", got.Label)
	}

	// 保留自己名字的部分更新不受影响
	body, _ = json.Marshal(map[string]any{"label": "other", "remark": "r"})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(other.ID, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("keep own label status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestListKeysFullKey(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)
	req := httptest.NewRequest("GET", "/api/admin/keys", nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Data) != 1 {
		t.Fatalf("len=%d", len(resp.Data))
	}
	key, _ := resp.Data[0]["key"].(string)
	if key != k.Key {
		t.Fatalf("key=%q want full key %q", key, k.Key)
	}
}

func TestDeleteKey(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)
	req := httptest.NewRequest("DELETE", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	list, _ := store.ListExtKeys(d)
	if len(list) != 0 {
		t.Fatalf("after delete len=%d", len(list))
	}
}

func TestUpdateKeyLimits(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)
	body, _ := json.Marshal(map[string]any{
		"daily_token_limit":   1000,
		"monthly_token_limit": 50000,
		"label":               "renamed",
		"remark":              "renamed remark",
	})
	req := httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ := store.GetExtKeyByID(d, k.ID)
	if got.DailyTokenLimit != 1000 || got.MonthlyTokenLimit != 50000 {
		t.Fatalf("limits not persisted: %+v", got)
	}
	if got.Label != "renamed" {
		t.Fatalf("label=%q want renamed", got.Label)
	}
	if got.Remark != "renamed remark" {
		t.Fatalf("remark=%q want renamed remark", got.Remark)
	}
}

func TestUpdateKeyNegativeLimitRejected(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 100, 200, 0, nil)
	body, _ := json.Marshal(map[string]any{"daily_token_limit": -5})
	req := httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d want 400", w.Code)
	}
	// existing limits unchanged
	got, _ := store.GetExtKeyByID(d, k.ID)
	if got.DailyTokenLimit != 100 || got.MonthlyTokenLimit != 200 {
		t.Fatalf("limits changed on rejected update: %+v", got)
	}
}

func TestUpdateKeyPartialNoChange(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "keep-me", 100, 200, 0, nil)
	// Only send label; limits and remark must be preserved
	body, _ := json.Marshal(map[string]any{"label": "only-label"})
	req := httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ := store.GetExtKeyByID(d, k.ID)
	if got.DailyTokenLimit != 100 || got.MonthlyTokenLimit != 200 {
		t.Fatalf("limits changed on partial update: %+v", got)
	}
	if got.Label != "only-label" {
		t.Fatalf("label=%q want only-label", got.Label)
	}
	if got.Remark != "keep-me" {
		t.Fatalf("remark=%q want keep-me (untouched by partial update)", got.Remark)
	}
}

func TestCreateKeyAllowedModels(t *testing.T) {
	a, d := setupAPI(t)
	body, _ := json.Marshal(map[string]any{
		"label":          "restricted",
		"allowed_models": []string{" deepseek/deepseek-chat ", "", "gpt", "gpt"},
	})
	req := httptest.NewRequest("POST", "/api/admin/keys", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		AllowedModels []string `json:"allowed_models"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.AllowedModels) != 2 || resp.AllowedModels[0] != "deepseek/deepseek-chat" || resp.AllowedModels[1] != "gpt" {
		t.Fatalf("allowed_models=%v want trimmed+deduped", resp.AllowedModels)
	}
	list, _ := store.ListExtKeys(d)
	if len(list) != 1 || len(list[0].AllowedModels) != 2 {
		t.Fatalf("persisted allowed_models=%v", list)
	}
}

func TestUpdateKeyAllowedModels(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)

	// 设置白名单
	body, _ := json.Marshal(map[string]any{"allowed_models": []string{"gpt"}})
	req := httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("set status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ := store.GetExtKeyByID(d, k.ID)
	if len(got.AllowedModels) != 1 || got.AllowedModels[0] != "gpt" {
		t.Fatalf("set allowed_models=%v", got.AllowedModels)
	}

	// 部分更新不碰白名单
	body, _ = json.Marshal(map[string]any{"label": "only-label"})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("partial status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ = store.GetExtKeyByID(d, k.ID)
	if len(got.AllowedModels) != 1 || got.AllowedModels[0] != "gpt" {
		t.Fatalf("partial update should keep allowlist: %v", got.AllowedModels)
	}

	// 传空数组 = 清除限制
	body, _ = json.Marshal(map[string]any{"allowed_models": []string{}})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ = store.GetExtKeyByID(d, k.ID)
	if got.AllowedModels != nil {
		t.Fatalf("cleared allowed_models=%v want nil", got.AllowedModels)
	}
}

func TestUpdateKeyAllowedModelsRejected(t *testing.T) {
	a, d := setupAPI(t)
	k, _ := store.CreateExtKey(d, "l", "", 0, 0, 0, nil)

	tooLong := strings.Repeat("m", 257)
	body, _ := json.Marshal(map[string]any{"allowed_models": []string{tooLong}})
	req := httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(k.ID, 10), bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d want 400", w.Code)
	}
	got, _ := store.GetExtKeyByID(d, k.ID)
	if got.AllowedModels != nil {
		t.Fatalf("allowlist changed on rejected update: %v", got.AllowedModels)
	}
}

// TestKeyRPMLimit 每分钟请求上限：创建/更新落库并回显；部分更新不传 rpm_limit
// 时保留现值；负数在创建与更新两侧都 400。
func TestKeyRPMLimit(t *testing.T) {
	a, d := setupAPI(t)

	// 创建携带 rpm_limit：落库 + 回显
	body, _ := json.Marshal(map[string]any{"label": "rpm-key", "rpm_limit": 120})
	req := httptest.NewRequest("POST", "/api/admin/keys", bytes.NewReader(body))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["rpm_limit"] != float64(120) {
		t.Fatalf("rpm_limit not echoed: %v", resp["rpm_limit"])
	}
	list, _ := store.ListExtKeys(d)
	if len(list) != 1 || list[0].RPMLimit != 120 {
		t.Fatalf("persisted=%+v", list)
	}
	id := list[0].ID

	// 部分更新只改 rpm_limit；再部分更新不传它，现值保留
	body, _ = json.Marshal(map[string]any{"rpm_limit": 30})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}
	body, _ = json.Marshal(map[string]any{"label": "rpm-key-2"})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("partial status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ := store.GetExtKeyByID(d, id)
	if got.RPMLimit != 30 {
		t.Fatalf("partial update should keep rpm_limit: %+v", got)
	}

	// 显式清 0 = 恢复不限
	body, _ = json.Marshal(map[string]any{"rpm_limit": 0})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ = store.GetExtKeyByID(d, id)
	if got.RPMLimit != 0 {
		t.Fatalf("cleared rpm_limit=%d want 0", got.RPMLimit)
	}

	// 负数：创建与更新都 400，且不落库
	body, _ = json.Marshal(map[string]any{"label": "neg", "rpm_limit": -1})
	req = httptest.NewRequest("POST", "/api/admin/keys", bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("negative create status=%d want 400", w.Code)
	}
	body, _ = json.Marshal(map[string]any{"rpm_limit": -5})
	req = httptest.NewRequest("PUT", "/api/admin/keys/"+strconv.FormatInt(id, 10), bytes.NewReader(body))
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("negative update status=%d want 400", w.Code)
	}
	if list, _ := store.ListExtKeys(d); len(list) != 1 {
		t.Fatalf("rejected writes must not persist: len=%d", len(list))
	}
}
