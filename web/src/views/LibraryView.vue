<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorMessage, type LibraryItem, type LibraryKind } from '@/api/client'

const route = useRoute()
const router = useRouter()

const kind = ref<LibraryKind>(route.query.tab === 'scripts' ? 'scripts' : 'skills')
const items = ref<LibraryItem[]>([])
const loading = ref(true)
const error = ref('')
const notice = ref('')
const saving = ref(false)

// The item being edited; isNew until it is saved once.
const draft = ref<LibraryItem | null>(null)
const isNew = ref(false)
const dirty = ref(false)

const NAME = /^[a-z0-9][a-z0-9-]{0,63}$/

const labels = computed(() =>
  kind.value === 'skills'
    ? {
        one: 'skill',
        intro:
          'Instructions an agent follows in a step, such as coding conventions or a review checklist. Attach them to agent steps under Advanced options. Claude loads them as real skills; Codex and Antigravity get them in the prompt.',
        content: 'Instructions (Markdown)',
        placeholder: '# Go conventions\n\n- Wrap errors with context: fmt.Errorf("load config: %w", err)\n- Table-driven tests for every exported function\n',
        description: 'When to use it, e.g. "Go conventions for this team: errors, naming, tests"',
      }
    : {
        one: 'script',
        intro:
          'Commands agents may run while they work on a step, such as running the tests or a linter. Attach them to agent steps under Advanced options; the agent gets their paths. Agents can run them only with full access (make run-live).',
        content: 'Script',
        placeholder: '#!/bin/sh\nset -e\ngo test ./...\n',
        description: 'What it does, e.g. "Run the unit tests and print failures"',
      },
)

const nameError = computed(() => {
  if (!draft.value || !isNew.value || draft.value.name === '') return ''
  if (!NAME.test(draft.value.name)) return 'Use lowercase letters, digits and dashes, like run-tests.'
  if (items.value.some((item) => item.name === draft.value!.name)) return `A ${labels.value.one} with this name exists.`
  return ''
})

const canSave = computed(
  () =>
    !!draft.value &&
    !saving.value &&
    dirty.value &&
    NAME.test(draft.value.name) &&
    !nameError.value &&
    draft.value.description.trim() !== '' &&
    draft.value.content.trim() !== '',
)

