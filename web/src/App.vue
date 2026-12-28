<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import UserMenu from './components/identity/UserMenu.vue'
import ProviderIcon from './components/ProviderIcon.vue'
import RuntimeAccessBanner from './components/RuntimeAccessBanner.vue'
import SettingsDialog from './components/SettingsDialog.vue'
import { useAuth } from './composables/useAuth'
import { usePermissions } from './composables/usePermissions'
import { useRuntimeInfo } from './composables/useRuntimeInfo'
import { recentChats, recentChatsError, recentChatsLoaded, refreshChats } from './stores/chats'
import { recentRuns as runs, recentRunsError as runsError, recentRunsLoaded as runsLoaded, refreshRuns } from './stores/runs'

const route = useRoute()
const { state: authState, principal, isMultiUser, isAuthenticated, isSessionExpired, initAuth } = useAuth()
const { canReadUsers, canManageUsers, canReadSecurityAudit } = usePermissions()
const { isLive: live, isFullAccess: fullAccess, loadRuntimeInfo } = useRuntimeInfo()
const settingsOpen = ref(false)
const hideShell = computed(() => Boolean(route.meta.hideShell))
const showUsersNav = computed(() => canReadUsers.value || canManageUsers.value)
const showAuditNav = computed(() => canReadSecurityAudit.value)

// Theme preference: persisted in localStorage, defaults to OS color scheme.
const THEME_KEY = 'ai-workflow-runner-theme'
const darkQuery = window.matchMedia('(prefers-color-scheme: dark)')
const theme = ref<'light' | 'dark'>(readInitialTheme())

function readInitialTheme(): 'light' | 'dark' {
  try {
    const saved = localStorage.getItem(THEME_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    // Ignore storage errors in restricted contexts.
  }
  return darkQuery.matches ? 'dark' : 'light'
}

function applyTheme(next: 'light' | 'dark', persist = false) {
  theme.value = next
  document.documentElement.setAttribute('data-theme', next)
  if (persist) {
    try {
      localStorage.setItem(THEME_KEY, next)
    } catch {
      // Ignore storage errors.
    }
  }
}

function setTheme(next: 'light' | 'dark') {
  applyTheme(next, true)
}

function toggleTheme() {
  setTheme(theme.value === 'dark' ? 'light' : 'dark')
}

function onSystemThemeChange(event: MediaQueryListEvent) {
  try {
    if (localStorage.getItem(THEME_KEY)) return
  } catch {
    // Ignore storage errors.
  }
  applyTheme(event.matches ? 'dark' : 'light', false)
}

// Below this width the sidebar overlays the page instead of sitting beside it.
const mobileQuery = window.matchMedia('(max-width: 768px)')
const isMobile = ref(mobileQuery.matches)
const sidebarOpen = ref(!mobileQuery.matches)

function onMediaChange(event: MediaQueryListEvent) {
  isMobile.value = event.matches
  sidebarOpen.value = !event.matches
}

onMounted(async () => {
  applyTheme(theme.value)
  mobileQuery.addEventListener('change', onMediaChange)
  darkQuery.addEventListener('change', onSystemThemeChange)
  await initAuth()
  if (isAuthenticated.value) {
    refreshChats()
    refreshRuns()
  }
  await loadRuntimeInfo()
})
onBeforeUnmount(() => {
  mobileQuery.removeEventListener('change', onMediaChange)
  darkQuery.removeEventListener('change', onSystemThemeChange)
})

// Reload user-scoped sidebar history when switching authenticated users.
watch(
  () => principal.value?.id,
  (nextId, prevId) => {
    if (nextId && nextId !== prevId) {
      refreshChats()
      refreshRuns()
    }
  },
)

// On mobile, picking a chat or page closes the overlay.
watch(
  () => route.fullPath,
  () => {
    if (isMobile.value) sidebarOpen.value = false
  },
)

watch(
  () => (route.name === 'run' ? route.params.id : undefined),
  () => {
    if (isAuthenticated.value) refreshRuns()
  },
  { immediate: true },
)

const history = computed(() => [
  ...recentChats.value.map(chat => ({ ...chat, kind: 'chat' as const })),
  ...runs.value.map(run => ({
    id: run.id, title: run.title || run.workflow, workflow: run.workflow, updated: run.created, provider: '', kind: 'run' as const,
  })),
].sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated)))

