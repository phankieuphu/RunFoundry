<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  api,
  ApiError,
  errorMessage,
  type IntegrationStatus,
  type SignalGroup,
  type SignalStatus,
  type SignalTestResult,
} from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

const integrations = ref<IntegrationStatus[]>([])
const loading = ref(true)
const error = ref('')

// Signal integration state (isolated from general integration loading).
const signalStatus = ref<SignalStatus | null>(null)
const signalGroups = ref<SignalGroup[]>([])
const selectedGroupId = ref('')
const loadingStatus = ref(true)
const loadingGroups = ref(false)
const sendingTest = ref(false)
const allowLiveSend = ref(false)
const testResult = ref<SignalTestResult | null>(null)
const signalError = ref('')
const groupsError = ref('')
const sendError = ref('')
const sendOutcomeUnknown = ref(false)
const sendErrorUnavailable = ref(false)

const otherIntegrations = computed(() => integrations.value.filter((item) => item.id !== 'signal'))
const signalConnected = computed(() => Boolean(signalStatus.value?.configured && signalStatus.value?.reachable))
const canSendTest = computed(
  () =>
    signalConnected.value &&
    !loadingStatus.value &&
    !loadingGroups.value &&
    !sendingTest.value &&
    selectedGroupId.value !== '',
)

function isUnknownDeliveryError(err: unknown, message: string): boolean {
  if (err instanceof ApiError && err.status === 504) return true
  return /timed?\s*out|timeout|unconfirmed|unknown|duplicate|ambiguous/i.test(message)
}

function formatTimestamp(ms: number): string {
  try {
    return new Date(ms).toLocaleString()
  } catch {
    return String(ms)
  }
}

