<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { NButton, NSpace, NInput, NInputNumber, NSwitch, NDatePicker, useMessage, useDialog, type DropdownOption } from 'naive-ui'
import { createUpstream, updateUpstream, deleteUpstream, previewModels, saveSelectedModels, listModels, addModel, updateModel, deleteModel, testUpstream, testUpstreamConfig, type Upstream, type UpstreamKey, type UpstreamModel, type UpstreamStatusFilter } from '@/api/upstreams'
import { listBalanceHistory, refreshBalance, refreshAllBalances, type BalanceSnapshot } from '@/api/balances'
import { exportConfig, importConfig, type ConfigFile } from '@/api/config'
import { configFileName, parseConfigFile, describeConfigFile, describeImportResult, downloadJSON } from '@/utils/configTransfer'
import { expiryToISO, isoToExpiry, isExpired } from '@/utils/upstreamStatus'
import { UPSTREAM_TAG_OPTIONS } from '@/utils/upstreamTag'
import { connectivityView, type ConnectivityView } from '@/utils/connectivity'
import { presetSelectOptions, findPreset } from '@/utils/upstreamPresets'
import { errText } from '@/utils/errText'
import { useUpstreamList } from '@/composables/useUpstreamList'
import { CTX_PRESETS, useUpstreamColumns } from '@/composables/useUpstreamColumns'
import AppIcon from '@/components/AppIcon.vue'
import PageHeader from '@/components/PageHeader.vue'
import EmptyState from '@/components/EmptyState.vue'
import UpstreamCard, { type NewModelInput } from '@/components/UpstreamCard.vue'

const message = useMessage()
// 列表 + 启用状态过滤 + 余额快照：两套皮肤共用（含请求序号守卫与切档只重查
// 列表），见 composables/useUpstreamList.ts
const { upstreams, statusFilter, balancesByUpstream, load, loadList, toggleEnabled } = useUpstreamList()

// 列表加载态：卡片栅格自身没有加载反馈，刷新时整片压暗，页头刷新按钮转圈
const loading = ref(false)
let inflight = 0
async function withLoading<T>(fn: () => Promise<T>): Promise<T> {
  inflight++
  loading.value = true
  try {
    return await fn()
  } finally {
    inflight--
    if (inflight <= 0) {
      inflight = 0
      loading.value = false
    }
  }
}
/** 重查列表 + 余额快照（进入加载态） */
async function reload() {
  await withLoading(load)
}
/**
 * 切换启用状态档位：与 useUpstreamList.setStatusFilter 同序（先切档位再重查
 * 列表，口径仍由后端过滤决定）；这里自己拿 loadList 的 promise，才能接上
 * 加载态。
 */
async function setFilter(v: UpstreamStatusFilter) {
  statusFilter.value = v
  await withLoading(loadList)
}

/**
 * 破坏性操作的二次确认：用 naive 的 dialog.warning（警告色图标 + 警告色确认
 * 按钮）；提供者在 App.vue 根部。
 */
const dialog = useDialog()
const showForm = ref(false)
// 多 key 表单：每行一把 key（api_key + 启用 + 日/月 token 限额），数组顺序即
// 配置顺序（网关按顺序优先使用）。新建默认给一个空行，保存时丢弃未填写的新行。
function newKeyRow(): UpstreamKey {
  return { api_key: '', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 }
}
function initialForm(): Upstream & { fetch_models?: boolean } {
  return { name: '', base_url: '', api_key: '', keys: [newKeyRow()], format: 'openai', extra_endpoints: [], remark: '', tag: 'official', enabled: true, daily_token_limit: 0, monthly_token_limit: 0, max_concurrent: 100, expires_at: null, fetch_models: false }
}
/** 表单里实际要提交的 key 列表：新行（无 id）且 api_key 留空的丢弃；已有行即使
 * api_key 留空/掩码也保留（后端据此沿用库存真 key）。 */