// Groups the history like ChatGPT: Today, Yesterday, Previous 7 days, Older.
const groupedChats = computed(() => {
  const startOfToday = new Date()
  startOfToday.setHours(0, 0, 0, 0)
  const day = 24 * 60 * 60 * 1000
  const groups: { label: string; chats: typeof history.value }[] = [
    { label: 'Today', chats: [] },
    { label: 'Yesterday', chats: [] },
    { label: 'Previous 7 days', chats: [] },
    { label: 'Older', chats: [] },
  ]
  for (const chat of history.value) {
    const time = new Date(chat.updated).getTime()
    const index =
      time >= startOfToday.getTime()
        ? 0
        : time >= startOfToday.getTime() - day
          ? 1
          : time >= startOfToday.getTime() - 7 * day
            ? 2
            : 3
    groups[index]!.chats.push(chat)
  }
  return groups.filter((group) => group.chats.length > 0)
})
</script>

<template>
  <span class="sr-only" aria-live="polite" data-testid="auth-live-region">{{ authState.liveAnnouncement }}</span>

  <div v-if="hideShell" class="auth-shell" data-testid="auth-shell">
    <RouterView />
  </div>

  <div v-else :class="['shell', { 'sidebar-open': sidebarOpen, mobile: isMobile }]">
    <aside class="sidebar" data-testid="sidebar" :aria-hidden="!sidebarOpen" :inert="!sidebarOpen">
      <div class="sidebar-head">
        <RouterLink to="/" class="brand" data-testid="brand-link">
          <img class="logo" src="/favicon.svg" alt="" aria-hidden="true" width="24" height="24" />
          <span>RunFoundry</span>
        </RouterLink>
        <button class="icon-button" title="Close sidebar" aria-label="Close sidebar" data-testid="sidebar-close" @click="sidebarOpen = false">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
            <rect x="3" y="4" width="18" height="16" rx="3" />
            <path d="M9 4v16" />
          </svg>
        </button>
      </div>

      <nav class="sidebar-actions" aria-label="Primary navigation">
        <RouterLink to="/dashboard" class="side-item" active-class="active" data-testid="nav-dashboard">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="7" height="9" rx="1.5" />
            <rect x="14" y="3" width="7" height="5" rx="1.5" />
            <rect x="14" y="12" width="7" height="9" rx="1.5" />
            <rect x="3" y="16" width="7" height="5" rx="1.5" />
          </svg>
          Dashboard
        </RouterLink>
        <RouterLink to="/" class="side-item" exact-active-class="active" data-testid="nav-new-chat">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
          New chat
        </RouterLink>
        <RouterLink to="/workflows" class="side-item" active-class="active" data-testid="nav-workflows">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
            <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
          </svg>
          Workflows
        </RouterLink>
        <RouterLink to="/runs" class="side-item" exact-active-class="active" data-testid="nav-runs">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="6 4 20 12 6 20 6 4" />
          </svg>
          Runs
        </RouterLink>
        <RouterLink to="/library" class="side-item" active-class="active" data-testid="nav-library">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4 19.5V5a2 2 0 0 1 2-2h12v16H6a2 2 0 0 0-2 2z" />
            <path d="M8 7h6M8 11h4" />
          </svg>
          Library
        </RouterLink>
        <RouterLink to="/agents" class="side-item" active-class="active" data-testid="nav-agents">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="4" y="7" width="16" height="12" rx="3" />
            <path d="M12 3v4M9 12h.01M15 12h.01" />
          </svg>
          Agents
        </RouterLink>
        <RouterLink to="/providers" class="side-item" active-class="active" data-testid="nav-providers">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 2v4M12 18v4M4.93 4.93l2.83 2.83M16.24 16.24l2.83 2.83M2 12h4M18 12h4" />
          </svg>
          Providers
        </RouterLink>
        <RouterLink to="/setup" class="side-item" active-class="active" data-testid="nav-agent-setup">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4 17l6-6-6-6" />
            <path d="M12 19h8" />
          </svg>
          Agent Setup
        </RouterLink>
        <RouterLink to="/integrations" class="side-item" active-class="active" data-testid="nav-integrations">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
            <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
          </svg>
          Integrations
        </RouterLink>
        <RouterLink to="/artifacts" class="side-item" active-class="active" data-testid="nav-artifacts">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
            <polyline points="14 2 14 8 20 8" />
          </svg>
          Artifacts
        </RouterLink>
        <RouterLink v-if="showUsersNav" to="/settings/users" class="side-item" active-class="active" data-testid="nav-users">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
            <circle cx="9" cy="7" r="4" />
            <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
            <path d="M16 3.13a4 4 0 0 1 0 7.75" />
          </svg>
          Users &amp; Access
        </RouterLink>
        <RouterLink v-if="showAuditNav" to="/settings/audit" class="side-item" active-class="active" data-testid="nav-security-audit">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
            <path d="M9 12h6M9 16h4" />
          </svg>
          Security audit
        </RouterLink>
      </nav>

      <nav class="history" aria-label="Chat and workflow run history" data-testid="chat-history">
        <p v-if="recentChatsError || runsError" class="history-note" data-testid="chat-history-error">Could not load all history</p>
        <p v-else-if="recentChatsLoaded && runsLoaded && !history.length" class="history-note" data-testid="chat-history-empty">No chats or runs yet</p>
        <section v-for="group in groupedChats" :key="group.label">
          <h2 class="history-label">{{ group.label }}</h2>
          <RouterLink
            v-for="chat in group.chats"
            :key="chat.kind + chat.id"
            :to="{ name: chat.kind, params: { id: chat.id } }"
            :class="['side-item', 'chat-link', { active: route.name === chat.kind && route.params.id === chat.id }]"
            :title="chat.kind === 'run' ? `${chat.title} (run of ${chat.workflow})` : `${chat.title} (${chat.provider})`"
            :data-testid="`${chat.kind}-link-${chat.id}`"
          >
            <small v-if="chat.kind === 'run'">Run</small>
            <ProviderIcon v-else :provider="chat.provider" size="sm" />
            <span class="chat-title">{{ chat.title }}</span>
          </RouterLink>
        </section>
      </nav>

      <footer class="sidebar-foot" data-testid="provider-status">
        <div class="provider-status">
          <span :class="['status-dot', { live: live === true, demo: live === false }]" aria-hidden="true"></span>
          <span v-if="live === false" class="truncate">Demo mode · sample</span>
          <span v-else-if="live && fullAccess" class="truncate">Live · Full access</span>
          <span v-else-if="live" class="truncate">Live providers</span>
          <span v-else class="truncate">Connecting…</span>
        </div>
        <div class="foot-actions">
        <button
          type="button"
          class="icon-button theme-btn"
          title="Settings"
          aria-label="Settings"
          aria-haspopup="dialog"
          data-testid="settings-open"
          @click="settingsOpen = true"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" />
          </svg>
        </button>
        <button
          type="button"
          class="icon-button theme-btn"
          :title="theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'"
          :aria-label="theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'"
          data-testid="theme-toggle"
          @click="toggleTheme"
        >
          <!-- Sun (shown in dark mode) -->
          <svg v-if="theme === 'dark'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="4" />
            <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
          </svg>
          <!-- Moon (shown in light mode) -->
          <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
          </svg>
        </button>
        </div>
      </footer>
    </aside>

    <SettingsDialog :open="settingsOpen" @close="settingsOpen = false" />

    <div v-if="isMobile && sidebarOpen" class="backdrop" data-testid="sidebar-backdrop" @click="sidebarOpen = false"></div>

    <div class="main">
      <header class="topbar">
        <button
          v-if="!sidebarOpen"
          class="icon-button"
          title="Open sidebar"
          aria-label="Open sidebar"
          data-testid="sidebar-open"
          @click="sidebarOpen = true"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
            <rect x="3" y="4" width="18" height="16" rx="3" />
            <path d="M9 4v16" />
          </svg>
        </button>
        <RouterLink v-if="!sidebarOpen" to="/" class="icon-button" title="New chat" aria-label="New chat" data-testid="topbar-new-chat">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
        </RouterLink>
        <!-- Views teleport their title here. -->
        <div id="topbar-title" class="topbar-title"></div>
        <RuntimeAccessBanner compact :auto-load="false" />
        <UserMenu />
      </header>
      <div
        v-if="isMultiUser && isSessionExpired"
        role="alert"
        class="session-expired-bar"
        data-testid="session-expired-banner"
      >
        <span>{{ authState.error || 'Your session has expired. Sign in again to continue.' }}</span>
        <RouterLink
          :to="{ name: 'login', query: { expired: '1', redirect: route.fullPath } }"
          class="reauth-link"
          data-testid="session-expired-signin"
        >
          Sign in again
        </RouterLink>
      </div>
      <main class="content" data-testid="main-content">
        <RouterView />
      </main>
    </div>
  </div>
