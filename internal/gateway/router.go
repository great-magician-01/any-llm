package gateway

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

type Gateway struct {
	db       *sql.DB
	writer   *db.Writer
	client   *upstream.Client
	sessions *SessionStore
	conc     *concManager
	fail     *failureCache
	keys     *keyCooldown
	rpm      *rpmLimiter

	// retryDelays 是候选级退避序列；测试可替换为零值切片以免真实等待。
	retryDelays []time.Duration
}

func New(sqlDB *sql.DB, writer *db.Writer, client *upstream.Client) *Gateway {
	return &Gateway{
		db: sqlDB, writer: writer, client: client,
		sessions: NewSessionStore(sqlDB, writer, sessionTTL),
		conc:     newConcManager(), fail: newFailureCache(), keys: newKeyCooldown(), rpm: newRPMLimiter(),
		retryDelays: append([]time.Duration(nil), defaultRetryDelays[:]...),
	}
}

// RuntimeMetrics 给管理端提供当前进程的并发占用与候选冷却快照。now 由调用方
// 传入，让历史聚合和冷却剩余时间共用同一个观察时刻。
func (g *Gateway) RuntimeMetrics(now time.Time) store.RuntimeMetrics {
	return store.RuntimeMetrics{Upstreams: g.conc.snapshot(), Cooldowns: g.fail.snapshot(now)}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/v1/models" && r.Method == "GET":
		g.handleModels(w, r)
	case r.URL.Path == "/v1/chat/completions" && r.Method == "POST":
		g.handleCompletion(w, r, "openai")
	case r.URL.Path == "/v1/messages" && r.Method == "POST":
		g.handleCompletion(w, r, "anthropic")
	case r.URL.Path == "/v1/responses" && r.Method == "POST":
		g.handleCompletion(w, r, "responses")
	default:
		http.NotFound(w, r)
	}
}

// authenticate 校验 ext key（Authorization: Bearer 或 x-api-key）并异步刷新
// last_used_at；校验失败时按 inFormat 写出 401 并返回 nil。错误响应的格式随
// 调用端点（/v1/models 按 openai 出）。
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request, inFormat string) *store.ExtKey {
	extKey := extractKey(r)
	if extKey == "" {
		WriteError(w, 401, inFormat, "missing API key", "authentication_error")
		return nil
	}
	if !store.IsValidKeyFormat(extKey) {
		WriteError(w, 401, inFormat, "invalid API key format", "authentication_error")
		return nil
	}
	k, err := store.CachedExtKey(g.db, extKey)
	if err != nil || !k.Enabled {
		WriteError(w, 401, inFormat, "invalid API key", "authentication_error")
		return nil
	}
	if g.writer != nil {
		g.writer.DoAsync(func(d *sql.DB) error { return store.TouchExtKey(d, k.ID) })
	} else {
		if err := store.TouchExtKey(g.db, k.ID); err != nil {
			logger.Warn("gateway: touch ext key failed", "key_id", k.ID, "err", err)
		}
	}
	return k
}

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	// /v1/models 与完成端点同级，同样强制 ext key 鉴权；受限 key 只看到
	// 白名单内的模型（直连名与别名）。
	k := g.authenticate(w, r, "openai")
	if k == nil {
		return
	}
	if g.writeRPMError(w, "openai", k) {
		return
	}

	upstreams, err := store.ListUpstreams(g.db, nil)
	if err != nil {
		WriteError(w, 500, "openai", "failed to list upstreams", "internal_error")
		return
	}
	type modelObj struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
	}
	// data 必须是非 nil 空切片：一个可见模型都没有（key 的白名单全不匹配，
	// 或所有上游都被禁用/过期跳过）时，nil 切片会编码成 "data":null，
	// 遍历列表的 OpenAI 客户端在 null 上直接报错。
	data := make([]modelObj, 0)
	now := time.Now()
	// 已过有效期的上游与禁用同样不对外暴露（行保留，续期即恢复）
	expiredByID := make(map[int64]bool, len(upstreams))
	for _, u := range upstreams {
		if u.Expired(now) {
			expiredByID[u.ID] = true
		}
		if !u.Enabled || expiredByID[u.ID] {
			continue
		}
		models, err := store.ListModels(g.db, u.ID)
		if err != nil {
			logger.Warn("gateway: list models failed, skipping upstream", "upstream", u.Name, "upstream_id", u.ID, "err", err)
			continue
		}
		for _, m := range models {
			id := u.Name + "/" + m.ModelName
			if !k.AllowsModel(id) {
				continue
			}
			data = append(data, modelObj{
				ID:      id,
				Object:  "model",
				Created: u.CreatedAt.Unix(),
			})
		}
	}
	// 固定对外模型（别名）：以别名本身作为模型 id，客户端可发现并直接请求。
	aliases, err := store.ListAliases(g.db)
	if err != nil {
		logger.Warn("gateway: list aliases failed, skipping", "err", err)
	} else {
		for _, a := range aliases {
			hasUsable := false
			for _, b := range a.Bindings {
				// 只算当前生效配置（active_profile）的绑定：其它配置的绑定
				// 此刻不会被网关解析，不能据此把别名列为可用。
				if b.Profile != a.ActiveProfile {
					continue
				}
				// 绑定指向的上游仍活跃、启用且未过期
				if b.UpstreamName != "" && b.UpstreamEnabled && !expiredByID[b.UpstreamID] {
					hasUsable = true
					break
				}
			}
			if !hasUsable || !k.AllowsModel(a.Name) {
				continue
			}
			data = append(data, modelObj{
				ID:      a.Name,
				Object:  "model",
				Created: a.CreatedAt.Unix(),
			})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data}); err != nil {
		logger.Warn("gateway: encode models response failed", "err", err)
	}
}

