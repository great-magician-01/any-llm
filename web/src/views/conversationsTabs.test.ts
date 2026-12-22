/**
 * 对话记录页：「按请求 / 按会话」两个 tab 的请求序列与渲染要素。
 * 断言落在真实发出的 HTTP 请求与用户可见文案上。页面 classic/glass 两套
 * URL 树共用同一份视图，无需双跑。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Conversations from './Conversations.vue'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { flush, mountPage, type AnyWrapper } from '@/test/ui'
import { messagesOf, resetMessages } from '@/test/naiveMessage'

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

const CONV = {
  id: 1, ext_key_id: 1, upstream_id: 1, upstream_name: 'u', model: 'm',
  in_format: 'openai', up_format: 'openai', harness: 'claude-code',
  user_agent: 'ua', stream: true, status: 'ok',
  prompt_tokens: 10, completion_tokens: 5, total_tokens: 15,
  cache_read_tokens: 0, cache_creation_tokens: 0, reasoning_tokens: 0,
  created_at: '2026-10-07T10:00:00+08:00',
}

const SESSION = {
  id: 7, session_id: 'cc:abc-123', ext_key_id: 1, harness: 'claude-code',
  in_format: 'anthropic', model: 'm', turn_count: 3,
  prompt_tokens: 30, completion_tokens: 15, total_tokens: 45,
  cache_read_tokens: 0, cache_creation_tokens: 0, reasoning_tokens: 0,
  status: 'ok', msg_count: 6,
  created_at: '2026-10-07T10:00:00+08:00', last_active_at: '2026-10-07T11:00:00+08:00',
}

function clickTab(name: string) {
  const tab = Array.from(document.querySelectorAll('.n-tabs-tab'))
    .find((el) => (el.textContent ?? '').includes(name)) as HTMLElement | undefined
  expect(tab, `tab ${name} should exist`).toBeTruthy()
  tab!.click()
}

describe('对话记录页', () => {
  let api: ApiMock
  let wrapper: AnyWrapper | undefined

  beforeEach(() => {
    resetMessages()
    api = createApiMock()
      .on('GET', '/conversations', { data: { data: [CONV], total: 1 } })
      .on('GET', '/conv-sessions', { data: { data: [SESSION], total: 1 } })
      .on('GET', '/conv-sessions/7', { data: {
        data: { ...SESSION, messages: '[{"Role":"user","Content":[{"Type":"text","Text":"hi"}]},{"Role":"assistant","Content":[{"Type":"text","Text":"hello"}]}]' },
      } })
      .install()
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    api.restore()
  })

  it('默认按请求加载，切到按会话才发 conv-sessions 请求', async () => {
    wrapper = mountPage(Conversations as any)
    await flush()

    // 首屏只拉按请求列表，不拉会话
    expect(api.callsTo('GET', '/conversations')).toHaveLength(1)
    expect(api.callsTo('GET', '/conv-sessions')).toHaveLength(0)
    expect(document.body.textContent).toContain('按请求')
    expect(document.body.textContent).toContain('按会话')

    // 切 tab → 懒加载会话列表并渲染
    clickTab('按会话')
    await flush()
    expect(api.callsTo('GET', '/conv-sessions')).toHaveLength(1)
    expect(document.body.textContent).toContain('cc:abc-123')

    // 打开会话详情 → 拉 detail 并渲染消息
    const viewBtn = Array.from(document.querySelectorAll('button'))
      .find((el) => (el.textContent ?? '').trim() === '查看') as HTMLElement | undefined
    expect(viewBtn).toBeTruthy()
    viewBtn!.click()
    await flush()
    expect(api.callsTo('GET', '/conv-sessions/7')).toHaveLength(1)
    expect(document.body.textContent).toContain('hi')
    expect(document.body.textContent).toContain('hello')
    expect(messagesOf("error")).toHaveLength(0)
  })

  it('会话抽屉把纯 tool_result 消息标为工具返回且所有消息带 msg-box', async () => {
    api.restore()
    api = createApiMock()
      .on('GET', '/conversations', { data: { data: [CONV], total: 1 } })
      .on('GET', '/conv-sessions', { data: { data: [SESSION], total: 1 } })
      .on('GET', '/conv-sessions/7', { data: {
        data: { ...SESSION, messages: JSON.stringify([
          { Role: 'user', Content: [{ Type: 'text', Text: 'hi' }] },
          { Role: 'user', Content: [{ Type: 'tool_result', ToolResult: { ToolUseID: 'call_1', Content: 'sunny', IsError: false } }] },
          { Role: 'assistant', Content: [{ Type: 'text', Text: 'hello' }] },
        ]) },
      } })
      .install()
    wrapper = mountPage(Conversations as any)
    await flush()
    clickTab('按会话')
    await flush()

    const viewBtn = Array.from(document.querySelectorAll('button'))
      .find((el) => (el.textContent ?? '').trim() === '查看') as HTMLElement | undefined
    viewBtn!.click()
    await flush()

    expect(api.callsTo('GET', '/conv-sessions/7')).toHaveLength(1)
    const roles = Array.from(document.querySelectorAll('.msg-role')).map((el) => (el.textContent ?? '').trim())
    expect(roles.some((t) => t.includes('工具返回') && t.includes('tool_result'))).toBe(true)
    expect(roles).toContain('用户')
    const msgs = Array.from(document.querySelectorAll('.msg'))
    expect(msgs).toHaveLength(3)
    msgs.forEach((el) => expect(el.classList.contains('msg-box')).toBe(true))
    expect(document.querySelectorAll('.msg.tool-only')).toHaveLength(1)
  })

  it('按请求抽屉的消息与回复都带 msg-box 且 tool_result 标为工具返回', async () => {
    api.restore()
    api = createApiMock()
      .on('GET', '/conversations', { data: { data: [CONV], total: 1 } })
      .on('GET', '/conversations/1', { data: { data: {
        ...CONV,
        request_ir: JSON.stringify({
          Model: 'm',
          Messages: [
            { Role: 'user', Content: [{ Type: 'text', Text: 'question' }] },
            { Role: 'user', Content: [{ Type: 'tool_result', ToolResult: { ToolUseID: 'call_1', Content: 'sunny', IsError: false } }] },
          ],
        }),
        response_ir: JSON.stringify({
          ID: 'r1', Model: 'm', StopReason: 'stop',
          Content: [{ Type: 'text', Text: 'answer' }],
        }),
      } } })
      .install()
    wrapper = mountPage(Conversations as any)
    await flush()
    const viewBtn = Array.from(document.querySelectorAll('button'))
      .find((el) => (el.textContent ?? '').trim() === '查看') as HTMLElement | undefined
    viewBtn!.click()
    await flush()

    expect(api.callsTo('GET', '/conversations/1')).toHaveLength(1)
    const msgs = Array.from(document.querySelectorAll('.msg'))
    expect(msgs).toHaveLength(3)
    msgs.forEach((el) => expect(el.classList.contains('msg-box')).toBe(true))
    expect(document.body.textContent).toContain('工具返回')
  })

  it('SQLite 归档关闭时显示未启用提示', async () => {
    // mock 按注册顺序消费回复（beforeEach 已登记默认列表），要让首屏就拿到
    // 「归档关闭」的响应得重装一份只含该路由的 mock
    api.restore()
    api = createApiMock()
      .on('GET', '/conversations', { data: { data: [], total: 0, disabled: true } })
      .install()
    wrapper = mountPage(Conversations as any)
    await flush()
    expect(document.body.textContent).toContain('对话归档未启用')
    expect(document.body.textContent).toContain('PostgreSQL')
    expect(messagesOf("error")).toHaveLength(0)
  })
})
