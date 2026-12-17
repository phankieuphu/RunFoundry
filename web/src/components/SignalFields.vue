<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  api,
  asksForSignalGroup,
  errorMessage,
  isSignalStep,
  SIGNAL_ACTIONS,
  writesToSignal,
  type SignalGroup,
  type SignalStatus,
  type Step,
} from '@/api/client'

// The run-form fields of a workflow with Signal steps: connection status,
// step-specific group selectors for steps that resolve their group at run start,
// and an explicit write confirmation before any live Signal message is sent.
const props = defineProps<{ steps: Step[]; disabled?: boolean }>()
const selectedGroups = defineModel<Record<string, string>>('groups', { required: true })
const allowLiveSend = defineModel<boolean>('allowWrites', { default: false })

const signalSteps = computed(() => props.steps.filter(isSignalStep))
const groupSteps = computed(() => signalSteps.value.filter(asksForSignalGroup))
const staticGroupSteps = computed(() =>
  signalSteps.value.filter((step) => !asksForSignalGroup(step) && !step.recipient?.trim() && Boolean(step.groupId?.trim())),
)
const directSteps = computed(() => signalSteps.value.filter((step) => Boolean(step.recipient?.trim())))

const signalStatus = ref<SignalStatus | null>(null)
const signalGroups = ref<SignalGroup[]>([])
const loadingStatus = ref(false)
const loadingGroups = ref(false)
const statusError = ref('')
const groupsError = ref('')
const statusLoaded = ref(false)
const groupsLoaded = ref(false)
const touchedSteps = ref<Record<string, boolean>>({})

const signalConnected = computed(() => Boolean(signalStatus.value?.configured && signalStatus.value?.reachable))
const canAllowLiveWrites = computed(() =>
  Boolean(signalConnected.value && signalStatus.value?.liveWritesEnabled),
)

const writes = computed(() =>
  signalSteps.value.filter(writesToSignal).map((step) => {
    const actionLabel = (SIGNAL_ACTIONS.find((a) => a.id === step.action)?.label ?? String(step.action ?? 'send message')).toLowerCase()
    let target = 'its configured destination'
    if (step.recipient?.trim()) {
      target = 'a direct Signal recipient'
    } else if (asksForSignalGroup(step)) {
      const chosenId = selectedGroups.value[step.id]
      const matched = chosenId ? signalGroups.value.find((g) => g.id === chosenId) : undefined
      target = matched ? `group "${matched.name}"` : chosenId ? 'the selected Signal group' : 'a Signal group (choose one above)'
    } else if (step.groupId?.trim()) {
      target = 'a configured Signal group'
    }
    return { id: step.id, action: actionLabel, target }
  }),
)

async function fetchGroups() {
  if (!signalConnected.value || groupSteps.value.length === 0) return
  loadingGroups.value = true
  groupsError.value = ''
  try {
    const groups = await api.signalGroups()
    signalGroups.value = groups
    groupsLoaded.value = true
    // Drop any stale selection that is no longer eligible.
    const next: Record<string, string> = {}
    let changed = false
    for (const [stepId, groupId] of Object.entries(selectedGroups.value)) {
      if (groups.some((g) => g.id === groupId)) {
        next[stepId] = groupId
      } else {
        changed = true
      }
    }
    if (changed) {
      selectedGroups.value = next
      allowLiveSend.value = false
    }
  } catch (e) {
    groupsError.value = errorMessage(e)
  } finally {
    loadingGroups.value = false
  }
}

async function loadSignal() {
  if (signalSteps.value.length === 0) return
  loadingStatus.value = true
  statusError.value = ''
  groupsError.value = ''
  try {
    const status = await api.signalStatus()
    signalStatus.value = status
    statusLoaded.value = true
    if (!status.configured || !status.reachable || !status.liveWritesEnabled) {
      allowLiveSend.value = false
    }
    if (status.configured && status.reachable && groupSteps.value.length > 0) {
      await fetchGroups()
    } else if (!status.configured || !status.reachable) {
      signalGroups.value = []
    }
  } catch (e) {
    statusError.value = errorMessage(e)
    signalStatus.value = null
    allowLiveSend.value = false
  } finally {
    loadingStatus.value = false
  }
}

// Load status once when Signal steps are present.
watch(
  () => signalSteps.value.length > 0,
  async (hasSignal) => {
    if (!hasSignal || statusLoaded.value || loadingStatus.value || statusError.value) return
    await loadSignal()
  },
  { immediate: true },
)

