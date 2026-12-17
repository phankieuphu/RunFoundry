<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { api, errorMessage, type FolderList } from '@/api/client'
import GitHubRepoBrowser from './GitHubRepoBrowser.vue'

// Where a run works, one choice per source: the local folder its agents run
// in (listed by the server, on the machine where the agents run) and, for
// workflows with GitHub steps, the GitHub repository those steps read.
const model = defineModel<string>({ default: '' })
const github = defineModel<string>('github', { default: '' })
defineProps<{
  disabled?: boolean
  /** Show the GitHub source: the workflow has GitHub steps that need a repository. */
  githubSteps?: boolean
  /** The gh account the run uses, so the repository list matches it. */
  githubAccount?: string
}>()

type Source = 'local' | 'github'
const tab = ref<Source>('local')
const dialogOpen = ref(false)

const dialog = ref<HTMLDialogElement>()
const pathInput = ref<HTMLInputElement>()
const listing = ref<FolderList | null>(null)
const typedPath = ref('')
const loading = ref(false)
const error = ref('')

const breadcrumbs = computed(() => {
  const full = listing.value?.path ?? ''
  if (!full) return []
  const parts = full.split('/').filter(Boolean)
  const items: { label: string; path: string }[] = []
  if (full.startsWith('/')) {
    items.push({ label: '/', path: '/' })
  }
  let acc = full.startsWith('/') ? '' : ''
  for (const part of parts) {
    acc = acc ? `${acc}/${part}` : full.startsWith('/') ? `/${part}` : part
    items.push({ label: part, path: acc })
  }
  return items
})

