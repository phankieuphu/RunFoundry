<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorMessage, type Workflow } from '@/api/client'
import ChatComposer from '@/components/ChatComposer.vue'
import { refreshChats } from '@/stores/chats'

const router = useRouter()
const providers = ref<string[]>([])
const provider = ref('')
const workflows = ref<Workflow[]>([])
// '' means no workflow: chat with the provider directly.
const workflowId = ref('')
const message = ref('')
const loading = ref(true)
const loadError = ref('')
const sending = ref(false)
const sendError = ref('')
const composer = ref<InstanceType<typeof ChatComposer>>()

const workflow = computed(() => workflows.value.find((w) => w.id === workflowId.value))

onMounted(async () => {
  try {
    const [info, catalog] = await Promise.all([api.info(), api.workflows()])
    providers.value = info.providers
    provider.value = info.providers.includes('claude') ? 'claude' : (info.providers[0] ?? '')
    workflows.value = catalog
  } catch (e) {
    loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
  composer.value?.focus()
})

async function send(content: string) {
  sending.value = true
  sendError.value = ''
  try {
    if (workflow.value) {
      // The message becomes the workflow's brief.
      const { id } = await api.startRun(workflow.value.id, { brief: content })
      await router.push({ name: 'run', params: { id } })
    } else {
      const { id } = await api.createChat(provider.value, content)
      refreshChats()
      await router.push({ name: 'chat', params: { id } })
    }
  } catch (e) {
    sendError.value = errorMessage(e)
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <div class="home">
    <div class="hero">
      <h1 class="greeting">
        <span class="logo" aria-hidden="true">✦</span>
        {{ workflow ? `Run ${workflow.id}` : 'What can I help with?' }}
      </h1>

      <p v-if="loading" aria-busy="true" class="muted center">Loading…</p>
      <p v-else-if="loadError" role="alert" class="error center">Could not load: {{ loadError }}</p>
      <template v-else>
        <ChatComposer
          ref="composer"
          v-model="message"
          :busy="sending"
          :placeholder="workflow ? `Describe the brief for ${workflow.id}…` : 'Ask anything'"
          :submit-label="workflow ? 'Run workflow' : 'Start chat'"
          @send="send"
        >
          <template #tools>
            <label class="pill" title="Workflow">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="3" width="7" height="7" rx="1.5" />
                <rect x="14" y="14" width="7" height="7" rx="1.5" />
                <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
              </svg>
              <select v-model="workflowId" name="workflow" aria-label="Workflow">
                <option value="">No workflow</option>
                <option v-for="w in workflows" :key="w.id" :value="w.id">{{ w.id }}</option>
              </select>
            </label>
            <label v-if="!workflow" class="pill" title="Provider">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z" />
              </svg>
              <select v-model="provider" name="provider" aria-label="Provider" required>
                <option v-for="id in providers" :key="id" :value="id">{{ id }}</option>
              </select>
            </label>
          </template>
        </ChatComposer>

        <p v-if="sendError" role="alert" class="error center">{{ sendError }}</p>
        <ol v-else-if="workflow" class="steps" aria-label="Workflow steps">
          <li v-for="(step, index) in workflow.steps" :key="step.id">
            <span class="step-index">{{ index + 1 }}</span>
            {{ step.id }}
            <span class="muted">· {{ step.provider }}</span>
          </li>
        </ol>
        <p v-else class="hint muted center">Enter to send · Shift+Enter for a new line</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.home {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1rem 1.25rem 12vh;
}
.hero {
  width: 100%;
  max-width: var(--app-content-width);
}
.greeting {
  margin: 0 0 1.75rem;
  text-align: center;
  font-size: 1.875rem;
  font-weight: 500;
  letter-spacing: -0.01em;
  color: var(--app-text);
}
.logo {
  color: var(--app-accent);
  margin-right: 0.25rem;
}
.center {
  text-align: center;
}
.error {
  margin-top: 0.75rem;
  color: var(--app-danger);
}
.hint {
  margin-top: 0.75rem;
  font-size: 0.75rem;
}

/* Compact pill-shaped selects in the composer toolbar. */
.pill {
  position: relative;
  display: inline-flex;
  align-items: center;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  color: var(--app-muted);
  font-size: 0.8125rem;
}
.pill:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
.pill svg {
  position: absolute;
  left: 0.625rem;
  width: 0.9375rem;
  height: 0.9375rem;
  pointer-events: none;
}
.pill select {
  width: auto;
  height: 2rem;
  margin: 0;
  padding: 0 1.75rem 0 1.875rem;
  border: 0;
  border-radius: 999px;
  background-color: transparent;
  background-position: center right 0.5rem;
  background-size: 0.875rem auto;
  color: inherit;
  font-size: inherit;
  box-shadow: none;
  cursor: pointer;
}
.pill select:focus {
  box-shadow: none;
}

.steps {
  list-style: none;
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.5rem;
  margin: 1rem 0 0;
  padding: 0;
  font-size: 0.8125rem;
}
.steps li {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  margin: 0;
  padding: 0.25rem 0.75rem 0.25rem 0.375rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  list-style: none;
}
.step-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  background: var(--app-surface);
  font-size: 0.6875rem;
  font-weight: 600;
}
</style>
