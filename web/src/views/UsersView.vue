<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  formatAuthError,
  ROLE_LABELS,
  ROLE_ORDER,
  type UserRole,
  type UserStatus,
} from '@/api/auth'
import { api, ApiError } from '@/api/client'
import type { RoleDefinition, User } from '@/api/users'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import DisableUserDialog from '@/components/identity/DisableUserDialog.vue'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import RoleBadge from '@/components/identity/RoleBadge.vue'
import RolePermissionMatrix from '@/components/identity/RolePermissionMatrix.vue'
import UserForm, { type UserFormPayload } from '@/components/identity/UserForm.vue'
import UserStatusBadge from '@/components/identity/UserStatusBadge.vue'
import { usePermissions } from '@/composables/usePermissions'

const route = useRoute()
const { canReadUsers, canManageUsers, canManageSessions, canReadSecurityAudit, role: currentRole } = usePermissions()

const users = ref<User[]>([])
const roles = ref<RoleDefinition[]>([])
const nextCursor = ref<string | null>(null)
const loading = ref(false)
const loadingMore = ref(false)
const loadError = ref('')

// Filters
const searchQuery = ref('')
const roleFilter = ref<UserRole | ''>('')
const statusFilter = ref<UserStatus | ''>('')

// Modals & drawers
const showRoleMatrix = ref(false)
const formModalOpen = ref(false)
const formMode = ref<'create' | 'edit'>('create')
const editingUser = ref<User | null>(null)
const formBusy = ref(false)
const formError = ref('')
const formErrorCode = ref<string | null>(null)
const formDialogEl = ref<HTMLDialogElement>()

// One-time setup / reset secret display modal
const secretDialogOpen = ref(false)
const secretDialogEl = ref<HTMLDialogElement>()
const secretTitle = ref('')
const secretDescription = ref('')
const secretValue = ref<string | null>(null)
const secretExpiresAt = ref('')
const secretCopied = ref(false)

// Disable / reactivate dialog
const statusDialogOpen = ref(false)
const statusTarget = ref<User | null>(null)
const statusAction = ref<'disable' | 'reactivate'>('disable')
const statusBusy = ref(false)
const statusError = ref('')

// Revoke sessions dialog
const revokeSessionsTarget = ref<User | null>(null)
const revokeSessionsBusy = ref(false)
const revokeSessionsError = ref('')

// Reset password confirmation dialog
const resetPasswordTarget = ref<User | null>(null)
const resetPasswordBusy = ref(false)
const resetPasswordError = ref('')

// Status banner
const statusNotice = ref('')

const canViewPage = computed(() => canReadUsers.value || canManageUsers.value)

