package store

import (
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
)

// TestUsageRollupE2E 在 PG / MySQL 上覆盖日汇总表的两段跨方言 SQL：
//   - InsertUsage 的方言 upsert（PG/SQLite 的 ON CONFLICT 累加、MySQL 的
//     ON DUPLICATE KEY UPDATE + VALUES()）；
//   - 升级回填 migrateUsageDailyRollup 的日期桶表达式与 GROUP BY。
//
// 两者都只能在真实方言上验证，SQLite 单测覆盖不到（未设 DB_TEST_*_DSN 时 skip）。
func TestUsageRollupE2E(t *testing.T) {
	for _, dl := range cseDialects {
		dl := dl
		t.Run(dl.name, func(t *testing.T) {
			d := cseTestDB(t, dl)
			now := time.Now()
			// 固定在当天正午，避免跨午夜/跨月边界让日窗口前后不一致。
			ts := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
			uid := int64(42)
			insert := func(upstreamID *int64, model string, tokens int, status string) {
				t.Helper()
				if err := InsertUsage(d, &UsageRecord{
					UpstreamID: upstreamID, UpstreamName: "u", Model: model,
					InFormat: "openai", UpFormat: "openai", TotalTokens: tokens,
					PromptTokens: tokens, Status: status, CreatedAt: ts,
				}); err != nil {
					t.Fatalf("insert usage: %v", err)
				}
			}
			insert(&uid, "m", 10, "ok")
			insert(&uid, "m", 5, "error")
			insert(&uid, "m", 7, "ok") // 同一 (day, model, upstream) 命中 upsert，累加
			insert(nil, "m", 3, "ok")  // 无上游 → 哨兵 0

			check := func() {
				t.Helper()
				ov, err := UsageOverviewStats(d)
				if err != nil {
					t.Fatalf("overview: %v", err)
				}
				if ov.Today.RequestCount != 4 || ov.Today.TotalTokens != 25 || ov.Today.OkCount != 3 || ov.Today.ErrorCount != 1 {
					t.Fatalf("today=%+v want 4/25/3/1", ov.Today)
				}
				if ov.Month != ov.Today || ov.AllTime != ov.Today {
					t.Fatalf("month=%+v all=%+v today=%+v", ov.Month, ov.AllTime, ov.Today)
				}
				if len(ov.Models) != 1 || ov.Models[0].GroupKey != "m" || ov.Models[0].TotalTokens != 25 || ov.Models[0].RequestCount != 4 {
					t.Fatalf("models=%+v", ov.Models)
				}
				if last := ov.Daily[len(ov.Daily)-1]; last.RequestCount != 4 || last.TotalTokens != 25 || last.PromptTokens != 25 {
					t.Fatalf("daily last=%+v", last)
				}
				if len(ov.UpstreamTotals) != 1 || ov.UpstreamTotals[0].UpstreamID != uid ||
					ov.UpstreamTotals[0].DailyTokens != 22 || ov.UpstreamTotals[0].MonthlyTokens != 22 {
					t.Fatalf("upstream_totals=%+v", ov.UpstreamTotals)
				}
				daily, err := UsageDailyStats(d, 1, "", "")
				if err != nil {
					t.Fatalf("daily stats: %v", err)
				}
				if len(daily) != 1 || daily[0].RequestCount != 4 || daily[0].TotalTokens != 25 {
					t.Fatalf("daily stats=%+v", daily)
				}
			}
			check()

			// 模拟老库升级：删掉汇总表后重跑迁移管线，回填结果应与逐条累加一致。
			if _, err := d.Exec("DROP TABLE usage_daily_rollups"); err != nil {
				t.Fatalf("drop rollup: %v", err)
			}
			if err := db.MigrateForTest(d); err != nil {
				t.Fatalf("migrate backfill: %v", err)
			}
			check()
			var rows int
			if err := d.QueryRow("SELECT COUNT(*) FROM usage_daily_rollups").Scan(&rows); err != nil {
				t.Fatalf("count rollup: %v", err)
			}
			if rows != 2 {
				t.Fatalf("rollup rows=%d want 2 (upstream %d + sentinel 0)", rows, uid)
			}
		})
	}
}
