<script setup lang="ts">
import { computed } from 'vue'
import { type Attempt, type RunState, type Step } from '@/api/client'
import ProviderIcon from './ProviderIcon.vue'

type NodeState = RunState | 'pending' | 'blocked'

const props = withDefaults(
  defineProps<{
    steps: Step[]
    attempts: Attempt[]
    blocked?: string[]
    selectedStep?: number | null
    now?: number
  }>(),
  {
    blocked: () => [],
    selectedStep: null,
    now: () => Date.now(),
  },
)

const emit = defineEmits<{ select: [stepIndex: number] }>()

const NODE_W = 198
const NODE_H = 56
const COL_GAP = 64
const ROW_GAP = 14
const PAD_X = 20
const PAD_Y = 18

function levelNeeds(step: Step): string[] {
  if (!step.uses) return step.needs ?? []
  const inside = step.id + '/'
  const outside = new Set<string>()
  for (const inner of props.steps) {
    if (!inner.id.startsWith(inside)) continue
    for (const need of inner.needs ?? []) if (!need.startsWith(inside)) outside.add(need)
  }
  return [...outside]
}

function latestAttempt(stepIndex: number): Attempt | undefined {
  let latest: Attempt | undefined
  for (const attempt of props.attempts) {
    if (attempt.step === stepIndex) latest = attempt
  }
  return latest
}

function nodeState(stepIndex: number): NodeState {
  const step = props.steps[stepIndex]
  if (!step) return 'pending'
  if (step.uses) {
    const members = props.steps.flatMap((s, i) => (s.group === step.id ? [i] : []))
    if (members.length > 0) {
      const states = members.map(nodeState)
      for (const s of ['running', 'failed', 'interrupted', 'paused', 'canceled'] as const) {
        if (states.includes(s)) return s
      }
      if (states.every((s) => s === 'succeeded')) return 'succeeded'
      if (states.every((s) => s === 'blocked')) return 'blocked'
      return 'pending'
    }
  }
  const latest = latestAttempt(stepIndex)
  if (latest) return latest.state
  if (props.blocked.includes(step.id)) return 'blocked'
  return 'pending'
}

function nodeDuration(stepIndex: number): string {
  const latest = latestAttempt(stepIndex)
  if (!latest) return ''
  let ms: number | null = null
  if (latest.durationMs !== undefined) {
    ms = latest.durationMs
  } else if (latest.startedAt) {
    const start = new Date(latest.startedAt).getTime()
    const end = latest.finishedAt ? new Date(latest.finishedAt).getTime() : props.now
    if (!Number.isNaN(start) && !Number.isNaN(end)) ms = Math.max(0, end - start)
  }
  if (ms === null) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(1)}s`
  const mins = Math.floor(sec / 60)
  const rem = Math.round(sec % 60)
  return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`
}

interface LayoutNode {
  index: number
  step: Step
  col: number
  x: number
  y: number
  state: NodeState
  duration: string
}

interface LayoutEdge {
  key: string
  path: string
  status: 'active' | 'done' | 'failed' | 'idle'
}

