<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { UsageDayStat } from '@/api/usage'
import { formatCompact, formatInt } from '@/utils/format'
import { buildCalendarGrid, filterMonthLabels, summarizeCalendar, type CalendarCell } from '@/utils/calendar'

const props = defineProps<{ stats: UsageDayStat[] }>()

// 格子尺寸随容器宽度自适应，但步进封顶 MAX_STEP：宽屏下不再把热力图拉满整行
// （最大格子 13px + 间隙 4px，53 列约 924px），右侧留给「近一年摘要」。
// 低于 MIN_STEP 时保持最小尺寸并横向滚动（窄屏行为与原来一致）。格子与间距保持 14:3 的比例。
const MIN_CELL = 11
const MIN_GAP = 3
const MIN_STEP = MIN_CELL + MIN_GAP
const MAX_STEP = 17
const PAD_L = 24 // 左侧星期标签
const PAD_T = 16 // 顶部月份标签

const grid = computed(() => buildCalendarGrid(props.stats))
const total = computed(() => props.stats.reduce((a, s) => a + s.total_tokens, 0))
const monthLabels = computed(() => filterMonthLabels(grid.value.monthLabels))
const summary = computed(() => summarizeCalendar(grid.value.cells))
const peakDate = computed(() => (summary.value.peakDate ? summary.value.peakDate.slice(5).replace('-', '/') : ''))
const step = computed(() => {
  const avail = viewWidth.value - PAD_L - 2
  if (avail <= 0 || !grid.value.cols) return MIN_STEP
  return Math.min(MAX_STEP, Math.max(MIN_STEP, Math.floor(avail / grid.value.cols)))
})
const gap = computed(() => Math.max(MIN_GAP, Math.round((step.value * MIN_GAP) / MIN_STEP)))
const cell = computed(() => step.value - gap.value)
const cellRx = computed(() => Math.max(2, Math.round(cell.value * 0.23)))
const svgWidth = computed(() => PAD_L + grid.value.cols * step.value - gap.value + 2)
const svgHeight = computed(() => PAD_T + 7 * step.value - gap.value + 2)

const cellX = (c: CalendarCell) => PAD_L + c.col * step.value
const cellY = (c: CalendarCell) => PAD_T + c.row * step.value

// 行 0 是周日；GitHub 惯例只标周一/周三/周五
const weekdays = [
  { row: 1, t: '一' },
  { row: 3, t: '三' },
  { row: 5, t: '五' },
]

// 窄屏网格横向滚动时，提示框在滚动容器外，要补偿 scrollLeft 才能跟住格子；
// 容器宽度用 ResizeObserver 跟踪（驱动格子自适应与提示框边界钳制）
const scrollEl = ref<HTMLElement | null>(null)
const scrollLeft = ref(0)
const viewWidth = ref(0)
function onScroll() {
  scrollLeft.value = scrollEl.value?.scrollLeft ?? 0
}
let resizeObs: ResizeObserver | null = null
onMounted(() => {
  viewWidth.value = scrollEl.value?.clientWidth ?? 0
  resizeObs = new ResizeObserver(() => {
    viewWidth.value = scrollEl.value?.clientWidth ?? 0
  })
  if (scrollEl.value) resizeObs.observe(scrollEl.value)
})
onBeforeUnmount(() => {
  resizeObs?.disconnect()
  resizeObs = null
})

const hover = ref<CalendarCell | null>(null)
// 提示框悬在格子上方；上三行翻转到下方，避免顶出卡片
const tipStyle = computed(() => {
  const c = hover.value
  if (!c) return {}
  const view = viewWidth.value || svgWidth.value
  const cx = cellX(c) + cell.value / 2 - scrollLeft.value
  const left = Math.min(Math.max(cx, 78), view - 78)
  if (c.row <= 2) {
    return { left: `${left}px`, top: `${cellY(c) + cell.value + 6}px`, transform: 'translateX(-50%)' }
  }
  return { left: `${left}px`, top: `${cellY(c) - 6}px`, transform: 'translate(-50%, -100%)' }
})
</script>