</template>

<style scoped>
.shell {
  display: flex;
  height: 100%;
  overflow: hidden;
}

/* Sidebar */
.sidebar {
  flex: 0 0 auto;
  width: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: var(--app-sidebar-bg);
  border-right: 1px solid transparent;
  transition: width 0.2s ease;
}
.sidebar-open .sidebar {
  width: var(--app-sidebar-width);
  border-right-color: var(--app-border);
}
.mobile .sidebar {
  position: fixed;
  inset: 0 auto 0 0;
  z-index: 30;
}
.backdrop {
  position: fixed;
  inset: 0;
  z-index: 20;
  background: rgba(0, 0, 0, 0.35);
}
.sidebar > * {
  min-width: var(--app-sidebar-width);
}

.sidebar-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.625rem 0.625rem 0.25rem 0.875rem;
}
.brand {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-weight: 600;
  color: var(--app-text);
  text-decoration: none;
}
.logo {
  width: 1.5rem;
  height: 1.5rem;
  border-radius: 0.4rem;
  flex: none;
  box-shadow: 0 1px 3px rgba(37, 99, 235, 0.35);
}

.sidebar-actions {
  display: flex;
  flex-direction: column;
  padding: 0.5rem;
  gap: 1px;
}

.side-item {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  padding: 0.5rem 0.625rem;
  border-radius: 0.5rem;
  font-size: 0.875rem;
  color: var(--app-text);
  text-decoration: none;
}
.side-item svg {
  width: 1.125rem;
  height: 1.125rem;
  flex: none;
}
.side-item:hover {
  background: var(--app-surface-hover);
  text-decoration: none;
}
.side-item.active {
  background: var(--app-surface-hover);
  font-weight: 500;
}

