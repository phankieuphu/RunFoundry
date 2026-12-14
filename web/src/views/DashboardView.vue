<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage, type ProviderStatus, type RunSummary, type Workflow } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'
import StateBadge from '@/components/StateBadge.vue'

const workflows = ref<Workflow[]>([])
const runs = ref<RunSummary[]>([])
const providers = ref<ProviderStatus[]>([])
const loading = ref(true)
const error = ref('')

const activeCount = computed(() => runs.value.filter((r) => r.state === 'running').length)
const succeededCount = computed(() => runs.value.filter((r) => r.state === 'succeeded').length)
const failedCount = computed(() => runs.value.filter((r) => r.state === 'failed').length)
const successRate = computed(() => {
  const finished = succeededCount.value + failedCount.value
  return finished === 0 ? '—' : `${Math.round((succeededCount.value / finished) * 100)}%`
})
const activeProviders = computed(() => providers.value.filter((p) => p.implemented))
const recentRuns = computed(() => runs.value.slice(0, 8))

function formatDate(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

onMounted(async () => {
  try {
    ;[workflows.value, runs.value, providers.value] = await Promise.all([
      api.workflows(),
      api.runs(),
      api.providers(),
    ])
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Dashboard</span>
  </Teleport>

  <div class="page rf-page" data-testid="dashboard-page">
    <header class="rf-head">
      <div>
        <h1>RunFoundry</h1>
        <p class="rf-sub">Jenkins for the AI agent era — workflows, runs, and local CLI providers at a glance.</p>
      </div>
      <div class="rf-actions">
        <RouterLink to="/workflows" class="btn-primary">Browse workflows</RouterLink>
        <RouterLink to="/" class="btn-secondary">New chat</RouterLink>
      </div>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading" aria-busy="true" class="muted">Loading dashboard…</p>

    <template v-else>
      <section class="kpi-grid" aria-label="Platform metrics">
        <RouterLink to="/workflows" class="kpi-card">
          <span class="kpi-label">Workflows</span>
          <strong class="kpi-value">{{ workflows.length }}</strong>
          <span class="kpi-meta">Declarative YAML pipelines</span>
        </RouterLink>
        <RouterLink to="/runs" class="kpi-card">
          <span class="kpi-label">Total runs</span>
          <strong class="kpi-value">{{ runs.length }}</strong>
          <span class="kpi-meta">{{ activeCount }} running now</span>
        </RouterLink>
        <div class="kpi-card">
          <span class="kpi-label">Success rate</span>
          <strong class="kpi-value">{{ successRate }}</strong>
          <span class="kpi-meta">{{ succeededCount }} passed · {{ failedCount }} failed</span>
        </div>
        <RouterLink to="/providers" class="kpi-card">
          <span class="kpi-label">Active providers</span>
          <strong class="kpi-value">{{ activeProviders.filter((p) => p.available).length }} / {{ activeProviders.length }}</strong>
          <span class="kpi-meta">Local authenticated CLIs</span>
        </RouterLink>
      </section>

      <div class="dash-columns">
        <section class="panel-card">
          <header class="panel-head">
            <h2>Recent runs</h2>
            <RouterLink to="/runs" class="panel-link">View all →</RouterLink>
          </header>
          <p v-if="recentRuns.length === 0" class="empty-note">No workflow runs yet. Start one from Workflows.</p>
          <ul v-else class="list-rows">
            <li v-for="run in recentRuns" :key="run.id">
              <RouterLink :to="{ name: 'run', params: { id: run.id } }" class="row-link">
                <div class="row-main">
                  <strong class="truncate">{{ run.title || run.workflow }}</strong>
                  <span class="row-sub">{{ run.workflow }} · {{ formatDate(run.created) }}</span>
                </div>
                <StateBadge :state="run.state" />
              </RouterLink>
            </li>
          </ul>
        </section>

        <section class="panel-card">
          <header class="panel-head">
            <h2>Provider health</h2>
            <RouterLink to="/providers" class="panel-link">Manage →</RouterLink>
          </header>
          <ul class="list-rows">
            <li v-for="p in activeProviders" :key="p.id" class="provider-row">
              <div class="provider-left">
                <ProviderIcon :provider="p.id" size="md" />
                <div class="row-main">
                  <strong>{{ p.name }}</strong>
                  <span class="row-sub truncate">{{ p.error || p.status || p.version || 'Ready' }}</span>
                </div>
              </div>
              <span :class="['health-pill', p.available ? 'ok' : 'down']">
                {{ p.available ? 'Online' : 'Offline' }}
              </span>
            </li>
          </ul>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.rf-page {
  max-width: 64rem;
}
.rf-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 1rem;
  margin-bottom: 1.25rem;
}
.rf-head h1 {
  margin: 0;
  font-size: 1.5rem;
  font-weight: 600;
  letter-spacing: -0.02em;
}
.rf-sub {
  margin: 0.25rem 0 0;
  color: var(--app-muted);
  font-size: 0.875rem;
}
.rf-actions {
  display: flex;
  gap: 0.5rem;
}
.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  padding: 0.48rem 0.95rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  text-decoration: none;
}
.btn-primary {
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}

.kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0.85rem;
  margin-bottom: 1.25rem;
}
@media (max-width: 820px) {
  .kpi-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
.kpi-card {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
  padding: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  text-decoration: none;
  transition: border-color 0.15s ease;
}
a.kpi-card:hover {
  border-color: var(--app-accent);
  text-decoration: none;
}
.kpi-label {
  font-size: 0.76rem;
  font-weight: 500;
  color: var(--app-muted);
}
.kpi-value {
  font-size: 1.55rem;
  font-weight: 600;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}
.kpi-meta {
  font-size: 0.74rem;
  color: var(--app-muted);
}

.dash-columns {
  display: grid;
  grid-template-columns: 1.4fr 1fr;
  gap: 1rem;
}
@media (max-width: 820px) {
  .dash-columns {
    grid-template-columns: 1fr;
  }
}
.panel-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.panel-head h2 {
  margin: 0;
  font-size: 0.88rem;
  font-weight: 600;
}
.panel-link {
  font-size: 0.78rem;
  color: var(--app-accent);
  text-decoration: none;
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
.row-link,
.provider-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.7rem 1rem;
  color: var(--app-text);
  text-decoration: none;
}
.row-link:hover {
  background: var(--app-surface);
}
.provider-left {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  min-width: 0;
}
.row-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.row-main strong {
  font-size: 0.86rem;
  font-weight: 600;
}
.row-sub {
  font-size: 0.75rem;
  color: var(--app-muted);
}
.truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.empty-note {
  padding: 1.5rem 1rem;
  margin: 0;
  text-align: center;
  color: var(--app-muted);
  font-size: 0.85rem;
}
.health-pill {
  flex: none;
  padding: 0.14rem 0.55rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 600;
}
.health-pill.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.health-pill.down {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
</style>
