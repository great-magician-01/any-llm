package upstream

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
)

// Supported balance/quota vendors, identified by the upstream's base-URL host.
const (
	VendorDeepSeek   = "deepseek"
	VendorKimiCoding = "kimi-coding"
	VendorMiniMax    = "minimax"
	VendorStepFun    = "stepfun"
)

// balanceVendorHosts maps a base-URL hostname to its balance/quota vendor.
// It is a package variable (not a const map) so tests can register httptest
// server hosts; production code never mutates it after init.
var balanceVendorHosts = map[string]string{
	"api.deepseek.com": VendorDeepSeek,
	"api.kimi.com":     VendorKimiCoding,
	"api.kimi.ai":      VendorKimiCoding, // Kimi Code 国际站
	// MiniMax：api.minimaxi.com 为既有/预设域名，api.minimax.cn 是国内新站，
	// api.minimax.io 是国际站；三者的订阅额度接口路径相同。
	"api.minimaxi.com": VendorMiniMax,
	"api.minimax.cn":   VendorMiniMax,
	"api.minimax.io":   VendorMiniMax,
	// stepfun.com 是国内站、stepfun.ai 是国际站，同一套账户 API。
	"api.stepfun.com": VendorStepFun,
	"api.stepfun.ai":  VendorStepFun,
}

// BalanceVendor reports which vendor-specific balance/quota API an upstream
// supports, by the host of its base URL. "" means unsupported.
func BalanceVendor(u *store.Upstream) string {
	parsed, err := url.Parse(u.BaseURL)
	if err != nil {
		return ""
	}
	vendor := balanceVendorHosts[strings.ToLower(parsed.Hostname())]
	// Step Plan 订阅通道（base URL 第一段为 step_plan）计费走套餐 Credit
	// 月池，与按量付费钱包是相互独立的体系，且月池用量没有可用 API key
	// 的查询接口。/v1/accounts 拿到的是钱包余额，对它展示纯属误导。
	if vendor == VendorStepFun && firstPathSegment(parsed.Path) == "step_plan" {
		return ""
	}
	return vendor
}

// firstPathSegment returns the lowercased first segment of a URL path
// ("/step_plan/v1" → "step_plan", "/v1" → "v1", "" → "").
func firstPathSegment(path string) string {
	seg, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return strings.ToLower(seg)
}

// balanceURL builds the vendor endpoint URL from the upstream base URL's
// origin (scheme://host) plus a fixed path. endpointURL is not used: it
// inserts /v1 for anthropic-format upstreams, while these vendor APIs have
// their own path rules (DeepSeek's balance endpoint has no /v1 prefix).
func balanceURL(u *store.Upstream, vendor string) (string, error) {
	parsed, err := url.Parse(u.BaseURL)
	if err != nil {
		return "", fmt.Errorf("parse base url: %w", err)
	}
	origin := parsed.Scheme + "://" + parsed.Host
	switch vendor {
	case VendorDeepSeek:
		return origin + "/user/balance", nil
	case VendorKimiCoding:
		return origin + "/coding/v1/usages", nil
	case VendorMiniMax:
		// 当前 M Plan / Token Plan 文档给出的百分比接口；旧版或部分区域只认
		// /v1/token_plan/remains（见 miniMaxFallbackURL），抓取时会回退。
		return origin + "/backend/account/token_plan/remains_percent", nil
	case VendorStepFun:
		return origin + "/v1/accounts", nil
	}
	return "", fmt.Errorf("unsupported vendor: %s", vendor)
}

// VendorClient 是厂商侧短调用（余额/用量查询、连通性测试等管理端触发的 GET）
// 的共享 HTTP 客户端：自带 15s 超时——网关自己的客户端（Client.HTTP()）故意
// 不设超时，它要承载长连接的 SSE 流。超时口径集中在这一处，别各包再造一份。
var VendorClient = &http.Client{Timeout: 15 * time.Second}

