<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import {
  ROLE_DESCRIPTIONS,
  ROLE_LABELS,
  ROLE_ORDER,
  type UserRole,
} from '@/api/auth'
import type { RoleDefinition, User } from '@/api/users'
import RolePermissionMatrix from './RolePermissionMatrix.vue'

export interface UserFormPayload {
  username: string
  displayName: string
  email: string | null
  role: UserRole
  reason?: string
}

const props = withDefaults(
  defineProps<{
    mode: 'create' | 'edit'
    user?: User | null
    roles?: RoleDefinition[]
    busy?: boolean
    error?: string
    errorCode?: string | null
  }>(),
  {
    user: null,
    roles: () => [],
    busy: false,
    error: '',
    errorCode: null,
  },
)

const emit = defineEmits<{
  submit: [payload: UserFormPayload]
  cancel: []
}>()

const uid = useId()
const username = ref('')
const displayName = ref('')
const email = ref('')
const role = ref<UserRole>('operator')
const reason = ref('')
const fieldErrors = ref<Record<string, string>>({})

watch(
  () => [props.mode, props.user] as const,
  ([mode, user]) => {
    fieldErrors.value = {}
    if (mode === 'edit' && user) {
      username.value = user.username
      displayName.value = user.displayName
      email.value = user.email ?? ''
      role.value = user.role
      reason.value = ''
    } else {
      username.value = ''
      displayName.value = ''
      email.value = ''
      role.value = 'operator'
      reason.value = ''
    }
  },
  { immediate: true },
)

const roleChanged = computed(
  () => props.mode === 'edit' && props.user !== null && role.value !== props.user.role,
)

const usernameError = computed(() => {
  if (fieldErrors.value.username) return fieldErrors.value.username
  if (props.errorCode === 'USERNAME_EXISTS') return props.error || 'That username is already in use.'
  return ''
})

const roleError = computed(() => {
  if (fieldErrors.value.role) return fieldErrors.value.role
  if (props.errorCode === 'INVALID_ROLE' || props.errorCode === 'LAST_ADMIN_REQUIRED') {
    return props.error
  }
  return ''
})

function validate(): boolean {
  const errs: Record<string, string> = {}
  if (props.mode === 'create') {
    const trimmedUser = username.value.trim()
    if (!trimmedUser) {
      errs.username = 'Username is required.'
    } else if (!/^[a-zA-Z0-9._-]{2,64}$/.test(trimmedUser)) {
      errs.username = 'Use 2–64 letters, numbers, dots, underscores, or hyphens.'
    }
  }
  if (!displayName.value.trim()) {
    errs.displayName = 'Display name is required.'
  }
  if (email.value.trim() && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.value.trim())) {
    errs.email = 'Enter a valid email address or leave blank.'
  }
  if (!ROLE_ORDER.includes(role.value)) {
    errs.role = 'Select a valid role.'
  }
  fieldErrors.value = errs
  return Object.keys(errs).length === 0
}

function onSubmit() {
  if (props.busy) return
  if (!validate()) return
  emit('submit', {
    username: username.value.trim(),
    displayName: displayName.value.trim(),
    email: email.value.trim() ? email.value.trim() : null,
    role: role.value,
    ...(reason.value.trim() ? { reason: reason.value.trim() } : {}),
  })
}
</script>

