<script setup lang="ts">
import { ref, computed, onMounted, h, type VNode } from 'vue'
import {
  useMessage,
  NPopconfirm,
  NButton,
  NSpace,
  NModal,
  NCard,
  NForm,
  NFormItem,
  NInput,
  NSelect,
  NTooltip,
  NRadioGroup,
  NRadioButton,
  NTabs,
  NTabPane,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { listAliases, createAlias, updateAlias, deleteAlias, activateAliasProfile, type ModelAlias } from '@/api/aliases'
import { listUpstreams, listModels, type Upstream, type UpstreamModel } from '@/api/upstreams'
import AppIcon from '@/components/AppIcon.vue'
import PageHeader from '@/components/PageHeader.vue'
import EmptyState from '@/components/EmptyState.vue'
import { aliasUpstreamOptions } from '@/utils/aliasOptions'
import { isExpired } from '@/utils/upstreamStatus'
import { formatTime } from '@/utils/format'
import { errText } from '@/utils/errText'
import {
  DEFAULT_ALIAS_PROFILE,
  flattenAliasProfiles,
  groupBindingsByProfile,
  normalizeProfileName,
  profileLabel,
  resolveActiveProfile,
  uniqueProfileName,
  type ProfileForm,
} from '@/utils/aliasProfiles'

const message = useMessage()
const aliases = ref<ModelAlias[]>([])
const upstreams = ref<Upstream[]>([])
const loading = ref(false)

// 编辑弹窗：profiles 是正在编辑的多套配置，activeTab 只是当前查看的页签，
// 与“当前生效配置”（form.activeProfile）相互独立。
const showModal = ref(false)
const editing = ref<ModelAlias | null>(null)
interface BindingRow { upstream_id: number | null; model_name: string }
const form = ref<{ name: string; activeProfile: string; profiles: ProfileForm[] }>({
  name: '',
  activeProfile: DEFAULT_ALIAS_PROFILE,
  profiles: [],
})
const activeTab = ref(0)

// 列表页一键切换中的别名 id：切换是异步写库，期间禁用该行的切换控件。
const switching = ref<number | null>(null)

// 绑定链超过 3 条时折叠成「+N」，点开展开——行高不再随绑定数暴涨。
const expandedRows = ref<Record<number, boolean>>({})
function toggleBindings(id: number) {
  expandedRows.value = { ...expandedRows.value, [id]: !expandedRows.value[id] }
}

// 模型下拉选项按上游缓存，选中上游时按需加载
const modelOptions = ref<Record<number, UpstreamModel[]>>({})

function allFormUpstreamIDs(): number[] {
  return form.value.profiles
    .flatMap((p) => p.bindings.map((b) => b.upstream_id))
    .filter((id): id is number => id != null)
}

// 禁用的上游不进下拉；但编辑时已指向禁用上游的旧绑定要能显示上游名，
// 所以这些上游补成不可选项保留（见 aliasUpstreamOptions）。
const upstreamOptions = computed(() => aliasUpstreamOptions(upstreams.value, allFormUpstreamIDs()))

// 绑定行的上游是否已过有效期：绑定只带 upstream_enabled 快照，有效期要从上游
// 列表现查（与网关的读时判定一致，见 utils/upstreamStatus）。
function isExpiredUpstream(id: number) {
  const u = upstreams.value.find((x) => x.id === id)
  return u ? isExpired(u) : false
}

function modelOptionsFor(upstreamId: number | null) {
  if (!upstreamId) return []
  return (modelOptions.value[upstreamId] || []).map((m) => ({ label: m.model_name, value: m.model_name }))
}

async function ensureModelOptions(upstreamId: number | null) {
  if (!upstreamId || modelOptions.value[upstreamId]) return
  try {
    const ms = await listModels(upstreamId)
    modelOptions.value = { ...modelOptions.value, [upstreamId]: ms }
  } catch {
    // 模型列表拉取失败不阻塞：输入框支持手输任意模型名
  }
}

// ---------------------------------------------------------------------------
// 列表展示 / 一键切换
// ---------------------------------------------------------------------------

function profileNamesOf(row: ModelAlias): string[] {
  return groupBindingsByProfile(row.bindings || []).map((g) => g.name)
}

function activeBindingsOf(row: ModelAlias) {
  const active = normalizeProfileName(row.active_profile || '')
  return (row.bindings || []).filter((b) => normalizeProfileName(b.profile || '') === active)
}

async function switchProfile(row: ModelAlias, profile: string) {
  if (profile === normalizeProfileName(row.active_profile || '') || switching.value != null) return
  switching.value = row.id
  try {
    const updated = await activateAliasProfile(row.id, profile)
    const i = aliases.value.findIndex((a) => a.id === row.id)
    if (i >= 0) aliases.value[i] = updated
    message.success(`已切换到「${profileLabel(profile)}」配置`)
  } catch (e) {
    message.error('切换配置失败：' + errText(e))
  } finally {
    switching.value = null
  }
}

// 顺位徽标：表格列由渲染函数产出（scoped 样式不会作用到渲染函数里的节点），
// 所以这里用内联样式 + 令牌，不写死颜色。
const columns = computed<DataTableColumns<ModelAlias>>(() => [
  {
    title: '对外模型名',
    key: 'name',
    width: 180,
    render: (row) => h('div', { style: 'display:flex;flex-direction:column;align-items:flex-start;gap:4px' }, [
      h('code', { class: 'chip', style: 'color: var(--text-1); font-weight: 600' }, row.name),
      h('span', { style: 'font-size: 11px; color: var(--text-4)' }, formatTime(row.created_at || '').slice(0, 10) + ' 创建'),
    ]),
  },
  {
    title: '当前生效配置与绑定链（按故障转移顺序）',
    key: 'bindings',
    minWidth: 360,
    render(row) {
      const bindings = activeBindingsOf(row)
      const expanded = !!expandedRows.value[row.id]
      const shown = expanded ? bindings : bindings.slice(0, 3)
      const nodes: VNode[] = [
        h('div', { style: 'display:flex;align-items:center;gap:8px' }, [
          h('span', { class: 'chip' }, '当前：' + profileLabel(normalizeProfileName(row.active_profile || ''))),
        ]),
      ]
      if (!bindings.length) {
        nodes.push(h('span', { class: 'muted' }, '该配置暂无可用绑定'))
        return h('div', { style: 'display:flex;flex-direction:column;gap:6px;align-items:flex-start' }, nodes)
      }
      const chainNodes: VNode[] = []
      shown.forEach((b, i) => {
        if (i > 0) chainNodes.push(h(AppIcon, { name: 'arrow', size: 13, class: 'chain-sep' }))
        const dead = !b.upstream_name
        const off = !!b.upstream_name && b.upstream_enabled === false
        const expired = !dead && !off && isExpiredUpstream(b.upstream_id)
        const tone = dead ? 'err' : off || expired ? 'warn' : 'ok'
        const tip = dead
          ? '该绑定指向的上游已被删除，请求时会跳过'
          : off
            ? '该绑定指向的上游已被禁用，请求时会跳过'
            : expired
              ? '该绑定指向的上游已过有效期，请求时会跳过（续期后恢复）'
              : i === 0
                ? '首选绑定：优先发起调用'
                : '第 ' + (i + 1) + ' 顺位（前面全部失败或不可用时兜底）'
        chainNodes.push(
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(
                  'span',
                  { class: ['chain-hop', i === 0 ? 'first' : '', dead || off || expired ? 'dead' : ''], title: tip },
                  [
                    h('span', { class: 'hop-order' }, String(i + 1)),
                    h('span', { class: 'status-dot ' + tone }),
                    h('span', { class: 'hop-text' }, (b.upstream_name || '上游#' + b.upstream_id) + ' / ' + b.model_name),
                  ],
                ),
              default: () => tip,
            },
          ),
        )
      })
      const rest = bindings.length - shown.length
      if (rest > 0) {
        chainNodes.push(h('button', { class: 'chip', style: 'cursor: pointer; height: 28px', onClick: () => toggleBindings(row.id) }, '+' + rest))
      } else if (expanded && bindings.length > 3) {
        chainNodes.push(h('button', { class: 'chip', style: 'cursor: pointer; height: 28px', onClick: () => toggleBindings(row.id) }, '收起'))
      }
      nodes.push(h('div', { style: 'display: flex; align-items: center; gap: 6px; flex-wrap: wrap' }, chainNodes))
      return h('div', { style: 'display:flex;flex-direction:column;gap:6px;align-items:flex-start;padding:2px 0' }, nodes)
    },
  },
  {
    title: '一键切换配置',
    key: 'profiles',
    width: 210,
    render(row) {
      const names = profileNamesOf(row)
      if (names.length <= 1) {
        return h('span', { class: 'chip' }, profileLabel(names[0] || DEFAULT_ALIAS_PROFILE))
      }
      return h(
        NRadioGroup,
        {
          value: normalizeProfileName(row.active_profile || ''),
          size: 'small',
          disabled: switching.value === row.id,
          style: 'display: inline-flex; flex-wrap: wrap; gap: 4px',
          'onUpdate:value': (v: string) => { void switchProfile(row, v) },
        },
        { default: () => names.map((n) => h(NRadioButton, { key: n, value: n }, { default: () => profileLabel(n) })) },
      )
    },
  },
  {
    title: '操作',
    key: 'actions',
    width: 140,
    align: 'right',
    render(row) {
      return h(NSpace, { size: 4, justify: 'end' }, {
        default: () => [
          h(NButton, { size: 'small', secondary: true, onClick: () => openEdit(row) }, { default: () => '编辑' }),
          h(
            NPopconfirm,
            { onPositiveClick: () => { del(row.id) } },
            {
              trigger: () => h(NButton, { size: 'small', quaternary: true }, { default: () => '删除' }),
              default: () => '确定删除此别名？删除后使用该别名的请求将失败。',
            },
          ),
        ],
      })
    },
  },
])