// balanceUpstreamLocks 按上游串行化「抓取余额 → 快照与账单落库」的完整链路。
// 只串行化 DB 写入不够：较早抓取的响应若较晚落库，会把后到的钱包状态当成
// 基线，充值等场景会因此推导出错误支出。不同上游仍可并发抓取。
var balanceUpstreamLocks sync.Map // map[int64]*sync.Mutex

// LockBalanceUpstream 串行化同一上游的「抓取余额 → 快照与账单落库」完整链路。
// 进程内 mutex 保留用于本机各刷新入口；PG/MySQL 再通过专用连接上的会话锁
// 串行化共享数据库的多个进程，SQLite 则只使用本地锁。数据库锁绝不能用
// upstreams 行锁：那会要求事务横跨厂商抓取，并与后续单 writer 落库形成死锁。
//
// 返回的释放函数幂等；即使数据库解锁报错也必定释放本地 mutex。获取数据库
// 锁失败时同样先释放本地 mutex，避免一次 DB 故障永久卡住该上游。
func LockBalanceUpstream(ctx context.Context, d *sql.DB, upstreamID int64) (func() error, error) {
	lock, _ := balanceUpstreamLocks.LoadOrStore(upstreamID, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	dbUnlock, err := db.AcquireBalanceLock(ctx, d, upstreamID)
	if err != nil {
		mu.Unlock()
		return nil, fmt.Errorf("lock balance refresh for upstream %d: %w", upstreamID, err)
	}
	var once sync.Once
	var unlockErr error
	return func() error {
		once.Do(func() {
			defer mu.Unlock()
			unlockErr = dbUnlock()
		})
		return unlockErr
	}, nil
}

// FetchBalance calls the vendor's balance/quota endpoint and returns the
// vendor id plus a normalized JSON payload (kind=balance|quota). The vendor
// is derived from the upstream's base-URL host; unsupported upstreams return
// an error.
func FetchBalance(ctx context.Context, httpClient *http.Client, u *store.Upstream) (string, json.RawMessage, error) {
	vendor := BalanceVendor(u)
	if vendor == "" {
		return "", nil, fmt.Errorf("balance fetch not supported for upstream %q", u.Name)
	}
	if vendor == VendorMiniMax {
		payload, err := fetchMiniMaxRemains(ctx, httpClient, u)
		if err != nil {
			logger.Error("fetch balance: normalize failed", "vendor", vendor, "upstream", u.Name, "err", err)
			return "", nil, err
		}
		return vendor, payload, nil
	}
	target, err := balanceURL(u, vendor)
	if err != nil {
		return "", nil, err
	}
	body, err := fetchBalanceBody(ctx, httpClient, target, u)
	if err != nil {
		return "", nil, err
	}
	// 厂商会按用量状态增减返回的窗口（如 kimi 只在有活跃用量时返回 5h 窗口），
	// 归一化会跳过缺失/无法解析的窗口——窗口对不上时用 debug 日志核对原始响应。
	logger.Debug("fetch balance: raw vendor body", "vendor", vendor, "upstream", u.Name, "body", truncateLog(string(body), logDebugBodyCap))
	var payload json.RawMessage
	switch vendor {
	case VendorDeepSeek:
		payload, err = normalizeDeepSeekBalance(body)
	case VendorKimiCoding:
		payload, err = normalizeKimiCodingUsage(body)
	case VendorStepFun:
		payload, err = normalizeStepFunAccount(body)
	}
	if err != nil {
		logger.Error("fetch balance: normalize failed", "vendor", vendor, "upstream", u.Name, "err", err)
		return "", nil, err
	}
	return vendor, payload, nil
}

// miniMaxFallbackURL 是旧版/部分区域只提供的 Token Plan 余量接口：
// /v1/token_plan/remains 同时兼容旧版计数形状与新版的 remaining_percent 形状。
func miniMaxFallbackURL(u *store.Upstream) (string, error) {
	parsed, err := url.Parse(u.BaseURL)
	if err != nil {
		return "", fmt.Errorf("parse base url: %w", err)
	}
	return parsed.Scheme + "://" + parsed.Host + "/v1/token_plan/remains", nil
}

// fetchHTTPError 携带厂商返回的非 2xx 状态码，供上层区分「接口路径不存在」
// 与鉴权失败等其他 HTTP 错误；Error() 文本保持不变（upstream <code>: <body>）。
type fetchHTTPError struct {
	StatusCode int
	Body       string
}

func (e *fetchHTTPError) Error() string {
	return fmt.Sprintf("upstream %d: %s", e.StatusCode, e.Body)
}

// fetchMiniMaxRemains 依次尝试当前文档接口 remains_percent 与旧接口
// token_plan/remains，任一成功即返回归一化 payload。仅在路径不存在
// （HTTP 404/405）、base_resp 业务报错或响应无法解析时才回退旧接口；
// HTTP 401/403 鉴权失败与网络错误直接返回，避免对同一失败做双倍请求。
func fetchMiniMaxRemains(ctx context.Context, httpClient *http.Client, u *store.Upstream) (json.RawMessage, error) {
	primary, err := balanceURL(u, VendorMiniMax)
	if err != nil {
		return nil, err
	}
	fallback, err := miniMaxFallbackURL(u)
	if err != nil {
		return nil, err
	}
	var primaryErr error
	for i, target := range []string{primary, fallback} {
		body, err := fetchBalanceBody(ctx, httpClient, target, u)
		fallbackable := false
		if err == nil {
			logger.Debug("fetch balance: raw vendor body", "vendor", VendorMiniMax, "upstream", u.Name, "body", truncateLog(string(body), logDebugBodyCap))
			var payload json.RawMessage
			if payload, err = normalizeMiniMaxRemains(body); err == nil {
				return payload, nil
			}
			// 200 但 base_resp 业务报错（如旧 key 不认）或响应形态不兼容：允许回退旧接口。
			fallbackable = true
		} else {
			var statusErr *fetchHTTPError
			fallbackable = errors.As(err, &statusErr) &&
				(statusErr.StatusCode == http.StatusNotFound || statusErr.StatusCode == http.StatusMethodNotAllowed)
		}
		if i == 0 {
			if !fallbackable {
				return nil, err
			}
			primaryErr = err
			continue
		}
		// 两个接口都失败时把主接口的错误一并带上（主接口的 base_resp 文案通常
		// 更能说明原因，如 invalid api key），管理端手动刷新据此排障。
		return nil, fmt.Errorf("%v; fallback: %v", primaryErr, err)
	}
	return nil, primaryErr
}

func fetchBalanceBody(ctx context.Context, httpClient *http.Client, url string, u *store.Upstream) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		logger.Error("fetch balance: create request", "url", url, "err", err)
		return nil, fmt.Errorf("create fetch request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+u.APIKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		logger.Error("fetch balance: request failed", "url", url, "upstream", u.Name, "err", err)
		return nil, fmt.Errorf("fetch balance: %w", err)
	}
	defer resp.Body.Close()
	// Cap the read (success and error paths alike): a misconfigured or
	// hostile endpoint must not exhaust memory. A partial read surfaces as a
	// decode error in the normalize step downstream.
	// 错误 body 的读取错误可忽略：即使中途读失败，已读到的前缀仍用于日志与文案。
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxFetchBody))
	if resp.StatusCode >= 400 {
		logger.Error("fetch balance: upstream error",
			"url", url,
			"upstream", u.Name,
			"status", resp.StatusCode,
			"body", truncateLog(string(body), logErrorBodyCap),
		)
		// Truncate in the returned error too: admin handlers relay it into
		// the JSON response, where a full vendor error page (HTML) is noise.
		return nil, &fetchHTTPError{StatusCode: resp.StatusCode, Body: truncateLog(string(body), logErrorBodyCap)}
	}
	return body, nil
}