function normalizedFormKeys(): UpstreamKey[] {
  return (form.value.keys ?? [])
    .map(k => ({
      ...(k.id ? { id: k.id } : {}),
      api_key: k.api_key ?? '',
      enabled: k.enabled !== false,
      daily_token_limit: k.daily_token_limit ?? 0,
      monthly_token_limit: k.monthly_token_limit ?? 0,
    }))
    .filter(k => k.id || k.api_key.trim() !== '')
}
/** 表单主 key：第一把启用且非空的 key（连通性测试等旧版单 key 入口用）。 */
function primaryFormKey(): string {
  const keys = form.value.keys ?? []
  const pick = keys.find(k => k.enabled && k.api_key.trim() !== '') ?? keys.find(k => k.api_key.trim() !== '')
  return pick?.api_key ?? ''
}
function addKey() { form.value.keys = [...(form.value.keys ?? []), newKeyRow()] }
function removeKey(i: number) { form.value.keys = (form.value.keys ?? []).filter((_, j) => j !== i) }
function moveKey(i: number, dir: -1 | 1) {
  const keys = [...(form.value.keys ?? [])]
  const j = i + dir
  if (j < 0 || j >= keys.length) return
  ;[keys[i], keys[j]] = [keys[j], keys[i]]
  form.value.keys = keys
}
const form = ref<Upstream & { fetch_models?: boolean }>(initialForm())
// 日期选择器的 v-model 是 epoch ms（n-date-picker 默认行为），保存时再转成
// ISO 字符串；null = 不填 = 永久有效。
const expiryPicker = ref<number | null>(null)
const editing = ref<Upstream | null>(null)
// 内置上游预设快捷选择：只在「添加」时展示（编辑已有上游不套模板）。选中
// 带出 base_url、format 与附加端点，名称/Key/限额仍由用户填，带出后字段也
// 保持可改；清空选择（自定义）不动已填内容。
const presetKey = ref<string | null>(null)
const presetOptions = presetSelectOptions()
const activePreset = computed(() => findPreset(presetKey.value))
function onPresetSelect(key: string | null) {
  presetKey.value = key
  const p = findPreset(key)
  if (!p) return
  form.value.base_url = p.baseUrl
  form.value.format = p.format
  form.value.extra_endpoints = (p.extra ?? []).map(e => ({ format: e.format, base_url: e.baseUrl }))
}
// 附加格式端点：其余协议格式的原生入口，入站请求格式命中时网关原生直通
// （不再转译）。同一 format 只允许出现一次且不得与主格式重复（后端同样
// 400 拒绝）——有重复时表单内提示并阻止保存，由用户删除重复项。
const FORMAT_LABELS: Record<string, string> = { openai: 'OpenAI', anthropic: 'Anthropic', responses: 'Responses' }
const extraEndpointError = computed(() => {
  const eps = form.value.extra_endpoints ?? []
  const seen = new Set<string>()
  for (const ep of eps) {
    if (ep.format === form.value.format) return `附加端点与主格式重复（${FORMAT_LABELS[ep.format] ?? ep.format}），请删除重复项`
    if (seen.has(ep.format)) return `附加端点格式重复（${FORMAT_LABELS[ep.format] ?? ep.format}），请删除重复项`
    seen.add(ep.format)
  }
  return ''
})
// 三种协议中主格式占一种，附加端点最多再加其余两种
const canAddEndpoint = computed(() => (form.value.extra_endpoints ?? []).length < 2)
function addExtraEndpoint() {
  if (!canAddEndpoint.value) return
  const used = new Set([form.value.format, ...(form.value.extra_endpoints ?? []).map(e => e.format)])
  const free = ['openai', 'anthropic', 'responses'].find(f => !used.has(f)) ?? 'openai'
  form.value.extra_endpoints = [...(form.value.extra_endpoints ?? []), { format: free, base_url: '' }]
}
function removeExtraEndpoint(i: number) {
  form.value.extra_endpoints = (form.value.extra_endpoints ?? []).filter((_, j) => j !== i)
}
// 展开了模型面板的卡片（可同时多张）；模型明细按需加载，未加载时卡片拿到空数组
const expandedIds = ref<number[]>([])
const expiredInView = computed(() => upstreams.value.filter((u) => isExpired(u)).length)
const modelsByUpstream = ref<Record<number, UpstreamModel[]>>({})
// 成功新增模型后给对应上游 +1：卡片据此清空模型名输入（失败时保留，方便重试）
const modelFormEpoch = ref<Record<number, number>>({})
const showModelForm = ref(false)
const modelFormUpstreamId = ref(0)
const modelForm = ref<UpstreamModel | null>(null)
const fetchingId = ref<number | null>(null)
const refreshingId = ref<number | null>(null)
const testingId = ref<number | null>(null)
// 表单内连通性测试：结果按 成功/警告/失败 三档就地展示在按钮下方
const formTesting = ref(false)
const formTestResult = ref<ConnectivityView | null>(null)
// 附加端点的逐个测试结果（主端点结果仍在 formTestResult）
const formExtraTestResults = ref<{ format: string; view: ConnectivityView }[]>([])
const showHistory = ref(false)
const historyUpstream = ref<Upstream | null>(null)
const historyRows = ref<BalanceSnapshot[]>([])
const historyTotal = ref(0)
const historyPage = ref(1)
const historyPageSize = 10
const historyLoading = ref(false)
// 配置导出/导入：导入先选文件、确认摘要后再执行（同名覆盖、不同名保留）
const importInput = ref<HTMLInputElement | null>(null)
const pendingImport = ref<ConfigFile | null>(null)
const importing = ref(false)

// Heuristic: detect cases where the upstream likely does not expose a
// models-listing endpoint (e.g. anthropic-compat providers that only
// implement /messages). Returns true when we should show a friendly
// "add manually" hint rather than a hard error.
function isModelsEndpointUnsupported(e: any): boolean {
  const r = e?.response
  if (!r) return false
  const status = r.status
  const text = (typeof r.data === 'string' ? r.data : r.data?.error) || ''
  // 404 from the gateway's fetch handler means upstream returned 404/empty
  if (status === 502) {
    if (/upstream\s+404/i.test(text)) return true
    // empty/blank upstream body also suggests endpoint doesn't exist
    if (/upstream\s+\d+\s*:\s*(\s|$)/i.test(text)) return true
  }
  if (status === 404) return true
  return false
}

