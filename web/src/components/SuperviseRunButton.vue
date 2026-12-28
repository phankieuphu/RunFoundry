<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { SIGN_IN_HINT, type SuperviseRunPolicyOptions, type Supervision } from '@/api/client'
import { usePermissions } from '@/composables/usePermissions'
import { useSupervision } from '@/composables/useSupervision'

const props = withDefaults(
  defineProps<{
    runId: string
    /** Optional supervision payload already available from the Run snapshot. */
    supervision?: Supervision | null
    /** Optional policy context (e.g. from a supervised chat) for policy-aware activation. */
    policy?: SuperviseRunPolicyOptions | null
    /** Fetch GET /api/runs/{id}/supervision automatically when no payload is provided. */
    autoLoad?: boolean
    /** Hide button instead of rendering a disabled button with explanation when ineligible. */
    hideWhenIneligible?: boolean
  }>(),
  {
    supervision: null,
    policy: null,
    autoLoad: true,
    hideWhenIneligible: false,
  },
)

const emit = defineEmits<{
  updated: [supervision: Supervision]
}>()

const { getState, applySupervision, loadSupervision, activateSupervision, retrySupervision, formatSupervisionReason } =
  useSupervision()
const { isMultiUser, canActivateSupervision } = usePermissions()

const buttonEl = ref<HTMLButtonElement>()
const reasonId = computed(() => `supervise-reason-${props.runId}`)
let abortController: AbortController | null = null

function cancelPendingLoad() {
  if (abortController) {
    abortController.abort()
    abortController = null
  }
}

watch(
  () => props.supervision,
  (next) => {
    if (next) applySupervision(next)
  },
  { immediate: true },
)

watch(
  () => props.runId,
  (id) => {
    cancelPendingLoad()
    if (!id) return
    if (props.supervision && props.supervision.runId === id) {
      applySupervision(props.supervision)
      return
    }
    if (props.autoLoad) {
      abortController = new AbortController()
      void loadSupervision(id, abortController.signal)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  cancelPendingLoad()
})

const state = computed(() => getState(props.runId))

const isStarting = computed(() => state.value.pending || state.value.status === 'starting')
const isActive = computed(() => state.value.status === 'active')
const isWaiting = computed(() => state.value.status === 'waiting_for_user')
const isCompleted = computed(() => state.value.status === 'completed')
const isFailed = computed(() => state.value.status === 'failed')
const isEligible = computed(() => state.value.status === 'inactive' && state.value.eligible && !state.value.pending)
const isIneligible = computed(
  () => state.value.loaded && state.value.status === 'inactive' && !state.value.eligible && !state.value.pending,
)
const lacksActivationPermission = computed(
  () =>
    isMultiUser.value &&
    !canActivateSupervision.value &&
    (state.value.status === 'inactive' || state.value.status === 'failed'),
)
const isHidden = computed(
  () =>
    lacksActivationPermission.value ||
    (props.hideWhenIneligible && isIneligible.value && !state.value.error),
)

const ineligibleExplanation = computed(() => {
  if (state.value.unauthorized) return SIGN_IN_HINT
  if (state.value.reason) return formatSupervisionReason(state.value.reason)
  return 'This run is not eligible for supervision.'
})

const buttonLabel = computed(() => {
  if (isStarting.value) return 'Starting supervision…'
  if (isActive.value) return 'Supervision active'
  if (isWaiting.value) return 'Waiting for your input'
  if (isCompleted.value) return 'Supervision completed'
  if (isFailed.value) return 'Retry supervision'
  if (props.policy && (props.policy.chatId || props.policy.config)) {
    return 'Supervise Run with policy'
  }
  return 'Supervise Run'
})

const buttonDisabled = computed(() => {
  if (state.value.pending || isStarting.value) return true
  if (state.value.unauthorized) return true
  if (isActive.value || isWaiting.value || isCompleted.value) return true
  if (isFailed.value) return false
  return !isEligible.value
})

const liveAnnouncement = computed(() => {
  if (isStarting.value) return 'Starting supervision…'
  if (isActive.value) return 'Supervision active.'
  if (isWaiting.value) return 'Supervision is waiting for your input.'
  if (isCompleted.value) return 'Supervision completed.'
  return ''
})

async function onClick() {
  if (buttonDisabled.value) return
  const hadFocus = document.activeElement === buttonEl.value
  const result = isFailed.value
    ? await retrySupervision(props.runId)
    : props.policy
      ? await activateSupervision(props.runId, props.policy)
      : await activateSupervision(props.runId)
  if (result) {
    emit('updated', result)
  }
  await nextTick()
  if (hadFocus && buttonEl.value && !buttonEl.value.disabled) {
    buttonEl.value.focus()
  }
}
</script>

<template>
  <div v-if="!isHidden" class="supervise-control" data-testid="supervise-run-control">
    <div class="control-row">
      <button
        ref="buttonEl"
        type="button"
        :class="[
          'supervise-btn',
          {
            active: isActive,
            waiting: isWaiting,
            completed: isCompleted,
            failed: isFailed,
          },
        ]"
        :disabled="buttonDisabled"
        :aria-busy="isStarting ? 'true' : undefined"
        :aria-describedby="isIneligible || state.unauthorized ? reasonId : undefined"
        :title="isIneligible ? ineligibleExplanation : undefined"
        :data-supervision-status="isStarting ? 'starting' : state.status"
        data-testid="supervise-run-button"
        @click="onClick"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
          <path v-if="isActive || isCompleted" d="m9 12 2 2 4-4" />
          <path v-else-if="isWaiting" d="M12 8v4M12 16h.01" />
        </svg>
        <span>{{ buttonLabel }}</span>
      </button>

      <span class="sr-only" aria-live="polite" data-testid="supervise-run-live">{{ liveAnnouncement }}</span>
    </div>

    <p
      v-if="(isIneligible || state.unauthorized) && !state.error"
      :id="reasonId"
      class="supervise-reason"
      data-testid="supervise-run-reason"
    >
      {{ ineligibleExplanation }}
    </p>

    <p
      v-if="state.error"
      role="alert"
      class="supervise-error"
      data-testid="supervise-run-error"
    >
      {{ state.error }}
    </p>
  </div>
</template>

<style scoped>
.supervise-control {
  display: inline-flex;
  flex-direction: column;
  gap: 0.35rem;
  max-width: 100%;
}
.control-row {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
}
.supervise-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.42rem 0.85rem;
  border: 1px solid color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
  border-radius: 0.5rem;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.82rem;
  font-weight: 600;
  line-height: 1.3;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}
.supervise-btn svg {
  width: 0.95rem;
  height: 0.95rem;
  flex: none;
}
.supervise-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--app-accent) 18%, transparent);
}
.supervise-btn:disabled {
  opacity: 0.65;
  cursor: not-allowed;
}
.supervise-btn.active {
  border-color: color-mix(in srgb, var(--app-success) 45%, var(--app-border));
  background: var(--app-success-bg);
  color: var(--app-success);
  opacity: 0.95;
}
.supervise-btn.waiting {
  border-color: color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
  opacity: 0.95;
}
.supervise-btn.completed {
  border-color: var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
}
.supervise-btn.failed {
  border-color: color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.supervise-reason {
  margin: 0;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.supervise-error {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-danger);
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
