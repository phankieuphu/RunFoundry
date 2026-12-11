import { reactive } from 'vue'

// User preferences, kept in this browser's localStorage. An empty value means
// "no preference": the app falls back to claude, then the first provider.
export interface Settings {
  /** Provider preselected when starting a new chat. */
  chatProvider: string
  /** Provider for new workflow steps and the workflow AI assistant. */
  workflowProvider: string
}

const STORAGE_KEY = 'ai-workflow-runner-settings'

export const settings = reactive<Settings>(load())

function load(): Settings {
  const defaults: Settings = { chatProvider: '', workflowProvider: '' }
  try {
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Partial<Settings>
    return {
      chatProvider: typeof saved.chatProvider === 'string' ? saved.chatProvider : '',
      workflowProvider: typeof saved.workflowProvider === 'string' ? saved.workflowProvider : '',
    }
  } catch {
    // Missing, corrupt or blocked storage: use defaults.
    return defaults
  }
}

export function saveSettings(next: Settings): void {
  Object.assign(settings, next)
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next))
  } catch {
    // Ignore storage errors; the choice still applies for this session.
  }
}

/** The preferred provider if the server offers it, else claude, else the first one. */
export function pickProvider(preferred: string, available: string[]): string {
  if (preferred && available.includes(preferred)) return preferred
  return available.includes('claude') ? 'claude' : (available[0] ?? '')
}
