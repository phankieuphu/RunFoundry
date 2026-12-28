<script setup lang="ts">
import { computed } from 'vue'
import { formatActorLabel } from '@/api/auth'
import type { SecurityAuditEvent } from '@/api/securityAudit'
import RoleBadge from './RoleBadge.vue'

const props = defineProps<{
  event: SecurityAuditEvent
}>()

const emit = defineEmits<{
  close: []
}>()

const formattedDate = computed(() => {
  const d = new Date(props.event.createdAt)
  if (Number.isNaN(d.getTime())) return props.event.createdAt
  return d.toLocaleString()
})

const resourceLink = computed<{ to: string; label: string } | null>(() => {
  if (!props.event.resourceId) return null
  if (props.event.resourceType === 'run') {
    return { to: `/runs/${encodeURIComponent(props.event.resourceId)}`, label: `View run #${props.event.resourceId.slice(0, 12)}` }
  }
  if (props.event.resourceType === 'user') {
    return { to: `/settings/users?userId=${encodeURIComponent(props.event.resourceId)}`, label: 'View in Users & Access' }
  }
  return null
})

// Defensive sanitization: never display accidental secret-like keys even if returned.
const SENSITIVE_KEY = /password|secret|token|hash|digest|cookie/i

const sanitizedDetails = computed(() => {
  const raw = props.event.details
  if (!raw || typeof raw !== 'object') return []
  return Object.entries(raw)
    .filter(([key, val]) => !SENSITIVE_KEY.test(key) && val !== undefined && val !== null)
    .map(([key, val]) => ({
      key,
      value: typeof val === 'object' ? JSON.stringify(val) : String(val),
    }))
})
</script>

<template>
  <section
    class="audit-details-card"
    aria-label="Audit event details"
    data-testid="audit-event-details"
  >
    <header class="details-head">
      <div>
        <h3 class="details-title"><code>{{ event.action }}</code></h3>
        <span class="details-time">{{ formattedDate }}</span>
      </div>
      <div class="head-right">
        <span :class="['outcome-pill', event.outcome]" data-testid="audit-detail-outcome">
          {{ event.outcome }}
        </span>
        <button
          type="button"
          class="icon-button"
          aria-label="Close event details"
          data-testid="audit-detail-close"
          @click="emit('close')"
        >
          ×
        </button>
      </div>
    </header>

    <dl class="details-grid">
      <div class="detail-row">
        <dt>Actor</dt>
        <dd class="actor-dd">
          <strong>{{ formatActorLabel(event.actor) }}</strong>
          <RoleBadge v-if="event.actor.role" :role="event.actor.role" compact />
          <code class="id-code">{{ event.actor.id }}</code>
        </dd>
      </div>

      <div v-if="event.initiatedBy" class="detail-row">
        <dt>Initiated by</dt>
        <dd class="actor-dd">
          <strong>{{ formatActorLabel(event.initiatedBy) }}</strong>
          <RoleBadge v-if="event.initiatedBy.role" :role="event.initiatedBy.role" compact />
          <code class="id-code">{{ event.initiatedBy.id }}</code>
        </dd>
      </div>

      <div class="detail-row">
        <dt>Resource</dt>
        <dd>
          <span>{{ event.resourceType }}</span>
          <code v-if="event.resourceId" class="id-code">{{ event.resourceId }}</code>
          <RouterLink
            v-if="resourceLink"
            :to="resourceLink.to"
            class="resource-link"
            data-testid="audit-detail-resource-link"
          >
            {{ resourceLink.label }}
          </RouterLink>
        </dd>
      </div>

      <div v-if="event.reasonCode" class="detail-row">
        <dt>Reason code</dt>
        <dd><code>{{ event.reasonCode }}</code></dd>
      </div>

      <div v-if="event.requestId" class="detail-row">
        <dt>Request ID</dt>
        <dd><code>{{ event.requestId }}</code></dd>
      </div>
    </dl>

    <div v-if="sanitizedDetails.length > 0" class="extra-details" data-testid="audit-detail-metadata">
      <h4>Sanitized metadata</h4>
      <dl class="meta-list">
        <div v-for="entry in sanitizedDetails" :key="entry.key" class="meta-item">
          <dt>{{ entry.key }}</dt>
          <dd>{{ entry.value }}</dd>
        </div>
      </dl>
    </div>
  </section>
</template>

<style scoped>
.audit-details-card {
  display: flex;
  flex-direction: column;
  gap: 0.85rem;
  padding: 1rem 1.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.details-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.65rem;
}
.details-title {
  margin: 0;
  font-size: 0.95rem;
}
.details-title code {
  padding: 0.1rem 0.4rem;
}
.details-time {
  display: block;
  margin-top: 0.2rem;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.head-right {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}
.outcome-pill {
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  font-size: 0.73rem;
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
.details-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
  gap: 0.75rem;
  margin: 0;
}
.detail-row {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}
.detail-row dt {
  margin: 0;
  font-size: 0.72rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--app-muted);
}
.detail-row dd {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.84rem;
}
.id-code {
  padding: 0.06rem 0.35rem;
  font-size: 0.73rem;
  background: var(--app-surface);
}
.resource-link {
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--app-accent);
  text-decoration: none;
}
.resource-link:hover {
  text-decoration: underline;
}
.extra-details {
  padding-top: 0.7rem;
  border-top: 1px solid var(--app-border);
}
.extra-details h4 {
  margin: 0 0 0.45rem;
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--app-muted);
}
.meta-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: 0.5rem;
  margin: 0;
}
.meta-item dt {
  margin: 0;
  font-size: 0.72rem;
  color: var(--app-muted);
}
.meta-item dd {
  margin: 0.1rem 0 0;
  font-size: 0.8rem;
  overflow-wrap: anywhere;
}
</style>