// Normalized payload shapes (contract with the admin API / frontend).

type balanceEntry struct {
	Currency string `json:"currency"`
	Total    string `json:"total"`
	Granted  string `json:"granted"`
	ToppedUp string `json:"topped_up"`
}

type balancePayload struct {
	Kind        string         `json:"kind"` // "balance"
	IsAvailable bool           `json:"is_available"`
	Balances    []balanceEntry `json:"balances"`
}

type quotaWindow struct {
	ID          string `json:"id"`
	UsedPercent string `json:"used_percent"`
	ResetAt     string `json:"reset_at,omitempty"`
}

// quotaExtraUsage is the optional money wallet bundled into a quota snapshot
// (Kimi's 加油包 / Extra Usage). Amounts are decimal currency-unit strings
// (cents converted exactly, no floats).
type quotaExtraUsage struct {
	Currency            string `json:"currency"`
	Balance             string `json:"balance"`
	Total               string `json:"total"`
	MonthlyUsed         string `json:"monthly_used"`
	MonthlyLimit        string `json:"monthly_limit"`
	MonthlyLimitEnabled bool   `json:"monthly_limit_enabled"`
}

type quotaPayload struct {
	Kind       string           `json:"kind"` // "quota"
	Windows    []quotaWindow    `json:"windows"`
	ExtraUsage *quotaExtraUsage `json:"extra_usage,omitempty"`
}

