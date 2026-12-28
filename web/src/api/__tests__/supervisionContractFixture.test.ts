import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/api/client'
import {
  CONDITION_FIELDS,
  FAILURE_CATEGORIES,
  LOOP_ACTION_OPTIONS,
  OPERATORS_BY_TYPE,
  REQUESTABLE_CAPABILITIES,
  SUPERVISOR_ACTION_OPTIONS,
  createDefaultSupervisionConfig,
} from '@/api/supervision'

// The same file is checked against the Go validator in
// internal/domain/services/supervision_contract_test.go.
interface Contract {
  fields: Record<string, 'string' | 'number' | 'boolean' | 'list'>
  enumValues: Record<string, string[]>
  operators: string[]
  actions: string[]
  capabilities: string[]
  failureCategories: string[]
  retryableCategories: string[]
}

const contract = JSON.parse(
  // Vitest runs from web/, so the repository root is one level up.
  readFileSync(resolve(process.cwd(), '..', 'docs', 'fixtures', 'supervision-contract.json'), 'utf8'),
) as Contract

const sorted = (values: string[]) => [...values].sort()

describe('supervision catalogs match the shared backend contract', () => {
  it('offers only condition fields the backend knows, with compatible types and values', () => {
    for (const field of CONDITION_FIELDS) {
      const backendType = contract.fields[field.id]
      expect(backendType, field.id).toBeDefined()
      const expected = field.type === 'enum' ? 'string' : field.type
      expect(expected, field.id).toBe(backendType)
      const values = contract.enumValues[field.id]
      if (values && field.options) {
        expect(sorted(field.options.map((o) => o.value)), field.id).toEqual(sorted(values))
      }
    }
  })

  it('uses only backend operators, actions, capabilities and failure categories', () => {
    for (const ops of Object.values(OPERATORS_BY_TYPE)) {
      for (const op of ops) expect(contract.operators).toContain(op.id)
    }
    for (const op of OPERATORS_BY_TYPE.list) expect(['contains', 'exists']).toContain(op.id)
    for (const a of [...SUPERVISOR_ACTION_OPTIONS, ...LOOP_ACTION_OPTIONS]) expect(contract.actions).toContain(a.id)
    for (const c of REQUESTABLE_CAPABILITIES) expect(contract.capabilities).toContain(c.id)
    // The backend never grants conflict resolution, so it is not offered.
    expect(REQUESTABLE_CAPABILITIES.map((c) => c.id)).not.toContain('conflict_resolution')
    expect(sorted(FAILURE_CATEGORIES.map((c) => c.id))).toEqual(sorted(contract.failureCategories))
    expect(sorted(FAILURE_CATEGORIES.filter((c) => c.defaultRetryable).map((c) => c.id))).toEqual(
      sorted(contract.retryableCategories),
    )
    for (const e of createDefaultSupervisionConfig().retryPolicy.eligibleErrors) {
      expect(contract.retryableCategories).toContain(e)
    }
  })
})

describe('supervised run and chat creation payloads', () => {
  afterEach(() => vi.restoreAllMocks())

  it('sends an inline policy on POST /api/runs with supervise: true', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(JSON.stringify({ id: 'run-1' }), { status: 201, headers: { 'Content-Type': 'application/json' } }))
    const config = createDefaultSupervisionConfig(true)
    await api.startRun('feature-implementation', { brief: 'b' }, undefined, undefined, undefined, undefined, undefined, {
      supervise: true,
      supervision: config,
    })
    const body = JSON.parse(String(fetchSpy.mock.calls[0]![1]!.body))
    expect(body.supervise).toBe(true)
    expect(body.supervision).toEqual(config)
    expect(body.chatId).toBeUndefined()
  })

  it('omits supervision on POST /api/chats when disabled', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(JSON.stringify({ id: 'chat-1' }), { status: 201, headers: { 'Content-Type': 'application/json' } }))
    await api.createChat('claude', 'hi', createDefaultSupervisionConfig(false))
    expect(JSON.parse(String(fetchSpy.mock.calls[0]![1]!.body))).toEqual({ provider: 'claude', content: 'hi' })
  })
})
