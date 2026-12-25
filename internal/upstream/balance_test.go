package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
)

func TestBalanceVendor(t *testing.T) {
	cases := []struct {
		baseURL string
		want    string
	}{
		{"https://api.deepseek.com", VendorDeepSeek},
		{"https://api.deepseek.com/v1", VendorDeepSeek},
		{"https://api.kimi.com/coding", VendorKimiCoding},
		{"https://api.kimi.ai/coding", VendorKimiCoding},
		{"https://API.KIMI.COM", VendorKimiCoding},
		{"https://api.minimaxi.com/v1", VendorMiniMax},
		{"https://api.minimaxi.com/anthropic", VendorMiniMax},
		{"https://api.minimax.cn/anthropic", VendorMiniMax},
		{"https://api.minimax.io/anthropic", VendorMiniMax},
		{"https://api.stepfun.com/v1", VendorStepFun},
		{"https://api.stepfun.ai/v1", VendorStepFun},
		{"https://api.stepfun.com", VendorStepFun},
		// Step Plan 订阅通道：月池 Credit 与按量付费钱包独立，不报余额
		{"https://api.stepfun.com/step_plan", ""},
		{"https://api.stepfun.com/step_plan/v1", ""},
		{"https://api.stepfun.ai/step_plan", ""},
		{"https://api.stepfun.com/Step_Plan/v1", ""},
		{"https://api.openai.com/v1", ""},
		{"not a url", ""},
		{"", ""},
	}
	for _, c := range cases {
		got := BalanceVendor(&store.Upstream{BaseURL: c.baseURL})
		if got != c.want {
			t.Errorf("BalanceVendor(%q)=%q want %q", c.baseURL, got, c.want)
		}
	}
}

// registerTestHost maps an httptest server's host to a vendor so FetchBalance
// can be exercised end-to-end without hitting the real vendor endpoints.
func registerTestHost(t *testing.T, rawURL, vendor string) {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	host := parsed.Hostname()
	balanceVendorHosts[host] = vendor
	t.Cleanup(func() { delete(balanceVendorHosts, host) })
}