// normalizeDeepSeekBalance converts GET /user/balance into the balance
// payload. Amounts stay raw strings to avoid float precision loss.
func normalizeDeepSeekBalance(body []byte) (json.RawMessage, error) {
	var resp struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency        string `json:"currency"`
			TotalBalance    string `json:"total_balance"`
			GrantedBalance  string `json:"granted_balance"`
			ToppedUpBalance string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode deepseek balance: %w", err)
	}
	out := balancePayload{Kind: "balance", IsAvailable: resp.IsAvailable, Balances: make([]balanceEntry, 0, len(resp.BalanceInfos))}
	for _, b := range resp.BalanceInfos {
		out.Balances = append(out.Balances, balanceEntry{
			Currency: b.Currency,
			Total:    b.TotalBalance,
			Granted:  b.GrantedBalance,
			ToppedUp: b.ToppedUpBalance,
		})
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode balance payload: %w", err)
	}
	return payload, nil
}

// normalizeStepFunAccount converts GET /v1/accounts into the balance payload.
// The wire amounts are JSON numbers (unlike DeepSeek's strings); json.Number
// keeps the raw literal so no float precision is lost in the stored snapshot.
// 充值金额映射 topped_up，赠送金额映射 granted。is_available 厂商不给，按账户
// 语义推导：postpaid 先用后付视为可用，prepaid 看余额是否大于零。
func normalizeStepFunAccount(body []byte) (json.RawMessage, error) {
	var resp struct {
		Type                string      `json:"type"` // prepaid | postpaid
		Balance             json.Number `json:"balance"`
		TotalCashBalance    json.Number `json:"total_cash_balance"`
		TotalVoucherBalance json.Number `json:"total_voucher_balance"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode stepfun account: %w", err)
	}
	available := resp.Type == "postpaid"
	if bal, err := resp.Balance.Float64(); err == nil && bal > 0 {
		available = true
	}
	out := balancePayload{
		Kind:        "balance",
		IsAvailable: available,
		Balances: []balanceEntry{{
			Currency: "CNY",
			Total:    numberOrZero(resp.Balance),
			Granted:  numberOrZero(resp.TotalVoucherBalance),
			ToppedUp: numberOrZero(resp.TotalCashBalance),
		}},
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode balance payload: %w", err)
	}
	return payload, nil
}

// numberOrZero renders a wire amount literal, mapping an absent field to "0"
// so the UI never shows a bare currency symbol.
func numberOrZero(n json.Number) string {
	if n == "" {
		return "0"
	}
	return n.String()
}

// normalizeKimiCodingUsage converts GET /coding/v1/usages into the quota
// payload. 当前套餐已取消周额度，只保留 5 小时窗口（limits[] 的 300 分钟条目，
// 缺失时回退 usages.limit_5h）与月总额度池（usages.limit_month_total，旧版
// 响应回退 totalQuota 且无重置时间）；booster_wallet（加油包 / Extra Usage）
// 归一化到 extra_usage，包含余额、本月已用与月上限。窗口级解析保持容错：
// 某个窗口字段缺失/无法解析时跳过该窗口，而不是让整份快照失败。
func normalizeKimiCodingUsage(body []byte) (json.RawMessage, error) {
	var resp struct {
		Limits []struct {
			Window struct {
				Duration int    `json:"duration"`
				TimeUnit string `json:"timeUnit"`
			} `json:"window"`
			Detail *kimiUsageDetail `json:"detail"`
		} `json:"limits"`
		// usages 是按窗口的 used_ratio 比例池；用 RawMessage 按窗口单独解析，
		// 单个条目类型异常只跳过该窗口，不让整份快照失败。
		Usages     map[string]json.RawMessage `json:"usages"`
		TotalQuota *kimiUsageDetail           `json:"totalQuota"`
		// 官方 OAuth 通道返回 camelCase boosterWallet，API Key 通道返回 snake_case。
		BoosterWallet      json.RawMessage `json:"booster_wallet"`
		BoosterWalletCamel json.RawMessage `json:"boosterWallet"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode kimi-coding usages: %w", err)
	}
	out := quotaPayload{Kind: "quota", Windows: make([]quotaWindow, 0, 2)}
	// 5-hour window: the 300-minute entry of limits[] (fall back to the first
	// entry if the duration metadata is absent/changed).
	var fiveHour *kimiUsageDetail
	for i := range resp.Limits {
		if resp.Limits[i].Detail == nil {
			continue
		}
		if fiveHour == nil {
			fiveHour = resp.Limits[i].Detail
		}
		if resp.Limits[i].Window.Duration == 300 && resp.Limits[i].Window.TimeUnit == "TIME_UNIT_MINUTE" {
			fiveHour = resp.Limits[i].Detail
			break
		}
	}
	if w, ok := fiveHour.window("five_hour"); ok {
		out.Windows = append(out.Windows, w)
	} else if w, ok := kimiRatioWindow(resp.Usages["limit_5h"], "five_hour"); ok {
		out.Windows = append(out.Windows, w)
	}
	// 月总额度池：新响应在 usages.limit_month_total（used_ratio + reset_time），
	// 旧响应在 totalQuota（没有重置时间）。
	if w, ok := kimiRatioWindow(resp.Usages["limit_month_total"], "monthly"); ok {
		out.Windows = append(out.Windows, w)
	} else if w, ok := resp.TotalQuota.window("monthly"); ok {
		w.ResetAt = ""
		out.Windows = append(out.Windows, w)
	}
	walletRaw := resp.BoosterWallet
	if len(bytes.TrimSpace(walletRaw)) == 0 || string(bytes.TrimSpace(walletRaw)) == "null" {
		walletRaw = resp.BoosterWalletCamel
	}
	out.ExtraUsage = parseKimiBoosterWallet(walletRaw)
	payload, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode quota payload: %w", err)
	}
	return payload, nil
}