async function load() {
  loading.value = true
  error.value = ''
  try {
    items.value = await api.library(kind.value)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

function confirmDiscard(): boolean {
  return !dirty.value || window.confirm('Discard your unsaved changes?')
}

function select(item: LibraryItem) {
  if (draft.value?.name === item.name && !isNew.value) return
  if (!confirmDiscard()) return
  draft.value = { ...item }
  isNew.value = false
  dirty.value = false
  notice.value = ''
}

function create() {
  if (!confirmDiscard()) return
  draft.value = { name: '', description: '', content: '' }
  isNew.value = true
  dirty.value = false
  notice.value = ''
}

function switchKind(next: LibraryKind) {
  if (next === kind.value || !confirmDiscard()) return
  kind.value = next
  draft.value = null
  dirty.value = false
  notice.value = ''
  router.replace({ query: next === 'scripts' ? { tab: 'scripts' } : {} })
}

async function save() {
  if (!draft.value || !canSave.value) return
  saving.value = true
  error.value = ''
  try {
    const saved = await api.saveLibraryItem(kind.value, draft.value)
    await load()
    draft.value = { ...saved }
    isNew.value = false
    dirty.value = false
    notice.value = `Saved ${labels.value.one} ${saved.name}.`
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!draft.value || isNew.value) return
  const name = draft.value.name
  if (!window.confirm(`Delete ${labels.value.one} "${name}"? Workflows that use it will refuse to start until you remove it from their steps.`)) return
  error.value = ''
  try {
    await api.deleteLibraryItem(kind.value, name)
    draft.value = null
    dirty.value = false
    notice.value = `Deleted ${labels.value.one} ${name}.`
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

watch(kind, load)
onMounted(load)
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Library</span>
  </Teleport>

  <div class="page lib-page" data-testid="library-page">
    <header class="lib-head">
      <div>
        <h1>Library</h1>
        <p class="lib-sub">Skills and scripts your agent steps can use.</p>
      </div>
      <div class="tabs" role="tablist" aria-label="Library">
        <button
          type="button"
          role="tab"
          :aria-selected="kind === 'skills'"
          :class="['tab', { active: kind === 'skills' }]"
          data-testid="library-tab-skills"
          @click="switchKind('skills')"
        >
          Skills
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="kind === 'scripts'"
          :class="['tab', { active: kind === 'scripts' }]"
          data-testid="library-tab-scripts"
          @click="switchKind('scripts')"
        >
          Scripts
        </button>
      </div>
    </header>

    <p class="intro">{{ labels.intro }}</p>

    <div v-if="error" role="alert" class="lib-alert">{{ error }}</div>
    <div v-if="notice" role="status" class="lib-notice">{{ notice }}</div>

    <div class="lib-body">
      <aside class="lib-list" aria-label="Items">
        <button type="button" class="btn-new" data-testid="library-new" @click="create">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
            <path d="M12 5v14M5 12h14" />
          </svg>
          New {{ labels.one }}
        </button>
        <p v-if="loading" aria-busy="true" class="muted small">Loading…</p>
        <p v-else-if="items.length === 0" class="muted small">No {{ kind }} yet.</p>
        <ul v-else>
          <li v-for="item in items" :key="item.name">
            <button
              type="button"
              :class="['item', { active: !isNew && draft?.name === item.name }]"
              :data-testid="`library-item-${item.name}`"
              @click="select(item)"
            >
              <span class="item-name mono">{{ item.name }}</span>
              <span class="item-desc">{{ item.description }}</span>
            </button>
          </li>
        </ul>
      </aside>

      <section v-if="draft" class="lib-editor" :aria-label="`Edit ${labels.one}`">
        <div class="field">
          <label for="lib-name">Name</label>
          <input
            id="lib-name"
            v-model.trim="draft.name"
            class="input mono"
            :readonly="!isNew"
            :placeholder="kind === 'skills' ? 'go-conventions' : 'run-tests'"
            data-testid="library-name"
            autocomplete="off"
            @input="dirty = true"
          />
          <small v-if="nameError" class="field-error">{{ nameError }}</small>
          <small v-else-if="!isNew" class="hint">Names can't change; create a new {{ labels.one }} to rename.</small>
        </div>
        <div class="field">
          <label for="lib-description">Description</label>
          <input
            id="lib-description"
            v-model="draft.description"
            class="input"
            :placeholder="labels.description"
            data-testid="library-description"
            @input="dirty = true"
          />
        </div>
        <div class="field grow">
          <label for="lib-content">{{ labels.content }}</label>
          <textarea
            id="lib-content"
            v-model="draft.content"
            class="input textarea mono"
            :placeholder="labels.placeholder"
            spellcheck="false"
            data-testid="library-content"
            @input="dirty = true"
          ></textarea>
          <small v-if="kind === 'scripts'" class="hint">Without a #! line it runs with sh.</small>
        </div>
        <div class="actions">
          <button
            v-if="!isNew"
            type="button"
            class="btn-danger-outline"
            data-testid="library-delete"
            @click="remove"
          >
            Delete
          </button>
          <span class="spacer"></span>
          <button type="button" class="btn-primary" :disabled="!canSave" :aria-busy="saving" data-testid="library-save" @click="save">
            {{ isNew ? `Create ${labels.one}` : 'Save' }}
          </button>
        </div>
      </section>
      <section v-else class="lib-editor empty">
        <p class="muted">Select a {{ labels.one }} to edit it, or create a new one.</p>
      </section>
    </div>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.lib-page {
  max-width: 72rem;
}
.lib-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin-bottom: 0.75rem;
}
.lib-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.lib-sub {
  margin: 0.25rem 0 0;
  color: var(--app-muted);
  font-size: 0.875rem;
}
.tabs {
  display: inline-flex;
  padding: 0.2rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-surface);
}
.tab {
  margin: 0;
  padding: 0.3rem 0.9rem;
  border: 0;
  border-radius: 0.4rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.82rem;
  font-weight: 500;
  width: auto;
}
.tab.active {
  background: var(--app-card-bg);
  color: var(--app-text);
  box-shadow: 0 1px 2px rgb(0 0 0 / 0.08);
}
.intro {
  margin: 0 0 1rem;
  color: var(--app-muted);
  font-size: 0.82rem;
  line-height: 1.5;
  max-width: 52rem;
}
.lib-alert,
.lib-notice {
  padding: 0.6rem 0.9rem;
  border-radius: 0.5rem;
  margin-bottom: 0.85rem;
  font-size: 0.85rem;
}
.lib-alert {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.lib-notice {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.lib-body {
  display: grid;
  grid-template-columns: minmax(14rem, 18rem) 1fr;
  gap: 1rem;
  align-items: start;
}
@media (max-width: 720px) {
  .lib-body {
    grid-template-columns: 1fr;
  }
}
.lib-list,
.lib-editor {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  padding: 0.75rem;
}
.lib-list ul {
  list-style: none;
  margin: 0.5rem 0 0;
  padding: 0;
}
.lib-list li {
  list-style: none;
  margin: 0;
}
.btn-new {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.35rem;
  width: 100%;
  margin: 0;
  padding: 0.4rem 0.75rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.82rem;
}
.btn-new svg {
  width: 0.9rem;
  height: 0.9rem;
}
.item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.1rem;
  width: 100%;
  margin: 0 0 0.25rem;
  padding: 0.5rem 0.6rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  text-align: left;
}
.item:hover {
  background: var(--app-surface);
}
.item.active {
  border-color: var(--app-border);
  background: var(--app-surface);
}
.item-name {
  font-size: 0.84rem;
  font-weight: 600;
}
.item-desc {
  font-size: 0.75rem;
  color: var(--app-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}
.lib-editor {
  display: flex;
  flex-direction: column;
  gap: 0.85rem;
  padding: 1rem;
}
.lib-editor.empty {
  min-height: 12rem;
  align-items: center;
  justify-content: center;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.field label {
  font-size: 0.8rem;
  font-weight: 500;
  color: var(--app-muted);
}
.input {
  width: 100%;
  margin: 0;
  height: 2.3rem;
  padding: 0 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
}
.input:focus {
  border-color: var(--app-info);
  box-shadow: none;
}
.input[readonly] {
  color: var(--app-muted);
}
.textarea {
  height: auto;
  min-height: 22rem;
  padding: 0.7rem 0.8rem;
  line-height: 1.5;
  resize: vertical;
  font-size: 0.82rem;
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.hint,
.small {
  font-size: 0.74rem;
  color: var(--app-muted);
}
.field-error {
  font-size: 0.74rem;
  color: var(--app-danger);
}
.muted {
  color: var(--app-muted);
}
.actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.spacer {
  flex: 1;
}
.btn-primary,
.btn-danger-outline {
  width: auto;
  margin: 0;
  padding: 0.4rem 0.9rem;
  border-radius: 0.45rem;
  font-size: 0.82rem;
  font-weight: 500;
}
.btn-primary {
  border: 0;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:disabled {
  opacity: 0.5;
}
.btn-danger-outline {
  border: 1px solid color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: transparent;
  color: var(--app-danger);
}
</style>