async function doExport() {
  try {
    const data = await exportConfig()
    downloadJSON(data, configFileName(new Date()))
    message.success(`已导出 ${data.upstreams.length} 个上游、${data.aliases.length} 个别名的配置（文件含 API Key，请妥善保管）`)
  } catch (e) {
    message.error('导出失败：' + errText(e))
  }
}
function chooseImportFile() { importInput.value?.click() }
function onImportFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = '' // 清空选择，同一文件可重复导入
  if (!file) return
  file.text().then((text) => {
    try {
      pendingImport.value = parseConfigFile(text)
    } catch (err) {
      message.error('导入失败：' + (err instanceof Error ? err.message : String(err)))
    }
  }).catch((err) => {
    message.error('读取文件失败：' + (err instanceof Error ? err.message : String(err)))
  })
}
async function doImport() {
  const payload = pendingImport.value
  if (!payload || importing.value) return
  importing.value = true
  try {
    const res = await importConfig(payload)
    pendingImport.value = null
    message.success(describeImportResult(res))
    // 文件里带禁用上游而当前只看「启用中」时它们不进列表——提醒一句，
    // 免得以为没导进去。
    if (payload.upstreams.some((u) => u.enabled === false) && statusFilter.value === 'enabled') {
      message.warning('导入包含已禁用的上游；当前只看「启用中」，切到「已禁用」或「全部」可见')
    }
    await reload()
  } catch (e) {
    message.error('导入失败：' + errText(e))
  } finally {
    importing.value = false
  }
}
async function save() {
  try {
    // key 列表归一：丢弃未填写的新行；保存时总是带 keys（数组即完整列表，空数组
    // 表示清空全部 key）。旧版 api_key 字段同步为主 key 镜像，供兼容路径使用。
    form.value.keys = normalizedFormKeys()
    form.value.api_key = primaryFormKey()
    // 有效期由独立的选择器 ref 持有，提交前转成 ISO 覆写——这样清空选择器时
    // 会显式发出 null（后端据此清除有效期），而不是把字段整个省掉。
    form.value.expires_at = expiryToISO(expiryPicker.value)
    // 备注同样在提交前归一：去掉首尾空白，没填就是空串（后端不 trim，与 keys 一致）
    form.value.remark = (form.value.remark ?? '').trim()
    // 附加端点归一与重复检查：撞车主格式/列表内重复时阻止保存并提示删除
    // 重复项（后端同样 400，这里是更早、更可操作的提示）。
    if (extraEndpointError.value) {
      message.error(extraEndpointError.value)
      return
    }
    form.value.extra_endpoints = (form.value.extra_endpoints ?? []).map(e => ({ format: e.format, base_url: e.base_url.trim() }))
    if (form.value.extra_endpoints.some(e => !e.base_url)) {
      message.warning('附加端点的 Base URL 不能为空，请填写或删除该行')
      return
    }
    const created = !editing.value?.id
    const createdEnabled = form.value.enabled
    if (!created) {
      await updateUpstream(editing.value!.id!, form.value)
    } else {
      await createUpstream(form.value)
    }
    showForm.value = false
    editing.value = null
    resetForm()
    await reload()
    if (!created) {
      message.success('已保存')
    } else if (!createdEnabled && statusFilter.value === 'enabled') {
      // 新建为禁用而当前只看「启用中」时新行不可见——没有提示就像没建成，
      // 重复提交会撞同名 400。
      message.warning('已添加为禁用状态；当前只看「启用中」，切到「已禁用」或「全部」可见')
    } else {
      message.success('已添加')
    }
  } catch (e) {
    message.error('保存失败：' + errText(e))
  }
}
function resetForm() { form.value = initialForm(); expiryPicker.value = null; presetKey.value = null; formExtraTestResults.value = [] }
// When editing, keep the masked key returned by the list endpoint as the
// field value. The backend detects the masked placeholder and skips
// overwriting the stored secret; if the user types a new key, it gets saved.
// extra_endpoints 深拷贝进表单：直接引用列表行的数组会让编辑中的改动（含
// 未保存就取消）直接写进列表数据。
function edit(u: Upstream) {
  editing.value = u
  const stored = (u.keys ?? []).map(k => ({ ...k }))
  // 兼容未返回 keys 的旧数据/旧接口：用单 key 字段合成一行；已经是多 key（含
  // 空列表）则以列表为准，空列表仍留一个空行方便直接添加。
  const keys = u.keys === undefined && u.api_key ? [{ api_key: u.api_key, enabled: true, daily_token_limit: 0, monthly_token_limit: 0 }] : stored
  form.value = { ...u, keys: keys.length ? keys : [newKeyRow()], tag: u.tag ?? 'official', extra_endpoints: (u.extra_endpoints ?? []).map(e => ({ ...e })) }
  expiryPicker.value = isoToExpiry(u.expires_at)
  presetKey.value = null
  formTestResult.value = null
  formExtraTestResults.value = []
  showForm.value = true
}
function add() { editing.value = null; resetForm(); formTestResult.value = null; showForm.value = true }
async function del(id: number) {
  try {
    await deleteUpstream(id)
    await reload()
  } catch (e) {
    // 与 Keys/Aliases 的删除同款：失败必须提示，否则按钮看起来没反应
    message.error('删除失败：' + errText(e))
  }
}

/** 删除上游的二次确认（警告级对话框，确认后才真删） */
function confirmDelete(u: Upstream) {
  dialog.warning({
    title: '删除上游',
    content: `确定删除「${u.name}」？该操作不可撤销。`,
    positiveText: '确认删除',
    negativeText: '取消',
    onPositiveClick: () => del(u.id as number),
  })
}

/** 禁用上游的二次确认（配置保留，只是不再接请求） */
function confirmDisable(u: Upstream) {
  dialog.warning({
    title: '禁用上游',
    content: `确定禁用「${u.name}」？禁用后不再接收请求，配置会保留。`,
    positiveText: '确认禁用',
    negativeText: '取消',
    onPositiveClick: () => toggleEnabled(u, false),
  })
}
// 拉取模型先预览后确认：preview 只回源不落库，弹窗里勾选要保存的模型后才写库。
// 避免 OpenRouter 这类模型大户一次灌入几百个模型、事后再手动去库里删。
const showFetchModal = ref(false)
const fetchTarget = ref<{ id: number; name: string } | null>(null)
const fetchOptions = ref<string[]>([])
const fetchSelected = ref<string[]>([])
const fetchKeyword = ref('')
const fetchSaving = ref(false)
const fetchManualNames = ref<string[]>([])
const fetchExistingNames = ref<string[]>([])

const fetchManualSet = computed(() => new Set(fetchManualNames.value))
const fetchExistingSet = computed(() => new Set(fetchExistingNames.value))
const fetchSelectedSet = computed(() => new Set(fetchSelected.value))
// 已是手动模型的条目锁定勾选（后端 ReplaceModels 永远保留手动行，置灰勾选与真实结果一致）
const fetchFixedManual = computed(() => fetchOptions.value.filter(n => fetchManualSet.value.has(n)))
const fetchFiltered = computed(() => {
  const kw = fetchKeyword.value.trim().toLowerCase()
  if (!kw) return fetchOptions.value
  return fetchOptions.value.filter(n => n.toLowerCase().includes(kw))
})
const fetchAllFilteredChecked = computed(() =>
  fetchFiltered.value.length > 0 && fetchFiltered.value.every(n => fetchSelectedSet.value.has(n)),
)
const fetchIndeterminate = computed(() =>
  !fetchAllFilteredChecked.value && fetchFiltered.value.some(n => fetchSelectedSet.value.has(n)),
)

