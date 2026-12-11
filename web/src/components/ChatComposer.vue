<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'

const props = defineProps<{
  busy?: boolean
  /** A reply is being generated: the send button becomes a stop button. */
  pending?: boolean
  placeholder?: string
  submitLabel?: string
}>()
const emit = defineEmits<{ send: [content: string]; stop: [] }>()
const content = defineModel<string>({ default: '' })
const field = ref<HTMLTextAreaElement>()

// The textarea grows with its content up to this height, then scrolls.
const MAX_HEIGHT = 240

function send() {
  if (props.busy || props.pending || !content.value.trim()) return
  emit('send', content.value)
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

defineExpose({ focus: () => field.value?.focus() })
</script>

<template>
  <form class="composer" data-testid="composer" @submit.prevent="send" @click.self="field?.focus()">
    <textarea
      ref="field"
      v-model="content"
      rows="1"
      :placeholder="placeholder ?? 'Message'"
      aria-label="Message"
      data-testid="composer-input"
      @keydown="onKeydown"
    ></textarea>
    <div class="toolbar" @click.self="field?.focus()">
      <div class="tools">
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
        :disabled="busy || !content.trim()"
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
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}
.composer:focus-within {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  box-shadow: var(--app-shadow), var(--app-ring);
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