<template>
  <n-card title="每日 Token 用量" class="panel cal-card">
    <template #header-extra>
      <span class="cal-total">近一年共 <b class="mono">{{ formatCompact(total) }}</b> token</span>
    </template>
    <div class="cal-layout">
      <div class="cal-main">
        <div class="cal-wrap">
          <div ref="scrollEl" class="cal-scroll" @scroll="onScroll">
            <svg :width="svgWidth" :height="svgHeight" class="cal-svg" @mouseleave="hover = null">
              <text
                v-for="m in monthLabels"
                :key="'m' + m.col"
                :x="PAD_L + m.col * step"
                y="10"
                class="cal-label"
              >{{ m.text }}</text>
              <text
                v-for="w in weekdays"
                :key="'w' + w.row"
                x="0"
                :y="PAD_T + w.row * step + cell - 2"
                class="cal-label"
              >{{ w.t }}</text>
              <rect
                v-for="c in grid.cells"
                :key="c.date"
                :x="cellX(c)"
                :y="cellY(c)"
                :width="cell"
                :height="cell"
                :rx="cellRx"
                class="cell"
                :class="'lv' + c.level"
                @mouseenter="hover = c"
              />
            </svg>
          </div>
          <div v-if="hover" class="cal-tip chart-tip" :style="tipStyle">
            <div class="tip-title">{{ hover.date }}</div>
            <div class="tip-row">
              <span class="tip-name">Token</span>
              <span class="tip-val">{{ formatInt(hover.tokens) }}</span>
            </div>
            <div class="tip-row">
              <span class="tip-name">请求</span>
              <span class="tip-val">{{ formatInt(hover.requests) }}</span>
            </div>
            <div v-if="hover.errors > 0" class="tip-row">
              <span class="tip-name">失败</span>
              <span class="tip-val tip-err">{{ formatInt(hover.errors) }}</span>
            </div>
          </div>
        </div>
        <div class="cal-foot">
          <span class="cal-legend-label">少</span>
          <span v-for="i in 5" :key="i" class="cell legend-cell" :class="'lv' + (i - 1)"></span>
          <span class="cal-legend-label">多</span>
        </div>
      </div>
      <div v-if="summary.activeDays > 0" class="cal-summary">
        <div class="sum-title">近一年摘要</div>
        <div class="sum-grid">
          <div class="sum-item">
            <span class="sum-label">活跃天数</span>
            <span class="sum-val mono">{{ summary.activeDays }}<i class="sum-unit"> 天</i></span>
          </div>
          <div class="sum-item">
            <span class="sum-label">单日峰值</span>
            <span class="sum-val mono">{{ formatCompact(summary.peakTokens) }}<i class="sum-unit"> · {{ peakDate }}</i></span>
          </div>
          <div class="sum-item">
            <span class="sum-label">最长连续</span>
            <span class="sum-val mono">{{ summary.longestStreak }}<i class="sum-unit"> 天</i></span>
          </div>
          <div class="sum-item">
            <span class="sum-label">日均 Token</span>
            <span class="sum-val mono">{{ formatCompact(Math.round(summary.dailyAvg)) }}</span>
          </div>
        </div>
      </div>
    </div>
  </n-card>
</template>

<style scoped>
.cal-card {
  margin-top: var(--s4);
  /* 色阶：由强调色与卡片表面按比例混合出来，随界面主题换肤，不再写死蓝色。
     fill 与 background 写在一起：格子（svg rect）吃 fill，图例（span）吃 background，
     各自忽略用不上的那条。 */
  --lv0: var(--bg-subtle);
  --lv1: color-mix(in srgb, var(--accent) 24%, var(--bg-elevated));
  --lv2: color-mix(in srgb, var(--accent) 46%, var(--bg-elevated));
  --lv3: color-mix(in srgb, var(--accent) 72%, var(--bg-elevated));
  --lv4: var(--accent);
}
.cal-total {
  font-size: 12px;
  color: var(--text-4);
}
.cal-total b {
  color: var(--accent-text);
  font-size: 13px;
}
/* 宽屏：左侧热力图（封顶约 924px）+ 右侧近一年摘要；放不下时摘要自动换到下一行 */
.cal-layout {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--s5) var(--s6);
}
.cal-main {
  flex: 1 1 860px;
  min-width: 0;
}
.cal-summary {
  flex: 1 1 340px;
  min-width: 240px;
  /* 容器查询锚点：并排时（约 500px 宽）排 2×2，换行铺满整行后改 4 列一行 */
  container-type: inline-size;
}
.sum-title {
  font-size: var(--t-xs);
  color: var(--text-3);
}
.sum-grid {
  margin-top: var(--s2);
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--s3);
}
@container (min-width: 640px) {
  .sum-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}
.sum-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 10px 12px;
  border-radius: var(--r-md);
  background: var(--bg-subtle);
}
.sum-label {
  font-size: var(--t-xs);
  color: var(--text-3);
}
.sum-val {
  font-size: var(--t-lg);
  font-weight: 600;
  line-height: 1.25;
  color: var(--text-1);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.sum-unit {
  font-style: normal;
  font-size: var(--t-xs);
  font-weight: 500;
  color: var(--text-3);
}
.cal-wrap {
  position: relative;
}
.cal-scroll {
  overflow-x: auto;
  padding-bottom: 2px;
}
.cal-svg {
  display: block;
}
.cal-label {
  font-size: 10px;
  fill: var(--text-4);
}
.cell {
  fill: var(--lv0);
  background: var(--lv0);
  transition: stroke 0.1s ease;
}
.cell.lv1 {
  fill: var(--lv1);
  background: var(--lv1);
}
.cell.lv2 {
  fill: var(--lv2);
  background: var(--lv2);
}
.cell.lv3 {
  fill: var(--lv3);
  background: var(--lv3);
}
.cell.lv4 {
  fill: var(--lv4);
  background: var(--lv4);
}
.cell:hover {
  stroke: var(--text-3);
  stroke-width: 1;
}
.cal-tip {
  position: absolute;
  pointer-events: none;
  min-width: 120px;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid var(--border-strong);
  background: var(--bg-elevated);
  box-shadow: var(--shadow-pop);
  z-index: 5;
}
.tip-err {
  color: var(--err);
}
.cal-foot {
  margin-top: 8px;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 3px;
}
.cal-legend-label {
  font-size: 11px;
  color: var(--text-4);
  padding: 0 4px;
}
.legend-cell {
  width: 11px;
  height: 11px;
  border-radius: 2.5px;
  display: inline-block;
}
</style>