// ---------------------------------------------------------------------------
// 编辑弹窗
// ---------------------------------------------------------------------------

function blankBinding(): BindingRow {
  return { upstream_id: null, model_name: '' }
}

function openCreate() {
  editing.value = null
  form.value = {
    name: '',
    activeProfile: DEFAULT_ALIAS_PROFILE,
    profiles: [{ name: DEFAULT_ALIAS_PROFILE, bindings: [blankBinding()] }],
  }
  activeTab.value = 0
  showModal.value = true
}

function openEdit(row: ModelAlias) {
  editing.value = row
  const groups = groupBindingsByProfile(row.bindings || [])
  const profiles: ProfileForm[] = groups.length
    ? groups.map((g) => ({
        name: g.name,
        bindings: g.bindings.map((b) => ({ upstream_id: b.upstream_id, model_name: b.model_name })),
      }))
    : [{ name: DEFAULT_ALIAS_PROFILE, bindings: [blankBinding()] }]
  form.value = {
    name: row.name,
    activeProfile: resolveActiveProfile(normalizeProfileName(row.active_profile || ''), profiles),
    profiles,
  }
  activeTab.value = 0
  for (const p of profiles) for (const b of p.bindings) ensureModelOptions(b.upstream_id)
  showModal.value = true
}

function addBinding(p: ProfileForm) {
  p.bindings.push(blankBinding())
}

