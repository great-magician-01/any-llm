package adminapi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
)

type fakeRuntimeMetrics struct {
	value store.RuntimeMetrics
}

func (f fakeRuntimeMetrics) RuntimeMetrics(time.Time) store.RuntimeMetrics { return f.value }

func TestMetricsMergesHistoryConfigurationAndRuntime(t *testing.T) {
	a, d := setupAPI(t)
	uid1, _ := store.CreateUpstream(d, &store.Upstream{Name: "busy", BaseURL: "b", APIKey: "k", Format: "openai", MaxConcurrent: 5})
	uid2, _ := store.CreateUpstream(d, &store.Upstream{Name: "idle", BaseURL: "b", APIKey: "k", Format: "openai", MaxConcurrent: 0})
	for _, rec := range []*store.UsageRecord{
		{UpstreamID: &uid1, UpstreamName: "busy", Model: "m", Status: "ok", DurationMs: 100, CreatedAt: time.Now()},
		{UpstreamID: &uid1, UpstreamName: "busy", Model: "m", Status: "error", DurationMs: 300, CreatedAt: time.Now()},
	} {
		if err := store.InsertUsage(d, rec); err != nil {
			t.Fatal(err)
		}
	}
	until := time.Now().Add(45 * time.Second)
	a.runtime = fakeRuntimeMetrics{value: store.RuntimeMetrics{
		Upstreams: []store.ConcurrencyMetric{{UpstreamID: uid1, InFlight: 3, Limit: 5}, {UpstreamID: uid2, InFlight: 1, Limit: 0}},
		Cooldowns: []store.CooldownMetric{{UpstreamID: uid1, Model: "m", Until: until, RemainingMS: 45000}},
	}}

	w := doAliasReq(t, a, "GET", "/api/admin/metrics?window=1h", nil)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got store.GatewayMetrics
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.RequestCount != 2 || got.ErrorCount != 1 || got.ErrorRate != 0.5 || got.P95DurationMS != 300 {
		t.Fatalf("totals=%+v", got)
	}
	if len(got.Upstreams) != 2 {
		t.Fatalf("upstreams=%+v", got.Upstreams)
	}
	byName := make(map[string]store.UpstreamMetrics)
	for _, u := range got.Upstreams {
		byName[u.UpstreamName] = u
	}
	busy := byName["busy"]
	if busy.RequestCount != 2 || busy.InFlight != 3 || busy.MaxConcurrent != 5 || busy.CoolingCount != 1 {
		t.Fatalf("busy=%+v", busy)
	}
	idle := byName["idle"]
	if idle.UpstreamID != uid2 || idle.RequestCount != 0 || idle.InFlight != 1 || idle.MaxConcurrent != 0 {
		t.Fatalf("idle=%+v", idle)
	}
	if len(got.Cooldowns) != 1 || got.Cooldowns[0].UpstreamName != "busy" || got.Cooldowns[0].RemainingMS != 45000 {
		t.Fatalf("cooldowns=%+v", got.Cooldowns)
	}
}

func TestMetricsRejectsInvalidWindow(t *testing.T) {
	a, _ := setupAPI(t)
	w := doAliasReq(t, a, "GET", "/api/admin/metrics?window=7d", nil)
	if w.Code != 400 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
