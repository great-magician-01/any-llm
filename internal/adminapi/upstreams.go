package adminapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

// upstreamKeyReq 管理端创建/更新上游时提交的单把 key。ID > 0 表示更新现有 key
// （api_key 为空或回传掩码占位符时沿用库存真 key）；ID 缺省表示新增（api_key
// 必填）。Enabled 缺省：新增默认启用、更新沿用库存值。
type upstreamKeyReq struct {
	ID                int64  `json:"id"`
	APIKey            string `json:"api_key"`
	Enabled           *bool  `json:"enabled"`
	DailyTokenLimit   int    `json:"daily_token_limit"`
	MonthlyTokenLimit int    `json:"monthly_token_limit"`
}

// buildUpstreamKeys 把请求里的 keys 数组合并成目标列表。existing 为更新时库中
// 现有 key（含真实密钥）。省略的现有 key 不在这里处理——store.syncUpstreamKeys
// 会把未出现在结果里的旧行软删（数组即完整列表）。
func buildUpstreamKeys(existing []store.UpstreamKey, req []upstreamKeyReq) ([]store.UpstreamKey, error) {
	byID := make(map[int64]store.UpstreamKey, len(existing))
	for _, k := range existing {
		byID[k.ID] = k
	}
	seenID := make(map[int64]bool, len(req))
	out := make([]store.UpstreamKey, 0, len(req))
	for i, r := range req {
		if r.DailyTokenLimit < 0 {
			return nil, fmt.Errorf("keys[%d]: daily_token_limit must be >= 0", i)
		}
		if r.MonthlyTokenLimit < 0 {
			return nil, fmt.Errorf("keys[%d]: monthly_token_limit must be >= 0", i)
		}
		k := store.UpstreamKey{DailyTokenLimit: r.DailyTokenLimit, MonthlyTokenLimit: r.MonthlyTokenLimit}
		if r.ID > 0 {
			ex, ok := byID[r.ID]
			if !ok {
				return nil, fmt.Errorf("keys[%d]: key id %d not found on this upstream", i, r.ID)
			}
			if seenID[r.ID] {
				return nil, fmt.Errorf("keys[%d]: duplicate key id %d", i, r.ID)
			}
			seenID[r.ID] = true
			k.ID = ex.ID
			k.UpstreamID = ex.UpstreamID
			k.APIKey = ex.APIKey
			// 与旧版单 key 更新同款约定：空值/掩码占位符 = 不修改库存密钥。
			if strings.TrimSpace(r.APIKey) != "" && !isMaskedKey(r.APIKey) {
				k.APIKey = r.APIKey
			}
			k.Enabled = ex.Enabled
			if r.Enabled != nil {
				k.Enabled = *r.Enabled
			}
		} else {
			if strings.TrimSpace(r.APIKey) == "" || isMaskedKey(r.APIKey) {
				return nil, fmt.Errorf("keys[%d]: api_key is required for a new key", i)
			}
			k.APIKey = r.APIKey
			k.Enabled = true
			if r.Enabled != nil {
				k.Enabled = *r.Enabled
			}
		}
		out = append(out, k)
	}
	if err := store.ValidateUpstreamKeys(out); err != nil {
		return nil, err
	}
	return out, nil
}

// maskUpstream 把上游及其全部 key 的密钥替换为掩码占位符（读响应唯一出口）。
func maskUpstream(u *store.Upstream) {
	u.APIKey = mask(u.APIKey)
	for i := range u.Keys {
		u.Keys[i].APIKey = mask(u.Keys[i].APIKey)
	}
}