func (g *Gateway) handleCompletion(w http.ResponseWriter, r *http.Request, inFormat string) {
	k := g.authenticate(w, r, inFormat)
	if k == nil {
		return
	}
	// RPM 限速在鉴权之后、读体/解析/派发之前：被拒的请求不打上游、不记
	// usage，也不消耗任何上游并发槽。
	if g.writeRPMError(w, inFormat, k) {
		return
	}

	body, err := readBody(r)
	if err != nil {
		WriteError(w, 400, inFormat, "failed to read request body", "invalid_request_error")
		return
	}

	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteError(w, 400, inFormat, "invalid JSON body", "invalid_request_error")
		return
	}

	// 按 key 的模型白名单：条目为对外模型名（别名或 upstream/model，与
	// /v1/models 列出的 id 一致），空 = 不限；仅精确匹配。缺 model 字段的
	// 畸形请求留给后续 400，不在这里误报 403。
	if probe.Model != "" && !k.AllowsModel(probe.Model) {
		logger.Info("gateway: model not allowed for key",
			"key_id", k.ID, "key_label", k.Label, "model", probe.Model)
		WriteError(w, 403, inFormat, "model '"+probe.Model+"' is not allowed for this API key", "permission_error")
		return
	}

	// 固定对外模型（别名）：对整个 model 字符串精确匹配，命中后按绑定优先级
	// 得到候选链，dispatch 内逐候选尝试并自动故障转移。别名优先于
	// 'name/model' 直连拆分（管理员显式配置即可遮蔽直连路由）。
	// now 一次取定：同一请求内别名解析与直连路由的到期口径一致。
	now := time.Now()
	found, targets, err := store.CachedAliasTargets(g.db, probe.Model, now)
	if err != nil {
		logger.Error("gateway: resolve model alias DB error", "model", probe.Model, "err", err)
		WriteError(w, 500, inFormat, "failed to resolve model alias: "+err.Error(), "internal_error")
		return
	}
	if found {
		if len(targets) == 0 {
			WriteError(w, 404, inFormat, "model alias '"+probe.Model+"' has no available bindings", "not_found_error")
			return
		}
		if g.writeLimitError(w, inFormat, k, "", g.checkKeyLimits(k)) {
			return
		}
		// 上游限额在 dispatch（流式会先 flush 200 头部）之前过滤：超限的候选
		// 直接跳过；全部超限则 429。
		usable := make([]store.AliasTarget, 0, len(targets))
		var firstLimit *limitError
		for i := range targets {
			err := g.checkUpstreamLimits(targets[i].Upstream)
			if err == nil {
				usable = append(usable, targets[i])
				continue
			}
			if le, ok := err.(*limitError); ok {
				logger.Info("alias candidate skipped: token limit exceeded",
					"alias", probe.Model, "key_id", k.ID,
					"upstream", targets[i].Upstream.Name, "scope", le.scope,
					"used", le.used, "limit", le.limit,
				)
				if firstLimit == nil {
					firstLimit = le
				}
				continue
			}
			g.writeLimitError(w, inFormat, k, targets[i].Upstream.Name, err)
			return
		}
		if len(usable) == 0 {
			WriteError(w, 429, inFormat, firstLimit.message, "rate_limit_error")
			return
		}
		g.dispatch(w, r, inFormat, k, usable, body)
		return
	}

	name, realModel, ok := splitModel(probe.Model)
	if !ok {
		WriteError(w, 400, inFormat, "model must be in 'name/model' format or match a configured alias", "invalid_request_error")
		return
	}

	u, err := store.CachedUpstreamByName(g.db, name)
	if err != nil {
		WriteError(w, 404, inFormat, "upstream '"+name+"' not found", "not_found_error")
		return
	}
	if !u.Enabled {
		WriteError(w, 404, inFormat, "upstream '"+name+"' is disabled", "not_found_error")
		return
	}
	// 与禁用分开报：管理员主动关掉的上游，「已禁用」比「已过期」更可操作
	// （后者该去续期）。改有效期即可恢复，无需重新点启用。
	if u.Expired(now) {
		WriteError(w, 404, inFormat, "upstream '"+name+"' is expired", "not_found_error")
		return
	}

	if g.writeLimitError(w, inFormat, k, u.Name, g.checkKeyLimits(k)) {
		return
	}
	if g.writeLimitError(w, inFormat, k, u.Name, g.checkUpstreamLimits(u)) {
		return
	}

	g.dispatch(w, r, inFormat, k, []store.AliasTarget{{Upstream: u, ModelName: realModel}}, body)
}

