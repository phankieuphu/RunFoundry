<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { formatActorLabel, formatAuthError } from '@/api/auth'
import { api } from '@/api/client'
import type { SecurityAuditEvent, SecurityAuditOutcome } from '@/api/securityAudit'
import AuditEventDetails from '@/components/identity/AuditEventDetails.vue'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import RoleBadge from '@/components/identity/RoleBadge.vue'
import { usePermissions } from '@/composables/usePermissions'

const route = useRoute()
const { canReadSecurityAudit, role: currentRole } = usePermissions()

const events = ref<SecurityAuditEvent[]>([])
const nextCursor = ref<string | null>(null)
const selectedEvent = ref<SecurityAuditEvent | null>(null)
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')

// Filters
const actorId = ref('')
const action = ref('')
const resourceType = ref('')
const outcome = ref<SecurityAuditOutcome | ''>('')
const fromDate = ref('')
const toDate = ref('')

const RESOURCE_TYPES = [
  { value: '', label: 'All resources' },
  { value: 'auth', label: 'Authentication' },
  { value: 'user', label: 'User account' },
  { value: 'session', label: 'Session' },
  { value: 'token', label: 'Personal API token' },
  { value: 'policy', label: 'Supervision policy' },
  { value: 'run', label: 'Workflow run' },
]

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