.history {
  display: block;
  flex: 1;
  overflow-y: auto;
  padding: 0.25rem 0.5rem 1rem;
}
.history section {
  margin: 0;
}
.history section + section {
  margin-top: 1rem;
}
.history-label {
  margin: 0;
  padding: 0.5rem 0.625rem 0.25rem;
  font-size: 0.75rem;
  font-weight: 600;
  color: var(--app-muted);
}
.history-note {
  padding: 0.5rem 0.625rem;
  margin: 0;
  font-size: 0.8125rem;
  color: var(--app-muted);
}
.chat-title {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sidebar-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.55rem 0.65rem 0.55rem 0.9rem;
  border-top: 1px solid var(--app-border);
  font-size: 0.75rem;
  color: var(--app-muted);
}
.provider-status {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}
.truncate {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.foot-actions {
  display: flex;
  align-items: center;
  gap: 0.15rem;
  flex: none;
}
.theme-btn {
  width: 1.875rem;
  height: 1.875rem;
  flex: none;
}
.theme-btn svg {
  width: 1rem;
  height: 1rem;
}
.status-dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: 50%;
  background: var(--app-muted);
  flex: none;
}
.status-dot.live {
  background: var(--app-success);
}
.status-dot.demo {
  background: var(--app-warning);
}

/* Main area: the content scrolls, the composer sticks to its bottom. */
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: var(--app-bg);
}
.topbar {
  flex: none;
  display: flex;
  align-items: center;
  gap: 0.25rem;
  min-height: 3.25rem;
  padding: 0.5rem 0.85rem;
  border-bottom: 1px solid color-mix(in srgb, var(--app-border) 55%, transparent);
}
.topbar-title {
  flex: 1;
  min-width: 0;
  padding-left: 0.5rem;
}
.content {
  flex: 1;
  overflow-y: auto;
  padding: 0;
}
.auth-shell {
  height: 100%;
  overflow-y: auto;
  background: var(--app-bg);
}
.session-expired-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.65rem;
  padding: 0.55rem 1rem;
  border-bottom: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.82rem;
  font-weight: 500;
}
.reauth-link {
  display: inline-flex;
  align-items: center;
  padding: 0.28rem 0.7rem;
  border-radius: 0.45rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.78rem;
  font-weight: 600;
  text-decoration: none;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
