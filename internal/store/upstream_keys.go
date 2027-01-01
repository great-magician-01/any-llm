package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
)

// ValidateUpstreamKeys 校验一个上游的 key 列表：日/月限额不得为负；同一上游内
// 不允许出现两把完全相同的非空 key（重复配置只会让轮换原地打转，且会让按 key
// 聚合的用量口径产生歧义）。错误信息不带 key 明文。
func ValidateUpstreamKeys(keys []UpstreamKey) error {
	seen := make(map[string]bool, len(keys))
	for i, k := range keys {
		if k.DailyTokenLimit < 0 {
			return fmt.Errorf("keys[%d]: daily_token_limit must be >= 0", i)
		}
		if k.MonthlyTokenLimit < 0 {
			return fmt.Errorf("keys[%d]: monthly_token_limit must be >= 0", i)
		}
		if k.APIKey != "" {
			if seen[k.APIKey] {
				return fmt.Errorf("keys[%d]: duplicate api_key", i)
			}
			seen[k.APIKey] = true
		}
	}
	return nil
}

// primaryAPIKey 取主 key（第一把启用且非空的 key，退而求其次取第一把非空 key）。
// upstreams.api_key 列保留这个镜像值，供历史单 key 路径（旧配置导出、余额轮询、
// 连通性测试等只读一个 key 的调用方）使用；网关多 key 轮换走 Keys 列表。
func primaryAPIKey(keys []UpstreamKey) string {
	for _, k := range keys {
		if k.Enabled && k.APIKey != "" {
			return k.APIKey
		}
	}
	for _, k := range keys {
		if k.APIKey != "" {
			return k.APIKey
		}
	}
	return ""
}

// loadKeysForUpstreams 为一组上游批量装载活跃 key（按配置顺序：sort_order, id）
// 并回填主 key 镜像。调用方持有的 *Upstream 指针会被原地填充 Keys（始终非 nil
// 空切片，JSON 编码成 [] 而不是 null）。keys 表体量小，按整表活跃行一次查出再
// 按 upstream_id 分发，避免管理端列表的 N+1 查询。
func loadKeysForUpstreams(d *sql.DB, ups []*Upstream) error {
	if len(ups) == 0 {
		return nil
	}
	byID := make(map[int64]*Upstream, len(ups))
	for _, u := range ups {
		u.Keys = make([]UpstreamKey, 0)
		byID[u.ID] = u
	}
	rows, err := d.Query(db.Rebind(d, `SELECT id, upstream_id, api_key, enabled, daily_token_limit, monthly_token_limit, created_at, updated_at
		FROM upstream_keys WHERE is_active = 1 ORDER BY upstream_id, sort_order, id`))
	if err != nil {
		return fmt.Errorf("load upstream keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k UpstreamKey
		var enabled int
		if err := rows.Scan(&k.ID, &k.UpstreamID, &k.APIKey, &enabled, &k.DailyTokenLimit, &k.MonthlyTokenLimit, &k.CreatedAt, &k.UpdatedAt); err != nil {
			return fmt.Errorf("scan upstream key: %w", err)
		}
		k.Enabled = enabled != 0
		if u := byID[k.UpstreamID]; u != nil {
			u.Keys = append(u.Keys, k)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load upstream keys rows: %w", err)
	}
	for _, u := range ups {
		if len(u.Keys) > 0 {
			u.APIKey = primaryAPIKey(u.Keys)
		}
	}
	return nil
}

// loadUpstreamKeys 装载单个上游的 key 列表（GetUpstreamByID / GetUpstreamByName
// 等单行读路径使用）。
func loadUpstreamKeys(d *sql.DB, u *Upstream) error {
	return loadKeysForUpstreams(d, []*Upstream{u})
}

// activeUpstreamKeys 在事务内读取某上游当前的活跃 key 行（按配置顺序）。
func activeUpstreamKeys(tx *sql.Tx, d *sql.DB, upstreamID int64) ([]UpstreamKey, error) {
	rows, err := tx.Query(db.Rebind(d, `SELECT id, upstream_id, api_key, enabled, daily_token_limit, monthly_token_limit, created_at, updated_at
		FROM upstream_keys WHERE upstream_id = ? AND is_active = 1 ORDER BY sort_order, id`), upstreamID)
	if err != nil {
		return nil, fmt.Errorf("load active upstream keys: %w", err)
	}
	defer rows.Close()
	out := make([]UpstreamKey, 0)
	for rows.Next() {
		var k UpstreamKey
		var enabled int
		if err := rows.Scan(&k.ID, &k.UpstreamID, &k.APIKey, &enabled, &k.DailyTokenLimit, &k.MonthlyTokenLimit, &k.CreatedAt, &k.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan active upstream key: %w", err)
		}
		k.Enabled = enabled != 0
		out = append(out, k)
	}
	return out, rows.Err()
}

// sameUpstreamKeys 报告两份 key 列表在「会影响写库结果的字段」上是否一致
// （ID、密钥、启用、日/月限额与顺序；忽略时间戳等只读字段）。UpdateUpstream
// 用它区分「调用方只改了旧版 APIKey 字段、Keys 原样带回来」与「调用方确实改了
// Keys 列表」，前者把 APIKey 的修改落到主 key 上，后者以 Keys 为准。
func sameUpstreamKeys(a, b []UpstreamKey) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].APIKey != b[i].APIKey ||
			a[i].Enabled != b[i].Enabled ||
			a[i].DailyTokenLimit != b[i].DailyTokenLimit ||
			a[i].MonthlyTokenLimit != b[i].MonthlyTokenLimit {
			return false
		}
	}
	return true
}