async function fetchEvents(options?: { cursor?: string; append?: boolean }) {
  if (!canReadSecurityAudit.value) return
  if (options?.append) loadingMore.value = true
  else loading.value = true
  error.value = ''

  try {
    const page = await api.securityAudit({
      actorId: actorId.value || undefined,
      action: action.value || undefined,
      resourceType: resourceType.value || undefined,
      outcome: outcome.value || undefined,
      from: fromDate.value ? new Date(fromDate.value).toISOString() : undefined,
      to: toDate.value ? new Date(toDate.value).toISOString() : undefined,
      limit: 50,
      cursor: options?.cursor,
    })
    if (options?.append) {
      const seen = new Set(events.value.map((e) => e.id))
      events.value = [...events.value, ...page.items.filter((e) => !seen.has(e.id))]
    } else {
      events.value = page.items
      selectedEvent.value = null
    }
    nextCursor.value = page.nextCursor
  } catch (e) {
    error.value = formatAuthError(e, 'Could not load security audit history.')
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}

function clearFilters() {
  actorId.value = ''
  action.value = ''
  resourceType.value = ''
  outcome.value = ''
  fromDate.value = ''
  toDate.value = ''
  void fetchEvents()
}

onMounted(() => {
  if (typeof route.query.actorId === 'string') actorId.value = route.query.actorId
  if (typeof route.query.resourceType === 'string') resourceType.value = route.query.resourceType
  if (typeof route.query.action === 'string') action.value = route.query.action
  void fetchEvents()
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Security audit</span>
  </Teleport>

  <div class="page audit-page" data-testid="security-audit-page">
    <header class="page-head">
      <div>
        <h1>Security audit</h1>
        <p class="subtitle">
          Append-only record of authentication, authorization decisions, and user administration events.
        </p>
      </div>
    </header>

    <PermissionNotice
      v-if="!canReadSecurityAudit"
      :role="currentRole"
      title="Administrator access required"
      message="Your current role does not allow inspecting administrative security audit records."
      required-role-hint="Contact an Administrator if you need an audit export."
      variant="warning"
      data-testid="audit-access-denied"
    />

    <template v-else>
      <form class="filter-panel" aria-label="Filter security audit events" @submit.prevent="fetchEvents()">
        <div class="filter-grid">
          <div class="filter-field">
            <label for="audit-actor">Actor</label>
            <input
              id="audit-actor"
              v-model="actorId"
              type="text"
              placeholder="e.g. user:… or system:scheduler"
              data-testid="audit-filter-actor"
            />
          </div>
          <div class="filter-field">
            <label for="audit-action">Action</label>
            <input
              id="audit-action"
              v-model="action"
              type="text"
              placeholder="e.g. users.role.update"
              data-testid="audit-filter-action"
            />
          </div>
          <div class="filter-field">
            <label for="audit-resource">Resource type</label>
            <select id="audit-resource" v-model="resourceType" data-testid="audit-filter-resource">
              <option v-for="opt in RESOURCE_TYPES" :key="opt.value" :value="opt.value">
                {{ opt.label }}
              </option>
            </select>
          </div>
          <div class="filter-field">
            <label for="audit-outcome">Outcome</label>
            <select id="audit-outcome" v-model="outcome" data-testid="audit-filter-outcome">
              <option value="">All outcomes</option>
              <option value="allowed">Allowed</option>
              <option value="denied">Denied</option>
              <option value="failed">Failed</option>
            </select>
          </div>
          <div class="filter-field">
            <label for="audit-from">From</label>
            <input id="audit-from" v-model="fromDate" type="datetime-local" data-testid="audit-filter-from" />
          </div>
          <div class="filter-field">
            <label for="audit-to">To</label>
            <input id="audit-to" v-model="toDate" type="datetime-local" data-testid="audit-filter-to" />
          </div>
        </div>
        <div class="filter-actions">
          <button type="button" class="btn-secondary" :disabled="loading" data-testid="audit-filter-reset" @click="clearFilters">
            Reset
          </button>
          <button type="submit" class="btn-primary" :disabled="loading" data-testid="audit-filter-apply">
            {{ loading ? 'Filtering…' : 'Apply filters' }}
          </button>
        </div>
      </form>

      <AuditEventDetails
        v-if="selectedEvent"
        :event="selectedEvent"
        class="details-panel"
        @close="selectedEvent = null"
      />

      <p v-if="loading && events.length === 0" aria-busy="true" class="state-card" data-testid="audit-loading">
        Loading security audit events…
      </p>

      <div v-else-if="error" role="alert" class="error-card" data-testid="audit-error">
        <span>{{ error }}</span>
        <button type="button" class="btn-secondary" @click="fetchEvents()">Retry</button>
      </div>

      <div v-else-if="events.length === 0" class="state-card" data-testid="audit-empty">
        <p>No security audit events match the selected filters.</p>
      </div>

      <div v-else class="table-card">
        <div class="table-scroll">
          <table class="audit-table" data-testid="audit-table">
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Actor</th>
                <th scope="col">Action</th>
                <th scope="col">Resource</th>
                <th scope="col">Outcome</th>
                <th scope="col" class="inspect-col">Details</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="ev in events"
                :key="ev.id"
                :class="{ selected: selectedEvent?.id === ev.id }"
                :data-testid="`audit-row-${ev.id}`"
              >
                <td class="time-cell">
                  <time :datetime="ev.createdAt">{{ formatTime(ev.createdAt) }}</time>
                </td>
                <td>
                  <div class="actor-cell">
                    <strong>{{ formatActorLabel(ev.actor) }}</strong>
                    <RoleBadge v-if="ev.actor.role" :role="ev.actor.role" compact />
                  </div>
                  <div v-if="ev.initiatedBy" class="initiated-sub">
                    Initiated by {{ formatActorLabel(ev.initiatedBy) }}
                  </div>
                </td>
                <td><code>{{ ev.action }}</code></td>
                <td>
                  <span class="resource-type">{{ ev.resourceType }}</span>
                  <code v-if="ev.resourceId" class="resource-id">{{ ev.resourceId }}</code>
                </td>
                <td>
                  <span :class="['outcome-pill', ev.outcome]">{{ ev.outcome }}</span>
                  <span v-if="ev.reasonCode" class="reason-sub">{{ ev.reasonCode }}</span>
                </td>
                <td class="inspect-col">
                  <button
                    type="button"
                    class="row-btn"
                    :aria-expanded="selectedEvent?.id === ev.id"
                    :data-testid="`audit-inspect-${ev.id}`"
                    @click="selectedEvent = selectedEvent?.id === ev.id ? null : ev"
                  >
                    {{ selectedEvent?.id === ev.id ? 'Hide' : 'Inspect' }}
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-if="nextCursor" class="pagination-row">
          <button
            type="button"
            class="btn-secondary"
            :disabled="loadingMore"
            :aria-busy="loadingMore"
            data-testid="audit-load-more"
            @click="fetchEvents({ cursor: nextCursor, append: true })"
          >
            {{ loadingMore ? 'Loading more…' : 'Load more events' }}
          </button>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.audit-page {
  max-width: 68rem;
}
.page-head {
  margin-bottom: 1.15rem;
}
.page-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.subtitle {
  margin: 0.3rem 0 0;
  font-size: 0.875rem;
  color: var(--app-muted);
}
.filter-panel {
  display: flex;
  flex-direction: column;
  gap: 0.8rem;
  padding: 1rem 1.1rem;
  margin-bottom: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
}
.filter-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: 0.65rem;
}
.filter-field {
  display: flex;
  flex-direction: column;
  gap: 0.22rem;
}
.filter-field label {
  margin: 0;
  font-size: 0.76rem;
  font-weight: 600;
  color: var(--app-muted);
}
.filter-field input,
.filter-field select {
  margin: 0;
  font-size: 0.83rem;
}
.filter-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
}
.details-panel {
  margin-bottom: 1rem;
}
.state-card,
.error-card {
  padding: 1.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  font-size: 0.86rem;
  color: var(--app-muted);
}
.state-card p {
  margin: 0;
}
.error-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.65rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.table-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
  overflow: hidden;
}
.table-scroll {
  overflow-x: auto;
}
.audit-table {
  width: 100%;
  margin: 0;
  border-collapse: collapse;
  font-size: 0.82rem;
}
.audit-table th,
.audit-table td {
  padding: 0.65rem 0.8rem;
  border-bottom: 1px solid var(--app-border);
  vertical-align: middle;
}
.audit-table thead th {
  background: var(--app-sidebar-bg);
  font-size: 0.75rem;
  font-weight: 600;
  color: var(--app-muted);
  text-align: left;
}
.audit-table tr.selected {
  background: var(--app-accent-bg);
}
.time-cell {
  white-space: nowrap;
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
}
.actor-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.35rem;
}
.initiated-sub,
.reason-sub {
  display: block;
  margin-top: 0.12rem;
  font-size: 0.72rem;
  color: var(--app-muted);
}
.resource-type {
  margin-right: 0.35rem;
}
.resource-id {
  padding: 0.05rem 0.3rem;
  font-size: 0.72rem;
  background: var(--app-surface);
}
.outcome-pill {
  display: inline-block;
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  font-size: 0.71rem;
  font-weight: 600;
  text-transform: capitalize;
}
.outcome-pill.allowed {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.outcome-pill.denied {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.outcome-pill.failed {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.inspect-col {
  text-align: right;
}
.row-btn,
.btn-primary,
.btn-secondary {
  width: auto;
  margin: 0;
  padding: 0.35rem 0.72rem;
  border-radius: 0.45rem;
  font-size: 0.78rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.row-btn,
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.pagination-row {
  display: flex;
  justify-content: center;
  padding: 0.8rem;
}
</style>
