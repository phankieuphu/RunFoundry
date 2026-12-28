<script setup lang="ts">
import { computed, ref } from 'vue'
import type { DecisionSource } from '@/api/supervision'
import { useSupervision } from '@/composables/useSupervision'
import SupervisorDecisionItem from './SupervisorDecisionItem.vue'

const props = withDefaults(
  defineProps<{
    runId: string
    compact?: boolean
  }>(),
  {
    compact: false,
  },
)

const { getDecisionsState, loadDecisions } = useSupervision()

const sourceFilter = ref<'all' | DecisionSource>('all')
const state = computed(() => getDecisionsState(props.runId))

const filteredItems = computed(() => {
  if (sourceFilter.value === 'all') return state.value.items
  return state.value.items.filter((item) => item.source === sourceFilter.value)
})

const SOURCE_OPTIONS: { id: 'all' | DecisionSource; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'rule', label: 'Rules' },
  { id: 'default', label: 'Default' },
  { id: 'ai', label: 'AI' },
  { id: 'human', label: 'Human' },
  { id: 'safety', label: 'Safety' },
]

function loadMore() {
  if (!state.value.nextCursor || state.value.loadingMore) return
  void loadDecisions(props.runId, { cursor: state.value.nextCursor })
}

function reload() {
  void loadDecisions(props.runId, { reset: true })
}
</script>

<template>
  <section :class="['timeline-card', { compact }]" aria-label="Supervisor timeline" data-testid="supervisor-timeline">
    <header class="timeline-head">
      <div class="head-left">
        <h3 class="timeline-title">Supervisor timeline</h3>
        <span v-if="state.items.length > 0" class="count-pill">{{ state.items.length }}</span>
      </div>

      <div v-if="state.items.length > 0" class="filter-bar" role="group" aria-label="Filter decisions by source">
        <button
          v-for="opt in SOURCE_OPTIONS"
          :key="opt.id"
          type="button"
          :class="['filter-btn', { active: sourceFilter === opt.id }]"
          :aria-pressed="sourceFilter === opt.id"
          :data-testid="`timeline-filter-${opt.id}`"
          @click="sourceFilter = opt.id"
        >
          {{ opt.label }}
        </button>
      </div>
    </header>

    <p v-if="state.loading && !state.loaded" aria-busy="true" class="state-msg" data-testid="timeline-loading">
      Loading supervisor decision history…
    </p>

    <div v-else-if="state.error" role="alert" class="error-row" data-testid="timeline-error">
      <span>Could not load decision history: {{ state.error }}</span>
      <button type="button" class="retry-btn" @click="reload">Retry</button>
    </div>

    <p v-else-if="state.items.length === 0" class="state-msg" data-testid="timeline-empty">
      No supervisor decisions yet. Decisions will appear here when the supervisor evaluates workflow events, retries, or interventions.
    </p>

    <p v-else-if="filteredItems.length === 0" class="state-msg" data-testid="timeline-filter-empty">
      No decisions match the selected filter.
    </p>

    <ol v-else class="decision-list" data-testid="timeline-list">
      <SupervisorDecisionItem
        v-for="decision in filteredItems"
        :key="decision.id"
        :decision="decision"
      />
    </ol>

    <div v-if="state.nextCursor" class="pagination-row">
      <button
        type="button"
        class="load-more-btn"
        :disabled="state.loadingMore"
        :aria-busy="state.loadingMore ? 'true' : undefined"
        data-testid="timeline-load-more"
        @click="loadMore"
      >
        {{ state.loadingMore ? 'Loading more…' : 'Load more decisions' }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.timeline-card {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  padding: 0.85rem 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.timeline-card.compact {
  padding: 0.7rem 0.85rem;
}
.timeline-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.head-left {
  display: flex;
  align-items: center;
  gap: 0.45rem;
}
.timeline-title {
  margin: 0;
  font-size: 0.92rem;
  font-weight: 600;
  color: var(--app-text);
}
.count-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.25rem;
  height: 1.25rem;
  padding: 0 0.35rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 600;
}
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem;
}
.filter-btn {
  width: auto;
  margin: 0;
  padding: 0.18rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-bg);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.filter-btn.active {
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-weight: 600;
}
.state-msg {
  margin: 0;
  padding: 0.65rem;
  border-radius: 0.5rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.8rem;
}
.error-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.55rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8rem;
}
.retry-btn,
.load-more-btn {
  width: auto;
  margin: 0;
  padding: 0.3rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.decision-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
}
.pagination-row {
  display: flex;
  justify-content: center;
}
</style>
