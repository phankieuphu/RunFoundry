<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage, type RunSummary, type Workflow } from '@/api/client'
import StateBadge from '@/components/StateBadge.vue'

const workflows = ref<Workflow[]>([])
const runs = ref<RunSummary[]>([])
const loading = ref(true)
const error = ref('')
const providers = ref<string[]>([])
const creating = ref(false)
const saving = ref(false)
const createError = ref('')
const created = ref('')
const workflowId = ref('')
const selectedId = ref('')
const search = ref('')
const state = ref('')
const selected = computed(() => workflows.value.find((workflow) => workflow.id === selectedId.value))
const visibleRuns = computed(() => {
  const query = search.value.trim().toLowerCase()
  return runs.value.filter((run) =>
    (!selectedId.value || run.workflow === selectedId.value) &&
    (!state.value || run.state === state.value) &&
    (run.workflow.toLowerCase().includes(query) || run.id.toLowerCase().includes(query)),
  ).sort((a, b) => new Date(b.created).getTime() - new Date(a.created).getTime())
})

function selectWorkflow(id: string) {
  selectedId.value = id
  search.value = ''
  state.value = ''
}
let nextStepKey = 0
const steps = ref([newStep()])

function newStep() {
  return { key: nextStepKey++, id: '', provider: '', prompt: '', timeout: '' }
}

