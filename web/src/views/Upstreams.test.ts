/**
 * 「上游管理」页的组件测试（本仓库第一个真实页面测试）。
 *
 * 断言只落在两件事上：
 *   1. 用户看到什么（渲染出来的卡片、警告/错误文案、确认框）；
 *   2. 页面发出了什么请求（method + url + params/body——走真实 axios，假后端只换 adapter）。
 *
 * 守的业务规则见每个 it 上方的注释。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Upstreams from './Upstreams.vue'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { attachFile, bodyHas, bodyText, buttonsIn, clickButton, fillInput, flush, inputByLabel, mountPage } from '@/test/ui'
import { lastMessage, messageCalls, messagesOf, resetMessages } from '@/test/naiveMessage'
import type { Upstream, UpstreamModel } from '@/api/upstreams'
import type { BalanceSnapshot } from '@/api/balances'

// useMessage 换成本地记录器：断言「页面弹给用户的那句话」，不必去 DOM 里捞 message 浮层。
// 其余 naive-ui 导出保持原样，组件照常真实渲染。
vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

function upstream(over: Partial<Upstream> = {}): Upstream {
  return {
    id: 1,
    name: 'deepseek',
    base_url: 'https://api.deepseek.com',
    api_key: 'sk-***masked***',
    format: 'openai',
    remark: '',
    tag: 'official',
    enabled: true,
    daily_token_limit: 0,
    monthly_token_limit: 0,
    max_concurrent: 100,
    expires_at: null,
    model_count: 3,
    ...over,
  }
}

function model(name: string, over: Partial<UpstreamModel> = {}): UpstreamModel {
  return {
    id: 11,
    upstream_id: 1,
    model_name: name,
    manual: false,
    context_length: 128000,
    max_output_length: 8192,
    multimodal: false,
    ...over,
  }
}

function snapshot(over: Partial<BalanceSnapshot> = {}): BalanceSnapshot {
  return {
    id: 1,
    upstream_id: 1,
    upstream_name: 'deepseek',
    vendor: 'deepseek',
    payload: { kind: 'balance', is_available: true, balances: [{ currency: 'CNY', total: '128.45', granted: '0', topped_up: '128.45' }] },
    created_at: '2030-01-02T03:04:05+08:00',
    ...over,
  }
}

/** 本页共用的基础路由：列表 + 余额快照 + 开页自动刷新余额 */
function baseRoutes(api: ApiMock, list: Upstream[] = [upstream()], balances: BalanceSnapshot[] = []) {
  api.on('get', '/upstreams', { data: { data: list } })
  api.on('get', '/balances', { data: { data: balances } })
  api.on('post', '/balances', { data: { data: [] } })
}

let api: ApiMock
let wrapper: ReturnType<typeof mountPage> | null = null

beforeEach(() => {
  resetMessages()
  api = createApiMock().install()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
})

/**
 * 打开页面并等首屏请求落地。
 * setup 在挂载前执行——追加的路由必须排在基础路由之后、首屏请求之前登记，
 * 否则 mock 的顺序消费会被首屏那次请求抢走。
 *
 * 同一用例里再次 open()（重新拉列表再操作）会先卸载上一次挂载：两套页面同时
 * 留在 body 里的话，按文案/类名取到的「第一个」元素会落到旧页面上。
 */
async function open(list: Upstream[] = [upstream()], setup?: (mock: ApiMock) => void, balances: BalanceSnapshot[] = []) {
  wrapper?.unmount()
  wrapper = null
  baseRoutes(api, list, balances)
  setup?.(api)
  wrapper = mountPage(Upstreams)
  await flush()
  return wrapper
}

function fileInput(): HTMLInputElement {
  const input = document.querySelector('input[type="file"]')
  if (!input) throw new Error('页面上没有文件选择框')
  return input as HTMLInputElement
}

async function pickConfigFile(content: string): Promise<void> {
  const input = fileInput()
  attachFile(input, content)
  input.dispatchEvent(new Event('change'))
  await flush()
}

/**
 * 卡片头部的「更多」是纯图标按钮（aria-label 才是它的名字），动作都收在下拉里。
 * 下拉项不是 <button>（naive 渲染成 div.n-dropdown-option，点击处理挂在
 * .n-dropdown-option-body 上），所以这里先点「更多」再按文案点选项。
 */
async function clickMoreItem(label: string): Promise<void> {
  const more = document.querySelector('button[aria-label="更多操作"]') as HTMLButtonElement | null
  if (!more) throw new Error('卡片上没有「更多操作」按钮')
  more.click()
  await flush()
  const items = Array.from(document.body.querySelectorAll('.n-dropdown-option'))
  const item = items.find(el => (el.textContent ?? '').replace(/\s+/g, '') === label)
  if (!item) {
    const labels = items.map(el => (el.textContent ?? '').replace(/\s+/g, ''))
    throw new Error(`未找到下拉项「${label}」，当前下拉项：${labels.join(' | ')}`)
  }
  const body = (item.querySelector('.n-dropdown-option-body') ?? item) as HTMLElement
  body.click()
  await flush()
}

/** 第一张上游卡片 */
function card(): HTMLElement {
  const el = document.querySelector('.up-card')
  if (!el) throw new Error('页面上没有上游卡片')
  return el as HTMLElement
}

/** 展开后的卡内模型面板 */
function modelPanel(): HTMLElement {
  const el = document.querySelector('.up-models')
  if (!el) throw new Error('模型面板没有展开')
  return el as HTMLElement
}

/** 在指定容器里按可见文案点按钮（模型面板的「添加」与弹窗的「添加」文案相同） */
async function clickIn(root: ParentNode, label: string): Promise<void> {
  const want = label.replace(/\s+/g, '')
  const btn = buttonsIn(root).find((b) => (b.textContent ?? '').replace(/\s+/g, '') === want)
  if (!btn) {
    const texts = buttonsIn(root).map((b) => (b.textContent ?? '').replace(/\s+/g, '')).filter(Boolean)
    throw new Error(`容器内未找到按钮「${label}」，当前按钮：${texts.join(' | ')}`)
  }
  btn.click()
  await flush()
}

