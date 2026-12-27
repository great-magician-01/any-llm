package store

import (
	"fmt"
	"testing"
	"time"
)

func TestInsertUsageAndSummary(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	k, _ := CreateExtKey(d, "l", "", 0, 0, 0, nil)

	rec := &UsageRecord{
		ExtKeyID:         &k.ID,
		UpstreamID:       &uid,
		UpstreamName:     "u",
		Model:            "gpt-4o",
		InFormat:         "openai",
		UpFormat:         "openai",
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      15,
		DurationMs:       500,
		FirstTokenMs:     120,
		Stream:           false,
		Status:           "ok",
	}
	if err := InsertUsage(d, rec); err != nil {
		t.Fatal(err)
	}

	// insert another with different model（复用同一 struct，显式清零耗时以覆盖无计时记录的分支）
	rec.Model = "gpt-4o-mini"
	rec.PromptTokens = 20
	rec.CompletionTokens = 10
	rec.TotalTokens = 30
	rec.DurationMs = 0
	rec.FirstTokenMs = 0
	InsertUsage(d, rec)

	// summary by model
	summaries, err := UsageSummaryByGroup(d, "model", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 2 {
		t.Fatalf("summaries len=%d", len(summaries))
	}
	var totalTokens int
	for _, s := range summaries {
		totalTokens += s.TotalTokens
		if s.GroupKey == "gpt-4o" {
			// 5 completion tokens / 500ms = 10 token/s；gpt-4o-mini 无计时，不参与该组
			if s.AvgTokensPerSec != 10 {
				t.Fatalf("gpt-4o avg speed=%v want 10", s.AvgTokensPerSec)
			}
		}
		if s.GroupKey == "gpt-4o-mini" && s.AvgTokensPerSec != 0 {
			t.Fatalf("gpt-4o-mini avg speed=%v want 0 (no timed records)", s.AvgTokensPerSec)
		}
	}
	if totalTokens != 45 {
		t.Fatalf("total tokens=%d want 45", totalTokens)
	}

	// duration_ms 随记录读出
	records, _, err := UsageRecordsList(d, 1, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	var sawTimed bool
	for _, r := range records {
		if r.Model == "gpt-4o" {
			sawTimed = true
			if r.DurationMs != 500 {
				t.Fatalf("listed duration_ms=%d want 500", r.DurationMs)
			}
			if r.FirstTokenMs != 120 {
				t.Fatalf("listed first_token_ms=%d want 120", r.FirstTokenMs)
			}
		}
		if r.Model == "gpt-4o-mini" && r.FirstTokenMs != 0 {
			t.Fatalf("listed first_token_ms=%d want 0", r.FirstTokenMs)
		}
	}
	if !sawTimed {
		t.Fatal("gpt-4o record not returned by UsageRecordsList")
	}
}

func TestUsageErrorDetailsRoundTrip(t *testing.T) {
	d := testDB(t)
	const body = `{"error":{"message":"quota exceeded","type":"insufficient_quota"}}`
	if err := InsertUsage(d, &UsageRecord{
		UpstreamName: "u", Model: "m", InFormat: "openai", UpFormat: "openai",
		Status: "error", ErrorCode: 429, ErrorBody: body,
	}); err != nil {
		t.Fatal(err)
	}
	if err := InsertUsage(d, &UsageRecord{
		UpstreamName: "u", Model: "m", InFormat: "openai", UpFormat: "openai", Status: "ok",
	}); err != nil {
		t.Fatal(err)
	}

	records, _, err := UsageRecordsList(d, 1, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("records=%d want 2", len(records))
	}
	// id DESC：成功记录在前，失败记录在后。
	if records[0].ErrorCode != 0 || records[0].ErrorBody != "" {
		t.Fatalf("success record leaked error details: %+v", records[0])
	}
	if records[1].ErrorCode != 429 || records[1].ErrorBody != body {
		t.Fatalf("error details round trip = (%d, %q), want (429, %q)",
			records[1].ErrorCode, records[1].ErrorBody, body)
	}
}

func TestUsageSummaryTimeWindow(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	yesterday := dayStart.Add(-24 * time.Hour)

	// one record today, one record yesterday
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 100, Status: "ok"})
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 999, Status: "ok", CreatedAt: yesterday})

	sumTokens := func(list []UsageSummary) int {
		n := 0
		for _, s := range list {
			n += s.TotalTokens
		}
		return n
	}

	// from = today 00:00, naive local format sent by the frontend (regression:
	// string params used to compare incorrectly against created_at, yielding
	// empty results for same-day windows)
	sums, err := UsageSummaryByGroup(d, "model", dayStart.Format("2006-01-02T15:04:05"), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := sumTokens(sums); got != 100 {
		t.Fatalf("today window tokens=%d want 100", got)
	}

	// same, but RFC3339 with timezone offset
	sums, err = UsageSummaryByGroup(d, "model", dayStart.Format(time.RFC3339), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := sumTokens(sums); got != 100 {
		t.Fatalf("today window (RFC3339) tokens=%d want 100", got)
	}

	// from = tomorrow -> nothing
	sums, err = UsageSummaryByGroup(d, "model", dayStart.Add(24*time.Hour).Format("2006-01-02T15:04:05"), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := sumTokens(sums); got != 0 {
		t.Fatalf("tomorrow window tokens=%d want 0", got)
	}

	// from/to range covering only today (to = today 23:59:59, Usage page shape)
	sums, err = UsageSummaryByGroup(d, "model",
		dayStart.Format("2006-01-02T15:04:05"), dayStart.Add(24*time.Hour-time.Second).Format("2006-01-02T15:04:05"))
	if err != nil {
		t.Fatal(err)
	}
	if got := sumTokens(sums); got != 100 {
		t.Fatalf("today range tokens=%d want 100", got)
	}

	// invalid from -> error
	if _, err = UsageSummaryByGroup(d, "model", "not-a-time", ""); err == nil {
		t.Fatal("expected error for invalid from")
	}
}

func TestUsageDailyStats(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	yesterday := dayStart.Add(-24 * time.Hour)
	weekAgo := dayStart.AddDate(0, 0, -7)

	// today: one ok + one error
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 100, PromptTokens: 60, CompletionTokens: 40,
		CacheReadTokens: 10, ReasoningTokens: 5, Status: "ok"})
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 20, Status: "error"})
	// yesterday: one ok
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 50, Status: "ok", CreatedAt: yesterday.Add(12 * time.Hour)})
	// 7 days ago: outside a 7-day window, inside a 14-day window
	InsertUsage(d, &UsageRecord{UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 999, Status: "ok", CreatedAt: weekAgo.Add(12 * time.Hour)})

	stats, err := UsageDailyStats(d, 7, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 7 {
		t.Fatalf("stats len=%d want 7", len(stats))
	}
	// buckets are consecutive local days ending today
	for i, s := range stats {
		want := dayStart.AddDate(0, 0, -(6 - i))
		if !s.Day.Equal(want) {
			t.Fatalf("stats[%d].Day=%v want %v", i, s.Day, want)
		}
	}
	todayStat := stats[6]
	if todayStat.RequestCount != 2 || todayStat.OkCount != 1 || todayStat.ErrorCount != 1 {
		t.Fatalf("today stat=%+v", todayStat)
	}
	if todayStat.TotalTokens != 120 || todayStat.PromptTokens != 60 || todayStat.CompletionTokens != 40 {
		t.Fatalf("today tokens=%+v", todayStat)
	}
	if todayStat.CacheReadTokens != 10 || todayStat.ReasoningTokens != 5 {
		t.Fatalf("today cache/reasoning=%+v", todayStat)
	}
	if stats[5].TotalTokens != 50 || stats[5].RequestCount != 1 {
		t.Fatalf("yesterday stat=%+v", stats[5])
	}
	// 7-day window excludes the week-ago record (bucket 0 is 6 days ago)
	for _, s := range stats {
		if s.TotalTokens == 999 {
			t.Fatal("7-day window should exclude the week-ago record")
		}
	}

	stats14, err := UsageDailyStats(d, 14, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(stats14) != 14 {
		t.Fatalf("stats14 len=%d want 14", len(stats14))
	}
	var found bool
	for _, s := range stats14 {
		if s.TotalTokens == 999 {
			found = true
		}
	}
	if !found {
		t.Fatal("14-day window should include the week-ago record")
	}

	// days is clamped
	if s, _ := UsageDailyStats(d, 0, "", ""); len(s) != 14 {
		t.Fatalf("days=0 len=%d want default 14", len(s))
	}
	if s, _ := UsageDailyStats(d, 365, "", ""); len(s) != 365 {
		t.Fatalf("days=365 len=%d want 365 (dashboard calendar window)", len(s))
	}
	if s, _ := UsageDailyStats(d, 999, "", ""); len(s) != maxUsageDailyDays {
		t.Fatalf("days=999 len=%d want clamp %d", len(s), maxUsageDailyDays)
	}

	// explicit from/to window: yesterday only
	ystart := dayStart.Add(-24 * time.Hour)
	statsWin, err := UsageDailyStats(d, 90,
		ystart.Format("2006-01-02T15:04:05"), dayStart.Add(24*time.Hour-time.Second).Format("2006-01-02T15:04:05"))
	if err != nil {
		t.Fatal(err)
	}
	if len(statsWin) != 2 {
		t.Fatalf("window len=%d want 2", len(statsWin))
	}
	if statsWin[0].TotalTokens != 50 || statsWin[1].TotalTokens != 120 {
		t.Fatalf("window stats=%+v %+v", statsWin[0], statsWin[1])
	}
	// invalid from -> error
	if _, err := UsageDailyStats(d, 14, "nope", dayStart.Format("2006-01-02T15:04:05")); err == nil {
		t.Fatal("expected error for invalid from")
	}
}

func TestUsageRecordsList(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	for i := 0; i < 5; i++ {
		InsertUsage(d, &UsageRecord{
			UpstreamID: &uid, UpstreamName: "u", Model: "m",
			InFormat: "openai", UpFormat: "openai", TotalTokens: i + 1, Status: "ok",
		})
	}
	for i := 0; i < 3; i++ {
		InsertUsage(d, &UsageRecord{
			UpstreamID: &uid, UpstreamName: "u", Model: "other",
			InFormat: "openai", UpFormat: "openai", TotalTokens: i + 1, Status: "ok",
		})
	}
	records, total, err := UsageRecordsList(d, 1, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 8 {
		t.Fatalf("total=%d want 8", total)
	}
	if len(records) != 3 {
		t.Fatalf("page len=%d want 3", len(records))
	}
	records2, _, _ := UsageRecordsList(d, 2, 3, "")
	if len(records2) != 3 {
		t.Fatalf("page 2 len=%d want 3", len(records2))
	}
}

// TestUsageRecordsListModelFilter 按模型筛选请求明细：count 与 list 共用同一
// WHERE 条件——total 反映筛选后的行数（前端分页靠它翻页），不筛时回到全量。
func TestUsageRecordsListModelFilter(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	for i := 0; i < 5; i++ {
		InsertUsage(d, &UsageRecord{
			UpstreamID: &uid, UpstreamName: "u", Model: "m",
			InFormat: "openai", UpFormat: "openai", TotalTokens: i + 1, Status: "ok",
		})
	}
	for i := 0; i < 2; i++ {
		InsertUsage(d, &UsageRecord{
			UpstreamID: &uid, UpstreamName: "u", Model: "other",
			InFormat: "openai", UpFormat: "openai", TotalTokens: i + 1, Status: "ok",
		})
	}
	records, total, err := UsageRecordsList(d, 1, 10, "m")
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 {
		t.Fatalf("filtered total=%d want 5", total)
	}
	if len(records) != 5 {
		t.Fatalf("filtered len=%d want 5", len(records))
	}
	for _, r := range records {
		if r.Model != "m" {
			t.Fatalf("filtered row has model %q, want m", r.Model)
		}
	}
	// 分页在筛选后的结果上进行
	page2, total2, _ := UsageRecordsList(d, 2, 3, "m")
	if total2 != 5 || len(page2) != 2 {
		t.Fatalf("filtered page 2: total=%d len=%d want 5/2", total2, len(page2))
	}
	// 不存在的模型返回空列表而不是错误
	none, totalNone, err := UsageRecordsList(d, 1, 10, "missing")
	if err != nil || totalNone != 0 || len(none) != 0 {
		t.Fatalf("missing model: err=%v total=%d len=%d", err, totalNone, len(none))
	}
	// 空字符串 = 不过滤，与无参调用一致
	all, totalAll, err := UsageRecordsList(d, 1, 10, "")
	if err != nil || totalAll != 7 || len(all) != 7 {
		t.Fatalf("empty model: err=%v total=%d len=%d want nil/7/7", err, totalAll, len(all))
	}
}

// TestUsageModels 模型筛选下拉框的选项：usage_records 里出现过的模型去重
// 有序返回（含历史模型——旧记录也要能被筛出来）。
func TestUsageModels(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	for _, m := range []string{"b-model", "a-model", "b-model", "c-model"} {
		if err := InsertUsage(d, &UsageRecord{
			UpstreamID: &uid, UpstreamName: "u", Model: m,
			InFormat: "openai", UpFormat: "openai", TotalTokens: 1, Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}
	}
	models, err := UsageModels(d)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a-model", "b-model", "c-model"}
	if len(models) != len(want) {
		t.Fatalf("models=%v want %v", models, want)
	}
	for i := range want {
		if models[i] != want[i] {
			t.Fatalf("models=%v want %v", models, want)
		}
	}
	// 空库返回空列表而不是错误
	d2 := testDB(t)
	empty, err := UsageModels(d2)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty db: err=%v models=%v", err, empty)
	}
}

func TestSumTokens(t *testing.T) {
	d := testDB(t)
	uid, _ := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "k", Format: "openai"})
	k, _ := CreateExtKey(d, "l", "", 0, 0, 0, nil)

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	yesterday := dayStart.Add(-24 * time.Hour)
	tomorrow := dayStart.Add(24 * time.Hour)

	// today, ext key
	InsertUsage(d, &UsageRecord{ExtKeyID: &k.ID, UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 100, Status: "ok"})
	// today, ext key again
	InsertUsage(d, &UsageRecord{ExtKeyID: &k.ID, UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 30, Status: "ok"})
	// yesterday, ext key (should be excluded from today's window)
	InsertUsage(d, &UsageRecord{ExtKeyID: &k.ID, UpstreamID: &uid, UpstreamName: "u", Model: "m",
		InFormat: "openai", UpFormat: "openai", TotalTokens: 999, Status: "ok", CreatedAt: yesterday})

	// ext key, today window
	got, err := SumTokens(d, &k.ID, nil, dayStart, tomorrow)
	if err != nil {
		t.Fatal(err)
	}
	if got != 130 {
		t.Fatalf("ext key day sum=%d want 130", got)
	}
	// upstream, today window
	got, err = SumTokens(d, nil, &uid, dayStart, tomorrow)
	if err != nil {
		t.Fatal(err)
	}
	if got != 130 {
		t.Fatalf("upstream day sum=%d want 130", got)
	}
	// upstream, yesterday-only window should exclude today's rows
	got, err = SumTokens(d, nil, &uid, yesterday, dayStart)
	if err != nil {
		t.Fatal(err)
	}
	if got != 999 {
		t.Fatalf("upstream yesterday sum=%d want 999", got)
	}
	// both nil -> 0, no error
	got, err = SumTokens(d, nil, nil, dayStart, tomorrow)
	if err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Fatalf("nil filter sum=%d want 0", got)
	}
}