function removeBinding(p: ProfileForm, i: number) {
  p.bindings.splice(i, 1)
}

function moveBinding(p: ProfileForm, i: number, dir: -1 | 1) {
  const j = i + dir
  if (j < 0 || j >= p.bindings.length) return
  const arr = p.bindings
  ;[arr[i], arr[j]] = [arr[j], arr[i]]
}

function addProfile() {
  const names = form.value.profiles.map((p) => normalizeProfileName(p.name))
  form.value.profiles.push({ name: uniqueProfileName(names), bindings: [blankBinding()] })
  activeTab.value = form.value.profiles.length - 1
}

function removeProfile(i: number) {
  if (form.value.profiles.length <= 1) return
  const removed = normalizeProfileName(form.value.profiles[i].name)
  form.value.profiles.splice(i, 1)
  if (normalizeProfileName(form.value.activeProfile) === removed) {
    form.value.activeProfile = normalizeProfileName(form.value.profiles[0].name)
  }
  if (activeTab.value >= form.value.profiles.length) activeTab.value = form.value.profiles.length - 1
  else if (activeTab.value > i) activeTab.value--
}

function renameProfile(p: ProfileForm, value: string) {
  const wasActive = normalizeProfileName(form.value.activeProfile) === normalizeProfileName(p.name)
  p.name = value
  if (wasActive) form.value.activeProfile = normalizeProfileName(value)
}

