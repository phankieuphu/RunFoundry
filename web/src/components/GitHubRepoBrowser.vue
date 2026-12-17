<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { api, ApiError, errorMessage, type RepositoryPage } from '@/api/client'

// Lists repositories the signed-in GitHub CLI user can see. Loads when first
// shown, so the local folder tab never waits on GitHub.
const props = defineProps<{ active: boolean; selected?: string; /** gh account to browse as; empty is the active one. */ account?: string }>()
const emit = defineEmits<{ choose: [repo: string] }>()

const searchInput = ref<HTMLInputElement>()
const loaded = ref(false)
// unavailable: gh is missing or signed out; the message says what to do.
const unavailable = ref('')
const error = ref('')
const loading = ref(false)
const owners = ref<string[]>([])
const owner = ref('')
const query = ref('')
const page = ref(1)
const result = ref<RepositoryPage | null>(null)
let searchTimer: ReturnType<typeof setTimeout> | undefined
// Answers to older requests are dropped so typing fast cannot show stale results.
let requestSeq = 0

const pageCount = computed(() =>
  result.value ? Math.max(1, Math.ceil(result.value.total / result.value.pageSize)) : 1,
)
const shownRange = computed(() => {
  if (!result.value || result.value.total === 0) return ''
  const first = (result.value.page - 1) * result.value.pageSize + 1
  const last = first + result.value.repositories.length - 1
  return `${first}–${last} of ${result.value.total}`
})

function handle(e: unknown) {
  if (e instanceof ApiError && e.status === 503) unavailable.value = e.message
  else error.value = errorMessage(e)
}

async function start() {
  loaded.value = true
  loading.value = true
  unavailable.value = ''
  error.value = ''
  try {
    owners.value = await api.githubOwners(props.account)
    owner.value = owners.value[0] ?? ''
    await load()
  } catch (e) {
    handle(e)
  } finally {
    loading.value = false
  }
}

async function load() {
  const seq = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const next = await api.githubRepos(owner.value, query.value.trim(), page.value, props.account)
    if (seq === requestSeq) result.value = next
  } catch (e) {
    if (seq === requestSeq) handle(e)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function searchNow() {
  clearTimeout(searchTimer)
  page.value = 1
  load()
}

function clearSearch() {
  query.value = ''
  searchNow()
  searchInput.value?.focus()
}

watch(
  () => props.active,
  async (active) => {
    if (active && !loaded.value) start()
    if (active) {
      await nextTick()
      searchInput.value?.focus()
    }
  },
  { immediate: true },
)

// Another account sees other owners and repositories: start over.
watch(
  () => props.account,
  () => {
    loaded.value = false
    owner.value = ''
    result.value = null
    if (props.active) start()
  },
)

watch(owner, (_next, previous) => {
  if (!previous) return // Set by start(), which loads itself.
  clearTimeout(searchTimer)
  page.value = 1
  load()
})

watch(query, () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    page.value = 1
    load()
  }, 300)
})

function goTo(next: number) {
  page.value = next
  load()
}

