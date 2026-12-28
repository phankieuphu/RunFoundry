<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  composePromptWithFiles,
  formatFileSize,
  PROMPT_FILE_ACCEPT,
  readPromptFile,
  type AttachedPromptFile,
} from '@/lib/promptFile'

const props = defineProps<{
  busy?: boolean
  /** A reply is being generated: the send button becomes a stop button. */
  pending?: boolean
  placeholder?: string
  submitLabel?: string
  /** Show an inline Supervise mode toggle button in the composer toolbar. */
  showSuperviseToggle?: boolean
  /** Current state of the Supervise mode toggle when shown. */
  superviseEnabled?: boolean
}>()
const emit = defineEmits<{
  send: [content: string]
  stop: []
  'update:superviseEnabled': [enabled: boolean]
}>()
const content = defineModel<string>({ default: '' })
const field = ref<HTMLTextAreaElement>()
const fileInput = ref<HTMLInputElement>()
const attachedFiles = ref<AttachedPromptFile[]>([])
const fileError = ref('')
const dragging = ref(false)

// The textarea grows with its content up to this height, then scrolls.
const MAX_HEIGHT = 240

const canSend = computed(() => !props.busy && !props.pending && (content.value.trim() !== '' || attachedFiles.value.length > 0))

async function addFiles(list: FileList | File[]) {
  fileError.value = ''
  const files = Array.from(list)
  for (const file of files) {
    try {
      const read = await readPromptFile(file)
      // Replace an existing attachment with the same filename so re-attaching updates it.
      const existing = attachedFiles.value.findIndex((f) => f.name === read.name)
      if (existing >= 0) {
        attachedFiles.value.splice(existing, 1, read)
      } else {
        attachedFiles.value.push(read)
      }
    } catch (e) {
      fileError.value = e instanceof Error ? e.message : 'Could not read file.'
    }
  }
}

function openFilePicker() {
  if (props.busy || props.pending) return
  fileInput.value?.click()
}

async function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  if (input.files && input.files.length > 0) {
    await addFiles(input.files)
  }
  input.value = ''
  field.value?.focus()
}

function removeFile(id: string) {
  attachedFiles.value = attachedFiles.value.filter((f) => f.id !== id)
  fileError.value = ''
}

function clearFiles() {
  attachedFiles.value = []
  fileError.value = ''
}

function onDragOver(event: DragEvent) {
  if (event.dataTransfer?.types.includes('Files')) {
    event.preventDefault()
    dragging.value = true
  }
}

function onDragLeave(event: DragEvent) {
  const current = event.currentTarget as HTMLElement | null
  const related = event.relatedTarget as Node | null
  if (!current || !related || !current.contains(related)) {
    dragging.value = false
  }
}

async function onDrop(event: DragEvent) {
  dragging.value = false
  if (props.busy || props.pending) return
  const files = event.dataTransfer?.files
  if (files && files.length > 0) {
    event.preventDefault()
    await addFiles(files)
    field.value?.focus()
  }
}

function send() {
  if (!canSend.value) return
  fileError.value = ''
  try {
    const composed = composePromptWithFiles(content.value, attachedFiles.value)
    if (!composed.trim()) return
    emit('send', composed)
  } catch (e) {
    fileError.value = e instanceof Error ? e.message : 'Could not prepare prompt.'
  }
}

// Enter sends; Shift+Enter adds a new line. Ignore Enter while an IME is composing.
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault()
    send()
  }
}

