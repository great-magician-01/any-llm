package gateway

import (
	"context"
	"errors"
	"time"

	"github.com/great-magician-01/any-llm/internal/upstream"
)

// defaultRetryDelays 是每个候选的固定退避序列：首次调用失败后等待 3 秒，
// 第一次重试失败后等待 10 秒；第二次重试仍失败才故障转移或返回异常。
var defaultRetryDelays = [...]time.Duration{3 * time.Second, 10 * time.Second}

// retryableUpstreamError 只把真正的传输/响应读取失败、429 和 5xx 视为可重试。
// 本地编解码错误、其它 HTTP 状态以及客户端主动取消都不做同候选重试。
func retryableUpstreamError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}
	var ue *upstream.UpstreamError
	if errors.As(err, &ue) {
		return ue.StatusCode == 429 || ue.StatusCode >= 500 && ue.StatusCode <= 599
	}
	var te *upstream.TransportError
	return errors.As(err, &te)
}

// retryDelay 返回本次失败后的退避时长。attempt 从 0 开始，0 表示首次调用。
func (g *Gateway) retryDelay(ctx context.Context, attempt int, err error) (time.Duration, bool) {
	if attempt < 0 || attempt >= len(g.retryDelays) || !retryableUpstreamError(ctx, err) {
		return 0, false
	}
	return g.retryDelays[attempt], true
}

// waitRetryBackoff 等待下一次重试；客户端断开时立即返回 false。流式请求传入
// keepalive/ping 后，退避期间仍按原节奏发送保活帧，不会因 3/10 秒等待而静默。
func waitRetryBackoff(ctx context.Context, delay time.Duration, keepalive *time.Ticker, ping func()) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	var ticks <-chan time.Time
	if keepalive != nil {
		ticks = keepalive.C
	}
	for {
		select {
		case <-timer.C:
			// 计时与取消同时就绪时优先取消，不能再多发起一次上游调用。
			return ctx.Err() == nil
		case <-ticks:
			if ping != nil {
				ping()
			}
		case <-ctx.Done():
			return false
		}
	}
}
