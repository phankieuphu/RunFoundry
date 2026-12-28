<script setup lang="ts">
import { computed, useId } from 'vue'
import { SIGN_IN_HINT } from '@/api/client'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    disabled?: boolean
    requiresSignIn?: boolean
    compact?: boolean
    description?: string
  }>(),
  {
    disabled: false,
    requiresSignIn: false,
    compact: false,
    description: 'Monitor execution and handle workflow failures.',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const switchId = `supervise-toggle-${useId()}`
const descId = `supervise-desc-${useId()}`
const authId = `supervise-auth-${useId()}`

const describedBy = computed(() => {
  const ids: string[] = []
  if (!props.compact && props.description) ids.push(descId)
  if (props.requiresSignIn) ids.push(authId)
  return ids.length ? ids.join(' ') : undefined
})

function toggle() {
  if (props.disabled) return
  emit('update:modelValue', !props.modelValue)
}
</script>

<template>
  <div :class="['supervise-toggle-wrap', { compact }]" data-testid="supervise-toggle-wrap">
    <div class="toggle-row">
      <div class="toggle-copy">
        <label :for="switchId" class="toggle-label">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
            <path v-if="modelValue" d="m9 12 2 2 4-4" />
          </svg>
          <span>Supervise</span>
        </label>
        <p v-if="!compact && description" :id="descId" class="toggle-desc">{{ description }}</p>
      </div>

      <button
        :id="switchId"
        type="button"
        role="switch"
        :aria-checked="modelValue"
        :aria-describedby="describedBy"
        :disabled="disabled"
        :class="['switch-btn', { on: modelValue }]"
        data-testid="supervise-toggle"
        @click="toggle"
      >
        <span class="switch-track" aria-hidden="true">
          <span class="switch-thumb"></span>
        </span>
        <span class="switch-state">{{ modelValue ? 'ON' : 'OFF' }}</span>
      </button>
    </div>

    <p v-if="requiresSignIn && modelValue" :id="authId" role="alert" class="auth-notice" data-testid="supervise-auth-notice">
      {{ SIGN_IN_HINT }}
    </p>
  </div>
</template>

<style scoped>
.supervise-toggle-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}
.compact .toggle-row {
  gap: 0.45rem;
}
.toggle-copy {
  min-width: 0;
}
.toggle-label {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  margin: 0;
  font-size: 0.875rem;
  font-weight: 600;
  color: var(--app-text);
  cursor: pointer;
}
.compact .toggle-label {
  font-size: 0.8125rem;
  font-weight: 500;
}
.toggle-label svg {
  width: 0.95rem;
  height: 0.95rem;
  color: var(--app-accent);
  flex: none;
}
.toggle-desc {
  margin: 0.15rem 0 0;
  font-size: 0.78rem;
  color: var(--app-muted);
  line-height: 1.4;
}
.switch-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  flex: none;
  width: auto;
  margin: 0;
  padding: 0.25rem 0.55rem 0.25rem 0.3rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 700;
  letter-spacing: 0.03em;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}
.switch-btn.on {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.switch-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.switch-track {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 2rem;
  height: 1.15rem;
  border-radius: 999px;
  background: color-mix(in srgb, var(--app-muted) 35%, transparent);
  transition: background-color 0.15s ease;
}
.switch-btn.on .switch-track {
  background: var(--app-accent);
}
.switch-thumb {
  width: 0.85rem;
  height: 0.85rem;
  border-radius: 50%;
  background: #fff;
  transform: translateX(0.15rem);
  transition: transform 0.15s ease;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.2);
}
.switch-btn.on .switch-thumb {
  transform: translateX(1rem);
}
.switch-state {
  min-width: 1.65rem;
  text-align: center;
}
.auth-notice {
  margin: 0;
  padding: 0.45rem 0.65rem;
  border-radius: 0.5rem;
  border: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.78rem;
  line-height: 1.4;
}
</style>
