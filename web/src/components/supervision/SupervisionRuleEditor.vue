<script setup lang="ts">
import {
  SUPERVISOR_ACTION_OPTIONS,
  createRuleId,
  formatActionLabel,
  formatConditionPreview,
  type ConditionalRule,
  type ConditionExpression,
  type ElseIfBranch,
  type RuleAction,
  type SupervisionRule,
  type SupervisorAction,
  type ValidationIssue,
  type WhileLoopRule,
} from '@/api/supervision'
import ConditionBuilder from './ConditionBuilder.vue'
import LoopEditor from './LoopEditor.vue'

const props = withDefaults(
  defineProps<{
    modelValue: SupervisionRule[]
    stepIds?: string[]
    maxLoopIterations?: number
    disabled?: boolean
    errors?: ValidationIssue[]
  }>(),
  {
    stepIds: () => [],
    maxLoopIterations: 100,
    disabled: false,
    errors: () => [],
  },
)

const emit = defineEmits<{
  'update:modelValue': [rules: SupervisionRule[]]
}>()

function addConditionalRule() {
  const rule: ConditionalRule = {
    id: createRuleId('if'),
    type: 'if',
    condition: {
      field: 'error.category',
      operator: 'eq',
      value: 'network_timeout',
    },
    then: [{ action: 'retry' }],
    elseIf: [],
  }
  emit('update:modelValue', [...props.modelValue, rule])
}

function addWhileRule() {
  const rule: WhileLoopRule = {
    id: createRuleId('while'),
    type: 'while',
    condition: {
      field: 'ci.status',
      operator: 'eq',
      value: 'pending',
    },
    maxIterations: Math.min(30, props.maxLoopIterations),
    timeoutSeconds: 900,
    body: [
      { action: 'wait', seconds: 30 },
      { action: 'refreshChecks' },
    ],
  }
  emit('update:modelValue', [...props.modelValue, rule])
}

function updateTrigger(index: number, rule: ConditionalRule, on: string) {
  const next: ConditionalRule = { ...rule }
  if (on === 'success') next.on = 'success'
  else delete next.on
  replaceRule(index, next)
}

function replaceRule(index: number, next: SupervisionRule) {
  const copy = [...props.modelValue]
  copy.splice(index, 1, next)
  emit('update:modelValue', copy)
}

function removeRule(index: number) {
  emit(
    'update:modelValue',
    props.modelValue.filter((_, i) => i !== index),
  )
}

function moveRule(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= props.modelValue.length) return
  const copy = [...props.modelValue]
  const [item] = copy.splice(index, 1)
  copy.splice(target, 0, item!)
  emit('update:modelValue', copy)
}

function updateIfCondition(index: number, rule: ConditionalRule, condition: ConditionExpression) {
  replaceRule(index, { ...rule, condition })
}

function updateIfThenAction(index: number, rule: ConditionalRule, action: SupervisorAction) {
  const next: RuleAction = action === 'wait' ? { action, seconds: rule.then[0]?.seconds ?? 30 } : { action }
  replaceRule(index, { ...rule, then: [next] })
}

function updateIfThenWaitSeconds(index: number, rule: ConditionalRule, seconds: number) {
  replaceRule(index, { ...rule, then: [{ action: 'wait', seconds }] })
}

function addElseIf(index: number, rule: ConditionalRule) {
  const branch: ElseIfBranch = {
    condition: {
      field: 'error.category',
      operator: 'eq',
      value: 'merge_conflict',
    },
    then: [{ action: 'pause' }],
  }
  replaceRule(index, {
    ...rule,
    elseIf: [...(rule.elseIf ?? []), branch],
  })
}

function updateElseIfCondition(index: number, rule: ConditionalRule, branchIndex: number, condition: ConditionExpression) {
  const branches = [...(rule.elseIf ?? [])]
  branches.splice(branchIndex, 1, { ...branches[branchIndex]!, condition })
  replaceRule(index, { ...rule, elseIf: branches })
}

function updateElseIfAction(index: number, rule: ConditionalRule, branchIndex: number, action: SupervisorAction) {
  const branches = [...(rule.elseIf ?? [])]
  const current = branches[branchIndex]!
  const next: RuleAction = action === 'wait' ? { action, seconds: current.then[0]?.seconds ?? 30 } : { action }
  branches.splice(branchIndex, 1, { ...current, then: [next] })
  replaceRule(index, { ...rule, elseIf: branches })
}

