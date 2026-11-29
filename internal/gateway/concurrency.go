package gateway

import (
	"sort"
	"sync"

	"github.com/great-magician-01/any-llm/internal/store"
)

// concManager 跟踪各上游的在途请求数：有上限的上游按 ID 使用一个信号量
// （带缓冲 channel 实现），另用 inFlight 对所有上游（含不限并发）独立计数。
// 容量取自请求解析到的上游行的 MaxConcurrent——网关每请求重新读库，管理端
// 改上限后下一个请求即生效。上限变化时整体重建信号量：旧信号量上未结束的
// 请求仍释放回旧通道，故调低上限的瞬间在途数可能短暂超过新上限（不抢占中断
// 在途请求）；inFlight 不受重建影响，监控快照始终展示真实总数。
type concManager struct {
	mu       sync.Mutex
	sems     map[int64]*concSem
	inFlight map[int64]int
}

type concSem struct {
	limit int
	ch    chan struct{}
}

func newConcManager() *concManager {
	return &concManager{sems: make(map[int64]*concSem), inFlight: make(map[int64]int)}
}

// tryAcquire 尝试为上游占一个并发槽，不阻塞：满则立即失败，调用方故障转移到
// 下一候选或回 429（与 token 限额「超限即拒」的口径一致）。MaxConcurrent <= 0
// 表示不限，直接成功但仍计数。成功时返回释放函数；释放幂等，重复调用是空操作。
// 流式请求的槽位持有到上游流结束（连接存活期间都占并发数），非流式持有到
// Call 返回（响应体已完整读取）。
func (m *concManager) tryAcquire(u *store.Upstream) (release func(), ok bool) {
	if u.MaxConcurrent <= 0 {
		m.addInFlight(u.ID)
		var once sync.Once
		return func() { once.Do(func() { m.removeInFlight(u.ID) }) }, true
	}
	m.mu.Lock()
	s := m.sems[u.ID]
	if s == nil || s.limit != u.MaxConcurrent {
		s = &concSem{limit: u.MaxConcurrent, ch: make(chan struct{}, u.MaxConcurrent)}
		m.sems[u.ID] = s
	}
	m.mu.Unlock()
	select {
	case s.ch <- struct{}{}:
	default:
		return nil, false
	}
	m.addInFlight(u.ID)
	var once sync.Once
	return func() {
		once.Do(func() {
			<-s.ch
			m.removeInFlight(u.ID)
		})
	}, true
}

func (m *concManager) addInFlight(id int64) {
	m.mu.Lock()
	m.inFlight[id]++
	m.mu.Unlock()
}

func (m *concManager) removeInFlight(id int64) {
	m.mu.Lock()
	m.inFlight[id]--
	m.mu.Unlock()
}

// snapshot 返回所有出现过调用的上游状态（含已释放完的零值），调用方再与当前
// 配置合并。排序保证接口与测试输出稳定。
func (m *concManager) snapshot() []store.ConcurrencyMetric {
	m.mu.Lock()
	ids := make(map[int64]bool, len(m.inFlight)+len(m.sems))
	for id := range m.inFlight {
		ids[id] = true
	}
	for id := range m.sems {
		ids[id] = true
	}
	out := make([]store.ConcurrencyMetric, 0, len(ids))
	for id := range ids {
		metric := store.ConcurrencyMetric{UpstreamID: id, InFlight: m.inFlight[id]}
		if sem := m.sems[id]; sem != nil {
			metric.Limit = sem.limit
		}
		out = append(out, metric)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].UpstreamID < out[j].UpstreamID })
	return out
}
