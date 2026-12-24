import { computed, reactive } from 'vue'
import { api, ApiError, errorMessage, type AIModel } from '@/api/client'

export interface ModelState {
  models: AIModel[]
  selectedModelId: string | null
  loading: boolean
  saving: boolean
  error: string | null
  errorCode: string | null
  unauthorized: boolean
  loaded: boolean
  updatedAt: string | null
  savedNotice: string | null
  failedModelId: string | null
}

const state = reactive<ModelState>({
  models: [],
  selectedModelId: null,
  loading: false,
  saving: false,
  error: null,
  errorCode: null,
  unauthorized: false,
  loaded: false,
  updatedAt: null,
  savedNotice: null,
  failedModelId: null,
})

let loadSeq = 0
let inflightLoad: Promise<void> | null = null
let savedTimer: ReturnType<typeof setTimeout> | undefined

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}

function isAuthError(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 401 || error.status === 403)
}

function clearSavedNotice() {
  if (savedTimer !== undefined) {
    clearTimeout(savedTimer)
    savedTimer = undefined
  }
  state.savedNotice = null
}

function announceSaved(message: string) {
  clearSavedNotice()
  state.savedNotice = message
  savedTimer = setTimeout(() => {
    state.savedNotice = null
    savedTimer = undefined
  }, 3000)
}

export async function loadModelPreferences(force = false, signal?: AbortSignal): Promise<void> {
  if (!force && state.loaded && !state.error) return
  if (!force && inflightLoad) return inflightLoad

  const seq = ++loadSeq
  state.loading = true
  state.error = null
  state.errorCode = null
  state.unauthorized = false

  const task = (async () => {
    try {
      const [models, preference] = await Promise.all([api.models(signal), api.modelPreference(signal)])
      if (seq !== loadSeq) return
      state.models = models
      state.selectedModelId = preference.modelId ?? null
      state.updatedAt = preference.updatedAt ?? null
      state.loaded = true
      state.error = null
      state.errorCode = null
      state.unauthorized = false
      state.failedModelId = null
    } catch (e) {
      if (isAbortError(e) || seq !== loadSeq) return
      state.error = errorMessage(e)
      state.errorCode = e instanceof ApiError ? (e.code ?? null) : null
      state.unauthorized = isAuthError(e)
    } finally {
      if (seq === loadSeq) {
        state.loading = false
        inflightLoad = null
      }
    }
  })()

  inflightLoad = task
  return task
}

export async function selectModel(modelId: string): Promise<boolean> {
  if (!modelId || state.saving) return false

  const previousModelId = state.selectedModelId
  const previousUpdatedAt = state.updatedAt

  clearSavedNotice()
  state.saving = true
  state.error = null
  state.errorCode = null
  state.unauthorized = false
  state.failedModelId = null

  try {
    const saved = await api.setModelPreference(modelId)
    state.selectedModelId = saved.modelId ?? modelId
    state.updatedAt = saved.updatedAt ?? null
    state.loaded = true
    state.failedModelId = null
    announceSaved('Model preference saved.')
    return true
  } catch (e) {
    // Preserve previous valid preference on error and offer retry.
    state.selectedModelId = previousModelId
    state.updatedAt = previousUpdatedAt
    state.error = errorMessage(e)
    state.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    state.unauthorized = isAuthError(e)
    state.failedModelId = modelId
    return false
  } finally {
    state.saving = false
  }
}

/** Clears the saved model so new runs use each workflow's own defaults. */
export async function clearModel(): Promise<boolean> {
  if (state.saving) return false
  if (!state.selectedModelId) return true
  const previousModelId = state.selectedModelId
  const previousUpdatedAt = state.updatedAt

  clearSavedNotice()
  state.saving = true
  state.error = null
  state.errorCode = null
  state.unauthorized = false
  state.failedModelId = null

  try {
    await api.clearModelPreference()
    state.selectedModelId = null
    state.updatedAt = null
    announceSaved('Using workflow defaults.')
    return true
  } catch (e) {
    state.selectedModelId = previousModelId
    state.updatedAt = previousUpdatedAt
    state.error = errorMessage(e)
    state.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    state.unauthorized = isAuthError(e)
    return false
  } finally {
    state.saving = false
  }
}

export async function retryModelAction(): Promise<void> {
  if (state.failedModelId) {
    await selectModel(state.failedModelId)
    return
  }
  await loadModelPreferences(true)
}

export function resetModelPreferencesState(): void {
  loadSeq++
  inflightLoad = null
  clearSavedNotice()
  state.models = []
  state.selectedModelId = null
  state.loading = false
  state.saving = false
  state.error = null
  state.errorCode = null
  state.unauthorized = false
  state.loaded = false
  state.updatedAt = null
  state.savedNotice = null
  state.failedModelId = null
}

export function useModelPreferences() {
  const availableModels = computed(() => state.models.filter((model) => model.available))
  const defaultModel = computed(
    () => state.models.find((model) => model.isDefault && model.available) ?? availableModels.value[0] ?? null,
  )
  const selectedModel = computed<AIModel | null>(() => {
    if (!state.selectedModelId) return null
    return state.models.find((model) => model.id === state.selectedModelId) ?? null
  })
  const selectedUnavailable = computed<boolean>(() => {
    if (!state.selectedModelId) return false
    const match = selectedModel.value
    return !match || !match.available
  })
  const isEmpty = computed<boolean>(
    () => state.loaded && !state.loading && !state.error && !state.unauthorized && state.models.length === 0,
  )
  /**
   * The model ID to pass into run creation: the saved selection when it is
   * available, else null so each workflow step keeps its own or its
   * provider's default model ("Use workflow defaults").
   */
  const effectiveModelId = computed<string | null>(() => {
    if (state.selectedModelId) {
      return selectedUnavailable.value ? null : state.selectedModelId
    }
    return null
  })

  function findModelLabel(modelId: string | undefined | null): string {
    if (!modelId) return ''
    const match = state.models.find((model) => model.id === modelId)
    return match ? `${match.name} (${match.provider})` : modelId
  }

  return {
    state,
    availableModels,
    defaultModel,
    selectedModel,
    selectedUnavailable,
    isEmpty,
    effectiveModelId,
    findModelLabel,
    loadModelPreferences,
    selectModel,
    clearModel,
    retryModelAction,
  }
}