function removeElseIf(index: number, rule: ConditionalRule, branchIndex: number) {
  const branches = (rule.elseIf ?? []).filter((_, i) => i !== branchIndex)
  replaceRule(index, { ...rule, elseIf: branches })
}

function toggleElse(index: number, rule: ConditionalRule) {
  if (rule.else && rule.else.length > 0) {
    const { else: _removed, ...rest } = rule
    replaceRule(index, rest)
  } else {
    replaceRule(index, { ...rule, else: [{ action: 'pause' }] })
  }
}

function updateElseAction(index: number, rule: ConditionalRule, action: SupervisorAction) {
  const next: RuleAction = action === 'wait' ? { action, seconds: rule.else?.[0]?.seconds ?? 30 } : { action }
  replaceRule(index, { ...rule, else: [next] })
}

function errorsForRule(index: number): ValidationIssue[] {
  const prefix = `rules[${index}]`
  return props.errors.filter((e) => e.path === prefix || e.path.startsWith(`${prefix}.`))
}

function rulePreview(rule: ConditionalRule): string {
  const parts = [`IF ${formatConditionPreview(rule.condition)} THEN ${rule.then.map(formatActionLabel).join(', ')}`]
  for (const branch of rule.elseIf ?? []) {
    parts.push(`ELSE IF ${formatConditionPreview(branch.condition)} THEN ${branch.then.map(formatActionLabel).join(', ')}`)
  }
  if (rule.else && rule.else.length > 0) {
    parts.push(`ELSE ${rule.else.map(formatActionLabel).join(', ')}`)
  }
  return parts.join(' · ')
}
</script>

