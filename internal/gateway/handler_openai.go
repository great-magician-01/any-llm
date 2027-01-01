package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/great-magician-01/any-llm/internal/logger"
	"github.com/great-magician-01/any-llm/internal/store"
	"github.com/great-magician-01/any-llm/internal/translate"
	"github.com/great-magician-01/any-llm/internal/translate/anthropic"
	"github.com/great-magician-01/any-llm/internal/translate/openai"
	"github.com/great-magician-01/any-llm/internal/translate/responses"
	"github.com/great-magician-01/any-llm/internal/upstream"
)

// concurrencyLimitMessage 是全部候选都因上游并发上限被跳过时的 429 文案，
// 非流式与流式两条路径共用（SDK 会据此自动重试）。
const concurrencyLimitMessage = "upstream concurrency limit reached, please retry later"

// logConcurrencySkip 记录一次因上游并发上限被跳过的候选：非流式失败转移、
// 流式预占、流式失败转移三处共用同一组日志字段。
func logConcurrencySkip(msg string, i int, t *store.AliasTarget) {
	logger.Info(msg, "alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "max_concurrent", t.Upstream.MaxConcurrent)
}

// dispatch 按候选链依次尝试调用上游。直连路由是单候选的特例；别名路由可含
// 多个候选，可重试失败先在原候选上退避重试，耗尽后故障转移到下一个候选。
// 每次实际调用的成败都各自记一条 usage（PG 下各归档一条对话记录）。
//
// 故障冷却：别名链中的非末尾候选发生可缓存失败（failureCacheable）后进入
// 60 秒冷却，期间被直接跳过（见 failure_cache.go），冷却期后首个请求充当探测。
// 最后一个候选始终实际调用：直连路由因此不受冷却影响，别名链末尾失败也返回
// 本次真实上游异常，而不是合成的冷却错误。
//
// 多格式上游：每个候选先经 effectiveUpstream 按入站端点格式解析实际使用的
// 端点——命中附加端点则原生直通（零转译），否则用主格式走 IR 转译（与单格式
// 上游行为一致）。usage / 对话归档的 up_format 记实际生效的格式。
func (g *Gateway) dispatch(w http.ResponseWriter, r *http.Request, inFormat string, key *store.ExtKey, targets []store.AliasTarget, body []byte) {
	first := targets[0]
	logger.Info("completion request",
		"key_id", key.ID,
		"key_label", key.Label,
		"upstream", first.Upstream.Name,
		"upstream_format", first.Upstream.Format,
		"effective_format", effectiveUpstream(first.Upstream, inFormat).Format,
		"model", first.ModelName,
		"candidates", len(targets),
		"in_format", inFormat,
		"stream", bodyHasStream(body),
	)
	irReq, err := decodeInbound(body, inFormat)
	if err != nil {
		WriteError(w, 400, inFormat, "failed to decode request: "+err.Error(), "invalid_request_error")
		g.recordUsage(key, first.Upstream, nil, first.ModelName, inFormat, translate.Usage{}, false, 0, 0, "error", usageFailure{code: 400, body: "failed to decode request: " + err.Error()})
		return
	}
	irReq.Model = first.ModelName

	// 对话归档（仅 PG）：在 responses session 合并 irReq 之前快照请求 IR，
	// 各次候选调用的 newConvCtx 共用这份快照。
	reqIRJSON := g.snapshotRequestIR(irReq)

	var sess *sessionCtx
	var prevRespID string
	if inFormat == "responses" {
		sess = &sessionCtx{respID: responses.NewID(), input: irReq.Messages}
		if pid, _ := irReq.Extra["previous_response_id"].(string); pid != "" {
			prevRespID = pid
			hist, ok, err := g.sessions.Get(pid)
			if err != nil {
				WriteError(w, 500, inFormat, "session lookup failed: "+err.Error(), "internal_error")
				g.recordUsage(key, first.Upstream, nil, first.ModelName, inFormat, translate.Usage{}, false, 0, 0, "error", usageFailure{code: 500, body: "session lookup failed: " + err.Error()})
				g.newConvCtx(r, key, first.Upstream, first.ModelName, inFormat, reqIRJSON, irReq.Stream, body, convInfo{}).finish("error", translate.Usage{}, nil)
				return
			}
			if !ok {
				WriteError(w, 400, inFormat, "unknown previous_response_id: "+pid, "invalid_previous_response_id")
				g.recordUsage(key, first.Upstream, nil, first.ModelName, inFormat, translate.Usage{}, false, 0, 0, "error", usageFailure{code: 400, body: "unknown previous_response_id: " + pid})
				g.newConvCtx(r, key, first.Upstream, first.ModelName, inFormat, reqIRJSON, irReq.Stream, body, convInfo{}).finish("error", translate.Usage{}, nil)
				return
			}
			sess.prev = hist
			// 注意拷贝：避免 append 复写 hist 底层数组
			merged := make([]translate.Message, 0, len(hist)+len(irReq.Messages))
			merged = append(merged, hist...)
			merged = append(merged, irReq.Messages...)
			irReq.Messages = merged
		}
		// 会话字段不转发给上游
		delete(irReq.Extra, "previous_response_id")
		delete(irReq.Extra, "store")
	}

	// 会话聚合视图：从请求头 / metadata / responses 链提取会话 id。
	// 全部未命中（zero）时写入侧零开销，行为与现状一致。
	conv := extractConversationID(r, irReq, prevRespID, sess)

	if irReq.Stream {
		g.handleStream(w, r, inFormat, key, targets, irReq, reqIRJSON, body, sess, conv)
		return
	}

	// 非流式：按序尝试候选；每个候选内按配置顺序尝试其可用 key。网络错误、
	// 5xx 先在原 key 上按固定退避重试，耗尽后才转移到下一个候选（与原有语义
	// 一致）。多 key 上游遇到 429：立即把命中的 key 冷却 60 秒并换下一把 key
	// （不退避等待）；key 级 token 限额超限的 key 直接跳过。全部失败回最后一个
	// 真实上游错误（或全部候选因限额/无可用 key 被跳过时的合成 429）。
	// 只有后面仍有候选可转移时才应用候选级故障冷却；最后一个候选始终实际调用，
	// 使单候选直连和别名链末尾都能拿到真实上游错误。
	var lastErr error
	var firstLimit *limitError
	var keyUnavailable string
	busy := 0
	down := 0
	noKey := 0
	quotaSkipped := 0
	now := time.Now()
	for i := range targets {
		t := &targets[i]
		if coolable(i, len(targets)) && g.fail.down(t, now) {
			down++
			logFailureSkip("candidate skipped: upstream in failure cooldown", i, t)
			continue
		}
		irReq.Model = t.ModelName
		eu := effectiveUpstream(t.Upstream, inFormat)
		multiKey := isMultiKeyUpstream(t.Upstream)
		// 每把 key 每次请求最多尝试一次：候选开始时按配置顺序取定 enabled
		// 且未在 429 冷却中的 key，随后逐把检查 key 级 token 限额。
		rawKeys, cooling := g.availableUpstreamKeys(t.Upstream, now)
		if len(rawKeys) == 0 {
			noKey++
			if keyUnavailable == "" {
				keyUnavailable = keyUnavailableMessage(t.Upstream, cooling)
			}
			logger.Info("candidate skipped: no available upstream API key",
				"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "cooling_keys", cooling)
			continue
		}
		candidateAttempted := false
	keyLoop:
		for _, upKey := range rawKeys {
			keyLimitErr := g.checkUpstreamKeyLimits(&upKey)
			if keyLimitErr != nil {
				if le, ok := keyLimitErr.(*limitError); ok {
					logger.Info("candidate key skipped: token limit exceeded",
						"alias_candidate", i, "upstream", t.Upstream.Name, "upstream_key_id", upKey.ID,
						"model", t.ModelName, "scope", le.scope, "used", le.used, "limit", le.limit)
					if firstLimit == nil {
						firstLimit = le
					}
					continue
				}
				logger.Error("gateway: check upstream key token limits DB error", "upstream", t.Upstream.Name, "upstream_key_id", upKey.ID, "err", keyLimitErr)
				WriteError(w, 500, inFormat, "failed to check upstream key token limits: "+keyLimitErr.Error(), "internal_error")
				return
			}
			candidateAttempted = true
			keyID := upstreamKeyIDPtr(upKey)
			for attempt := 0; ; attempt++ {
				release, ok := g.conc.tryAcquire(t.Upstream)
				if !ok {
					// 并发已满按候选只计一次；重试等待期间不持有槽位，重新获取失败
					// 时沿用原有候选跳过/最终 429 规则，且未发起调用不记 usage。
					busy++
					logConcurrencySkip("candidate skipped: upstream concurrency limit reached", i, t)
					break keyLoop
				}
				rec := g.newConvCtx(r, key, eu, t.ModelName, inFormat, reqIRJSON, false, body, conv)
				callStart := time.Now()
				result, err := g.client.Call(r.Context(), withAPIKey(eu, upKey), irReq, r.Header)
				// 非流式 Call 返回时上游响应体已完整读取，立即释放并发槽。
				release()
				callDur := time.Since(callStart)
				if err != nil {
					if isRateLimitError(err) && multiKey {
						// 多 key 上游：429 只冷却这一把 key 并立即换下一把，不把整个
						// 候选打进 failureCache（其它 key 可能完全健康）。
						g.keys.mark(t.Upstream.ID, upKey.ID, time.Now())
						failure := usageFailureFromError(err)
						if r.Context().Err() != nil {
							failure.body = "client disconnected before upstream call returned: " + failure.body
						}
						g.recordUsage(key, eu, keyID, t.ModelName, inFormat, translate.Usage{}, false, callDur, 0, "error", failure)
						rec.finish("error", translate.Usage{}, nil)
						lastErr = err
						if r.Context().Err() != nil {
							logger.Info("client gone before upstream call returned, aborting failover",
								"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName)
							return
						}
						logger.Warn("upstream key rate limited, switching to next key",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName,
							"upstream_key_id", upKey.ID, "err", err)
						break // 换下一把 key
					}
					// mark 内部 failureCacheable 已排除随客户端断开冒出的
					// context.Canceled，调用方主动终止不会把候选打进冷却。
					g.fail.mark(t, err, time.Now(), coolable(i, len(targets)))
					failure := usageFailureFromError(err)
					if r.Context().Err() != nil {
						failure.body = "client disconnected before upstream call returned: " + failure.body
					}
					g.recordUsage(key, eu, keyID, t.ModelName, inFormat, translate.Usage{}, false, callDur, 0, "error", failure)
					rec.finish("error", translate.Usage{}, nil)
					lastErr = err
					// 客户端已断开：结果无人消费，后续重试/候选也只会立即失败。
					if r.Context().Err() != nil {
						logger.Info("client gone before upstream call returned, aborting failover",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName)
						return
					}
					delay, retry := g.retryDelay(r.Context(), attempt, err)
					if retry {
						logger.Warn("candidate call failed, retrying",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName,
							"attempt", attempt+1, "next_attempt", attempt+2, "delay_ms", delay.Milliseconds(), "err", err)
						if !waitRetryBackoff(r.Context(), delay, nil, nil) {
							logger.Info("client gone during retry backoff, aborting failover",
								"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName)
							return
						}
						// 内层重试不查询 fail.down：首次失败写入的冷却只影响其它新请求，
						// 不能把当前请求自己的后续重试跳过。
						continue
					}
					if len(targets) > 1 {
						logger.Warn("candidate call failed, failing over", "alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "err", err)
					}
					break keyLoop
				}
				g.fail.clear(t)
				if sess != nil {
					result.Response.ID = sess.respID
				}
				g.handleNonStream(w, inFormat, result, key, eu, keyID, t.ModelName, sess, rec, callDur)
				return
			}
		}
		if !candidateAttempted {
			// 该候选的可用 key 全部被 key 级 token 限额跳过。
			quotaSkipped++
		}
	}
	if lastErr == nil {
		switch {
		case quotaSkipped > 0 && firstLimit != nil:
			WriteError(w, 429, inFormat, firstLimit.message, "rate_limit_error")
			return
		case noKey > 0:
			WriteError(w, 429, inFormat, keyUnavailable, "rate_limit_error")
			return
		case busy+down == len(targets):
			// 只有完全没有真实上游错误时才回合成的并发 429；若首次调用失败、
			// 后续重试又因并发占满而未发出，仍透传已经发生的真实上游异常。
			WriteError(w, 429, inFormat, concurrencyLimitMessage, "rate_limit_error")
			return
		}
		WriteError(w, 502, inFormat, "upstream call failed: no available upstream", "upstream_error")
		return
	}
	if ue, ok := lastErr.(*upstream.UpstreamError); ok {
		WriteError(w, ue.StatusCode, inFormat, ue.Message(), mapErrorType(inFormat, ue.StatusCode, ue.ErrorType()))
	} else {
		WriteError(w, 502, inFormat, "upstream call failed: "+lastErr.Error(), "upstream_error")
	}
}

func bodyHasStream(body []byte) bool {
	var probe struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &probe)
	return probe.Stream
}

func (g *Gateway) handleNonStream(w http.ResponseWriter, inFormat string, result *upstream.Result, key *store.ExtKey, u *store.Upstream, upKeyID *int64, realModel string, sess *sessionCtx, rec *convCtx, callDur time.Duration) {
	var out []byte
	var err error
	switch inFormat {
	case "anthropic":
		out, err = anthropic.EncodeResponse(result.Response)
	case "responses":
		out, err = responses.EncodeResponse(result.Response)
	default:
		out, err = openai.EncodeResponse(result.Response)
	}
	if err != nil {
		WriteError(w, 500, inFormat, "failed to encode response", "internal_error")
		logger.Error("non-stream encode failed", "in_format", inFormat, "err", err)
		g.recordUsage(key, u, upKeyID, realModel, inFormat, result.Response.Usage, false, callDur, 0, "error", usageFailure{code: 500, body: "failed to encode response: " + err.Error()})
		rec.finish("error", result.Response.Usage, result.Response)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
	if sess != nil {
		g.saveSession(sess, result.Response.Content)
	}
	usage := result.Usage()
	// 非流式响应整段到达：客户端能看到的「首字」就是完整响应，首字耗时与总耗时一致。
	g.recordUsage(key, u, upKeyID, realModel, inFormat, usage, false, callDur, callDur, "ok")
	// 非流式：发给客户端的原始字节就是 out。
	if rec != nil {
		rec.tee = &teeWriter{buf: bytes.NewBuffer(out)}
	}
	rec.finish("ok", usage, result.Response)
	logger.Info("completion done",
		"upstream", u.Name,
		"model", realModel,
		"stream", false,
		"input_tokens", usage.InputTokens,
		"output_tokens", usage.OutputTokens,
		"duration_ms", callDur.Milliseconds(),
		"status", "ok",
	)
}

// callWithKeepalive 在流式头部已 flush 后执行一次上游调用；等待期间按
// keepalive ticker 向客户端发 ping。clientGone=true 表示客户端上下文先结束
// （上游调用随 r.Context() 取消，带缓冲的 callCh 保证 goroutine 不泄漏）。
func (g *Gateway) callWithKeepalive(r *http.Request, keepalive *time.Ticker, writePing func(), u *store.Upstream, irReq *translate.Request, streamStart time.Time) (result *upstream.Result, err error, clientGone bool) {
	type callRet struct {
		result *upstream.Result
		err    error
	}
	callCh := make(chan callRet, 1)
	go func() {
		res, err := g.client.Call(r.Context(), u, irReq, r.Header)
		callCh <- callRet{res, err}
	}()
	for {
		select {
		case ret := <-callCh:
			if ret.err != nil {
				logger.Warn("upstream call returned with error", "elapsed_ms", time.Since(streamStart).Milliseconds(), "err", ret.err)
			} else {
				logger.Info("call returned", "elapsed_ms", time.Since(streamStart).Milliseconds())
			}
			return ret.result, ret.err, false
		case <-keepalive.C:
			writePing()
		case <-r.Context().Done():
			logger.Info("client context done (before call returned)", "elapsed_ms", time.Since(streamStart).Milliseconds())
			return nil, nil, true
		}
	}
}

// streamRun 聚合一次流式请求跨阶段共享的状态：handleStream 只做编排（建 run
// → 预占候选 → flush 头 → 首轮尝试 → 展开非流式响应或泵事件），其余阶段都是
// run 的方法，避免单函数五层嵌套 + goto 混排。
type streamRun struct {
	g         *Gateway
	w         http.ResponseWriter
	r         *http.Request
	flusher   http.Flusher
	inFormat  string
	key       *store.ExtKey
	targets   []store.AliasTarget
	irReq     *translate.Request
	reqIRJSON []byte
	body      []byte
	sess      *sessionCtx
	conv      convInfo

	streamStart time.Time
	keepalive   *time.Ticker
	writePing   func()
	tee         *teeWriter

	// 首轮候选尝试（firstPhase）的产出。
	result   *upstream.Result
	win      *store.AliasTarget
	winEff   *store.Upstream // 命中候选按入站格式解析后的生效端点（usage/错误透传用）
	winStart time.Time       // 命中候选的调用开始时刻，作为该次调用的计时起点
	// firstTok/firstTokSet 记录本次流首次产出模型输出相对 winStart 的耗时，
	// 供请求明细的「首字时间」使用（pump 中只量一次）。
	firstTok    time.Duration
	firstTokSet bool
	rec         *convCtx
	lastErr     error
	// winKey 命中候选实际使用的 key（成功后的 usage 记录写它的 upstream_key_id）。
	winKey store.UpstreamKey
	// 候选预占（flush 头部之前）失败时的原因快照：firstLimit 为第一条 key 级
	// 限额超限信息，keyUnavailable 为「无可用 key」文案，acquireErr 为限额检查
	// 的 DB 错误。handleStream 据此写头部前的干净 429/500。
	firstLimit     *limitError
	keyUnavailable string
	acquireErr     error
	// clientGone 表示首轮尝试期间客户端断开（上游调用随请求上下文取消），
	// 请求已按 error 记完档，不再写「全部候选失败」帧。
	clientGone bool
	// encoder 在命中候选确定后创建（此前只写过 keep-alive，无内容帧）。
	encoder streamEncoder

	// heldIdx/winRelease 管理并发槽：acquireCandidate 预占第一个可用候选，
	// firstPhase 失败转移时换槽（旧槽已先释放）；任何时刻至多持有一个，release
	// 幂等，handleStream 的 defer 兜底释放。
	heldIdx    int
	winRelease func()
	// heldKeys 是 acquireCandidate 为 heldIdx 候选算好的可用 key 列表（enabled、
	// 未在 429 冷却、未超 key 级限额），firstPhase 直接使用。
	heldKeys []store.UpstreamKey
}

// streamEncoder 是三种出站流式编码器的公共最小接口（网关按 inFormat 选择）。
type streamEncoder interface {
	Encode(evt *translate.StreamEvent) ([][]byte, error)
}

// release 释放当前持有的并发槽；幂等（tryAcquire 返回的释放函数内部是一次性）。
func (run *streamRun) release() {
	if run.winRelease != nil {
		run.winRelease()
		run.winRelease = nil
	}
}

func (g *Gateway) handleStream(w http.ResponseWriter, r *http.Request, inFormat string, key *store.ExtKey, targets []store.AliasTarget, irReq *translate.Request, reqIRJSON []byte, body []byte, sess *sessionCtx, conv convInfo) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, 500, inFormat, "streaming not supported", "internal_error")
		t := targets[0]
		g.recordUsage(key, t.Upstream, nil, t.ModelName, inFormat, translate.Usage{}, true, 0, 0, "error", usageFailure{code: 500, body: "streaming not supported"})
		g.newConvCtx(r, key, t.Upstream, t.ModelName, inFormat, reqIRJSON, true, body, conv).finish("error", translate.Usage{}, nil)
		return
	}
	run := &streamRun{
		g: g, w: w, r: r, flusher: flusher,
		inFormat: inFormat, key: key, targets: targets,
		irReq: irReq, reqIRJSON: reqIRJSON, body: body, sess: sess, conv: conv,
	}
	defer run.release()

	acquired := run.acquireCandidate()
	if !acquired {
		switch {
		case run.acquireErr != nil:
			logger.Error("gateway: check upstream key token limits DB error during stream acquire", "err", run.acquireErr)
			WriteError(w, 500, inFormat, "failed to check upstream key token limits: "+run.acquireErr.Error(), "internal_error")
		case run.firstLimit != nil:
			WriteError(w, 429, inFormat, run.firstLimit.message, "rate_limit_error")
		case run.keyUnavailable != "":
			WriteError(w, 429, inFormat, run.keyUnavailable, "rate_limit_error")
		default:
			// 所有可用候选都因并发占满被跳过（最后一个候选不会只因冷却被跳过）；
			// 至少一个是并发占满则维持 429（占满者很快释放，重试语义更合适）。
			WriteError(w, 429, inFormat, concurrencyLimitMessage, "rate_limit_error")
		}
		return
	}
	run.flushHeaders()
	run.keepalive = time.NewTicker(500 * time.Millisecond)
	defer run.keepalive.Stop()
	run.writePing = run.newPingWriter()

	run.firstPhase()
	if run.result == nil {
		if !run.clientGone {
			run.writeAllFailedFrame()
		}
		return
	}
	run.encoder = run.newOutboundEncoder()
	if run.expandFullResponse() {
		return
	}
	run.pump()
}

// acquireCandidate 在 flush 200 头部之前为候选预占并发槽——所有候选都满还能回
// 干净的 429（SDK 会自动重试）；一旦头部流出就只能写带内错误帧了。命中的槽位
// 供 firstPhase 的候选循环直接使用。只有非末尾候选会因故障冷却在占槽前跳过；
// 最后一个候选始终实际调用，以保留真实上游错误。
func (run *streamRun) acquireCandidate() bool {
	now := time.Now()
	for i := range run.targets {
		t := &run.targets[i]
		if coolable(i, len(run.targets)) && run.g.fail.down(t, now) {
			logFailureSkip("stream candidate skipped: upstream in failure cooldown", i, t)
			continue
		}
		rawKeys, cooling := run.g.availableUpstreamKeys(t.Upstream, now)
		if len(rawKeys) == 0 {
			if run.keyUnavailable == "" {
				run.keyUnavailable = keyUnavailableMessage(t.Upstream, cooling)
			}
			logger.Info("stream candidate skipped: no available upstream API key",
				"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "cooling_keys", cooling)
			continue
		}
		usable, firstLimit, err := run.g.filterUsableUpstreamKeys(t.Upstream, rawKeys)
		if err != nil {
			run.acquireErr = err
			return false
		}
		if len(usable) == 0 {
			if run.firstLimit == nil && firstLimit != nil {
				run.firstLimit = firstLimit
			}
			continue
		}
		if rel, ok := run.g.conc.tryAcquire(t.Upstream); ok {
			run.heldIdx = i
			run.winRelease = rel
			run.heldKeys = usable
			return true
		}
		logConcurrencySkip("stream candidate skipped: upstream concurrency limit reached", i, t)
	}
	return false
}

// flushHeaders 安装归档 tee、写 200 头并 flush。此后一切错误只能走带内错误帧。
func (run *streamRun) flushHeaders() {
	// 对话归档：flusher 断言之后安装 tee，捕获发给客户端的全部字节。
	// 多候选共享一个 tee（keep-alive 与后续帧都在同一缓冲），各次尝试创建的
	// rec 引用它。
	if run.reqIRJSON != nil {
		run.tee = newTeeWriter(run.w, convRawCap)
		run.w = run.tee
	}
	run.w.Header().Set("Content-Type", "text/event-stream")
	run.w.Header().Set("Cache-Control", "no-cache")
	run.w.Header().Set("X-Accel-Buffering", "no")
	run.w.WriteHeader(http.StatusOK)
	run.flusher.Flush()
	run.streamStart = time.Now()
	logger.Info("stream header flushed", "upstream", run.targets[0].Upstream.Name, "model", run.targets[0].ModelName, "candidates", len(run.targets))
}

// newPingWriter 返回 keep-alive 写入闭包：Anthropic 客户端发规范的 ping 事件
// 帧，其余格式发 SSE 注释行（严格 SDK 会忽略）。计数与耗时只进日志。
func (run *streamRun) newPingWriter() func() {
	pingCount := 0
	return func() {
		if run.inFormat == "anthropic" {
			if f, err := anthropic.EncodeStreamEvent(&translate.StreamEvent{Type: "ping"}); err == nil {
				run.w.Write(f)
			} else {
				logger.Warn("stream anthropic ping encode failed", "err", err)
			}
		} else {
			run.w.Write([]byte(": kp\n"))
		}
		run.flusher.Flush()
		pingCount++
		logger.Info("ping sent", "n", pingCount, "elapsed_ms", time.Since(run.streamStart).Milliseconds())
	}
}

// firstPhase 从预占成功的候选开始按序尝试，直到某次调用成功建立。每个候选内
// 按配置顺序尝试可用 key：多 key 上游遇到 429 立即冷却该 key（60 秒）并换下一
// 把 key，不退避等待；其它网络错误/5xx 以及单 key 上游的 429 仍在当前 key 上
// 按固定退避重试，耗尽后才转移。期间客户端只看到 keep-alive；一旦进入事件转发
// 阶段（有内容帧流出）就不再重试或转移。并发已满、处于故障冷却期的非末尾
// 候选、没有可用 key 或 key 全部超限的候选直接跳过。
// 客户端断开时置 clientGone 并返回（上游调用随请求上下文取消，不计入故障缓存）。
func (run *streamRun) firstPhase() {
	now := time.Now()
	for i := run.heldIdx; i < len(run.targets); i++ {
		t := &run.targets[i]
		var keys []store.UpstreamKey
		if i == run.heldIdx {
			// 预占阶段已算好可用 key 列表并持有一个并发槽。
			keys = run.heldKeys
		} else {
			if coolable(i, len(run.targets)) && run.g.fail.down(t, now) {
				logFailureSkip("stream candidate skipped: upstream in failure cooldown", i, t)
				continue
			}
			rawKeys, cooling := run.g.availableUpstreamKeys(t.Upstream, now)
			if len(rawKeys) == 0 {
				logger.Info("stream candidate skipped: no available upstream API key",
					"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "cooling_keys", cooling)
				continue
			}
			usable, _, err := run.g.filterUsableUpstreamKeys(t.Upstream, rawKeys)
			if err != nil {
				logger.Error("gateway: check upstream key token limits DB error during stream failover",
					"upstream", t.Upstream.Name, "err", err)
				continue
			}
			if len(usable) == 0 {
				continue
			}
			keys = usable
		}
		run.irReq.Model = t.ModelName
		eu := effectiveUpstream(t.Upstream, run.inFormat)
		multiKey := isMultiKeyUpstream(t.Upstream)
	keyLoop:
		for _, upKey := range keys {
			upKey := upKey
			keyID := upstreamKeyIDPtr(upKey)
			for attempt := 0; ; attempt++ {
				// 并发槽按次获取：预占阶段持有一个槽；失败/换 key/重试后都已释放，
				// 这里重新获取（失败后的退避等待不持有槽位）。
				if run.winRelease == nil {
					rel, ok := run.g.conc.tryAcquire(t.Upstream)
					if !ok {
						logConcurrencySkip("stream retry skipped: upstream concurrency limit reached", i, t)
						break keyLoop
					}
					run.winRelease = rel
				}
				run.rec = run.g.newConvCtx(run.r, run.key, eu, t.ModelName, run.inFormat, run.reqIRJSON, true, run.body, run.conv)
				if run.rec != nil {
					run.rec.tee = run.tee
				}
				callStart := time.Now()
				res, err, clientGone := run.g.callWithKeepalive(run.r, run.keepalive, run.writePing, withAPIKey(eu, upKey), run.irReq, run.streamStart)
				callDur := time.Since(callStart)
				if clientGone {
					run.release()
					run.clientGone = true
					run.g.recordUsage(run.key, eu, keyID, t.ModelName, run.inFormat, translate.Usage{}, true, callDur, 0, "error", usageFailure{body: "client disconnected before upstream call returned"})
					run.rec.finish("error", translate.Usage{}, nil)
					logger.Info("completion done",
						"upstream", t.Upstream.Name, "model", t.ModelName, "stream", true,
						"input_tokens", 0, "output_tokens", 0, "status", "error", "reason", "client_gone_before_call_done",
					)
					return
				}
				if err != nil {
					run.release()
					run.lastErr = err
					if isRateLimitError(err) && multiKey {
						// 多 key 上游：429 只冷却这把 key 并立即换下一把 key。
						run.g.keys.mark(t.Upstream.ID, upKey.ID, time.Now())
					} else {
						run.g.fail.mark(t, err, time.Now(), coolable(i, len(run.targets)))
					}
					failure := usageFailureFromError(err)
					if run.r.Context().Err() != nil {
						failure.body = "client disconnected before upstream call returned: " + failure.body
					}
					run.g.recordUsage(run.key, eu, keyID, t.ModelName, run.inFormat, translate.Usage{}, true, callDur, 0, "error", failure)
					run.rec.finish("error", translate.Usage{}, nil)
					// 上游错误与客户端断开可能同时就绪；此时不得再重试或故障转移，
					// 也不能向已经断开的客户端补写全部失败帧。
					if run.r.Context().Err() != nil {
						run.clientGone = true
						logger.Info("client context done before stream retry/failover",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName)
						logger.Info("completion done",
							"upstream", t.Upstream.Name, "model", t.ModelName, "stream", true,
							"input_tokens", 0, "output_tokens", 0, "status", "error", "reason", "client_gone_before_call_done",
						)
						return
					}
					if isRateLimitError(err) && multiKey {
						logger.Warn("stream upstream key rate limited, switching to next key",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName,
							"upstream_key_id", upKey.ID, "err", err)
						break // 换下一把 key
					}
					delay, retry := run.g.retryDelay(run.r.Context(), attempt, err)
					if retry {
						logger.Warn("stream candidate call failed, retrying",
							"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName,
							"attempt", attempt+1, "next_attempt", attempt+2, "delay_ms", delay.Milliseconds(), "err", err)
						if !waitRetryBackoff(run.r.Context(), delay, run.keepalive, run.writePing) {
							run.clientGone = true
							logger.Info("client context done during retry backoff",
								"alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName)
							logger.Info("completion done",
								"upstream", t.Upstream.Name, "model", t.ModelName, "stream", true,
								"input_tokens", 0, "output_tokens", 0, "status", "error", "reason", "client_gone_during_retry_backoff",
							)
							return
						}
						// 与当前请求写入的故障冷却隔离，内层重试始终针对同一 key。
						continue
					}
					if len(run.targets) > 1 {
						logger.Warn("stream candidate call failed, failing over", "alias_candidate", i, "upstream", t.Upstream.Name, "model", t.ModelName, "err", err)
					}
					break keyLoop
				}
				run.g.fail.clear(t)
				run.result, run.win, run.winEff, run.winStart = res, t, eu, callStart
				run.winKey = upKey
				return
			}
		}
	}
}

// writeAllFailedFrame 全部候选失败：头部已 200，只能写带内错误帧。
func (run *streamRun) writeAllFailedFrame() {
	var msg, errType string
	var status int
	if ue, ok := run.lastErr.(*upstream.UpstreamError); ok {
		msg, errType, status = ue.Message(), mapErrorType(run.inFormat, ue.StatusCode, ue.ErrorType()), ue.StatusCode
	} else {
		msg, errType, status = "upstream call failed: "+run.lastErr.Error(), "upstream_error", 502
	}
	last := &run.targets[len(run.targets)-1]
	logger.Error("upstream call failed after stream header sent",
		"upstream", last.Upstream.Name, "model", last.ModelName, "status", status, "err", msg, "in_format", run.inFormat)
	writeStreamErrorFrame(run.w, run.inFormat, msg, errType)
	run.flusher.Flush()
	logger.Info("completion done",
		"upstream", last.Upstream.Name, "model", last.ModelName, "stream", true,
		"input_tokens", 0, "output_tokens", 0, "status", "error",
	)
}

// newOutboundEncoder 按客户端格式创建流式编码器。命中候选确定后再建（此前只
// 写过 keep-alive，无内容帧）。
func (run *streamRun) newOutboundEncoder() streamEncoder {
	switch run.inFormat {
	case "anthropic":
		// Stateful encoder: rewrites content_block indices to a 0-based
		// contiguous sequence (the spec requires it; an OpenAI-only-tool-call
		// upstream starts at index 1).
		return anthropic.NewStreamEncoder()
	case "responses":
		return responses.NewStreamEncoder(run.win.ModelName, run.sess.respID)
	default:
		return openai.NewStreamEncoder(run.win.ModelName)
	}
}

// expandFullResponse 处理「上游无视 stream:true、直接回了非流式 JSON」：把完整
// 响应展开成 IR 流事件，再走同一条流式编码路径，客户端拿到的仍是**合法的 SSE
// 流**（带真实内容与 usage）。直接写裸 JSON 不行——严格 SDK 只认 data:/event:
// 帧，裸 JSON 会被当成无法解析的一行丢掉，客户端最终什么都拿不到。
// 返回 true 表示请求已处理完毕；false 表示是正常流，交给 pump。
func (run *streamRun) expandFullResponse() bool {
	result := run.result
	if result.Response == nil {
		return false
	}
	// 客户端看到的响应 id 必须与会话 key 一致，否则 previous_response_id 续接会 400。
	if run.sess != nil {
		result.Response.ID = run.sess.respID
	}
	for _, ev := range translate.ResponseStreamEvents(result.Response) {
		frames, err := run.encoder.Encode(ev)
		if err != nil {
			logger.Warn("stream non-stream response encode skipped", "in_format", run.inFormat, "type", ev.Type, "err", err)
			continue
		}
		for _, f := range frames {
			run.w.Write(f)
		}
	}
	run.flusher.Flush()
	usage := result.Usage()
	// 上游回的是完整 JSON（用非流式应答流式请求）：整段响应同时到达，
	// 首字耗时与整次调用耗时一致。
	dur := time.Since(run.winStart)
	run.g.recordUsage(run.key, run.winEff, upstreamKeyIDPtr(run.winKey), run.win.ModelName, run.inFormat, usage, true, dur, dur, "ok")
	run.rec.finish("ok", usage, result.Response)
	logger.Info("completion done",
		"upstream", run.winEff.Name, "model", run.win.ModelName, "stream", true,
		"input_tokens", usage.InputTokens, "output_tokens", usage.OutputTokens, "status", "ok",
	)
	// 上游用非流式 JSON 应答流式请求：输出完整，照常累积会话
	if run.sess != nil {
		run.g.saveSession(run.sess, result.Response.Content)
	}
	return true
}

// evHasOutput 报告 IR 流事件是否携带模型生成的输出内容（首个 token 的判定）：
// 文本 / 思考 / 工具入参的增量，或携带实际内容的 content_block_start（工具调用
// 开始块已带生成的工具名与 ID）。signature_delta、stop、usage、ping、error 等
// 控制事件不算；推理模型的思考增量算模型开始输出。
func evHasOutput(ev *translate.StreamEvent) bool {
	switch ev.Type {
	case "content_block_start":
		b := ev.Block
		return b != nil && (b.Text != "" || b.Thinking != "" || b.ToolUse != nil)
	case "content_block_delta":
		d := ev.Delta
		return d != nil && (d.Text != "" || d.Thinking != "" || d.PartialJSON != "")
	}
	return false
}

// pump 把上游流事件转发给客户端，直到流结束 / 客户端断开 / 上游报错，然后
// 收尾：补结束帧、保存会话、记 usage 与完成日志。
func (run *streamRun) pump() {
	result := run.result
	// 命中候选的生效端点：原生直通时 u.Format 已是附加端点的格式，下面
	// recordUsage 的 up_format 与错误类型透传判断都按实际使用的格式记。
	u := run.winEff
	realModel := run.win.ModelName

	logger.Info("entering post-call stream loop", "elapsed_ms", time.Since(run.streamStart).Milliseconds())
	blockStarted := make(map[int]bool)
	clientGonePost := false
	// upstreamSignalledErr 表示上游在流中间发过 error 事件（Anthropic 的
	// event: error / Responses 的 response.failed）：已经给客户端写过带内错误帧，
	// 此后不能再补结束帧，usage 必须记 error。
	upstreamSignalledErr := false
	// failure 在流内错误、客户端断开或 StreamErr 三条失败路径上填充；
	// 成功时零值传给 recordUsage，详情列仍保持 0 / 空串。
	failure := usageFailure{}
	for {
		select {
		case ev, ok := <-result.Stream:
			if !ok {
				goto done
			}
			// 首字时间：首个携带模型输出的流事件到达时刻（相对命中候选的调用
			// 开始）。message_start、空的 content_block_start、ping/usage 等
			// 元数据事件都不算模型开始输出。
			if !run.firstTokSet && evHasOutput(ev) {
				run.firstTok = time.Since(run.winStart)
				run.firstTokSet = true
			}
			// 对话归档：累积原始 IR 事件（不喂下面合成的 content_block_start，
			// streamRecorder 的 ensureKind 已对缺失 start 做惰性开块）。
			if run.rec != nil {
				run.rec.acc.Add(ev)
			}
			logger.FileOnly().Info("upstream event", "type", ev.Type, "index", ev.Index, "elapsed_ms", time.Since(run.streamStart).Milliseconds())
			// 上游在流中间报错：三个出站编码器都没有 error 分支——openai /
			// responses 出站会把这个事件整个丢掉，anthropic 出站只会发出一个没有
			// error 明细的空壳帧；两条路都让客户端拿不到可用的错误信息与结束信号，
			// usage 还会被记成 ok。这里复用「全部候选失败」的带内错误帧，按客户端
			// 格式补一帧并结束本请求。
			if ev.Type == "error" {
				// 透传上游的错误细节（同格式下类型原样保留，如 overloaded_error）；
				// 细节缺失或跨格式时回退通用值——客户端拿到的至少是一句人话，
				// 而不是无法诊断的常量。
				msg := ev.ErrMessage
				if msg == "" {
					msg = "upstream stream error"
				}
				failure = streamUsageFailure(ev.ErrType, msg)
				errType := "upstream_error"
				if ev.ErrType != "" && u.Format == run.inFormat {
					errType = ev.ErrType
				}
				logger.Warn("upstream stream error event, ending stream",
					"upstream", u.Name, "model", realModel, "in_format", run.inFormat,
					"upstream_error_type", ev.ErrType, "upstream_error_message", ev.ErrMessage,
					"elapsed_ms", time.Since(run.streamStart).Milliseconds())
				writeStreamErrorFrame(run.w, run.inFormat, msg, errType)
				run.flusher.Flush()
				upstreamSignalledErr = true
				goto done
			}
			// Synthesize content_block_start if upstream omitted it (e.g. deepseek).
			// Without this, Anthropic SDK aborts on receiving content_block_delta
			// for an index that never had content_block_start.
			if run.inFormat == "anthropic" && ev.Type == "content_block_delta" && !blockStarted[ev.Index] {
				blockType := "text"
				if ev.Delta != nil {
					switch ev.Delta.Type {
					case "input_json_delta":
						blockType = "tool_use"
					case "thinking_delta", "signature_delta":
						blockType = "thinking"
					}
				}
				synthEv := &translate.StreamEvent{
					Type:  "content_block_start",
					Index: ev.Index,
					Block: &translate.ContentBlock{Type: blockType},
				}
				if frames, e := run.encoder.Encode(synthEv); e == nil {
					for _, f := range frames {
						run.w.Write(f)
					}
					logger.Info("synthesized content_block_start", "index", ev.Index, "block_type", blockType)
				}
				blockStarted[ev.Index] = true
			}
			if ev.Type == "content_block_start" {
				blockStarted[ev.Index] = true
			}
			frames, err := run.encoder.Encode(ev)
			if err != nil {
				logger.Warn("stream frame encode skipped", "in_format", run.inFormat, "type", ev.Type, "index", ev.Index, "err", err)
				continue
			}
			for _, f := range frames {
				run.w.Write(f)
			}
			run.flusher.Flush()
		case <-run.keepalive.C:
			run.writePing()
		case <-run.r.Context().Done():
			clientGonePost = true
			logger.Info("client context done (during stream)", "elapsed_ms", time.Since(run.streamStart).Milliseconds())
			goto done
		}
	}
done:
	// 让 responses 编码器补发 response.completed（上游若没发 message_stop），
	// 成功后把累积输出写入会话存储。上游已发 error 事件时跳过 Flush：一次失败的
	// 流不能被补成「正常完成」。
	if !clientGonePost && !upstreamSignalledErr {
		if enc, ok := run.encoder.(interface {
			Flush() [][]byte
			Content() []translate.ContentBlock
		}); ok {
			if frames := enc.Flush(); len(frames) > 0 {
				for _, f := range frames {
					run.w.Write(f)
				}
				run.flusher.Flush()
			}
			// 只有调用成功后保存：上游流中途出错时 respID 已随 response.created
			// 发给客户端，若把部分输出并入历史，客户端带同一 id 重试会重复内容。
			if run.sess != nil && result.StreamErr() == nil {
				run.g.saveSession(run.sess, enc.Content())
			}
		}
	}

	usage := result.Usage()
	status := "ok"
	if clientGonePost {
		status = "error"
		failure = usageFailure{body: "client disconnected during stream"}
	} else if upstreamSignalledErr {
		status = "error"
	} else if err := result.StreamErr(); err != nil {
		status = "error"
		failure = usageFailureFromError(err)
		logger.Warn("stream ended with error", "upstream", u.Name, "model", realModel, "err", err)
	}
	callDur := time.Since(run.winStart)
	run.g.recordUsage(run.key, u, upstreamKeyIDPtr(run.winKey), realModel, run.inFormat, usage, true, callDur, run.firstTok, status, failure)
	// 对话归档：用流累积器还原完整响应（含思维链真签名、工具调用），
	// clientGonePost / StreamErr 时部分对话以 error 状态如实记录。
	if run.rec != nil {
		id := run.rec.acc.msgID
		if run.sess != nil {
			id = run.sess.respID
		}
		run.rec.finish(status, usage, &translate.Response{
			ID:         id,
			Model:      realModel,
			Content:    run.rec.acc.Content(),
			StopReason: run.rec.acc.stopReason,
			Usage:      usage,
		})
	}
	logger.Info("completion done",
		"upstream", u.Name,
		"model", realModel,
		"stream", true,
		"input_tokens", usage.InputTokens,
		"output_tokens", usage.OutputTokens,
		"duration_ms", callDur.Milliseconds(),
		"status", status,
	)
}

// writeStreamErrorFrame 在 200 头已经 flush 之后，按客户端格式写一个「带内」
// 错误帧（此时不可能再回 HTTP 错误码）。openai 出站用 data: {"error":{...}}；
// anthropic 出站用规范的嵌套 error 对象；responses 出站用该协议规范的扁平
// code/message（嵌套的 Anthropic 形状会让 responses SDK 解析不出错误明细）。
// 不写任何结束帧：失败的流不能带完成标记（message_stop / [DONE] /
// response.completed 都会让客户端误判为正常完成）。
// 两条触发路径共用：全部候选失败，以及上游在流中间发 error 事件。
func writeStreamErrorFrame(w http.ResponseWriter, inFormat, message, errType string) {
	switch inFormat {
	case "responses":
		payload, _ := json.Marshal(map[string]any{
			"type": "error", "code": errType, "message": message,
		})
		w.Write([]byte("event: error\ndata: " + string(payload) + "\n\n"))
	case "anthropic":
		payload, _ := json.Marshal(map[string]any{
			"type":  "error",
			"error": map[string]any{"type": errType, "message": message},
		})
		w.Write([]byte("event: error\ndata: " + string(payload) + "\n\n"))
	default:
		payload, _ := json.Marshal(map[string]any{
			"error": map[string]any{"message": message, "type": errType},
		})
		w.Write([]byte("data: " + string(payload) + "\n\n"))
	}
}

func decodeInbound(body []byte, inFormat string) (*translate.Request, error) {
	switch inFormat {
	case "anthropic":
		return anthropic.DecodeRequest(body)
	case "responses":
		return responses.DecodeRequest(body)
	default:
		return openai.DecodeRequest(body)
	}
}

// effectiveUpstream 按入站端点格式解析本次请求对候选上游实际使用的端点：
// 附加端点命中 inFormat → 浅拷贝换上该条目的 BaseURL/Format（原生直通，
// 零转译）；否则原样返回（主格式兜底，走 IR 转译，与单格式上游行为一致）。
// 浅拷贝安全：只换两个 string 字段，ExtraEndpoints 等 slice 字段不改动。
// 上游调用层（upstream.Client.Call 的编码/路径/认证头/流式解码）只对
// 生效视图的 Format 分发，因此本身无需感知多端点。
func effectiveUpstream(u *store.Upstream, inFormat string) *store.Upstream {
	for _, ep := range u.ExtraEndpoints {
		if ep.Format == inFormat {
			c := *u
			c.Format = ep.Format
			c.BaseURL = ep.BaseURL
			return &c
		}
	}
	return u
}

// usageFailure 是 usage_records 的失败诊断快照。code 只填真实的 HTTP 状态码；
// 主动停止、传输错误与流内错误没有响应状态码，保持 0 而只保存原因。
type usageFailure struct {
	code int
	body string
}

// usageFailureFromError 保留上游原始错误报文，而不是只存 Error() 里为日志
// 截断/加工过的文本。errors.As 同时覆盖上游错误被调用链包装的情况。
func usageFailureFromError(err error) usageFailure {
	if err == nil {
		return usageFailure{}
	}
	var ue *upstream.UpstreamError
	if errors.As(err, &ue) {
		return usageFailure{code: ue.StatusCode, body: string(ue.Body)}
	}
	return usageFailure{body: err.Error()}
}

// streamUsageFailure 将 IR 已解析出的流内错误重新组成 JSON 诊断报文。
// 此时上游 HTTP 状态早已是 200，不能伪造一个 error_code。
func streamUsageFailure(errType, message string) usageFailure {
	body, _ := json.Marshal(struct {
		Type    string `json:"type,omitempty"`
		Message string `json:"message"`
	}{Type: errType, Message: message})
	return usageFailure{body: string(body)}
}

// recordUsage 落一条用量明细。dur 是整次调用耗时；firstTok 是首字耗时
// （尚未产出首个输出 token / 历史调用点为 0）。
func (g *Gateway) recordUsage(key *store.ExtKey, u *store.Upstream, upstreamKeyID *int64, realModel, inFormat string, usage translate.Usage, stream bool, dur, firstTok time.Duration, status string, failure ...usageFailure) {
	total := usage.InputTokens + usage.OutputTokens
	// 真实测量不足 1ms 时向上取整为 1ms：0 固定表示「未记录」，避免把极快
	// 响应的首字耗时显示成占位符。
	firstTokMs := firstTok.Milliseconds()
	if firstTok > 0 && firstTokMs == 0 {
		firstTokMs = 1
	}
	rec := &store.UsageRecord{
		UpstreamKeyID:       upstreamKeyID,
		UpstreamName:        u.Name,
		Model:               realModel,
		InFormat:            inFormat,
		UpFormat:            u.Format,
		PromptTokens:        usage.InputTokens,
		CompletionTokens:    usage.OutputTokens,
		TotalTokens:         total,
		CacheReadTokens:     usage.CacheReadTokens,
		CacheCreationTokens: usage.CacheCreationTokens,
		ReasoningTokens:     usage.ReasoningTokens,
		DurationMs:          dur.Milliseconds(),
		FirstTokenMs:        firstTokMs,
		Stream:              stream,
		Status:              status,
	}
	if len(failure) > 0 {
		rec.ErrorCode = failure[0].code
		rec.ErrorBody = failure[0].body
	}
	// key 与 u 的所有调用点都保证非 nil（鉴权失败早已返回），这里直接取值；
	// 用局部变量而非 &key.ID，避免异步写入期间与调用方共享同一个结构体字段。
	kid := key.ID
	rec.ExtKeyID = &kid
	uid := u.ID
	rec.UpstreamID = &uid
	if g.writer != nil {
		g.writer.DoAsync(func(d *sql.DB) error { return store.InsertUsage(d, rec) })
	} else {
		if err := store.InsertUsage(g.db, rec); err != nil {
			logger.Error("record usage sync write failed", "key_id", rec.ExtKeyID, "upstream", rec.UpstreamName, "model", rec.Model, "total_tokens", rec.TotalTokens, "err", err)
		}
	}
}

// saveSession 累积会话：旧历史 + 本轮输入 + 本轮模型输出。
// 只在调用成功后调用；失败时不存，客户端带同一 previous_response_id 重试不会重复。
func (g *Gateway) saveSession(sess *sessionCtx, content []translate.ContentBlock) {
	msgs := make([]translate.Message, 0, len(sess.prev)+len(sess.input)+1)
	msgs = append(msgs, sess.prev...)
	msgs = append(msgs, sess.input...)
	msgs = append(msgs, translate.Message{Role: "assistant", Content: content})
	if err := g.sessions.Put(sess.respID, msgs); err != nil {
		logger.Warn("session save failed", "id", sess.respID, "err", err)
	}
}

type sessionCtx struct {
	respID string              // 返回给客户端的响应 id，也是会话 key
	prev   []translate.Message // previous_response_id 命中的旧历史
	input  []translate.Message // 本轮请求的 input（未合并前的）
}
