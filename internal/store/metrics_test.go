package store

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestGatewayMetricsAtAggregatesLatencyErrorsAndTrend(t *testing.T) {
	d := testDB(t)
	uid1, _ := CreateUpstream(d, &Upstream{Name: "u1", BaseURL: "b", APIKey: "k", Format: "openai"})
	uid2, _ := CreateUpstream(d, &Upstream{Name: "u2", BaseURL: "b", APIKey: "k", Format: "openai"})
	now := time.Date(2026, 11, 29, 13, 32, 0, 0, time.Local)
	from := now.Add(-15 * time.Minute).Truncate(30 * time.Second)

	insert := func(id int64, name, status string, durationMS int64, at time.Time) {
		t.Helper()
		if err := InsertUsage(d, &UsageRecord{
			UpstreamID: &id, UpstreamName: name, Model: "m", InFormat: "openai", UpFormat: "openai",
			Status: status, DurationMs: durationMS, CreatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	insert(uid1, "u1", "ok", 50, from.Add(5*time.Second))
	insert(uid1, "u1", "error", 150, from.Add(15*time.Second))
	insert(uid1, "u1", "ok", 1200, from.Add(35*time.Second))
	insert(uid2, "u2", "error", 300, from.Add(45*time.Second))
	insert(uid2, "u2", "error", 10001, from.Add(75*time.Second))
	// 左闭右开：窗口前与 now 恰好的记录都不计入。
	insert(uid1, "u1", "ok", 999999, from.Add(-time.Second))
	insert(uid1, "u1", "ok", 999999, now)

	got, err := GatewayMetricsAt(d, "15m", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Window != "15m" || !got.From.Equal(from) || !got.To.Equal(now) {
		t.Fatalf("window=%q from=%s to=%s", got.Window, got.From, got.To)
	}
	if got.RequestCount != 5 || got.OkCount != 2 || got.ErrorCount != 3 {
		t.Fatalf("totals=%+v", got)
	}
	if math.Abs(got.ErrorRate-0.6) > 1e-9 || math.Abs(got.AvgDurationMS-2340.2) > 1e-9 {
		t.Fatalf("error_rate=%v avg=%v", got.ErrorRate, got.AvgDurationMS)
	}
	if got.P50DurationMS != 300 || got.P95DurationMS != 10001 || got.P99DurationMS != 10001 {
		t.Fatalf("percentiles=(%d,%d,%d)", got.P50DurationMS, got.P95DurationMS, got.P99DurationMS)
	}
	wantHistogram := []int{1, 2, 0, 0, 1, 0, 0, 1}
	if len(got.Histogram) != len(wantHistogram) {
		t.Fatalf("histogram len=%d", len(got.Histogram))
	}
	for i, want := range wantHistogram {
		if got.Histogram[i].Count != want {
			t.Errorf("histogram[%d]=%d want %d", i, got.Histogram[i].Count, want)
		}
	}
	if got.Histogram[len(got.Histogram)-1].UpperMS != 0 {
		t.Fatal("last latency bucket should be open-ended")
	}
	if len(got.Trend) != 31 {
		t.Fatalf("trend len=%d want 31", len(got.Trend))
	}
	var trendRequests, trendErrors int
	for _, p := range got.Trend {
		trendRequests += p.RequestCount
		trendErrors += p.ErrorCount
	}
	if trendRequests != 5 || trendErrors != 3 {
		t.Fatalf("trend totals requests=%d errors=%d", trendRequests, trendErrors)
	}
	if got.Trend[0].RequestCount != 2 || got.Trend[1].RequestCount != 2 || got.Trend[2].RequestCount != 1 {
		t.Fatalf("trend first buckets=%+v", got.Trend[:3])
	}
	if len(got.Upstreams) != 2 {
		t.Fatalf("upstreams=%+v", got.Upstreams)
	}
	// 按调用量降序：u1 在前。
	u1 := got.Upstreams[0]
	if u1.UpstreamID != uid1 || u1.RequestCount != 3 || u1.ErrorCount != 1 ||
		u1.P50DurationMS != 150 || u1.P95DurationMS != 1200 || math.Abs(u1.AvgDurationMS-1400.0/3) > 1e-9 {
		t.Fatalf("u1=%+v", u1)
	}
	u2 := got.Upstreams[1]
	if u2.UpstreamID != uid2 || u2.RequestCount != 2 || u2.ErrorRate != 1 || u2.P50DurationMS != 300 || u2.P95DurationMS != 10001 {
		t.Fatalf("u2=%+v", u2)
	}
}

func TestGatewayMetricsAtDefaultsAndRejectsUnknownWindow(t *testing.T) {
	d := testDB(t)
	now := time.Date(2026, 11, 29, 13, 32, 0, 0, time.Local)
	got, err := GatewayMetricsAt(d, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Window != "1h" || got.RequestCount != 0 || len(got.Trend) != 31 || len(got.Histogram) != 8 {
		t.Fatalf("default metrics=%+v", got)
	}
	if got.Upstreams == nil || got.Cooldowns == nil || got.Trend == nil || got.Histogram == nil {
		t.Fatal("empty slices must remain non-nil for JSON")
	}
	if _, err := GatewayMetricsAt(d, "7d", now); !errors.Is(err, ErrInvalidMetricsWindow) {
		t.Fatalf("invalid window err=%v", err)
	}
}