async function browse(path?: string) {
  loading.value = true
  error.value = ''
  try {
    listing.value = await api.folders(path)
    typedPath.value = listing.value.path
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

async function open(source: Source = 'local') {
  tab.value = source
  dialog.value?.showModal()
  dialogOpen.value = true
  if (source === 'local') await openLocal()
}

async function openLocal() {
  tab.value = 'local'
  if (listing.value && !error.value) return
  await browse(model.value || undefined)
  // A saved folder that is gone: start from the home folder instead.
  if (error.value && model.value) await browse()
  await nextTick()
  pathInput.value?.focus()
}

function close() {
  dialog.value?.close()
}

function chooseRepo(repo: string) {
  github.value = repo
  close()
}

function choose() {
  if (!listing.value) return
  model.value = listing.value.path
  close()
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value) close()
}
</script>

<template>
  <div class="workspace-field" data-testid="workspace-field">
    <div :class="['context-grid', { 'two-col': githubSteps }]">
      <!-- Local Workspace Folder -->
      <div class="context-card">
        <div class="field-head">
          <span class="field-label" id="workspace-label">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
            </svg>
            Workspace
            <span class="optional">(optional)</span>
          </span>
          <span class="field-hint">Agents read files from this folder</span>
        </div>

        <div v-if="model" class="selected" aria-labelledby="workspace-label">
          <code class="selected-path" :title="model" data-testid="workspace-path">{{ model }}</code>
          <div class="selected-actions">
            <button type="button" class="link-btn" :disabled="disabled" data-testid="workspace-change" @click="open('local')">Change</button>
            <button type="button" class="link-btn muted-btn" :disabled="disabled" data-testid="workspace-clear" @click="model = ''">Clear</button>
          </div>
        </div>
        <button
          v-else
          type="button"
          class="choose-btn"
          aria-labelledby="workspace-label"
          :disabled="disabled"
          data-testid="workspace-choose"
          @click="open('local')"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
          </svg>
          <span>Choose folder…</span>
        </button>
      </div>

      <!-- GitHub Repository -->
      <div v-if="githubSteps" class="context-card">
        <div class="field-head">
          <span class="field-label" id="github-label">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
            </svg>
            GitHub repository
          </span>
          <span class="field-hint">GitHub steps target this repo</span>
        </div>

        <div v-if="github" class="selected" aria-labelledby="github-label">
          <code class="selected-path" :title="github" data-testid="github-repo">{{ github }}</code>
          <div class="selected-actions">
            <button type="button" class="link-btn" :disabled="disabled" data-testid="github-change" @click="open('github')">Change</button>
            <button type="button" class="link-btn muted-btn" :disabled="disabled" data-testid="github-clear" @click="github = ''">Clear</button>
          </div>
        </div>
        <button
          v-else
          type="button"
          class="choose-btn"
          aria-labelledby="github-label"
          :disabled="disabled"
          data-testid="github-choose"
          @click="open('github')"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
          </svg>
          <span>Choose repository…</span>
        </button>
      </div>
    </div>

    <dialog
      ref="dialog"
      class="picker-dialog"
      :aria-label="tab === 'github' ? 'Choose a GitHub repository' : 'Choose a workspace folder'"
      data-testid="workspace-dialog"
      @click="onBackdropClick"
      @close="dialogOpen = false"
    >
      <div class="picker-card">
        <header class="dialog-top">
          <div class="dialog-title-row">
            <h3 id="picker-title">
              {{ tab === 'github' ? 'Choose a GitHub repository' : 'Choose a workspace folder' }}
            </h3>
            <button type="button" class="close-btn" title="Close" aria-label="Close" @click="close">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
                <path d="M18 6 6 18M6 6l12 12" />
              </svg>
            </button>
          </div>

          <div v-if="githubSteps" class="source-tabs" role="tablist" aria-label="Workspace source">
            <button
              type="button"
              role="tab"
              :aria-selected="tab === 'local'"
              :class="['source-tab', { active: tab === 'local' }]"
              data-testid="workspace-tab-local"
              @click="openLocal"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
              </svg>
              Local folder
            </button>
            <button
              type="button"
              role="tab"
              :aria-selected="tab === 'github'"
              :class="['source-tab', { active: tab === 'github' }]"
              data-testid="workspace-tab-github"
              @click="tab = 'github'"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
              </svg>
              GitHub
            </button>
          </div>
        </header>

        <GitHubRepoBrowser
          v-if="githubSteps"
          v-show="tab === 'github'"
          :active="dialogOpen && tab === 'github'"
          :selected="github"
          :account="githubAccount"
          @choose="chooseRepo"
        />
        <footer v-if="tab === 'github'" class="picker-foot">
          <span class="current">Click a repository to select it</span>
          <button type="button" class="secondary-btn" @click="close">Cancel</button>
        </footer>

        <template v-if="tab === 'local'">
          <div class="local-toolbar">
            <!-- Not a form: the picker sits inside the run form, whose submit starts the run. -->
            <div class="path-row">
              <button
                type="button"
                class="icon-btn"
                title="Up one level"
                aria-label="Up one level"
                :disabled="!listing?.parent || loading"
                data-testid="workspace-up"
                @click="browse(listing?.parent)"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="m18 15-6-6-6 6" />
                </svg>
              </button>
              <input
                ref="pathInput"
                v-model="typedPath"
                class="path-input"
                aria-label="Folder path"
                placeholder="Paste a folder path, such as ~/projects/app"
                spellcheck="false"
                data-testid="workspace-path-input"
                @keydown.enter.prevent="typedPath.trim() && browse(typedPath)"
              />
              <button type="button" class="secondary-btn go-btn" :disabled="loading || !typedPath.trim()" @click="browse(typedPath)">Go</button>
            </div>

            <nav v-if="breadcrumbs.length > 0" class="breadcrumbs" aria-label="Current path">
              <template v-for="(crumb, idx) in breadcrumbs" :key="crumb.path">
                <span v-if="idx > 0" class="crumb-sep" aria-hidden="true">/</span>
                <button
                  type="button"
                  :class="['crumb-btn', { current: idx === breadcrumbs.length - 1 }]"
                  :disabled="loading || idx === breadcrumbs.length - 1"
                  @click="browse(crumb.path)"
                >
                  {{ crumb.label }}
                </button>
              </template>
            </nav>
          </div>

          <p v-if="error" role="alert" class="picker-error" data-testid="workspace-error">{{ error }}</p>
          <ul v-if="listing" class="folder-list" :aria-busy="loading" data-testid="workspace-folders">
            <li v-if="listing.folders.length === 0" class="empty">No subfolders here. You can still use this folder.</li>
            <li v-for="folder in listing.folders" :key="folder.path">
              <button type="button" class="folder-row" :disabled="loading" @click="browse(folder.path)">
                <svg class="folder-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
                </svg>
                <span class="folder-name">{{ folder.name }}</span>
                <svg class="folder-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="m9 18 6-6-6-6" />
                </svg>
              </button>
            </li>
            <li v-if="listing.truncated" class="empty">Only the first folders are shown. Paste a path above to go elsewhere.</li>
          </ul>
          <p v-else-if="loading" class="empty" aria-busy="true">Loading folders…</p>

          <footer class="picker-foot">
            <span class="current" :title="listing?.path">{{ listing?.path }}</span>
            <button type="button" class="secondary-btn" @click="close">Cancel</button>
            <button
              type="button"
              class="primary-btn"
              :disabled="!listing || loading"
              data-testid="workspace-use"
              @click="choose"
            >
              Use this folder
            </button>
          </footer>
        </template>
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.workspace-field {
  display: flex;
  flex-direction: column;
}

.context-grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: 0.75rem;
}
.context-grid.two-col {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
@media (max-width: 640px) {
  .context-grid.two-col {
    grid-template-columns: 1fr;
  }
}

.context-card {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.75rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-sidebar-bg);
  min-width: 0;
}

