package adminapi

import (
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
)

// metrics serves GET /api/admin/metrics?window=15m|1h|6h|24h.
// 历史聚合来自 usage_records，实时并发/冷却来自当前 Gateway；管理接口在这里
// 合并两类数据源，并补上窗口内没有调用的已配置上游。
func (a *API) metrics(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	metrics, err := store.GatewayMetricsAt(a.db, r.URL.Query().Get("window"), now)
	if err != nil {
		if errors.Is(err, store.ErrInvalidMetricsWindow) {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		logger.Error("admin: gateway metrics failed", "err", err)
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	upstreams, err := store.ListUpstreams(a.db, nil)
	if err != nil {
		logger.Error("admin: gateway metrics upstream list failed", "err", err)
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}

	byID := make(map[int64]int, len(metrics.Upstreams)+len(upstreams))
	ensure := func(id int64, name string) int {
		if idx, ok := byID[id]; ok {
			if name != "" {
				metrics.Upstreams[idx].UpstreamName = name
			}
			return idx
		}
		idx := len(metrics.Upstreams)
		metrics.Upstreams = append(metrics.Upstreams, store.UpstreamMetrics{UpstreamID: id, UpstreamName: name})
		byID[id] = idx
		return idx
	}
	for i := range metrics.Upstreams {
		if id := metrics.Upstreams[i].UpstreamID; id != 0 {
			byID[id] = i
		}
	}
	for _, u := range upstreams {
		idx := ensure(u.ID, u.Name)
		metrics.Upstreams[idx].MaxConcurrent = u.MaxConcurrent
	}

	var runtime store.RuntimeMetrics
	if a.runtime != nil {
		runtime = a.runtime.RuntimeMetrics(now)
	}
	for _, state := range runtime.Upstreams {
		idx := ensure(state.UpstreamID, "")
		metrics.Upstreams[idx].InFlight = state.InFlight
		if metrics.Upstreams[idx].MaxConcurrent == 0 {
			metrics.Upstreams[idx].MaxConcurrent = state.Limit
		}
	}
	metrics.Cooldowns = append(metrics.Cooldowns[:0], runtime.Cooldowns...)
	for i := range metrics.Cooldowns {
		state := &metrics.Cooldowns[i]
		idx := ensure(state.UpstreamID, "")
		state.UpstreamName = metrics.Upstreams[idx].UpstreamName
		metrics.Upstreams[idx].CoolingCount++
	}
	sort.Slice(metrics.Upstreams, func(i, j int) bool {
		if metrics.Upstreams[i].RequestCount != metrics.Upstreams[j].RequestCount {
			return metrics.Upstreams[i].RequestCount > metrics.Upstreams[j].RequestCount
		}
		if metrics.Upstreams[i].UpstreamName != metrics.Upstreams[j].UpstreamName {
			return metrics.Upstreams[i].UpstreamName < metrics.Upstreams[j].UpstreamName
		}
		return metrics.Upstreams[i].UpstreamID < metrics.Upstreams[j].UpstreamID
	})
	writeJSON(w, 200, metrics)
}
