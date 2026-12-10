<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, type ChatSummary } from './api/client'
import { recentChats, recentChatsError, recentChatsLoaded, refreshChats } from './stores/chats'

const route = useRoute()
const live = ref<boolean | null>(null)

// Below this width the sidebar overlays the page instead of sitting beside it.
const mobileQuery = window.matchMedia('(max-width: 768px)')
const isMobile = ref(mobileQuery.matches)
const sidebarOpen = ref(!mobileQuery.matches)

function onMediaChange(event: MediaQueryListEvent) {
  isMobile.value = event.matches
  sidebarOpen.value = !event.matches
}

onMounted(async () => {
  mobileQuery.addEventListener('change', onMediaChange)
  refreshChats()
  try {
    live.value = (await api.info()).live
  } catch {
    // The sidebar still works without the mode; each view reports API errors.
  }
})
onBeforeUnmount(() => mobileQuery.removeEventListener('change', onMediaChange))

// On mobile, picking a chat or page closes the overlay.
watch(
  () => route.fullPath,
  () => {
    if (isMobile.value) sidebarOpen.value = false
  },
)

const activeChatId = computed(() => (route.name === 'chat' ? String(route.params.id) : ''))

// Groups the history like ChatGPT: Today, Yesterday, Previous 7 days, Older.
const groupedChats = computed(() => {
  const startOfToday = new Date()
  startOfToday.setHours(0, 0, 0, 0)
  const day = 24 * 60 * 60 * 1000
  const groups: { label: string; chats: ChatSummary[] }[] = [
    { label: 'Today', chats: [] },
    { label: 'Yesterday', chats: [] },
    { label: 'Previous 7 days', chats: [] },
    { label: 'Older', chats: [] },
  ]
  for (const chat of recentChats.value) {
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
  <div :class="['shell', { 'sidebar-open': sidebarOpen, mobile: isMobile }]">
    <aside class="sidebar" :aria-hidden="!sidebarOpen" :inert="!sidebarOpen">
      <div class="sidebar-head">
        <RouterLink to="/" class="brand">
          <span class="logo" aria-hidden="true">✦</span>
          <span>Workflow Runner</span>
        </RouterLink>
        <button class="icon-button" title="Close sidebar" aria-label="Close sidebar" @click="sidebarOpen = false">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
            <rect x="3" y="4" width="18" height="16" rx="3" />
            <path d="M9 4v16" />
          </svg>
        </button>
      </div>

      <nav class="sidebar-actions">
        <RouterLink to="/" class="side-item" exact-active-class="active">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
          New chat
        </RouterLink>
        <RouterLink to="/workflows" class="side-item" active-class="active">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
            <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
          </svg>
          Workflows
        </RouterLink>
      </nav>

      <nav class="history" aria-label="Chat history">
        <p v-if="recentChatsError" class="history-note">Could not load chats</p>
        <p v-else-if="recentChatsLoaded && recentChats.length === 0" class="history-note">No chats yet</p>
        <section v-for="group in groupedChats" :key="group.label">
          <h2 class="history-label">{{ group.label }}</h2>
          <RouterLink
            v-for="chat in group.chats"
            :key="chat.id"
            :to="{ name: 'chat', params: { id: chat.id } }"
            :class="['side-item', 'chat-link', { active: chat.id === activeChatId }]"
            :title="chat.title"
          >
            <span class="chat-title">{{ chat.title }}</span>
          </RouterLink>
        </section>
      </nav>

      <footer class="sidebar-foot">
        <span :class="['status-dot', { live: live === true, demo: live === false }]" aria-hidden="true"></span>
        <span v-if="live === false">Demo mode · sample responses</span>
        <span v-else-if="live">Live providers</span>
        <span v-else>Connecting…</span>
      </footer>
    </aside>

    <div v-if="isMobile && sidebarOpen" class="backdrop" @click="sidebarOpen = false"></div>

    <div class="main">
      <header class="topbar">
        <button
          v-if="!sidebarOpen"
          class="icon-button"
          title="Open sidebar"
          aria-label="Open sidebar"
          @click="sidebarOpen = true"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
            <rect x="3" y="4" width="18" height="16" rx="3" />
            <path d="M9 4v16" />
          </svg>
        </button>
        <RouterLink v-if="!sidebarOpen" to="/" class="icon-button" title="New chat" aria-label="New chat">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
        </RouterLink>
        <!-- Views teleport their title here. -->
        <div id="topbar-title" class="topbar-title"></div>
      </header>
      <main class="content">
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
  color: var(--app-accent);
  font-size: 1.15rem;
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
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border-top: 1px solid var(--app-border);
  font-size: 0.75rem;
  color: var(--app-muted);
}
.status-dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: 50%;
  background: var(--app-muted);
}
.status-dot.live {
  background: #10a37f;
}
.status-dot.demo {
  background: #e0a526;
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
  padding: 0.5rem 0.75rem;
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
</style>