// syncUpstreamKeys 把上游的活跃 key 集合精确同步为 keys（数组顺序即配置顺序，
// sort_order 重写为 0..n-1）：
//   - 先按 ID 匹配现有活跃行（管理端编辑保留行 ID，key 级用量统计不因改限额/
//     改名而清零）；无 ID 的条目（配置导入、脚本调用）按相同 api_key 复用旧行；
//   - 未匹配的条目插入新行，未出现在 keys 里的旧行软删（历史 usage_records 仍
//     关联得到它，行不会被物理删除）；
//   - 匹配成功并新插入的 ID 会写回 keys 元素的 ID 字段（调用方切片原地更新）。
//
// 必须在调用方开启的事务内执行：上游行与 key 列表要么一起生效要么一起回滚。
func syncUpstreamKeys(tx *sql.Tx, d *sql.DB, upstreamID int64, keys []UpstreamKey) error {
	existing, err := activeUpstreamKeys(tx, d, upstreamID)
	if err != nil {
		return err
	}
	now := time.Now()
	used := make(map[int64]bool, len(existing))
	for i := range keys {
		k := &keys[i]
		match := int64(0)
		if k.ID > 0 {
			for _, ex := range existing {
				if ex.ID == k.ID && !used[ex.ID] {
					match = ex.ID
					break
				}
			}
		}
		if match == 0 && k.APIKey != "" {
			for _, ex := range existing {
				if !used[ex.ID] && ex.APIKey == k.APIKey {
					match = ex.ID
					break
				}
			}
		}
		if match > 0 {
			used[match] = true
			k.ID = match
			k.UpstreamID = upstreamID
			if _, err := tx.Exec(db.Rebind(d, `UPDATE upstream_keys SET api_key=?, enabled=?, daily_token_limit=?, monthly_token_limit=?, sort_order=?, updated_at=? WHERE id=? AND upstream_id=?`),
				k.APIKey, b2i(k.Enabled), k.DailyTokenLimit, k.MonthlyTokenLimit, i, now, match, upstreamID); err != nil {
				return fmt.Errorf("update upstream key %d: %w", match, err)
			}
			continue
		}
		id, err := db.InsertReturningIDTx(tx, d, `INSERT INTO upstream_keys (upstream_id, api_key, enabled, daily_token_limit, monthly_token_limit, sort_order, is_active, created_at, updated_at) VALUES (?,?,?,?,?,?,1,?,?) RETURNING id`,
			upstreamID, k.APIKey, b2i(k.Enabled), k.DailyTokenLimit, k.MonthlyTokenLimit, i, now, now)
		if err != nil {
			return fmt.Errorf("insert upstream key: %w", err)
		}
		k.ID = id
		k.UpstreamID = upstreamID
		used[id] = true
	}
	for _, ex := range existing {
		if used[ex.ID] {
			continue
		}
		if _, err := tx.Exec(db.Rebind(d, `UPDATE upstream_keys SET is_active=0, updated_at=? WHERE id=? AND upstream_id=?`), now, ex.ID, upstreamID); err != nil {
			return fmt.Errorf("soft-delete upstream key %d: %w", ex.ID, err)
		}
	}
	return nil
}
