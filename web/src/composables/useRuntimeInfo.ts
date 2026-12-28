import { computed, reactive } from 'vue'
import { api, errorMessage, type RuntimeInfo } from '@/api/client'

export interface RuntimeInfoState {
  info: RuntimeInfo | null
  loading: boolean
  loaded: boolean
  error: string | null
}

const state = reactive<RuntimeInfoState>({
  info: null,
  loading: false,
  loaded: false,
  error: null,
})

let inflight: Promise<RuntimeInfo | null> | null = null
let requestSeq = 0

export async function loadRuntimeInfo(force = false): Promise<RuntimeInfo | null> {
  if (!force && state.loaded && state.info) return state.info
  if (!force && inflight) return inflight

  const seq = ++requestSeq
  state.loading = true
  state.error = null

  const run = (async () => {
    try {
      const raw = await api.info()
      if (seq !== requestSeq) return state.info
      const normalized: RuntimeInfo = {
        live: Boolean(raw.live),
        fullAccess: Boolean(raw.fullAccess),
        providers: Array.isArray(raw.providers) ? raw.providers : [],
        ...(raw.signedIn !== undefined ? { signedIn: Boolean(raw.signedIn) } : {}),
      }
      state.info = normalized
      state.loaded = true
      state.error = null
      return normalized
    } catch (e) {
      if (seq === requestSeq) {
        state.error = errorMessage(e)
      }
      return null
    } finally {
      if (seq === requestSeq) {
        state.loading = false
        inflight = null
      }
    }
  })()

  inflight = run
  return run
}

export function resetRuntimeInfoState(): void {
  requestSeq++
  inflight = null
  state.info = null
  state.loading = false
  state.loaded = false
  state.error = null
}

export function useRuntimeInfo() {
  const isLive = computed<boolean | null>(() => (state.info ? state.info.live : null))
  const isFullAccess = computed<boolean>(() => Boolean(state.info?.fullAccess))
  const providers = computed<string[]>(() => state.info?.providers ?? [])

  return {
    state,
    isLive,
    isFullAccess,
    providers,
    loadRuntimeInfo,
  }
}