function formatLastActive(iso: string | null): string {
  if (!iso) return 'Never'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const diffMs = Date.now() - date.getTime()
  const mins = Math.floor(diffMs / 60000)
  if (mins < 1) return 'Just now'
  if (mins < 60) return `${mins} minute${mins === 1 ? '' : 's'} ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} hour${hours === 1 ? '' : 's'} ago`
  const days = Math.floor(hours / 24)
  if (days === 1) return 'Yesterday'
  if (days < 7) return `${days} days ago`
  return date.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

async function fetchUsers(options?: { cursor?: string; append?: boolean }) {
  if (!canViewPage.value) return
  if (options?.append) loadingMore.value = true
  else loading.value = true
  loadError.value = ''

  try {
    const page = await api.users({
      q: searchQuery.value,
      role: roleFilter.value,
      status: statusFilter.value,
      limit: 25,
      cursor: options?.cursor,
    })
    if (options?.append) {
      const seen = new Set(users.value.map((u) => u.id))
      users.value = [...users.value, ...page.items.filter((u) => !seen.has(u.id))]
    } else {
      users.value = page.items
    }
    nextCursor.value = page.nextCursor
  } catch (e) {
    loadError.value = formatAuthError(e, 'Could not load users.')
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}

async function fetchRoles() {
  if (!canViewPage.value) return
  try {
    roles.value = await api.roles()
  } catch {
    // Fallback to built-in role matrix when /api/roles is unavailable.
  }
}

onMounted(async () => {
  if (typeof route.query.userId === 'string' && route.query.userId) {
    searchQuery.value = route.query.userId
  }
  await Promise.all([fetchUsers(), fetchRoles()])
})

watch([roleFilter, statusFilter], () => {
  void fetchUsers()
})

watch(
  formModalOpen,
  (open) => {
    const el = formDialogEl.value
    if (!el) return
    if (open && !el.open) {
      if (typeof el.showModal === 'function') el.showModal()
      else el.setAttribute('open', '')
    } else if (!open && el.open) {
      if (typeof el.close === 'function') el.close()
      else el.removeAttribute('open')
    }
  },
  { flush: 'post' },
)

watch(
  secretDialogOpen,
  (open) => {
    const el = secretDialogEl.value
    if (!el) return
    if (open && !el.open) {
      if (typeof el.showModal === 'function') el.showModal()
      else el.setAttribute('open', '')
    } else if (!open && el.open) {
      secretValue.value = null
      if (typeof el.close === 'function') el.close()
      else el.removeAttribute('open')
    }
  },
  { flush: 'post' },
)

function openCreateUser() {
  formMode.value = 'create'
  editingUser.value = null
  formError.value = ''
  formErrorCode.value = null
  formModalOpen.value = true
}

function openEditUser(user: User) {
  formMode.value = 'edit'
  editingUser.value = user
  formError.value = ''
  formErrorCode.value = null
  formModalOpen.value = true
}

function closeFormModal() {
  if (formBusy.value) return
  formModalOpen.value = false
  editingUser.value = null
  formError.value = ''
  formErrorCode.value = null
}

function openSecretModal(title: string, description: string, secret: string, expiresAt: string) {
  secretTitle.value = title
  secretDescription.value = description
  secretValue.value = secret
  secretExpiresAt.value = expiresAt
  secretCopied.value = false
  secretDialogOpen.value = true
}

function closeSecretModal() {
  secretValue.value = null
  secretDialogOpen.value = false
}

async function copySecret() {
  if (!secretValue.value) return
  try {
    await navigator.clipboard.writeText(secretValue.value)
    secretCopied.value = true
  } catch {
    // Ignore clipboard permission errors.
  }
}

async function handleFormSubmit(payload: UserFormPayload) {
  if (formBusy.value) return
  formBusy.value = true
  formError.value = ''
  formErrorCode.value = null
  statusNotice.value = ''

  try {
    if (formMode.value === 'create') {
      const res = await api.createUser({
        username: payload.username,
        displayName: payload.displayName,
        email: payload.email,
        role: payload.role,
      })
      users.value = [res.user, ...users.value]
      formModalOpen.value = false
      statusNotice.value = `Provisioned account for ${res.user.displayName} (@${res.user.username}).`
      await nextTick()
      openSecretModal(
        `Initial setup code for ${res.user.displayName}`,
        'Share this one-time setup code securely with the user so they can activate their account at /setup. It will not be shown again.',
        res.setup.secret,
        res.setup.expiresAt,
      )
    } else if (editingUser.value) {
      const updated = await api.updateUser(editingUser.value.id, {
        displayName: payload.displayName,
        email: payload.email,
        role: payload.role,
        expectedRevision: editingUser.value.revision,
        ...(payload.reason ? { reason: payload.reason } : {}),
      })
      users.value = users.value.map((u) => (u.id === updated.id ? updated : u))
      formModalOpen.value = false
      editingUser.value = null
      statusNotice.value = `Updated ${updated.displayName} (${ROLE_LABELS[updated.role]}).`
    }
  } catch (e) {
    formErrorCode.value = e instanceof ApiError ? (e.code ?? null) : null
    formError.value = formatAuthError(e)
    if (e instanceof ApiError && e.status === 409 && e.code === 'STALE_REVISION') {
      await fetchUsers()
      if (editingUser.value) {
        const refreshed = users.value.find((u) => u.id === editingUser.value?.id) ?? null
        if (refreshed) editingUser.value = refreshed
      }
    }
  } finally {
    formBusy.value = false
  }
}

function openDisableDialog(user: User, action: 'disable' | 'reactivate') {
  statusTarget.value = user
  statusAction.value = action
  statusError.value = ''
  statusDialogOpen.value = true
}

async function handleStatusConfirm(reason: string) {
  const target = statusTarget.value
  if (!target || statusBusy.value) return
  statusBusy.value = true
  statusError.value = ''
  statusNotice.value = ''

  try {
    const nextStatus: UserStatus = statusAction.value === 'disable' ? 'disabled' : 'active'
    const updated = await api.updateUser(target.id, {
      status: nextStatus,
      expectedRevision: target.revision,
      ...(reason ? { reason } : {}),
    })
    users.value = users.value.map((u) => (u.id === updated.id ? updated : u))
    statusDialogOpen.value = false
    statusTarget.value = null
    statusNotice.value =
      nextStatus === 'disabled'
        ? `Disabled ${updated.displayName} and revoked active credentials.`
        : `Reactivated ${updated.displayName}.`
  } catch (e) {
    statusError.value = formatAuthError(e)
    if (e instanceof ApiError && e.status === 409 && e.code === 'STALE_REVISION') {
      await fetchUsers()
      const refreshed = users.value.find((u) => u.id === target.id) ?? null
      if (refreshed) statusTarget.value = refreshed
    }
  } finally {
    statusBusy.value = false
  }
}

async function confirmPasswordReset() {
  const target = resetPasswordTarget.value
  if (!target || resetPasswordBusy.value) return
  resetPasswordBusy.value = true
  resetPasswordError.value = ''
  try {
    const res = await api.issuePasswordReset(target.id)
    resetPasswordTarget.value = null
    await nextTick()
    openSecretModal(
      `Password reset code for ${target.displayName}`,
      'Share this one-time reset code securely with the user. Completing the reset at /reset invalidates existing sessions and tokens.',
      res.secret,
      res.expiresAt,
    )
  } catch (e) {
    resetPasswordError.value = formatAuthError(e)
  } finally {
    resetPasswordBusy.value = false
  }
}

async function confirmRevokeSessions() {
  const target = revokeSessionsTarget.value
  if (!target || revokeSessionsBusy.value) return
  revokeSessionsBusy.value = true
  revokeSessionsError.value = ''
  statusNotice.value = ''
  try {
    await api.revokeUserSessions(target.id)
    revokeSessionsTarget.value = null
    statusNotice.value = `Revoked all active browser sessions for ${target.displayName}.`
  } catch (e) {
    revokeSessionsError.value = formatAuthError(e)
  } finally {
    revokeSessionsBusy.value = false
  }
}
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Users &amp; Access</span>
  </Teleport>

  <div class="page users-page" data-testid="users-page">
    <header class="page-head">
      <div>
        <h1>Users &amp; Access</h1>
        <p class="subtitle">Provision accounts, assign supervision roles, and manage access lifecycle.</p>
      </div>
      <div v-if="canViewPage" class="head-actions">
        <button
          type="button"
          class="btn-secondary"
          :aria-expanded="showRoleMatrix"
          data-testid="toggle-role-matrix"
          @click="showRoleMatrix = !showRoleMatrix"
        >
          {{ showRoleMatrix ? 'Hide role matrix' : 'Compare role permissions' }}
        </button>
        <button
          v-if="canManageUsers"
          type="button"
          class="btn-primary"
          data-testid="add-user-btn"
          @click="openCreateUser"
        >
          + Add user
        </button>
      </div>
    </header>

    <PermissionNotice
      v-if="!canViewPage"
      :role="currentRole"
      title="Administrator access required"
      message="Your current role does not allow viewing or managing user accounts."
      required-role-hint="Contact an Administrator to manage user access."
      variant="warning"
      data-testid="users-access-denied"
    />

    <template v-else>
      <div v-if="showRoleMatrix" class="matrix-section" data-testid="users-role-matrix">
        <RolePermissionMatrix :roles="roles" show-full-matrix />
      </div>

      <form class="filter-bar" role="search" aria-label="Filter users" @submit.prevent="fetchUsers()">
        <input
          v-model="searchQuery"
          type="search"
          class="search-input"
          placeholder="Search by username or display name…"
          aria-label="Search users"
          data-testid="users-search-input"
        />
        <select v-model="roleFilter" class="filter-select" aria-label="Filter by role" data-testid="users-role-filter">
          <option value="">All roles</option>
          <option v-for="r in ROLE_ORDER" :key="r" :value="r">{{ ROLE_LABELS[r] }}</option>
        </select>
        <select v-model="statusFilter" class="filter-select" aria-label="Filter by status" data-testid="users-status-filter">
          <option value="">All statuses</option>
          <option value="active">Active</option>
          <option value="pending">Pending</option>
          <option value="disabled">Disabled</option>
          <option value="locked">Locked</option>
        </select>
        <button type="submit" class="btn-secondary" :disabled="loading" data-testid="users-search-submit">
          Search
        </button>
      </form>

      <p v-if="statusNotice" role="status" class="status-banner" data-testid="users-status-notice">
        {{ statusNotice }}
      </p>

      <p v-if="loading && users.length === 0" aria-busy="true" class="state-card" data-testid="users-loading">
        Loading users…
      </p>

      <div v-else-if="loadError" role="alert" class="error-card" data-testid="users-error">
        <span>{{ loadError }}</span>
        <button type="button" class="btn-secondary" @click="fetchUsers()">Retry</button>
      </div>

      <div v-else-if="users.length === 0" class="state-card" data-testid="users-empty">
        <p>No user accounts match the current filters.</p>
      </div>

      <div v-else class="table-card">
        <div class="table-scroll">
          <table class="users-table" data-testid="users-table">
            <thead>
              <tr>
                <th scope="col">User</th>
                <th scope="col">Role</th>
                <th scope="col">Status</th>
                <th scope="col">Last active</th>
                <th scope="col" class="actions-col">Actions</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="user in users" :key="user.id" :data-testid="`user-row-${user.id}`">
                <td>
                  <div class="user-cell">
                    <strong>{{ user.displayName }}</strong>
                    <span class="user-sub">
                      @{{ user.username }}<template v-if="user.email"> · {{ user.email }}</template>
                    </span>
                  </div>
                </td>
                <td><RoleBadge :role="user.role" /></td>
                <td><UserStatusBadge :status="user.status" /></td>
                <td class="last-active">{{ formatLastActive(user.lastLoginAt) }}</td>
                <td class="actions-cell">
                  <div class="row-actions">
                    <button
                      v-if="canManageUsers"
                      type="button"
                      class="row-btn"
                      :data-testid="`edit-user-${user.id}`"
                      @click="openEditUser(user)"
                    >
                      Edit
                    </button>
                    <button
                      v-if="canManageUsers && user.status !== 'disabled'"
                      type="button"
                      class="row-btn"
                      :data-testid="`reset-password-${user.id}`"
                      @click="resetPasswordTarget = user; resetPasswordError = ''"
                    >
                      Reset password
                    </button>
                    <button
                      v-if="canManageSessions && user.status === 'active'"
                      type="button"
                      class="row-btn"
                      :data-testid="`revoke-sessions-${user.id}`"
                      @click="revokeSessionsTarget = user; revokeSessionsError = ''"
                    >
                      Revoke sessions
                    </button>
                    <button
                      v-if="canManageUsers && user.status !== 'disabled'"
                      type="button"
                      class="row-btn danger"
                      :data-testid="`disable-user-${user.id}`"
                      @click="openDisableDialog(user, 'disable')"
                    >
                      Disable
                    </button>
                    <button
                      v-else-if="canManageUsers && user.status === 'disabled'"
                      type="button"
                      class="row-btn"
                      :data-testid="`reactivate-user-${user.id}`"
                      @click="openDisableDialog(user, 'reactivate')"
                    >
                      Reactivate
                    </button>
                    <RouterLink
                      v-if="canReadSecurityAudit"
                      :to="{ name: 'security-audit', query: { actorId: `user:${user.id}` } }"
                      class="row-btn link-btn"
                      :data-testid="`audit-user-${user.id}`"
                    >
                      Audit
                    </RouterLink>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-if="nextCursor" class="pagination-row">
          <button
            type="button"
            class="btn-secondary"
            :disabled="loadingMore"
            :aria-busy="loadingMore"
            data-testid="users-load-more"
            @click="fetchUsers({ cursor: nextCursor, append: true })"
          >
            {{ loadingMore ? 'Loading more…' : 'Load more users' }}
          </button>
        </div>
      </div>

      <!-- Create / Edit User Dialog -->
      <dialog
        ref="formDialogEl"
        class="modal-dialog"
        aria-modal="true"
        aria-labelledby="user-modal-title"
        data-testid="user-form-dialog"
        @cancel.prevent="closeFormModal"
        @click="(e) => { if (e.target === formDialogEl) closeFormModal() }"
      >
        <div class="modal-card">
          <header class="modal-head">
            <h2 id="user-modal-title">
              {{ formMode === 'create' ? 'Add user' : `Edit ${editingUser?.displayName ?? 'user'}` }}
            </h2>
          </header>
          <div class="modal-body">
            <UserForm
              v-if="formModalOpen"
              :mode="formMode"
              :user="editingUser"
              :roles="roles"
              :busy="formBusy"
              :error="formError"
              :error-code="formErrorCode"
              @submit="handleFormSubmit"
              @cancel="closeFormModal"
            />
          </div>
        </div>
      </dialog>

      <!-- One-time Setup / Password Reset Secret Dialog -->
      <dialog
        ref="secretDialogEl"
        class="modal-dialog"
        aria-modal="true"
        aria-labelledby="secret-modal-title"
        data-testid="setup-secret-dialog"
        @cancel.prevent="closeSecretModal"
        @click="(e) => { if (e.target === secretDialogEl) closeSecretModal() }"
      >
        <div class="modal-card">
          <header class="modal-head">
            <h2 id="secret-modal-title">{{ secretTitle }}</h2>
          </header>
          <div class="modal-body secret-body">
            <p class="secret-desc">{{ secretDescription }}</p>
            <div v-if="secretValue" class="secret-box">
              <code data-testid="setup-secret-value">{{ secretValue }}</code>
              <button type="button" class="btn-secondary" data-testid="setup-secret-copy" @click="copySecret">
                {{ secretCopied ? 'Copied' : 'Copy' }}
              </button>
            </div>
            <p v-if="secretExpiresAt" class="secret-expiry">
              Expires {{ new Date(secretExpiresAt).toLocaleString() }}
            </p>
          </div>
          <footer class="modal-footer">
            <button type="button" class="btn-primary" data-testid="setup-secret-done" @click="closeSecretModal">
              Done
            </button>
          </footer>
        </div>
      </dialog>

      <!-- Disable / Reactivate Dialog -->
      <DisableUserDialog
        :open="statusDialogOpen"
        :user="statusTarget"
        :action="statusAction"
        :busy="statusBusy"
        :error="statusError"
        @confirm="handleStatusConfirm"
        @cancel="statusDialogOpen = false"
      />

      <!-- Password Reset Confirm Dialog -->
      <ConfirmDialog
        :open="resetPasswordTarget !== null"
        :title="`Issue password reset for ${resetPasswordTarget?.displayName ?? ''}?`"
        message="This generates a single-use, expiring password reset code. Completing the reset invalidates the user's active sessions and personal tokens."
        confirm-label="Generate reset code"
        cancel-label="Cancel"
        :busy="resetPasswordBusy"
        :error="resetPasswordError"
        @confirm="confirmPasswordReset"
        @cancel="resetPasswordTarget = null"
      />

      <!-- Revoke All Sessions Confirm Dialog -->
      <ConfirmDialog
        :open="revokeSessionsTarget !== null"
        :title="`Revoke all sessions for ${revokeSessionsTarget?.displayName ?? ''}?`"
        message="All active browser sessions for this user will be immediately disconnected and require sign-in."
        confirm-label="Revoke sessions"
        cancel-label="Cancel"
        danger
        :busy="revokeSessionsBusy"
        :error="revokeSessionsError"
        @confirm="confirmRevokeSessions"
        @cancel="revokeSessionsTarget = null"
      />
    </template>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.users-page {
  max-width: 64rem;
}
.page-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.85rem;
  margin-bottom: 1.15rem;
}
.page-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.subtitle {
  margin: 0.3rem 0 0;
  font-size: 0.875rem;
  color: var(--app-muted);
}
.head-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.matrix-section {
  margin-bottom: 1rem;
}
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 1rem;
}
.search-input {
  flex: 1 1 14rem;
  margin: 0;
  font-size: 0.86rem;
}
.filter-select {
  width: auto;
  min-width: 9rem;
  margin: 0;
  font-size: 0.86rem;
}
.status-banner {
  margin: 0 0 0.85rem;
  padding: 0.6rem 0.85rem;
  border-radius: 0.55rem;
  background: var(--app-success-bg);
  color: var(--app-success);
  font-size: 0.84rem;
}
.state-card,
.error-card {
  padding: 1.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  font-size: 0.86rem;
  color: var(--app-muted);
}
.state-card p {
  margin: 0;
}
.error-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.65rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.table-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
  overflow: hidden;
}
.table-scroll {
  overflow-x: auto;
}
.users-table {
  width: 100%;
  margin: 0;
  border-collapse: collapse;
  font-size: 0.85rem;
}
.users-table th,
.users-table td {
  padding: 0.75rem 0.9rem;
  border-bottom: 1px solid var(--app-border);
  vertical-align: middle;
}
.users-table thead th {
  background: var(--app-sidebar-bg);
  font-size: 0.76rem;
  font-weight: 600;
  color: var(--app-muted);
  text-align: left;
}
.user-cell {
  display: flex;
  flex-direction: column;
  gap: 0.14rem;
}
.user-sub {
  font-size: 0.76rem;
  color: var(--app-muted);
}
.last-active {
  font-size: 0.8rem;
  color: var(--app-muted);
  white-space: nowrap;
}
.actions-col {
  text-align: right;
}
.row-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.35rem;
}
.row-btn {
  display: inline-flex;
  align-items: center;
  width: auto;
  margin: 0;
  padding: 0.28rem 0.58rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.75rem;
  font-weight: 500;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
}
.row-btn:hover {
  background: var(--app-surface);
}
.row-btn.danger {
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  color: var(--app-danger);
}
.row-btn.danger:hover {
  background: var(--app-danger-bg);
}
.pagination-row {
  display: flex;
  justify-content: center;
  padding: 0.8rem;
}
.btn-primary,
.btn-secondary {
  width: auto;
  margin: 0;
  padding: 0.44rem 0.88rem;
  border-radius: 0.5rem;
  font-size: 0.83rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.modal-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.modal-card {
  width: min(35rem, calc(100vw - 2rem));
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.8rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.modal-head {
  padding: 1rem 1.25rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.modal-head h2 {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
}
.modal-body {
  padding: 1.15rem 1.25rem;
  max-height: 75vh;
  overflow-y: auto;
}
.secret-body {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.secret-desc,
.secret-expiry {
  margin: 0;
  font-size: 0.84rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.secret-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.6rem;
  padding: 0.65rem 0.8rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-code-bg);
}
.secret-box code {
  overflow-wrap: anywhere;
  font-size: 0.82rem;
  background: transparent;
  padding: 0;
}
.modal-footer {
  display: flex;
  justify-content: flex-end;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
</style>