async function refreshIntegrations() {
  loading.value = true
  try {
    integrations.value = await api.integrations()
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

async function loadSignalGroups() {
  if (!signalConnected.value) return
  loadingGroups.value = true
  groupsError.value = ''
  try {
    const groups = await api.signalGroups()
    signalGroups.value = groups
    if (selectedGroupId.value && !groups.some((g) => g.id === selectedGroupId.value)) {
      selectedGroupId.value = ''
      allowLiveSend.value = false
    }
  } catch (e) {
    groupsError.value = errorMessage(e)
  } finally {
    loadingGroups.value = false
  }
}

async function refreshSignal() {
  loadingStatus.value = true
  signalError.value = ''
  groupsError.value = ''
  try {
    const status = await api.signalStatus()
    signalStatus.value = status
    if (!status.liveWritesEnabled) {
      allowLiveSend.value = false
    }
    if (status.configured && status.reachable) {
      await loadSignalGroups()
    } else {
      signalGroups.value = []
      selectedGroupId.value = ''
      allowLiveSend.value = false
      testResult.value = null
      sendError.value = ''
      sendOutcomeUnknown.value = false
      sendErrorUnavailable.value = false
    }
  } catch (e) {
    signalError.value = errorMessage(e)
    signalStatus.value = null
    signalGroups.value = []
    selectedGroupId.value = ''
    allowLiveSend.value = false
  } finally {
    loadingStatus.value = false
  }
}

async function refreshAll() {
  await Promise.allSettled([refreshIntegrations(), refreshSignal()])
}

async function sendTestMessage() {
  if (!canSendTest.value) return
  sendingTest.value = true
  testResult.value = null
  sendError.value = ''
  sendOutcomeUnknown.value = false
  sendErrorUnavailable.value = false
  try {
    const allowWrites = Boolean(allowLiveSend.value && signalStatus.value?.liveWritesEnabled)
    testResult.value = await api.signalTest({
      groupId: selectedGroupId.value,
      allowWrites,
    })
  } catch (e) {
    const msg = errorMessage(e)
    sendError.value = msg
    sendOutcomeUnknown.value = isUnknownDeliveryError(e, msg)
    sendErrorUnavailable.value = !sendOutcomeUnknown.value && e instanceof ApiError && e.status === 503
  } finally {
    sendingTest.value = false
  }
}

// Reset stale live-send confirmation and previous results when switching destinations.
watch(selectedGroupId, () => {
  allowLiveSend.value = false
  testResult.value = null
  sendError.value = ''
  sendOutcomeUnknown.value = false
  sendErrorUnavailable.value = false
})

onMounted(refreshAll)
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Integrations</span>
  </Teleport>

  <div class="page rf-page" data-testid="integrations-page">
    <header class="rf-head">
      <div>
        <h1>Integrations</h1>
        <p class="rf-sub">External services connected to RunFoundry workflow steps.</p>
      </div>
      <button type="button" class="btn-secondary" :disabled="loading || loadingStatus" @click="refreshAll">
        Refresh
      </button>
    </header>

    <div v-if="error" role="alert" class="rf-alert">{{ error }}</div>
    <p v-if="loading && otherIntegrations.length === 0 && !error" aria-busy="true" aria-live="polite" class="muted">
      Checking integrations…
    </p>

    <div class="int-grid">
      <article
        v-for="item in otherIntegrations"
        :key="item.id"
        :class="['int-card', { planned: !item.implemented }]"
      >
        <div class="card-top">
          <div class="card-title">
            <ProviderIcon :provider="item.id" size="md" />
            <div>
              <h2>{{ item.name }}</h2>
              <span class="kind-tag">{{ item.kind }}<template v-if="item.mode"> · {{ item.mode }} mode</template></span>
            </div>
          </div>
          <span v-if="!item.implemented" class="status-pill planned">Planned</span>
          <span v-else-if="item.connected" class="status-pill ok">Connected</span>
          <span v-else class="status-pill warn">Not configured</span>
        </div>

        <p class="desc">{{ item.description }}</p>

        <footer class="card-foot">
          <span v-if="item.account" class="foot-ok">Signed in as <strong>{{ item.account }}</strong></span>
          <span v-else-if="item.error" class="foot-err">{{ item.error }}</span>
          <span v-else class="foot-ok">{{ item.implemented ? 'Ready when configured' : 'Planned for upcoming release' }}</span>
        </footer>
      </article>

      <!-- Signal (signal-cli) integration card -->
      <article class="int-card signal-card" data-testid="signal-integration-card">
        <div class="card-top">
          <div class="card-title">
            <ProviderIcon provider="signal" size="md" />
            <div>
              <h2>Signal (signal-cli)</h2>
              <span class="kind-tag">
                messaging
                <template v-if="signalConnected">
                  · {{ signalStatus?.liveWritesEnabled ? 'live writes enabled' : 'preview only' }}
                </template>
              </span>
            </div>
          </div>
          <span v-if="loadingStatus && !signalStatus" class="status-pill planned" data-testid="signal-status-pill">
            Checking…
          </span>
          <span v-else-if="signalError && !signalStatus" class="status-pill err" data-testid="signal-status-pill">
            Unavailable
          </span>
          <span v-else-if="signalConnected" class="status-pill ok" data-testid="signal-status-pill">
            Connected
          </span>
          <span v-else-if="signalStatus?.configured" class="status-pill err" data-testid="signal-status-pill">
            Unreachable
          </span>
          <span v-else class="status-pill warn" data-testid="signal-status-pill">
            Not configured
          </span>
        </div>

        <p class="desc">Send workflow notifications through an externally managed signal-cli daemon.</p>

        <div class="signal-body">
          <!-- Loading status -->
          <p
            v-if="loadingStatus && !signalStatus"
            aria-busy="true"
            aria-live="polite"
            class="signal-note"
            data-testid="signal-status-loading"
          >
            Checking Signal daemon status…
          </p>

          <!-- Status check error -->
          <div v-else-if="signalError && !signalStatus" class="signal-section">
            <div role="alert" class="signal-alert" data-testid="signal-status-error">
              {{ signalError }}
            </div>
            <div class="signal-actions">
              <button
                type="button"
                class="btn-secondary"
                :disabled="loadingStatus"
                data-testid="signal-retry-status"
                @click="refreshSignal"
              >
                Retry
              </button>
            </div>
          </div>

          <!-- Unconfigured -->
          <div v-else-if="signalStatus && !signalStatus.configured" class="signal-section" data-testid="signal-unconfigured">
            <div class="setup-block">
              <span class="setup-label">Daemon setup</span>
              <code class="setup-cmd">signal-cli -a +NUMBER daemon --http=127.0.0.1:8080</code>
            </div>
            <div class="setup-block">
              <span class="setup-label">Environment variables</span>
              <code class="setup-cmd">SIGNAL_CLI_URL=http://127.0.0.1:8080</code>
              <code class="setup-cmd">SIGNAL_CLI_ACCOUNT=+15551234567</code>
            </div>
            <div class="signal-actions">
              <button
                type="button"
                class="btn-secondary"
                :disabled="loadingStatus"
                data-testid="signal-refresh"
                @click="refreshSignal"
              >
                Refresh
              </button>
            </div>
          </div>

          <!-- Configured but unreachable -->
          <div
            v-else-if="signalStatus && signalStatus.configured && !signalStatus.reachable"
            class="signal-section"
            data-testid="signal-unreachable"
          >
            <div role="alert" class="signal-alert">
              Could not reach the configured signal-cli daemon. Verify that it is running and reachable at
              <code>SIGNAL_CLI_URL</code>.
            </div>
            <div class="setup-block">
              <span class="setup-label">Daemon setup</span>
              <code class="setup-cmd">signal-cli -a +NUMBER daemon --http=127.0.0.1:8080</code>
            </div>
            <div class="signal-actions">
              <button
                type="button"
                class="btn-secondary"
                :disabled="loadingStatus"
                data-testid="signal-retry-connection"
                @click="refreshSignal"
              >
                Retry
              </button>
            </div>
          </div>

          <!-- Connected -->
          <div v-else-if="signalConnected" class="signal-section" data-testid="signal-connected">
            <div class="setup-block">
              <span class="setup-label">Daemon setup</span>
              <code class="setup-cmd">signal-cli -a +NUMBER daemon --http=127.0.0.1:8080</code>
            </div>

            <div class="signal-field">
              <label for="signal-test-group">Signal group</label>

              <p
                v-if="loadingGroups"
                aria-busy="true"
                aria-live="polite"
                class="signal-note"
                data-testid="signal-groups-loading"
              >
                Loading eligible Signal groups…
              </p>

              <div v-else-if="groupsError" class="signal-inline-error">
                <div role="alert" class="signal-alert" data-testid="signal-groups-error">
                  Could not load Signal groups: {{ groupsError }}
                </div>
                <button
                  type="button"
                  class="btn-secondary"
                  :disabled="loadingGroups"
                  data-testid="signal-retry-groups"
                  @click="loadSignalGroups"
                >
                  Retry groups
                </button>
              </div>

              <p
                v-else-if="signalGroups.length === 0"
                aria-live="polite"
                class="signal-note"
                data-testid="signal-groups-empty"
              >
                No eligible Signal groups found. Join or unblock a group on the configured account, then refresh.
              </p>

              <select
                v-else
                id="signal-test-group"
                v-model="selectedGroupId"
                :disabled="sendingTest || loadingGroups || loadingStatus"
                data-testid="signal-group-select"
              >
                <option value="">Select a Signal group</option>
                <option v-for="group in signalGroups" :key="group.id" :value="group.id">
                  {{ group.name }}
                </option>
              </select>
            </div>

            <div class="signal-confirm">
              <label class="checkbox-label" for="signal-allow-live-send">
                <input
                  id="signal-allow-live-send"
                  v-model="allowLiveSend"
                  type="checkbox"
                  :disabled="!signalStatus?.liveWritesEnabled || sendingTest || loadingGroups || loadingStatus"
                  :aria-describedby="!signalStatus?.liveWritesEnabled ? 'signal-live-disabled-hint' : 'signal-mode-hint'"
                  data-testid="signal-allow-live"
                />
                <span>Allow live test message</span>
              </label>
              <small
                v-if="!signalStatus?.liveWritesEnabled"
                id="signal-live-disabled-hint"
                class="signal-hint"
                data-testid="signal-live-disabled-hint"
              >
                Live writes are disabled by the server. Test messages run as previews only.
              </small>
            </div>

            <div class="signal-actions">
              <button
                type="button"
                class="btn-primary"
                :disabled="!canSendTest"
                :aria-busy="sendingTest"
                data-testid="signal-send-test"
                @click="sendTestMessage"
              >
                {{ sendingTest ? 'Sending…' : 'Send test message' }}
              </button>
              <button
                type="button"
                class="btn-secondary"
                :disabled="loadingStatus || loadingGroups || sendingTest"
                data-testid="signal-refresh"
                @click="refreshSignal"
              >
                Refresh
              </button>
            </div>

            <div aria-live="polite" class="signal-feedback">
              <p v-if="sendingTest" class="signal-note" data-testid="signal-sending">
                Sending test message…
              </p>

              <div v-else-if="testResult && testResult.dryRun" class="signal-result preview" data-testid="signal-test-preview">
                <strong>Preview succeeded.</strong> No message was sent.
              </div>

              <div v-else-if="testResult && !testResult.dryRun" class="signal-result live" data-testid="signal-test-live">
                <strong>Test message accepted by daemon.</strong>
                <span v-if="testResult.timestamp"> Timestamp: {{ formatTimestamp(testResult.timestamp) }}.</span>
                <span> Daemon acceptance does not guarantee receipt by every group member.</span>
              </div>

              <p
                v-else-if="!sendError"
                id="signal-mode-hint"
                :class="['signal-note', { warn: allowLiveSend && signalStatus?.liveWritesEnabled }]"
                data-testid="signal-mode-hint"
              >
                {{
                  allowLiveSend && signalStatus?.liveWritesEnabled
                    ? 'Live send enabled. A predefined test message will be submitted to the Signal daemon for the selected group.'
                    : 'Preview only. No message will be sent.'
                }}
              </p>
            </div>

            <div
              v-if="sendError && sendOutcomeUnknown"
              role="alert"
              class="signal-alert warn"
              data-testid="signal-unknown-outcome"
            >
              <strong>Delivery outcome unknown.</strong> {{ sendError }} Repeating this request may send a duplicate
              message.
            </div>
            <div v-else-if="sendError" role="alert" class="signal-alert" data-testid="signal-send-error">
              <strong>{{ sendErrorUnavailable ? 'Signal unavailable.' : 'Delivery failed.' }}</strong> {{ sendError }}
            </div>
          </div>
        </div>

        <footer class="card-foot">
          <span v-if="signalStatus?.account" class="foot-ok" data-testid="signal-account">
            Account <strong>{{ signalStatus.account }}</strong>
          </span>
          <span v-else-if="signalConnected" class="foot-ok">Using default daemon account</span>
          <span v-else class="foot-ok">External daemon · configure via <code>SIGNAL_CLI_URL</code></span>
        </footer>
      </article>
    </div>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.rf-page {
  max-width: 58rem;
}
.rf-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 1rem;
  margin-bottom: 1.25rem;
}
.rf-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.rf-sub {
  margin: 0.25rem 0 0;
  color: var(--app-muted);
  font-size: 0.875rem;
}
.btn-primary,
.btn-secondary {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.85rem;
  border-radius: 0.5rem;
  font-size: 0.82rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover:not(:disabled) {
  opacity: 0.9;
}
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary:hover:not(:disabled) {
  background: var(--app-surface);
}
.int-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.9rem;
}
@media (max-width: 720px) {
  .int-grid {
    grid-template-columns: 1fr;
  }
}
.int-card {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  margin: 0;
  padding: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: none;
}
.int-card.planned {
  opacity: 0.78;
}
.card-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.5rem;
}
.card-title {
  display: flex;
  align-items: center;
  gap: 0.65rem;
}
.card-title h2 {
  margin: 0;
  font-size: 0.96rem;
  font-weight: 600;
}
.kind-tag {
  font-size: 0.72rem;
  color: var(--app-muted);
}
.status-pill {
  flex: none;
  padding: 0.14rem 0.55rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 600;
}
.status-pill.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.status-pill.warn {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.status-pill.err {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.status-pill.planned {
  background: var(--app-surface);
  color: var(--app-muted);
}
.desc {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
  line-height: 1.5;
}
.signal-body {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.signal-section {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.setup-block {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.setup-label {
  font-size: 0.74rem;
  font-weight: 600;
  color: var(--app-muted);
}
.setup-cmd {
  display: block;
  padding: 0.35rem 0.55rem;
  border-radius: 0.45rem;
  background: var(--app-code-bg);
  border: 1px solid var(--app-border);
  font-size: 0.75rem;
  overflow-x: auto;
  white-space: nowrap;
}
.signal-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.signal-field label {
  margin: 0;
  font-size: 0.82rem;
  font-weight: 500;
  color: var(--app-text);
}
.signal-field select {
  margin: 0;
  width: 100%;
  max-width: 100%;
  padding: 0.4rem 0.6rem;
  font-size: 0.84rem;
  height: auto;
}
.signal-inline-error {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.45rem;
}
.signal-confirm {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}
.checkbox-label {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-text);
  cursor: pointer;
}
.checkbox-label input[type='checkbox'] {
  margin: 0;
  width: 1rem;
  height: 1rem;
  flex: none;
}
.signal-hint {
  font-size: 0.74rem;
  color: var(--app-muted);
}
.signal-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}
.signal-feedback {
  min-height: 1.25rem;
}
.signal-note {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.signal-note.warn {
  color: var(--app-warning);
}
.signal-result {
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  font-size: 0.79rem;
  line-height: 1.45;
}
.signal-result.preview {
  background: var(--app-info-bg);
  color: var(--app-info);
}
.signal-result.live {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.signal-alert {
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.79rem;
  line-height: 1.45;
}
.signal-alert.warn {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.card-foot {
  margin: auto 0 0;
  padding: 0.6rem 0 0;
  border-top: 1px solid var(--app-border);
  background: transparent;
  font-size: 0.76rem;
}
.foot-ok {
  color: var(--app-muted);
}
.foot-err {
  color: var(--app-danger);
}
.rf-alert {
  margin-bottom: 1rem;
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
</style>