// 保存前把表单归一成「非空且唯一的配置名 + 每条绑定完整」；返回 error 时
// 不发起请求。配置名允许任意字符，长度上限与后端（64 字符）一致。
function normalizeProfilesForSave(): { profiles: ProfileForm[]; error: string } {
  const profiles: ProfileForm[] = []
  const seen = new Set<string>()
  for (const p of form.value.profiles) {
    const name = normalizeProfileName(p.name)
    if ([...name].length > 64) {
      return { profiles: [], error: `配置名「${name}」过长（最多 64 个字符）` }
    }
    if (seen.has(name)) {
      return { profiles: [], error: `配置名「${name}」重复，请改成不同的名字` }
    }
    seen.add(name)
    const bindings = p.bindings.filter((b) => b.upstream_id != null || b.model_name.trim())
    if (bindings.length === 0) {
      return { profiles: [], error: `配置「${profileLabel(name)}」还没有绑定` }
    }
    for (let i = 0; i < bindings.length; i++) {
      if (!bindings[i].upstream_id) {
        return { profiles: [], error: `配置「${profileLabel(name)}」第 ${i + 1} 条绑定未选择上游` }
      }
      if (!bindings[i].model_name.trim()) {
        return { profiles: [], error: `配置「${profileLabel(name)}」第 ${i + 1} 条绑定未填写模型名` }
      }
    }
    profiles.push({ name, bindings })
  }
  if (profiles.length === 0) {
    return { profiles: [], error: '请至少添加一套配置' }
  }
  return { profiles, error: '' }
}

async function save() {
  const name = form.value.name.trim()
  if (!name) {
    message.warning('请填写对外模型名')
    return
  }
  const { profiles, error } = normalizeProfilesForSave()
  if (error) {
    message.warning(error)
    return
  }
  const bindings = flattenAliasProfiles(profiles)
  const activeProfile = resolveActiveProfile(normalizeProfileName(form.value.activeProfile), profiles)
  try {
    if (editing.value) {
      await updateAlias(editing.value.id, { name, active_profile: activeProfile, bindings })
      message.success('已保存')
    } else {
      await createAlias(name, activeProfile, bindings)
      message.success('已创建')
    }
    showModal.value = false
    editing.value = null
    await load()
  } catch (e) {
    message.error('保存失败：' + errText(e))
  }
}

async function load() {
  loading.value = true
  try {
    const [as, us] = await Promise.all([listAliases(), listUpstreams()])
    aliases.value = as
    upstreams.value = us
  } catch (e) {
    message.error('加载别名失败：' + errText(e))
  } finally {
    loading.value = false
  }
}

