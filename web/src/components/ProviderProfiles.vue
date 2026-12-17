<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, errorMessage, type ProfileStatus, type ProviderProfile } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

// Providers that can have profiles, and the folder variable each one uses.
const PROVIDERS: { id: string; name: string; configEnv?: string; placeholder: string }[] = [
  { id: 'claude', name: 'Claude Code', configEnv: 'CLAUDE_CONFIG_DIR', placeholder: '~/.claude-work' },
  { id: 'codex', name: 'Codex', configEnv: 'CODEX_HOME', placeholder: '~/.codex-work' },
  { id: 'antigravity', name: 'Antigravity', placeholder: 'NAME=value, one per line' },
]

const profiles = ref<ProviderProfile[]>([])
const statuses = reactive<Record<string, ProfileStatus | 'checking'>>({})
const error = ref('')
const saving = ref(false)
const form = reactive({ provider: 'claude', name: '', configDir: '', env: '' })
const copied = ref('')

const formProvider = computed(() => PROVIDERS.find((p) => p.id === form.provider)!)
const key = (p: ProviderProfile) => `${p.provider}/${p.name}`

async function load() {
  try {
    profiles.value = await api.profiles()
    error.value = ''
    for (const profile of profiles.value) void check(profile)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function check(profile: ProviderProfile) {
  statuses[key(profile)] = 'checking'
  try {
    statuses[key(profile)] = await api.profileStatus(profile.provider, profile.name)
  } catch (e) {
    statuses[key(profile)] = { available: false, error: errorMessage(e) }
  }
}

// Reads NAME=value lines.
function parseEnv(text: string): Record<string, string> | undefined {
  const env: Record<string, string> = {}
  for (const line of text.split('\n')) {
    const trimmed = line.trim()
    if (!trimmed) continue
    const at = trimmed.indexOf('=')
    if (at <= 0) throw new Error(`"${trimmed}" is not NAME=value`)
    env[trimmed.slice(0, at).trim()] = trimmed.slice(at + 1).trim()
  }
  return Object.keys(env).length ? env : undefined
}

async function save() {
  saving.value = true
  try {
    const profile: ProviderProfile = { provider: form.provider, name: form.name.trim() }
    if (formProvider.value.configEnv) profile.configDir = form.configDir.trim() || undefined
    profile.env = parseEnv(form.env)
    const saved = await api.saveProfile(profile)
    form.name = ''
    form.configDir = ''
    form.env = ''
    error.value = ''
    await load()
    void check(saved)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function remove(profile: ProviderProfile) {
  if (!confirm(`Remove profile ${profile.provider}/${profile.name}? Its config folder and sign-in stay on disk.`)) return
  try {
    await api.deleteProfile(profile.provider, profile.name)
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = text
    setTimeout(() => (copied.value = ''), 1600)
  } catch {
    // Clipboard may be unavailable; the command is shown anyway.
  }
}

function statusOf(profile: ProviderProfile) {
  return statuses[key(profile)]
}

onMounted(load)
</script>

<template>
  <section class="profiles" aria-labelledby="profiles-title" data-testid="provider-profiles">
    <header>
      <h2 id="profiles-title">Profiles (accounts)</h2>
      <p class="sub">
        Run a CLI as another account: each profile keeps its own sign-in in its own config folder.
        Steps pick one with <code>profile:</code>, and a run can choose a profile per provider when it starts.
      </p>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>

    <ul v-if="profiles.length" class="list">
      <li v-for="profile in profiles" :key="key(profile)" class="item" :data-testid="`profile-${profile.provider}-${profile.name}`">
        <div class="item-head">
          <ProviderIcon :provider="profile.provider" size="sm" />
          <span class="mono name">{{ profile.provider }}/{{ profile.name }}</span>
          <span v-if="statusOf(profile) === 'checking'" class="pill">Checking…</span>
          <span v-else-if="statusOf(profile) && (statusOf(profile) as ProfileStatus).available" class="pill ok">Signed in</span>
          <span v-else-if="statusOf(profile)" class="pill down">Not signed in</span>
          <span class="spacer"></span>
          <button type="button" class="btn-secondary small" @click="check(profile)">Check</button>
          <button type="button" class="btn-secondary small" :data-testid="`profile-remove-${profile.provider}-${profile.name}`" @click="remove(profile)">Remove</button>
        </div>
        <p v-if="profile.configDir" class="detail mono">{{ profile.configDir }}</p>
        <p v-if="profile.env" class="detail mono">{{ Object.keys(profile.env).join(', ') }}</p>
        <template v-if="statusOf(profile) && statusOf(profile) !== 'checking'">
          <p v-if="(statusOf(profile) as ProfileStatus).status" class="detail">{{ (statusOf(profile) as ProfileStatus).status }}</p>
          <div v-if="!(statusOf(profile) as ProfileStatus).available && (statusOf(profile) as ProfileStatus).signIn" class="signin">
            <span>Sign in from a terminal:</span>
            <code class="mono">{{ (statusOf(profile) as ProfileStatus).signIn }}</code>
            <button type="button" class="btn-secondary small" @click="copy((statusOf(profile) as ProfileStatus).signIn!)">
              {{ copied === (statusOf(profile) as ProfileStatus).signIn ? 'Copied' : 'Copy' }}
            </button>
          </div>
        </template>
      </li>
    </ul>
    <p v-else class="muted">No profiles yet: every provider runs as the account its CLI is signed in to.</p>

    <form class="add" data-testid="profile-form" @submit.prevent="save">
      <div class="row">
        <label>
          Provider
          <select v-model="form.provider" class="field-input" data-testid="profile-provider">
            <option v-for="p in PROVIDERS" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
        </label>
        <label>
          Name
          <input v-model="form.name" class="field-input mono" placeholder="work" required data-testid="profile-name" />
        </label>
        <label v-if="formProvider.configEnv" class="grow">
          Config folder <span class="opt">({{ formProvider.configEnv }})</span>
          <input v-model="form.configDir" class="field-input mono" :placeholder="formProvider.placeholder" data-testid="profile-config-dir" />
        </label>
      </div>
      <label>
        Environment variables <span class="opt">({{ formProvider.configEnv ? 'optional, ' : '' }}NAME=value, one per line)</span>
        <textarea v-model="form.env" rows="2" class="field-input mono" :placeholder="formProvider.configEnv ? '' : 'HOME=/Users/me/agy-work'" data-testid="profile-env"></textarea>
      </label>
      <p v-if="!formProvider.configEnv" class="note">
        Antigravity has no documented config-folder setting, so a profile can only set environment variables; signing in a second account is not guaranteed.
      </p>
      <div>
        <button type="submit" class="btn-primary" :disabled="saving || !form.name.trim()" data-testid="profile-save">Add profile</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.profiles {
  margin-top: 1.5rem;
  display: flex;
  flex-direction: column;
  gap: 0.8rem;
}
h2 {
  margin: 0;
  font-size: 1.05rem;
  font-weight: 600;
}
.sub,
.muted,
.note,
.opt {
  color: var(--app-muted);
  font-size: 0.85rem;
}
.sub {
  margin: 0.25rem 0 0;
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.item {
  padding: 0.65rem 0.8rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-card-bg);
}
.item-head {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.name {
  font-weight: 600;
}
.spacer {
  flex: 1;
}
.pill {
  padding: 0.08rem 0.5rem;
  border-radius: 999px;
  font-size: 0.72rem;
  background: var(--app-border);
}
.pill.ok {
  background: color-mix(in srgb, #22a06b 18%, transparent);
  color: #1f845a;
}
.pill.down {
  background: color-mix(in srgb, #e5484d 16%, transparent);
  color: #c9372c;
}
.detail {
  margin: 0.3rem 0 0;
  font-size: 0.8rem;
  color: var(--app-muted);
  word-break: break-all;
}
.signin {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
  margin-top: 0.4rem;
  font-size: 0.8rem;
}
.signin code {
  padding: 0.15rem 0.4rem;
  border-radius: 0.3rem;
  background: var(--app-border);
  word-break: break-all;
}
.add {
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  padding: 0.8rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.6rem;
}
.add label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.85rem;
}
.row {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
}
.grow {
  flex: 1;
  min-width: 14rem;
}
.note {
  margin: 0;
}
.field-input {
  margin: 0;
  padding: 0.4rem 0.55rem;
  font-size: 0.85rem;
}
.mono {
  font-family: var(--pico-font-family-monospace, ui-monospace, monospace);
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
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary.small {
  padding: 0.2rem 0.55rem;
  font-size: 0.78rem;
}
.rf-alert {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
