<script setup lang="ts">
import { computed, useId } from 'vue'
import {
  CONDITION_FIELDS,
  OPERATORS_BY_TYPE,
  isConditionAll,
  isConditionAny,
  isConditionLeaf,
  isConditionNot,
  type ComparisonOperator,
  type ConditionExpression,
  type ConditionFieldMeta,
  type ConditionLeaf,
  type ValidationIssue,
} from '@/api/supervision'

defineOptions({ name: 'ConditionBuilder' })

const props = withDefaults(
  defineProps<{
    modelValue: ConditionExpression
    stepIds?: string[]
    disabled?: boolean
    depth?: number
    pathPrefix?: string
    errors?: ValidationIssue[]
  }>(),
  {
    stepIds: () => [],
    disabled: false,
    depth: 0,
    pathPrefix: 'condition',
    errors: () => [],
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: ConditionExpression]
}>()

const uid = useId()

const allFields = computed<ConditionFieldMeta[]>(() => {
  const dynamic: ConditionFieldMeta[] = []
  for (const id of props.stepIds) {
    dynamic.push(
      {
        id: `steps.${id}.status`,
        label: `Step "${id}" status`,
        type: 'enum',
        options: [
          { value: 'pending', label: 'Pending' },
          { value: 'running', label: 'Running' },
          { value: 'succeeded', label: 'Succeeded' },
          { value: 'failed', label: 'Failed' },
          { value: 'canceled', label: 'Canceled' },
        ],
      },
      {
        id: `steps.${id}.output`,
        label: `Step "${id}" output`,
        type: 'string',
      },
    )
  }
  return [...CONDITION_FIELDS, ...dynamic]
})

function fieldMetaFor(fieldId: string): ConditionFieldMeta {
  return (
    allFields.value.find((f) => f.id === fieldId) ?? {
      id: fieldId,
      label: fieldId,
      type: 'string',
    }
  )
}

function defaultLeaf(): ConditionLeaf {
  return {
    field: 'error.category',
    operator: 'eq',
    value: 'network_timeout',
  }
}

function defaultValueFor(meta: ConditionFieldMeta, operator: ComparisonOperator): unknown {
  if (operator === 'exists') return undefined
  if (operator === 'in') {
    if (meta.options && meta.options.length > 0) return [meta.options[0]!.value]
    return []
  }
  if (meta.type === 'boolean') return false
  if (meta.type === 'number') return 0
  if (meta.type === 'enum' && meta.options && meta.options.length > 0) return meta.options[0]!.value
  return ''
}

const isLeaf = computed(() => isConditionLeaf(props.modelValue))
const isAll = computed(() => isConditionAll(props.modelValue))
const isAny = computed(() => isConditionAny(props.modelValue))
const isNot = computed(() => isConditionNot(props.modelValue))

const leaf = computed(() => (isConditionLeaf(props.modelValue) ? props.modelValue : null))
const leafMeta = computed(() => (leaf.value ? fieldMetaFor(leaf.value.field) : null))
const leafOperators = computed(() => OPERATORS_BY_TYPE[leafMeta.value?.type ?? 'string'])

const groupChildren = computed<ConditionExpression[]>(() => {
  if (isConditionAll(props.modelValue)) return props.modelValue.all
  if (isConditionAny(props.modelValue)) return props.modelValue.any
  return []
})

const groupKind = computed<'all' | 'any'>(() => (isConditionAny(props.modelValue) ? 'any' : 'all'))

const directErrors = computed(() =>
  props.errors.filter(
    (e) =>
      e.path === props.pathPrefix ||
      e.path === `${props.pathPrefix}.field` ||
      e.path === `${props.pathPrefix}.operator` ||
      e.path === `${props.pathPrefix}.value`,
  ),
)

function onFieldChange(nextField: string) {
  if (!leaf.value) return
  const meta = fieldMetaFor(nextField)
  const allowedOps = OPERATORS_BY_TYPE[meta.type]
  const nextOp = allowedOps.some((o) => o.id === leaf.value!.operator) ? leaf.value.operator : allowedOps[0]!.id
  emit('update:modelValue', {
    field: nextField,
    operator: nextOp,
    ...(nextOp === 'exists' ? {} : { value: defaultValueFor(meta, nextOp) }),
  })
}