<template>
  <section class="rule-editor" aria-label="Supervision rules" data-testid="supervision-rule-editor">
    <div class="editor-head">
      <div>
        <h3 class="editor-title">Execution rules</h3>
        <p class="editor-subtitle">
          Evaluated in order before default recovery policies and AI diagnosis. Safety guards always apply.
        </p>
      </div>
      <div class="editor-actions">
        <button
          type="button"
          class="add-rule-btn"
          :disabled="disabled"
          data-testid="add-conditional-rule"
          @click="addConditionalRule"
        >
          + Add If rule
        </button>
        <button
          type="button"
          class="add-rule-btn"
          :disabled="disabled"
          data-testid="add-while-rule"
          @click="addWhileRule"
        >
          + Add While loop
        </button>
      </div>
    </div>

    <p v-if="modelValue.length === 0" class="empty-rules" data-testid="rules-empty">
      No custom rules configured. Default deterministic retry and safety policies will be used.
    </p>

    <ol v-else class="rules-list" data-testid="rules-list">
      <li
        v-for="(rule, idx) in modelValue"
        :key="rule.id"
        :class="['rule-card', { 'has-error': errorsForRule(idx).length > 0 }]"
        :data-rule-id="rule.id"
        :data-testid="`rule-card-${idx}`"
      >
        <div class="rule-header">
          <div class="rule-meta">
            <span class="rule-order">#{{ idx + 1 }}</span>
            <span class="rule-type-pill">{{ rule.type === 'if' ? 'Conditional (IF)' : 'Bounded loop (WHILE)' }}</span>
            <code class="rule-id">{{ rule.id }}</code>
          </div>
          <div class="rule-controls">
            <button
              type="button"
              class="ctrl-btn"
              :disabled="disabled || idx === 0"
              :aria-label="`Move rule ${idx + 1} up`"
              title="Move rule up"
              :data-testid="`rule-move-up-${idx}`"
              @click="moveRule(idx, -1)"
            >
              ↑
            </button>
            <button
              type="button"
              class="ctrl-btn"
              :disabled="disabled || idx === modelValue.length - 1"
              :aria-label="`Move rule ${idx + 1} down`"
              title="Move rule down"
              :data-testid="`rule-move-down-${idx}`"
              @click="moveRule(idx, 1)"
            >
              ↓
            </button>
            <button
              type="button"
              class="ctrl-btn danger"
              :disabled="disabled"
              :aria-label="`Delete rule ${idx + 1}`"
              title="Remove rule"
              :data-testid="`rule-remove-${idx}`"
              @click="removeRule(idx)"
            >
              Remove
            </button>
          </div>
        </div>

        <template v-if="rule.type === 'if'">
          <label class="trigger-row">
            <span>Evaluate</span>
            <select
              :value="rule.on ?? 'failure'"
              aria-label="When the rule is evaluated"
              :disabled="disabled"
              :data-testid="`rule-trigger-${idx}`"
              @change="updateTrigger(idx, rule, ($event.target as HTMLSelectElement).value)"
            >
              <option value="failure">When a step fails</option>
              <option value="success">After a step succeeds (stop, pause or continue only)</option>
            </select>
          </label>
          <div class="clause-block">
            <span class="clause-tag">IF</span>
            <ConditionBuilder
              :model-value="rule.condition"
              :step-ids="stepIds"
              :disabled="disabled"
              :path-prefix="`rules[${idx}].condition`"
              :errors="errors"
              @update:model-value="updateIfCondition(idx, rule, $event)"
            />
          </div>

          <div class="then-row">
            <span class="clause-tag">THEN</span>
            <select
              :value="rule.then[0]?.action ?? 'retry'"
              aria-label="Then action"
              class="action-select"
              :disabled="disabled"
              :data-testid="`rule-then-action-${idx}`"
              @change="updateIfThenAction(idx, rule, ($event.target as HTMLSelectElement).value as SupervisorAction)"
            >
              <option v-for="opt in SUPERVISOR_ACTION_OPTIONS" :key="opt.id" :value="opt.id">{{ opt.label }}</option>
            </select>
            <label v-if="rule.then[0]?.action === 'wait'" class="wait-inline">
              <span>for</span>
              <input
                type="number"
                min="1"
                max="3600"
                :value="rule.then[0]?.seconds ?? 30"
                aria-label="Wait seconds"
                class="wait-input"
                :disabled="disabled"
                @input="updateIfThenWaitSeconds(idx, rule, Number(($event.target as HTMLInputElement).value))"
              />
              <span>s</span>
            </label>
          </div>

          <div
            v-for="(branch, bIdx) in rule.elseIf ?? []"
            :key="bIdx"
            class="branch-block"
            :data-testid="`rule-${idx}-elseif-${bIdx}`"
          >
            <div class="branch-head">
              <span class="clause-tag">ELSE IF</span>
              <button
                type="button"
                class="mini-btn"
                :disabled="disabled"
                :aria-label="`Remove else-if branch ${bIdx + 1}`"
                @click="removeElseIf(idx, rule, bIdx)"
              >
                Remove branch
              </button>
            </div>
            <ConditionBuilder
              :model-value="branch.condition"
              :step-ids="stepIds"
              :disabled="disabled"
              :path-prefix="`rules[${idx}].elseIf[${bIdx}].condition`"
              :errors="errors"
              @update:model-value="updateElseIfCondition(idx, rule, bIdx, $event)"
            />
            <div class="then-row">
              <span class="clause-tag">THEN</span>
              <select
                :value="branch.then[0]?.action ?? 'pause'"
                aria-label="Else-if action"
                class="action-select"
                :disabled="disabled"
                @change="updateElseIfAction(idx, rule, bIdx, ($event.target as HTMLSelectElement).value as SupervisorAction)"
              >
                <option v-for="opt in SUPERVISOR_ACTION_OPTIONS" :key="opt.id" :value="opt.id">{{ opt.label }}</option>
              </select>
            </div>
          </div>

          <div v-if="rule.else && rule.else.length > 0" class="then-row" :data-testid="`rule-${idx}-else`">
            <span class="clause-tag">ELSE</span>
            <select
              :value="rule.else[0]?.action ?? 'pause'"
              aria-label="Else action"
              class="action-select"
              :disabled="disabled"
              @change="updateElseAction(idx, rule, ($event.target as HTMLSelectElement).value as SupervisorAction)"
            >
              <option v-for="opt in SUPERVISOR_ACTION_OPTIONS" :key="opt.id" :value="opt.id">{{ opt.label }}</option>
            </select>
            <button type="button" class="mini-btn" :disabled="disabled" @click="toggleElse(idx, rule)">
              Remove ELSE
            </button>
          </div>

          <div class="branch-footer">
            <button
              type="button"
              class="mini-btn"
              :disabled="disabled"
              :data-testid="`rule-add-elseif-${idx}`"
              @click="addElseIf(idx, rule)"
            >
              + Add ELSE IF branch
            </button>
            <button
              v-if="!rule.else || rule.else.length === 0"
              type="button"
              class="mini-btn"
              :disabled="disabled"
              :data-testid="`rule-add-else-${idx}`"
              @click="toggleElse(idx, rule)"
            >
              + Add ELSE fallback
            </button>
          </div>

          <p class="rule-preview" :data-testid="`rule-preview-${idx}`">{{ rulePreview(rule) }}</p>
        </template>

        <LoopEditor
          v-else
          :model-value="rule"
          :step-ids="stepIds"
          :max-allowed-iterations="maxLoopIterations"
          :disabled="disabled"
          :path-prefix="`rules[${idx}]`"
          :errors="errors"
          @update:model-value="replaceRule(idx, $event)"
        />

        <ul v-if="errorsForRule(idx).length > 0" class="rule-errors" role="alert" :data-testid="`rule-errors-${idx}`">
          <li v-for="(err, eIdx) in errorsForRule(idx)" :key="eIdx">{{ err.message }}</li>
        </ul>
      </li>
    </ol>
  </section>