// If group-selecting steps appear after status was already fetched, fetch eligible groups once.
watch(
  () => groupSteps.value.length > 0 && signalConnected.value,
  async (shouldLoadGroups) => {
    if (!shouldLoadGroups || groupsLoaded.value || loadingGroups.value || groupsError.value) return
    await fetchGroups()
  },
)

function selectGroup(stepId: string, groupId: string) {
  touchedSteps.value = { ...touchedSteps.value, [stepId]: true }
  const next = { ...selectedGroups.value }
  if (groupId) {
    // Preserve exact opaque base64 group ID without decoding or trimming.
    next[stepId] = groupId
  } else {
    delete next[stepId]
  }
  selectedGroups.value = next
  // Reset stale live-write confirmation whenever a destination changes.
  allowLiveSend.value = false
}

function markTouched(stepId: string) {
  touchedSteps.value = { ...touchedSteps.value, [stepId]: true }
}

function isMissingRequired(stepId: string): boolean {
  return Boolean(touchedSteps.value[stepId] && !selectedGroups.value[stepId])
}
</script>

<template>
  <div v-if="signalSteps.length" class="signal-fields" data-testid="signal-fields">
    <!-- Connection status -->
    <p
      v-if="loadingStatus && !signalStatus"
      aria-busy="true"
      aria-live="polite"
      class="signal-status"
      data-testid="signal-status-loading"
    >
      Checking Signal daemon…
    </p>

    <div v-else-if="statusError" class="signal-error-row" role="alert" data-testid="signal-unavailable">
      <span>Signal status unavailable: {{ statusError }}</span>
      <button type="button" class="retry-btn" :disabled="loadingStatus || disabled" @click="loadSignal">Retry</button>
    </div>

    <div
      v-else-if="signalStatus && !signalStatus.configured"
      class="signal-error-row"
      role="alert"
      data-testid="signal-unconfigured"
    >
      <span>Signal is not configured. Set <code>SIGNAL_CLI_URL</code> and start the external signal-cli daemon.</span>
      <button type="button" class="retry-btn" :disabled="loadingStatus || disabled" @click="loadSignal">Refresh</button>
    </div>

    <div
      v-else-if="signalStatus && !signalStatus.reachable"
      class="signal-error-row"
      role="alert"
      data-testid="signal-unreachable"
    >
      <span>Configured Signal daemon is unreachable. Check that signal-cli is running.</span>
      <button type="button" class="retry-btn" :disabled="loadingStatus || disabled" @click="loadSignal">Retry</button>
    </div>

    <p v-else-if="signalConnected" class="signal-status" data-testid="signal-account">
      Signal steps use the configured signal-cli daemon<template v-if="signalStatus?.account">
        (<strong>{{ signalStatus.account }}</strong>)</template
      >.
    </p>

    <!-- Runtime group selectors (only for steps requiring runtime group selection) -->
    <template v-if="groupSteps.length">
      <p
        v-if="loadingGroups"
        aria-busy="true"
        aria-live="polite"
        class="signal-status"
        data-testid="signal-groups-loading"
      >
        Loading eligible Signal groups…
      </p>

      <div v-else-if="groupsError" class="signal-error-row" role="alert" data-testid="signal-groups-error">
        <span>Could not load Signal groups: {{ groupsError }}</span>
        <button type="button" class="retry-btn" :disabled="loadingGroups || disabled" @click="fetchGroups">
          Retry
        </button>
      </div>

      <p
        v-else-if="signalConnected && signalGroups.length === 0"
        aria-live="polite"
        class="hint"
        data-testid="signal-groups-empty"
      >
        No eligible Signal groups are available for this account. Join or unblock a group in Signal, then retry.
      </p>

      <div v-for="step in groupSteps" :key="step.id" class="signal-field">
        <label :for="`signal-group-${step.id}`">
          Signal group for step <code>{{ step.id }}</code>
          <span class="required-mark" aria-hidden="true">*</span>
        </label>
        <select
          :id="`signal-group-${step.id}`"
          :value="selectedGroups[step.id] ?? ''"
          required
          :disabled="disabled || loadingStatus || loadingGroups || !signalConnected || signalGroups.length === 0"
          :aria-invalid="isMissingRequired(step.id) ? true : undefined"
          :aria-describedby="isMissingRequired(step.id) ? `signal-group-error-${step.id}` : undefined"
          :data-testid="`signal-group-${step.id}`"
          @change="selectGroup(step.id, ($event.target as HTMLSelectElement).value)"
          @blur="markTouched(step.id)"
        >
          <option value="">Select a Signal group</option>
          <option v-for="group in signalGroups" :key="group.id" :value="group.id">
            {{ group.name }}
          </option>
        </select>
        <p
          v-if="isMissingRequired(step.id)"
          :id="`signal-group-error-${step.id}`"
          role="alert"
          class="field-validation"
          :data-testid="`signal-group-error-${step.id}`"
        >
          Select a Signal group for step {{ step.id }} to start this run.
        </p>
      </div>
    </template>

    <!-- Non-interactive summaries for static group or direct-recipient steps -->
    <p v-for="step in staticGroupSteps" :key="step.id" class="hint" :data-testid="`signal-static-${step.id}`">
      Step <code>{{ step.id }}</code> sends to a configured Signal group.
    </p>
    <p v-for="step in directSteps" :key="step.id" class="hint" :data-testid="`signal-direct-${step.id}`">
      Step <code>{{ step.id }}</code> sends to a configured direct Signal recipient.
    </p>

    <!-- Explicit write authorization confirmation -->
    <div v-if="writes.length" class="write-notice" role="note" data-testid="signal-write-notice">
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M12 9v4M12 17h.01" />
        <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" />
      </svg>
      <div class="write-notice-body">
        <strong>Signal notifications run in preview mode unless confirmed below.</strong>
        <ul>
          <li v-for="write in writes" :key="write.id">
            Step <code>{{ write.id }}</code> will {{ write.action }} to {{ write.target }}
          </li>
        </ul>
        <label class="confirm-checkbox" for="signal-allow-writes">
          <input
            id="signal-allow-writes"
            v-model="allowLiveSend"
            type="checkbox"
            :disabled="disabled || !canAllowLiveWrites"
            aria-describedby="signal-write-mode-hint"
            data-testid="signal-allow-writes"
          />
          <span>Allow live Signal notifications for this run</span>
        </label>
        <p id="signal-write-mode-hint" aria-live="polite" class="confirm-hint" data-testid="signal-write-mode-hint">
          <template v-if="signalStatus && !signalStatus.liveWritesEnabled">
            Live writes are disabled by the server. Signal steps will run as previews and send no messages.
          </template>
          <template v-else-if="allowLiveSend">
            Live delivery enabled. Signal steps will submit notifications through signal-cli.
          </template>
          <template v-else>
            Preview only. Leave unchecked to simulate Signal steps without sending messages.
          </template>
        </p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.signal-fields {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.signal-status {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
}
.signal-error-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg, rgba(220, 38, 38, 0.08));
  color: var(--app-danger);
  font-size: 0.82rem;
}
.retry-btn {
  width: auto;
  margin: 0;
  padding: 0.25rem 0.6rem;
  border: 1px solid currentColor;
  border-radius: 0.4rem;
  background: transparent;
  color: inherit;
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.retry-btn:hover:not(:disabled) {
  background: color-mix(in srgb, currentColor 10%, transparent);
}
.retry-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.signal-field label {
  display: block;
  margin-bottom: 0.3rem;
  font-size: 0.86rem;
  font-weight: 500;
}
.required-mark {
  margin-left: 0.2rem;
  color: var(--app-danger);
}
.signal-field select {
  margin: 0;
  width: 100%;
  max-width: 24rem;
  padding: 0.4rem 0.6rem;
  font-size: 0.88rem;
  height: auto;
}
.field-validation {
  margin: 0.3rem 0 0;
  font-size: 0.78rem;
  color: var(--app-danger);
}
.hint {
  margin: 0;
  font-size: 0.78rem;
  font-weight: 400;
  color: var(--app-muted);
}
.write-notice {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 13px;
}
.write-notice svg {
  width: 18px;
  height: 18px;
  flex: none;
  margin-top: 1px;
}
.write-notice-body {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
  min-width: 0;
}
.write-notice ul {
  margin: 2px 0 0;
  padding-left: 18px;
}
.write-notice li {
  margin: 0;
  list-style: disc;
}
.write-notice code {
  font-size: 12px;
}
.confirm-checkbox {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  margin: 0.25rem 0 0;
  font-size: 0.82rem;
  font-weight: 500;
  color: var(--app-text);
  cursor: pointer;
}
.confirm-checkbox input[type='checkbox'] {
  margin: 0;
  width: 1rem;
  height: 1rem;
  flex: none;
}
.confirm-hint {
  margin: 0;
  font-size: 0.76rem;
  color: var(--app-muted);
}
</style>
