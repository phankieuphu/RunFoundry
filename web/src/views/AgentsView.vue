<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage, isGitHubStep, isJiraStep, isSignalStep, type Workflow } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

const workflows = ref<Workflow[]>([])
const loading = ref(true)
const error = ref('')

const agentSteps = computed(() => {
  const rows: { workflow: string; stepId: string; provider: string; model?: string; effort?: string; timeout?: string }[] = []
  for (const wf of workflows.value) {
    for (const step of wf.steps) {
      if (step.uses || isGitHubStep(step) || isJiraStep(step) || isSignalStep(step)) continue
      rows.push({
        workflow: wf.id,
        stepId: step.id,
        provider: step.provider,
        model: step.model,
        effort: step.effort,
        timeout: step.timeout,
      })
    }
  }
  return rows
})

onMounted(async () => {
  try {
    workflows.value = await api.workflows()
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Agents</span>
  </Teleport>

  <div class="page rf-page" data-testid="agents-page">
    <header class="rf-head">
      <div>
        <h1>Agents</h1>
        <p class="rf-sub">AI agent roles configured across your workflows, plus execution mode capabilities.</p>
      </div>
      <RouterLink to="/workflows" class="btn-secondary">Edit workflows</RouterLink>
    </header>

    <section class="mode-grid">
      <div class="mode-card active">
        <div class="mode-top">
          <strong>Deterministic Mode</strong>
          <span class="badge ok">Active</span>
        </div>
        <p>Executes declarative YAML DAG workflows with explicit dependencies, parallel groups, retries, and timeouts.</p>
      </div>
      <div class="mode-card">
        <div class="mode-top">
          <strong>Agentic Mode</strong>
          <span class="badge planned">Planned</span>
        </div>
        <p>Allows an AI orchestrator to choose subsequent steps within predefined tool permissions and execution budgets.</p>
      </div>
    </section>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading" aria-busy="true" class="muted">Loading workflow agents…</p>

    <section v-else class="panel-card">
      <header class="panel-head">
        <h2>Configured agent steps ({{ agentSteps.length }})</h2>
      </header>
      <p v-if="agentSteps.length === 0" class="empty-note">No AI agent steps defined yet.</p>
      <ul v-else class="list-rows">
        <li v-for="(item, idx) in agentSteps" :key="idx" class="agent-row">
          <div class="agent-left">
            <ProviderIcon :provider="item.provider" size="md" />
            <div>
              <strong>{{ item.stepId }}</strong>
              <span class="row-sub">
                in <RouterLink :to="{ name: 'new-run', params: { id: item.workflow } }">{{ item.workflow }}</RouterLink>
                · {{ item.provider }}
                <template v-if="item.model"> · {{ item.model }}</template>
                <template v-if="item.effort"> ({{ item.effort }})</template>
              </span>
            </div>
          </div>
          <span v-if="item.timeout" class="pill mono">{{ item.timeout }}</span>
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
  margin-bottom: 1.25rem;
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
  display: inline-flex;
  align-items: center;
  padding: 0.45rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.82rem;
  text-decoration: none;
}
.mode-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.85rem;
  margin-bottom: 1.25rem;
}
@media (max-width: 680px) {
  .mode-grid {
    grid-template-columns: 1fr;
  }
}
.mode-card {
  padding: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
}
.mode-card.active {
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
}
.mode-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 0.35rem;
}
.mode-card p {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
  line-height: 1.5;
}
.badge {
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  font-size: 0.7rem;
  font-weight: 600;
}
.badge.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.badge.planned {
  background: var(--app-surface);
  color: var(--app-muted);
}
.panel-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
.panel-head {
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.panel-head h2 {
  margin: 0;
  font-size: 0.88rem;
  font-weight: 600;
}
.list-rows {
  list-style: none;
  margin: 0;
  padding: 0;
}
.agent-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--app-border);
  list-style: none;
  margin: 0;
}
.agent-row:last-child {
  border-bottom: 0;
}
.agent-left {
  display: flex;
  align-items: center;
  gap: 0.65rem;
}
.agent-left strong {
  display: block;
  font-size: 0.88rem;
}
.row-sub {
  font-size: 0.78rem;
  color: var(--app-muted);
}
.pill {
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.72rem;
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.empty-note {
  padding: 1.75rem 1rem;
  margin: 0;
  text-align: center;
  color: var(--app-muted);
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