const layout = computed(() => {
  // Show top-level steps in the DAG canvas.
  const topIndices = props.steps.flatMap((step, index) => (!step.group ? [index] : []))
  const idToIndex = new Map<string, number>()
  for (const idx of topIndices) idToIndex.set(props.steps[idx]!.id, idx)

  // Compute topological depth (stage column) for each node.
  const depth = new Map<number, number>()
  const visiting = new Set<number>()
  function getDepth(idx: number): number {
    if (depth.has(idx)) return depth.get(idx)!
    if (visiting.has(idx)) return 0
    visiting.add(idx)
    const needs = levelNeeds(props.steps[idx]!)
    let d = 0
    for (const needId of needs) {
      const parentIdx = idToIndex.get(needId)
      if (parentIdx !== undefined) {
        d = Math.max(d, getDepth(parentIdx) + 1)
      }
    }
    visiting.delete(idx)
    depth.set(idx, d)
    return d
  }

  const columns: number[][] = []
  for (const idx of topIndices) {
    const col = getDepth(idx)
    while (columns.length <= col) columns.push([])
    columns[col]!.push(idx)
  }

  const maxRows = Math.max(1, ...columns.map((c) => c.length))
  const contentH = maxRows * NODE_H + (maxRows - 1) * ROW_GAP
  const height = contentH + PAD_Y * 2
  const width = Math.max(1, columns.length) * NODE_W + Math.max(0, columns.length - 1) * COL_GAP + PAD_X * 2

  const nodes: LayoutNode[] = []
  const posByIndex = new Map<number, { x: number; y: number; state: NodeState }>()

  columns.forEach((colIndices, col) => {
    const colH = colIndices.length * NODE_H + (colIndices.length - 1) * ROW_GAP
    const startY = PAD_Y + (contentH - colH) / 2
    const x = PAD_X + col * (NODE_W + COL_GAP)
    colIndices.forEach((stepIndex, row) => {
      const y = startY + row * (NODE_H + ROW_GAP)
      const state = nodeState(stepIndex)
      nodes.push({
        index: stepIndex,
        step: props.steps[stepIndex]!,
        col,
        x,
        y,
        state,
        duration: nodeDuration(stepIndex),
      })
      posByIndex.set(stepIndex, { x, y, state })
    })
  })

  const edges: LayoutEdge[] = []
  for (const node of nodes) {
    const needs = levelNeeds(node.step)
    for (const needId of needs) {
      const srcIdx = idToIndex.get(needId)
      if (srcIdx === undefined) continue
      const src = posByIndex.get(srcIdx)
      if (!src) continue
      const x1 = src.x + NODE_W
      const y1 = src.y + NODE_H / 2
      const x2 = node.x
      const y2 = node.y + NODE_H / 2
      const dx = Math.max(24, (x2 - x1) * 0.5)
      const path = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`

      let status: LayoutEdge['status'] = 'idle'
      if (node.state === 'running' || (src.state === 'running' && node.state === 'pending')) {
        status = 'active'
      } else if (src.state === 'succeeded' && (node.state === 'succeeded' || node.state === 'paused')) {
        status = 'done'
      } else if (src.state === 'failed' || node.state === 'failed' || node.state === 'blocked') {
        status = 'failed'
      }
      edges.push({ key: `${srcIdx}->${node.index}`, path, status })
    }
  }

  return { width, height, nodes, edges, stageCount: columns.length }
})
</script>

<template>
  <section class="dag-card" aria-label="Live pipeline graph" data-testid="pipeline-graph">
    <header class="dag-head">
      <div class="dag-head-left">
        <span class="dag-title">Live DAG Pipeline</span>
        <span class="dag-meta">{{ layout.nodes.length }} steps · {{ layout.stageCount }} {{ layout.stageCount === 1 ? 'stage' : 'stages' }}</span>
      </div>
      <div class="dag-legend" aria-hidden="true">
        <span class="legend-item"><i class="dot running"></i>Running</span>
        <span class="legend-item"><i class="dot succeeded"></i>Succeeded</span>
        <span class="legend-item"><i class="dot pending"></i>Pending</span>
      </div>
    </header>

    <div class="dag-scroll">
      <div class="dag-canvas" :style="{ width: `${layout.width}px`, height: `${layout.height}px` }">
        <svg class="dag-svg" :width="layout.width" :height="layout.height" aria-hidden="true">
          <path
            v-for="edge in layout.edges"
            :key="edge.key"
            :d="edge.path"
            :class="['dag-edge', edge.status]"
            fill="none"
          />
        </svg>

        <button
          v-for="node in layout.nodes"
          :key="node.index"
          type="button"
          :class="['dag-node', node.state, { selected: selectedStep === node.index }]"
          :style="{ left: `${node.x}px`, top: `${node.y}px`, width: `${NODE_W}px`, height: `${NODE_H}px` }"
          :data-testid="`dag-node-${node.step.id}`"
          :aria-pressed="selectedStep === node.index"
          @click="emit('select', node.index)"
        >
          <span :class="['node-status', node.state]" aria-hidden="true">
            <svg v-if="node.state === 'succeeded'" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M3.5 8.5 6.5 11.5 12.5 4.5" />
            </svg>
            <svg v-else-if="node.state === 'failed'" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round">
              <path d="M4.5 4.5l7 7M11.5 4.5l-7 7" />
            </svg>
            <span v-else-if="node.state === 'running'" class="node-spinner"></span>
            <span v-else class="node-dot"></span>
          </span>

          <div class="node-body">
            <div class="node-top">
              <span class="node-name">{{ node.step.id }}</span>
              <span v-if="node.duration" class="node-dur">{{ node.duration }}</span>
            </div>
            <div class="node-sub">
              <ProviderIcon :provider="node.step.uses ? 'workflow' : node.step.provider" size="sm" />
              <span class="node-provider">{{ node.step.uses ? `uses ${node.step.uses}` : node.step.provider }}</span>
            </div>
          </div>
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.dag-card {
  margin-bottom: 1.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
  box-shadow: var(--app-shadow-sm);
}

.dag-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.6rem 0.95rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.dag-head-left {
  display: flex;
  align-items: baseline;
  gap: 0.6rem;
}
.dag-title {
  font-size: 0.76rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--app-text);
}
.dag-meta {
  font-size: 0.74rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.dag-legend {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  font-size: 0.72rem;
  color: var(--app-muted);
}
.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
}
.dot {
  width: 0.45rem;
  height: 0.45rem;
  border-radius: 50%;
  display: inline-block;
}
.dot.running {
  background: var(--app-info);
  box-shadow: 0 0 6px var(--app-info);
}
.dot.succeeded {
  background: var(--app-success);
}
.dot.pending {
  background: var(--app-border);
}

.dag-scroll {
  overflow-x: auto;
  overflow-y: hidden;
  background-image: radial-gradient(color-mix(in srgb, var(--app-muted) 16%, transparent) 1px, transparent 1px);
  background-size: 18px 18px;
}

.dag-canvas {
  position: relative;
  margin: 0 auto;
}

.dag-svg {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.dag-edge {
  stroke-width: 1.75;
  transition: stroke 0.25s ease;
}
.dag-edge.idle {
  stroke: color-mix(in srgb, var(--app-border) 95%, transparent);
}
.dag-edge.done {
  stroke: color-mix(in srgb, var(--app-success) 70%, var(--app-border));
}
.dag-edge.failed {
  stroke: color-mix(in srgb, var(--app-danger) 55%, var(--app-border));
  stroke-dasharray: 4 4;
}
.dag-edge.active {
  stroke: var(--app-info);
  stroke-width: 2.1;
  stroke-dasharray: 6 5;
  animation: rf-dash-flow 0.9s linear infinite;
}

@keyframes rf-dash-flow {
  from {
    stroke-dashoffset: 22;
  }
  to {
    stroke-dashoffset: 0;
  }
}

.dag-node {
  position: absolute;
  display: flex;
  align-items: center;
  gap: 0.55rem;
  margin: 0;
  padding: 0.45rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: var(--app-shadow-sm);
  transition: border-color 0.16s ease, box-shadow 0.16s ease, transform 0.12s ease, background-color 0.16s ease;
}
.dag-node:hover {
  border-color: color-mix(in srgb, var(--app-accent) 60%, var(--app-border));
  background: var(--app-surface);
  transform: translateY(-1px);
}
.dag-node.selected {
  border-color: var(--app-accent);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--app-accent) 32%, transparent);
  background: var(--app-surface);
}
.dag-node.running {
  border-color: var(--app-info);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--app-info) 24%, transparent), 0 0 18px color-mix(in srgb, var(--app-info) 18%, transparent);
}
.dag-node.succeeded {
  border-color: color-mix(in srgb, var(--app-success) 45%, var(--app-border));
}
.dag-node.failed {
  border-color: color-mix(in srgb, var(--app-danger) 55%, var(--app-border));
}
.dag-node.blocked,
.dag-node.pending {
  opacity: 0.78;
}

.node-status {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.35rem;
  height: 1.35rem;
  border-radius: 50%;
  background: var(--app-surface);
  color: var(--app-muted);
}
.node-status svg {
  width: 0.85rem;
  height: 0.85rem;
}
.node-status.succeeded {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.node-status.failed {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.node-status.running {
  background: var(--app-info-bg);
  color: var(--app-info);
}
.node-status.paused {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}

.node-spinner {
  width: 0.75rem;
  height: 0.75rem;
  border: 2px solid color-mix(in srgb, var(--app-info) 30%, transparent);
  border-top-color: var(--app-info);
  border-radius: 50%;
  animation: rf-spin 0.8s linear infinite;
}
@keyframes rf-spin {
  to {
    transform: rotate(360deg);
  }
}
.node-dot {
  width: 0.4rem;
  height: 0.4rem;
  border-radius: 50%;
  background: currentColor;
}

.node-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.node-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.35rem;
}
.node-name {
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--app-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.node-dur {
  flex: none;
  font-size: 0.68rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.node-sub {
  display: flex;
  align-items: center;
  gap: 0.3rem;
  font-size: 0.7rem;
  color: var(--app-muted);
}
.node-provider {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
