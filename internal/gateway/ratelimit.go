package gateway

import (
	"sync"
	"time"

	"github.com/great-magician-01/any-llm/internal/store"
)

// rpmWindowSize 滑动窗口长度：窗口内已计数的请求达到上限即拒绝新请求，
// 随时间推移旧请求自然滑出、名额恢复（不是固定整分钟清零的跳变口径）。
const rpmWindowSize = time.Minute

// rpmLimiter 按 key 的每分钟请求数上限（纯内存滑动窗口，进程重启清零，与并发
// 信号量、故障缓存同为 Gateway 级）。每请求从鉴权到的 key 行重新读上限，管理端
// 改限后下一个请求即生效；上限调小后，窗口里已记录的请求继续占名额直到自然
// 滑出——已发生的请求不可撤销，与 token 限额「超限即拒」的口径一致。
//
// 被拒的请求不打上游、不记 usage（检查点在鉴权之后、任何派发之前）。
type rpmLimiter struct {
	mu sync.Mutex
	// 按 key ID 一个窗口。map 规模不超过「设过上限且有过流量」的 key 数
	// （key 由管理员手工管理，量级小）；key 删除后请求在鉴权阶段就被拒，
	// 条目只保留至多 limit 个旧时刻，不再增长。
	wins map[int64][]time.Time
}

func newRPMLimiter() *rpmLimiter {
	return &rpmLimiter{wins: make(map[int64][]time.Time)}
}

// allow 判定 key 的本次请求是否放行：窗口内已计数达到上限则拒绝（本次不计数）；
// 放行时把本次请求时刻记入窗口。RPMLimit <= 0 表示不限，直接放行且不留痕
// （不给 map 制造死条目）。now 由调用方传入，便于测试边界。
func (l *rpmLimiter) allow(k *store.ExtKey, now time.Time) bool {
	if k.RPMLimit <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	times := l.wins[k.ID]
	// 清出滑出窗口的旧时刻。
	cutoff := now.Add(-rpmWindowSize)
	keep := 0
	for keep < len(times) && !times[keep].After(cutoff) {
		keep++
	}
	times = times[keep:]
	if len(times) >= k.RPMLimit {
		l.wins[k.ID] = times
		return false
	}
	l.wins[k.ID] = append(times, now)
	return true
}
