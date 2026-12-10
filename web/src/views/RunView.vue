<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, errorMessage, type Run } from '@/api/client'
import StateBadge from '@/components/StateBadge.vue'
import StepList from '@/components/StepList.vue'

const props = defineProps<{ id: string }>()

// Polls while the run is active. Phase 1 replaces this with the SSE stream.
const POLL_MS = 1500

const run = ref<Run | null>(null)
const loadError = ref('')
const actionError = ref('')
const acting = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

const canCancel = computed(() => run.value?.state === 'running')
const canRetry = computed(() => run.value?.state === 'failed' || run.value?.state === 'interrupted')

async function load() {
  clearTimeout(timer)
  try {
    run.value = await api.run(props.id)
    loadError.value = ''
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  if (!run.value || run.value.state === 'running') {
    timer = setTimeout(load, POLL_MS)
  }
}

async function act(action: (id: string) => Promise<void>) {
  acting.value = true
  actionError.value = ''
  try {
    await action(props.id)
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    acting.value = false
  }
  await load()
}

watch(
  () => props.id,
  () => {
    run.value = null
    load()
  },
  { immediate: true },
)
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div class="page">
    <nav aria-label="breadcrumb">
      <ul>
        <li><RouterLink to="/workflows">Workflows and run history</RouterLink></li>
        <li>Run</li>
      </ul>
    </nav>
    <p v-if="!run && loadError" role="alert">Could not load run: {{ loadError }}</p>
    <p v-else-if="!run" aria-busy="true">Loading…</p>
    <template v-else>
      <hgroup>
        <h1>{{ run.workflow }}</h1>
        <p>Status <StateBadge :state="run.state" /></p>
      </hgroup>

      <div class="actions">
        <button v-if="canCancel" class="secondary" :aria-busy="acting" :disabled="acting" @click="act(api.cancelRun)">
          Cancel run
        </button>
        <button v-if="canRetry" :aria-busy="acting" :disabled="acting" @click="act(api.retryRun)">
          {{ run.state === 'failed' ? 'Retry failed step' : 'Resume run' }}
        </button>
        <a v-if="run.state === 'succeeded'" :href="api.exportUrl(run.id)" role="button" download>
          Download Markdown
        </a>
      </div>
      <p v-if="actionError" role="alert">{{ actionError }}</p>
      <p v-if="loadError" role="alert" class="muted">Refresh failed: {{ loadError }}</p>

      <details>
        <summary>Original brief</summary>
        <pre>{{ run.brief }}</pre>
      </details>

      <StepList :steps="run.steps" :attempts="run.attempts" />
    </template>
  </div>
</template>

<style scoped>
.actions {
  display: flex;
  gap: 0.75rem;
  margin-bottom: 1rem;
}
</style>
