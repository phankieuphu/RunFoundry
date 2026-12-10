<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorMessage, type RunSummary, type Workflow } from '@/api/client'
import StateBadge from '@/components/StateBadge.vue'

const workflows = ref<Workflow[]>([])
const runs = ref<RunSummary[]>([])
const loading = ref(true)
const error = ref('')

onMounted(async () => {
  try {
    ;[workflows.value, runs.value] = await Promise.all([api.workflows(), api.runs()])
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
})

function formatDate(value: string): string {
  return new Date(value).toLocaleString()
}
</script>

<template>
  <div class="page">
    <p v-if="loading" aria-busy="true">Loading…</p>
    <p v-else-if="error" role="alert">Could not load: {{ error }}</p>
    <template v-else>
      <section>
        <h2>Workflows</h2>
        <p v-if="workflows.length === 0">
          Add a YAML definition to your workflows directory and restart the app.
        </p>
        <div class="grid-cards">
          <article v-for="workflow in workflows" :key="workflow.id">
            <header>
              <strong>{{ workflow.id }}</strong>
            </header>
            <p class="muted">
              {{ workflow.steps.map((step) => `${step.id} (${step.provider})`).join(' → ') }}
            </p>
            <footer>
              <RouterLink :to="{ name: 'new-run', params: { id: workflow.id } }" role="button">
                New run
              </RouterLink>
            </footer>
          </article>
        </div>
      </section>

      <section>
        <h2>Run history</h2>
        <p v-if="runs.length === 0">No runs yet.</p>
        <div v-else class="overflow-auto">
          <table class="striped">
            <thead>
              <tr>
                <th>Workflow</th>
                <th>State</th>
                <th>Started</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="run in runs" :key="run.id">
                <td>
                  <RouterLink :to="{ name: 'run', params: { id: run.id } }">{{ run.workflow }}</RouterLink>
                </td>
                <td><StateBadge :state="run.state" /></td>
                <td>
                  <time :datetime="run.created">{{ formatDate(run.created) }}</time>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.grid-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(18rem, 1fr));
  gap: 0 1rem;
}
</style>
