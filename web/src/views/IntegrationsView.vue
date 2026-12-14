<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorMessage, type IntegrationStatus } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

const integrations = ref<IntegrationStatus[]>([])
const loading = ref(true)
const error = ref('')

async function refresh() {
  loading.value = true
  try {
    integrations.value = await api.integrations()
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
    <span class="topbar-heading">Integrations</span>
  </Teleport>

  <div class="page rf-page" data-testid="integrations-page">
    <header class="rf-head">
      <div>
        <h1>Integrations</h1>
        <p class="rf-sub">External services connected to RunFoundry workflow steps.</p>
      </div>
      <button type="button" class="btn-secondary" :disabled="loading" @click="refresh">Refresh</button>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-else-if="loading && integrations.length === 0" aria-busy="true" class="muted">Checking integrations…</p>

    <div v-else class="int-grid">
      <article v-for="item in integrations" :key="item.id" :class="['int-card', { planned: !item.implemented }]">
        <div class="card-top">
          <div class="card-title">
            <ProviderIcon :provider="item.id" size="md" />
            <div>
              <h2>{{ item.name }}</h2>
              <span class="kind-tag">{{ item.kind }}<template v-if="item.mode"> · {{ item.mode }} mode</template></span>
            </div>
          </div>
          <span v-if="!item.implemented" class="status-pill planned">Planned</span>
          <span v-else-if="item.connected" class="status-pill ok">Connected</span>
          <span v-else class="status-pill warn">Not configured</span>
        </div>

        <p class="desc">{{ item.description }}</p>

        <footer class="card-foot">
          <span v-if="item.account" class="foot-ok">Signed in as <strong>{{ item.account }}</strong></span>
          <span v-else-if="item.error" class="foot-err">{{ item.error }}</span>
          <span v-else class="foot-ok">{{ item.implemented ? 'Ready when configured' : 'Planned for upcoming release' }}</span>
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
.int-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.9rem;
}
@media (max-width: 720px) {
  .int-grid {
    grid-template-columns: 1fr;
  }
}
.int-card {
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
.int-card.planned {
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
.status-pill.warn {
  background: var(--app-warning-bg);
  color: var(--app-warning);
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
