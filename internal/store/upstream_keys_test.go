package store

import (
	"testing"
	"time"
)

func TestUpstreamKeysLifecycle(t *testing.T) {
	d := testDB(t)
	id, err := CreateUpstream(d, &Upstream{Name: "mk", BaseURL: "b", Format: "openai", Keys: []UpstreamKey{
		{APIKey: "k1", Enabled: true, DailyTokenLimit: 10, MonthlyTokenLimit: 20},
		{APIKey: "k2", Enabled: false},
		{APIKey: "k3", Enabled: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	u, err := GetUpstreamByID(d, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Keys) != 3 {
		t.Fatalf("keys len=%d want 3", len(u.Keys))
	}
	for i, want := range []struct {
		key     string
		enabled bool
		daily   int
		monthly int
	}{
		{"k1", true, 10, 20}, {"k2", false, 0, 0}, {"k3", true, 0, 0},
	} {
		k := u.Keys[i]
		if k.APIKey != want.key || k.Enabled != want.enabled || k.DailyTokenLimit != want.daily || k.MonthlyTokenLimit != want.monthly {
			t.Fatalf("keys[%d]=%+v want %+v", i, k, want)
		}
		if k.ID <= 0 || k.UpstreamID != id {
			t.Fatalf("keys[%d] id/upstream=%d/%d not populated", i, k.ID, k.UpstreamID)
		}
	}
	if u.APIKey != "k1" {
		t.Fatalf("APIKey mirror=%q want k1 (first enabled key)", u.APIKey)
	}
	k1ID, k2ID, k3ID := u.Keys[0].ID, u.Keys[1].ID, u.Keys[2].ID

	// 所有读路径都带 keys
	if byName, _ := GetUpstreamByName(d, "mk"); len(byName.Keys) != 3 {
		t.Fatalf("GetUpstreamByName keys=%d", len(byName.Keys))
	}
	if list, _ := ListUpstreams(d, nil); len(list) != 1 || len(list[0].Keys) != 3 {
		t.Fatalf("ListUpstreams keys=%+v", list)
	}
	if named, _ := ListUpstreamsByName(d, "mk"); len(named) != 1 || len(named[0].Keys) != 3 {
		t.Fatalf("ListUpstreamsByName keys=%+v", named)
	}

	// 更新：重排、保留 ID、改限额、新增、省略的 k2 被软删。
	u.Keys = []UpstreamKey{
		{ID: k3ID, APIKey: "k3", Enabled: true, DailyTokenLimit: 5, MonthlyTokenLimit: 6},
		{APIKey: "k4", Enabled: true, DailyTokenLimit: 1, MonthlyTokenLimit: 2},
		{ID: k1ID, APIKey: "k1", Enabled: true, DailyTokenLimit: 11, MonthlyTokenLimit: 12},
	}
	if err := UpdateUpstream(d, u); err != nil {
		t.Fatal(err)
	}
	got, _ := GetUpstreamByID(d, id)
	if len(got.Keys) != 3 {
		t.Fatalf("after update keys=%+v", got.Keys)
	}
	if got.Keys[0].ID != k3ID || got.Keys[0].APIKey != "k3" || got.Keys[0].DailyTokenLimit != 5 || got.Keys[0].MonthlyTokenLimit != 6 {
		t.Fatalf("reordered key3=%+v want id=%d limits 5/6", got.Keys[0], k3ID)
	}
	if got.Keys[1].APIKey != "k4" || got.Keys[1].ID <= 0 || got.Keys[1].ID == k1ID || got.Keys[1].ID == k3ID {
		t.Fatalf("new key4=%+v", got.Keys[1])
	}
	if got.Keys[2].ID != k1ID || got.Keys[2].DailyTokenLimit != 11 || got.Keys[2].MonthlyTokenLimit != 12 {
		t.Fatalf("key1 after update=%+v want id=%d limits 11/12", got.Keys[2], k1ID)
	}
	if got.APIKey != "k3" {
		t.Fatalf("mirror after reorder=%q want k3", got.APIKey)
	}
	var active int
	if err := d.QueryRow(`SELECT is_active FROM upstream_keys WHERE id=?`, k2ID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatalf("omitted key k2 should be soft-deleted, is_active=%d", active)
	}

	// 删除上游：活跃 key 一并软删。
	if err := DeleteUpstream(d, id); err != nil {
		t.Fatal(err)
	}
	var activeKeys int
	if err := d.QueryRow(`SELECT COUNT(*) FROM upstream_keys WHERE upstream_id=? AND is_active=1`, id).Scan(&activeKeys); err != nil {
		t.Fatal(err)
	}
	if activeKeys != 0 {
		t.Fatalf("active keys after DeleteUpstream=%d want 0", activeKeys)
	}
}

func TestUpstreamKeysLegacyAPIKeyUpdate(t *testing.T) {
	d := testDB(t)
	id, err := CreateUpstream(d, &Upstream{Name: "u", BaseURL: "b", APIKey: "old", Format: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := GetUpstreamByID(d, id)
	if len(u.Keys) != 1 || u.Keys[0].APIKey != "old" || !u.Keys[0].Enabled || u.Keys[0].DailyTokenLimit != 0 {
		t.Fatalf("legacy create keys=%+v", u.Keys)
	}
	oldID := u.Keys[0].ID
	// 旧版调用点：Get 之后只改 APIKey 再全量保存，必须落到主 key 上且保留行 ID。
	u.APIKey = "new"
	if err := UpdateUpstream(d, u); err != nil {
		t.Fatal(err)
	}
	got, _ := GetUpstreamByID(d, id)
	if len(got.Keys) != 1 || got.Keys[0].APIKey != "new" || got.Keys[0].ID != oldID || got.APIKey != "new" {
		t.Fatalf("legacy APIKey update got keys=%+v mirror=%q (want id=%d new)", got.Keys, got.APIKey, oldID)
	}

	// 多 key 上游只改旧版 APIKey：更新第一把启用 key，其余 key 不动。
	id2, err := CreateUpstream(d, &Upstream{Name: "m", BaseURL: "b", Format: "openai", Keys: []UpstreamKey{
		{APIKey: "a", Enabled: true}, {APIKey: "b", Enabled: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := GetUpstreamByID(d, id2)
	m.APIKey = "a2"
	if err := UpdateUpstream(d, m); err != nil {
		t.Fatal(err)
	}
	gm, _ := GetUpstreamByID(d, id2)
	if len(gm.Keys) != 2 || gm.Keys[0].APIKey != "a2" || gm.Keys[1].APIKey != "b" || gm.APIKey != "a2" {
		t.Fatalf("multi-key legacy APIKey update keys=%+v mirror=%q", gm.Keys, gm.APIKey)
	}
}

func TestUpstreamKeysValidation(t *testing.T) {
	d := testDB(t)
	cases := []struct {
		name string
		keys []UpstreamKey
	}{
		{"negative daily", []UpstreamKey{{APIKey: "a", Enabled: true, DailyTokenLimit: -1}}},
		{"negative monthly", []UpstreamKey{{APIKey: "a", Enabled: true, MonthlyTokenLimit: -1}}},
		{"duplicate api key", []UpstreamKey{{APIKey: "dup", Enabled: true}, {APIKey: "dup", Enabled: false}}},
	}
	for i, tc := range cases {
		if _, err := CreateUpstream(d, &Upstream{Name: "bad" + string(rune('a'+i)), BaseURL: "b", Format: "openai", Keys: tc.keys}); err == nil {
			t.Fatalf("%s: create must fail", tc.name)
		}
	}
	// 空列表是合法状态（历史无 key 上游）：写库成功且读回空列表非 nil。
	id, err := CreateUpstream(d, &Upstream{Name: "empty", BaseURL: "b", Format: "openai", Keys: []UpstreamKey{}})
	if err != nil {
		t.Fatal(err)
	}
	u, err := GetUpstreamByID(d, id)
	if err != nil {
		t.Fatal(err)
	}
	if u.Keys == nil || len(u.Keys) != 0 || u.APIKey != "" {
		t.Fatalf("empty keys got %+v mirror=%q", u.Keys, u.APIKey)
	}
}

func TestAliasTargetsCarryUpstreamKeys(t *testing.T) {
	d := testDB(t)
	uid, err := CreateUpstream(d, &Upstream{Name: "a", BaseURL: "b", Format: "openai", Keys: []UpstreamKey{
		{APIKey: "k1", Enabled: true}, {APIKey: "k2", Enabled: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateAlias(d, &ModelAlias{Name: "al", Bindings: []AliasBinding{{UpstreamID: uid, ModelName: "m"}}}); err != nil {
		t.Fatal(err)
	}
	found, targets, err := ResolveAliasTargets(d, "al", time.Now())
	if err != nil || !found || len(targets) != 1 {
		t.Fatalf("found=%v targets=%+v err=%v", found, targets, err)
	}
	if len(targets[0].Upstream.Keys) != 2 || targets[0].Upstream.Keys[0].APIKey != "k1" || targets[0].Upstream.Keys[1].APIKey != "k2" {
		t.Fatalf("alias target keys=%+v", targets[0].Upstream.Keys)
	}
}

func TestSumKeyTokensByWindow(t *testing.T) {
	d := testDB(t)
	now := time.Now()
	dayStart, dayEnd, _, _ := TokenWindows(now)
	insert := func(keyID int64, total int, at time.Time) {
		t.Helper()
		kid := keyID
		if err := InsertUsage(d, &UsageRecord{
			UpstreamKeyID: &kid, UpstreamName: "u", Model: "m", InFormat: "openai", UpFormat: "openai",
			TotalTokens: total, PromptTokens: total, Status: "ok", CreatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	insert(11, 10, now)
	insert(11, 5, now)
	insert(11, 100, dayStart.Add(-time.Hour))
	insert(12, 7, now)
	got, err := SumKeyTokens(d, 11, dayStart, dayEnd)
	if err != nil {
		t.Fatal(err)
	}
	if got != 15 {
		t.Fatalf("SumKeyTokens key11 today=%d want 15 (old record and other key excluded)", got)
	}
	got, _ = SumKeyTokens(d, 12, dayStart, dayEnd)
	if got != 7 {
		t.Fatalf("SumKeyTokens key12=%d want 7", got)
	}
	got, _ = SumKeyTokens(d, 99, dayStart, dayEnd)
	if got != 0 {
		t.Fatalf("SumKeyTokens missing key=%d want 0", got)
	}
}