// limitError indicates an ext key or upstream has exceeded its daily or
// monthly token quota. Callers should map it to HTTP 429.
type limitError struct {
	scope   string // "ext_key_daily" | "ext_key_monthly" | "upstream_daily" | "upstream_monthly"
	used    int
	limit   int
	message string
}

func (e *limitError) Error() string { return e.message }

// writeLimitError 把限额检查错误写成 HTTP 响应；err 为 nil 时返回 false。
// 超限返回 429 并记日志，DB 错误返回 500。upstreamName 仅用于日志（key 级
// 限额没有对应上游时可传空串）。
func (g *Gateway) writeLimitError(w http.ResponseWriter, inFormat string, k *store.ExtKey, upstreamName string, err error) bool {
	if err == nil {
		return false
	}
	if le, ok := err.(*limitError); ok {
		WriteError(w, 429, inFormat, le.message, "rate_limit_error")
		logger.Info("token limit exceeded",
			"key_id", k.ID, "key_label", k.Label,
			"upstream", upstreamName, "scope", le.scope,
			"used", le.used, "limit", le.limit,
		)
		return true
	}
	logger.Error("gateway: check token limits DB error", "key_id", k.ID, "upstream", upstreamName, "err", err)
	WriteError(w, 500, inFormat, "failed to check token limits: "+err.Error(), "internal_error")
	return true
}

// writeRPMError 按 key 的每分钟请求数上限判定：放行返回 false；超限写 429
// 并返回 true。0 = 不限（limiter 内部短路）。鉴权通过的每个 /v1 请求都计数
// （/v1/models 与完成端点同口径）。
func (g *Gateway) writeRPMError(w http.ResponseWriter, inFormat string, k *store.ExtKey) bool {
	if g.rpm.allow(k, time.Now()) {
		return false
	}
	logger.Info("rpm limit exceeded", "key_id", k.ID, "key_label", k.Label, "rpm_limit", k.RPMLimit)
	WriteError(w, 429, inFormat, "requests per minute limit exceeded for API key", "rate_limit_error")
	return true
}

