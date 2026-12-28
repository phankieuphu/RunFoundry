<script setup lang="ts">
import { computed } from 'vue'
import {
  ALL_PERMISSIONS,
  ROLE_LABELS,
  ROLE_ORDER,
  ROLE_PERMISSIONS,
  type Permission,
  type UserRole,
} from '@/api/auth'
import type { RoleDefinition } from '@/api/users'
import RoleBadge from './RoleBadge.vue'

const props = withDefaults(
  defineProps<{
    /** When comparing a role change, provide previousRole and nextRole to show granted/removed permissions. */
    previousRole?: UserRole | null
    nextRole?: UserRole | null
    /** Optional server-provided role definitions (falls back to built-in role matrix). */
    roles?: RoleDefinition[]
    /** When set without previousRole, displays effective permissions for a single role. */
    selectedRole?: UserRole | null
    /** Show the full 4-role comparison table. */
    showFullMatrix?: boolean
  }>(),
  {
    previousRole: null,
    nextRole: null,
    roles: () => [],
    selectedRole: null,
    showFullMatrix: false,
  },
)

function permissionsForRole(role: UserRole): Set<Permission> {
  const fromServer = props.roles.find((r) => r.id === role)
  if (fromServer && Array.isArray(fromServer.permissions)) {
    return new Set(fromServer.permissions)
  }
  return new Set(ROLE_PERMISSIONS[role] ?? [])
}

const isDiffMode = computed(
  () => Boolean(props.previousRole && props.nextRole && props.previousRole !== props.nextRole),
)

const diff = computed(() => {
  if (!props.previousRole || !props.nextRole) {
    return { granted: [], removed: [], unchanged: [] }
  }
  const prev = permissionsForRole(props.previousRole)
  const next = permissionsForRole(props.nextRole)
  const granted = ALL_PERMISSIONS.filter((p) => !prev.has(p.id) && next.has(p.id))
  const removed = ALL_PERMISSIONS.filter((p) => prev.has(p.id) && !next.has(p.id))
  const unchanged = ALL_PERMISSIONS.filter((p) => prev.has(p.id) && next.has(p.id))
  return { granted, removed, unchanged }
})

const singleRolePermissions = computed(() => {
  if (!props.selectedRole) return []
  const set = permissionsForRole(props.selectedRole)
  return ALL_PERMISSIONS.filter((p) => set.has(p.id))
})

const groupedPermissions = computed(() => {
  const groups = new Map<string, typeof ALL_PERMISSIONS>()
  for (const perm of ALL_PERMISSIONS) {
    const list = groups.get(perm.category) ?? []
    list.push(perm)
    groups.set(perm.category, list)
  }
  return Array.from(groups.entries()).map(([category, items]) => ({ category, items }))
})
</script>