/** 拉取模型选择确认弹窗（naive modal teleport 到 body） */
function fetchModalEl(): HTMLElement | null {
  const leavingOrHidden = (el: Element) => {
    for (let p: Element | null = el; p; p = p.parentElement) {
      if ((p as HTMLElement).style?.display === 'none') return true
      // naive modal 关闭淡出期间 DOM 仍短暂留在 body（带 leave 过渡类）
      if (typeof p.className === 'string' && p.className.includes('-leave-')) return true
    }
    return false
  }
  return (Array.from(document.querySelectorAll('.n-card')).find(c =>
    (c.querySelector('.n-card-header__main')?.textContent ?? '').replace(/\s+/g, '').startsWith('选择要保存的模型：') &&
    !leavingOrHidden(c),
  ) as HTMLElement | undefined) ?? null
}
function fetchModal(): HTMLElement {
  const el = fetchModalEl()
  if (!el) throw new Error('拉取模型选择弹窗没有打开')
  return el
}
function fetchModalOpen(): boolean {
  return fetchModalEl() !== null
}
/** 选择弹窗里某个模型名的勾选行（限定 .fetch-item，避开工具行的「全选」勾选框） */
function fetchItem(name: string): HTMLElement {
  const item = Array.from(fetchModal().querySelectorAll('.fetch-item')).find(el =>
    (el.querySelector('.fetch-item-name')?.textContent ?? '') === name,
  )
  if (!item) {
    const names = Array.from(fetchModal().querySelectorAll('.fetch-item-name')).map(el => el.textContent)
    throw new Error(`选择弹窗里未找到模型行「${name}」，当前：${names.join(' | ')}`)
  }
  return item as HTMLElement
}
function isItemChecked(name: string): boolean {
  return fetchItem(name).classList.contains('n-checkbox--checked')
}
function itemNames(): string[] {
  return Array.from(fetchModal().querySelectorAll('.fetch-item-name')).map(el => el.textContent ?? '')
}

