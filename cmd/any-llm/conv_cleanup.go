package main

import (
	"database/sql"
	"strings"
	"sync"
	"time"

	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
)

// convRetentionCheckInterval 是检查月份是否变化的周期。清理只会在跨月后
// 触发（启动时另跑一次补跑），因此检查本身只是比较月份字符串，代价可忽略；
// TRUNCATE 在最迟一个周期后执行。
const convRetentionCheckInterval = time.Hour

// startConvRetentionLoop 启动对话归档月分表的保留清理循环，返回幂等的停止
// 函数（关闭循环并等待其退出）。启动时立即跑一次（覆盖停机期间跨过的月
// 份），之后按周期检查本地月份是否变化，跨月即清理。
//
// 仅清理 conversation_records_YYYY_MM 中早于「上月」的分表（TRUNCATE，
// 保留空表与注册缓存）；存量历史分表 conversation_records 与
// conversation_sessions_* 不在范围内。失败只记日志，下个周期/下次启动重试。
func startConvRetentionLoop(d *sql.DB) func() {
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lastMonth := ""
		run := func() {
			now := time.Now()
			month := now.Format("2006-01")
			if month == lastMonth {
				return
			}
			truncated, err := store.CleanupConversationRecords(d, now)
			if err != nil {
				// 不记 lastMonth：失败的表下个周期继续重试（已清空的会被跳过）。
				logger.Warn("conversation shard cleanup failed", "err", err)
			} else {
				lastMonth = month
			}
			if len(truncated) > 0 {
				logger.Info("conversation shards truncated", "shards", strings.Join(truncated, ","))
			}
		}
		run()
		ticker := time.NewTicker(convRetentionCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				run()
			case <-stopCh:
				return
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stopCh)
			<-done
		})
	}
}