func (a *API) listUpstreams(w http.ResponseWriter, r *http.Request) {
	// ?status=enabled|disabled|all：缺省 all（Dashboard/Keys/Aliases 等页面
	// 依赖全量口径，不能动）；上游管理页默认显式传 enabled。未知值同样按全量
	// 返回：该参数引入前任何 status= 都被忽略并返回全量，硬 400 会打破存量的
	// 书签/探针/集成调用。
	var enabled *bool
	if s := r.URL.Query().Get("status"); s == "enabled" || s == "disabled" {
		v := s == "enabled"
		enabled = &v
	}
	list, err := store.ListUpstreams(a.db, enabled)
	if err != nil {
		logger.Error("admin: list upstreams failed", "err", err)
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	for i := range list {
		maskUpstream(&list[i])
	}
	writeJSON(w, 200, map[string]any{"data": list})
}

func (a *API) createUpstream(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Format  string `json:"format"`
		Remark  string `json:"remark"`
		// 上游标记（官方/中转）：缺省按默认官方，与 enabled 一样有库级默认值。
		Tag             string  `json:"tag"`
		Enabled         *bool   `json:"enabled"`
		ExpiresAt       optTime `json:"expires_at"`
		DailyTokenLimit int     `json:"daily_token_limit"`
		// 附加格式端点（选填）：其余格式的原生入口，网关按入站 endpoint 命中
		// 后原生直通。缺席 = 单格式上游。
		ExtraEndpoints    []store.UpstreamEndpoint `json:"extra_endpoints"`
		MonthlyTokenLimit int                      `json:"monthly_token_limit"`
		MaxConcurrent     *int                     `json:"max_concurrent"`
		// Keys 多 key 列表（选填）。给出时以其为准（空数组 = 不配 key）；
		// 缺省回落到旧版单 key 字段 api_key。
		Keys        *[]upstreamKeyReq `json:"keys"`
		FetchModels bool              `json:"fetch_models"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		logger.Warn("admin: create upstream invalid JSON", "err", err)
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	// 名称必填（配置导入同口径）：历史上 DB 唯一索引还顺带挡住了第二个空名行，
	// 唯一性下放到应用层后这个副作用没了，空名校验必须自己站出来——空名上游
	// 在网关上永远不可路由（name/model 拆不出名字），只会在列表里攒垃圾行。
	// 裁剪与导入侧对齐（validateImport）：空白名按必填拒绝，带空白的合法名
	// 落库前去掉首尾空白，否则 "foo" 与 "foo " 会在库里共存而它们的导出文件
	// 不可导入（见 updateUpstream 同款注释）。
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		logger.Warn("admin: create upstream empty name")
		writeJSON(w, 400, map[string]any{"error": "name is required"})
		return
	}
	if !store.IsKnownFormat(req.Format) {
		logger.Warn("admin: create upstream invalid format", "format", req.Format)
		writeJSON(w, 400, map[string]any{"error": "format must be openai, anthropic or responses"})
		return
	}
	if err := store.ValidateExtraEndpoints(req.Format, req.ExtraEndpoints); err != nil {
		logger.Warn("admin: create upstream invalid extra_endpoints", "err", err)
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if req.DailyTokenLimit < 0 || req.MonthlyTokenLimit < 0 {
		logger.Warn("admin: create upstream negative token limit", "daily", req.DailyTokenLimit, "monthly", req.MonthlyTokenLimit)
		writeJSON(w, 400, map[string]any{"error": "token limits must be >= 0"})
		return
	}
	if req.MaxConcurrent != nil && *req.MaxConcurrent < 0 {
		writeJSON(w, 400, map[string]any{"error": "max_concurrent must be >= 0 (0 = unlimited)"})
		return
	}
	// 标记提前校验（与 format/extra_endpoints 的同款早 400）：空串归一成默认官方，
	// 非法值在这里就拒掉，而不是等 CreateUpstream 回一句裸 store error。
	tag, err := store.NormalizeTag(req.Tag)
	if err != nil {
		logger.Warn("admin: create upstream invalid tag", "tag", req.Tag, "err", err)
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	// 缺省给默认并发上限；显式 0 = 不限。
	maxConcurrent := store.DefaultMaxConcurrent
	if req.MaxConcurrent != nil {
		maxConcurrent = *req.MaxConcurrent
	}
	var keys []store.UpstreamKey
	apiKey := req.APIKey
	if req.Keys != nil {
		mergedKeys, err := buildUpstreamKeys(nil, *req.Keys)
		if err != nil {
			logger.Warn("admin: create upstream invalid keys", "err", err)
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		keys = mergedKeys
		apiKey = "" // 以 keys 为准：store 从列表第一把可用 key 计算主 key 镜像
	}
	u := &store.Upstream{Name: req.Name, BaseURL: req.BaseURL, APIKey: apiKey, Keys: keys, Format: req.Format, Remark: req.Remark,
		Tag:             tag,
		ExtraEndpoints:  req.ExtraEndpoints,
		DailyTokenLimit: req.DailyTokenLimit, MonthlyTokenLimit: req.MonthlyTokenLimit, MaxConcurrent: maxConcurrent}
	if req.ExpiresAt.set {
		u.ExpiresAt = req.ExpiresAt.value()
	}
	var id int64
	if err := a.writeSync(func(d *sql.DB) error {
		var e error
		// 显式 enabled=false：创建即禁用（缺省启用，与 DB 默认一致），供「预建禁用、
		// 配置好模型与别名后再上线」的流程。直接按目标状态 INSERT，而非先建启用行
		// 再补一条 UPDATE——禁用行不参与名称查重，同名预建因此可行（见
		// store.ErrUpstreamNameTaken），且客户端不会看到中间态。
		if req.Enabled != nil && !*req.Enabled {
			id, e = store.CreateUpstreamDisabled(d, u)
		} else {
			id, e = store.CreateUpstream(d, u)
		}
		return e
	}); err != nil {
		if errors.Is(err, store.ErrUpstreamNameTaken) {
			// 与 ext key label 同款：重名是客户端可修正的请求问题，友好 400 而非
			// 裸 store 错误。
			logger.Warn("admin: create upstream duplicate name", "name", req.Name)
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		logger.Error("admin: create upstream DB write failed", "name", req.Name, "err", err)
		writeSyncErr(w, 400, err)
		return
	}
	if req.FetchModels && a.client != nil {
		u.ID = id
		names, err := upstream.FetchModels(r.Context(), a.client.HTTP(), u)
		if err == nil {
			if err := a.writeSync(func(d *sql.DB) error { return store.ReplaceModels(d, id, names) }); err != nil {
				logger.Warn("admin: create upstream sync models failed", "name", req.Name, "id", id, "err", err)
			}
		} else {
			logger.Warn("admin: create upstream fetch models failed", "name", req.Name, "id", id, "err", err)
		}
	}
	// 读回完整行返回（created_at 等字段只有库里有）。读回失败（瞬时 DB 错误，
	// 或行被并发软删）不能吞：u 会是 nil，下一行 mask 直接 panic。行已建好，
	// 如实报 500，前端重拉列表即可看到。
	u, err = store.GetUpstreamByID(a.db, id)
	if err != nil {
		logger.Error("admin: reload created upstream failed", "id", id, "err", err)
		writeJSON(w, 500, map[string]any{"error": "upstream created but reload failed: " + err.Error()})
		return
	}
	maskUpstream(u)
	writeJSON(w, 200, u)
}

func (a *API) getUpstream(w http.ResponseWriter, r *http.Request, id int64) {
	u, err := store.GetUpstreamByID(a.db, id)
	if err != nil {
		logger.Warn("admin: get upstream not found", "id", id, "err", err)
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	maskUpstream(u)
	writeJSON(w, 200, u)
}

func (a *API) updateUpstream(w http.ResponseWriter, r *http.Request, id int64) {
	// 404 预检：行不存在直接拒。真正的合并以 writeSync 闭包里的重读为准（见下）。
	if _, err := store.GetUpstreamByID(a.db, id); err != nil {
		logger.Warn("admin: update upstream not found", "id", id, "err", err)
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	var req struct {
		Name    string `json:"name"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Format  string `json:"format"`
		// 指针区分「没给」与「给了空串」：只带 enabled 的 PATCH（如列表页开关）
		// 不得顺手清空备注；显式空串才是清空。
		Remark *string `json:"remark"`
		// 指针三态与 remark 同理：nil = 不动，显式空串 = 清回默认官方。
		Tag       *string `json:"tag"`
		Enabled   *bool   `json:"enabled"`
		ExpiresAt optTime `json:"expires_at"`
		// 指针三态同 remark：nil = 不动，显式空数组 = 清空附加端点。
		ExtraEndpoints    *[]store.UpstreamEndpoint `json:"extra_endpoints"`
		DailyTokenLimit   *int                      `json:"daily_token_limit"`
		MonthlyTokenLimit *int                      `json:"monthly_token_limit"`
		MaxConcurrent     *int                      `json:"max_concurrent"`
		// Keys 指针三态同 extra_endpoints：nil = 不动现有 key 列表（只带
		// enabled 的 PATCH 不得清空 key）；给出数组 = 以数组为完整目标列表
		// （空数组 = 清空全部 key；带 id 的条目更新现有 key、省略的旧 key 软删）。
		Keys *[]upstreamKeyReq `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		logger.Warn("admin: update upstream invalid JSON", "id", id, "err", err)
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	if req.DailyTokenLimit != nil && *req.DailyTokenLimit < 0 {
		writeJSON(w, 400, map[string]any{"error": "daily_token_limit must be >= 0"})
		return
	}
	if req.MonthlyTokenLimit != nil && *req.MonthlyTokenLimit < 0 {
		writeJSON(w, 400, map[string]any{"error": "monthly_token_limit must be >= 0"})
		return
	}
	if req.MaxConcurrent != nil && *req.MaxConcurrent < 0 {
		writeJSON(w, 400, map[string]any{"error": "max_concurrent must be >= 0 (0 = unlimited)"})
		return
	}
	if req.Format != "" && !store.IsKnownFormat(req.Format) {
		logger.Warn("admin: update upstream invalid format", "format", req.Format)
		writeJSON(w, 400, map[string]any{"error": "format must be openai, anthropic or responses"})
		return
	}
	// 读-改-写整个放进 writeSync 闭包：writer 串行化所有 DB 写，闭包里重读到的
	// 是上一次写提交后的最新行，合并 PATCH 与全量覆写之间不会有别的写插入。
	// 若在闭包外读好再写，一个并发写（完整保存/配置导入）会被这次写覆盖回旧值
	// ——开关切换这种只带 enabled 的 PATCH 会把别人刚存的 expires_at/api_key/限额
	// 全部抹回。
	var merged *store.Upstream
	if err := a.writeSync(func(d *sql.DB) error {
		u, e := store.GetUpstreamByID(d, id)
		if e != nil {
			return e // 预检之后又被并发软删：闭包外映射成 404（与预检同口径）
		}
		// 名称在写入前裁剪（配置导入同口径，见 validateImport）：不裁的话启用中的
		// "foo" 与 "foo " 会在库里共存（应用层查重按字符串精确比较），而它们的导出
		// 文件裁剪后构成「两个启用条目」的重名组被整体 400——导出文件不可导入。
		// 纯空白的名称视为「没给」，保留原值（与 req.Name != "" 的缺省语义一致）。
		if name := strings.TrimSpace(req.Name); name != "" {
			u.Name = name
		}
		if req.BaseURL != "" {
			u.BaseURL = req.BaseURL
		}
		if req.Keys != nil {
			// 多 key 列表全量替换（带 id 的沿用库存密钥：空值/掩码占位符 = 不改）。
			mergedKeys, e := buildUpstreamKeys(u.Keys, *req.Keys)
			if e != nil {
				return e
			}
			u.Keys = mergedKeys
		} else if req.APIKey != "" && !isMaskedKey(req.APIKey) {
			// 旧版单 key 更新（空值/掩码占位符 = 不改，与上面同约定）：有 key 列表
			// 时改第一把；一把都没有时置 nil 交给 store 的旧版分支把 APIKey
			// 种成第一把 key。
			if len(u.Keys) > 0 {
				u.Keys[0].APIKey = req.APIKey
			} else {
				u.Keys = nil
				u.APIKey = req.APIKey
			}
		}
		if req.Format != "" {
			u.Format = req.Format
		}
		if req.ExtraEndpoints != nil {
			u.ExtraEndpoints = *req.ExtraEndpoints
		}
		// 附加端点校验放在合并之后：主格式可能被本次 PATCH 同时改掉，必须用
		// 最终的主格式做撞车检查——新主格式与保留的附加端点撞车（同一格式两个
		// URL）会产生路由二义性，响亮拒绝让管理员显式删除重复项。
		if err := store.ValidateExtraEndpoints(u.Format, u.ExtraEndpoints); err != nil {
			return err
		}
		if req.Remark != nil {
			u.Remark = *req.Remark
		}
		// 标记在合并后归一（与下一段 ValidateExtraEndpoints「合并后再校验」同构图）：
		// UpdateUpstream 是全量覆盖，缺省不赋值就会把库里的标记抹成官方，所以 nil =
		// 不动必须由这里守住；显式空串 = 清回默认官方，非法值响亮拒绝（400）。
		if req.Tag != nil {
			t, e := store.NormalizeTag(*req.Tag)
			if e != nil {
				return e
			}
			u.Tag = t
		}
		if req.DailyTokenLimit != nil {
			u.DailyTokenLimit = *req.DailyTokenLimit
		}
		if req.MonthlyTokenLimit != nil {
			u.MonthlyTokenLimit = *req.MonthlyTokenLimit
		}
		if req.MaxConcurrent != nil {
			u.MaxConcurrent = *req.MaxConcurrent
		}
		if req.Enabled != nil {
			u.Enabled = *req.Enabled
		}
		// 必须在 UpdateUpstream（全量覆盖）之前合并；缺省保留现状，null 清除
		if req.ExpiresAt.set {
			u.ExpiresAt = req.ExpiresAt.value()
		}
		merged = u
		return store.UpdateUpstream(d, u)
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// 预检通过后被并发软删：与预检同报 404，而不是把裸 store 错误当 400。
			logger.Warn("admin: update upstream vanished concurrently", "id", id)
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		if errors.Is(err, store.ErrUpstreamNameTaken) {
			// 改名或启用撞上启用中的同名上游：客户端可修正（换个名或先禁用另一个），
			// 友好 400，不算服务端故障。
			logger.Warn("admin: update upstream name conflict", "id", id, "name", merged.Name)
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		logger.Error("admin: update upstream DB write failed", "id", id, "err", err)
		writeSyncErr(w, 400, err)
		return
	}
	maskUpstream(merged)
	writeJSON(w, 200, merged)
}

func (a *API) deleteUpstream(w http.ResponseWriter, r *http.Request, id int64) {
	if err := a.writeSync(func(d *sql.DB) error { return store.DeleteUpstream(d, id) }); err != nil {
		logger.Error("admin: delete upstream failed", "id", id, "err", err)
		writeSyncErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) fetchModels(w http.ResponseWriter, r *http.Request, id int64) {
	u, err := store.GetUpstreamByID(a.db, id)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	// 请求体三态（OpenRouter 这类上游模型成百上千，全量直写会让管理员事后清库）：
	//   - {"models": [...]}：确认保存勾选子集——不再回源重拉，直接按所选名字集合同步
	//     模型表（ReplaceModels 语义：软删未选中的非手动模型、保留手动模型与已配长度）；
	//   - {"preview": true}：只回源拉取候选模型名返回，不写库（供前端弹窗勾选）；
	//   - 空体 / {}（以及不带 models 的 {"preview": false}）：旧式「全量拉取并覆盖保存」，
	//     保留给直接调 API 的存量调用方。
	//   - 显式 null、preview 与 models 混用、字段类型不符：一律 400，不静默降级为旧式。
	// 按「键是否存在」区分字段缺席与显式 null：*bool、*[]string 乃至结构体里的
	// json.RawMessage 都会把 JSON null 解成 nil（与缺席不可区分），导致
	// {"models":null} / {"preview":null} 被误当成旧式全量覆盖。
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	// 空请求体（EOF）与 {} 保持旧式全量拉取；显式 null / 非对象 / 字段类型不符一律 400。
	fields := map[string]json.RawMessage{}
	if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
		if trimmed == "null" || json.Unmarshal([]byte(trimmed), &fields) != nil || fields == nil {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
			return
		}
	}
	modelsRaw, hasModels := fields["models"]
	previewRaw, hasPreview := fields["preview"]
	if hasModels && hasPreview {
		writeJSON(w, 400, map[string]any{"error": "preview and models cannot be combined"})
		return
	}
	if hasModels {
		var picked *[]string
		if err := json.Unmarshal(modelsRaw, &picked); err != nil || picked == nil {
			writeJSON(w, 400, map[string]any{"error": "models must be an array of strings"})
			return
		}
		names := normalizeModelNames(*picked)
		if err := a.writeSync(func(d *sql.DB) error { return store.ReplaceModels(d, id, names) }); err != nil {
			logger.Error("admin: replace selected models DB write failed", "upstream", u.Name, "id", id, "err", err)
			writeSyncErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"models": names})
		return
	}
	preview := false
	if hasPreview {
		var p *bool
		if err := json.Unmarshal(previewRaw, &p); err != nil || p == nil {
			writeJSON(w, 400, map[string]any{"error": "preview must be a boolean"})
			return
		}
		preview = *p
	}
	if a.client == nil {
		writeJSON(w, 500, map[string]any{"error": "upstream client not configured"})
		return
	}
	names, err := upstream.FetchModels(r.Context(), a.client.HTTP(), u)
	if err != nil {
		logger.Error("admin: fetch models failed", "upstream", u.Name, "id", id, "err", err)
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	if preview {
		writeJSON(w, 200, map[string]any{"models": normalizeModelNames(names)})
		return
	}
	if err := a.writeSync(func(d *sql.DB) error { return store.ReplaceModels(d, id, names) }); err != nil {
		logger.Error("admin: replace models DB write failed", "upstream", u.Name, "id", id, "err", err)
		writeSyncErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"models": names})
}

// normalizeModelNames 去掉首尾空白、丢弃空串并去重（保持首次出现顺序），避免上游
// 返回脏数据或请求里重复的名字插进空名模型。非 nil 返回保证 JSON 编成 [] 而非 null。
func normalizeModelNames(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// testUpstreamConfig serves POST /api/admin/upstreams/test — 对未落库的表单
// 配置（新增上游时的 base_url/api_key/format）做连通性测试。结果总是 200 +
// TestResult JSON：上游不可达是测试结果而不是本接口的失败。
func (a *API) testUpstreamConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Format  string `json:"format"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	if strings.TrimSpace(req.BaseURL) == "" {
		writeJSON(w, 400, map[string]any{"error": "base_url is required"})
		return
	}
	if !store.IsKnownFormat(req.Format) {
		writeJSON(w, 400, map[string]any{"error": "format must be openai, anthropic or responses"})
		return
	}
	if a.client == nil {
		writeJSON(w, 500, map[string]any{"error": "upstream client not configured"})
		return
	}
	u := &store.Upstream{BaseURL: req.BaseURL, APIKey: req.APIKey, Format: req.Format}
	writeJSON(w, 200, upstream.TestConnectivity(r.Context(), a.client.HTTP(), u))
}

// testUpstream serves POST /api/admin/upstreams/{id}/test — 按 id 测已保存的
// 上游。请求体可空（列表页直接测）；也可带 base_url/format/api_key 覆盖，供
// 编辑表单测「表单里的新值」——api_key 留空或回传掩码占位符时沿用库存真 key
// （与 updateUpstream 的跳过掩码约定一致）。
func (a *API) testUpstream(w http.ResponseWriter, r *http.Request, id int64) {
	u, err := store.GetUpstreamByID(a.db, id)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	var req struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Format  string `json:"format"`
	}
	// 列表页测试不带请求体：EOF 视为无覆盖。
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	if req.BaseURL != "" {
		u.BaseURL = req.BaseURL
	}
	if req.APIKey != "" && !isMaskedKey(req.APIKey) {
		u.APIKey = req.APIKey
	}
	if req.Format != "" {
		if !store.IsKnownFormat(req.Format) {
			writeJSON(w, 400, map[string]any{"error": "format must be openai, anthropic or responses"})
			return
		}
		u.Format = req.Format
	}
	if a.client == nil {
		writeJSON(w, 500, map[string]any{"error": "upstream client not configured"})
		return
	}
	writeJSON(w, 200, upstream.TestConnectivity(r.Context(), a.client.HTTP(), u))
}