function onOperatorChange(nextOp: ComparisonOperator) {
  if (!leaf.value || !leafMeta.value) return
  if (nextOp === 'exists') {
    emit('update:modelValue', { field: leaf.value.field, operator: nextOp })
    return
  }
  const currentVal = leaf.value.value
  let nextVal: unknown = currentVal
  if (nextOp === 'in' && !Array.isArray(currentVal)) {
    nextVal = currentVal !== undefined && currentVal !== '' ? [String(currentVal)] : defaultValueFor(leafMeta.value, nextOp)
  } else if (nextOp !== 'in' && Array.isArray(currentVal)) {
    nextVal = currentVal[0] ?? defaultValueFor(leafMeta.value, nextOp)
  } else if (currentVal === undefined) {
    nextVal = defaultValueFor(leafMeta.value, nextOp)
  }
  emit('update:modelValue', {
    field: leaf.value.field,
    operator: nextOp,
    value: nextVal,
  })
}

function onValueChange(nextValue: unknown) {
  if (!leaf.value) return
  emit('update:modelValue', {
    field: leaf.value.field,
    operator: leaf.value.operator,
    value: nextValue,
  })
}

function onListInput(raw: string) {
  const items = raw
    .split(',')
    .map((part) => part.trim())
    .filter(Boolean)
  onValueChange(items)
}

function toggleEnumListValue(optionValue: string) {
  if (!leaf.value) return
  const current = Array.isArray(leaf.value.value) ? [...(leaf.value.value as string[])] : []
  const idx = current.indexOf(optionValue)
  if (idx >= 0) current.splice(idx, 1)
  else current.push(optionValue)
  onValueChange(current)
}

function wrapInGroup(kind: 'all' | 'any') {
  const current = props.modelValue
  const second = defaultLeaf()
  emit('update:modelValue', kind === 'all' ? { all: [current, second] } : { any: [current, second] })
}

function switchGroupKind(kind: 'all' | 'any') {
  const items = [...groupChildren.value]
  emit('update:modelValue', kind === 'all' ? { all: items } : { any: items })
}

function addGroupChild() {
  const items = [...groupChildren.value, defaultLeaf()]
  emit('update:modelValue', groupKind.value === 'all' ? { all: items } : { any: items })
}

function updateGroupChild(index: number, next: ConditionExpression) {
  const items = [...groupChildren.value]
  items.splice(index, 1, next)
  emit('update:modelValue', groupKind.value === 'all' ? { all: items } : { any: items })
}

function removeGroupChild(index: number) {
  const items = groupChildren.value.filter((_, i) => i !== index)
  if (items.length === 1) {
    emit('update:modelValue', items[0]!)
  } else if (items.length > 1) {
    emit('update:modelValue', groupKind.value === 'all' ? { all: items } : { any: items })
  } else {
    emit('update:modelValue', defaultLeaf())
  }
}

function unwrapNot() {
  if (isConditionNot(props.modelValue)) {
    emit('update:modelValue', props.modelValue.not)
  }
}

function updateNotChild(next: ConditionExpression) {
  emit('update:modelValue', { not: next })
}
</script>

