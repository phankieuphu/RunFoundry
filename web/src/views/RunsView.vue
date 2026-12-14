<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage, type RunState, type RunSummary } from '@/api/client'
import StateBadge from '@/components/StateBadge.vue'

const runs = ref<RunSummary[]>([])
const loading = ref(true)
const error = ref('')
const query = ref('')
const statusFilter = ref<'all' | RunState>('all')

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return runs.value.filter((run) => {
    if (statusFilter.value !== 'all' && run.state !== statusFilter.value) return false
    if (q) {
      const text = `${run.title ?? ''} ${run.workflow} ${run.id} ${run.state}`.toLowerCase()
      if (!text.includes(q)) return false
    }
    return true
  })
})

function formatDate(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

async function refresh() {
  loading.value = true
  try {
    runs.value = await api.runs()
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

onMounted(refresh)
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Runs</span>
  </Teleport>

  <div class="page rf-page" data-testid="runs-page">
    <header class="rf-head">
      <div>
        <h1>Runs</h1>
        <p class="rf-sub">Complete execution history across all workflows.</p>
      </div>
      <button type="button" class="btn-secondary" :disabled="loading" @click="refresh">Refresh</button>
    </header>

    <div class="toolbar">
      <input
        v-model="query"
        type="text"
        class="search-input"
        placeholder="Filter by workflow, title, or run ID…"
        aria-label="Filter runs"
      />
      <select v-model="statusFilter" class="filter-select" aria-label="Filter by status">
        <option value="all">All statuses</option>
        <option value="running">Running</option>
        <option value="succeeded">Succeeded</option>
        <option value="failed">Failed</option>
        <option value="canceled">Canceled</option>
        <option value="interrupted">Interrupted</option>
        <option value="paused">Paused</option>
      </select>
    </div>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading && runs.length === 0" aria-busy="true" class="muted">Loading runs…</p>

    <section v-else class="panel-card">
      <p v-if="filtered.length === 0" class="empty-note">No matching workflow runs.</p>
      <ul v-else class="list-rows">
        <li v-for="run in filtered" :key="run.id">
          <RouterLink :to="{ name: 'run', params: { id: run.id } }" class="row-link">
            <div class="row-main">
              <strong class="truncate">{{ run.title || run.workflow }}</strong>
              <span class="row-sub">
                <span class="mono">{{ run.workflow }}</span>
                · #{{ run.id.slice(0, 10) }}
                · {{ formatDate(run.created) }}
              </span>
            </div>
            <StateBadge :state="run.state" />
          </RouterLink>
        </li>
      </ul>
    </section>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.rf-page {
  max-width: 58rem;
}
.rf-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
  margin-bottom: 1rem;
}
.rf-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.rf-sub {
  margin: 0.25rem 0 0;
  color: var(--app-muted);
  font-size: 0.875rem;
}
.btn-secondary {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.82rem;
  cursor: pointer;
  box-shadow: none;
}
.toolbar {
  display: flex;
  gap: 0.6rem;
  margin-bottom: 1rem;
}
.search-input {
  flex: 1;
  height: 2.25rem;
  margin: 0;
  padding: 0 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.85rem;
}
.filter-select {
  width: auto;
  height: 2.25rem;
  margin: 0;
  padding: 0 2rem 0 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background-color: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.82rem;
}
.panel-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
.list-rows {
  list-style: none;
  margin: 0;
  padding: 0;
}
.list-rows li {
  list-style: none;
  margin: 0;
  border-bottom: 1px solid var(--app-border);
}
.list-rows li:last-child {
  border-bottom: 0;
}
.row-link {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.75rem 1rem;
  color: var(--app-text);
  text-decoration: none;
}
.row-link:hover {
  background: var(--app-surface);
}
.row-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.row-main strong {
  font-size: 0.88rem;
}
.row-sub {
  font-size: 0.76rem;
  color: var(--app-muted);
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.empty-note {
  padding: 2rem 1rem;
  margin: 0;
  text-align: center;
  color: var(--app-muted);
  font-size: 0.85rem;
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