// listModels serves GET /api/admin/upstreams/{id}/models.
func (a *API) listModels(w http.ResponseWriter, r *http.Request, upstreamID int64) {
	models, err := store.ListModels(a.db, upstreamID)
	if err != nil {
		logger.Error("admin: list models failed", "upstream_id", upstreamID, "err", err)
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"data": models})
}

// addModel serves POST /api/admin/upstreams/{id}/models.
func (a *API) addModel(w http.ResponseWriter, r *http.Request, upstreamID int64) {
	var req struct {
		ModelName       string `json:"model_name"`
		ContextLength   int    `json:"context_length"`
		MaxOutputLength int    `json:"max_output_length"`
		// 缺省 false：新模型默认非多模态。
		Multimodal bool `json:"multimodal"`
	}
	// 解码失败（空 body / 坏 JSON）与空模型名都必须响亮拒绝：静默继续会把
	// model_name="" 的行插进库，随后 /v1/models 里冒出一个 "upstream/" 空名模型。
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	req.ModelName = strings.TrimSpace(req.ModelName)
	if req.ModelName == "" {
		writeJSON(w, 400, map[string]any{"error": "model_name is required"})
		return
	}
	if req.ContextLength < 0 || req.MaxOutputLength < 0 {
		writeJSON(w, 400, map[string]any{"error": "lengths must be >= 0"})
		return
	}
	if err := a.writeSync(func(d *sql.DB) error {
		return store.AddModel(d, upstreamID, store.UpstreamModel{
			ModelName: req.ModelName, Manual: true,
			ContextLength: req.ContextLength, MaxOutputLength: req.MaxOutputLength,
			Multimodal: req.Multimodal,
		})
	}); err != nil {
		if errors.Is(err, store.ErrModelExists) {
			// 已存在的模型走编辑：添加对已存在同名模型静默 200 会让管理员以为
			// 刚配的字段生效了，其实什么都没改。
			writeJSON(w, 409, map[string]any{"error": "model already exists; use edit to change it"})
			return
		}
		logger.Error("admin: add model failed", "upstream_id", upstreamID, "model", req.ModelName, "err", err)
		writeSyncErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// deleteModel serves DELETE /api/admin/upstreams/{id}/models/{mid}.
func (a *API) deleteModel(w http.ResponseWriter, r *http.Request, upstreamID, mid int64) {
	if err := a.writeSync(func(d *sql.DB) error { return store.DeleteModel(d, upstreamID, mid) }); err != nil {
		// 模型不存在、已删除、或不属于路径里的上游：与 updateModel 同口径 404，
		// 不能跨上游按模型 ID 裸删。
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, 404, map[string]any{"error": "model not found"})
			return
		}
		logger.Error("admin: delete model failed", "upstream_id", upstreamID, "model_id", mid, "err", err)
		writeSyncErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// updateModel serves PUT /api/admin/upstreams/{id}/models/{mid}.
func (a *API) updateModel(w http.ResponseWriter, r *http.Request, upstreamID, mid int64) {
	var req struct {
		ContextLength   *int `json:"context_length"`
		MaxOutputLength *int `json:"max_output_length"`
		// 缺省 false：PUT 全量语义下未给出即恢复默认（与长度缺省回默认值一致）。
		Multimodal bool `json:"multimodal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	cl, ml := store.DefaultModelContextLength, store.DefaultModelMaxOutputLength
	if req.ContextLength != nil {
		cl = *req.ContextLength
	}
	if req.MaxOutputLength != nil {
		ml = *req.MaxOutputLength
	}
	if cl < 0 || ml < 0 {
		writeJSON(w, 400, map[string]any{"error": "lengths must be >= 0"})
		return
	}
	if err := a.writeSync(func(d *sql.DB) error {
		return store.UpdateModel(d, upstreamID, store.UpstreamModel{
			ID: mid, ContextLength: cl, MaxOutputLength: ml, Multimodal: req.Multimodal,
		})
	}); err != nil {
		// 模型不存在、已软删或不属于路径里的上游：404 而非假成功。
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, 404, map[string]any{"error": "model not found"})
			return
		}
		writeSyncErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// pageParams 取分页查询参数（page/size）。解析失败按 0 交给 store 的
// normalizePage 钳到默认值，与 store 侧口径一致。
func pageParams(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	return page, size
}

func mask(s string) string {
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

// isMaskedKey reports whether s looks like a value produced by mask() —
// i.e. the placeholder echoed back by a UI that displayed the masked key
// rather than the real secret. We treat any string containing the literal
// "****" segment as masked, which covers both the short-key form ("****")
// and the long-key form ("abcd****wxyz").
func isMaskedKey(s string) bool {
	return strings.Contains(s, "****")
}
