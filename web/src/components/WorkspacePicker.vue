<script setup lang="ts">
import { nextTick, ref } from 'vue'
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
    <div class="field-head">
      <span class="field-label" id="workspace-label">Workspace <span class="optional">(optional)</span></span>
      <span class="field-hint">Every agent in the run reads files from this folder</span>
    </div>

    <div v-if="model" class="selected" aria-labelledby="workspace-label">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
      </svg>
      <code class="selected-path" :title="model" data-testid="workspace-path">{{ model }}</code>
      <button type="button" class="link-btn" :disabled="disabled" data-testid="workspace-change" @click="open('local')">Change</button>
      <button type="button" class="link-btn" :disabled="disabled" data-testid="workspace-clear" @click="model = ''">Clear</button>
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
      Choose folder…
    </button>

    <template v-if="githubSteps">
      <div class="field-head github-head">
        <span class="field-label" id="github-label">GitHub repository</span>
        <span class="field-hint">GitHub steps use this repository</span>
      </div>
      <div v-if="github" class="selected" aria-labelledby="github-label">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
        </svg>
        <code class="selected-path" :title="github" data-testid="github-repo">{{ github }}</code>
        <button type="button" class="link-btn" :disabled="disabled" data-testid="github-change" @click="open('github')">Change</button>
        <button type="button" class="link-btn" :disabled="disabled" data-testid="github-clear" @click="github = ''">Clear</button>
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
        Choose repository…
      </button>
    </template>

    <dialog
      ref="dialog"
      class="picker-dialog"
      :aria-label="tab === 'github' ? 'Choose a GitHub repository' : 'Choose a workspace folder'"
      data-testid="workspace-dialog"
      @click="onBackdropClick"
      @close="dialogOpen = false"
    >
      <div class="picker-card">
        <div v-if="githubSteps" class="source-tabs" role="tablist" aria-label="Workspace source">
          <button
            type="button"
            role="tab"
            :aria-selected="tab === 'local'"
            :class="['source-tab', { active: tab === 'local' }]"
            data-testid="workspace-tab-local"
            @click="openLocal"
          >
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
            GitHub
          </button>
        </div>

        <GitHubRepoBrowser
          v-if="githubSteps"
          v-show="tab === 'github'"
          :active="dialogOpen && tab === 'github'"
          :selected="github"
          @choose="chooseRepo"
        />
        <footer v-if="tab === 'github'" class="picker-foot">
          <span class="current">Pick a repository to use it</span>
          <button type="button" class="secondary-btn" @click="close">Cancel</button>
        </footer>

        <template v-if="tab === 'local'">
        <header class="picker-head">
          <h3 id="picker-title">Choose a workspace folder</h3>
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
            <button type="button" class="secondary-btn" :disabled="loading || !typedPath.trim()" @click="browse(typedPath)">Go</button>
          </div>
        </header>

        <p v-if="error" role="alert" class="picker-error" data-testid="workspace-error">{{ error }}</p>
        <ul v-if="listing" class="folder-list" :aria-busy="loading" data-testid="workspace-folders">
          <li v-if="listing.folders.length === 0" class="empty">No folders inside. You can still use this folder.</li>
          <li v-for="folder in listing.folders" :key="folder.path">
            <button type="button" class="folder-row" :disabled="loading" @click="browse(folder.path)">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
              </svg>
              <span class="folder-name">{{ folder.name }}</span>
            </button>
          </li>
          <li v-if="listing.truncated" class="empty">Only the first folders are shown. Paste a path to go elsewhere.</li>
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
.github-head {
  margin-top: 0.75rem;
}
.source-tabs {
  display: flex;
  gap: 0.25rem;
  padding: 0.6rem 1.25rem 0;
  border-bottom: 1px solid var(--app-border);
}
.source-tab {
  width: auto;
  margin: 0 0 -1px;
  padding: 0.45rem 0.8rem;
  border: 1px solid transparent;
  border-radius: 0.5rem 0.5rem 0 0;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.84rem;
  box-shadow: none;
  cursor: pointer;
}
.source-tab.active {
  border-color: var(--app-border);
  border-bottom-color: var(--app-card-bg);
  background: var(--app-card-bg);
  color: var(--app-text);
  font-weight: 500;
}
.workspace-field {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
}
.field-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.field-label {
  font-size: 0.875rem;
  font-weight: 600;
  color: var(--app-text);
}
.optional,
.field-hint {
  font-size: 0.78rem;
  font-weight: 400;
  color: var(--app-muted);
}
.choose-btn {
  align-self: flex-start;
  margin: 0;
  padding: 0.45rem 0.85rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.85rem;
  cursor: pointer;
  box-shadow: none;
}
.choose-btn:hover:not(:disabled) {
  border-color: var(--app-text);
  background: var(--app-surface);
}
.selected {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
  padding: 0.45rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-surface);
}
.selected svg {
  width: 1rem;
  height: 1rem;
  flex: none;
  color: var(--app-muted);
}
.selected-path {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: none;
  padding: 0;
  font-size: 0.82rem;
}
.link-btn {
  margin: 0;
  padding: 0.15rem 0.35rem;
  border: 0;
  background: transparent;
  color: var(--app-accent);
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.link-btn:hover:not(:disabled) {
  text-decoration: underline;
}

.picker-dialog {
  padding: 0;
  border: 0;
  background: transparent;
  max-width: none;
}
.picker-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.picker-card {
  display: flex;
  flex-direction: column;
  width: min(36rem, calc(100vw - 2rem));
  height: min(32rem, calc(100vh - 4rem));
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.picker-head {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  padding: 1rem 1rem 0.75rem;
  border-bottom: 1px solid var(--app-border);
}
h3 {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.path-row {
  display: flex;
  gap: 0.4rem;
}
.path-input {
  flex: 1;
  min-width: 0;
  margin: 0;
  height: auto;
  padding: 0.4rem 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.8rem;
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: transparent;
  color: var(--app-text);
  cursor: pointer;
  box-shadow: none;
}
.icon-btn svg {
  width: 1rem;
  height: 1rem;
}
.icon-btn:disabled {
  opacity: 0.4;
  cursor: default;
}
.picker-error {
  margin: 0.6rem 1rem 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.folder-list {
  flex: 1;
  margin: 0;
  padding: 0.35rem;
  overflow-y: auto;
  list-style: none;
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
  padding: 0.4rem 0.6rem;
  border: 0;
  border-radius: 0.4rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.85rem;
  text-align: left;
  cursor: pointer;
  box-shadow: none;
}
.folder-row:hover:not(:disabled) {
  background: var(--app-surface-hover, var(--app-surface));
}
.folder-row svg {
  width: 1rem;
  height: 1rem;
  flex: none;
  color: var(--app-muted);
}
.folder-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.empty {
  padding: 0.75rem;
  color: var(--app-muted);
  font-size: 0.82rem;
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
  font-size: 0.75rem;
}
.primary-btn,
.secondary-btn {
  margin: 0;
  width: auto;
  padding: 0.4rem 0.85rem;
  border-radius: 0.45rem;
  font-size: 0.82rem;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  box-shadow: none;
}
.primary-btn {
  border: 1px solid var(--app-text);
  background: var(--app-text);
  color: var(--app-bg);
}
.secondary-btn {
  border: 1px solid var(--app-border);
  background: transparent;
  color: var(--app-text);
}
.primary-btn:disabled,
.secondary-btn:disabled {
  opacity: 0.5;
  cursor: default;
}
</style>