async function fetchM(id: number) {
  if (fetchingId.value !== null) return
  fetchingId.value = id
  try {
    const u = upstreams.value.find(x => x.id === id)
    // 同时拿上游候选列表与库内已存模型：后者决定默认勾选（已保存的默认勾上）与「手动/已保存」标记
    const [names, current] = await Promise.all([previewModels(id), listModels(id)])
    modelsByUpstream.value[id] = current
    fetchTarget.value = { id, name: u?.name ?? `#${id}` }
    fetchOptions.value = Array.from(new Set(names.filter(n => typeof n === 'string' && n.trim() !== '')))
    fetchManualNames.value = current.filter(m => m.manual).map(m => m.model_name)
    fetchExistingNames.value = current.map(m => m.model_name)
    const savedSet = new Set(current.map(m => m.model_name))
    // 默认只勾选库里已有的模型：既有上游默认保持现状，新上游默认空选，不会一键全选几百个模型
    fetchSelected.value = fetchOptions.value.filter(n => savedSet.has(n))
    fetchKeyword.value = ''
    showFetchModal.value = true
  } catch (e) {
    if (isModelsEndpointUnsupported(e)) {
      message.warning(
        '该上游可能不支持自动拉取模型列表（如 DeepSeek 的 Anthropic 兼容端点仅提供 /messages）。请在下方手动添加模型名。',
        { duration: 10000 },
      )
      if (!expandedIds.value.includes(id)) {
        expandedIds.value = [...expandedIds.value, id]
        await loadModels(id)
      }
    } else {
      message.error('拉取模型失败：' + errText(e), { duration: 8000 })
    }
  } finally {
    fetchingId.value = null
  }
}

function toggleFetchOne(name: string, checked: boolean) {
  if (fetchSaving.value || fetchManualSet.value.has(name)) return
  const set = new Set(fetchSelected.value)
  if (checked) set.add(name)
  else set.delete(name)
  fetchSelected.value = Array.from(set)
}
/** 勾选/取消当前筛选出的模型（搜索状态下只作用筛选结果，不影响已选中的其它模型） */
function toggleFetchAllFiltered(checked: boolean) {
  if (fetchSaving.value) return
  const set = new Set(fetchSelected.value)
  for (const n of fetchFiltered.value) {
    if (checked) set.add(n)
    else if (!fetchManualSet.value.has(n)) set.delete(n)
  }
  fetchSelected.value = Array.from(set)
}
function selectAllFetched() {
  if (fetchSaving.value) return
  fetchSelected.value = [...fetchOptions.value]
}
function clearFetchSelected() {
  if (fetchSaving.value) return
  fetchSelected.value = [...fetchFixedManual.value]
}

async function confirmFetchModels() {
  const target = fetchTarget.value
  if (!target || fetchSaving.value || fetchOptions.value.length === 0) return
  // 入参快照：保存请求在途时勾选集合可能继续变化，提交内容与成功计数必须一致
  const selected = [...fetchSelected.value]
  fetchSaving.value = true
  try {
    await saveSelectedModels(target.id, selected)
  } catch (e) {
    message.error('保存模型失败：' + errText(e))
    return
  } finally {
    // 保存请求一返回就释放保存锁：后续列表/明细刷新不算「保存中」，否则期间新开的
    // 拉取弹窗会被 fetchSaving 卡住（无法取消/保存），要等旧流程刷新完才能操作
    fetchSaving.value = false
  }
  showFetchModal.value = false
  await reload()
  let loaded = true
  if (expandedIds.value.includes(target.id)) loaded = await loadModels(target.id)
  if (loaded) message.success(`已保存所选模型（${selected.length} 个）`)
}

async function loadModels(id: number): Promise<boolean> {
  try {
    modelsByUpstream.value[id] = await listModels(id)
    return true
  } catch (e) {
    message.error('加载模型列表失败：' + errText(e))
    return false
  }
}
/** 展开 / 收起卡片里的模型面板；首次展开时才加载模型明细 */
async function toggleModels(id: number) {
  if (expandedIds.value.includes(id)) {
    expandedIds.value = expandedIds.value.filter(x => x !== id)
    return
  }
  expandedIds.value = [...expandedIds.value, id]
  // 加载失败时置空数组占位，避免每次展开都重试同一个坏上游
  if (!modelsByUpstream.value[id]) {
    await loadModels(id)
    if (!modelsByUpstream.value[id]) modelsByUpstream.value[id] = []
  }
}
async function addM(id: number, input: NewModelInput) {
  try {
    await addModel(id, input.model_name, input.context_length, input.max_output_length, input.multimodal)
  } catch (e) {
    // 后端对已存在的同名模型回 409：必须把错误摆出来，否则按钮看似没反应
    message.error('添加模型失败：' + errText(e))
    return
  }
  // 成功后才清空模型名输入（卡片收到 epoch 变化），失败时保留方便重试
  modelFormEpoch.value = { ...modelFormEpoch.value, [id]: (modelFormEpoch.value[id] ?? 0) + 1 }
  await loadModels(id)
  await reload()
}
function openModelEdit(upstreamId: number, m: UpstreamModel) {
  modelFormUpstreamId.value = upstreamId
  modelForm.value = { ...m }
  showModelForm.value = true
}
async function saveModel() {
  const m = modelForm.value
  if (!m) return
  try {
    await updateModel(modelFormUpstreamId.value, m.id, m.context_length, m.max_output_length, m.multimodal)
    showModelForm.value = false
    modelForm.value = null
    await loadModels(modelFormUpstreamId.value)
    message.success('已保存')
  } catch (e) {
    message.error('保存失败：' + errText(e))
  }
}
async function delM(id: number, mid: number) {
  try {
    await deleteModel(id, mid)
    await loadModels(id)
    await reload()
  } catch (e) {
    message.error('删除模型失败：' + errText(e))
  }
}

async function refreshB(id: number) {
  if (refreshingId.value !== null) return
  refreshingId.value = id
  try {
    const s = await refreshBalance(id)
    balancesByUpstream.value = { ...balancesByUpstream.value, [id]: s }
    message.success('已刷新余额/额度')
  } catch (e) {
    message.error('刷新余额/额度失败：' + errText(e))
  } finally {
    refreshingId.value = null
  }
}

async function testRow(u: Upstream) {
  if (testingId.value !== null) return
  testingId.value = u.id as number
  try {
    const v = connectivityView(await testUpstream(u.id as number))
    const text = `「${u.name}」${v.text}`
    if (v.type === 'success') message.success(text, { duration: 6000 })
    else if (v.type === 'warning') message.warning(text, { duration: 8000 })
    else message.error(text, { duration: 8000 })
  } catch (e) {
    message.error('测试失败：' + errText(e))
  } finally {
    testingId.value = null
  }
}