<template>
  <form class="user-form" novalidate data-testid="user-form" @submit.prevent="onSubmit">
    <div v-if="mode === 'create'" class="form-field">
      <label :for="`uf-username-${uid}`">Username</label>
      <input
        :id="`uf-username-${uid}`"
        v-model="username"
        type="text"
        autocomplete="off"
        required
        placeholder="e.g. alex.nguyen"
        :disabled="busy"
        :aria-invalid="usernameError ? 'true' : undefined"
        :aria-describedby="usernameError ? `uf-username-err-${uid}` : undefined"
        data-testid="user-form-username"
      />
      <p v-if="usernameError" :id="`uf-username-err-${uid}`" role="alert" class="field-error" data-testid="user-form-username-error">
        {{ usernameError }}
      </p>
    </div>

    <div v-else-if="user" class="readonly-meta">
      <span class="meta-label">Username</span>
      <code>{{ user.username }}</code>
    </div>

    <div class="form-field">
      <label :for="`uf-display-${uid}`">Display name</label>
      <input
        :id="`uf-display-${uid}`"
        v-model="displayName"
        type="text"
        required
        placeholder="Alex Nguyen"
        :disabled="busy"
        :aria-invalid="fieldErrors.displayName ? 'true' : undefined"
        :aria-describedby="fieldErrors.displayName ? `uf-display-err-${uid}` : undefined"
        data-testid="user-form-display-name"
      />
      <p v-if="fieldErrors.displayName" :id="`uf-display-err-${uid}`" role="alert" class="field-error">
        {{ fieldErrors.displayName }}
      </p>
    </div>

    <div class="form-field">
      <label :for="`uf-email-${uid}`">Email <span class="opt">(optional)</span></label>
      <input
        :id="`uf-email-${uid}`"
        v-model="email"
        type="email"
        placeholder="alex@example.com"
        :disabled="busy"
        :aria-invalid="fieldErrors.email ? 'true' : undefined"
        :aria-describedby="fieldErrors.email ? `uf-email-err-${uid}` : undefined"
        data-testid="user-form-email"
      />
      <p v-if="fieldErrors.email" :id="`uf-email-err-${uid}`" role="alert" class="field-error">
        {{ fieldErrors.email }}
      </p>
    </div>

    <div class="form-field">
      <label :for="`uf-role-${uid}`">Role</label>
      <select
        :id="`uf-role-${uid}`"
        v-model="role"
        :disabled="busy"
        :aria-invalid="roleError ? 'true' : undefined"
        :aria-describedby="roleError ? `uf-role-err-${uid}` : `uf-role-desc-${uid}`"
        data-testid="user-form-role"
      >
        <option v-for="r in ROLE_ORDER" :key="r" :value="r">
          {{ ROLE_LABELS[r] }}
        </option>
      </select>
      <small :id="`uf-role-desc-${uid}`" class="field-hint">{{ ROLE_DESCRIPTIONS[role] }}</small>
      <p v-if="roleError" :id="`uf-role-err-${uid}`" role="alert" class="field-error" data-testid="user-form-role-error">
        {{ roleError }}
      </p>
    </div>

    <RolePermissionMatrix
      v-if="roleChanged && user"
      :previous-role="user.role"
      :next-role="role"
      :roles="roles"
    />
    <RolePermissionMatrix
      v-else
      :selected-role="role"
      :roles="roles"
    />

    <div v-if="roleChanged" class="form-field">
      <label :for="`uf-reason-${uid}`">Reason for role change <span class="opt">(recorded in audit log)</span></label>
      <input
        :id="`uf-reason-${uid}`"
        v-model="reason"
        type="text"
        placeholder="e.g. Responsible for supervision policy management"
        :disabled="busy"
        data-testid="user-form-reason"
      />
    </div>

    <p
      v-if="error && errorCode !== 'USERNAME_EXISTS' && errorCode !== 'INVALID_ROLE' && errorCode !== 'LAST_ADMIN_REQUIRED'"
      role="alert"
      class="form-error"
      data-testid="user-form-error"
    >
      {{ error }}
    </p>

    <footer class="form-actions">
      <button type="button" class="btn-secondary" :disabled="busy" data-testid="user-form-cancel" @click="emit('cancel')">
        Cancel
      </button>
      <button type="submit" class="btn-primary" :disabled="busy" :aria-busy="busy" data-testid="user-form-submit">
        {{ busy ? (mode === 'create' ? 'Creating…' : 'Saving…') : (mode === 'create' ? 'Create user' : 'Save changes') }}
      </button>
    </footer>
  </form>
</template>

<style scoped>
.user-form {
  display: flex;
  flex-direction: column;
  gap: 0.9rem;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.form-field label {
  margin: 0;
  font-size: 0.83rem;
  font-weight: 600;
  color: var(--app-text);
}
.opt {
  font-weight: 400;
  color: var(--app-muted);
}
.form-field input,
.form-field select {
  margin: 0;
  font-size: 0.86rem;
}
.field-hint {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.field-error,
.form-error {
  margin: 0;
  padding: 0.45rem 0.65rem;
  border-radius: 0.45rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.78rem;
}
.readonly-meta {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.45rem 0.65rem;
  border-radius: 0.45rem;
  background: var(--app-surface);
  font-size: 0.82rem;
}
.meta-label {
  color: var(--app-muted);
}
.form-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  padding-top: 0.4rem;
}
.btn-secondary,
.btn-primary {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
