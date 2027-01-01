<script setup lang="ts">
/**
 * 「对外模型」页：聚合展示当前对外可用的模型名称与其来源/去向。
 *
 * 口径与网关 /v1/models 一致（展开逻辑见 utils/publicModels.ts）：
 *   - 别名按当前生效配置（active_profile）展开，全绑定不可用的不列出；
 *   - 直连名为「上游名/模型名」，禁用/过期上游的模型不列出；
 *   - 别名与直连名同名时按别名展示（网关别名优先解析），并提示遮蔽关系。
 * 每行可复制对外名称——客户端请求时填的正是这个 model 值。
 */
import { computed, h, onMounted, ref } from 'vue'
import { NButton, NInput, useMessage, type DataTableColumns } from 'naive-ui'
import AppIcon from '@/components/AppIcon.vue'
import PageHeader from '@/components/PageHeader.vue'
import EmptyState from '@/components/EmptyState.vue'
import { useClipboard } from '@/composables/useClipboard'
import { collectPublicModels, type PublicAliasTarget, type PublicModel, type PublicModelCatalog } from '@/utils/publicModels'
import { profileLabel } from '@/utils/aliasProfiles'
import { tagLabel } from '@/utils/upstreamTag'
import { formatCompact } from '@/utils/format'
import { errText } from '@/utils/errText'

const message = useMessage()
const { copyText } = useClipboard()

const catalog = ref<PublicModelCatalog>({ models: [], shadowedDirects: [] })
const loading = ref(false)
const keyword = ref('')
const kindFilter = ref<'all' | 'alias' | 'direct'>('all')

const aliasCount = computed(() => catalog.value.models.filter((m) => m.kind === 'alias').length)
const directCount = computed(() => catalog.value.models.filter((m) => m.kind === 'direct').length)
const shadowedSet = computed(() => new Set(catalog.value.shadowedDirects))

const filtered = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  const rows = catalog.value.models.filter((m) => {
    if (kindFilter.value !== 'all' && m.kind !== kindFilter.value) return false
    if (!kw) return true
    const haystack = [
      m.id,
      m.upstreamName ?? '',
      m.modelName ?? '',
      ...(m.targets ?? []).map((t) => `${t.upstreamName}/${t.modelName}`),
    ].join('\n').toLowerCase()
    return haystack.includes(kw)
  })
  // 别名在前、直连在后；同类按对外名称升序（直连名因此天然按上游分组）
  return rows.sort((a, b) => {
    if (a.kind !== b.kind) return a.kind === 'alias' ? -1 : 1
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })
})

async function load() {
  loading.value = true
  try {
    catalog.value = await collectPublicModels()
  } catch (e) {
    message.error('加载对外模型失败：' + errText(e))
  } finally {
    loading.value = false
  }
}

function copyName(id: string, e: MouseEvent) {
  void copyText(id, e, {
    success: `已复制对外模型名称：${id}`,
    fail: `复制失败，请手动复制：${id}`,
  })
}

function targetTone(t: PublicAliasTarget): 'ok' | 'warn' | 'err' {
  if (t.available) return 'ok'
  return t.reason === 'missing' ? 'err' : 'warn'
}

function targetTip(t: PublicAliasTarget, index: number, isFirstAvailable: boolean): string {
  if (t.available) {
    if (isFirstAvailable) {
      return index === 0 ? '首选绑定：优先发起调用' : `第 ${index + 1} 顺位（前面的绑定不可用，实际首选）`
    }
    return '备用绑定：前面不可用或失败时兜底'
  }
  if (t.reason === 'missing') return '该绑定指向的上游已被删除，请求时会跳过'
  if (t.reason === 'disabled') return '该绑定指向的上游已被禁用，请求时会跳过'
  return '该绑定指向的上游已过有效期，请求时会跳过（续期后恢复）'
}

