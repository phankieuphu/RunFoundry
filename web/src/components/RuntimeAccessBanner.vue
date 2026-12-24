<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRuntimeInfo } from '@/composables/useRuntimeInfo'

const props = withDefaults(
  defineProps<{
    /** Compact inline status badge for headers/topbars instead of the full warning banner. */
    compact?: boolean
    /** Optional override; defaults to shared runtime info from GET /api/info. */
    fullAccess?: boolean
    /** Optional override; defaults to shared runtime info from GET /api/info. */
    live?: boolean
    /** Auto-fetch GET /api/info if not already loaded. */
    autoLoad?: boolean
  }>(),
  {
    compact: false,
    fullAccess: undefined,
    live: undefined,
    autoLoad: true,
  },
)

const runtime = useRuntimeInfo()

onMounted(() => {
  if (props.autoLoad && props.fullAccess === undefined && props.live === undefined) {
    void runtime.loadRuntimeInfo()
  }
})

const effectiveFullAccess = computed(() =>
  props.fullAccess !== undefined ? props.fullAccess : runtime.isFullAccess.value,
)
const effectiveLive = computed(() =>
  props.live !== undefined ? props.live : runtime.isLive.value,
)
const modeLabel = computed(() => {
  if (effectiveLive.value === null) return ''
  const mode = effectiveLive.value ? 'Live' : 'Demo'
  return effectiveFullAccess.value ? `${mode} · Full access` : mode
})
</script>

<template>
  <span
    v-if="compact && modeLabel"
    :class="['runtime-pill', { 'full-access': effectiveFullAccess, demo: effectiveLive === false }]"
    role="status"
    :aria-label="`Runtime mode: ${modeLabel}`"
    data-testid="runtime-status-pill"
  >
    <svg
      v-if="effectiveFullAccess"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z" />
      <line x1="12" y1="9" x2="12" y2="13" />
      <line x1="12" y1="17" x2="12.01" y2="17" />
    </svg>
    <span v-else :class="['pill-dot', { live: effectiveLive === true, demo: effectiveLive === false }]" aria-hidden="true"></span>
    <span>{{ modeLabel }}</span>
  </span>

  <aside
    v-else-if="!compact && effectiveFullAccess"
    class="access-banner"
    role="status"
    aria-label="Full access mode enabled"
    data-testid="runtime-access-banner"
  >
    <span class="banner-icon" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z" />
        <line x1="12" y1="9" x2="12" y2="13" />
        <line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>
    </span>
    <div class="banner-body">
      <strong class="banner-title">Full access enabled</strong>
      <p class="banner-text">
        AI providers can modify files and execute commands without sandbox restrictions. Run
        <code>runfoundry restart --no-full-access</code> to disable it.
      </p>
    </div>
  </aside>
</template>

<style scoped>
.runtime-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  flex: none;
  padding: 0.18rem 0.55rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
  line-height: 1.3;
  white-space: nowrap;
}
.runtime-pill svg {
  width: 0.85rem;
  height: 0.85rem;
  flex: none;
}
.runtime-pill.full-access {
  border-color: color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.pill-dot {
  width: 0.45rem;
  height: 0.45rem;
  border-radius: 50%;
  background: var(--app-muted);
  flex: none;
}
.pill-dot.live {
  background: var(--app-success);
}
.pill-dot.demo {
  background: var(--app-warning);
}

.access-banner {
  display: flex;
  align-items: flex-start;
  gap: 0.65rem;
  padding: 0.7rem 0.9rem;
  border: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  border-radius: 0.625rem;
  background: var(--app-warning-bg);
  color: var(--app-text);
  font-size: 0.825rem;
  line-height: 1.45;
  overflow-wrap: anywhere;
}
.banner-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  margin-top: 0.1rem;
  color: var(--app-warning);
}
.banner-icon svg {
  width: 1.05rem;
  height: 1.05rem;
}
.banner-body {
  min-width: 0;
  flex: 1;
}
.banner-title {
  display: block;
  font-weight: 600;
  color: var(--app-warning);
  margin-bottom: 0.15rem;
}
.banner-text {
  margin: 0;
  color: var(--app-text);
}
.banner-text code {
  padding: 0.08rem 0.35rem;
  border-radius: 0.3rem;
  background: color-mix(in srgb, var(--app-bg) 70%, transparent);
  font-size: 0.78rem;
  white-space: break-spaces;
}

@media (max-width: 520px) {
  .access-banner {
    padding: 0.6rem 0.75rem;
    font-size: 0.8rem;
  }
}
</style>
