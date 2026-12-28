<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorMessage } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'
import { useAuth } from '@/composables/useAuth'
import { usePermissions } from '@/composables/usePermissions'
import { saveSettings, settings, type Settings } from '@/stores/settings'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()

const router = useRouter()
const { isMultiUser, principal } = useAuth()
const { canReadUsers, canManageUsers, canReadSecurityAudit } = usePermissions()
const showUsersAccess = computed(() => canReadUsers.value || canManageUsers.value)
const showSecurityAudit = computed(() => canReadSecurityAudit.value)

async function goTo(path: string) {
  emit('close')
  await router.push(path)
}

const dialog = ref<HTMLDialogElement>()
const providers = ref<string[]>([])
const loading = ref(false)
const loadError = ref('')
const draft = ref<Settings>({ ...settings })

watch(
  () => props.open,
  (open) => {
    if (!dialog.value) return
    if (open && !dialog.value.open) {
      draft.value = { ...settings }
      dialog.value.showModal()
      loadProviders()
    }
    if (!open && dialog.value.open) dialog.value.close()
  },
  { flush: 'post' },
)

async function loadProviders() {
  loading.value = true
  loadError.value = ''
  try {
    providers.value = (await api.info()).providers
  } catch (e) {
    loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

function save() {
  saveSettings({ ...draft.value })
  emit('close')
}

// Escape fires "cancel" on the native dialog; route it through close.
function onCancel(event: Event) {
  event.preventDefault()
  emit('close')
}

// A click on the backdrop targets the dialog element itself.
function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value) emit('close')
}

// A saved provider the server no longer offers stays visible so it isn't lost silently.
function options(current: string): string[] {
  return current && !providers.value.includes(current) ? [current, ...providers.value] : providers.value
}
</script>

<template>
  <dialog
    ref="dialog"
    class="settings-dialog"
    aria-labelledby="settings-title"
    data-testid="settings-dialog"
    @cancel="onCancel"
    @click="onBackdropClick"
  >
    <form class="settings-card" @submit.prevent="save">
      <header class="settings-head">
        <h3 id="settings-title">Settings</h3>
        <p>Default providers are preselected; you can still change them each time.</p>
      </header>

      <div class="settings-body">
        <p v-if="loading" aria-busy="true" class="muted" data-testid="settings-loading">Loading providers…</p>
        <p v-else-if="loadError" role="alert" class="settings-error" data-testid="settings-error">
          Could not load providers: {{ loadError }}
        </p>
        <template v-else>
          <div class="field">
            <label for="settings-chat-provider">Default chat provider</label>
            <div class="select-wrap">
              <ProviderIcon :provider="draft.chatProvider || 'generic'" size="sm" />
              <select id="settings-chat-provider" v-model="draft.chatProvider" data-testid="settings-chat-provider">
                <option value="">Automatic (claude, else first available)</option>
                <option v-for="p in options(draft.chatProvider)" :key="p" :value="p">
                  {{ p }}{{ providers.includes(p) ? '' : ' (unavailable)' }}
                </option>
              </select>
            </div>
            <small>Used for new chats.</small>
          </div>

          <div class="field">
            <label for="settings-workflow-provider">Default workflow provider</label>
            <div class="select-wrap">
              <ProviderIcon :provider="draft.workflowProvider || 'generic'" size="sm" />
              <select
                id="settings-workflow-provider"
                v-model="draft.workflowProvider"
                data-testid="settings-workflow-provider"
              >
                <option value="">Automatic (claude, else first available)</option>
                <option v-for="p in options(draft.workflowProvider)" :key="p" :value="p">
                  {{ p }}{{ providers.includes(p) ? '' : ' (unavailable)' }}
                </option>
              </select>
            </div>
            <small>Used for new workflow steps and the workflow AI assistant.</small>
          </div>

          <div v-if="(isMultiUser && principal) || showUsersAccess || showSecurityAudit" class="settings-nav-section">
            <span class="settings-nav-label">Account &amp; Access</span>
            <div class="settings-nav-links">
              <button v-if="isMultiUser && principal" type="button" class="nav-link-btn" data-testid="settings-goto-account" @click="goTo('/account')">
                My account
              </button>
              <button v-if="showUsersAccess" type="button" class="nav-link-btn" data-testid="settings-goto-users" @click="goTo('/settings/users')">
                Users &amp; Access
              </button>
              <button v-if="showSecurityAudit" type="button" class="nav-link-btn" data-testid="settings-goto-audit" @click="goTo('/settings/audit')">
                Security audit
              </button>
            </div>
          </div>
        </template>
      </div>

      <footer class="settings-footer">
        <button type="button" class="btn-cancel" data-testid="settings-cancel" @click="emit('close')">Cancel</button>
        <button type="submit" class="btn-save" :disabled="loading || !!loadError" data-testid="settings-save">
          Save
        </button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
.settings-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.settings-card {
  width: min(28rem, calc(100vw - 2rem));
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.settings-head {
  padding: 1.15rem 1.25rem 0.25rem;
}
h3 {
  margin: 0 0 0.3rem;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.settings-head p {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
}
.settings-body {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  padding: 1rem 1.25rem 1.15rem;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.field label {
  margin: 0;
  font-size: 0.84rem;
  font-weight: 500;
  color: var(--app-text);
}
.field small {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.select-wrap {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding-left: 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
}
.select-wrap select {
  flex: 1;
  margin: 0;
  padding: 0.45rem 2rem 0.45rem 0.1rem;
  border: none;
  background-color: transparent;
  box-shadow: none;
  font-size: 0.86rem;
}
.select-wrap select:focus {
  box-shadow: none;
}
.select-wrap:focus-within {
  border-color: var(--pico-primary-border);
}
.settings-error {
  margin: 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.muted {
  margin: 0;
  color: var(--app-muted);
  font-size: 0.85rem;
}
.settings-footer {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.btn-cancel,
.btn-save {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-cancel {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-cancel:hover {
  background: var(--app-surface);
}
.btn-save {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-save:hover:not(:disabled) {
  opacity: 0.9;
}
.settings-nav-section {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  padding-top: 0.85rem;
  border-top: 1px solid var(--app-border);
}
.settings-nav-label {
  font-size: 0.76rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--app-muted);
}
.settings-nav-links {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}
.nav-link-btn {
  width: auto;
  margin: 0;
  padding: 0.36rem 0.72rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-surface);
  color: var(--app-text);
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.nav-link-btn:hover {
  background: var(--app-surface-hover);
}
</style>
