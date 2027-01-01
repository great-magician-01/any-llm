package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
)

type UsageSummary struct {
	GroupKey string `json:"group_key"`
	// ExtKeyID 仅 group_by=key 时填充：group_key 只是展示名（同名不合并），
	// 客户端需要 id 才能区分同名行/回链到密钥。其它维度为 null/缺省。
	ExtKeyID         *int64 `json:"ext_key_id,omitempty"`
	RequestCount     int    `json:"request_count"`
	TotalTokens      int    `json:"total_tokens"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	OkCount          int    `json:"ok_count"`
	ErrorCount       int    `json:"error_count"`
	// 平均输出速度（token/s）：按组内成功记录的 completion_tokens 总耗时加权，
	// 无有效计时记录时为 0。
	AvgTokensPerSec float64 `json:"avg_tokens_per_sec"`
}

// UsageDayStat holds one local-day bucket of usage aggregates. Day is the
// bucket start (local midnight).
type UsageDayStat struct {
	Day                 time.Time `json:"day"`
	RequestCount        int       `json:"request_count"`
	TotalTokens         int       `json:"total_tokens"`
	PromptTokens        int       `json:"prompt_tokens"`
	CompletionTokens    int       `json:"completion_tokens"`
	CacheReadTokens     int       `json:"cache_read_tokens"`
	CacheCreationTokens int       `json:"cache_creation_tokens"`
	ReasoningTokens     int       `json:"reasoning_tokens"`
	OkCount             int       `json:"ok_count"`
	ErrorCount          int       `json:"error_count"`
}

// maxUsageDailyDays caps the daily-stats window. The usage page queries at
// most 90 days; the dashboard's contribution-calendar heatmap asks for a full
// year (53 week-columns ≈ 371 cells, the leading blank cells never carry
// data), so the cap sits just above 366.
const maxUsageDailyDays = 370

// UsageDailyStats returns per-local-day aggregates for a window of whole
// days. With no from/to it covers [today-days+1, today]; with both set it
// covers [from's day, to's day] (both capped at maxUsageDailyDays). Days
// without records are zero-filled. Days are bucketed in the server's local
// timezone, matching the day windows used by the token-limit checks.
func UsageDailyStats(d *sql.DB, days int, from, to string) ([]UsageDayStat, error) {
	return usageDailyStatsAt(d, days, from, to, time.Now())
}

// usageDailyStatsAt 让概览的日历与其它汇总共用同一个 now，避免跨午夜时
// 三条并行查询分别取时间而落在不同的日/月窗口。
func usageDailyStatsAt(d *sql.DB, days int, from, to string, now time.Time) ([]UsageDayStat, error) {
	if days < 1 {
		days = 14
	}
	if days > maxUsageDailyDays {
		days = maxUsageDailyDays
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, -(days - 1))
	end := start.AddDate(0, 0, days) // exclusive
	if from != "" && to != "" {
		ft, err := parseTimeParam(from)
		if err != nil {
			return nil, fmt.Errorf("usage daily stats: invalid from: %w", err)
		}
		tt, err := parseTimeParam(to)
		if err != nil {
			return nil, fmt.Errorf("usage daily stats: invalid to: %w", err)
		}
		start = time.Date(ft.Year(), ft.Month(), ft.Day(), 0, 0, 0, 0, time.Local)
		end = time.Date(tt.Year(), tt.Month(), tt.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 1)
		if end.Before(start) {
			start, end = end.AddDate(0, 0, -1), start.AddDate(0, 0, 1)
		}
		if end.Sub(start) > maxUsageDailyDays*24*time.Hour {
			end = start.AddDate(0, 0, maxUsageDailyDays)
		}
	}
	// 天数按日历日逐日数（AddDate 每次落在当地午夜），不能用 end.Sub(start)/24h：
	// 含夏令时拨快的窗口实际不足 N×24 小时，截断会把最新一天的桶丢掉。
	days = 0
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		days++
	}
	if days < 1 {
		days = 1
	}
	// 读日汇总表 usage_daily_rollups（InsertUsage 逐条累加、启动时回填），不再
	// 每次请求扫 usage_records 全量明细。day 是本地日 "YYYY-MM-DD" 文本，窗口两端
	// 按本地日格式化后直接做文本范围比较，与 TokenWindows 的日历日口径一致。
	startDay, endDay := start.Format("2006-01-02"), end.Format("2006-01-02")
	rows, err := d.Query(db.Rebind(d, `SELECT day,
		COALESCE(SUM(request_count), 0),
		COALESCE(SUM(total_tokens), 0), COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(completion_tokens), 0),
		COALESCE(SUM(cache_read_tokens), 0), COALESCE(SUM(cache_creation_tokens), 0), COALESCE(SUM(reasoning_tokens), 0),
		COALESCE(SUM(ok_count), 0),
		COALESCE(SUM(error_count), 0)
		FROM usage_daily_rollups WHERE day >= ? AND day < ? GROUP BY day ORDER BY day`), startDay, endDay)
	if err != nil {
		return nil, fmt.Errorf("usage daily stats: %w", err)
	}
	defer rows.Close()
	out := make([]UsageDayStat, 0, days)
	for i := 0; i < days; i++ {
		out = append(out, UsageDayStat{Day: start.AddDate(0, 0, i)})
	}
	for rows.Next() {
		var bucket string
		var s UsageDayStat
		if err := rows.Scan(&bucket, &s.RequestCount, &s.TotalTokens, &s.PromptTokens, &s.CompletionTokens,
			&s.CacheReadTokens, &s.CacheCreationTokens, &s.ReasoningTokens, &s.OkCount, &s.ErrorCount); err != nil {
			return nil, fmt.Errorf("usage daily stats: %w", err)
		}
		day, err := time.ParseInLocation("2006-01-02", bucket, time.Local)
		if err != nil {
			return nil, fmt.Errorf("usage daily stats: parse bucket %q: %w", bucket, err)
		}
		for i := range out {
			if out[i].Day.Equal(day) {
				out[i] = s
				out[i].Day = day
				break
			}
		}
	}
	return out, rows.Err()
}

// TokenWindows 返回 now 所在的本地日窗口 [dayStart, dayEnd) 与本地月窗口
// [monthStart, monthEnd)。它同时被网关的配额检查（key 与 upstream 两侧）和管理端
// 的用量展示使用——公式只留这一份，避免三处各写一遍。
//
// 端点用 AddDate 而不是 Add(24h)：夏令时切换日不是 24 小时。固定 24h 会让拨快日
// 的窗口多出一小时（次日 00:00–01:00 的用量被算进今天），拨慢日少一小时
// （当天 23:00–24:00 既不算今天也不算明天——那一小时的用量对日限额完全免费）。
func TokenWindows(now time.Time) (dayStart, dayEnd, monthStart, monthEnd time.Time) {
	dayStart = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	dayEnd = dayStart.AddDate(0, 0, 1)
	monthStart = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	monthEnd = monthStart.AddDate(0, 1, 0)
	return dayStart, dayEnd, monthStart, monthEnd
}

// SumTokens returns the total tokens consumed in the half-open time window
// [from, to) for the given ext key or upstream. Pass a non-nil extKeyID to
// aggregate by ext key, or a non-nil upstreamID to aggregate by upstream.
// If both are nil the function returns 0.
func SumTokens(d *sql.DB, extKeyID, upstreamID *int64, from, to time.Time) (int, error) {
	if extKeyID == nil && upstreamID == nil {
		return 0, nil
	}
	q := `SELECT COALESCE(SUM(total_tokens), 0) FROM usage_records WHERE created_at >= ? AND created_at < ?`
	args := []any{from, to}
	if extKeyID != nil {
		q += ` AND ext_key_id = ?`
		args = append(args, *extKeyID)
	} else {
		q += ` AND upstream_id = ?`
		args = append(args, *upstreamID)
	}
	var sum int
	if err := d.QueryRow(db.Rebind(d, q), args...).Scan(&sum); err != nil {
		return 0, fmt.Errorf("sum tokens: %w", err)
	}
	return sum, nil
}

// SumKeyTokens returns the total tokens consumed in [from, to) by one upstream
// key (usage_records.upstream_key_id) — the aggregation behind per-key daily and
// monthly token limits. Records written before the key column existed (or before
// any key was selected) have NULL and are not attributed to any key.
func SumKeyTokens(d *sql.DB, upstreamKeyID int64, from, to time.Time) (int, error) {
	q := `SELECT COALESCE(SUM(total_tokens), 0) FROM usage_records WHERE upstream_key_id = ? AND created_at >= ? AND created_at < ?`
	var sum int
	if err := d.QueryRow(db.Rebind(d, q), upstreamKeyID, from, to).Scan(&sum); err != nil {
		return 0, fmt.Errorf("sum key tokens: %w", err)
	}
	return sum, nil
}

func InsertUsage(d *sql.DB, r *UsageRecord) error {
	ts := r.CreatedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	// 明细与日汇总必须同生共死：同一事务里先写 usage_records，再累加
	// usage_daily_rollups，避免一条成功另一条失败让概览永久少算/多算。
	tx, err := d.Begin()
	if err != nil {
		return fmt.Errorf("insert usage: begin: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(db.Rebind(d, `INSERT INTO usage_records
		(ext_key_id, upstream_id, upstream_key_id, upstream_name, model, in_format, up_format,
		 prompt_tokens, completion_tokens, total_tokens,
		 cache_read_tokens, cache_creation_tokens, reasoning_tokens,
		 duration_ms, stream, status, error_code, error_body, created_at, first_token_ms)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		r.ExtKeyID, r.UpstreamID, r.UpstreamKeyID, r.UpstreamName, r.Model, r.InFormat, r.UpFormat,
		r.PromptTokens, r.CompletionTokens, r.TotalTokens,
		r.CacheReadTokens, r.CacheCreationTokens, r.ReasoningTokens,
		r.DurationMs, b2i(r.Stream), r.Status, r.ErrorCode, r.ErrorBody, ts, r.FirstTokenMs); err != nil {
		return fmt.Errorf("insert usage: %w", err)
	}
	if err := addUsageDailyRollup(tx, d, r, ts); err != nil {
		return fmt.Errorf("insert usage: daily rollup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("insert usage: commit: %w", err)
	}
	return nil
}