// 表单内测试：编辑态把表单当前值（可能已改过地址/key）作为覆盖发给 by-id 端点
// ——key 还是掩码或留空时后端沿用库存真 key；新增态直接测表单里的配置。
// 附加端点逐个各测一次（同样走覆盖/掩码 key 约定），结果按格式分行展示。
async function testForm() {
  if (formTesting.value) return
  if (!form.value.base_url.trim()) {
    message.warning('请先填写 Base URL')
    return
  }
  formTesting.value = true
  formTestResult.value = null
  formExtraTestResults.value = []
  try {
    const r = editing.value?.id
      ? await testUpstream(editing.value.id, { base_url: form.value.base_url, api_key: primaryFormKey(), format: form.value.format })
      : await testUpstreamConfig({ base_url: form.value.base_url, api_key: primaryFormKey(), format: form.value.format })
    formTestResult.value = connectivityView(r)
  } catch (e) {
    formTestResult.value = { type: 'error', text: '测试失败：' + errText(e) }
  }
  for (const ep of form.value.extra_endpoints ?? []) {
    if (!ep.base_url.trim()) continue
    try {
      const r = editing.value?.id
        ? await testUpstream(editing.value.id, { base_url: ep.base_url, api_key: primaryFormKey(), format: ep.format })
        : await testUpstreamConfig({ base_url: ep.base_url, api_key: primaryFormKey(), format: ep.format })
      formExtraTestResults.value = [...formExtraTestResults.value, { format: ep.format, view: connectivityView(r) }]
    } catch (e) {
      formExtraTestResults.value = [...formExtraTestResults.value, { format: ep.format, view: { type: 'error', text: '测试失败：' + errText(e) } }]
    }
  }
  formTesting.value = false
}

async function openHistory(row: Upstream) {
  historyUpstream.value = row
  historyPage.value = 1
  showHistory.value = true
  await loadHistory()
}
async function loadHistory() {
  const id = historyUpstream.value?.id
  if (!id) return
  historyLoading.value = true
  try {
    const r = await listBalanceHistory(id, historyPage.value, historyPageSize)
    historyRows.value = r.data
    historyTotal.value = r.total
  } catch (e) {
    message.error('加载历史失败：' + errText(e))
  } finally {
    historyLoading.value = false
  }
}

// 余额/额度历史弹窗的表格列（上游列表本身已改为卡片，见 UpstreamCard.vue）
const { historyColumns } = useUpstreamColumns()

// 卡片头部「更多」菜单：正在执行的动作置灰，避免重复触发；删除项用错误色
// （--err），破坏性动作一律走页面级确认弹窗。
function moreOptions(u: Upstream): DropdownOption[] {
  const options: DropdownOption[] = [
    { label: '测试连通性', key: 'test', disabled: testingId.value !== null },
    { label: '拉取模型', key: 'fetch', disabled: fetchingId.value !== null },
    { label: '刷新余额', key: 'refresh', disabled: refreshingId.value !== null },
    { label: '余额/额度历史', key: 'history' },
  ]
  if (u.enabled) options.push({ label: '禁用', key: 'disable' })
  options.push({ label: '删除', key: 'delete', props: { style: 'color: var(--err)' } })
  return options
}
function onMore(key: string | number, u: Upstream) {
  const id = u.id as number
  if (key === 'test') testRow(u)
  else if (key === 'fetch') fetchM(id)
  else if (key === 'refresh') refreshB(id)
  else if (key === 'history') openHistory(u)
  else if (key === 'disable') confirmDisable(u)
  else if (key === 'delete') confirmDelete(u)
}

/** 卡片模板里反复用到的上游 id（列表接口保证有值） */
const idOf = (u: Upstream) => u.id as number

// 打开页面时后台静默刷新所有受支持 upstream 的余额/额度，完成后更新对应行；
// 失败不打扰用户（厂商接口超时/不支持时保持显示已有快照）
async function autoRefreshBalances() {
  try {
    const snaps = await refreshAllBalances()
    if (!snaps.length) return
    const map = { ...balancesByUpstream.value }
    for (const s of snaps) map[s.upstream_id] = s
    balancesByUpstream.value = map
  } catch { /* 静默降级 */ }
}

onMounted(() => {
  reload()
  autoRefreshBalances()
})
</script>

