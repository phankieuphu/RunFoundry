<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorMessage, type ArtifactSummary } from '@/api/client'

const artifacts = ref<ArtifactSummary[]>([])
const loading = ref(true)
const error = ref('')

function formatDate(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

onMounted(async () => {
  try {
    artifacts.value = await api.artifacts()
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Artifacts</span>
  </Teleport>

  <div class="page rf-page" data-testid="artifacts-page">
    <header class="rf-head">
      <div>
        <h1>Artifacts</h1>
        <p class="rf-sub">Generated Markdown documents and execution outputs from completed runs.</p>
      </div>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading" aria-busy="true" class="muted">Loading artifacts…</p>

    <section v-else class="panel-card">
      <p v-if="artifacts.length === 0" class="empty-note">No artifacts generated yet. Complete a workflow run to produce downloadable outputs.</p>
      <ul v-else class="list-rows">
        <li v-for="art in artifacts" :key="art.id" class="art-row">
          <div class="art-main">
            <strong class="mono">{{ art.name }}</strong>
            <span class="row-sub">
              Workflow {{ art.workflow }} · {{ art.contentType }} · {{ formatDate(art.created) }}
            </span>
          </div>
          <div class="art-actions">
            <RouterLink :to="{ name: 'run', params: { id: art.runId } }" class="btn-secondary">View run</RouterLink>
            <a :href="art.downloadUrl" download class="btn-primary">Download</a>
          </div>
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
.art-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  padding: 0.8rem 1rem;
  border-bottom: 1px solid var(--app-border);
  list-style: none;
  margin: 0;
}
.art-row:last-child {
  border-bottom: 0;
}
.art-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.art-main strong {
  font-size: 0.88rem;
}
.row-sub {
  font-size: 0.76rem;
  color: var(--app-muted);
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.art-actions {
  display: flex;
  gap: 0.45rem;
}
.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  padding: 0.36rem 0.75rem;
  border-radius: 0.45rem;
  font-size: 0.78rem;
  font-weight: 500;
  text-decoration: none;
}
.btn-primary {
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  color: var(--app-text);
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