<template>
  <div class="matrix-wrap" data-testid="role-permission-matrix">
    <!-- Diff mode for role change confirmation -->
    <div v-if="isDiffMode" class="diff-card" data-testid="role-permission-diff">
      <div class="diff-header">
        <span>Permission changes:</span>
        <RoleBadge :role="previousRole" compact />
        <span aria-hidden="true">→</span>
        <RoleBadge :role="nextRole" compact />
      </div>

      <div v-if="diff.granted.length > 0" class="diff-group granted" data-testid="role-diff-granted">
        <h4>Permissions granted ({{ diff.granted.length }})</h4>
        <ul>
          <li v-for="perm in diff.granted" :key="perm.id">
            <span class="diff-symbol" aria-hidden="true">+</span>
            <span>
              <strong>{{ perm.label }}</strong>
              <span class="perm-desc"> — {{ perm.description }}</span>
            </span>
          </li>
        </ul>
      </div>

      <div v-if="diff.removed.length > 0" class="diff-group removed" data-testid="role-diff-removed">
        <h4>Permissions removed ({{ diff.removed.length }})</h4>
        <ul>
          <li v-for="perm in diff.removed" :key="perm.id">
            <span class="diff-symbol" aria-hidden="true">−</span>
            <span>
              <strong>{{ perm.label }}</strong>
              <span class="perm-desc"> — {{ perm.description }}</span>
            </span>
          </li>
        </ul>
      </div>
    </div>

    <!-- Single-role effective permissions view -->
    <div v-else-if="selectedRole && !showFullMatrix" class="single-role-card" data-testid="role-effective-permissions">
      <div class="single-head">
        <span>Effective permissions for</span>
        <RoleBadge :role="selectedRole" compact />
      </div>
      <ul class="perm-pill-list">
        <li v-for="perm in singleRolePermissions" :key="perm.id" class="perm-item">
          <strong>{{ perm.label }}</strong>
          <span class="perm-code">{{ perm.id }}</span>
        </li>
      </ul>
    </div>

    <!-- Full 4-role comparison matrix -->
    <div v-else class="table-scroll" data-testid="role-full-matrix">
      <table class="perm-table">
        <thead>
          <tr>
            <th scope="col">Permission</th>
            <th v-for="r in ROLE_ORDER" :key="r" scope="col" class="role-col">
              {{ ROLE_LABELS[r] }}
            </th>
          </tr>
        </thead>
        <tbody>
          <template v-for="group in groupedPermissions" :key="group.category">
            <tr class="cat-row">
              <th :colspan="ROLE_ORDER.length + 1" scope="colgroup">{{ group.category }}</th>
            </tr>
            <tr v-for="perm in group.items" :key="perm.id">
              <td>
                <div class="perm-label">{{ perm.label }}</div>
                <div class="perm-sub">{{ perm.id }}</div>
              </td>
              <td v-for="r in ROLE_ORDER" :key="r" class="check-cell">
                <span
                  v-if="permissionsForRole(r).has(perm.id)"
                  class="check-yes"
                  :aria-label="`${ROLE_LABELS[r]} has ${perm.label}`"
                >
                  ✓
                </span>
                <span
                  v-else
                  class="check-no"
                  :aria-label="`${ROLE_LABELS[r]} does not have ${perm.label}`"
                >
                  —
                </span>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style scoped>
.matrix-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.diff-card,
.single-role-card {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  padding: 0.75rem 0.9rem;
  border-radius: 0.6rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  font-size: 0.8125rem;
}
.diff-header,
.single-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
  font-weight: 600;
  color: var(--app-text);
}
.diff-group h4 {
  margin: 0 0 0.35rem;
  font-size: 0.76rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.03em;
}
.diff-group.granted h4 {
  color: var(--app-success);
}
.diff-group.removed h4 {
  color: var(--app-danger);
}
.diff-group ul {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.diff-group li {
  display: flex;
  align-items: flex-start;
  gap: 0.45rem;
  margin: 0;
  line-height: 1.4;
}
.diff-symbol {
  font-weight: 700;
  flex: none;
  width: 0.85rem;
  text-align: center;
}
.diff-group.granted .diff-symbol {
  color: var(--app-success);
}
.diff-group.removed .diff-symbol {
  color: var(--app-danger);
}
.perm-desc {
  color: var(--app-muted);
}
.perm-pill-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(13rem, 1fr));
  gap: 0.4rem;
  margin: 0;
  padding: 0;
  list-style: none;
}
.perm-item {
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
  padding: 0.4rem 0.55rem;
  border-radius: 0.45rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  margin: 0;
  font-size: 0.78rem;
}
.perm-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.69rem;
  color: var(--app-muted);
}
.table-scroll {
  overflow-x: auto;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-card-bg);
}
.perm-table {
  width: 100%;
  margin: 0;
  border-collapse: collapse;
  font-size: 0.8rem;
}
.perm-table th,
.perm-table td {
  padding: 0.45rem 0.65rem;
  border-bottom: 1px solid var(--app-border);
}
.perm-table thead th {
  background: var(--app-sidebar-bg);
  font-size: 0.75rem;
  font-weight: 600;
  color: var(--app-muted);
}
.cat-row th {
  background: var(--app-surface);
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--app-muted);
  text-align: left;
}
.role-col,
.check-cell {
  text-align: center;
  width: 5.5rem;
}
.perm-label {
  font-weight: 500;
  color: var(--app-text);
}
.perm-sub {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.69rem;
  color: var(--app-muted);
}
.check-yes {
  color: var(--app-success);
  font-weight: 700;
}
.check-no {
  color: var(--app-muted);
  opacity: 0.55;
}
</style>
