// Helpers for laying out workflow steps that run in parallel.

/**
 * Groups consecutive steps that wait for exactly the same steps. Steps in a
 * group start together, so they are shown side by side. A plain sequential
 * step waits only for the step before it and so is always a group of one.
 */
export function parallelGroups<T>(steps: readonly T[], needsOf: (step: T, index: number) => readonly (string | number)[]): number[][] {
  const groups: number[][] = []
  let previous: string | undefined
  steps.forEach((step, index) => {
    const key = needsOf(step, index).map(String).sort().join('\u0000')
    const last = groups[groups.length - 1]
    if (last && key === previous) last.push(index)
    else groups.push([index])
    previous = key
  })
  return groups
}

/** Joins names as "a", "a and b" or "a, b and c". */
export function listNames(names: readonly string[]): string {
  if (names.length <= 1) return names[0] ?? ''
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/** A step in the workflow editor. needs holds step keys, so renaming a step keeps its links. */
export interface GraphStep {
  key: number
  /** Keys of the steps this one waits for; undefined means the step before it. */
  needs?: number[]
}

/** The keys step index waits for, with the implicit previous step spelled out. */
export function resolvedNeeds(steps: readonly GraphStep[], index: number): number[] {
  const step = steps[index]
  if (!step) return []
  if (step.needs) return step.needs
  const previous = steps[index - 1]
  return previous ? [previous.key] : []
}

/** Spells out every step's needs, so inserting or moving steps cannot change what waits for what. */
export function makeExplicit(steps: GraphStep[]): void {
  const resolved = steps.map((_, index) => [...resolvedNeeds(steps, index)])
  steps.forEach((step, index) => (step.needs = resolved[index]))
}

/** Indexes of the parallel group that contains index. */
export function groupOf(steps: readonly GraphStep[], index: number): number[] {
  return parallelGroups(steps, (_, i) => resolvedNeeds(steps, i)).find((group) => group.includes(index)) ?? [index]
}

/** Where insertParallel and insertAfterGroup put the new step. */
export function insertionIndex(steps: readonly GraphStep[], index: number): number {
  const group = groupOf(steps, index)
  return group[group.length - 1]! + 1
}

/**
 * Adds step as a sibling of steps[index]: it waits for the same steps and runs
 * alongside. Later steps that waited for the whole group wait for it too.
 * Returns the new step's index.
 */
export function insertParallel<T extends GraphStep>(steps: T[], index: number, step: T): number {
  makeExplicit(steps)
  const members = groupOf(steps, index).map((i) => steps[i]!.key)
  const at = insertionIndex(steps, index)
  step.needs = [...resolvedNeeds(steps, index)]
  for (const later of steps.slice(at)) {
    if (members.every((key) => later.needs!.includes(key))) later.needs!.push(step.key)
  }
  steps.splice(at, 0, step)
  return at
}

/**
 * Adds step after the group containing steps[index]; it waits for every step
 * in the group. Later steps that waited for the whole group now wait for it
 * instead. Returns the new step's index.
 */
export function insertAfterGroup<T extends GraphStep>(steps: T[], index: number, step: T): number {
  makeExplicit(steps)
  const members = groupOf(steps, index).map((i) => steps[i]!.key)
  const at = insertionIndex(steps, index)
  step.needs = [...members]
  for (const later of steps.slice(at)) {
    if (members.every((key) => later.needs!.includes(key))) {
      later.needs = [...later.needs!.filter((key) => !members.includes(key)), step.key]
    }
  }
  steps.splice(at, 0, step)
  return at
}

/** Removes steps[index]; steps that waited for it wait for what it waited for. */
export function removeStep(steps: GraphStep[], index: number): void {
  const removed = steps[index]
  if (!removed) return
  const inherited = resolvedNeeds(steps, index)
  for (const step of steps) {
    if (step !== removed && step.needs?.includes(removed.key)) {
      step.needs = [...new Set([...step.needs.filter((key) => key !== removed.key), ...inherited])]
    }
  }
  steps.splice(index, 1)
}

/**
 * Whether steps[from] can swap with its neighbour at to. A step must stay
 * below the steps it needs.
 */
export function canMove(steps: readonly GraphStep[], from: number, to: number): boolean {
  if (to < 0 || to >= steps.length || Math.abs(to - from) !== 1) return false
  const [upper, lower] = to < from ? [steps[to]!, steps[from]!] : [steps[from]!, steps[to]!]
  return !lower.needs?.includes(upper.key)
}

/** Keys of every step that steps[index] waits for, directly or through other steps. */
export function ancestors(steps: readonly GraphStep[], index: number): Set<number> {
  const position = new Map(steps.map((step, i) => [step.key, i]))
  const found = new Set<number>()
  const pending = [...resolvedNeeds(steps, index)]
  while (pending.length > 0) {
    const key = pending.pop()!
    if (found.has(key)) continue
    found.add(key)
    const i = position.get(key)
    if (i !== undefined) pending.push(...resolvedNeeds(steps, i))
  }
  return found
}

export type DropTarget =
  | { kind: 'stage'; stage: number }
  | { kind: 'parallel'; stepIndex: number }

export interface DropValidation {
  valid: boolean
  noOp?: boolean
  reason?: string
}

const STEP_REF_RE = /\{\{\s*steps\.([a-zA-Z0-9_-]+)\.output\s*\}\}/g

/** Extracts all step IDs referenced via {{ steps.<id>.output }} in the given text. */
export function extractStepRefs(text: string): string[] {
  const refs = new Set<string>()
  let match: RegExpExecArray | null
  STEP_REF_RE.lastIndex = 0
  while ((match = STEP_REF_RE.exec(text)) !== null) {
    if (match[1]) refs.add(match[1])
  }
  return [...refs]
}

interface StagePlan<T extends GraphStep> {
  stages: T[][]
  noOp: boolean
}

function buildDropStages<T extends GraphStep>(
  steps: readonly T[],
  fromIndex: number,
  target: DropTarget,
): StagePlan<T> | null {
  const dragged = steps[fromIndex]
  if (!dragged) return null

  const groups = parallelGroups(steps, (_, i) => resolvedNeeds(steps, i))
  const fromStage = groups.findIndex((g) => g.includes(fromIndex))
  if (fromStage === -1) return null

  if (target.kind === 'parallel') {
    const targetStep = steps[target.stepIndex]
    if (!targetStep) return null
    if (target.stepIndex === fromIndex || groups[fromStage]!.includes(target.stepIndex)) {
      return { stages: groups.map((g) => g.map((i) => steps[i]!)), noOp: true }
    }
    const stages = groups
      .map((g) => g.filter((i) => i !== fromIndex).map((i) => steps[i]!))
      .filter((g) => g.length > 0)
    const destStage = stages.find((g) => g.some((s) => s.key === targetStep.key))
    if (!destStage) return null
    destStage.push(dragged)
    return { stages, noOp: false }
  }

  // target.kind === 'stage'
  if (target.stage < 0 || target.stage > groups.length) return null
  if (groups[fromStage]!.length === 1 && (target.stage === fromStage || target.stage === fromStage + 1)) {
    return { stages: groups.map((g) => g.map((i) => steps[i]!)), noOp: true }
  }

  let insertAt = target.stage
  const stages: T[][] = []
  groups.forEach((g, gIdx) => {
    const kept = g.filter((i) => i !== fromIndex).map((i) => steps[i]!)
    if (kept.length > 0) {
      stages.push(kept)
    } else if (gIdx < target.stage) {
      insertAt--
    }
  })
  stages.splice(Math.max(0, Math.min(insertAt, stages.length)), 0, [dragged])
  return { stages, noOp: false }
}

/**
 * Validates whether dragging steps[fromIndex] to target satisfies all
 * {{ steps.<id>.output }} prompt references.
 */
export function validateDrop<T extends GraphStep & { id: string }>(
  steps: readonly T[],
  fromIndex: number,
  target: DropTarget,
  refsOf: (step: T) => readonly string[],
): DropValidation {
  const plan = buildDropStages(steps, fromIndex, target)
  if (!plan) return { valid: false, reason: 'Invalid drop target' }
  if (plan.noOp) return { valid: true, noOp: true }

  const stageById = new Map<string, number>()
  plan.stages.forEach((stage, sIdx) => {
    for (const step of stage) {
      const id = step.id.trim()
      if (id) stageById.set(id, sIdx)
    }
  })

  const dragged = steps[fromIndex]!
  const draggedId = dragged.id.trim()

  for (let sIdx = 0; sIdx < plan.stages.length; sIdx++) {
    for (const step of plan.stages[sIdx]!) {
      for (const refId of refsOf(step)) {
        const refStage = stageById.get(refId)
        if (refStage === undefined) continue
        if (refStage >= sIdx) {
          if (step.key === dragged.key) {
            return { valid: false, reason: `Needs output from "${refId}"` }
          }
          if (draggedId && refId === draggedId) {
            return { valid: false, reason: `"${step.id.trim() || 'Step'}" uses output from "${draggedId}"` }
          }
          return { valid: false, reason: `"${step.id.trim() || 'Step'}" needs output from "${refId}"` }
        }
      }
    }
  }

  return { valid: true, noOp: false }
}

/**
 * Moves steps[fromIndex] to target (either a sequential stage or into a
 * parallel group) and rewires `needs` to match the resulting stage graph.
 * Returns the moved step's new index, or -1 if the move is a no-op / invalid.
 */
export function moveStepToTarget<T extends GraphStep>(
  steps: T[],
  fromIndex: number,
  target: DropTarget,
): number {
  const plan = buildDropStages(steps, fromIndex, target)
  if (!plan || plan.noOp) return -1

  const dragged = steps[fromIndex]!
  const hasParallel = plan.stages.some((stage) => stage.length > 1)
  const reordered: T[] = []

  plan.stages.forEach((stage, sIdx) => {
    const prevKeys = sIdx === 0 ? [] : plan.stages[sIdx - 1]!.map((s) => s.key)
    for (const step of stage) {
      if (hasParallel) {
        step.needs = [...prevKeys]
      } else {
        delete step.needs
      }
      reordered.push(step)
    }
  })

  steps.splice(0, steps.length, ...reordered)
  return steps.findIndex((s) => s.key === dragged.key)
}
