<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, errorMessage, type ProviderStatus } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'
import ProviderProfiles from '@/components/ProviderProfiles.vue'
import { buildQuickInstallPrompt, buildSingleProviderPrompt } from '@/lib/installPrompt'

const providers = ref<ProviderStatus[]>([])
const loading = ref(true)
const error = ref('')

const promptScope = ref<'missing' | 'all'>('all')
const includePrereqs = ref(true)
const promptExpanded = ref(false)
const copiedKey = ref('')
let copiedTimer: ReturnType<typeof setTimeout> | undefined

const missingCount = computed(() => providers.value.filter((p) => p.implemented && !p.available).length)

const quickInstallPrompt = computed(() =>
  buildQuickInstallPrompt(providers.value, {
    missingOnly: promptScope.value === 'missing' && missingCount.value > 0,
    includePrereqs: includePrereqs.value,
  }),
)

async function copyPrompt(key: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copiedKey.value = ''
    }, 1800)
  } catch {
    // Ignore clipboard permission errors in restricted contexts.
  }
}

async function refresh() {
  loading.value = true
  try {
    providers.value = await api.providers()
    error.value = ''
    if (missingCount.value > 0) {
      promptScope.value = 'missing'
    }
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

onMounted(refresh)
onBeforeUnmount(() => clearTimeout(copiedTimer))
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
      <div class="head-actions">
        <RouterLink to="/setup" class="btn-secondary link-btn" data-testid="providers-agent-setup-link">Agent setup</RouterLink>
        <button type="button" class="btn-secondary" :disabled="loading" @click="refresh">Check status</button>
      </div>
    </header>

    <section class="ai-install-card" aria-label="Quick install CLIs with AI" data-testid="ai-install-card">
      <div class="ai-install-top">
        <div class="ai-install-copy">
          <div class="ai-install-title-row">
            <span class="ai-badge">AI Setup Prompt</span>
            <h2>Quick-install required CLIs with an AI assistant</h2>
          </div>
          <p class="ai-install-sub">
            Paste this prompt into Claude Code, Codex, Antigravity, Cursor, or ChatGPT to detect your OS, install missing CLIs, and verify local auth automatically.
          </p>
        </div>
        <div class="ai-install-actions">
          <button
            type="button"
            class="btn-primary"
            data-testid="copy-ai-install-prompt"
            @click="copyPrompt('all', quickInstallPrompt)"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <template v-if="copiedKey === 'all'">
                <path d="M5 12.5l4.5 4.5L19 7.5" />
              </template>
              <template v-else>
                <rect x="8" y="8" width="12" height="12" rx="2" />
                <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
              </template>
            </svg>
            <span>{{ copiedKey === 'all' ? 'Copied prompt!' : 'Copy AI install prompt' }}</span>
          </button>
          <button
            type="button"
            class="btn-secondary"
            :aria-expanded="promptExpanded"
            data-testid="toggle-ai-install-preview"
            @click="promptExpanded = !promptExpanded"
          >
            {{ promptExpanded ? 'Hide prompt' : 'Preview prompt' }}
          </button>
        </div>
      </div>

      <div class="ai-install-opts">
        <div v-if="missingCount > 0" class="scope-pills" role="group" aria-label="CLI scope">
          <button
            type="button"
            :class="['scope-pill', { active: promptScope === 'missing' }]"
            @click="promptScope = 'missing'"
          >
            Missing CLIs only ({{ missingCount }})
          </button>
          <button
            type="button"
            :class="['scope-pill', { active: promptScope === 'all' }]"
            @click="promptScope = 'all'"
          >
            All supported CLIs
          </button>
        </div>
        <label class="prereq-check">
          <input v-model="includePrereqs" type="checkbox" data-testid="ai-install-prereqs" />
          <span>Include Go, Postgres, Node &amp; GitHub CLI (<code>gh</code>)</span>
        </label>
      </div>

      <pre v-if="promptExpanded" class="ai-prompt-preview" data-testid="ai-install-preview">{{ quickInstallPrompt }}</pre>
    </section>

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
          <button
            v-if="p.implemented"
            type="button"
            class="copy-cli-btn"
            :title="`Copy AI install prompt for ${p.name}`"
            :data-testid="`copy-provider-prompt-${p.id}`"
            @click="copyPrompt(p.id, buildSingleProviderPrompt(p.id))"
          >
            {{ copiedKey === p.id ? 'Copied!' : 'AI install prompt' }}
          </button>
        </footer>
      </article>
    </div>

    <ProviderProfiles />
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
  margin-bottom: 1.15rem;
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

.ai-install-card {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  margin-bottom: 1.25rem;
  padding: 1rem 1.15rem;
  border: 1px solid color-mix(in srgb, var(--app-accent) 35%, var(--app-border));
  border-radius: 0.75rem;
  background: linear-gradient(
    135deg,
    color-mix(in srgb, var(--app-accent) 7%, var(--app-card-bg)),
    var(--app-card-bg) 60%
  );
  box-shadow: var(--app-shadow-sm);
}
.ai-install-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.85rem;
}
.ai-install-copy {
  flex: 1;
  min-width: 16rem;
}
.ai-install-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 0.3rem;
}
.ai-badge {
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.7rem;
  font-weight: 600;
  letter-spacing: 0.02em;
}
.ai-install-title-row h2 {
  margin: 0;
  font-size: 0.98rem;
  font-weight: 600;
  color: var(--app-text);
}
.ai-install-sub {
  margin: 0;
  font-size: 0.81rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.ai-install-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.ai-install-opts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.85rem;
  padding-top: 0.55rem;
  border-top: 1px solid var(--app-border);
}
.scope-pills {
  display: inline-flex;
  padding: 0.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-surface);
}
.scope-pill {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 0;
  border-radius: 0.35rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.scope-pill.active {
  background: var(--app-card-bg);
  color: var(--app-text);
}
.prereq-check {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
  cursor: pointer;
}
.prereq-check input {
  width: auto;
  margin: 0;
}
.prereq-check code {
  padding: 0.05rem 0.3rem;
  font-size: 0.74rem;
}
.ai-prompt-preview {
  margin: 0;
  padding: 0.8rem 0.9rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-code-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  line-height: 1.55;
  max-height: 18rem;
  overflow-y: auto;
}

.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.45rem 0.85rem;
  border-radius: 0.5rem;
  font-size: 0.82rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover {
  opacity: 0.92;
}
.btn-primary svg {
  width: 0.9rem;
  height: 0.9rem;
  flex: none;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary:hover:not(:disabled) {
  background: var(--app-surface);
}

.head-actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.link-btn {
  text-decoration: none;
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
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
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
.copy-cli-btn {
  flex: none;
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-surface);
  color: var(--app-text);
  font-size: 0.72rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.copy-cli-btn:hover {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
