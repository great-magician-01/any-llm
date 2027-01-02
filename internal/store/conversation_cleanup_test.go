package store

import (
	"reflect"
	"testing"
	"time"
)

func TestConvRetentionCutoff(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "march keeps february and march",
			now:  time.Date(2026, 3, 15, 10, 30, 0, 0, time.Local),
			want: time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local),
		},
		{
			name: "january rolls back to previous december",
			now:  time.Date(2026, 1, 31, 23, 59, 0, 0, time.Local),
			want: time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local),
		},
		{
			name: "december",
			now:  time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local),
			want: time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local),
		},
	}
	for _, tc := range cases {
		if got := convRetentionCutoff(tc.now); !got.Equal(tc.want) {
			t.Errorf("%s: cutoff=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestExpiredConvShards(t *testing.T) {
	cutoff := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	shards := []string{
		"conversation_records_2026_04",
		"conversation_records_2026_03",
		"conversation_records_2026_02", // 截止月本身保留
		"conversation_records_2026_01",
		"conversation_records_2025_12",
		"conversation_sessions_2025_12", // 会话聚合分表不归本清理管
		"conversation_records",          // 存量历史分表永不处理
	}
	got := expiredConvShards(shards, cutoff)
	want := []string{"conversation_records_2026_01", "conversation_records_2025_12"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expiredConvShards=%v want %v", got, want)
	}
}

func TestCleanupConversationRecordsSQLiteNoop(t *testing.T) {
	d := testDB(t)
	truncated, err := CleanupConversationRecords(d, time.Now())
	if err != nil {
		t.Fatalf("sqlite cleanup: %v", err)
	}
	if len(truncated) != 0 {
		t.Fatalf("sqlite cleanup truncated=%v, want none", truncated)
	}
}
