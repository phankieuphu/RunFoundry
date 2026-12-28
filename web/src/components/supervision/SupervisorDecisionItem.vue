<script setup lang="ts">
import { computed } from 'vue'
import { formatActorLabel } from '@/api/auth'
import { formatFailureCategory, type SupervisorDecision } from '@/api/supervision'
import RoleBadge from '@/components/identity/RoleBadge.vue'

const props = defineProps<{
  decision: SupervisorDecision
}>()

const actorLabel = computed(() => (props.decision.actor ? formatActorLabel(props.decision.actor) : ''))
const initiatedByLabel = computed(() => {
  if (!props.decision.initiatedBy) return ''
  if (props.decision.actor && props.decision.actor.id === props.decision.initiatedBy.id) return ''
  return formatActorLabel(props.decision.initiatedBy)
})

const SOURCE_LABELS: Record<SupervisorDecision['source'], string> = {
  rule: 'Rule',
  default: 'Default policy',
  ai: 'AI diagnosis',
  human: 'Human',
  safety: 'Safety guard',
}

const ACTION_LABELS: Record<SupervisorDecision['action'], string> = {
  retry: 'Retry',
  fix_and_retry: 'Fix & retry',
  continue: 'Continue',
  wait: 'Wait',
  pause: 'Pause',
  stop: 'Stop',
}

const OUTCOME_LABELS: Record<SupervisorDecision['outcome'], string> = {
  pending: 'Pending',
  succeeded: 'Succeeded',
  failed: 'Failed',
  blocked: 'Blocked',
}

const formattedTime = computed(() => {
  const d = new Date(props.decision.createdAt)
  if (Number.isNaN(d.getTime())) return props.decision.createdAt
  return d.toLocaleTimeString(undefined, {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
})
</script>

<template>
  <li class="decision-item" :data-decision-id="decision.id" data-testid="supervisor-decision-item">
    <div class="item-head">
      <time class="item-time" :datetime="decision.createdAt">{{ formattedTime }}</time>
      <span :class="['action-pill', decision.action]">{{ ACTION_LABELS[decision.action] ?? decision.action }}</span>
      <span :class="['source-pill', decision.source]">{{ SOURCE_LABELS[decision.source] ?? decision.source }}</span>
      <span v-if="decision.stepId" class="step-pill"><code>{{ decision.stepId }}</code></span>
      <span v-if="decision.errorCategory" class="category-pill">
        {{ formatFailureCategory(decision.errorCategory) }}
      </span>
      <span :class="['outcome-pill', decision.outcome]" data-testid="decision-outcome">
        {{ OUTCOME_LABELS[decision.outcome] ?? decision.outcome }}
      </span>
    </div>
    <div v-if="decision.actor || decision.initiatedBy" class="item-attribution" data-testid="decision-attribution">
      <span v-if="decision.actor" class="actor-chip" data-testid="decision-actor">
        <span class="attr-label">By</span>
        <strong>{{ actorLabel }}</strong>
        <RoleBadge v-if="decision.actor.role" :role="decision.actor.role" compact />
      </span>
      <span v-if="initiatedByLabel" class="actor-chip initiated" data-testid="decision-initiated-by">
        <span class="attr-label">Initiated by</span>
        <strong>{{ initiatedByLabel }}</strong>
      </span>
    </div>
    <p class="item-explanation" data-testid="decision-explanation">{{ decision.explanation }}</p>
  </li>
</template>

<style scoped>
.decision-item {
  list-style: none;
  margin: 0;
  padding: 0.65rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-bg);
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.item-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.74rem;
}
.item-time {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--app-muted);
}
.action-pill,
.source-pill,
.step-pill,
.category-pill,
.outcome-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  font-size: 0.71rem;
  font-weight: 600;
}
.action-pill {
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.action-pill.stop {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.action-pill.pause,
.action-pill.wait {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.source-pill {
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-text);
}
.source-pill.safety {
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  color: var(--app-danger);
}
.source-pill.ai {
  border-color: color-mix(in srgb, var(--app-info) 40%, var(--app-border));
  color: var(--app-info);
}
.step-pill code {
  padding: 0;
  background: transparent;
  font-size: 0.72rem;
}
.category-pill {
  background: var(--app-surface);
  color: var(--app-muted);
}
.outcome-pill {
  margin-left: auto;
  border: 1px solid var(--app-border);
}
.outcome-pill.succeeded {
  background: var(--app-success-bg);
  color: var(--app-success);
  border-color: color-mix(in srgb, var(--app-success) 40%, var(--app-border));
}
.outcome-pill.failed,
.outcome-pill.blocked {
  background: var(--app-danger-bg);
  color: var(--app-danger);
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
}
.outcome-pill.pending {
  background: var(--app-warning-bg);
  color: var(--app-warning);
  border-color: color-mix(in srgb, var(--app-warning) 40%, var(--app-border));
}
.item-explanation {
  margin: 0;
  font-size: 0.82rem;
  line-height: 1.45;
  color: var(--app-text);
}
.item-attribution {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.55rem;
  font-size: 0.74rem;
  color: var(--app-muted);
}
.actor-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
}
.actor-chip strong {
  color: var(--app-text);
  font-weight: 600;
}
.attr-label {
  color: var(--app-muted);
}
</style>