function resize() {
  const el = field.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, MAX_HEIGHT)}px`
  el.style.overflowY = el.scrollHeight > MAX_HEIGHT ? 'auto' : 'hidden'
}

watch(content, () => nextTick(resize))
onMounted(resize)

defineExpose({ focus: () => field.value?.focus(), clearFiles })
</script>

<template>
  <form
    :class="['composer', { dragging }]"
    data-testid="composer"
    @submit.prevent="send"
    @click.self="field?.focus()"
    @dragover="onDragOver"
    @dragleave="onDragLeave"
    @drop="onDrop"
  >
    <input
      ref="fileInput"
      type="file"
      class="file-input-hidden"
      :accept="PROMPT_FILE_ACCEPT"
      multiple
      data-testid="composer-file-input"
      @change="onFileChange"
    />

    <div v-if="attachedFiles.length" class="attachments" data-testid="composer-attachments">
      <span
        v-for="file in attachedFiles"
        :key="file.id"
        class="file-chip"
        :title="`${file.name} (${formatFileSize(file.size)})`"
        data-testid="attached-file-chip"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
          <polyline points="14 2 14 8 20 8" />
        </svg>
        <span class="file-name">{{ file.name }}</span>
        <span class="file-size">{{ formatFileSize(file.size) }}</span>
        <button
          type="button"
          class="file-remove"
          :aria-label="`Remove ${file.name}`"
          title="Remove file"
          data-testid="remove-attached-file"
          @click="removeFile(file.id)"
        >
          ×
        </button>
      </span>
    </div>

    <textarea
      ref="field"
      v-model="content"
      rows="1"
      :placeholder="attachedFiles.length ? 'Add optional instructions, or press Enter to send attached file as prompt…' : (placeholder ?? 'Message')"
      aria-label="Message"
      data-testid="composer-input"
      @keydown="onKeydown"
    ></textarea>

    <p v-if="fileError" role="alert" class="file-error" data-testid="composer-file-error">{{ fileError }}</p>

    <slot name="supervision" />

    <div class="toolbar" @click.self="field?.focus()">
      <div class="tools">
        <button
          type="button"
          class="attach-pill"
          title="Attach a text, Markdown, or code file as prompt"
          aria-label="Attach file as prompt"
          :disabled="busy || pending"
          data-testid="composer-attach-file"
          @click="openFilePicker"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48" />
          </svg>
          <span>Attach file</span>
        </button>
        <button
          v-if="showSuperviseToggle"
          type="button"
          role="switch"
          :aria-checked="Boolean(superviseEnabled)"
          :class="['attach-pill', 'supervise-pill', { active: superviseEnabled }]"
          title="Enable or disable Supervise mode for this chat"
          :disabled="busy || pending"
          data-testid="composer-supervise-toggle"
          @click="emit('update:superviseEnabled', !superviseEnabled)"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
            <path v-if="superviseEnabled" d="m9 12 2 2 4-4" />
          </svg>
          <span>Supervise{{ superviseEnabled ? ': ON' : '' }}</span>
        </button>
        <slot name="tools" />
      </div>
      <button
        v-if="pending"
        type="button"
        class="round-button"
        title="Stop reply"
        aria-label="Stop reply"
        data-testid="composer-stop"
        @click="emit('stop')"
      >
        <svg viewBox="0 0 24 24" fill="currentColor"><rect x="7" y="7" width="10" height="10" rx="1.5" /></svg>
      </button>
      <button
        v-else
        type="submit"
        class="round-button"
        :title="submitLabel ?? 'Send'"
        :aria-label="submitLabel ?? 'Send'"
        :aria-busy="busy"
        data-testid="composer-submit"
        :disabled="!canSend"
      >
        <svg v-if="!busy" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 19V5" />
          <path d="m5 12 7-7 7 7" />
        </svg>
      </button>
    </div>
  </form>
</template>

<style scoped>
.file-input-hidden {
  display: none;
}

.composer {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  margin: 0;
  padding: 0.75rem 0.75rem 0.625rem 1rem;
  border: 1px solid var(--app-border);
  border-radius: 1.5rem;
  background: var(--app-composer-bg);
  box-shadow: var(--app-shadow);
  cursor: text;
  transition: border-color 0.15s ease, box-shadow 0.15s ease, background-color 0.15s ease;
}
.composer:focus-within {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  box-shadow: var(--app-shadow), var(--app-ring);
}
.composer.dragging {
  border-style: dashed;
  border-color: var(--app-accent);
  background: color-mix(in srgb, var(--app-accent) 6%, var(--app-composer-bg));
}

.attachments {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
  padding-bottom: 0.35rem;
  cursor: default;
}
.file-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  max-width: 100%;
  padding: 0.22rem 0.45rem 0.22rem 0.55rem;
  border: 1px solid color-mix(in srgb, var(--app-accent) 35%, var(--app-border));
  border-radius: 0.55rem;
  background: color-mix(in srgb, var(--app-accent) 10%, var(--app-surface));
  color: var(--app-text);
  font-size: 0.78rem;
  line-height: 1.3;
}
.file-chip svg {
  width: 0.875rem;
  height: 0.875rem;
  flex: none;
  color: var(--app-accent);
}
.file-name {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 16rem;
}
.file-size {
  color: var(--app-muted);
  font-size: 0.72rem;
  flex: none;
}
.file-remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.15rem;
  height: 1.15rem;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.95rem;
  line-height: 1;
  cursor: pointer;
  box-shadow: none;
}
.file-remove:hover {
  background: var(--app-surface-hover);
  color: var(--app-text);
}

.file-error {
  margin: 0.15rem 0 0.25rem;
  font-size: 0.78rem;
  color: var(--app-danger);
}

.composer textarea {
  width: 100%;
  min-height: 1.5rem;
  max-height: 240px;
  margin: 0;
  padding: 0.25rem 0;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: var(--app-text);
  font-size: 1rem;
  line-height: 1.5;
  resize: none;
  box-shadow: none;
  outline: none;
}
.composer textarea:focus {
  border: 0;
  box-shadow: none;
}
.composer textarea::placeholder {
  color: var(--app-muted);
}

.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
  min-width: 0;
  cursor: default;
}

.attach-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  width: auto;
  height: 2rem;
  margin: 0;
  padding: 0 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.8125rem;
  font-weight: 400;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.attach-pill:hover:not(:disabled) {
  background: var(--app-surface);
  color: var(--app-text);
}
.attach-pill:disabled {
  opacity: 0.45;
  cursor: default;
}
.attach-pill svg {
  width: 0.9rem;
  height: 0.9rem;
  flex: none;
}
.supervise-pill.active {
  border-color: color-mix(in srgb, var(--app-accent) 50%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-weight: 600;
}

.round-button {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  padding: 0;
  margin: 0;
  border: 0;
  border-radius: 50%;
  background: var(--app-text);
  color: var(--app-bg);
  cursor: pointer;
  box-shadow: none;
  transition: opacity 0.15s ease;
}
.round-button svg {
  width: 1.125rem;
  height: 1.125rem;
}
.round-button:disabled {
  opacity: 0.3;
  cursor: default;
}
.round-button:not(:disabled):hover {
  opacity: 0.85;
}
/* Pico's busy spinner, re-colored to the button's foreground. */
.round-button[aria-busy='true']::before {
  margin: 0;
  filter: invert(1);
}
</style>
