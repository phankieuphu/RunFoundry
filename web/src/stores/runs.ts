import { reactive, ref } from 'vue'
import { api, type RunSummary, type SupervisedExecution } from '@/api/client'

// The sidebar's run history, shared so views can refresh it when a run gets
// its AI-written title.
export const recentRuns = ref<RunSummary[]>([])
export const recentRunsError = ref(false)
export const recentRunsLoaded = ref(false)

/** Latest known supervised execution summary per run ID, kept in sync by useSupervision. */
export const runExecutions = reactive<Record<string, SupervisedExecution>>({})

let latest = 0

export function updateRunExecution(execution: SupervisedExecution): void {
  const existing = runExecutions[execution.runId]
  if (existing && execution.revision < existing.revision) return
  runExecutions[execution.runId] = execution
}

export function clearRunExecutions(): void {
  for (const key of Object.keys(runExecutions)) {
    delete runExecutions[key]
  }
}

export function resetRunsStore(): void {
  latest += 1
  recentRuns.value = []
  recentRunsError.value = false
  recentRunsLoaded.value = false
  clearRunExecutions()
}

export async function refreshRuns(): Promise<void> {
  const request = ++latest
  try {
    const result = await api.runs()
    if (request === latest) {
      recentRuns.value = result
      recentRunsError.value = false
    }
  } catch {
    if (request === latest) recentRunsError.value = true
  } finally {
    if (request === latest) recentRunsLoaded.value = true
  }
}