func TestFetchBalance_DeepSeek(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/balance" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Fatalf("auth=%s", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorDeepSeek)

	u := &store.Upstream{Name: "ds", BaseURL: srv.URL, APIKey: "sk-test"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorDeepSeek {
		t.Fatalf("vendor=%q", vendor)
	}
	var p struct {
		Kind        string `json:"kind"`
		IsAvailable bool   `json:"is_available"`
		Balances    []struct {
			Currency string `json:"currency"`
			Total    string `json:"total"`
			Granted  string `json:"granted"`
			ToppedUp string `json:"topped_up"`
		} `json:"balances"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != "balance" || !p.IsAvailable || len(p.Balances) != 1 {
		t.Fatalf("payload=%s", payload)
	}
	b := p.Balances[0]
	if b.Currency != "CNY" || b.Total != "110.00" || b.Granted != "10.00" || b.ToppedUp != "100.00" {
		t.Fatalf("balance=%+v", b)
	}
}

func TestFetchBalance_KimiCoding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/coding/v1/usages" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-kimi-test" {
			t.Fatalf("auth=%s", r.Header.Get("Authorization"))
		}
		// 当前 API Key 通道响应形状：limits 只有 limit/remaining，月池在 usages
		// 比例表里，周额度已取消（这里仍塞入旧 usage/limit_7d 以验证被忽略），
		// 加油包（booster_wallet）走 snake_case 外层字段。
		w.Write([]byte(`{
			"usage": {"limit": "100", "used": "26", "remaining": "74", "resetTime": "2026-08-11T15:53:05Z"},
			"limits": [{"window": {"duration": 300, "timeUnit": "TIME_UNIT_MINUTE"},
				"detail": {"limit": "100", "remaining": "73", "resetTime": "2026-08-08T14:53:05Z"}}],
			"usages": {
				"limit_5h": {"used_ratio": 0.27, "reset_time": "2026-08-08T14:53:05Z"},
				"limit_7d": {"used_ratio": 0.26, "reset_time": "2026-08-11T15:53:05Z"},
				"limit_month_total": {"used_ratio": 0.4, "reset_time": "2026-09-01T00:00:00Z"},
				"limit_month_code": {"used_ratio": 0.25, "reset_time": "2026-09-01T00:00:00Z"}
			},
			"totalQuota": {"limit": "1000", "used": "500", "remaining": "500"},
			"booster_wallet": {
				"balance": {"type": "BOOSTER", "amount": "20000000000", "amountLeft": "10000000000"},
				"monthlyChargeLimitEnabled": true,
				"monthlyChargeLimit": {"currency": "CNY", "priceInCents": "20000"},
				"monthlyUsed": {"currency": "CNY", "priceInCents": "5000"}
			}
		}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorKimiCoding)

	u := &store.Upstream{Name: "kimi", BaseURL: srv.URL, APIKey: "sk-kimi-test"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorKimiCoding {
		t.Fatalf("vendor=%q", vendor)
	}
	var p struct {
		Kind    string `json:"kind"`
		Windows []struct {
			ID          string `json:"id"`
			UsedPercent string `json:"used_percent"`
			ResetAt     string `json:"reset_at"`
		} `json:"windows"`
		ExtraUsage *struct {
			Currency            string `json:"currency"`
			Balance             string `json:"balance"`
			Total               string `json:"total"`
			MonthlyUsed         string `json:"monthly_used"`
			MonthlyLimit        string `json:"monthly_limit"`
			MonthlyLimitEnabled bool   `json:"monthly_limit_enabled"`
		} `json:"extra_usage"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != "quota" || len(p.Windows) != 2 {
		t.Fatalf("payload=%s", payload)
	}
	w5h := p.Windows[0]
	if w5h.ID != "five_hour" || w5h.UsedPercent != "27.0" || w5h.ResetAt != "2026-08-08T14:53:05Z" {
		t.Fatalf("five_hour=%+v", w5h)
	}
	mo := p.Windows[1]
	if mo.ID != "monthly" || mo.UsedPercent != "40.0" || mo.ResetAt != "2026-09-01T00:00:00Z" {
		t.Fatalf("monthly=%+v", mo)
	}
	for _, w := range p.Windows {
		if w.ID == "weekly" {
			t.Fatalf("weekly window should be dropped: %+v", w)
		}
	}
	if p.ExtraUsage == nil {
		t.Fatalf("missing extra_usage in payload=%s", payload)
	}
	w := p.ExtraUsage
	if w.Currency != "CNY" || w.Balance != "100.00" || w.Total != "200.00" || w.MonthlyUsed != "50.00" || w.MonthlyLimit != "200.00" || !w.MonthlyLimitEnabled {
		t.Fatalf("extra_usage=%+v", w)
	}
}

// TestNormalizeKimiCodingUsage_BoosterWallet: 加油包余额按官方语义换算——
// amount/amountLeft 是 cents×1e6 的定点整数，amountLeft 缺失按 0（已用完），
// monthlyUsed/monthlyChargeLimit 直接是分；camelCase boosterWallet 也兼容。
func TestNormalizeKimiCodingUsage_BoosterWallet(t *testing.T) {
	type extra struct {
		Currency            string `json:"currency"`
		Balance             string `json:"balance"`
		Total               string `json:"total"`
		MonthlyUsed         string `json:"monthly_used"`
		MonthlyLimit        string `json:"monthly_limit"`
		MonthlyLimitEnabled bool   `json:"monthly_limit_enabled"`
	}
	decode := func(t *testing.T, body string) *extra {
		t.Helper()
		payload, err := normalizeKimiCodingUsage([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			ExtraUsage *extra `json:"extra_usage"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			t.Fatal(err)
		}
		return p.ExtraUsage
	}

	// snapshot fixture（脱敏样本）：没有 amountLeft、没有 monthlyChargeLimitEnabled
	snake := decode(t, `{"booster_wallet": {
		"balance": {"type": "BOOSTER", "amount": "17500000000"},
		"monthlyChargeLimit": {"currency": "CNY", "priceInCents": "10000"},
		"monthlyUsed": {"currency": "CNY", "priceInCents": "17500"}
	}}`)
	if snake == nil {
		t.Fatal("snake_case booster_wallet not parsed")
	}
	if snake.Currency != "CNY" || snake.Balance != "0.00" || snake.Total != "175.00" || snake.MonthlyUsed != "175.00" || snake.MonthlyLimit != "100.00" || snake.MonthlyLimitEnabled {
		t.Fatalf("snake=%+v", snake)
	}

	camel := decode(t, `{"boosterWallet": {
		"balance": {"type": "BOOSTER", "amount": "20000000000", "amountLeft": "10000000000"},
		"monthlyChargeLimitEnabled": true,
		"monthlyChargeLimit": {"currency": "CNY", "priceInCents": "20000"},
		"monthlyUsed": {"currency": "CNY", "priceInCents": "5000"}
	}}`)
	if camel == nil {
		t.Fatal("camelCase boosterWallet not parsed")
	}
	if camel.Currency != "CNY" || camel.Balance != "100.00" || camel.Total != "200.00" || camel.MonthlyUsed != "50.00" || camel.MonthlyLimit != "200.00" || !camel.MonthlyLimitEnabled {
		t.Fatalf("camel=%+v", camel)
	}

	for _, body := range []string{
		`{"booster_wallet": {}}`,
		`{"booster_wallet": {"balance": {"type": "PLAN", "amount": "10000000000"}}}`,
		`{"booster_wallet": {"balance": {"type": "BOOSTER", "amount": "0"}}}`,
		`{"booster_wallet": null}`,
	} {
		if got := decode(t, body); got != nil {
			t.Errorf("body=%s extra_usage=%+v want nil", body, got)
		}
	}
}

// TestNormalizeKimiCodingUsage_FaultTolerance: missing/unparsable windows are
// skipped individually instead of failing the whole snapshot; 旧版 usage 周额度
// 不再输出，月池从 usages.limit_month_total 比例表解析。
func TestNormalizeKimiCodingUsage_FaultTolerance(t *testing.T) {
	payload, err := normalizeKimiCodingUsage([]byte(`{
		"usage": {"limit": "100", "used": "40", "resetTime": "2026-08-11T00:00:00Z"},
		"limits": [{"window": {"duration": 300, "timeUnit": "TIME_UNIT_MINUTE"}, "detail": {"used": "oops", "limit": "100"}}],
		"usages": {"limit_5h": "half", "limit_month_total": {"used_ratio": "0.25", "reset_time": "2026-10-01T00:00:00Z"}},
		"totalQuota": {}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Windows []struct {
			ID          string `json:"id"`
			UsedPercent string `json:"used_percent"`
			ResetAt     string `json:"reset_at"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Windows) != 1 || p.Windows[0].ID != "monthly" || p.Windows[0].UsedPercent != "25.0" || p.Windows[0].ResetAt != "2026-10-01T00:00:00Z" {
		t.Fatalf("payload=%s", payload)
	}
}

// TestNormalizeKimiCodingUsage_FiveHourRatioFallback: limits detail 缺 used/
// remaining 时，5h 窗口回退到 usages.limit_5h 的 used_ratio。
func TestNormalizeKimiCodingUsage_FiveHourRatioFallback(t *testing.T) {
	payload, err := normalizeKimiCodingUsage([]byte(`{
		"limits": [{"window": {"duration": 300, "timeUnit": "TIME_UNIT_MINUTE"}, "detail": {"limit": "100"}}],
		"usages": {
			"limit_5h": {"used_ratio": 0.3, "reset_time": "2026-09-11T18:00:00Z"},
			"limit_month_total": {"used_ratio": 0.4, "reset_time": "2026-10-01T00:00:00Z"}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Windows []struct {
			ID          string `json:"id"`
			UsedPercent string `json:"used_percent"`
			ResetAt     string `json:"reset_at"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Windows) != 2 || p.Windows[0].ID != "five_hour" || p.Windows[0].UsedPercent != "30.0" || p.Windows[0].ResetAt != "2026-09-11T18:00:00Z" || p.Windows[1].ID != "monthly" || p.Windows[1].UsedPercent != "40.0" {
		t.Fatalf("payload=%s", payload)
	}
}

func TestFetchBalance_StepFun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-stepfun-test" {
			t.Fatalf("auth=%s", r.Header.Get("Authorization"))
		}
		// 官方文档示例：金额为 JSON 数字（与 deepseek 的字符串不同）
		w.Write([]byte(`{"object":"account","type":"prepaid","balance":26.00,"total_cash_balance":0.00,"total_voucher_balance":26.00}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorStepFun)

	u := &store.Upstream{Name: "stepfun", BaseURL: srv.URL, APIKey: "sk-stepfun-test"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorStepFun {
		t.Fatalf("vendor=%q", vendor)
	}
	var p struct {
		Kind        string `json:"kind"`
		IsAvailable bool   `json:"is_available"`
		Balances    []struct {
			Currency string `json:"currency"`
			Total    string `json:"total"`
			Granted  string `json:"granted"`
			ToppedUp string `json:"topped_up"`
		} `json:"balances"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != "balance" || !p.IsAvailable || len(p.Balances) != 1 {
		t.Fatalf("payload=%s", payload)
	}
	b := p.Balances[0]
	if b.Currency != "CNY" || b.Total != "26.00" || b.Granted != "26.00" || b.ToppedUp != "0.00" {
		t.Fatalf("balance=%+v", b)
	}
}

// TestNormalizeStepFunAccount_Availability: is_available 由账户语义推导——
// postpaid 先用后付恒可用；prepaid 余额大于零才可用；字段缺失按 0 处理。
func TestNormalizeStepFunAccount_Availability(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"type":"postpaid","balance":0.00,"total_cash_balance":0.00,"total_voucher_balance":0.00}`, true},
		{`{"type":"prepaid","balance":0.00,"total_cash_balance":0.00,"total_voucher_balance":0.00}`, false},
		{`{"type":"prepaid","balance":1.50,"total_cash_balance":1.50,"total_voucher_balance":0.00}`, true},
	}
	for _, c := range cases {
		payload, err := normalizeStepFunAccount([]byte(c.body))
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			IsAvailable bool `json:"is_available"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			t.Fatal(err)
		}
		if p.IsAvailable != c.want {
			t.Errorf("body=%s available=%v want %v", c.body, p.IsAvailable, c.want)
		}
	}
	// 金额字段整体缺失时条目按 "0" 归一化，前端不会出现裸币种符号
	payload, err := normalizeStepFunAccount([]byte(`{"object":"account","type":"prepaid"}`))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Balances []struct {
			Total    string `json:"total"`
			Granted  string `json:"granted"`
			ToppedUp string `json:"topped_up"`
		} `json:"balances"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Balances) != 1 || p.Balances[0].Total != "0" || p.Balances[0].Granted != "0" || p.Balances[0].ToppedUp != "0" {
		t.Fatalf("payload=%s", payload)
	}
}

func TestFetchBalance_MiniMaxPercent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend/account/token_plan/remains_percent" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-cp-test" {
			t.Fatalf("auth=%s", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{
			"model_remains": [{
				"model_name": "general",
				"current_interval_used_percent": "8%",
				"current_interval_total_percent": "100%",
				"current_interval_status": 1,
				"end_time": 1796731215319,
				"current_weekly_used_percent": "19%",
				"current_weekly_total_percent": "100%",
				"current_weekly_status": 1,
				"weekly_end_time": 1797274352477
			}],
			"base_resp": {"status_code": 0, "status_msg": "success"}
		}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorMiniMax)

	u := &store.Upstream{Name: "minimax", BaseURL: srv.URL + "/anthropic", APIKey: "sk-cp-test"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorMiniMax {
		t.Fatalf("vendor=%q", vendor)
	}
	var p struct {
		Kind    string `json:"kind"`
		Windows []struct {
			ID          string `json:"id"`
			UsedPercent string `json:"used_percent"`
			ResetAt     string `json:"reset_at"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != "quota" || len(p.Windows) != 2 {
		t.Fatalf("payload=%s", payload)
	}
	w5h := p.Windows[0]
	if w5h.ID != "five_hour" || w5h.UsedPercent != "8.0" || w5h.ResetAt != time.UnixMilli(1796731215319).UTC().Format(time.RFC3339) {
		t.Fatalf("five_hour=%+v", w5h)
	}
	wk := p.Windows[1]
	if wk.ID != "weekly" || wk.UsedPercent != "19.0" || wk.ResetAt != time.UnixMilli(1797274352477).UTC().Format(time.RFC3339) {
		t.Fatalf("weekly=%+v", wk)
	}
}

