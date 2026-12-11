<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, ApiError, errorMessage, type RepositoryPage } from '@/api/client'

// Lists repositories the signed-in GitHub CLI user can see. Loads when first
// shown, so the local folder tab never waits on GitHub.
const props = defineProps<{ active: boolean; selected?: string }>()
const emit = defineEmits<{ choose: [repo: string] }>()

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
    owners.value = await api.githubOwners()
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
    const next = await api.githubRepos(owner.value, query.value.trim(), page.value)
    if (seq === requestSeq) result.value = next
  } catch (e) {
    if (seq === requestSeq) handle(e)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

watch(
  () => props.active,
  (active) => {
    if (active && !loaded.value) start()
  },
  { immediate: true },
)

watch(owner, (_next, previous) => {
  if (!previous) return // Set by start(), which loads itself.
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

onBeforeUnmount(() => clearTimeout(searchTimer))
</script>

<template>
  <div class="github-browser" data-testid="github-browser">
    <div v-if="unavailable" class="status" role="status" data-testid="github-unavailable">
      <strong>GitHub is not available.</strong>
      <span>{{ unavailable }}</span>
      <button type="button" class="secondary-btn" @click="start">Check again</button>
    </div>

    <template v-else>
      <div class="controls">
        <select v-model="owner" aria-label="Owner" :disabled="!owners.length" data-testid="github-owner">
          <option v-for="name in owners" :key="name" :value="name">{{ name }}</option>
        </select>
        <input
          v-model="query"
          type="search"
          class="search"
          placeholder="Search repositories"
          aria-label="Search repositories"
          spellcheck="false"
          data-testid="github-search"
          @keydown.enter.prevent
        />
      </div>

      <p v-if="error" role="alert" class="picker-error" data-testid="github-error">{{ error }}</p>
      <ul class="repo-list" :aria-busy="loading" data-testid="github-repos">
        <li v-if="loading && !result" class="empty">Loading repositories…</li>
        <li v-else-if="result && result.total === 0" class="empty">
          {{ query.trim() ? 'No repositories match your search.' : 'No repositories found.' }}
        </li>
        <li v-for="repo in result?.repositories ?? []" :key="repo.fullName">
          <button
            type="button"
            :class="['repo-row', { selected: repo.fullName === selected }]"
            :data-testid="`github-repo-${repo.fullName}`"
            @click="emit('choose', repo.fullName)"
          >
            <span class="repo-main">
              <span class="repo-name">{{ repo.fullName }}</span>
              <span v-if="repo.private" class="private-pill">Private</span>
            </span>
            <span v-if="repo.description" class="repo-desc">{{ repo.description }}</span>
            <span class="repo-updated">Updated {{ formatUpdated(repo.updated) }}</span>
          </button>
        </li>
      </ul>

      <div v-if="result && result.total > result.pageSize" class="pager" data-testid="github-pager">
        <button type="button" class="secondary-btn" :disabled="loading || page <= 1" @click="goTo(page - 1)">
          Previous
        </button>
        <span>{{ shownRange }}</span>
        <button type="button" class="secondary-btn" :disabled="loading || page >= pageCount" @click="goTo(page + 1)">
          Next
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
  gap: 0.5rem;
  padding: 0.75rem 1.25rem;
  border-bottom: 1px solid var(--app-border);
}
.controls select,
.controls input {
  margin: 0;
  padding: 0.4rem 0.6rem;
  font-size: 0.85rem;
  height: auto;
}
.controls select {
  width: auto;
  max-width: 40%;
}
.controls .search {
  flex: 1;
}
.repo-list {
  list-style: none;
  margin: 0;
  padding: 0.35rem 0.5rem;
  overflow-y: auto;
  flex: 1;
  min-height: 12rem;
}
.repo-list li {
  list-style: none;
  margin: 0;
}
.repo-row {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.15rem;
  width: 100%;
  margin: 0;
  padding: 0.5rem 0.75rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: none;
}
.repo-row:hover,
.repo-row.selected {
  background: var(--app-surface);
  border-color: var(--app-border);
}
.repo-main {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}
.repo-name {
  font-weight: 500;
  font-size: 0.88rem;
}
.private-pill {
  padding: 0 0.4rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  font-size: 0.7rem;
  color: var(--app-muted);
}
.repo-desc {
  font-size: 0.8rem;
  color: var(--app-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}
.repo-updated {
  font-size: 0.72rem;
  color: var(--app-muted);
}
.empty {
  padding: 1rem 0.75rem;
  color: var(--app-muted);
  font-size: 0.85rem;
}
.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.5rem 1.25rem;
  border-top: 1px solid var(--app-border);
  font-size: 0.8rem;
  color: var(--app-muted);
}
.status {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.5rem;
  padding: 1.25rem;
  font-size: 0.86rem;
  color: var(--app-text);
}
.status span {
  color: var(--app-muted);
}
.picker-error {
  margin: 0.5rem 1.25rem 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.secondary-btn {
  width: auto;
  margin: 0;
  padding: 0.35rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.8rem;
  box-shadow: none;
}
</style>