<template>
  <div :class="['condition-builder', { nested: depth > 0 }]" :data-testid="`condition-builder-${depth}`">
    <template v-if="isLeaf && leaf && leafMeta">
      <div class="leaf-row">
        <select
          :id="`cond-field-${uid}`"
          :value="leaf.field"
          aria-label="Condition field"
          class="cond-select field-select"
          :disabled="disabled"
          data-testid="condition-field-select"
          @change="onFieldChange(($event.target as HTMLSelectElement).value)"
        >
          <option v-for="f in allFields" :key="f.id" :value="f.id">{{ f.label }}</option>
          <option v-if="!allFields.some((f) => f.id === leaf!.field)" :value="leaf.field">{{ leaf.field }}</option>
        </select>

        <select
          :id="`cond-op-${uid}`"
          :value="leaf.operator"
          aria-label="Condition operator"
          class="cond-select op-select"
          :disabled="disabled"
          data-testid="condition-operator-select"
          @change="onOperatorChange(($event.target as HTMLSelectElement).value as ComparisonOperator)"
        >
          <option v-for="op in leafOperators" :key="op.id" :value="op.id">{{ op.label }}</option>
        </select>

        <template v-if="leaf.operator !== 'exists'">
          <!-- Enum multi-select for `in` -->
          <div
            v-if="leaf.operator === 'in' && leafMeta.type === 'enum' && leafMeta.options"
            class="enum-multi"
            role="group"
            aria-label="Allowed values"
            data-testid="condition-value-multi"
          >
            <label v-for="opt in leafMeta.options" :key="opt.value" class="enum-chip">
              <input
                type="checkbox"
                :checked="Array.isArray(leaf.value) && leaf.value.includes(opt.value)"
                :disabled="disabled"
                @change="toggleEnumListValue(opt.value)"
              />
              <span>{{ opt.label }}</span>
            </label>
          </div>

          <!-- Comma-separated list for non-enum `in` -->
          <input
            v-else-if="leaf.operator === 'in'"
            type="text"
            class="cond-input"
            aria-label="Comma-separated values"
            placeholder="value1, value2"
            :value="Array.isArray(leaf.value) ? leaf.value.join(', ') : ''"
            :disabled="disabled"
            data-testid="condition-value-input"
            @input="onListInput(($event.target as HTMLInputElement).value)"
          />

          <!-- Enum single select -->
          <select
            v-else-if="leafMeta.type === 'enum' && leafMeta.options"
            class="cond-select val-select"
            aria-label="Condition value"
            :value="String(leaf.value ?? '')"
            :disabled="disabled"
            data-testid="condition-value-select"
            @change="onValueChange(($event.target as HTMLSelectElement).value)"
          >
            <option v-for="opt in leafMeta.options" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
          </select>

          <!-- Boolean select -->
          <select
            v-else-if="leafMeta.type === 'boolean'"
            class="cond-select val-select"
            aria-label="Boolean value"
            :value="String(Boolean(leaf.value))"
            :disabled="disabled"
            data-testid="condition-value-select"
            @change="onValueChange(($event.target as HTMLSelectElement).value === 'true')"
          >
            <option value="true">True</option>
            <option value="false">False</option>
          </select>

          <!-- Number input -->
          <input
            v-else-if="leafMeta.type === 'number'"
            type="number"
            class="cond-input num-input"
            aria-label="Numeric value"
            :value="typeof leaf.value === 'number' ? leaf.value : Number(leaf.value ?? 0)"
            :disabled="disabled"
            data-testid="condition-value-input"
            @input="onValueChange(Number(($event.target as HTMLInputElement).value))"
          />

          <!-- String input -->
          <input
            v-else
            type="text"
            class="cond-input"
            aria-label="Condition value"
            placeholder="Value…"
            :value="String(leaf.value ?? '')"
            :disabled="disabled"
            data-testid="condition-value-input"
            @input="onValueChange(($event.target as HTMLInputElement).value)"
          />
        </template>

        <button
          v-if="depth < 3"
          type="button"
          class="mini-btn"
          :disabled="disabled"
          title="Combine with AND"
          data-testid="condition-add-and"
          @click="wrapInGroup('all')"
        >
          + AND
        </button>
        <button
          v-if="depth < 3"
          type="button"
          class="mini-btn"
          :disabled="disabled"
          title="Combine with OR"
          data-testid="condition-add-or"
          @click="wrapInGroup('any')"
        >
          + OR
        </button>
      </div>
    </template>

    <template v-else-if="isAll || isAny">
      <div class="group-box" data-testid="condition-group">
        <div class="group-head">
          <div class="group-toggle" role="group" aria-label="Logical operator">
            <button
              type="button"
              :class="['logic-btn', { active: groupKind === 'all' }]"
              :aria-pressed="groupKind === 'all'"
              :disabled="disabled"
              data-testid="condition-group-all"
              @click="switchGroupKind('all')"
            >
              Match ALL (AND)
            </button>
            <button
              type="button"
              :class="['logic-btn', { active: groupKind === 'any' }]"
              :aria-pressed="groupKind === 'any'"
              :disabled="disabled"
              data-testid="condition-group-any"
              @click="switchGroupKind('any')"
            >
              Match ANY (OR)
            </button>
          </div>
          <button
            type="button"
            class="mini-btn"
            :disabled="disabled"
            data-testid="condition-group-add"
            @click="addGroupChild"
          >
            + Add condition
          </button>
        </div>

        <div class="group-children">
          <div v-for="(child, idx) in groupChildren" :key="idx" class="group-child-row">
            <ConditionBuilder
              :model-value="child"
              :step-ids="stepIds"
              :disabled="disabled"
              :depth="depth + 1"
              :path-prefix="`${pathPrefix}.${groupKind}[${idx}]`"
              :errors="errors"
              @update:model-value="updateGroupChild(idx, $event)"
            />
            <button
              type="button"
              class="remove-btn"
              :aria-label="`Remove condition ${idx + 1}`"
              :disabled="disabled"
              data-testid="condition-group-remove"
              @click="removeGroupChild(idx)"
            >
              ×
            </button>
          </div>
        </div>
      </div>
    </template>

    <template v-else-if="isNot && isConditionNot(modelValue)">
      <div class="group-box not-box">
        <div class="group-head">
          <span class="not-label">NOT</span>
          <button type="button" class="mini-btn" :disabled="disabled" @click="unwrapNot">Remove NOT</button>
        </div>
        <ConditionBuilder
          :model-value="modelValue.not"
          :step-ids="stepIds"
          :disabled="disabled"
          :depth="depth + 1"
          :path-prefix="`${pathPrefix}.not`"
          :errors="errors"
          @update:model-value="updateNotChild"
        />
      </div>
    </template>

    <p v-for="(err, idx) in directErrors" :key="idx" role="alert" class="field-error" data-testid="condition-error">
      {{ err.message }}
    </p>
  </div>
