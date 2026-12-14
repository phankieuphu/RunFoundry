import { ref } from 'vue'
import { api, type RunSummary } from '@/api/client'

// The sidebar's run history, shared so views can refresh it when a run gets
// its AI-written title.
export const recentRuns = ref<RunSummary[]>([])
export const recentRunsError = ref(false)
export const recentRunsLoaded = ref(false)

let latest = 0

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