function formatUpdated(value: string): string {
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

function splitFullName(fullName: string): { ownerPart: string; repoPart: string } {
  const slash = fullName.indexOf('/')
  if (slash === -1) return { ownerPart: '', repoPart: fullName }
  return { ownerPart: fullName.slice(0, slash + 1), repoPart: fullName.slice(slash + 1) }
}

onBeforeUnmount(() => clearTimeout(searchTimer))
</script>

<template>
  <div class="github-browser" data-testid="github-browser">
    <div v-if="unavailable" class="status" role="status" data-testid="github-unavailable">
      <div class="status-icon" aria-hidden="true">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
          <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
        </svg>
      </div>
      <strong>GitHub is not available</strong>
      <span>{{ unavailable }}</span>
      <button type="button" class="secondary-btn" @click="start">Check again</button>
    </div>

    <template v-else>
      <div class="controls">
        <select
          v-model="owner"
          class="owner-select"
          aria-label="Owner"
          :disabled="!owners.length"
          data-testid="github-owner"
        >
          <option v-for="name in owners" :key="name" :value="name">{{ name }}</option>
        </select>

        <div class="search-wrap">
          <svg class="search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="11" cy="11" r="8" />
            <path d="m21 21-4.3-4.3" />
          </svg>
          <input
            ref="searchInput"
            v-model="query"
            type="text"
            class="search-input"
            placeholder="Search repositories…"
            aria-label="Search repositories"
            spellcheck="false"
            data-testid="github-search"
            @keydown.enter.prevent="searchNow"
          />
          <span v-if="loading && result" class="search-spinner" aria-hidden="true"></span>
          <button
            v-else-if="query"
            type="button"
            class="search-clear"
            title="Clear search"
            aria-label="Clear search"
            @click="clearSearch"
          >
            ✕
          </button>
        </div>
      </div>

      <p v-if="error" role="alert" class="picker-error" data-testid="github-error">{{ error }}</p>
      <ul :class="['repo-list', { refreshing: loading && Boolean(result) }]" :aria-busy="loading" data-testid="github-repos">
        <li v-if="loading && !result" class="empty">Loading repositories…</li>
        <li v-else-if="result && result.total === 0" class="empty">
          {{ query.trim() ? `No repositories match "${query.trim()}".` : 'No repositories found.' }}
        </li>
        <li v-for="repo in result?.repositories ?? []" :key="repo.fullName">
          <button
            type="button"
            :class="['repo-row', { selected: repo.fullName === selected }]"
            :data-testid="`github-repo-${repo.fullName}`"
            @click="emit('choose', repo.fullName)"
          >
            <div class="repo-top">
              <span class="repo-main">
                <svg class="repo-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20" />
                </svg>
                <span class="repo-name">
                  <span class="repo-owner">{{ splitFullName(repo.fullName).ownerPart }}</span>{{ splitFullName(repo.fullName).repoPart }}
                </span>
                <span v-if="repo.private" class="private-pill">Private</span>
              </span>
              <span v-if="repo.fullName === selected" class="selected-badge">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M20 6 9 17l-5-5" />
                </svg>
                Selected
              </span>
            </div>
            <span v-if="repo.description" class="repo-desc">{{ repo.description }}</span>
            <span class="repo-updated">Updated {{ formatUpdated(repo.updated) }}</span>
          </button>
        </li>
      </ul>

      <div v-if="result && result.total > result.pageSize" class="pager" data-testid="github-pager">
        <button type="button" class="secondary-btn" :disabled="loading || page <= 1" @click="goTo(page - 1)">
          ← Previous
        </button>
        <span class="pager-range">{{ shownRange }}</span>
        <button type="button" class="secondary-btn" :disabled="loading || page >= pageCount" @click="goTo(page + 1)">
          Next →
        </button>
      </div>
    </template>
  </div>
</template>

<style scoped>
.github-browser {
  display: flex;
  flex-direction: column;
  min-height: 0;
  flex: 1;
}

.controls {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}

.owner-select {
  flex: none;
  width: auto;
  max-width: 11rem;
  height: 2.25rem;
  margin: 0;
  padding: 0 2rem 0 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background-color: var(--app-bg);
  background-position: center right 0.55rem;
  background-size: 0.85rem auto;
  color: var(--app-text);
  font-size: 0.82rem;
  font-weight: 500;
  box-shadow: none;
  cursor: pointer;
}
.owner-select:focus {
  border-color: var(--app-accent);
  box-shadow: var(--app-ring);
}

.search-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
}
.search-icon {
  position: absolute;
  left: 0.65rem;
  width: 0.9rem;
  height: 0.9rem;
  color: var(--app-muted);
  pointer-events: none;
}
.search-input {
  width: 100%;
  height: 2.25rem;
  margin: 0;
  padding: 0 2rem 0 2.1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  background-image: none;
  color: var(--app-text);
  font-size: 0.84rem;
  box-shadow: none;
}
.search-input::placeholder {
  color: var(--app-muted);
}
.search-input:focus {
  border-color: var(--app-accent);
  box-shadow: var(--app-ring);
}
.search-clear {
  position: absolute;
  right: 0.35rem;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.5rem;
  height: 1.5rem;
  padding: 0;
  margin: 0;
  border: 0;
  border-radius: 0.35rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.72rem;
  cursor: pointer;
  box-shadow: none;
}
.search-clear:hover {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.search-spinner {
  position: absolute;
  right: 0.6rem;
  width: 0.85rem;
  height: 0.85rem;
  border: 2px solid var(--app-border);
  border-top-color: var(--app-accent);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

.repo-list {
  list-style: none;
  margin: 0;
  padding: 0.45rem 0.6rem;
  overflow-y: auto;
  flex: 1;
  min-height: 12rem;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  transition: opacity 0.15s ease;
}
.repo-list.refreshing {
  opacity: 0.6;
}
.repo-list li {
  list-style: none;
  margin: 0;
}

.repo-row {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.2rem;
  width: 100%;
  margin: 0;
  padding: 0.58rem 0.75rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.12s ease, border-color 0.12s ease;
}
.repo-row:hover {
  background: var(--app-surface);
  border-color: var(--app-border);
}
.repo-row.selected {
  background: var(--app-accent-bg);
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
}
.repo-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  width: 100%;
  min-width: 0;
}
.repo-main {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
}
.repo-icon {
  width: 0.9rem;
  height: 0.9rem;
  flex: none;
  color: var(--app-muted);
}
.repo-name {
  font-weight: 600;
  font-size: 0.86rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.repo-owner {
  font-weight: 400;
  color: var(--app-muted);
}
.private-pill {
  flex: none;
  padding: 0.05rem 0.42rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-sidebar-bg);
  font-size: 0.68rem;
  font-weight: 500;
  color: var(--app-muted);
}
.selected-badge {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  background: var(--app-accent);
  color: var(--pico-primary-inverse);
  font-size: 0.68rem;
  font-weight: 600;
}
.selected-badge svg {
  width: 0.72rem;
  height: 0.72rem;
}
.repo-desc {
  padding-left: 1.35rem;
  font-size: 0.79rem;
  color: var(--app-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}
.repo-updated {
  padding-left: 1.35rem;
  font-size: 0.71rem;
  color: var(--app-muted);
  opacity: 0.85;
}

.empty {
  padding: 2rem 1rem;
  text-align: center;
  color: var(--app-muted);
  font-size: 0.84rem;
}

.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.55rem 1rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  font-size: 0.78rem;
  color: var(--app-muted);
}
.pager-range {
  font-variant-numeric: tabular-nums;
}

.status {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  gap: 0.5rem;
  flex: 1;
  padding: 2rem 1.5rem;
  font-size: 0.86rem;
  color: var(--app-text);
}
.status-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.625rem;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-muted);
}
.status-icon svg {
  width: 1.25rem;
  height: 1.25rem;
}
.status span {
  max-width: 24rem;
  color: var(--app-muted);
  font-size: 0.82rem;
}

.picker-error {
  margin: 0.6rem 1rem 0;
  padding: 0.5rem 0.75rem;
  border-radius: 0.5rem;
  border: 1px solid color-mix(in srgb, var(--app-danger) 35%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}

.secondary-btn {
  width: auto;
  margin: 0;
  padding: 0.35rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.secondary-btn:hover:not(:disabled) {
  background: var(--app-surface);
}
.secondary-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
