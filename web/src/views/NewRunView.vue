<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorMessage, type Workflow } from '@/api/client'

const props = defineProps<{ id: string }>()
const router = useRouter()

const workflow = ref<Workflow | null>(null)
const loadError = ref('')
const brief = ref('')
const submitting = ref(false)
const submitError = ref('')

onMounted(async () => {
  try {
    workflow.value = await api.workflow(props.id)
  } catch (e) {
    loadError.value = errorMessage(e)
  }
})

async function start() {
  submitting.value = true
  submitError.value = ''
  try {
    const { id } = await api.startRun(props.id, { brief: brief.value })
    await router.push({ name: 'run', params: { id } })
  } catch (e) {
    submitError.value = errorMessage(e)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="page">
    <nav aria-label="breadcrumb">
      <ul>
        <li><RouterLink to="/workflows">Workflows</RouterLink></li>
        <li>{{ id }}</li>
      </ul>
    </nav>
    <p v-if="loadError" role="alert">Could not load workflow: {{ loadError }}</p>
    <p v-else-if="!workflow" aria-busy="true">Loading…</p>
    <template v-else>
      <h1>{{ workflow.id }}</h1>
      <ol class="muted">
        <li v-for="step in workflow.steps" :key="step.id">{{ step.id }} · {{ step.provider }}</li>
      </ol>
      <form @submit.prevent="start">
        <label>
          Brief
          <textarea v-model="brief" name="brief" rows="8" required :aria-invalid="submitError ? true : undefined"></textarea>
          <small v-if="submitError" role="alert">{{ submitError }}</small>
        </label>
        <button type="submit" :aria-busy="submitting" :disabled="submitting || !brief.trim()">Start run</button>
      </form>
    </template>
  </div>
</template>
