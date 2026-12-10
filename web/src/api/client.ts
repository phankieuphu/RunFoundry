// Typed client for the Go JSON API under /api.

export type RunState = 'running' | 'succeeded' | 'failed' | 'canceled' | 'interrupted'

export interface Info {
  live: boolean
  /** Providers a chat can use. */
  providers: string[]
}

export interface Step {
  id: string
  provider: string
  timeout?: string
}

export interface EditableStep extends Step {
  prompt: string
  responseStructure?: string
}

export interface Workflow {
  id: string
  version: number
  steps: Step[]
}

export interface RunSummary {
  id: string
  workflow: string
  state: RunState
  created: string
}

export interface Attempt {
  step: number
  state: RunState
  output: string
  error: string
}

export interface Run extends RunSummary {
  brief: string
  steps: Step[]
  attempts: Attempt[]
}

export interface ChatSummary {
  id: string
  provider: string
  title: string
  created: string
  updated: string
}

export interface Message {
  role: 'user' | 'assistant'
  content: string
  state: RunState
  error: string
  created: string
}

export interface Chat extends ChatSummary {
  /** True while the assistant reply is being generated. */
  pending: boolean
  messages: Message[]
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

async function request<T>(method: 'GET' | 'POST' | 'PUT', path: string, body?: unknown): Promise<T> {
  const response = await fetch(`/api${path}`, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!response.ok) {
    let message = response.statusText
    try {
      message = ((await response.json()) as { error?: string }).error ?? message
    } catch {
      // Not a JSON error body; keep the status text.
    }
    throw new ApiError(response.status, message)
  }
  if (response.status === 202 || response.status === 204) {
    return undefined as T
  }
  return (await response.json()) as T
}

export const api = {
  info: () => request<Info>('GET', '/info'),
  workflows: () => request<Workflow[]>('GET', '/workflows'),
  workflow: (id: string) => request<Workflow>('GET', `/workflows/${encodeURIComponent(id)}`),
  createWorkflow: (yaml: string) => request<Workflow>('POST', '/workflows', { yaml }),
  workflowDefinition: (id: string) =>
    request<{ yaml: string; steps: EditableStep[] }>('GET', `/workflows/${encodeURIComponent(id)}/definition`),
  updateWorkflow: (id: string, yaml: string) =>
    request<Workflow>('PUT', `/workflows/${encodeURIComponent(id)}/definition`, { yaml }),
  // MOCK: there is no DELETE /api/workflows/{id} endpoint yet. Replace with
  // request<void>('DELETE', `/workflows/${encodeURIComponent(id)}`) once it exists.
  deleteWorkflow: async (id: string): Promise<void> => {
    await new Promise((resolve) => setTimeout(resolve, 400))
    console.info(`[mock] deleteWorkflow(${id})`)
  },
  runs: () => request<RunSummary[]>('GET', '/runs'),
  run: (id: string) => request<Run>('GET', `/runs/${encodeURIComponent(id)}`),
  startRun: (workflow: string, inputs: Record<string, string>) =>
    request<{ id: string }>('POST', '/runs', { workflow, inputs }),
  cancelRun: (id: string) => request<void>('POST', `/runs/${encodeURIComponent(id)}/cancel`),
  retryRun: (id: string) => request<void>('POST', `/runs/${encodeURIComponent(id)}/retry`),
  exportUrl: (id: string) => `/api/runs/${encodeURIComponent(id)}/export`,
  chats: () => request<ChatSummary[]>('GET', '/chats'),
  chat: (id: string) => request<Chat>('GET', `/chats/${encodeURIComponent(id)}`),
  createChat: (provider: string, content: string) =>
    request<{ id: string }>('POST', '/chats', { provider, content }),
  sendMessage: (id: string, content: string) =>
    request<void>('POST', `/chats/${encodeURIComponent(id)}/messages`, { content }),
  cancelReply: (id: string) => request<void>('POST', `/chats/${encodeURIComponent(id)}/cancel`),
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}