async function del(id: number) {
  try {
    await deleteAlias(id)
    await load()
    message.success('已删除')
  } catch {
    message.error('删除失败')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader
      crumb="网关 / 模型别名"
      title="模型别名"
      description="固定对外模型名（优先于 upstream/model 直拼），按绑定顺序故障转移；多套配置一键切换当前生效项"
    >
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="load">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
        <n-button type="primary" @click="openCreate">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          新增别名
        </n-button>
      </template>
    </PageHeader>

    <n-card title="别名列表" class="panel">
      <template #header-extra>
        <span class="muted">按序号故障转移 · 虚线节点自动跳过</span>
      </template>
      <n-data-table
        :bordered="false"
        :columns="columns"
        :data="aliases"
        :loading="loading"
        :scroll-x="980"
      >
        <template #empty>
          <EmptyState title="还没有模型别名" hint="新增一个别名，把对外模型名固定下来" />
        </template>
      </n-data-table>
    </n-card>

    <n-modal :show="showModal" @update:show="(s: boolean) => { showModal = s }">
      <n-card
        :title="editing ? '编辑别名' : '新增别名'"
        :bordered="false"
        style="width: min(760px, calc(100vw - 32px))"
        role="dialog"
        aria-modal="true"
      >
        <n-form label-placement="top">
          <n-form-item label="对外模型名">
            <n-input v-model:value="form.name" placeholder="客户端请求时使用的模型名，如：claude-sonnet 或 my-gpt" />
          </n-form-item>
          <n-form-item label="多套配置（每套是一条独立绑定链，可在列表页一键切换）">
            <div class="profiles">
              <n-tabs v-model:value="activeTab" type="card" animated>
                <template #suffix>
                  <n-button size="small" secondary dashed style="margin-left: 8px" @click="addProfile">
                    <template #icon><AppIcon name="plus" :size="13" /></template>
                    添加配置
                  </n-button>
                </template>
                <n-tab-pane
                  v-for="(p, pi) in form.profiles"
                  :key="pi"
                  :name="pi"
                  :tab="profileLabel(normalizeProfileName(p.name))"
                >
                  <div class="profile-tools">
                    <div class="profile-name-edit">
                      <span class="field-mini-label">配置名称</span>
                      <n-input
                        :value="p.name"
                        size="small"
                        placeholder="配置名，如：峰期 / 谷期"
                        @update:value="(v: string) => renameProfile(p, v)"
                      />
                    </div>
                    <div class="active-switch" title="网关只解析「当前生效配置」这一套绑定链">
                      <span class="active-label">当前生效配置</span>
                      <n-switch
                        size="small"
                        :value="normalizeProfileName(form.activeProfile) === normalizeProfileName(p.name)"
                        :aria-label="'将 ' + profileLabel(normalizeProfileName(p.name)) + ' 设为当前生效配置'"
                        @update:value="(v: boolean) => { if (v) form.activeProfile = normalizeProfileName(p.name) }"
                      />
                    </div>
                    <n-button
                      size="small"
                      quaternary
                      type="error"
                      :disabled="form.profiles.length <= 1"
                      @click="removeProfile(pi)"
                    >
                      删除此配置
                    </n-button>
                  </div>
                  <div class="binding-list">
                    <div v-for="(b, i) in p.bindings" :key="i" class="binding-row" :class="{ primary: i === 0 }">
                      <span class="binding-order mono" :class="{ first: i === 0 }">{{ i + 1 }}</span>
                      <span v-if="i === 0" class="first-tag">首选</span>
                      <n-select
                        :value="b.upstream_id"
                        :options="upstreamOptions"
                        size="small"
                        placeholder="选择上游"
                        class="binding-upstream"
                        @update:value="(v: number | null) => { b.upstream_id = v; ensureModelOptions(v) }"
                      />
                      <n-select
                        v-model:value="b.model_name"
                        :options="modelOptionsFor(b.upstream_id)"
                        size="small"
                        placeholder="模型名（可手输）"
                        filterable
                        tag
                        class="binding-model"
                      />
                      <div class="binding-actions">
                        <n-button quaternary circle size="small" :disabled="i === 0" aria-label="上移" title="上移" @click="moveBinding(p, i, -1)">
                          <template #icon><AppIcon name="up" :size="14" /></template>
                        </n-button>
                        <n-button quaternary circle size="small" :disabled="i === p.bindings.length - 1" aria-label="下移" title="下移" @click="moveBinding(p, i, 1)">
                          <template #icon><AppIcon name="down" :size="14" /></template>
                        </n-button>
                        <n-button quaternary circle size="small" type="error" :disabled="p.bindings.length <= 1" aria-label="删除该绑定" title="删除该绑定" @click="removeBinding(p, i)">
                          <template #icon><AppIcon name="close" :size="14" /></template>
                        </n-button>
                      </div>
                    </div>
                    <n-button dashed block size="small" @click="addBinding(p)">
                      <template #icon><AppIcon name="plus" :size="13" /></template>
                      添加绑定（故障转移兜底）
                    </n-button>
                  </div>
                </n-tab-pane>
              </n-tabs>
            </div>
          </n-form-item>
        </n-form>
        <template #footer>
          <div style="text-align: right">
            <n-button style="margin-right: 8px" @click="showModal = false">取消</n-button>
            <n-button type="primary" @click="save">保存</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
  </div>
</template>

<style scoped>
.profiles {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--s3);
}
.profile-tools {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--s2) var(--s3);
  margin-bottom: var(--s3);
  padding: 10px 12px;
  border-radius: var(--r-md);
  background: var(--bg-subtle);
  border: 1px solid var(--border);
}
.profile-name-edit {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 200px;
  min-width: 180px;
}
.field-mini-label,
.active-label {
  font-size: var(--t-sm);
  color: var(--text-3);
  white-space: nowrap;
}
.active-switch {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 4px 10px;
  border-radius: 7px;
  border: 1px solid var(--border);
  background: var(--bg-elevated);
  white-space: nowrap;
}
.binding-list {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--s2);
}
.binding-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--s2);
}
.binding-order {
  flex: none;
  width: 24px;
  height: 24px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: 6px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-strong);
  color: var(--text-2);
  font-size: var(--t-xs);
}
.binding-order.first {
  background: var(--accent);
  border-color: transparent;
  color: var(--accent-fg);
  font-weight: 600;
}
.first-tag {
  font-size: 11px;
  color: var(--accent-text);
  flex: none;
}
.binding-upstream {
  flex: 0 1 200px;
  min-width: 150px;
}
.binding-model {
  flex: 1 1 190px;
  min-width: 150px;
}
.binding-actions {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex: none;
  margin-left: auto;
}
</style>