</template>

<style scoped>
.rule-editor {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.editor-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.6rem;
}
.editor-title {
  margin: 0;
  font-size: 0.85rem;
  font-weight: 600;
  color: var(--app-text);
}
.editor-subtitle {
  margin: 0.15rem 0 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.editor-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}
.add-rule-btn {
  width: auto;
  margin: 0;
  padding: 0.3rem 0.65rem;
  border: 1px solid color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
  border-radius: 0.45rem;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.78rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.add-rule-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--app-accent) 18%, transparent);
}
.empty-rules {
  margin: 0;
  padding: 0.75rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.55rem;
  font-size: 0.8rem;
  color: var(--app-muted);
  text-align: center;
}
.rules-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.rule-card {
  list-style: none;
  margin: 0;
  padding: 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-bg);
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
}
.rule-card.has-error {
  border-color: color-mix(in srgb, var(--app-danger) 55%, var(--app-border));
}
.rule-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding-bottom: 0.45rem;
  border-bottom: 1px solid var(--app-border);
}
.rule-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.4rem;
}
.rule-order {
  font-size: 0.74rem;
  font-weight: 700;
  color: var(--app-muted);
}
.rule-type-pill {
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-text);
  font-size: 0.72rem;
  font-weight: 600;
}
.rule-id {
  font-size: 0.7rem;
  color: var(--app-muted);
  padding: 0.05rem 0.3rem;
}
.rule-controls {
  display: flex;
  align-items: center;
  gap: 0.3rem;
}
.ctrl-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.74rem;
  cursor: pointer;
  box-shadow: none;
}
.ctrl-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.ctrl-btn.danger:hover:not(:disabled) {
  color: var(--app-danger);
  border-color: color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
}
.clause-block,
.branch-block {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.branch-block {
  padding-top: 0.45rem;
  border-top: 1px dashed var(--app-border);
}
.branch-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.clause-tag {
  display: inline-block;
  align-self: flex-start;
  padding: 0.12rem 0.45rem;
  border-radius: 0.35rem;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.7rem;
  font-weight: 700;
  letter-spacing: 0.04em;
}
.trigger-row {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  margin-bottom: 0.5rem;
  font-size: 0.85rem;
}
.trigger-row select {
  width: auto;
  margin: 0;
}
.then-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}
.action-select {
  width: auto;
  min-width: 11.5rem;
  height: 2rem;
  margin: 0;
  padding: 0.25rem 0.5rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
}
.wait-inline {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
.wait-input {
  width: 4.5rem;
  height: 2rem;
  margin: 0;
  padding: 0.2rem 0.4rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
}
.branch-footer {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}
.mini-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.mini-btn:hover:not(:disabled) {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.rule-preview {
  margin: 0;
  padding: 0.4rem 0.6rem;
  border-radius: 0.45rem;
  background: var(--app-code-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.74rem;
}
.rule-errors {
  margin: 0;
  padding: 0.4rem 0.65rem 0.4rem 1.4rem;
  border-radius: 0.45rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.76rem;
}
</style>
