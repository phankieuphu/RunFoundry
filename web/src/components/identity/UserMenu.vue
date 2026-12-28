<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuth } from '@/composables/useAuth'
import { usePermissions } from '@/composables/usePermissions'
import RoleBadge from './RoleBadge.vue'

const router = useRouter()
const { principal, isMultiUser, signOut } = useAuth()
const { canReadUsers, canManageUsers, canReadSecurityAudit } = usePermissions()

const menuOpen = ref(false)
const signingOut = ref(false)
const rootEl = ref<HTMLElement>()
const triggerEl = ref<HTMLButtonElement>()

const initials = computed(() => {
  const name = principal.value?.displayName?.trim() || 'U'
  const parts = name.split(/\s+/).filter(Boolean)
  if (parts.length >= 2) return `${parts[0]![0]}${parts[1]![0]}`.toUpperCase()
  return name.slice(0, 2).toUpperCase()
})

const showUsersLink = computed(() => canReadUsers.value || canManageUsers.value)

function toggleMenu() {
  menuOpen.value = !menuOpen.value
}

function closeMenu(restoreFocus = false) {
  menuOpen.value = false
  if (restoreFocus) triggerEl.value?.focus()
}

function onDocumentClick(event: MouseEvent) {
  if (!menuOpen.value) return
  if (rootEl.value && !rootEl.value.contains(event.target as Node)) {
    menuOpen.value = false
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && menuOpen.value) {
    event.preventDefault()
    closeMenu(true)
  }
}

async function navigate(path: string) {
  closeMenu()
  await router.push(path)
}

async function handleSignOut() {
  if (signingOut.value) return
  signingOut.value = true
  closeMenu()
  try {
    await signOut()
    await router.push({ name: 'login' })
  } finally {
    signingOut.value = false
  }
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
})
</script>

<template>
  <div
    v-if="isMultiUser && principal"
    ref="rootEl"
    class="user-menu"
    data-testid="user-menu"
    @keydown="onKeydown"
  >
    <button
      ref="triggerEl"
      type="button"
      class="user-trigger"
      :aria-expanded="menuOpen"
      aria-haspopup="menu"
      aria-label="Account menu"
      data-testid="user-menu-trigger"
      @click="toggleMenu"
    >
      <span class="avatar" aria-hidden="true">{{ initials }}</span>
      <span class="user-name">{{ principal.displayName }}</span>
      <RoleBadge v-if="principal.role" :role="principal.role" compact />
      <svg class="chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <path d="m6 9 6 6 6-6" />
      </svg>
    </button>

    <div
      v-if="menuOpen"
      class="menu-popover"
      role="menu"
      aria-label="My account"
      data-testid="user-menu-popover"
    >
      <div class="menu-header">
        <strong class="menu-display-name">{{ principal.displayName }}</strong>
        <span v-if="principal.username" class="menu-sub">@{{ principal.username }}</span>
        <RoleBadge v-if="principal.role" :role="principal.role" compact />
      </div>

      <div class="menu-group" role="group" aria-label="Account">
        <button type="button" role="menuitem" class="menu-item" data-testid="user-menu-profile" @click="navigate('/account')">
          Profile &amp; account
        </button>
        <button type="button" role="menuitem" class="menu-item" data-testid="user-menu-password" @click="navigate('/account#password')">
          Change password
        </button>
        <button type="button" role="menuitem" class="menu-item" data-testid="user-menu-sessions" @click="navigate('/account#sessions')">
          Active sessions
        </button>
        <button type="button" role="menuitem" class="menu-item" data-testid="user-menu-tokens" @click="navigate('/account#tokens')">
          Personal API tokens
        </button>
      </div>

      <div v-if="showUsersLink || canReadSecurityAudit" class="menu-group" role="group" aria-label="Administration">
        <button
          v-if="showUsersLink"
          type="button"
          role="menuitem"
          class="menu-item"
          data-testid="user-menu-users"
          @click="navigate('/settings/users')"
        >
          Users &amp; Access
        </button>
        <button
          v-if="canReadSecurityAudit"
          type="button"
          role="menuitem"
          class="menu-item"
          data-testid="user-menu-audit"
          @click="navigate('/settings/audit')"
        >
          Security audit
        </button>
      </div>

      <div class="menu-group">
        <button
          type="button"
          role="menuitem"
          class="menu-item danger"
          :disabled="signingOut"
          data-testid="user-menu-signout"
          @click="handleSignOut"
        >
          {{ signingOut ? 'Signing out…' : 'Sign out' }}
        </button>
      </div>
    </div>
  </div>

  <RouterLink
    v-else-if="isMultiUser"
    to="/login"
    class="sign-in-link"
    data-testid="topbar-signin-link"
  >
    Sign in
  </RouterLink>
</template>

<style scoped>
.user-menu {
  position: relative;
  flex: none;
}
.user-trigger {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  width: auto;
  margin: 0;
  padding: 0.28rem 0.55rem 0.28rem 0.35rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.user-trigger:hover {
  background: var(--app-surface);
}
.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.55rem;
  height: 1.55rem;
  border-radius: 50%;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.7rem;
  font-weight: 700;
  flex: none;
}
.user-name {
  max-width: 9rem;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.chevron {
  width: 0.85rem;
  height: 0.85rem;
  color: var(--app-muted);
  flex: none;
}
.menu-popover {
  position: absolute;
  right: 0;
  top: calc(100% + 0.4rem);
  z-index: 40;
  width: 14.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.7rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.menu-header {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.22rem;
  padding: 0.75rem 0.85rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.menu-display-name {
  font-size: 0.85rem;
  color: var(--app-text);
}
.menu-sub {
  font-size: 0.74rem;
  color: var(--app-muted);
}
.menu-group {
  display: flex;
  flex-direction: column;
  padding: 0.3rem;
}
.menu-group + .menu-group {
  border-top: 1px solid var(--app-border);
}
.menu-item {
  width: 100%;
  margin: 0;
  padding: 0.45rem 0.6rem;
  border: 0;
  border-radius: 0.45rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.82rem;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  box-shadow: none;
}
.menu-item:hover:not(:disabled) {
  background: var(--app-surface-hover);
}
.menu-item.danger {
  color: var(--app-danger);
}
.menu-item.danger:hover:not(:disabled) {
  background: var(--app-danger-bg);
}
.sign-in-link {
  display: inline-flex;
  align-items: center;
  padding: 0.35rem 0.75rem;
  border-radius: 0.5rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.8125rem;
  font-weight: 600;
  text-decoration: none;
}
@media (max-width: 600px) {
  .user-name {
    display: none;
  }
}
</style>