// kimiRatioWindow parses one ratio-pool entry from the usages map. Only
// limit_5h / limit_month_total are read: 周额度已随新套餐取消（limit_7d 忽略），
// limit_month_code 只是月池里的代码份额，不是独立额度。
func kimiRatioWindow(raw json.RawMessage, id string) (quotaWindow, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return quotaWindow{}, false
	}
	var r struct {
		UsedRatio flexScalar `json:"used_ratio"` // 0–1，字符串或数字
		ResetTime string     `json:"reset_time"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return quotaWindow{}, false
	}
	ratio, ok := r.UsedRatio.float()
	if !ok {
		return quotaWindow{}, false
	}
	return quotaWindow{
		ID:          id,
		UsedPercent: formatPercent1(ratio * 100),
		ResetAt:     r.ResetTime,
	}, true
}

// kimiUsageDetail mirrors the vendor's {limit, used, remaining, resetTime}
// shape; all numbers are strings in the wire format.
type kimiUsageDetail struct {
	Limit     string `json:"limit"`
	Used      string `json:"used"`
	Remaining string `json:"remaining"`
	ResetTime string `json:"resetTime"`
}

// window builds a normalized quota window from a vendor detail. used 缺失时用
// limit - remaining 反推（当前 5h 窗口的响应只带 limit/remaining）；两者都没有
// 或 limit 非正数时返回 false。
func (d *kimiUsageDetail) window(id string) (quotaWindow, bool) {
	if d == nil {
		return quotaWindow{}, false
	}
	limit, err := strconv.ParseFloat(strings.TrimSpace(d.Limit), 64)
	if err != nil || limit <= 0 {
		return quotaWindow{}, false
	}
	var used float64
	usedRaw := strings.TrimSpace(d.Used)
	remainRaw := strings.TrimSpace(d.Remaining)
	switch {
	case usedRaw != "":
		used, err = strconv.ParseFloat(usedRaw, 64)
		if err != nil {
			return quotaWindow{}, false
		}
	case remainRaw != "":
		remaining, err := strconv.ParseFloat(remainRaw, 64)
		if err != nil {
			return quotaWindow{}, false
		}
		used = limit - remaining
	default:
		return quotaWindow{}, false
	}
	return quotaWindow{
		ID:          id,
		UsedPercent: formatPercent1(used / limit * 100),
		ResetAt:     d.ResetTime,
	}, true
}

// kimiBoosterWallet mirrors booster_wallet / boosterWallet. The outer keys
// differ by channel (snake_case for API keys, camelCase for OAuth), and inner
// keys are camelCase in both known shapes; snake_case inner aliases are
// accepted defensively.
type kimiBoosterWallet struct {
	Balance *struct {
		Type            string     `json:"type"`
		Amount          flexScalar `json:"amount"`
		AmountLeft      flexScalar `json:"amountLeft"`
		AmountLeftSnake flexScalar `json:"amount_left"`
	} `json:"balance"`
	MonthlyChargeLimitEnabled      bool       `json:"monthlyChargeLimitEnabled"`
	MonthlyChargeLimitEnabledSnake bool       `json:"monthly_charge_limit_enabled"`
	MonthlyChargeLimit             *kimiMoney `json:"monthlyChargeLimit"`
	MonthlyChargeLimitSnake        *kimiMoney `json:"monthly_charge_limit"`
	MonthlyUsed                    *kimiMoney `json:"monthlyUsed"`
	MonthlyUsedSnake               *kimiMoney `json:"monthly_used"`
}

type kimiMoney struct {
	Currency          string     `json:"currency"`
	PriceInCents      flexScalar `json:"priceInCents"`
	PriceInCentsSnake flexScalar `json:"price_in_cents"`
}

// parseKimiBoosterWallet normalizes the Extra Usage (加油包) wallet. nil cases
// follow the official client: missing balance, non-BOOSTER balance, or a
// non-positive amount means there is no wallet to show. A missing amountLeft
// means the booster is used up (balance 0.00), not that the wallet is absent.
func parseKimiBoosterWallet(raw json.RawMessage) *quotaExtraUsage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var w kimiBoosterWallet
	if err := json.Unmarshal(raw, &w); err != nil || w.Balance == nil || w.Balance.Type != "BOOSTER" {
		return nil
	}
	totalCents, ok := kimiFixedPointCents(w.Balance.Amount)
	if !ok || totalCents <= 0 {
		return nil
	}
	leftRaw := w.Balance.AmountLeft
	if leftRaw == "" {
		leftRaw = w.Balance.AmountLeftSnake
	}
	balanceCents, _ := kimiFixedPointCents(leftRaw)
	limit, used := w.MonthlyChargeLimit, w.MonthlyUsed
	if limit == nil {
		limit = w.MonthlyChargeLimitSnake
	}
	if used == nil {
		used = w.MonthlyUsedSnake
	}
	currency := ""
	if limit != nil {
		currency = limit.Currency
	}
	if currency == "" && used != nil {
		currency = used.Currency
	}
	if currency == "" {
		currency = "USD"
	}
	return &quotaExtraUsage{
		Currency:            currency,
		Balance:             centsToDecimal(balanceCents),
		Total:               centsToDecimal(totalCents),
		MonthlyUsed:         centsToDecimal(kimiMoneyCents(used)),
		MonthlyLimit:        centsToDecimal(kimiMoneyCents(limit)),
		MonthlyLimitEnabled: w.MonthlyChargeLimitEnabled || w.MonthlyChargeLimitEnabledSnake,
	}
}

func kimiMoneyCents(m *kimiMoney) int64 {
	if m == nil {
		return 0
	}
	raw := m.PriceInCents
	if raw == "" {
		raw = m.PriceInCentsSnake
	}
	v, ok := raw.int64()
	if !ok || v < 0 {
		return 0
	}
	return v
}

// kimiFixedPointCents converts the wallet's fixed-point amount (cents×1e6,
// string or number) to integer cents, mirroring the official client: round to
// the nearest cent, floor any positive sub-cent remainder to 1 cent.
func kimiFixedPointCents(raw flexScalar) (int64, bool) {
	v, ok := raw.int64()
	if !ok {
		return 0, false
	}
	if v <= 0 {
		return 0, true
	}
	cents := (v + kimiFixedPointCentsUnit/2) / kimiFixedPointCentsUnit
	if cents == 0 {
		cents = 1
	}
	return cents, true
}

const kimiFixedPointCentsUnit = 1_000_000

// centsToDecimal renders integer cents as a two-decimal currency amount
// without floats (17500 → "175.00").
func centsToDecimal(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

// flexScalar decodes a JSON string or number as its literal text. Vendor APIs
// mix both representations for the same field across endpoints/regions.
type flexScalar string

func (f *flexScalar) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexScalar(s)
		return nil
	}
	*f = flexScalar(string(b))
	return nil
}

func (f flexScalar) float() (float64, bool) {
	s := strings.TrimSpace(string(f))
	s = strings.TrimSuffix(s, "%")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (f flexScalar) int64() (int64, bool) {
	s := strings.TrimSpace(string(f))
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v, true
	}
	if v, ok := f.float(); ok {
		return int64(v), true
	}
	return 0, false
}

// formatPercent1 renders a used percentage with one decimal (matching the
// existing quota window format).
func formatPercent1(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// --- MiniMax ---

// normalizeMiniMaxRemains converts the MiniMax subscription quota response
// (both /backend/account/token_plan/remains_percent and /v1/token_plan/remains,
// including legacy remaining-count responses) into the quota payload. Only a
// single quota pool is shown: the "general" entry when present, otherwise the
// first entry that yields a usable window. Status 3 (no limit / not included)
// windows are omitted; windows with no usable data are skipped.
func normalizeMiniMaxRemains(body []byte) (json.RawMessage, error) {
	var resp struct {
		BaseResp *struct {
			StatusCode flexScalar `json:"status_code"`
			StatusMsg  string     `json:"status_msg"`
		} `json:"base_resp"`
		ModelRemains []miniMaxModelRemains `json:"model_remains"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode minimax remains: %w", err)
	}
	if resp.BaseResp != nil {
		if code, ok := resp.BaseResp.StatusCode.int64(); ok && code != 0 {
			return nil, fmt.Errorf("minimax api error %d: %s", code, resp.BaseResp.StatusMsg)
		}
	}
	windowsFor := func(m miniMaxModelRemains) []quotaWindow {
		windows := make([]quotaWindow, 0, 2)
		if p, ok := miniMaxUsedPercent(m.IntervalUsedPercent, m.IntervalTotalPercent, m.IntervalRemainingPercent, m.IntervalStatus, m.IntervalTotalCount, m.IntervalUsageCount); ok {
			windows = append(windows, quotaWindow{ID: "five_hour", UsedPercent: p, ResetAt: miniMaxResetAt(m.IntervalEndTime)})
		}
		if p, ok := miniMaxUsedPercent(m.WeeklyUsedPercent, m.WeeklyTotalPercent, m.WeeklyRemainingPercent, m.WeeklyStatus, m.WeeklyTotalCount, m.WeeklyUsageCount); ok {
			windows = append(windows, quotaWindow{ID: "weekly", UsedPercent: p, ResetAt: miniMaxResetAt(m.WeeklyEndTime)})
		}
		return windows
	}
	var windows []quotaWindow
	for _, m := range resp.ModelRemains {
		if m.ModelName == "general" {
			if ws := windowsFor(m); len(ws) > 0 {
				windows = ws
				break
			}
		}
	}
	if len(windows) == 0 {
		for _, m := range resp.ModelRemains {
			if ws := windowsFor(m); len(ws) > 0 {
				windows = ws
				break
			}
		}
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("minimax remains: no usable quota windows")
	}
	out := quotaPayload{Kind: "quota", Windows: windows}
	payload, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode quota payload: %w", err)
	}
	return payload, nil
}