// TestUsageSummaryByGroupKeyName 按 key 汇总展示密钥名称而非 id：名称关联自
// ext_keys（软删除的行保留，历史用量照样显示名称），名称为空或 key 不存在的
// 记录回退 #id，连 id 都没有的旧记录显示 —；分组仍按 ext_key_id：同名（软删
// 后重建）的 key 不合并成一行，且每行带 ext_key_id 供客户端区分同名行。
func TestUsageSummaryByGroupKeyName(t *testing.T) {
	d := testDB(t)
	named, _ := CreateExtKey(d, "my-app", "", 0, 0, 0, nil)
	unnamed, _ := CreateExtKey(d, "", "", 0, 0, 0, nil)
	gone, _ := CreateExtKey(d, "gone-key", "", 0, 0, 0, nil)
	orphan := int64(9999)

	insert := func(extKeyID *int64, total int) {
		t.Helper()
		if err := InsertUsage(d, &UsageRecord{ExtKeyID: extKeyID, UpstreamName: "u", Model: "m",
			InFormat: "openai", UpFormat: "openai", TotalTokens: total, Status: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	insert(&named.ID, 10)
	insert(&named.ID, 20)
	insert(&unnamed.ID, 5)
	insert(&gone.ID, 4)
	insert(&orphan, 7)
	insert(nil, 3)
	if err := DeleteExtKey(d, gone.ID); err != nil {
		t.Fatal(err)
	}
	// 软删释放名称后重建同名 key：新旧两行 group_key 相同，靠 ext_key_id 区分
	reborn, err := CreateExtKey(d, "gone-key", "", 0, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	insert(&reborn.ID, 8)

	sums, err := UsageSummaryByGroup(d, "key", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 6 {
		t.Fatalf("groups=%+v want 6", sums)
	}
	byID := func(id int64) *UsageSummary {
		for i := range sums {
			if sums[i].ExtKeyID != nil && *sums[i].ExtKeyID == id {
				return &sums[i]
			}
		}
		return nil
	}
	if s := byID(named.ID); s == nil || s.GroupKey != "my-app" || s.RequestCount != 2 || s.TotalTokens != 30 {
		t.Fatalf("named group=%+v", s)
	}
	if s := byID(gone.ID); s == nil || s.GroupKey != "gone-key" || s.RequestCount != 1 || s.TotalTokens != 4 {
		t.Fatalf("soft-deleted key should keep its name: %+v", s)
	}
	if s := byID(reborn.ID); s == nil || s.GroupKey != "gone-key" || s.RequestCount != 1 || s.TotalTokens != 8 {
		t.Fatalf("recreated same-name key must stay a separate row: %+v", s)
	}
	if s := byID(unnamed.ID); s == nil || s.GroupKey != fmt.Sprintf("#%d", unnamed.ID) || s.TotalTokens != 5 {
		t.Fatalf("empty name should fall back to #id: %+v", s)
	}
	if s := byID(orphan); s == nil || s.GroupKey != "#9999" || s.TotalTokens != 7 {
		t.Fatalf("unknown key should fall back to #id: %+v", s)
	}
	var noKey *UsageSummary
	for i := range sums {
		if sums[i].ExtKeyID == nil {
			noKey = &sums[i]
		}
	}
	if noKey == nil || noKey.GroupKey != "—" || noKey.TotalTokens != 3 {
		t.Fatalf("record without key id: %+v", noKey)
	}

	// 改名随关联即时生效（用量记录不存名称快照）
	if err := UpdateExtKey(d, named.ID, "renamed", "", true, 0, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	sums, err = UsageSummaryByGroup(d, "key", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var renamed *UsageSummary
	for i := range sums {
		if sums[i].ExtKeyID != nil && *sums[i].ExtKeyID == named.ID {
			renamed = &sums[i]
		}
	}
	if renamed == nil || renamed.GroupKey != "renamed" || renamed.TotalTokens != 30 {
		t.Fatalf("rename not reflected: %+v", sums)
	}
}

// 含夏令时拨快的窗口：天数必须按日历日数，不能按 end.Sub(start)/24h 截断。
// 2026-03-08 美国东部拨快 1 小时，2026-03-01→2026-03-16 只有 359 小时，
// 旧算法 359/24=14 会把最新一天（03-15）从结果里丢掉。
func TestUsageDailyStatsAcrossDST(t *testing.T) {
	// time.Local 是进程级状态：本包测试不跑 t.Parallel，临时换区安全，
	// 但用完必须换回。
	old := time.Local
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	time.Local = loc
	t.Cleanup(func() { time.Local = old })

	d := testDB(t)
	out, err := UsageDailyStats(d, 0, "2026-03-01", "2026-03-15")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 15 {
		t.Fatalf("days=%d want 15 calendar days across the DST transition", len(out))
	}
	if got := out[len(out)-1].Day.Format("2006-01-02"); got != "2026-03-15" {
		t.Fatalf("last day=%s, want 2026-03-15 (newest day dropped)", got)
	}
}