async function createWorkflow() {
  if (saving.value) return
  saving.value = true
  createError.value = ''
  created.value = ''
  try {
    const workflow = await api.createWorkflow(
      workflowId.value.trim(),
      steps.value.map(({ id, provider, prompt, timeout }) => ({
        id: id.trim(), provider, prompt, timeout: timeout.trim(),
      })),
    )
    workflows.value = [...workflows.value, workflow].sort((a, b) => a.id.localeCompare(b.id))
    created.value = workflow.id
    selectWorkflow(workflow.id)
    creating.value = false
    workflowId.value = ''
    steps.value = [newStep()]
  } catch (e) {
    createError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const [catalog, history, info] = await Promise.all([api.workflows(), api.runs(), api.info()])
    workflows.value = catalog
    runs.value = history
    providers.value = info.providers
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
  <div class="page catalog">
    <p v-if="loading" aria-busy="true">Loading…</p>
    <p v-else-if="error" role="alert">Could not load: {{ error }}</p>
    <div v-else class="catalog-layout">
      <aside class="workflow-picker" aria-label="Workflow selection">
        <h2>Workflows</h2>
        <button type="button" :aria-pressed="selectedId === ''" @click="selectWorkflow('')">
          All workflows
        </button>
        <button v-for="workflow in workflows" :key="workflow.id" type="button"
          :aria-pressed="selectedId === workflow.id" @click="selectWorkflow(workflow.id)">
          {{ workflow.id }}
        </button>
        <p v-if="!workflows.length" class="muted">No workflows yet.</p>
      </aside>
      <section class="catalog-main">
        <div class="catalog-header">
          <h1>{{ selected?.id ?? 'All workflows' }}</h1>
          <button v-if="!creating" type="button" @click="creating = true">New workflow</button>
        </div>
        <p v-if="created" role="status">Created {{ created }}.</p>
        <article v-if="creating">
          <h2>Create workflow</h2>
          <form @submit.prevent="createWorkflow">
            <fieldset :disabled="saving">
              <label>
                Workflow ID
                <input v-model="workflowId" required pattern="[A-Za-z0-9_\-]+" maxlength="200"
                  placeholder="lesson-plan" />
              </label>
              <p class="muted" v-pre>
                Steps run in order. Use {{ input.brief }} for the run brief and
                {{ steps.step-id.output }} for an earlier step’s output.
              </p>
              <fieldset v-for="(step, index) in steps" :key="step.key" class="step-editor">
                <legend>Step {{ index + 1 }}</legend>
                <div class="grid">
                  <label>
                    Step ID
                    <input v-model="step.id" required pattern="[A-Za-z0-9_\-]+" placeholder="outline" />
                  </label>
                  <label>
                    Provider
                    <select v-model="step.provider" required>
                      <option disabled value="">Select a provider</option>
                      <option v-for="provider in providers" :key="provider" :value="provider">
                        {{ provider }}
                      </option>
                    </select>
                  </label>
                </div>
                <label>
                  Prompt
                  <textarea v-model="step.prompt" required rows="4"></textarea>
                </label>
                <label>
                  Timeout (optional)
                  <input v-model="step.timeout" placeholder="2m" />
                </label>
                <button v-if="steps.length > 1" type="button" class="secondary outline"
                  :aria-label="'Remove step ' + (index + 1)" @click="steps.splice(index, 1)">
                  Remove step
                </button>
              </fieldset>
              <div class="catalog-actions">
                <button type="button" class="secondary outline" :disabled="steps.length >= 100"
                  @click="steps.push(newStep())">Add step</button>
                <button type="button" class="secondary" @click="creating = false">Cancel</button>
                <button type="submit" :aria-busy="saving">Save workflow</button>
              </div>
            </fieldset>
            <p v-if="createError" role="alert">{{ createError }}</p>
          </form>
        </article>
        <div v-if="selected && !creating" class="workflow-details">
          <ol aria-label="Workflow steps">
            <li v-for="step in selected.steps" :key="step.id">
              {{ step.id }} <small class="muted">{{ step.provider }}</small>
            </li>
          </ol>
          <RouterLink :to="{ name: 'new-run', params: { id: selected.id } }" role="button"
            class="outline">New run</RouterLink>
        </div>

        <div v-if="!creating" class="run-history">
          <div class="run-toolbar">
            <h2>Run history</h2>
            <input v-model="search" type="search" aria-label="Search runs" placeholder="Search runs" />
            <select v-model="state" aria-label="Filter by run status">
              <option value="">All statuses</option>
              <option v-for="status in ['running', 'succeeded', 'failed', 'canceled', 'interrupted']"
                :key="status" :value="status">{{ status }}</option>
            </select>
          </div>
          <p class="run-count">{{ visibleRuns.length }} {{ visibleRuns.length === 1 ? 'run' : 'runs' }}</p>
          <p v-if="!visibleRuns.length" class="empty-runs muted">
            {{ search.trim() || state ? 'No runs match your filters.' : 'No runs yet.' }}
          </p>
          <ul v-else class="run-list">
            <li v-for="run in visibleRuns" :key="run.id">
              <RouterLink :to="{ name: 'run', params: { id: run.id } }">
                {{ run.workflow }}
                <small class="muted">{{ run.id }}</small>
              </RouterLink>
              <StateBadge :state="run.state" />
              <time class="muted" :datetime="run.created">{{ formatDate(run.created) }}</time>
            </li>
          </ul>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.catalog-header,
.catalog-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem;
}

.catalog-header {
  justify-content: space-between;
  margin-bottom: 1rem;
}

.catalog-header h1 {
  margin: 0;
}

.step-editor {
  border: 1px solid var(--pico-muted-border-color);
  border-radius: var(--pico-border-radius);
  padding: 0.75rem;
}

.catalog {
  max-width: 88rem;
  font-size: 0.875rem;
}

.catalog h1 {
  font-size: 1.5rem;
}

.catalog h2 {
  font-size: 1rem;
}

.catalog :is(button, input, select, textarea, [role='button']) {
  font-size: inherit;
}

.catalog-layout {
  display: grid;
  grid-template-columns: minmax(10rem, 15rem) minmax(0, 1fr);
  gap: 1.5rem;
}

.workflow-picker,
.run-history,
.workflow-details {
  border: 1px solid var(--pico-muted-border-color);
  border-radius: 0.75rem;
}

.workflow-picker {
  align-self: start;
  padding: 0.75rem;
}

.workflow-picker h2,
.run-toolbar h2 {
  margin: 0;
  font-size: 1rem;
}

.workflow-picker h2 {
  padding: 0.5rem;
}

.workflow-picker button {
  width: 100%;
  margin: 0.15rem 0;
  padding: 0.55rem;
  border: 1px solid transparent;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  overflow-wrap: anywhere;
}

.workflow-picker button:hover,
.workflow-picker button[aria-pressed='true'] {
  background: var(--app-surface-hover);
}

.workflow-picker button[aria-pressed='true'] {
  border-color: var(--pico-primary);
}

.catalog-header h1 {
  overflow-wrap: anywhere;
}

.workflow-details,
.run-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.75rem;
  padding: 0.85rem;
}

.workflow-details {
  justify-content: space-between;
  margin-bottom: 1rem;
}

.workflow-details ol {
  margin: 0;
  overflow-wrap: anywhere;
}

.run-toolbar input,
.run-toolbar select {
  margin: 0;
  width: auto;
  max-width: 100%;
}

.run-toolbar input {
  flex: 1 1 12rem;
  min-width: 0;
}

.run-count,
.empty-runs {
  margin: 0;
  padding: 0.75rem 0.85rem;
  border-top: 1px solid var(--pico-muted-border-color);
}

.run-list {
  margin: 0;
  padding: 0;
}

.run-list li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 0.75rem;
  margin: 0;
  padding: 0.75rem 0.85rem;
  border-top: 1px solid var(--pico-muted-border-color);
}

.run-list a {
  overflow-wrap: anywhere;
}

.run-list small {
  display: block;
}

@media (max-width: 760px) {
  .catalog-layout {
    grid-template-columns: minmax(0, 1fr);
  }

  .run-list li {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .run-list time {
    grid-column: 1 / -1;
  }
}
</style>
