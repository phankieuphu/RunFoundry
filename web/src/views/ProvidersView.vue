<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorMessage, type ProviderStatus } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

const providers = ref<ProviderStatus[]>([])
const loading = ref(true)
const error = ref('')

async function refresh() {
  loading.value = true
  try {
    providers.value = await api.providers()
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
    <span class="topbar-heading">Providers</span>
  </Teleport>

  <div class="page rf-page" data-testid="providers-page">
    <header class="rf-head">
      <div>
        <h1>Providers</h1>
        <p class="rf-sub">CLI sessions reuse your local authenticated login — no API keys required.</p>
      </div>
      <button type="button" class="btn-secondary" :disabled="loading" @click="refresh">Check status</button>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading && providers.length === 0" aria-busy="true" class="muted">Checking provider sessions…</p>

    <div v-else class="provider-grid">
      <article v-for="p in providers" :key="p.id" :class="['provider-card', { planned: !p.implemented }]">
        <div class="card-top">
          <div class="card-title">
            <ProviderIcon :provider="p.id" size="md" />
            <div>
              <h2>{{ p.name }}</h2>
              <span class="kind-tag">{{ p.kind.toUpperCase() }} · max {{ p.defaultConcurrency }} concurrent</span>
            </div>
          </div>
          <span v-if="!p.implemented" class="status-pill planned">Planned</span>
          <span v-else-if="p.available" class="status-pill ok">Connected</span>
          <span v-else class="status-pill down">Unavailable</span>
        </div>

        <p class="desc">{{ p.description }}</p>

        <div class="cap-row">
          <span v-if="p.capabilities.streaming" class="cap">Streaming</span>
          <span v-if="p.capabilities.workspace" class="cap">Workspace</span>
          <span v-if="p.capabilities.sessionAuth" class="cap">CLI Session Auth</span>
          <span v-if="p.capabilities.resume" class="cap">Resume</span>
        </div>

        <footer class="card-foot">
          <span v-if="p.error" class="foot-err">{{ p.error }}</span>
          <span v-else class="foot-ok">{{ p.version ? `${p.version} · ` : '' }}{{ p.status || 'Ready' }}</span>
        </footer>
      </article>
    </div>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.rf-page {
  max-width: 60rem;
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
.provider-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.9rem;
}
@media (max-width: 720px) {
  .provider-grid {
    grid-template-columns: 1fr;
  }
}
.provider-card {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  margin: 0;
  padding: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: none;
}
.provider-card.planned {
  opacity: 0.78;
}
.card-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.5rem;
}
.card-title {
  display: flex;
  align-items: center;
  gap: 0.65rem;
}
.card-title h2 {
  margin: 0;
  font-size: 0.96rem;
  font-weight: 600;
}
.kind-tag {
  font-size: 0.72rem;
  color: var(--app-muted);
}
.status-pill {
  flex: none;
  padding: 0.14rem 0.55rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 600;
}
.status-pill.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.status-pill.down {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.status-pill.planned {
  background: var(--app-surface);
  color: var(--app-muted);
}
.desc {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
  line-height: 1.5;
}
.cap-row {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
}
.cap {
  padding: 0.1rem 0.45rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  font-size: 0.7rem;
  color: var(--app-muted);
}
.card-foot {
  margin: auto 0 0;
  padding: 0.6rem 0 0;
  border-top: 1px solid var(--app-border);
  background: transparent;
  font-size: 0.76rem;
}
.foot-ok {
  color: var(--app-muted);
}
.foot-err {
  color: var(--app-danger);
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
