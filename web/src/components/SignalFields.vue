<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  api,
  asksForSignalGroup,
  errorMessage,
  isSignalStep,
  writesToSignal,
  type SignalGroup,
  type SignalStatus,
  type Step,
} from '@/api/client'

// The run-form fields of a workflow with Signal steps: connection status,
// step-specific group selectors for steps that resolve their group at run start.
// Live sends are allowed automatically whenever the server runs live.
const props = defineProps<{ steps: Step[]; disabled?: boolean }>()
const selectedGroups = defineModel<Record<string, string>>('groups', { required: true })
const allowLiveSend = defineModel<boolean>('allowWrites', { default: false })

const signalSteps = computed(() => props.steps.filter(isSignalStep))
const groupSteps = computed(() => signalSteps.value.filter(asksForSignalGroup))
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

// Steps that would send a Signal message.
const writes = computed(() => signalSteps.value.filter(writesToSignal))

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
    if (changed) selectedGroups.value = next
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

// Allow live sends automatically whenever the server allows them.
watch(
  () => canAllowLiveWrites.value && writes.value.length > 0 && !allowLiveSend.value,
  (apply) => {
    if (apply) allowLiveSend.value = true
  },
  { immediate: true },
)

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

    <p
      v-if="writes.length && signalStatus && !signalStatus.liveWritesEnabled"
      class="hint"
      data-testid="signal-preview-only"
    >
      The server is not running live, so Signal steps only preview and send nothing.
    </p>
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
</style>
