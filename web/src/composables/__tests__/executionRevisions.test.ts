import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type SupervisedExecution } from '@/api/client'
import {
  applyExecution,
  ensureExecutionState,
  loadExecution,
  resetSupervisionState,
  submitCommand,
} from '@/composables/useSupervision'

function execution(overrides: Partial<SupervisedExecution> = {}): SupervisedExecution {
  return {
    runId: 'run-rev',
    status: 'running',
    revision: 12,
    currentStepId: 'create-pr',
    retryCount: 0,
    loopIteration: 0,
    nextAttemptAt: null,
    allowedCommands: ['stop'],
    intervention: null,
    updatedAt: '2026-12-28T10:00:00Z',
    ...overrides,
  }
}

describe('execution revisions only move forward', () => {
  beforeEach(() => resetSupervisionState())
  afterEach(() => vi.restoreAllMocks())

  it('ignores a delayed REST load older than an applied SSE event', async () => {
    let resolve!: (value: SupervisedExecution) => void
    vi.spyOn(api, 'supervisedExecution').mockReturnValue(new Promise((r) => (resolve = r)))
    const pending = loadExecution('run-rev')
    // The SSE event for revision 13 arrives before the REST response for 12.
    applyExecution(execution({ status: 'paused', revision: 13, allowedCommands: ['resume', 'stop'] }), { eventId: 'evt-13' })
    resolve(execution({ status: 'running', revision: 12 }))
    await pending
    const state = ensureExecutionState('run-rev')
    expect(state.execution?.revision).toBe(13)
    expect(state.execution?.status).toBe('paused')
    expect(state.execution?.allowedCommands).toEqual(['resume', 'stop'])
  })

  it('ignores a command response older than the current state', async () => {
    applyExecution(execution({ revision: 12 }), { force: true })
    vi.spyOn(api, 'submitExecutionCommand').mockImplementation(async () => {
      // A newer event lands while the command is in flight.
      applyExecution(execution({ status: 'stopped', revision: 14, allowedCommands: [] }), { eventId: 'evt-14' })
      return { accepted: true, requestId: 'r', execution: execution({ status: 'retrying', revision: 13 }) }
    })
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })
    await submitCommand('run-rev', { command: 'retry' })
    expect(ensureExecutionState('run-rev').execution?.status).toBe('stopped')
    expect(ensureExecutionState('run-rev').execution?.revision).toBe(14)
  })

  it('lets an authoritative response refresh the same revision', () => {
    applyExecution(execution({ revision: 12, status: 'running' }), { eventId: 'evt-12' })
    expect(applyExecution(execution({ revision: 12, status: 'running', retryCount: 1 }), { force: true })).toBe(true)
    expect(applyExecution(execution({ revision: 11 }), { force: true })).toBe(false)
  })
})