// addUsageDailyRollup 把一条用量累加到日汇总表 usage_daily_rollups。
// 维度是 (本地日, model, upstream_id)，upstream_id 为空时记 0（哨兵值，见
// schema.go 的表注释）。命中唯一键时各计数列直接加上本次增量，同一维度一天
// 只占一行；概览、每日统计都读这张表，不再扫 usage_records。
func addUsageDailyRollup(tx *sql.Tx, d *sql.DB, r *UsageRecord, ts time.Time) error {
	upstreamID := int64(0)
	if r.UpstreamID != nil {
		upstreamID = *r.UpstreamID
	}
	q := `INSERT INTO usage_daily_rollups
		(day, model, upstream_id, request_count, total_tokens,
		 prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens,
		 ok_count, error_count)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)` +
		db.UpsertAddSuffix(d, "usage_daily_rollups", "day, model, upstream_id",
			"request_count", "total_tokens", "prompt_tokens", "completion_tokens",
			"cache_read_tokens", "cache_creation_tokens", "reasoning_tokens", "ok_count", "error_count")
	_, err := tx.Exec(db.Rebind(d, q),
		// 与 created_at 的存储口径一致：服务器本地日（跨时区传入也会归到本地日）。
		ts.In(time.Local).Format("2006-01-02"), r.Model, upstreamID,
		1, r.TotalTokens, r.PromptTokens, r.CompletionTokens,
		r.CacheReadTokens, r.CacheCreationTokens, r.ReasoningTokens,
		b2i(r.Status == "ok"), b2i(r.Status == "error"))
	return err
}