.field-head {
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.field-label {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.84rem;
  font-weight: 600;
  color: var(--app-text);
}
.field-label svg {
  width: 0.95rem;
  height: 0.95rem;
  color: var(--app-accent);
  flex: none;
}
.optional {
  font-size: 0.74rem;
  font-weight: 400;
  color: var(--app-muted);
}
.field-hint {
  font-size: 0.74rem;
  color: var(--app-muted);
}

.choose-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.45rem;
  width: 100%;
  margin: 0;
  padding: 0.5rem 0.8rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.82rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.choose-btn svg {
  width: 0.92rem;
  height: 0.92rem;
  color: var(--app-muted);
}
.choose-btn:hover:not(:disabled) {
  border-color: var(--app-accent);
  background: var(--app-surface);
}
.choose-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.selected {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  min-width: 0;
  padding: 0.45rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
}
.selected-path {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: none;
  padding: 0;
  color: var(--app-text);
  font-size: 0.8rem;
}
.selected-actions {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  flex: none;
}
.link-btn {
  width: auto;
  margin: 0;
  padding: 0.15rem 0.4rem;
  border: 0;
  border-radius: 0.35rem;
  background: transparent;
  color: var(--app-accent);
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.link-btn:hover:not(:disabled) {
  background: var(--app-accent-bg);
}
.link-btn.muted-btn {
  color: var(--app-muted);
}
.link-btn.muted-btn:hover:not(:disabled) {
  background: var(--app-surface);
  color: var(--app-text);
}

/* Modal Dialog */
.picker-dialog {
  padding: 0;
  border: 0;
  background: transparent;
  max-width: none;
}
.picker-dialog::backdrop {
  background: rgba(0, 0, 0, 0.5);
  backdrop-filter: blur(3px);
}
.picker-card {
  display: flex;
  flex-direction: column;
  width: min(38rem, calc(100vw - 2rem));
  height: min(34rem, calc(100vh - 4rem));
  border: 1px solid var(--app-border);
  border-radius: 0.85rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}

.dialog-top {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  padding: 0.9rem 1rem 0.75rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-card-bg);
}
.dialog-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
h3 {
  margin: 0;
  font-size: 0.98rem;
  font-weight: 600;
  color: var(--app-text);
}
.close-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.85rem;
  height: 1.85rem;
  padding: 0;
  margin: 0;
  border: 0;
  border-radius: 0.45rem;
  background: transparent;
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.close-btn:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
.close-btn svg {
  width: 1rem;
  height: 1rem;
}

.source-tabs {
  display: inline-flex;
  align-self: flex-start;
  padding: 0.2rem;
  gap: 0.2rem;
  border-radius: 0.55rem;
  border: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.source-tab {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.32rem 0.75rem;
  border: 0;
  border-radius: 0.4rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.source-tab svg {
  width: 0.85rem;
  height: 0.85rem;
}
.source-tab:hover {
  color: var(--app-text);
}
.source-tab.active {
  background: var(--app-surface);
  color: var(--app-text);
  box-shadow: var(--app-shadow-sm);
}

/* Local Folder Toolbar */
.local-toolbar {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.path-row {
  display: flex;
  align-items: center;
  gap: 0.45rem;
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  flex: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  cursor: pointer;
  box-shadow: none;
}
.icon-btn:hover:not(:disabled) {
  background: var(--app-surface);
}
.icon-btn svg {
  width: 1rem;
  height: 1rem;
}
.icon-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.path-input {
  flex: 1;
  min-width: 0;
  height: 2.25rem;
  margin: 0;
  padding: 0 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.8rem;
  box-shadow: none;
}
.path-input:focus {
  border-color: var(--app-accent);
  box-shadow: var(--app-ring);
}
.go-btn {
  height: 2.25rem;
}

.breadcrumbs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.15rem;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.crumb-sep {
  opacity: 0.5;
  padding: 0 0.1rem;
}
.crumb-btn {
  width: auto;
  margin: 0;
  padding: 0.1rem 0.35rem;
  border: 0;
  border-radius: 0.3rem;
  background: transparent;
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.74rem;
  cursor: pointer;
  box-shadow: none;
}
.crumb-btn:hover:not(:disabled) {
  background: var(--app-surface);
  color: var(--app-text);
}
.crumb-btn.current {
  color: var(--app-text);
  font-weight: 600;
  cursor: default;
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

.folder-list {
  flex: 1;
  margin: 0;
  padding: 0.45rem 0.6rem;
  overflow-y: auto;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.folder-list li {
  margin: 0;
  list-style: none;
}
.folder-row {
  display: flex;
  align-items: center;
  gap: 0.55rem;
  width: 100%;
  margin: 0;
  padding: 0.48rem 0.65rem;
  border: 1px solid transparent;
  border-radius: 0.45rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.85rem;
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.12s ease, border-color 0.12s ease;
}
.folder-row:hover:not(:disabled) {
  background: var(--app-surface);
  border-color: var(--app-border);
}
.folder-icon {
  width: 1rem;
  height: 1rem;
  flex: none;
  color: var(--app-accent);
}
.folder-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.folder-chevron {
  width: 0.85rem;
  height: 0.85rem;
  flex: none;
  color: var(--app-muted);
  opacity: 0;
  transition: opacity 0.12s ease;
}
.folder-row:hover .folder-chevron {
  opacity: 0.8;
}

.empty {
  padding: 2rem 1rem;
  text-align: center;
  color: var(--app-muted);
  font-size: 0.84rem;
}

.picker-foot {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.current {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.74rem;
}
.primary-btn,
.secondary-btn {
  margin: 0;
  width: auto;
  padding: 0.42rem 0.85rem;
  border-radius: 0.45rem;
  font-size: 0.82rem;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  box-shadow: none;
}
.primary-btn {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.primary-btn:hover:not(:disabled) {
  opacity: 0.9;
}
.secondary-btn {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.secondary-btn:hover:not(:disabled) {
  background: var(--app-surface);
}
.primary-btn:disabled,
.secondary-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
