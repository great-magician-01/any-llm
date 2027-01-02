package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/great-magician-01/any-llm/internal/db"
)

// conversation_records 月分表的保留清理。
//
// 规则：以本地时间 now 所在月为基准，保留「当月 + 上月」，清空更早月份的
// 月分表。例如 3 月执行时 cutoff 为 2 月 1 日，清空 1 月及更早的月分表，
// 2 月与 3 月保留。每次只按整月清理，不做按行/按天的精细裁剪。
//
// 只 TRUNCATE 月分表、不 DROP：分表本身保留下来，注册缓存不需要变动，
// 读路径（列表/详情/计数）照常扇出到空表，分表存在过的痕迹也在。
// 存量历史分表 conversation_records 与 conversation_sessions_* 一律不碰。
//
// 由 cmd/any-llm 的后台循环在启动时与跨月后调用（幂等，可重复执行）。

// convRetentionCutoff 返回保留截止月：now 所在月的上一个月的 1 日 00:00
// （本地时区）。月份键早于该月的月分表会被清空。
func convRetentionCutoff(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, now.Location())
}

// expiredConvShards 从分表清单里挑出应清空的 conversation_records 月分表，
// 保持原顺序（新→旧）：跳过历史分表（不是月分表）与非月分表名，只保留月份
// 键严格早于 cutoff 所在月的月分表。
func expiredConvShards(shards []string, cutoff time.Time) []string {
	cutoffKey := cutoff.Format("2006-01")
	var out []string
	for _, name := range shards {
		if name == convBaseTable || !convShards.nameRe.MatchString(name) {
			continue
		}
		if convShards.nameToKey(name) < cutoffKey {
			out = append(out, name)
		}
	}
	return out
}

// CleanupConversationRecords 按保留策略清空过期的 conversation_records 月分表：
// 保留 now 所在月与上一个月，清空更早月份（3 月 → 清 1 月及之前）。
// 返回本次实际被清空的表名（新→旧）。分表只 TRUNCATE 不删除；历史分表
// conversation_records 与所有 conversation_sessions 分表不在范围内。
// 已空的过期分表会被跳过（分表清空后仍留在清单里，重启/下轮会再次选中）。
// SQLite 没有归档分表，直接返回空。
func CleanupConversationRecords(d *sql.DB, now time.Time) ([]string, error) {
	if !db.DialectOf(d).SupportsConversationArchive() {
		return nil, nil
	}
	shards, err := convShardSnapshot(d)
	if err != nil {
		return nil, fmt.Errorf("conversation shards: %w", err)
	}
	var truncated []string
	var errs []error
	for _, name := range expiredConvShards(shards, convRetentionCutoff(now)) {
		empty, err := convShardEmpty(d, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("check %s: %w", name, err))
			continue
		}
		if empty {
			continue
		}
		// TRUNCATE 保留表结构与索引，只清数据；与 EnsureConversationShard 的
		// DDL 一样直接走 *sql.DB（不经过 writer 的写队列）——它只清旧月份，
		// 与写入当月的插入互不冲突。
		if _, err := d.Exec("TRUNCATE TABLE " + db.QuoteIdent(d, name)); err != nil {
			errs = append(errs, fmt.Errorf("truncate %s: %w", name, err))
			continue
		}
		truncated = append(truncated, name)
	}
	return truncated, errors.Join(errs...)
}

// convShardEmpty 判断分表是否为空（有一行即非空，LIMIT 1 最多读一行）。
func convShardEmpty(d *sql.DB, table string) (bool, error) {
	var one int
	err := d.QueryRow("SELECT 1 FROM " + table + " LIMIT 1").Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return false, err
}