type miniMaxModelRemains struct {
	ModelName string `json:"model_name"`

	IntervalUsedPercent      flexScalar `json:"current_interval_used_percent"`
	IntervalTotalPercent     flexScalar `json:"current_interval_total_percent"`
	IntervalRemainingPercent flexScalar `json:"current_interval_remaining_percent"`
	IntervalStatus           flexScalar `json:"current_interval_status"`
	IntervalEndTime          flexScalar `json:"end_time"`
	IntervalTotalCount       flexScalar `json:"current_interval_total_count"`
	IntervalUsageCount       flexScalar `json:"current_interval_usage_count"`

	WeeklyUsedPercent      flexScalar `json:"current_weekly_used_percent"`
	WeeklyTotalPercent     flexScalar `json:"current_weekly_total_percent"`
	WeeklyRemainingPercent flexScalar `json:"current_weekly_remaining_percent"`
	WeeklyStatus           flexScalar `json:"current_weekly_status"`
	WeeklyEndTime          flexScalar `json:"weekly_end_time"`
	WeeklyTotalCount       flexScalar `json:"current_weekly_total_count"`
	WeeklyUsageCount       flexScalar `json:"current_weekly_usage_count"`
}

// miniMaxUsedPercent resolves one window's used percentage from the shapes
// the vendor returns:
//   - used/total percent ("8%" / "100%") — remains_percent;
//   - remaining percent (0–100) — token_plan/remains (used = 100 − remaining);
//   - legacy remaining counts — current_*_usage_count is the quota LEFT, not
//     used, so used = (total − remaining) / total.
//
// Status 3 means "no limit / not included" and omits the window; status 2
// (exhausted) without numbers reports 100%.
func miniMaxUsedPercent(usedRaw, totalRaw, remainingRaw, statusRaw, totalCountRaw, usageCountRaw flexScalar) (string, bool) {
	if st, ok := statusRaw.int64(); ok && st == 3 {
		return "", false
	}
	if used, ok := usedRaw.float(); ok {
		total := 100.0
		if t, ok := totalRaw.float(); ok {
			// total 显式为 0% 表示该窗口没有额度（如 Scale 档无 5h 窗口），不输出
			if t <= 0 {
				return "", false
			}
			total = t
		}
		return formatPercent1(used / total * 100), true
	}
	if remaining, ok := remainingRaw.float(); ok {
		return formatPercent1(100 - remaining), true
	}
	total, okTotal := totalCountRaw.float()
	remaining, okRemaining := usageCountRaw.float()
	if okTotal && okRemaining && total > 0 {
		remaining = math.Min(math.Max(remaining, 0), total)
		return formatPercent1((total - remaining) / total * 100), true
	}
	if st, ok := statusRaw.int64(); ok && st == 2 {
		return "100.0", true
	}
	return "", false
}

// miniMaxResetAt converts an epoch-millisecond reset timestamp to RFC3339.
// Some older responses use seconds; values below 1e11 are treated as seconds.
func miniMaxResetAt(raw flexScalar) string {
	v, ok := raw.int64()
	if !ok || v <= 0 {
		return ""
	}
	if v < 1e11 {
		v *= 1000
	}
	return time.UnixMilli(v).UTC().Format(time.RFC3339)
}