<template>
  <div>
    <PageHeader
      crumb="网关 / 上游管理"
      title="上游管理"
      description="一个上游可挂多种协议格式端点，入站格式命中时原生直通。点击卡片底部「模型」展开管理模型"
    >
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="reload">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
        <n-button secondary @click="chooseImportFile">
          <template #icon><AppIcon name="upload" :size="15" /></template>
          导入配置
        </n-button>
        <n-button secondary @click="doExport">
          <template #icon><AppIcon name="download" :size="15" /></template>
          导出配置
        </n-button>
        <n-button type="primary" @click="add">
          <template #icon><AppIcon name="plus" :size="15" /></template>
          添加上游
        </n-button>
      </template>
    </PageHeader>

    <!-- 工具条：左侧标题 + 数量 + 分段筛选，右侧导入/导出/添加（页面层，不套面板，避免卡片套卡片） -->
    <div class="toolbar filter-bar">
          <div class="bar-left">
            <span class="bar-title">上游列表</span>
            <span class="bar-count num">{{ upstreams.length }} 个</span>
            <div class="seg" role="group" aria-label="按启用状态筛选">
              <button :class="{ on: statusFilter === 'enabled' }" @click="setFilter('enabled')">启用中</button>
              <button :class="{ on: statusFilter === 'disabled' }" @click="setFilter('disabled')">已禁用</button>
              <button :class="{ on: statusFilter === 'all' }" @click="setFilter('all')">全部</button>
            </div>
          </div>
          <div class="bar-right">
            <n-tag v-if="expiredInView > 0" type="error" size="small" :bordered="false">{{ expiredInView }} 个已过期</n-tag>
            <span class="muted" style="font-size: var(--t-sm)">{{ expiredInView > 0 ? '过期上游即使开关开启也会被网关跳过，续期后自动恢复' : '开关与有效期共同决定上游是否参与网关调度' }}</span>
          </div>
    </div>

    <!-- 卡片栅格：宽屏 3 列、常规 2 列、窄屏 1 列；同排等高，展开模型面板的那张例外 -->
    <div class="up-grid" :class="{ loading }" :aria-busy="loading">
      <UpstreamCard
        v-for="u in upstreams"
        :key="u.id"
        :upstream="u"
        :balance="balancesByUpstream[idOf(u)]"
        :expanded="expandedIds.includes(idOf(u))"
        :models="modelsByUpstream[idOf(u)] ?? []"
        :fetching="fetchingId === idOf(u)"
        :fetch-disabled="fetchingId !== null"
        :more-options="moreOptions(u)"
        :model-form-epoch="modelFormEpoch[idOf(u)] ?? 0"
        @toggle="toggleEnabled(u, $event)"
        @edit="edit(u)"
        @more="onMore($event, u)"
        @history="openHistory(u)"
        @toggle-models="toggleModels(idOf(u))"
        @add-model="addM(idOf(u), $event)"
        @fetch-models="fetchM(idOf(u))"
        @edit-model="openModelEdit(idOf(u), $event)"
        @delete-model="delM(idOf(u), $event)"
      />
      <EmptyState
        v-if="!upstreams.length"
        :title="loading ? '加载中…' : '暂无上游'"
        :hint="loading ? '' : '点击「添加上游」接入第一个 LLM 服务'"
      />
    </div>

    <n-modal :show="showForm" @update:show="(show: boolean) => { if (!show) showForm = false }">
      <n-card :title="editing ? '编辑上游' : '添加上游'" :bordered="false" style="width: min(560px, calc(100vw - 32px))">
        <n-form label-placement="top">
          <n-form-item v-if="!editing" label="快捷配置">
            <div style="width: 100%">
              <n-select
                :value="presetKey"
                :options="presetOptions"
                clearable
                filterable
                placeholder="自定义（手动填写下方字段）"
                @update:value="onPresetSelect"
              />
              <div v-if="activePreset" class="hint">
                <span class="mono">{{ activePreset.baseUrl }}</span><span v-if="activePreset.hint">，{{ activePreset.hint }}</span>
              </div>
            </div>
          </n-form-item>
          <n-form-item label="名称"><n-input v-model:value="form.name" /></n-form-item>
          <n-form-item label="备注"><n-input v-model:value="form.remark" placeholder="备注（可选）" /></n-form-item>
          <n-form-item label="标记">
            <n-radio-group v-model:value="form.tag">
              <n-radio v-for="o in UPSTREAM_TAG_OPTIONS" :key="o.value" :value="o.value">{{ o.label }}</n-radio>
            </n-radio-group>
            <div class="hint">
              官方 = 厂商源站，中转 = 第三方转发。仅用于区分与展示，不影响路由与转发。
            </div>
          </n-form-item>
          <n-form-item label="Base URL"><n-input v-model:value="form.base_url" /></n-form-item>
          <n-form-item label="API Key">
            <div style="width: 100%">
              <div v-for="(k, i) in form.keys ?? []" :key="k.id ?? 'new-' + i" class="key-row">
                <div class="key-row-main">
                  <n-input
                    v-model:value="k.api_key"
                    type="password"
                    :placeholder="k.id ? '未修改将保持原 key' : '请输入 API Key'"
                    style="flex: 1 1 160px; min-width: 0"
                  />
                  <n-button size="tiny" quaternary :disabled="i === 0" @click="moveKey(i, -1)">上移</n-button>
                  <n-button size="tiny" quaternary :disabled="i === (form.keys?.length ?? 0) - 1" @click="moveKey(i, 1)">下移</n-button>
                  <n-button size="tiny" quaternary @click="removeKey(i)">移除 Key</n-button>
                </div>
                <div class="key-row-limits">
                  <n-space align="center" :size="6">
                    <n-switch v-model:value="k.enabled" size="small" />
                    <span class="key-label">启用</span>
                  </n-space>
                  <n-input-number
                    v-model:value="k.daily_token_limit"
                    size="small"
                    :min="0"
                    :step="1000"
                    placeholder="单日 token 上限（0 = 不限）"
                    style="flex: 1 1 130px; min-width: 0"
                  />
                  <n-input-number
                    v-model:value="k.monthly_token_limit"
                    size="small"
                    :min="0"
                    :step="10000"
                    placeholder="单月 token 上限（0 = 不限）"
                    style="flex: 1 1 130px; min-width: 0"
                  />
                </div>
              </div>
              <n-button size="small" dashed @click="addKey">添加 Key</n-button>
              <div class="hint">
                按配置顺序优先使用：前一把 key 返回 429 时自动冷却 60 秒并切换到下一把可用 key；日/月 token 上限 0 表示不限，超限的 key 会跳过。
              </div>
            </div>
          </n-form-item>
          <n-form-item label="格式（主）">
            <n-radio-group v-model:value="form.format">
              <n-radio value="openai">OpenAI</n-radio>
              <n-radio value="anthropic">Anthropic</n-radio>
              <n-radio value="responses">Responses</n-radio>
            </n-radio-group>
          </n-form-item>
          <n-form-item label="附加格式端点（可选）">
            <div style="width: 100%">
              <div v-for="(ep, i) in form.extra_endpoints ?? []" :key="i" class="endpoint-row">
                <n-select
                  v-model:value="ep.format"
                  :options="[
                    { label: 'OpenAI', value: 'openai' },
                    { label: 'Anthropic', value: 'anthropic' },
                    { label: 'Responses', value: 'responses' },
                  ]"
                  style="flex: 0 0 120px; min-width: 96px"
                />
                <n-input v-model:value="ep.base_url" placeholder="该格式端点的 Base URL" style="flex: 1 1 160px; min-width: 0" />
                <n-button size="small" quaternary @click="removeExtraEndpoint(i)">移除</n-button>
              </div>
              <n-button size="small" dashed :disabled="!canAddEndpoint" @click="addExtraEndpoint">添加端点</n-button>
              <div class="hint">
                该上游以其它协议格式提供服务的入口（如 DeepSeek 的 Anthropic 端点）。入站请求格式命中时原生直通，不再转译；未命中走主格式。
              </div>
              <n-alert v-if="extraEndpointError" type="warning" :bordered="false" style="margin-top: var(--s2)">
                {{ extraEndpointError }}
              </n-alert>
            </div>
          </n-form-item>
          <n-form-item label="连通性">
            <div style="width: 100%">
              <n-button size="small" :loading="formTesting" @click="testForm">测试连通性</n-button>
              <n-alert v-if="formTestResult" :type="formTestResult.type" :bordered="false" style="margin-top: var(--s2)">
                {{ formTestResult.text }}
              </n-alert>
              <n-alert
                v-for="r in formExtraTestResults"
                :key="r.format"
                :type="r.view.type"
                :bordered="false"
                style="margin-top: var(--s2)"
              >
                [{{ FORMAT_LABELS[r.format] ?? r.format }}] {{ r.view.text }}
              </n-alert>
            </div>
          </n-form-item>
          <n-form-item label="启用"><n-switch v-model:value="form.enabled" /></n-form-item>
          <n-form-item label="有效期至">
            <n-date-picker
              v-model:value="expiryPicker"
              type="datetime"
              clearable
              placeholder="不填表示永久有效"
              style="width: 100%"
            />
          </n-form-item>
          <n-form-item label="单日 token 上限">
            <n-input-number
              v-model:value="form.daily_token_limit"
              :min="0"
              :step="1000"
              placeholder="0 表示不限"
              style="width: 100%"
            />
          </n-form-item>
          <n-form-item label="单月 token 上限">
            <n-input-number
              v-model:value="form.monthly_token_limit"
              :min="0"
              :step="10000"
              placeholder="0 表示不限"
              style="width: 100%"
            />
          </n-form-item>
          <n-form-item label="并发上限">
            <n-input-number
              v-model:value="form.max_concurrent"
              :min="0"
              :step="10"
              placeholder="0 表示不限，默认 100"
              style="width: 100%"
            />
          </n-form-item>
        </n-form>
        <template #footer>
          <div class="modal-foot">
            <n-button @click="showForm = false">取消</n-button>
            <n-button type="primary" @click="save">{{ editing ? '保存' : '添加' }}</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
    <n-modal :show="showModelForm" @update:show="(show: boolean) => { if (!show) showModelForm = false }">
      <n-card :title="`配置模型：${modelForm?.model_name ?? ''}`" :bordered="false" style="width: min(440px, calc(100vw - 32px))">
        <n-form label-placement="top" v-if="modelForm">
          <n-form-item label="上下文长度（tokens）">
            <div style="width: 100%">
              <n-input-number v-model:value="modelForm.context_length" :min="0" :step="1000" style="width: 100%" />
              <n-space :size="6" style="margin-top: var(--s2)">
                <n-button
                  v-for="p in CTX_PRESETS"
                  :key="p.value"
                  size="small"
                  :type="modelForm.context_length === p.value ? 'primary' : 'default'"
                  quaternary
                  @click="modelForm.context_length = p.value"
                >{{ p.label }}</n-button>
              </n-space>
            </div>
          </n-form-item>
          <n-form-item label="最大输出长度（tokens）">
            <n-input-number v-model:value="modelForm.max_output_length" :min="0" :step="1000" style="width: 100%" />
          </n-form-item>
          <n-form-item label="多模态">
            <n-space align="center" :size="8">
              <n-switch v-model:value="modelForm.multimodal" />
              <span class="hint">支持图片等非文本输入</span>
            </n-space>
          </n-form-item>
        </n-form>
        <template #footer>
          <div class="modal-foot">
            <n-button @click="showModelForm = false">取消</n-button>
            <n-button type="primary" @click="saveModel">保存</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
    <!-- 拉取模型选择确认：预览不写库，确认勾选后才保存 -->
    <n-modal :show="showFetchModal" @update:show="(show: boolean) => { if (!show && !fetchSaving) showFetchModal = false }">
      <n-card :title="`选择要保存的模型：${fetchTarget?.name ?? ''}`" :bordered="false" style="width: min(680px, calc(100vw - 32px))">
        <n-input
          v-model:value="fetchKeyword"
          size="small"
          clearable
          placeholder="搜索模型名（如 gpt、claude、deepseek）…"
          aria-label="搜索模型名"
          class="fetch-search"
        />
        <div class="fetch-toolbar">
          <n-checkbox
            :checked="fetchAllFilteredChecked"
            :indeterminate="fetchIndeterminate"
            :disabled="fetchSaving || fetchFiltered.length === 0"
            @update:checked="toggleFetchAllFiltered"
          >全选{{ fetchKeyword.trim() ? '筛选结果' : '' }}</n-checkbox>
          <div class="fetch-tools">
            <n-button size="tiny" quaternary :disabled="fetchSaving || !fetchOptions.length" @click="selectAllFetched">全选全部</n-button>
            <n-button size="tiny" quaternary :disabled="fetchSaving" @click="clearFetchSelected">清空选择</n-button>
          </div>
          <span class="fetch-count num">已选 {{ fetchSelected.length }} / {{ fetchOptions.length }}</span>
        </div>
        <div class="fetch-list">
          <n-checkbox
            v-for="name in fetchFiltered"
            :key="name"
            class="fetch-item"
            :checked="fetchSelectedSet.has(name)"
            :disabled="fetchSaving || fetchManualSet.has(name)"
            @update:checked="(v: boolean) => toggleFetchOne(name, v)"
          >
            <span class="fetch-item-body">
              <span class="fetch-item-name mono">{{ name }}</span>
              <span v-if="fetchManualSet.has(name)" class="fetch-tag">手动保留</span>
              <span v-else-if="fetchExistingSet.has(name)" class="fetch-tag">已保存</span>
            </span>
          </n-checkbox>
          <EmptyState
            v-if="!fetchFiltered.length"
            :title="fetchOptions.length ? '没有匹配的模型' : '上游未返回模型'"
            :hint="fetchOptions.length ? '换个关键字试试' : '可取消后在卡片模型面板里手动添加模型名'"
          />
        </div>
        <p class="fetch-hint">
          保存后将以勾选结果为准：未勾选的自动模型会被移除，手动添加的模型始终保留；已保存模型的上下文/输出长度与多模态配置不变。
        </p>
        <template #footer>
          <div class="modal-foot">
            <n-button :disabled="fetchSaving" @click="showFetchModal = false">取消</n-button>
            <n-button type="primary" :loading="fetchSaving" :disabled="fetchOptions.length === 0" @click="confirmFetchModels">保存所选（{{ fetchSelected.length }}）</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
    <input ref="importInput" type="file" accept=".json,application/json" style="display: none" @change="onImportFile" />
    <n-modal :show="pendingImport !== null" @update:show="(show: boolean) => { if (!show) pendingImport = null }">
      <n-card title="导入配置" :bordered="false" style="width: min(440px, calc(100vw - 32px))">
        <p class="modal-text">
          {{ pendingImport ? describeConfigFile(pendingImport) : '' }}
        </p>
        <template #footer>
          <div class="modal-foot">
            <n-button @click="pendingImport = null">取消</n-button>
            <n-button type="primary" :loading="importing" @click="doImport">开始导入</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
    <n-modal :show="showHistory" @update:show="(show: boolean) => { if (!show) showHistory = false }">
      <n-card :title="`余额/额度历史：${historyUpstream?.name ?? ''}`" :bordered="false" style="width: min(640px, calc(100vw - 32px))">
        <n-data-table
          :bordered="false"
          size="small"
          :columns="historyColumns"
          :data="historyRows"
          :loading="historyLoading"
          :row-key="(row: BalanceSnapshot) => row.id"
        >
          <template #empty>
            <EmptyState title="暂无余额/额度历史" />
          </template>
        </n-data-table>
        <div class="pager">
          <n-pagination
            v-model:page="historyPage"
            :item-count="historyTotal"
            :page-size="historyPageSize"
            @update:page="loadHistory"
          />
        </div>
      </n-card>
    </n-modal>
  </div>
