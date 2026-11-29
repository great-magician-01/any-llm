package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
)

// ErrInvalidMetricsWindow 表示运行监控的时间窗口不在白名单内。
var ErrInvalidMetricsWindow = errors.New("invalid metrics window")

// LatencyBucket 是固定边界的耗时分布桶。UpperMS 为 0 表示最后的开放桶。
type LatencyBucket struct {
	Label   string `json:"label"`
	UpperMS int64  `json:"upper_ms"`
	Count   int    `json:"count"`
}

// MetricsPoint 是一个固定时长趋势桶；Start 为桶起点（含），桶内按调用完成
// 时间（usage_records.created_at）归集。
type MetricsPoint struct {
	Start        time.Time `json:"start"`
	RequestCount int       `json:"request_count"`
	ErrorCount   int       `json:"error_count"`
}

// UpstreamMetrics 合并一个上游的历史调用指标与当前调度状态。历史部分由
// store 填充；InFlight/MaxConcurrent/CoolingCount 由 adminapi 从网关快照补齐。
type UpstreamMetrics struct {
	UpstreamID    int64   `json:"upstream_id"`
	UpstreamName  string  `json:"upstream_name"`
	RequestCount  int     `json:"request_count"`
	OkCount       int     `json:"ok_count"`
	ErrorCount    int     `json:"error_count"`
	ErrorRate     float64 `json:"error_rate"`
	AvgDurationMS float64 `json:"avg_duration_ms"`
	P50DurationMS int64   `json:"p50_duration_ms"`
	P95DurationMS int64   `json:"p95_duration_ms"`
	P99DurationMS int64   `json:"p99_duration_ms"`
	InFlight      int     `json:"in_flight"`
	MaxConcurrent int     `json:"max_concurrent"`
	CoolingCount  int     `json:"cooling_count"`
}

// ConcurrencyMetric 是一个上游在当前网关进程中的真实在途数。Limit 取当前
// 信号量配置，0 表示不限；InFlight 独立计数，因此调低上限后旧信号量上的请求
// 仍会被完整计入。
type ConcurrencyMetric struct {
	UpstreamID int64 `json:"upstream_id"`
	InFlight   int   `json:"in_flight"`
	Limit      int   `json:"limit"`
}

// CooldownMetric 是（上游，模型）候选的冷却状态。RemainingMS 只是生成快照时
// 的剩余时长，客户端可按 Until 自行倒数，不需要额外轮询写入任何状态。
type CooldownMetric struct {
	UpstreamID   int64     `json:"upstream_id"`
	UpstreamName string    `json:"upstream_name"`
	Model        string    `json:"model"`
	Until        time.Time `json:"until"`
	RemainingMS  int64     `json:"remaining_ms"`
}

// RuntimeMetrics 是进程内调度状态快照；它们不落库，进程重启即清零。
type RuntimeMetrics struct {
	Upstreams []ConcurrencyMetric `json:"upstreams"`
	Cooldowns []CooldownMetric    `json:"cooldowns"`
}

// GatewayMetrics 是运行监控页的一次完整历史聚合。请求量按实际的上游调用
// 尝试计数：别名故障转移时每次真实调用各算一次；未发起上游调用的拒绝或跳过
// 不在 usage_records 中，因而不混入这些指标。
type GatewayMetrics struct {
	Window        string            `json:"window"`
	From          time.Time         `json:"from"`
	To            time.Time         `json:"to"`
	RequestCount  int               `json:"request_count"`
	OkCount       int               `json:"ok_count"`
	ErrorCount    int               `json:"error_count"`
	ErrorRate     float64           `json:"error_rate"`
	AvgDurationMS float64           `json:"avg_duration_ms"`
	P50DurationMS int64             `json:"p50_duration_ms"`
	P95DurationMS int64             `json:"p95_duration_ms"`
	P99DurationMS int64             `json:"p99_duration_ms"`
	Histogram     []LatencyBucket   `json:"histogram"`
	Trend         []MetricsPoint    `json:"trend"`
	Upstreams     []UpstreamMetrics `json:"upstreams"`
	Cooldowns     []CooldownMetric  `json:"cooldowns"`
}

var latencyBounds = [...]int64{100, 300, 500, 1000, 2000, 5000, 10000}
var latencyLabels = [...]string{"≤100 ms", "100–300 ms", "300–500 ms", "0.5–1 s", "1–2 s", "2–5 s", "5–10 s", ">10 s"}