// TestFetchBalance_MiniMaxFallback: remains_percent 不可用时回退到旧接口
// /v1/token_plan/remains，解析 remaining_percent（已用 = 100 − 剩余）。
func TestFetchBalance_MiniMaxFallback(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/backend/account/token_plan/remains_percent":
			w.WriteHeader(404)
			w.Write([]byte(`not found`))
		case "/v1/token_plan/remains":
			w.Write([]byte(`{
				"base_resp": {"status_code": 0, "status_msg": "success"},
				"model_remains": [{
					"model_name": "general",
					"current_interval_remaining_percent": 91.5,
					"end_time": 1796731215319,
					"current_weekly_remaining_percent": 80,
					"weekly_end_time": 1797274352477
				}]
			}`))
		default:
			t.Fatalf("unexpected path=%s", r.URL.Path)
		}
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorMiniMax)

	u := &store.Upstream{Name: "minimax", BaseURL: srv.URL + "/anthropic", APIKey: "sk-cp-test"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorMiniMax {
		t.Fatalf("vendor=%q", vendor)
	}
	if len(paths) != 2 || paths[0] != "/backend/account/token_plan/remains_percent" || paths[1] != "/v1/token_plan/remains" {
		t.Fatalf("paths=%v", paths)
	}
	var p struct {
		Windows []struct {
			ID          string `json:"id"`
			UsedPercent string `json:"used_percent"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Windows) != 2 || p.Windows[0].ID != "five_hour" || p.Windows[0].UsedPercent != "8.5" || p.Windows[1].ID != "weekly" || p.Windows[1].UsedPercent != "20.0" {
		t.Fatalf("payload=%s", payload)
	}
}

// TestFetchBalance_MiniMaxNoFallbackOnAuthError: 主接口 HTTP 401 属于鉴权失败，
// 不应再请求旧接口（避免双倍请求），错误直接返回主接口的状态与文案。
func TestFetchBalance_MiniMaxNoFallbackOnAuthError(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.WriteHeader(401)
		w.Write([]byte(`{"base_resp":{"status_code":1004,"status_msg":"authorization failed"}}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorMiniMax)

	u := &store.Upstream{Name: "minimax", BaseURL: srv.URL + "/anthropic", APIKey: "bad"}
	_, _, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	if len(paths) != 1 || paths[0] != "/backend/account/token_plan/remains_percent" {
		t.Fatalf("auth failure must not hit fallback endpoint: paths=%v", paths)
	}
}

// TestFetchBalance_MiniMaxBaseRespFallback: 主接口 200 但 base_resp 业务报错
// （例如旧 key 不被新接口接受）仍回退旧接口，并可使用旧接口的成功结果。
func TestFetchBalance_MiniMaxBaseRespFallback(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/backend/account/token_plan/remains_percent" {
			w.Write([]byte(`{"base_resp":{"status_code":1016,"status_msg":"invalid api key"}}`))
			return
		}
		w.Write([]byte(`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_remaining_percent":90}]}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorMiniMax)

	u := &store.Upstream{Name: "minimax", BaseURL: srv.URL, APIKey: "old-key"}
	vendor, payload, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err != nil {
		t.Fatal(err)
	}
	if vendor != VendorMiniMax || !strings.Contains(string(payload), `"used_percent":"10.0"`) {
		t.Fatalf("vendor=%q payload=%s", vendor, payload)
	}
	if len(paths) != 2 || paths[1] != "/v1/token_plan/remains" {
		t.Fatalf("paths=%v", paths)
	}
}

// TestNormalizeMiniMaxRemains_Shapes: 覆盖旧版 remaining 计数（usage_count 是
// 剩余量不是已用量）、status=3 无此窗口、status=2 已耗尽、used/total 折算（含
// 加赠总额）、多模型时优先 general、以及 base_resp 业务错误。
func TestNormalizeMiniMaxRemains_Shapes(t *testing.T) {
	decode := func(t *testing.T, body string) map[string]string {
		t.Helper()
		payload, err := normalizeMiniMaxRemains([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			Windows []struct {
				ID          string `json:"id"`
				UsedPercent string `json:"used_percent"`
				ResetAt     string `json:"reset_at"`
			} `json:"windows"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]string, len(p.Windows))
		for _, w := range p.Windows {
			out[w.ID] = w.UsedPercent
		}
		return out
	}

	// legacy counts：1500 里剩 1459 → 已用 41 → 2.7%；周池 10000 剩 9800 → 2.0%
	got := decode(t, `{"base_resp":{"status_code":0},"model_remains":[{
		"model_name": "general",
		"current_interval_total_count": 1500, "current_interval_usage_count": 1459, "end_time": 1796731215319,
		"current_weekly_total_count": 10000, "current_weekly_usage_count": 9800, "weekly_end_time": 1797274352477
	}]}`)
	if len(got) != 2 || got["five_hour"] != "2.7" || got["weekly"] != "2.0" {
		t.Fatalf("counts=%v", got)
	}

	// status=3（无此窗口/不限）跳过 5h，只留周窗口；used/total 含加赠总额（50/200=25%）
	got = decode(t, `{"base_resp":{"status_code":0},"model_remains":[{
		"model_name": "general",
		"current_interval_used_percent": "50%", "current_interval_total_percent": "200%", "current_interval_status": 3,
		"current_weekly_used_percent": "50%", "current_weekly_total_percent": "200%", "current_weekly_status": 1
	}]}`)
	if len(got) != 1 || got["weekly"] != "25.0" {
		t.Fatalf("status3=%v", got)
	}

	// status=2 已耗尽但没有百分比字段 → 100.0
	got = decode(t, `{"base_resp":{"status_code":0},"model_remains":[{"model_name": "general", "current_interval_status": 2}]}`)
	if len(got) != 1 || got["five_hour"] != "100.0" {
		t.Fatalf("exhausted=%v", got)
	}

	// total 显式为 0%（该窗口没有额度）时跳过 5h，即使 used 字段存在
	got = decode(t, `{"base_resp":{"status_code":0},"model_remains":[{
		"model_name": "general",
		"current_interval_used_percent": "0%", "current_interval_total_percent": "0%", "current_interval_status": 1,
		"current_weekly_used_percent": "19%", "current_weekly_total_percent": "100%", "current_weekly_status": 1
	}]}`)
	if len(got) != 1 || got["weekly"] != "19.0" {
		t.Fatalf("zero-total=%v", got)
	}

	// 多模型：优先 general 池而不是第一条其它模型
	got = decode(t, `{"base_resp":{"status_code":0},"model_remains":[
		{"model_name": "image-01", "current_interval_used_percent": "90%", "current_interval_total_percent": "100%"},
		{"model_name": "general", "current_interval_used_percent": "8%", "current_interval_total_percent": "100%", "current_weekly_used_percent": "19%", "current_weekly_total_percent": "100%"}
	]}`)
	if len(got) != 2 || got["five_hour"] != "8.0" || got["weekly"] != "19.0" {
		t.Fatalf("general=%v", got)
	}

	if _, err := normalizeMiniMaxRemains([]byte(`{"base_resp":{"status_code":1016,"status_msg":"invalid api key"}}`)); err == nil || !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("expected base_resp error, got %v", err)
	}
	if _, err := normalizeMiniMaxRemains([]byte(`{"base_resp":{"status_code":0},"model_remains":[]}`)); err == nil {
		t.Fatal("expected error for empty model_remains")
	}
}