const columns = computed<DataTableColumns<PublicModel>>(() => [
  {
    title: '对外名称',
    key: 'id',
    minWidth: 170,
    render: (row) => h('div', { style: 'display:flex;align-items:center;gap:6px;flex-wrap:wrap' }, [
      h('code', { class: 'chip', style: 'color: var(--text-1); font-weight: 600; height: 24px' }, row.id),
      shadowedSet.value.has(row.id)
        ? h('span', { class: 'chip', title: '该名称同时是某个直连名（上游名/模型名），网关按别名优先解析' }, '遮蔽直连同名')
        : null,
    ]),
  },
  {
    title: '类型',
    key: 'kind',
    width: 72,
    render: (row) => h(
      'span',
      {
        class: 'chip',
        style: row.kind === 'alias' ? 'color: var(--accent-text); border-color: color-mix(in srgb, var(--accent) 30%, transparent)' : '',
      },
      row.kind === 'alias' ? '别名' : '直连',
    ),
  },
  {
    title: '来源 / 去向',
    key: 'source',
    minWidth: 260,
    render(row) {
      if (row.kind === 'alias') {
        const targets = row.targets ?? []
        const firstAvailable = targets.findIndex((t) => t.available)
        const chain: Array<ReturnType<typeof h>> = []
        targets.forEach((t, i) => {
          if (i > 0) chain.push(h(AppIcon, { name: 'arrow', size: 13, class: 'chain-sep' }))
          const available = t.available
          chain.push(h('span', {
            class: ['chain-hop', available ? (i === firstAvailable ? 'first' : '') : 'dead'],
            title: targetTip(t, i, available && i === firstAvailable),
          }, [
            h('span', { class: 'hop-order' }, String(i + 1)),
            h('span', { class: 'status-dot ' + targetTone(t) }),
            h('span', { class: 'hop-text' }, t.upstreamName + ' / ' + t.modelName),
          ]))
        })
        return h('div', { style: 'display:flex;flex-direction:column;gap:6px;align-items:flex-start;padding:2px 0' }, [
          h('span', { style: 'font-size: var(--t-xs); color: var(--text-4)' }, '当前配置：' + profileLabel(row.activeProfile || 'default')),
          h('div', { style: 'display:flex;align-items:center;gap:6px;flex-wrap:wrap' }, chain),
        ])
      }
      return h('div', { style: 'display:flex;align-items:center;gap:8px;flex-wrap:wrap;padding:2px 0' }, [
        h('span', { class: 'chip' }, tagLabel(row.upstreamTag)),
        h('span', { class: 'mono', style: 'font-size: var(--t-sm); color: var(--text-2)' }, `${row.upstreamName ?? ''} / ${row.modelName ?? ''}`),
        row.multimodal ? h('span', { class: 'chip' }, '多模态') : null,
      ])
    },
  },
  {
    title: '上下文 / 输出',
    key: 'length',
    width: 124,
    render: (row) => h(
      'span',
      { class: 'mono', style: 'font-size: var(--t-sm); color: var(--text-2); white-space: nowrap' },
      `${formatCompact(row.contextLength)} / ${formatCompact(row.maxOutputLength)}`,
    ),
  },
  {
    title: '操作',
    key: 'actions',
    width: 84,
    align: 'right',
    render: (row) => h(NButton, {
      size: 'small',
      secondary: true,
      onClick: (e: MouseEvent) => copyName(row.id, e),
    }, {
      icon: () => h(AppIcon, { name: 'copy', size: 13 }),
      default: () => '复制',
    }),
  },
])

onMounted(load)
</script>

<template>
  <div>
    <PageHeader
      crumb="网关 / 对外模型"
      title="对外模型"
      description="当前对外可用的模型名称（与 /v1/models 口径一致）：别名优先，直连名为「上游名/模型名」；已禁用或已过期的上游不列出"
    >
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="load">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </template>
    </PageHeader>

    <div class="toolbar filter-bar">
      <div class="filter-bar-left">
        <span class="bar-title">模型列表</span>
        <span class="bar-count num">{{ catalog.models.length }} 个</span>
        <div class="seg" role="group" aria-label="按类型筛选">
          <button :class="{ on: kindFilter === 'all' }" @click="kindFilter = 'all'">全部</button>
          <button :class="{ on: kindFilter === 'alias' }" @click="kindFilter = 'alias'">别名</button>
          <button :class="{ on: kindFilter === 'direct' }" @click="kindFilter = 'direct'">直连</button>
        </div>
      </div>
      <div class="filter-bar-right">
        <n-input
          v-model:value="keyword"
          size="small"
          clearable
          placeholder="搜索模型名 / 上游名…"
          aria-label="搜索模型"
          style="width: 240px"
        >
          <template #prefix><AppIcon name="search" :size="14" /></template>
        </n-input>
      </div>
    </div>

    <n-card title="对外模型列表" class="panel">
      <template #header-extra>
        <span class="muted">别名 {{ aliasCount }} 个 · 直连 {{ directCount }} 个</span>
      </template>
      <n-alert v-if="catalog.shadowedDirects.length" type="info" :bordered="false" style="margin-bottom: var(--s3)">
        有 {{ catalog.shadowedDirects.length }} 个直连名与别名同名（{{ catalog.shadowedDirects.join('、') }}），网关按别名优先解析，此处按别名展示
      </n-alert>
      <n-data-table
        :bordered="false"
        :columns="columns"
        :data="filtered"
        :loading="loading"
        :row-key="(row: PublicModel) => row.id"
        :scroll-x="780"
      >
        <template #empty>
          <EmptyState
            :title="catalog.models.length ? '没有匹配的模型' : '暂无对外模型'"
            :hint="catalog.models.length ? '换个关键词或筛选条件试试' : '启用上游并添加模型，或配置一个可用的模型别名'"
          />
        </template>
      </n-data-table>
    </n-card>
  </div>
</template>

<style scoped>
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
</style>