describe('Upstreams 页', () => {
  // 规则：列表默认只查「启用中」，开页即加载余额快照并静默刷新一轮厂商余额
  it('打开页面按「启用中」档位查询，并把上游渲染成卡片', async () => {
    await open()

    // 列表口径：只查启用中的（Dashboard/Keys 才用全量）
    expect(api.callsTo('get', '/upstreams')).toHaveLength(1)
    expect(api.calls[0].params).toEqual({ status: 'enabled' })
    // 余额快照与「开页静默刷新」都发生在首屏
    expect(api.callsTo('get', '/balances')).toHaveLength(1)
    expect(api.callsTo('post', '/balances')).toHaveLength(1)
    // 用户看到卡片
    expect(bodyText()).toContain('deepseek')
    expect(bodyText()).toContain('https://api.deepseek.com')
  })

  // 规则：导入前必须先做结构校验，校验不过要在页面上给出可见错误，且绝不发导入请求
  it('导入非法 JSON 文件：给出可见错误提示且不发送导入请求', async () => {
    await open()
    await pickConfigFile('{ not json')

    expect(messagesOf('error')).toContain('导入失败：不是有效的 JSON 文件')
    expect(api.callsTo('post', '/config/import')).toHaveLength(0)
    // 连确认弹窗都不该出现
    expect(bodyHas('开始导入')).toBe(false)
  })

  // 规则：JSON 合法但缺 upstreams/aliases 字段同样要拦在前端，错误文案要指出缺什么
  it('导入结构不符的配置：错误提示说明缺字段，且不发送导入请求', async () => {
    await open()
    await pickConfigFile('{"version":1,"upstreams":[]}')

    expect(messagesOf('error')).toContain('导入失败：配置文件缺少 upstreams / aliases 字段')
    expect(api.callsTo('post', '/config/import')).toHaveLength(0)
  })

  // 规则：合法文件先弹确认摘要（让用户知道会覆盖什么），确认后才发导入请求并刷新列表
  it('导入合法配置：先显示摘要，确认后发送导入请求、提示结果并刷新列表', async () => {
    await open()
    const file = {
      version: 1,
      upstreams: [{ name: 'moonshot', base_url: 'https://api.kimi.com', api_key: 'sk-x', format: 'openai', enabled: false }],
      aliases: [],
    }
    await pickConfigFile(JSON.stringify(file))

    // 摘要弹窗（describeConfigFile 的文案）
    expect(bodyHas('该文件包含 1 个上游、0 个别名')).toBe(true)
    expect(api.callsTo('post', '/config/import')).toHaveLength(0)
    const before = api.callsTo('get', '/upstreams').length

    api.on('post', '/config/import', {
      data: { upstreams_created: 1, upstreams_updated: 0, aliases_created: 0, aliases_updated: 0, aliases_skipped: 0, bindings_dropped: 0 },
    })
    await clickButton('开始导入')

    const posts = api.callsTo('post', '/config/import')
    expect(posts).toHaveLength(1)
    expect(posts[0].data).toEqual(file)
    expect(messagesOf('success').join('|')).toContain('导入完成：上游新建 1')
    expect(messagesOf('success').join('|')).toContain('丢弃绑定 0')
    // 文件里有禁用上游而当前只看「启用中」：必须提醒否则用户以为没导进去
    expect(messagesOf('warning').join('|')).toContain('当前只看「启用中」')
    // 导入后列表刷新
    expect(api.callsTo('get', '/upstreams').length).toBe(before + 1)
  })

  // 规则：reachable=true 但 ok=false 是「连上了、上游给了非 2xx」（认证失败），
  // 必须与 reachable=false（压根连不上）显示成不同文案，否则用户无法判断该改 key 还是改地址
  it('行内连通性测试：认证失败与网络不可达渲染成两种不同文案', async () => {
    await open()
    api.on('post', '/upstreams/1/test', { data: { ok: false, reachable: true, status: 401, latency_ms: 12, detail: 'Unauthorized' } })
    api.on('post', '/upstreams/1/test', { data: { ok: false, reachable: false, latency_ms: 5, detail: 'dial tcp: i/o timeout' } })

    await clickMoreItem('测试连通性')
    const authFailed = lastMessage()
    expect(authFailed).toContain('已连通但认证失败（HTTP 401）')
    expect(authFailed).toContain('deepseek')

    await clickMoreItem('测试连通性')
    const unreachable = lastMessage()

    // 两种结果必须是不同的文案，且各自带自己的判据
    expect(unreachable).not.toBe(authFailed)
    expect(unreachable).toContain('无法连通：dial tcp: i/o timeout')
    expect(unreachable).not.toContain('认证失败')
    expect(authFailed).not.toContain('无法连通')
    // 两次都发到 by-id 端点
    expect(api.callsTo('post', '/upstreams/1/test')).toHaveLength(2)
  })

  // 规则：新增态的表单内测试打的是「未保存配置」端点（/upstreams/test），
  // 且三档结果就地渲染成不同类型的 alert——警告（端点不规范）与错误（不可达）必须是两种
  it('表单内连通性测试：新增态测未保存配置，警告/错误两档文案不同', async () => {
    await open()
    await clickButton('添加上游')
    expect(bodyHas('快捷配置')).toBe(true)
    await fillInput(inputByLabel('Base URL'), 'https://api.example.com/v1')

    api.on('post', '/upstreams/test', { data: { ok: false, reachable: true, status: 404, latency_ms: 9, detail: '' } })
    api.on('post', '/upstreams/test', { data: { ok: false, reachable: false, latency_ms: 3, detail: 'ENOTFOUND' } })

    await clickButton('测试连通性')
    const posts = api.callsTo('post', '/upstreams/test')
    expect(posts).toHaveLength(1)
    expect(posts[0].data.base_url).toBe('https://api.example.com/v1')

    const first = document.querySelector('.n-alert')?.textContent ?? ''
    expect(first).toContain('可连通，但 /models 返回 HTTP 404')

    await clickButton('测试连通性')
    const second = document.querySelector('.n-alert')?.textContent ?? ''
    expect(second).toContain('无法连通：ENOTFOUND')
    expect(second).not.toBe(first)
    expect(second).not.toContain('404')
    expect(api.callsTo('post', '/upstreams/test')).toHaveLength(2)
  })

  // 规则：Base URL 是测试的必填项，缺了只提示、不发请求（避免拿空地址去打上游）
  it('表单内连通性测试缺 Base URL 时只提示、不发请求', async () => {
    await open()
    await clickButton('添加上游')

    await clickButton('测试连通性')

    expect(messagesOf('warning')).toContain('请先填写 Base URL')
    expect(api.callsTo('post', '/upstreams/test')).toHaveLength(0)
  })

  // 规则：禁用走 PUT {enabled:false}，随后整列重查（该行是否还属于当前档位由后端说了算）；
  // 从「启用中」档位禁用成功后，该行必须从列表消失
  it('禁用上游：PUT enabled=false，并按当前档位重查列表（行随之消失）', async () => {
    await open([upstream()], (mock) => {
      mock.on('put', '/upstreams/1', { data: upstream({ enabled: false }) })
      mock.on('get', '/upstreams', { data: { data: [] } })
    })

    const sw = card().querySelector('.n-switch') as HTMLElement
    expect(sw).toBeTruthy()
    sw.click()
    await flush()

    const puts = api.callsTo('put', '/upstreams/1')
    expect(puts).toHaveLength(1)
    expect(puts[0].data).toEqual({ enabled: false })
    // 重查仍带当前档位
    const lists = api.callsTo('get', '/upstreams')
    expect(lists).toHaveLength(2)
    expect(lists[1].params).toEqual({ status: 'enabled' })
    // 用户看到该行离开「启用中」列表
    expect(bodyText()).not.toContain('deepseek')
  })

  // 规则：禁用失败不能乐观改开关（否则界面说禁用、后端还在跑），要把服务端错误原文告诉用户
  it('禁用失败：保持开关原状态并展示服务端错误原文', async () => {
    await open()
    api.on('put', '/upstreams/1', { status: 500, data: { error: '禁用失败：数据库不可用' } })

    const sw = card().querySelector('.n-switch') as HTMLElement
    sw.click()
    await flush()

    expect(messageCalls.some((c) => c.level === 'error' && c.text.includes('禁用失败：数据库不可用'))).toBe(true)
    // 开关仍是「开」
    expect(card().querySelector('.n-switch')?.getAttribute('aria-checked')).toBe('true')
  })

  // 规则：删除必须经过二次确认；确认后 DELETE 该行并刷新列表
  it('删除上游：确认框出现后确认，DELETE 该 id 并刷新列表', async () => {
    await open()
    api.on('delete', '/upstreams/1', { data: {} })
    const listsBefore = api.callsTo('get', '/upstreams').length

    await clickMoreItem('删除')
    // 二次确认文案就位，此刻还没有发出删除
    expect(bodyText()).toContain('确定删除')
    expect(api.callsTo('delete', '/upstreams/1')).toHaveLength(0)

    await clickButton('确认删除')

    expect(api.callsTo('delete', '/upstreams/1')).toHaveLength(1)
    expect(api.callsTo('get', '/upstreams').length).toBe(listsBefore + 1)
  })

  // 规则：取消二次确认不得发出任何删除请求
  it('删除上游：取消确认时不发请求', async () => {
    await open()

    await clickMoreItem('删除')
    await clickButton('取消')

    expect(api.callsTo('delete', '/upstreams/1')).toHaveLength(0)
  })

  // 规则：过期/永久两种有效期状态在列表里必须是可区分的展示
  it('有效期列：永久有效与已过期渲染成不同文案', async () => {
    await open([
      upstream({ id: 1, name: 'forever', expires_at: null }),
      upstream({ id: 2, name: 'stale', expires_at: '2020-01-01T00:00:00+08:00' }),
    ])

    const text = bodyText()
    expect(text).toContain('永久')
    expect(text).toContain('已过期')
  })

  it('刷新按钮会重新拉取列表与余额快照', async () => {
    await open()
    const listBefore = api.callsTo('get', '/upstreams').length
    const balBefore = api.callsTo('get', '/balances').length

    // 头部刷新按钮是纯图标按钮（无文案），只按位置（页头右侧）取
    const refresh = document.querySelector('.page-header-side button') as HTMLButtonElement
    expect(refresh).toBeTruthy()
    refresh.click()
    await flush()

    expect(api.callsTo('get', '/upstreams').length).toBe(listBefore + 1)
    expect(api.callsTo('get', '/balances').length).toBe(balBefore + 1)
  })

  // 规则：附加端点在表单里增删成行，创建时随表单一起提交
  it('附加格式端点：添加一行并随创建请求提交', async () => {
    await open()
    await clickButton('添加上游')
    await fillInput(inputByLabel('名称'), 'ds')
    await fillInput(inputByLabel('Base URL'), 'https://api.deepseek.com/v1')
    await fillInput(inputByLabel('API Key'), 'sk-real')

    await clickButton('添加端点')
    const epInput = document.querySelector('input[placeholder="该格式端点的 Base URL"]') as HTMLInputElement
    expect(epInput).toBeTruthy()
    await fillInput(epInput, 'https://api.deepseek.com/anthropic')

    api.on('post', '/upstreams', { data: upstream({ id: 2, name: 'ds' }) })
    await clickButton('添加')

    const posts = api.callsTo('post', '/upstreams')
    expect(posts).toHaveLength(1)
    // 附加端点默认取第一个未被主格式占用的协议（主格式 openai → anthropic）
    expect(posts[0].data.extra_endpoints).toEqual([{ format: 'anthropic', base_url: 'https://api.deepseek.com/anthropic' }])
    expect(messagesOf('success')).toContain('已添加')
  })

  // 规则：主格式与附加端点撞车时在表单里给出可操作的提示，并阻止保存
  // （后端同样 400，但用户应该更早看到该删哪一行）
  it('主格式与附加端点重复：提示删除重复项且不发保存请求', async () => {
    await open()
    await clickButton('添加上游')
    await fillInput(inputByLabel('名称'), 'ds')
    await fillInput(inputByLabel('Base URL'), 'https://api.deepseek.com/v1')
    await clickButton('添加端点')
    const epInput = document.querySelector('input[placeholder="该格式端点的 Base URL"]') as HTMLInputElement
    await fillInput(epInput, 'https://api.deepseek.com/anthropic')
    // 此刻尚无重复（主格式 openai + 附加 anthropic）
    expect(bodyHas('请删除重复项')).toBe(false)

    // 把主格式切到 Anthropic → 与附加端点撞车，提示出现
    const radio = Array.from(document.querySelectorAll('.n-radio'))
      .find(el => (el.textContent ?? '').replace(/\s+/g, '') === 'Anthropic') as HTMLElement
    expect(radio).toBeTruthy()
    radio.click()
    await flush()
    expect(bodyHas('附加端点与主格式重复')).toBe(true)

    // 保存被拦截：提示 + 不发创建请求
    await clickButton('添加')
    expect(messagesOf('error').join('|')).toContain('请删除重复项')
    expect(api.callsTo('post', '/upstreams')).toHaveLength(0)

    // 移除重复行后提示消失、可以保存
    await clickButton('移除')
    expect(bodyHas('请删除重复项')).toBe(false)
    api.on('post', '/upstreams', { data: upstream({ id: 2, name: 'ds', format: 'anthropic' }) })
    await clickButton('添加')
    const posts = api.callsTo('post', '/upstreams')
    expect(posts).toHaveLength(1)
    expect(posts[0].data.format).toBe('anthropic')
    expect(posts[0].data.extra_endpoints).toEqual([])
  })

  // 规则：编辑带附加端点的上游时端点回填进表单；直接保存原样带回（不能丢）
  it('编辑时回填附加端点，保存原样提交', async () => {
    const withExtras = upstream({
      extra_endpoints: [{ format: 'anthropic', base_url: 'https://api.deepseek.com/anthropic' }],
    })
    await open([withExtras])
    api.on('put', '/upstreams/1', { data: withExtras })

    await clickButton('编辑')
    const epInput = document.querySelector('input[placeholder="该格式端点的 Base URL"]') as HTMLInputElement
    expect(epInput?.value).toBe('https://api.deepseek.com/anthropic')

    await clickButton('保存')
    const puts = api.callsTo('put', '/upstreams/1')
    expect(puts).toHaveLength(1)
    expect(puts[0].data.extra_endpoints).toEqual([{ format: 'anthropic', base_url: 'https://api.deepseek.com/anthropic' }])
    // 没改过的标记原样带回
    expect(puts[0].data.tag).toBe('official')
    expect(messagesOf('success')).toContain('已保存')
  })

  // 规则：标记（官方/中转）随创建请求提交；编辑时把上游的标记回填进表单，
  // 只发 enabled 的开关 PATCH 不带它（后端指针三态：nil = 保留现值）
  it('标记：默认官方随创建提交，编辑可改成中转', async () => {
    await open()
    await clickButton('添加上游')
    await fillInput(inputByLabel('名称'), 'ds')
    await fillInput(inputByLabel('Base URL'), 'https://x/v1')

    api.on('post', '/upstreams', { data: upstream({ id: 2, name: 'ds' }) })
    await clickButton('添加')
    let posts = api.callsTo('post', '/upstreams')
    expect(posts).toHaveLength(1)
    // 表单里没动标记，发出去的也是默认官方
    expect(posts[0].data.tag).toBe('official')
    // 列表给这一行渲染「官方」tag（后端没给 tag 的老数据同样落官方）
    expect(bodyHas('官方')).toBe(true)

    // 重新拉列表后编辑同一个上游：表单回填官方，切到「中转」再保存
    await open()
    await clickButton('编辑')
    const relay = Array.from(document.querySelectorAll('.n-radio'))
      .find(el => (el.textContent ?? '').replace(/\s+/g, '') === '中转') as HTMLElement
    expect(relay).toBeTruthy()
    relay.click()
    await flush()
    api.on('put', '/upstreams/1', { data: upstream({ id: 1, tag: 'relay' }) })
    await clickButton('保存')
    const puts = api.callsTo('put', '/upstreams/1')
    expect(puts[puts.length - 1].data.tag).toBe('relay')
    expect(messagesOf('success')).toContain('已保存')
  })

  // 规则：卡片要摆出原表格每一列的信息——名称、备注、标记、地址、主格式与附加端点、
  // 有效期、日/月/并发上限、模型数；模型数取列表接口的 model_count（不是展开后才
  // 加载的明细长度）
  it('卡片渲染：原表格各列信息齐全，模型数取 model_count', async () => {
    const expires = new Date(2030, 0, 2, 3, 4, 5).toISOString()
    await open([upstream({
      remark: '主力渠道',
      extra_endpoints: [{ format: 'anthropic', base_url: 'https://api.deepseek.com/anthropic' }],
      expires_at: expires,
      daily_token_limit: 5000000,
      monthly_token_limit: 0,
      max_concurrent: 0,
      model_count: 7,
    })])

    const text = (card().textContent ?? '').replace(/\s+/g, '')
    expect(text).toContain('deepseek')
    expect(text).toContain('主力渠道')
    expect(text).toContain('官方')
    expect(text).toContain('https://api.deepseek.com')
    expect(text).toContain('openai')
    expect(text).toContain('+anthropic')
    // 有效期显示到分钟，完整时间挂在 title 上
    expect(text).toContain('2030-01-0203:04')
    expect(card().querySelector('.m-val.sm')?.getAttribute('title')).toBe('2030-01-02 03:04:05')
    expect(text).toContain('5,000,000')
    expect(text).toContain('不限')
    expect(text).toContain('模型7')
    // 附加端点 chip 的 title 指向该端点自己的地址（不是主端点）
    expect(card().querySelector('.chip.extra')?.getAttribute('title')).toContain('https://api.deepseek.com/anthropic')
  })

  // 规则：没有余额快照的上游显示占位而不是空白；余额区整块可点，打开历史弹窗
  it('余额区：无快照显示占位；点击打开余额/额度历史', async () => {
    await open([upstream()], (mock) => {
      mock.on('get', '/upstreams/1/balances', { data: { data: [], total: 0 } })
    })
    expect(card().textContent).toContain('暂无快照')

    ;(card().querySelector('.up-bal') as HTMLElement).click()
    await flush()

    expect(api.callsTo('get', '/upstreams/1/balances')).toHaveLength(1)
    expect(bodyHas('余额/额度历史：deepseek')).toBe(true)
  })

  // 规则：额度型快照每个窗口一格（Kimi 新套餐为 5h + 月），附带的加油包单独
  // 占一格显示余额与本月已用；≥80% 的窗口用警告色；缺省 5h 窗口仍补占位
  it('余额区：额度型快照展示 5h/月窗口与加油包，≥80% 用警告色', async () => {
    await open([upstream()], undefined, [snapshot({
      vendor: 'kimi-coding',
      payload: {
        kind: 'quota',
        windows: [
          { id: 'five_hour', used_percent: '91', reset_at: '2030-01-02T03:04:05+08:00' },
          { id: 'monthly', used_percent: '40' },
        ],
        extra_usage: {
          currency: 'CNY', balance: '175.00', total: '200.00',
          monthly_used: '50.00', monthly_limit: '100.00', monthly_limit_enabled: true,
        },
      },
    })])

    const cells = Array.from(card().querySelectorAll('.q'))
    const texts = cells.map(el => (el.textContent ?? '').replace(/\s+/g, ''))
    expect(texts).toHaveLength(3)
    expect(texts[0]).toContain('5h91%')
    expect(texts[1]).toContain('月40%')
    expect(texts[2]).toBe('加油包¥175.00本月已用¥50.00/¥100.00')
    expect(cells[0].querySelector('.quota-bar')?.classList.contains('warn')).toBe(true)
    expect(cells[1].querySelector('.quota-bar')?.classList.contains('warn')).toBe(false)
  })

  // 规则：Kimi 5h 窗口只在有活跃用量时返回；缺省时留占位而不是让格子消失
  it('余额区：Kimi 快照缺 five_hour 窗口时补占位', async () => {
    await open([upstream()], undefined, [snapshot({
      vendor: 'kimi-coding',
      payload: { kind: 'quota', windows: [{ id: 'monthly', used_percent: '40' }] },
    })])
    const texts = Array.from(card().querySelectorAll('.q')).map(el => (el.textContent ?? '').replace(/\s+/g, ''))
    expect(texts).toEqual(['5h—本次未返回', '月40%'])
  })

  // 规则：模型明细按需加载——点「模型」展开面板时才 GET 一次；收起再展开不重复请求
  it('模型面板：首次展开才加载模型明细，收起再展开不重复请求', async () => {
    await open([upstream({ model_count: 3 })], (mock) => {
      mock.on('get', '/upstreams/1/models', {
        data: {
          data: [
            model('deepseek-chat'),
            model('deepseek-vl', { id: 12, manual: true, multimodal: true, context_length: 64000 }),
          ],
        },
      })
    })

    // 未展开：不请求明细，底部计数仍是列表接口的 model_count
    expect(api.callsTo('get', '/upstreams/1/models')).toHaveLength(0)
    expect(bodyText()).toContain('模型3')
    expect(document.querySelector('.up-models')).toBeNull()

    await clickButton('模型 3')

    expect(api.callsTo('get', '/upstreams/1/models')).toHaveLength(1)
    const tags = Array.from(modelPanel().querySelectorAll('.mtag')).map(el => (el.textContent ?? '').replace(/\s+/g, ''))
    expect(tags[0]).toBe('deepseek-chat128k/8k')
    expect(tags[1]).toBe('deepseek-vl手动多模态64k/8k')

    await clickButton('模型 3')
    expect(document.querySelector('.up-models')).toBeNull()
    await clickButton('模型 3')
    expect(api.callsTo('get', '/upstreams/1/models')).toHaveLength(1)
  })

  // 规则：手动添加模型把面板表单里的参数原样提交；成功后才清空模型名输入并刷新明细与列表
  it('模型面板：添加模型成功 → 提交参数、清空输入、刷新明细与列表', async () => {
    await open([upstream({ model_count: 1 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [] } })
      mock.on('post', '/upstreams/1/models', { data: {} })
    })
    await clickButton('模型 1')
    const name = () => modelPanel().querySelector('input[placeholder="模型名，如 gpt-4o"]') as HTMLInputElement
    await fillInput(name(), ' gpt-4o ')
    const listsBefore = api.callsTo('get', '/upstreams').length
    const modelsBefore = api.callsTo('get', '/upstreams/1/models').length

    await clickIn(modelPanel(), '添加')

    const posts = api.callsTo('post', '/upstreams/1/models')
    expect(posts).toHaveLength(1)
    // 名称去掉首尾空白；上下文/输出长度用面板默认值，多模态默认关
    expect(posts[0].data).toEqual({ model_name: 'gpt-4o', context_length: 1000000, max_output_length: 200000, multimodal: false })
    expect(name().value).toBe('')
    expect(api.callsTo('get', '/upstreams/1/models').length).toBe(modelsBefore + 1)
    expect(api.callsTo('get', '/upstreams').length).toBe(listsBefore + 1)
  })

  // 规则：添加失败（如重名 409）必须把错误摆出来，且保留已输入的模型名方便重试
  it('模型面板：添加模型失败 → 提示服务端错误并保留输入', async () => {
    await open([upstream({ model_count: 1 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [] } })
      mock.on('post', '/upstreams/1/models', { status: 409, data: { error: '模型已存在' } })
    })
    await clickButton('模型 1')
    const name = () => modelPanel().querySelector('input[placeholder="模型名，如 gpt-4o"]') as HTMLInputElement
    await fillInput(name(), 'gpt-4o')
    const listsBefore = api.callsTo('get', '/upstreams').length

    await clickIn(modelPanel(), '添加')

    expect(messagesOf('error').join('|')).toContain('添加模型失败：模型已存在')
    expect(name().value).toBe('gpt-4o')
    expect(api.callsTo('get', '/upstreams').length).toBe(listsBefore)
  })

  // 规则：点标签本体打开配置弹窗，保存走 PUT；点标签上的关闭按钮删除模型，走 DELETE
  it('模型面板：配置模型走 PUT；删除模型走 DELETE', async () => {
    await open([upstream({ model_count: 2 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [model('deepseek-chat'), model('deepseek-reasoner', { id: 12 })] } })
      mock.on('put', '/upstreams/1/models/12', { data: {} })
      mock.on('delete', '/upstreams/1/models/11', { data: {} })
    })
    await clickButton('模型 2')

    // 配置：点第二个标签 → 弹窗回填该模型 → 保存
    ;(modelPanel().querySelectorAll('.mtag')[1] as HTMLElement).click()
    await flush()
    expect(bodyHas('配置模型：deepseek-reasoner')).toBe(true)
    await clickButton('保存')

    const puts = api.callsTo('put', '/upstreams/1/models/12')
    expect(puts).toHaveLength(1)
    expect(puts[0].data).toEqual({ context_length: 128000, max_output_length: 8192, multimodal: false })
    expect(messagesOf('success')).toContain('已保存')

    // 删除：点第一个标签的关闭按钮
    ;(modelPanel().querySelector('.mtag .n-tag__close') as HTMLElement).click()
    await flush()
    expect(api.callsTo('delete', '/upstreams/1/models/11')).toHaveLength(1)
  })

  // 规则：模型标签上的复制按钮复制该模型的出口名称（上游名/模型名），且不触发点击标签打开配置弹窗
  it('模型面板：复制按钮把「上游名/模型名」写入剪贴板，不打开配置弹窗', async () => {
    const desc = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn(async (_text: string) => {})
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true, writable: true })
    try {
      await open([upstream({ model_count: 1 })], (mock) => {
        mock.on('get', '/upstreams/1/models', { data: { data: [model('deepseek-chat')] } })
      })
      await clickButton('模型 1')
      const copyBtn = modelPanel().querySelector('.mtag .mtag-copy') as HTMLButtonElement
      expect(copyBtn).toBeTruthy()
      expect(copyBtn.getAttribute('title')).toContain('deepseek/deepseek-chat')
      copyBtn.click()
      await flush()
      expect(writeText).toHaveBeenCalledWith('deepseek/deepseek-chat')
      expect(messagesOf('success')).toContain('已复制出口模型名称：deepseek/deepseek-chat')
      // 复制是标签内的独立动作：不能冒泡触发标签本体的配置弹窗
      expect(bodyHas('配置模型：deepseek-chat')).toBe(false)
    } finally {
      if (desc) Object.defineProperty(navigator, 'clipboard', desc)
      else delete (navigator as any).clipboard
    }
  })

  // 规则：拉取模型先预览（preview=true 只取候选、不写库）弹确认框；取消不发保存请求、不改库内模型
  it('模型面板：拉取模型先预览并弹选择框，取消时不保存', async () => {
    await open([upstream({ model_count: 1 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [model('deepseek-chat')] } })
      mock.on('post', '/upstreams/1/fetch-models', { data: { models: ['deepseek-chat', 'deepseek-reasoner'] } })
    })
    await clickButton('模型 1')
    const listsBefore = api.callsTo('get', '/upstreams').length

    await clickIn(modelPanel(), '拉取模型')

    const posts = api.callsTo('post', '/upstreams/1/fetch-models')
    expect(posts).toHaveLength(1)
    expect(posts[0].data).toEqual({ preview: true })
    expect(fetchModalOpen()).toBe(true)
    expect(bodyHas('选择要保存的模型：deepseek')).toBe(true)
    // 默认只勾选库里已有的模型，新出现的模型不默认勾选
    expect(isItemChecked('deepseek-chat')).toBe(true)
    expect(isItemChecked('deepseek-reasoner')).toBe(false)
    expect(bodyHas('已选 1 / 2')).toBe(true)

    await clickIn(fetchModal(), '取消')
    expect(fetchModalOpen()).toBe(false)
    // 取消后没有任何带 models 的保存请求，也不重查上游列表
    expect(api.callsTo('post', '/upstreams/1/fetch-models')).toHaveLength(1)
    expect(api.callsTo('get', '/upstreams')).toHaveLength(listsBefore)
    expect(messagesOf('success')).not.toContain('已保存所选模型（2 个）')
  })

  // 规则：支持多选、搜索过滤后「全选筛选结果」（不影响筛选外已选项）、全选全部、清空选择；
  // 确认后把勾选的模型名子集提交保存，并刷新上游列表与已展开的模型明细
  it('模型面板：勾选确认后保存所选模型子集并刷新列表与明细', async () => {
    await open([upstream({ model_count: 2 })], (mock) => {
      mock.on('get', '/upstreams/1/models', {
        data: {
          data: [
            model('openai/gpt-4o'),
            model('legacy-auto', { id: 15 }),
          ],
        },
      })
      mock.on('post', '/upstreams/1/fetch-models', (call) => {
        if (call.data?.preview) {
          return { data: { models: ['openai/gpt-4o', 'openai/gpt-4o-mini', 'anthropic/claude-3.5', 'deepseek/deepseek-chat'] } }
        }
        return { data: { models: call.data?.models ?? [] } }
      })
    })
    await clickButton('模型 2')
    const modelsBefore = api.callsTo('get', '/upstreams/1/models').length
    const listsBefore = api.callsTo('get', '/upstreams').length

    await clickIn(modelPanel(), '拉取模型')
    expect(fetchModalOpen()).toBe(true)
    // legacy-auto 不在上游返回里，不能被默认勾上带进保存集
    expect(isItemChecked('openai/gpt-4o')).toBe(true)
    expect(bodyHas('已选 1 / 4')).toBe(true)

    // 搜索 openai → 全选筛选结果 → 只追加勾中 openai 两个（已选的 1 个保留）
    const search = fetchModal().querySelector('input[placeholder^="搜索模型名"]') as HTMLInputElement
    expect(search).toBeTruthy()
    await fillInput(search, 'openai')
    expect(itemNames()).toEqual(['openai/gpt-4o', 'openai/gpt-4o-mini'])
    const selectFilteredBox = fetchModal().querySelector('.fetch-toolbar .n-checkbox') as HTMLElement
    expect(selectFilteredBox).toBeTruthy()
    selectFilteredBox.click()
    await flush()
    expect(bodyHas('已选 2 / 4')).toBe(true)

    // 清掉搜索后再单选一个 claude
    await fillInput(search, '')
    expect(itemNames()).toHaveLength(4)
    fetchItem('anthropic/claude-3.5').click()
    await flush()
    expect(bodyHas('已选 3 / 4')).toBe(true)

    // 全选全部 → 再取消一个 → 4 - 1 = 3
    await clickIn(fetchModal(), '全选全部')
    expect(bodyHas('已选 4 / 4')).toBe(true)
    fetchItem('openai/gpt-4o-mini').click()
    await flush()
    expect(bodyHas('已选 3 / 4')).toBe(true)

    // 再验证一次清空选择（回到 0），随后重新选回 3 个提交
    await clickIn(fetchModal(), '清空选择')
    expect(bodyHas('已选 0 / 4')).toBe(true)
    fetchItem('openai/gpt-4o').click()
    fetchItem('anthropic/claude-3.5').click()
    fetchItem('deepseek/deepseek-chat').click()
    await flush()
    expect(bodyHas('已选 3 / 4')).toBe(true)

    await clickIn(fetchModal(), '保存所选（3）')

    const posts = api.callsTo('post', '/upstreams/1/fetch-models')
    expect(posts).toHaveLength(2)
    expect(posts[1].data.preview).toBeUndefined()
    expect([...posts[1].data.models].sort()).toEqual(['anthropic/claude-3.5', 'deepseek/deepseek-chat', 'openai/gpt-4o'])
    expect(fetchModalOpen()).toBe(false)
    expect(api.callsTo('get', '/upstreams').length).toBe(listsBefore + 1)
    // 打开弹窗时拉一次库内模型算默认勾选，确认保存后再拉一次刷新展开面板
    expect(api.callsTo('get', '/upstreams/1/models').length).toBe(modelsBefore + 2)
    expect(messagesOf('success')).toContain('已保存所选模型（3 个）')
  })

  // 规则：已是手动添加的模型在选择框里锁定勾选并标注「手动保留」；保存失败留在弹窗并报错
  it('拉取模型：手动模型锁定保留；保存失败留在弹窗并提示错误', async () => {
    await open([upstream({ model_count: 2 })], (mock) => {
      mock.on('get', '/upstreams/1/models', {
        data: { data: [model('m-manual', { manual: true }), model('m-auto')] },
      })
      mock.on('post', '/upstreams/1/fetch-models', (call) => {
        if (call.data?.preview) return { data: { models: ['m-manual', 'm-auto'] } }
        return { status: 500, data: { error: 'db locked' } }
      })
    })
    // 不展开面板时走卡片「更多」菜单触发拉取同样进选择弹窗
    await clickMoreItem('拉取模型')

    expect(fetchModalOpen()).toBe(true)
    const manualBox = fetchItem('m-manual')
    expect(manualBox.classList.contains('n-checkbox--disabled')).toBe(true)
    expect(manualBox.classList.contains('n-checkbox--checked')).toBe(true)
    manualBox.click()
    await flush()
    expect(fetchItem('m-manual').classList.contains('n-checkbox--checked')).toBe(true)

    await clickIn(fetchModal(), '保存所选（2）')
    expect(messagesOf('error').join('|')).toContain('保存模型失败：db locked')
    expect(fetchModalOpen()).toBe(true)
  })

  // 规则：预览接口报错（非端点缺失）不弹选择框、给出错误提示
  it('拉取模型：预览失败时不弹选择框并提示错误', async () => {
    await open([upstream({ model_count: 1 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [model('deepseek-chat')] } })
      mock.on('post', '/upstreams/1/fetch-models', { status: 502, data: { error: 'fetch models: connection reset' } })
    })
    await clickMoreItem('拉取模型')
    expect(fetchModalOpen()).toBe(false)
    expect(messagesOf('error').join('|')).toContain('拉取模型失败')
  })


  // 规则：保存请求在途时勾选控件全部禁用；提交内容与成功提示按点击「保存所选」瞬间
  // 的快照计算，保存期间用户改不了勾选，提示数量与实际提交集合一致
  it('拉取模型：保存请求在途时勾选控件禁用，提示数量等于实际提交集合', async () => {
    let resolveSave!: (v: any) => void
    const savePending = new Promise<any>((resolve) => { resolveSave = resolve })
    await open([upstream({ model_count: 1 })], (mock) => {
      mock.on('get', '/upstreams/1/models', { data: { data: [model('m1')] } })
      mock.on('post', '/upstreams/1/fetch-models', (call) => {
        if (call.data?.preview) return { data: { models: ['m1', 'm2', 'm3'] } }
        return savePending
      })
    })
    await clickMoreItem('拉取模型')
    expect(fetchModalOpen()).toBe(true)
    fetchItem('m2').click()
    await flush()
    expect(bodyHas('已选 2 / 3')).toBe(true)

    await clickIn(fetchModal(), '保存所选（2）')
    // 请求挂起中：行勾选、工具条与取消按钮都应禁用，继续点击不会改变已选集合
    expect(fetchItem('m1').classList.contains('n-checkbox--disabled')).toBe(true)
    expect(fetchItem('m3').classList.contains('n-checkbox--disabled')).toBe(true)
    fetchItem('m3').click()
    await flush()
    expect(bodyHas('已选 2 / 3')).toBe(true)
    const cancelBtn = buttonsIn(fetchModal()).find((b) => (b.textContent ?? '').replace(/\s+/g, '') === '取消')
    expect(cancelBtn?.disabled).toBe(true)

    resolveSave({ data: { models: ['m1', 'm2'] } })
    await flush(5)
    const posts = api.callsTo('post', '/upstreams/1/fetch-models')
    expect(posts).toHaveLength(2)
    expect(posts[1].data.models).toEqual(['m1', 'm2'])
    expect(fetchModalOpen()).toBe(false)
    expect(messagesOf('success')).toContain('已保存所选模型（2 个）')
  })

  // 规则：保存成功后进入列表/明细刷新阶段时，保存锁必须已经释放——期间对另一上游
  // 打开拉取模型弹窗应可正常取消，不能因为上一个保存的 reload 还挂着而被卡住
  it('拉取模型：保存成功后的刷新在途时，新开的拉取弹窗仍可取消', async () => {
    let resolveReload!: (v: any) => void
    const reloadPending = new Promise<any>((resolve) => { resolveReload = resolve })
    const list = [
      upstream({ id: 1, name: 'alpha', model_count: 1 }),
      upstream({ id: 2, name: 'beta', model_count: 1 }),
    ]
    await open(list, (mock) => {
      // 第二次 GET /upstreams（保存后的 reload）挂起，制造「刷新未完成」窗口
      mock.on('get', '/upstreams', () => reloadPending)
      mock.on('get', '/upstreams/1/models', { data: { data: [model('m1')] } })
      mock.on('get', '/upstreams/2/models', { data: { data: [model('b1', { id: 21, upstream_id: 2 })] } })
      mock.on('post', '/upstreams/1/fetch-models', (call) => {
        if (call.data?.preview) return { data: { models: ['m1', 'm2'] } }
        return { data: { models: call.data?.models ?? [] } }
      })
      mock.on('post', '/upstreams/2/fetch-models', { data: { models: ['b1'] } })
    })

    await clickMoreItem('拉取模型')
    expect(fetchModalOpen()).toBe(true)
    await clickIn(fetchModal(), '保存所选（1）')
    // 保存接口已返回、reload 挂起中：旧弹窗关闭，保存锁应已释放
    expect(fetchModalOpen()).toBe(false)

    // 展开第二张卡片的模型面板并发起拉取，打开新弹窗
    const cards = Array.from(document.querySelectorAll('.up-card')) as HTMLElement[]
    expect(cards).toHaveLength(2)
    const expandBtn = buttonsIn(cards[1]).find((b) => (b.textContent ?? '').replace(/\s+/g, '').startsWith('模型'))
    expect(expandBtn).toBeTruthy()
    expandBtn!.click()
    await flush()
    const panel = cards[1].querySelector('.up-models') as HTMLElement | null
    expect(panel).toBeTruthy()
    const fetchBtn = buttonsIn(panel!).find((b) => (b.textContent ?? '').replace(/\s+/g, '') === '拉取模型')
    expect(fetchBtn).toBeTruthy()
    fetchBtn!.click()
    await flush()
    expect(fetchModalOpen()).toBe(true)
    expect(bodyHas('选择要保存的模型：beta')).toBe(true)

    const cancelBtn = buttonsIn(fetchModal()).find((b) => (b.textContent ?? '').replace(/\s+/g, '') === '取消')
    expect(cancelBtn?.disabled).toBe(false)
    await clickIn(fetchModal(), '取消')
    expect(fetchModalOpen()).toBe(false)

    // 放行挂起的 reload，避免测试结束时留下未决请求
    resolveReload({ data: { data: list } })
    await flush(5)
  })

  // 规则：新建上游不再隐式 fetch_models=true 把上游所有模型一次性灌库；模型建完后通过「拉取模型」勾选添加
  it('添加上游：默认不静默全量拉取模型（fetch_models=false）', async () => {
    await open()
    await clickButton('添加上游')
    await fillInput(inputByLabel('名称'), 'or')
    await fillInput(inputByLabel('Base URL'), 'https://openrouter.ai/api/v1')
    await fillInput(inputByLabel('API Key'), 'sk-or')

    api.on('post', '/upstreams', { data: upstream({ id: 2, name: 'or' }) })
    await clickButton('添加')

    const posts = api.callsTo('post', '/upstreams')
    expect(posts).toHaveLength(1)
    expect(posts[0].data.fetch_models).toBe(false)
    expect(api.callsTo('post', '/upstreams/2/fetch-models')).toHaveLength(0)
  })

  // 规则：列表为空时给出空态与引导（而不是一片空白）
  it('列表为空：显示空态与添加引导', async () => {
    await open([])
    expect(bodyHas('暂无上游')).toBe(true)
    expect(bodyHas('点击「添加上游」接入第一个 LLM 服务')).toBe(true)
  })

  // 规则：多 Key 表单按配置顺序提交 keys 数组（每行含启用开关与日/月限额）；
  // 未填写的新行不提交，新建只填一把 key 时等价于旧的单 key 创建。
  it('多 Key：按顺序提交 key 列表、启用开关与日/月 token 限额', async () => {
    await open()
    await clickButton('添加上游')
    await fillInput(inputByLabel('名称'), 'mk')
    await fillInput(inputByLabel('Base URL'), 'https://x/v1')
    await fillInput(inputByLabel('API Key'), 'sk-k1')
    await clickButton('添加 Key')
    let rows = Array.from(document.querySelectorAll('.key-row')) as HTMLElement[]
    expect(rows).toHaveLength(2)
    await fillInput(rows[1].querySelector('.key-row-main input') as HTMLInputElement, 'sk-k2')
    const nums = Array.from(rows[1].querySelectorAll('.key-row-limits .n-input-number input')) as HTMLInputElement[]
    expect(nums).toHaveLength(2)
    await fillInput(nums[0], '1000')
    await fillInput(nums[1], '20000')
    // 关闭第二把 key 的启用开关
    ;(rows[1].querySelector('.n-switch') as HTMLElement).click()
    await flush()

    api.on('post', '/upstreams', { data: upstream({ id: 2, name: 'mk' }) })
    await clickButton('添加')
    const posts = api.callsTo('post', '/upstreams')
    expect(posts).toHaveLength(1)
    expect(posts[0].data.keys).toEqual([
      { api_key: 'sk-k1', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
      { api_key: 'sk-k2', enabled: false, daily_token_limit: 1000, monthly_token_limit: 20000 },
    ])
  })

  // 规则：编辑多 key 上游时按列表回填（掩码值原样显示、保存原样回传）；上移/下移
  // 改变顺序，移除 Key 只删当前 key 行，最终 keys 数组即完整目标列表。
  it('多 Key：编辑回填、排序、移除 Key 与掩码原样提交', async () => {
    const keys = [
      { id: 5, api_key: 'sk-a****1111', enabled: true, daily_token_limit: 100, monthly_token_limit: 200 },
      { id: 6, api_key: 'sk-b****2222', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
    ]
    await open([upstream({ keys })])
    await clickButton('编辑')
    let rows = Array.from(document.querySelectorAll('.key-row')) as HTMLElement[]
    expect(rows).toHaveLength(2)
    expect((rows[0].querySelector('.key-row-main input') as HTMLInputElement).value).toBe('sk-a****1111')
    expect((rows[1].querySelector('.key-row-main input') as HTMLInputElement).value).toBe('sk-b****2222')

    // 第二行上移 → 顺序 [6, 5]
    const upBtn = buttonsIn(rows[1]).find(b => (b.textContent ?? '').replace(/\s+/g, '') === '上移')
    expect(upBtn).toBeTruthy()
    upBtn!.click()
    await flush()
    rows = Array.from(document.querySelectorAll('.key-row')) as HTMLElement[]
    expect((rows[0].querySelector('.key-row-main input') as HTMLInputElement).value).toBe('sk-b****2222')

    // 移除当前第二行（原第一把 key）→ 只剩 id 6
    const rmBtn = buttonsIn(rows[1]).find(b => (b.textContent ?? '').replace(/\s+/g, '') === '移除Key')
    expect(rmBtn).toBeTruthy()
    rmBtn!.click()
    await flush()
    rows = Array.from(document.querySelectorAll('.key-row')) as HTMLElement[]
    expect(rows).toHaveLength(1)

    api.on('put', '/upstreams/1', { data: upstream({ keys: [keys[1]] }) })
    await clickButton('保存')
    const puts = api.callsTo('put', '/upstreams/1')
    expect(puts).toHaveLength(1)
    expect(puts[0].data.keys).toEqual([
      { id: 6, api_key: 'sk-b****2222', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
    ])
  })
})