// checkTokenLimits verifies the ext key or upstream quota owner is within its
// daily and monthly token quotas. Exactly one of keyID/upstreamID is non-nil;
// scope ("ext_key" | "upstream") and subject ("API key" | "upstream") name the
// owner in the limitError. A limit of 0 means unbounded. Returns a *limitError
// when exceeded, or a wrapped error on DB failure.
func (g *Gateway) checkTokenLimits(keyID, upstreamID *int64, daily, monthly int, scope, subject string) error {
	dayStart, dayEnd, monthStart, monthEnd := store.TokenWindows(time.Now())

	if daily > 0 {
		used, err := store.SumTokens(g.db, keyID, upstreamID, dayStart, dayEnd)
		if err != nil {
			return err
		}
		if used >= daily {
			return &limitError{scope: scope + "_daily", used: used, limit: daily,
				message: "daily token limit exceeded for " + subject}
		}
	}
	if monthly > 0 {
		used, err := store.SumTokens(g.db, keyID, upstreamID, monthStart, monthEnd)
		if err != nil {
			return err
		}
		if used >= monthly {
			return &limitError{scope: scope + "_monthly", used: used, limit: monthly,
				message: "monthly token limit exceeded for " + subject}
		}
	}
	return nil
}

// checkKeyLimits / checkUpstreamLimits 是 checkTokenLimits 的两个口径封装，
// 保留调用点可读性（谁被检查一眼可见）。
func (g *Gateway) checkKeyLimits(k *store.ExtKey) error {
	return g.checkTokenLimits(&k.ID, nil, k.DailyTokenLimit, k.MonthlyTokenLimit, "ext_key", "API key")
}

func (g *Gateway) checkUpstreamLimits(u *store.Upstream) error {
	return g.checkTokenLimits(nil, &u.ID, u.DailyTokenLimit, u.MonthlyTokenLimit, "upstream", "upstream")
}

// checkUpstreamKeyLimits 检查单把上游 key 的日/月 token 限额（按 usage_records
// .upstream_key_id 聚合）。超过返回 *limitError——调用方在派发时跳过这把 key 换
// 下一把，全部 key 超限才回 429；0 = 不限直接通过。
func (g *Gateway) checkUpstreamKeyLimits(k *store.UpstreamKey) error {
	if k.ID <= 0 || (k.DailyTokenLimit <= 0 && k.MonthlyTokenLimit <= 0) {
		return nil
	}
	dayStart, dayEnd, monthStart, monthEnd := store.TokenWindows(time.Now())
	if k.DailyTokenLimit > 0 {
		used, err := store.SumKeyTokens(g.db, k.ID, dayStart, dayEnd)
		if err != nil {
			return err
		}
		if used >= k.DailyTokenLimit {
			return &limitError{scope: "upstream_key_daily", used: used, limit: k.DailyTokenLimit,
				message: "daily token limit exceeded for upstream API key"}
		}
	}
	if k.MonthlyTokenLimit > 0 {
		used, err := store.SumKeyTokens(g.db, k.ID, monthStart, monthEnd)
		if err != nil {
			return err
		}
		if used >= k.MonthlyTokenLimit {
			return &limitError{scope: "upstream_key_monthly", used: used, limit: k.MonthlyTokenLimit,
				message: "monthly token limit exceeded for upstream API key"}
		}
	}
	return nil
}

func extractKey(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	if key := r.Header.Get("x-api-key"); key != "" {
		return key
	}
	return ""
}

func splitModel(m string) (name, model string, ok bool) {
	idx := strings.Index(m, "/")
	if idx <= 0 || idx >= len(m)-1 {
		return "", "", false
	}
	return m[:idx], m[idx+1:], true
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}
