package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// migrateUpstreamKeys 把旧库（upstream_keys 为空 / 该上游没有 key 行）的
// upstreams.api_key 回填成第一把 key；空 api_key 的上游不种；已有软删 key 行的
// 上游不重种；重复启动幂等。
func TestMigrateUpstreamKeysBackfillsLegacyAPIKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	d, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO upstreams (name, base_url, api_key, format) VALUES ('legacy','https://x','sk-old','openai')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO upstreams (name, base_url, api_key, format) VALUES ('keyless','https://x','','openai')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO upstreams (name, base_url, api_key, format) VALUES ('deleted-keys','https://x','sk-mirror','openai')`); err != nil {
		t.Fatal(err)
	}
	var deletedID int64
	if err := d.QueryRow(`SELECT id FROM upstreams WHERE name='deleted-keys'`).Scan(&deletedID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO upstream_keys (upstream_id, api_key, is_active) VALUES (?, 'sk-dead', 0)`, deletedID); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	assertMigrated := func(d *sql.DB) {
		t.Helper()
		var legacyID, keylessID int64
		if err := d.QueryRow(`SELECT id FROM upstreams WHERE name='legacy'`).Scan(&legacyID); err != nil {
			t.Fatal(err)
		}
		if err := d.QueryRow(`SELECT id FROM upstreams WHERE name='keyless'`).Scan(&keylessID); err != nil {
			t.Fatal(err)
		}
		var key string
		var enabled, active, daily, monthly, n int
		if err := d.QueryRow(`SELECT api_key, enabled, is_active, daily_token_limit, monthly_token_limit FROM upstream_keys WHERE upstream_id=?`, legacyID).Scan(&key, &enabled, &active, &daily, &monthly); err != nil {
			t.Fatalf("legacy key backfill missing: %v", err)
		}
		if key != "sk-old" || enabled != 1 || active != 1 || daily != 0 || monthly != 0 {
			t.Fatalf("backfilled key=%q enabled=%d active=%d limits=%d/%d", key, enabled, active, daily, monthly)
		}
		if err := d.QueryRow(`SELECT COUNT(*) FROM upstream_keys WHERE upstream_id=?`, legacyID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("legacy keys count=%d want 1 (idempotent)", n)
		}
		if err := d.QueryRow(`SELECT COUNT(*) FROM upstream_keys WHERE upstream_id=?`, keylessID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("keyless upstream must not get a seeded key, got %d", n)
		}
		// 已有（软删）key 行的上游不重种，避免管理员清空 key 后重启又冒出来。
		if err := d.QueryRow(`SELECT COUNT(*) FROM upstream_keys WHERE upstream_id=?`, deletedID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("upstream with soft-deleted key row must not be re-seeded, count=%d", n)
		}
	}

	for round := 1; round <= 2; round++ {
		conn, err := OpenSQLite(path)
		if err != nil {
			t.Fatalf("reopen round %d: %v", round, err)
		}
		assertMigrated(conn)
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