// ErrInvalidGroupBy 报告 group_by 参数不在白名单内；handler 据此回 400 而不是
// 500（这是调用方的问题，不是服务端故障）。
var ErrInvalidGroupBy = errors.New("invalid group_by")

func UsageSummaryByGroup(d *sql.DB, groupBy, from, to string) ([]UsageSummary, error) {
	// 每个维度给出三元组：展示表达式（即 group_key）、FROM 子句、GROUP BY 表达式。
	fromClause := "usage_records u"
	selectCol, groupCol := "u.model", "u.model"
	// idCol 仅 key 维度追加 u.ext_key_id（客户端用它区分同名行），其它维度为空。
	idCol := ""
	switch groupBy {
	case "", "model":
		// 默认（历史行为）：按 model 分组，selectCol/groupCol 已预置。
	case "key":
		// 展示密钥名称而非 id。仍按 ext_key_id 分组（同名 key 不合并成一行），
		// 名称从 ext_keys 关联读出——软删除的行保留，历史用量照样显示名称。
		// 名称为空或 key 已不存在的记录回退 #id，连 id 都没有的旧记录显示 —。
		fromClause = "usage_records u LEFT JOIN ext_keys k ON k.id = u.ext_key_id"
		// '#' || CAST(u.ext_key_id AS TEXT)；MySQL 的 || 是逻辑或，改用 CONCAT。
		hashID := db.ConcatExpr(d, "'#'", db.CastTextExpr(d, "u.ext_key_id"))
		selectCol = "COALESCE(NULLIF(k.label, ''), " + hashID + ", '—')"
		// 分组带上 k.label：k.label 由主键 k.id 函数决定，加上它语义完全不变，
		// 但三种方言都不会再撞 ONLY_FULL_GROUP_BY（PG 靠函数依赖识别，MySQL 8
		// 默认开启 ONLY_FULL_GROUP_BY 且识别更严格）。
		groupCol = "k.id, k.label, u.ext_key_id"
		idCol = ", u.ext_key_id"
	case "upstream":
		selectCol, groupCol = "u.upstream_name", "u.upstream_name"
	default:
		// 未知维度响亮失败（handler 转 400）而不是静默回退 model 分组：
		// 静默回退会让客户端把 model 汇总当成它要的维度用。
		return nil, fmt.Errorf("%w: %q (want model, key or upstream)", ErrInvalidGroupBy, groupBy)
	}
	q := fmt.Sprintf(`SELECT %s AS gk%s, COUNT(*), SUM(total_tokens), SUM(prompt_tokens), SUM(completion_tokens),
		SUM(CASE WHEN status='ok' THEN 1 ELSE 0 END), SUM(CASE WHEN status='error' THEN 1 ELSE 0 END),
		COALESCE(SUM(CASE WHEN status='ok' AND duration_ms > 0 THEN completion_tokens ELSE 0 END) * 1000.0
			/ NULLIF(SUM(CASE WHEN status='ok' AND duration_ms > 0 THEN duration_ms ELSE 0 END), 0), 0)
		FROM %s`, selectCol, idCol, fromClause)
	var conditions []string
	var args []any
	if from != "" {
		t, err := parseTimeParam(from)
		if err != nil {
			return nil, fmt.Errorf("usage summary: invalid from: %w", err)
		}
		conditions = append(conditions, "u.created_at >= ?")
		args = append(args, t)
	}
	if to != "" {
		t, err := parseTimeParam(to)
		if err != nil {
			return nil, fmt.Errorf("usage summary: invalid to: %w", err)
		}
		// to 是闭区间上界（前端传当日 23:59:59，见 web/src/themes/usageRange.test.ts
		// 的 expectCurrentMonth）。与 UsageDailyStats 的排他午夜上界（<）有意不同：
		// 那里的 to 是日期语义，由服务端换算成次日零点。不要把两处「统一」。
		conditions = append(conditions, "u.created_at <= ?")
		args = append(args, t)
	}
	if len(conditions) > 0 {
		q += " WHERE " + strings.Join(conditions, " AND ")
	}
	q += fmt.Sprintf(" GROUP BY %s ORDER BY gk", groupCol)
	rows, err := d.Query(db.Rebind(d, q), args...)
	if err != nil {
		return nil, fmt.Errorf("usage summary: %w", err)
	}
	defer rows.Close()
	out := make([]UsageSummary, 0)
	for rows.Next() {
		var s UsageSummary
		dest := []any{&s.GroupKey}
		if idCol != "" {
			dest = append(dest, &s.ExtKeyID)
		}
		dest = append(dest, &s.RequestCount, &s.TotalTokens, &s.PromptTokens,
			&s.CompletionTokens, &s.OkCount, &s.ErrorCount, &s.AvgTokensPerSec)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// parseTimeParam parses a from/to query parameter into a time.Time. It
// accepts RFC3339 (with timezone offset) as well as naive local formats
// (interpreted in the server's local timezone, matching how created_at is
// written by InsertUsage). The result must be passed to queries as a
// time.Time — plain strings compare incorrectly against created_at under
// modernc.org/sqlite (DATETIME column affinity).
func parseTimeParam(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time format %q", s)
}

// maxUsageModels caps the distinct-model list served to the request-details
// filter dropdown. Real deployments see dozens of model names at most; the
// cap only bounds the payload if something pathological starts logging
// garbage model strings.
const maxUsageModels = 1000

// UsageModels returns the distinct model names recorded in usage_records,
// ordered by name — the option source for the request-details model filter.
func UsageModels(d *sql.DB) ([]string, error) {
	rows, err := d.Query(db.Rebind(d, `SELECT DISTINCT model FROM usage_records ORDER BY model LIMIT ?`), maxUsageModels)
	if err != nil {
		return nil, fmt.Errorf("usage models: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, fmt.Errorf("usage models: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func UsageRecordsList(d *sql.DB, page, size int, model string) ([]UsageRecord, int, error) {
	page, size = normalizePage(page, size)
	countQ := "SELECT COUNT(*) FROM usage_records"
	listQ := `SELECT id, ext_key_id, upstream_id, upstream_key_id, upstream_name, model, in_format, up_format,
		prompt_tokens, completion_tokens, total_tokens,
		cache_read_tokens, cache_creation_tokens, reasoning_tokens,
		duration_ms, stream, status, error_code, error_body, created_at, first_token_ms
		FROM usage_records`
	var args []any
	if model != "" {
		// 请求明细按模型筛选：精确匹配 usage_records.model（即实际上游模型，
		// 别名请求存的也是真实模型名）。count 与 list 共用同一份 WHERE 条件。
		countQ += " WHERE model = ?"
		listQ += " WHERE model = ?"
		args = append(args, model)
	}
	var total int
	if err := d.QueryRow(db.Rebind(d, countQ), args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count usage: %w", err)
	}
	offset := (page - 1) * size
	listQ += " ORDER BY id DESC LIMIT ? OFFSET ?"
	listArgs := append(append([]any{}, args...), size, offset)
	rows, err := d.Query(db.Rebind(d, listQ), listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list usage: %w", err)
	}
	defer rows.Close()
	out := make([]UsageRecord, 0)
	for rows.Next() {
		var r UsageRecord
		var stream int
		var extKeyID sql.NullInt64
		var upstreamID sql.NullInt64
		var upstreamKeyID sql.NullInt64
		if err := rows.Scan(&r.ID, &extKeyID, &upstreamID, &upstreamKeyID, &r.UpstreamName, &r.Model,
			&r.InFormat, &r.UpFormat, &r.PromptTokens, &r.CompletionTokens, &r.TotalTokens,
			&r.CacheReadTokens, &r.CacheCreationTokens, &r.ReasoningTokens,
			&r.DurationMs, &stream, &r.Status, &r.ErrorCode, &r.ErrorBody, &r.CreatedAt, &r.FirstTokenMs); err != nil {
			return nil, 0, err
		}
		if extKeyID.Valid {
			id := extKeyID.Int64
			r.ExtKeyID = &id
		}
		if upstreamID.Valid {
			id := upstreamID.Int64
			r.UpstreamID = &id
		}
		if upstreamKeyID.Valid {
			id := upstreamKeyID.Int64
			r.UpstreamKeyID = &id
		}
		r.Stream = stream != 0
		out = append(out, r)
	}
	return out, total, nil
}
