package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestMigrateUsageDailyRollupBackfillsExistingRows 模拟老库升级：usage_records
// 已有存量而 usage_daily_rollups 不存在（或为空）。迁移管线应建表并从明细聚合
// 回填一次，维度是 (本地日, model, 上游)；upstream_id 为空记哨兵 0。再次执行
// 迁移不得重复累加。
func TestMigrateUsageDailyRollupBackfillsExistingRows(t *testing.T) {
	d, err := OpenSQLite(filepath.Join(t.TempDir(), "rollup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// 模拟升级前状态：明细已有数据，日汇总表还不存在。
	if _, err := d.Exec("DROP TABLE usage_daily_rollups"); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	uid := int64(7)
	ins := func(upstreamID any, model string, total, prompt, completion, cacheRead, cacheCreate, reasoning int, status string, at time.Time) {
		t.Helper()
		if _, err := d.Exec("INSERT INTO usage_records (upstream_id, upstream_name, model, in_format, up_format, total_tokens, prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens, status, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)",
			upstreamID, "u", model, "openai", "openai", total, prompt, completion, cacheRead, cacheCreate, reasoning, status, at); err != nil {
			t.Fatal(err)
		}
	}
	ins(uid, "m", 100, 60, 40, 5, 1, 2, "ok", day)
	ins(uid, "m", 50, 30, 20, 0, 0, 0, "error", day.Add(time.Hour))
	ins(nil, "m", 10, 10, 0, 0, 0, 0, "ok", day)
	ins(uid, "m", 7, 7, 0, 0, 0, 0, "ok", day.AddDate(0, 0, -1))

	if err := MigrateForTest(d); err != nil {
		t.Fatal(err)
	}

	type rollupRow struct {
		day, model                                    string
		upstreamID                                    int64
		req, total, prompt, completion                int
		cacheRead, cacheCreate, reasoning, ok, errCnt int
	}
	read := func() []rollupRow {
		t.Helper()
		rows, err := d.Query("SELECT day, model, upstream_id, request_count, total_tokens, prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens, ok_count, error_count FROM usage_daily_rollups ORDER BY day, model, upstream_id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []rollupRow
		for rows.Next() {
			var r rollupRow
			if err := rows.Scan(&r.day, &r.model, &r.upstreamID, &r.req, &r.total, &r.prompt, &r.completion,
				&r.cacheRead, &r.cacheCreate, &r.reasoning, &r.ok, &r.errCnt); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	dayStr := day.Format("2006-01-02")
	prevStr := day.AddDate(0, 0, -1).Format("2006-01-02")
	want := []rollupRow{
		{day: prevStr, model: "m", upstreamID: uid, req: 1, total: 7, prompt: 7, ok: 1},
		{day: dayStr, model: "m", upstreamID: 0, req: 1, total: 10, prompt: 10, ok: 1},
		{day: dayStr, model: "m", upstreamID: uid, req: 2, total: 150, prompt: 90, completion: 60, cacheRead: 5, cacheCreate: 1, reasoning: 2, ok: 1, errCnt: 1},
	}
	got := read()
	if len(got) != len(want) {
		t.Fatalf("rollup rows=%+v want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rollup[%d]=%+v want %+v", i, got[i], want[i])
		}
	}

	// 唯一索引由迁移管线建齐（回填前就位）。
	var idxCount int
	if err := d.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_usage_daily_rollups_key'").Scan(&idxCount); err != nil {
		t.Fatal(err)
	}
	if idxCount != 1 {
		t.Fatalf("idx_usage_daily_rollups_key count=%d want 1", idxCount)
	}

	// 幂等：再次迁移时汇总表非空，不应重复回填。
	if err := MigrateForTest(d); err != nil {
		t.Fatal(err)
	}
	if again := read(); len(again) != len(want) {
		t.Fatalf("second migrate changed rollup rows: %+v", again)
	}
}