// GatewayMetricsAt 聚合 [对齐后的起点, now) 内的调用记录。只扫描窗口内必要
// 列，在 Go 内统一完成时间分桶和精确分位数，避免 SQLite/PostgreSQL/MySQL 的
// 时间与百分位函数差异。窗口最长 24 小时，防止无界历史扫描。
func GatewayMetricsAt(d *sql.DB, window string, now time.Time) (*GatewayMetrics, error) {
	window, span, bucket, err := metricsWindow(window)
	if err != nil {
		return nil, err
	}
	from := now.Add(-span).Truncate(bucket)
	out := &GatewayMetrics{
		Window:    window,
		From:      from,
		To:        now,
		Histogram: newLatencyHistogram(),
		Trend:     newMetricsTrend(from, now, bucket),
		Upstreams: make([]UpstreamMetrics, 0),
		Cooldowns: make([]CooldownMetric, 0),
	}

	rows, err := d.Query(db.Rebind(d, `SELECT created_at, upstream_id, upstream_name, status, duration_ms
		FROM usage_records WHERE created_at >= ? AND created_at < ?`), from, now)
	if err != nil {
		return nil, fmt.Errorf("gateway metrics: %w", err)
	}
	defer rows.Close()

	type aggregate struct {
		metric    UpstreamMetrics
		durations []int64
		totalMS   int64
	}
	byUpstream := make(map[string]*aggregate)
	allDurations := make([]int64, 0)
	var totalMS int64
	for rows.Next() {
		var createdAt time.Time
		var upstreamID sql.NullInt64
		var upstreamName, status string
		var durationMS int64
		if err := rows.Scan(&createdAt, &upstreamID, &upstreamName, &status, &durationMS); err != nil {
			return nil, fmt.Errorf("gateway metrics: %w", err)
		}
		if durationMS < 0 {
			durationMS = 0
		}

		out.RequestCount++
		if status == "error" {
			out.ErrorCount++
		} else if status == "ok" {
			out.OkCount++
		}
		totalMS += durationMS
		allDurations = append(allDurations, durationMS)
		out.Histogram[latencyBucketIndex(durationMS)].Count++

		point := int(createdAt.Sub(from) / bucket)
		if point >= 0 && point < len(out.Trend) {
			out.Trend[point].RequestCount++
			if status == "error" {
				out.Trend[point].ErrorCount++
			}
		}

		id := int64(0)
		key := "name:" + upstreamName
		if upstreamID.Valid {
			id = upstreamID.Int64
			key = fmt.Sprintf("id:%d", id)
		}
		agg := byUpstream[key]
		if agg == nil {
			agg = &aggregate{metric: UpstreamMetrics{UpstreamID: id, UpstreamName: upstreamName}}
			byUpstream[key] = agg
		}
		agg.metric.RequestCount++
		if status == "error" {
			agg.metric.ErrorCount++
		} else if status == "ok" {
			agg.metric.OkCount++
		}
		agg.totalMS += durationMS
		agg.durations = append(agg.durations, durationMS)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("gateway metrics: %w", err)
	}

	out.ErrorRate = errorRate(out.ErrorCount, out.RequestCount)
	if out.RequestCount > 0 {
		out.AvgDurationMS = float64(totalMS) / float64(out.RequestCount)
	}
	out.P50DurationMS = percentile(allDurations, 0.50, false)
	out.P95DurationMS = percentile(allDurations, 0.95, true)
	out.P99DurationMS = percentile(allDurations, 0.99, true)

	for _, agg := range byUpstream {
		agg.metric.ErrorRate = errorRate(agg.metric.ErrorCount, agg.metric.RequestCount)
		agg.metric.AvgDurationMS = float64(agg.totalMS) / float64(agg.metric.RequestCount)
		agg.metric.P50DurationMS = percentile(agg.durations, 0.50, false)
		agg.metric.P95DurationMS = percentile(agg.durations, 0.95, true)
		agg.metric.P99DurationMS = percentile(agg.durations, 0.99, true)
		out.Upstreams = append(out.Upstreams, agg.metric)
	}
	sort.Slice(out.Upstreams, func(i, j int) bool {
		if out.Upstreams[i].RequestCount != out.Upstreams[j].RequestCount {
			return out.Upstreams[i].RequestCount > out.Upstreams[j].RequestCount
		}
		if out.Upstreams[i].UpstreamName != out.Upstreams[j].UpstreamName {
			return out.Upstreams[i].UpstreamName < out.Upstreams[j].UpstreamName
		}
		return out.Upstreams[i].UpstreamID < out.Upstreams[j].UpstreamID
	})
	return out, nil
}

func metricsWindow(window string) (name string, span, bucket time.Duration, err error) {
	switch window {
	case "", "1h":
		return "1h", time.Hour, 2 * time.Minute, nil
	case "15m":
		return "15m", 15 * time.Minute, 30 * time.Second, nil
	case "6h":
		return "6h", 6 * time.Hour, 12 * time.Minute, nil
	case "24h":
		return "24h", 24 * time.Hour, 48 * time.Minute, nil
	default:
		return "", 0, 0, fmt.Errorf("%w: %q (want 15m, 1h, 6h or 24h)", ErrInvalidMetricsWindow, window)
	}
}

func newLatencyHistogram() []LatencyBucket {
	out := make([]LatencyBucket, len(latencyLabels))
	for i := range out {
		out[i].Label = latencyLabels[i]
		if i < len(latencyBounds) {
			out[i].UpperMS = latencyBounds[i]
		}
	}
	return out
}

func latencyBucketIndex(durationMS int64) int {
	for i, upper := range latencyBounds {
		if durationMS <= upper {
			return i
		}
	}
	return len(latencyBounds)
}

func newMetricsTrend(from, to time.Time, bucket time.Duration) []MetricsPoint {
	count := int(to.Sub(from)/bucket) + 1
	if count < 1 {
		count = 1
	}
	out := make([]MetricsPoint, count)
	for i := range out {
		out[i].Start = from.Add(time.Duration(i) * bucket)
	}
	return out
}

func errorRate(errors, requests int) float64 {
	if requests == 0 {
		return 0
	}
	return float64(errors) / float64(requests)
}

// percentile 使用 nearest-rank 口径。每组第一次计算时原地排序，后续分位数
// 复用排序结果；切片属于当前聚合函数，不与调用方共享。
func percentile(values []int64, q float64, alreadySorted bool) int64 {
	if len(values) == 0 {
		return 0
	}
	if !alreadySorted {
		sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	}
	idx := int(math.Ceil(float64(len(values))*q)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(values) {
		idx = len(values) - 1
	}
	return values[idx]
}