</template>

<style scoped>
.condition-builder {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  min-width: 0;
  flex: 1;
}
.leaf-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}
.cond-select,
.cond-input {
  width: auto;
  height: 2rem;
  margin: 0;
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.8rem;
}
.field-select {
  min-width: 9.5rem;
}
.op-select {
  min-width: 7.5rem;
}
.val-select,
.cond-input {
  min-width: 9rem;
}
.num-input {
  width: 5.5rem;
  min-width: 5.5rem;
}
.enum-multi {
  display: flex;
  flex-wrap: wrap;
  gap: 0.3rem;
  padding: 0.25rem 0.4rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
}
.enum-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  margin: 0;
  font-size: 0.74rem;
  color: var(--app-text);
  cursor: pointer;
}
.enum-chip input {
  width: 0.8rem;
  height: 0.8rem;
  margin: 0;
}
.group-box {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.55rem 0.65rem;
  border: 1px solid var(--app-border);
  border-left: 3px solid var(--app-accent);
  border-radius: 0.5rem;
  background: var(--app-surface);
}
.group-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.4rem;
}
.group-toggle {
  display: inline-flex;
  gap: 0.2rem;
}
.logic-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.logic-btn.active {
  border-color: var(--app-accent);
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.not-label {
  font-size: 0.75rem;
  font-weight: 700;
  color: var(--app-warning);
}
.group-children {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
}
.group-child-row {
  display: flex;
  align-items: flex-start;
  gap: 0.35rem;
}
.mini-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.5rem;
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
.remove-btn {
  width: 1.75rem;
  height: 2rem;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.95rem;
  line-height: 1;
  cursor: pointer;
  box-shadow: none;
  flex: none;
}
.remove-btn:hover:not(:disabled) {
  color: var(--app-danger);
  border-color: color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
}
.field-error {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-danger);
}
</style>