</template>

<style scoped>
/* 工具条：左侧标题 + 数量 + 分段筛选，右侧操作（页面层，间距用全局 .toolbar） */
.bar-left {
  display: flex;
  align-items: center;
  gap: var(--s3);
  flex-wrap: wrap;
  min-width: 0;
}

/* 上游卡片栅格：列数随内容区宽度变化（1400 宽 3 列、1000 宽左右 2 列、窄屏 1 列） */
.up-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(340px, 100%), 1fr));
  gap: var(--s4);
  align-items: stretch;
  transition: opacity var(--dur) var(--ease);
}
/* 有卡片展开模型面板时，同排其它卡片保持原高，只有展开的那张变高 */
.up-grid:has(.up-card.open) {
  align-items: start;
}
/* 刷新时整片压暗（页头刷新按钮同时转圈） */
.up-grid.loading {
  opacity: 0.55;
}
.up-grid > .empty-hint {
  grid-column: 1 / -1;
}
.bar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--s2);
  margin-left: auto;
}
.bar-title {
  font-size: var(--t-base);
  font-weight: 600;
  color: var(--text-1);
  white-space: nowrap;
}
.bar-count {
  font-size: var(--t-sm);
  color: var(--text-4);
}

/* 表单里的说明文字与端点行 */
.hint {
  margin-top: var(--s2);
  font-size: var(--t-sm);
  line-height: 1.6;
  color: var(--text-3);
}
.endpoint-row {
  display: flex;
  align-items: center;
  gap: var(--s2);
  margin-bottom: var(--s2);
  flex-wrap: wrap;
}
/* 多 key 表单行：密钥输入 + 排序/移除在上，启用与日/月限额在下 */
.key-row {
  display: flex;
  flex-direction: column;
  gap: var(--s2);
  padding: var(--s2);
  margin-bottom: var(--s2);
  border: 1px solid var(--border);
  border-radius: var(--r-md);
  background: var(--bg-subtle);
}
.key-row-main {
  display: flex;
  align-items: center;
  gap: var(--s1);
}
.key-row-limits {
  display: flex;
  align-items: center;
  gap: var(--s2);
  flex-wrap: wrap;
}
.key-label {
  font-size: var(--t-sm);
  color: var(--text-3);
}
.modal-text {
  margin: 0;
  color: var(--text-2);
  font-size: var(--t-base);
  line-height: 1.7;
}
.modal-foot {
  display: flex;
  justify-content: flex-end;
  gap: var(--s2);
}
.pager {
  display: flex;
  justify-content: flex-end;
  margin-top: var(--s3);
}