func TestFetchBalance_Unsupported(t *testing.T) {
	u := &store.Upstream{Name: "oai", BaseURL: "https://api.openai.com/v1", APIKey: "k"}
	if _, _, err := FetchBalance(context.Background(), http.DefaultClient, u); err == nil {
		t.Fatal("expected error for unsupported upstream")
	}
}

func TestFetchBalance_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"message":"Authentication Fails"}}`))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorDeepSeek)

	u := &store.Upstream{Name: "ds", BaseURL: srv.URL, APIKey: "bad"}
	if _, _, err := FetchBalance(context.Background(), http.DefaultClient, u); err == nil {
		t.Fatal("expected error for 401")
	}
}

// TestFetchBalance_ErrorBodyTruncated: the returned error carries only a
// short prefix of the vendor error body — admin handlers relay the error into
// JSON responses, so a huge vendor error page must not pass through in full.
func TestFetchBalance_ErrorBodyTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer srv.Close()
	registerTestHost(t, srv.URL, VendorDeepSeek)

	u := &store.Upstream{Name: "ds", BaseURL: srv.URL, APIKey: "k"}
	_, _, err := FetchBalance(context.Background(), http.DefaultClient, u)
	if err == nil {
		t.Fatal("expected error for 500")
	}
	// "upstream 500: " + 512 chars + marker ≈ 541; 600 leaves headroom.
	if len(err.Error()) > 600 {
		t.Fatalf("error body not truncated: len=%d", len(err.Error()))
	}
	if !strings.Contains(err.Error(), "...(truncated)") {
		t.Fatalf("error missing truncation marker: %q", err.Error()[:100])
	}
}
