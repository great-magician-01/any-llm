package gateway

import (
	"errors"
	"sync"
	"time"

	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

// keyCooldownTTL 上游 key 触发 429 后的冷却时长：期间该 key 被跳过，到期自动
// 恢复参与尝试（与失败候选的 failureCacheTTL 同为 60 秒，但粒度是单把 key）。
const keyCooldownTTL = 60 * time.Second

// upstreamKeyRef 冷却是按「上游 + key 行 ID」定位的：key 行 ID 全局唯一，但带上
// upstreamID 让隐式 key（ID=0 的历史无 key 上游）互相不串。
type upstreamKeyRef struct {
	upstreamID int64
	keyID      int64
}

// keyCooldown 记录各上游 key 最近一次 429 后的冷却截止时刻（纯内存态，进程
// 重启即清空，与并发信号量、故障缓存同为 Gateway 级）。条目惰性过期：冷却
// 结束后的下一次尝试若仍 429 会重新冷却一个 TTL。
type keyCooldown struct {
	mu    sync.Mutex
	ttl   time.Duration
	until map[upstreamKeyRef]time.Time
}

func newKeyCooldown() *keyCooldown {
	return &keyCooldown{ttl: keyCooldownTTL, until: make(map[upstreamKeyRef]time.Time)}
}

// mark 把某把 key 冷却一个 TTL（ttl 字段供测试缩短，0 回落默认 60s）。keyID<=0
// 的隐式 key 不记录：没有稳定行 ID，且历史单 key 上游走原有重试语义。
func (c *keyCooldown) mark(upstreamID, keyID int64, now time.Time) {
	if keyID <= 0 {
		return
	}
	ttl := c.ttl
	if ttl <= 0 {
		ttl = keyCooldownTTL
	}
	c.mu.Lock()
	if c.until == nil {
		c.until = make(map[upstreamKeyRef]time.Time)
	}
	c.until[upstreamKeyRef{upstreamID: upstreamID, keyID: keyID}] = now.Add(ttl)
	c.mu.Unlock()
}

// down 报告某把 key 当前是否在冷却期；顺带惰性清理已到期的条目，避免 map 随
// 「上游×key」组合只增不减。
func (c *keyCooldown) down(upstreamID, keyID int64, now time.Time) bool {
	if keyID <= 0 {
		return false
	}
	ref := upstreamKeyRef{upstreamID: upstreamID, keyID: keyID}
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.until[ref]
	if !ok {
		return false
	}
	if now.Before(until) {
		return true
	}
	delete(c.until, ref)
	return false
}

// isMultiKeyUpstream 报告该上游是否配置了多把 key 行（含已禁用的行）：只有这种
// 上游启用 key 轮换与 429 后单 key 冷却。单 key（或历史无 key）上游保持原有
// 「同候选退避重试，耗尽后故障转移」语义不变。
func isMultiKeyUpstream(u *store.Upstream) bool { return len(u.Keys) > 1 }

// availableUpstreamKeys 返回该上游当前可尝试的 key 列表（按配置顺序）：
//   - 未配置 key 行的历史上游：退化为单个隐式 key（沿用 u.APIKey，ID=0，无
//     限额、不参与冷却），保持原有行为；
//   - 否则只保留 enabled 的 key；多 key 上游再跳过处于 60s 429 冷却内的 key。
//
// cooling 为本次因冷却被跳过的 key 数（用于没有可用 key 时的错误文案）。
func (g *Gateway) availableUpstreamKeys(u *store.Upstream, now time.Time) (keys []store.UpstreamKey, cooling int) {
	if len(u.Keys) == 0 {
		return []store.UpstreamKey{{UpstreamID: u.ID, APIKey: u.APIKey, Enabled: true}}, 0
	}
	multi := isMultiKeyUpstream(u)
	for _, k := range u.Keys {
		if !k.Enabled {
			continue
		}
		if multi && g.keys.down(u.ID, k.ID, now) {
			cooling++
			continue
		}
		keys = append(keys, k)
	}
	return keys, cooling
}

// filterUsableUpstreamKeys 在候选 key 上逐把检查 key 级 token 限额：超限的跳过
// （记日志并保留第一条 limitError 给「全部超限」响应）；DB 错误原样返回由调用
// 方写 500。返回的 keys 保持配置顺序。
func (g *Gateway) filterUsableUpstreamKeys(u *store.Upstream, keys []store.UpstreamKey) (usable []store.UpstreamKey, firstLimit *limitError, err error) {
	usable = make([]store.UpstreamKey, 0, len(keys))
	for i := range keys {
		k := keys[i]
		e := g.checkUpstreamKeyLimits(&k)
		if e == nil {
			usable = append(usable, k)
			continue
		}
		le, ok := e.(*limitError)
		if !ok {
			return nil, nil, e
		}
		logger.Info("upstream key skipped: token limit exceeded",
			"upstream", u.Name, "upstream_key_id", k.ID,
			"scope", le.scope, "used", le.used, "limit", le.limit)
		if firstLimit == nil {
			firstLimit = le
		}
	}
	return usable, firstLimit, nil
}

// keyUnavailableMessage 组装「该上游没有可用 key」的客户端错误文案：冷却中与
// 全部禁用分开说，便于排查。
func keyUnavailableMessage(u *store.Upstream, cooling int) string {
	if cooling > 0 {
		return "all API keys for upstream '" + u.Name + "' are cooling down, please retry later"
	}
	return "no enabled API key for upstream '" + u.Name + "'"
}

// withAPIKey 返回换上指定 key 的上游浅拷贝（供 upstream.Client.Call 设置认证头）。
// 与 effectiveUpstream 同理：只改 string 字段，slice 字段共享只读。
func withAPIKey(u *store.Upstream, k store.UpstreamKey) *store.Upstream {
	c := *u
	c.APIKey = k.APIKey
	return &c
}

// upstreamKeyIDPtr 把 key 转成 usage_records.upstream_key_id 的写入值：隐式
// 无 key 上游（ID<=0）与「尚未选 key 就失败」的记录写 nil。
func upstreamKeyIDPtr(k store.UpstreamKey) *int64 {
	if k.ID <= 0 {
		return nil
	}
	id := k.ID
	return &id
}

// isRateLimitError 报告错误是否为上游 429（限额/限流）。多 key 轮换只看 429：
// 其它可重试错误保持原有退避重试语义。
func isRateLimitError(err error) bool {
	var ue *upstream.UpstreamError
	return errors.As(err, &ue) && ue.StatusCode == 429
}