/* 拉取模型选择弹窗：工具行固定，列表内部滚动，颜色只走主题令牌 */
.fetch-toolbar {
  display: flex;
  align-items: center;
  gap: var(--s3);
  flex-wrap: wrap;
  margin: var(--s3) 0 var(--s2);
}
.fetch-tools {
  display: flex;
  align-items: center;
  gap: 2px;
}
.fetch-count {
  margin-left: auto;
  font-size: var(--t-sm);
  color: var(--text-3);
}
.fetch-list {
  max-height: min(360px, 48vh);
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: var(--s1);
  border: 1px solid var(--border);
  border-radius: var(--r-md);
  background: var(--bg-subtle);
}
.fetch-item {
  width: 100%;
  padding: 4px 8px;
  border-radius: var(--r-sm);
}
.fetch-item:hover {
  background: var(--bg-elevated);
}
.fetch-item :deep(.n-checkbox__label) {
  flex: 1;
  min-width: 0;
}
.fetch-item-body {
  display: flex;
  align-items: center;
  gap: var(--s2);
  flex-wrap: wrap;
}
.fetch-item-name {
  font-size: var(--t-sm);
  color: var(--text-1);
  word-break: break-all;
}
.fetch-tag {
  flex: none;
  font-size: var(--t-xs);
  color: var(--text-3);
  padding: 0 6px;
  border-radius: var(--r-sm);
  background: var(--bg-elevated);
  border: 1px solid var(--border);
}
.fetch-hint {
  margin: var(--s2) 0 0;
  font-size: var(--t-sm);
  line-height: 1.6;
  color: var(--text-3);
}

/* 窄屏：页头操作区与工具条换行，不撑破布局 */
@media (max-width: 760px) {
  .bar-left,
  .bar-right {
    width: 100%;
    margin-left: 0;
  }
  :deep(.page-header) {
    flex-wrap: wrap;
    align-items: flex-start;
  }
}
</style>
