import { createRouter, createWebHistory } from 'vue-router'
import ChatsView from './views/ChatsView.vue'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    // Chat is the default screen; its Workflow dropdown can also start a run.
    { path: '/', name: 'home', component: ChatsView },
    { path: '/dashboard', name: 'dashboard', component: () => import('./views/DashboardView.vue') },
    { path: '/chats', redirect: '/' },
    { path: '/chats/:id', name: 'chat', component: () => import('./views/ChatView.vue'), props: true },
    { path: '/workflows', name: 'catalog', component: () => import('./views/CatalogView.vue') },
    {
      path: '/workflows/:id/run',
      name: 'new-run',
      component: () => import('./views/NewRunView.vue'),
      props: true,
    },
    { path: '/runs', name: 'runs', component: () => import('./views/RunsView.vue') },
    { path: '/runs/:id', name: 'run', component: () => import('./views/RunView.vue'), props: true },
    { path: '/library', name: 'library', component: () => import('./views/LibraryView.vue') },
    { path: '/agents', name: 'agents', component: () => import('./views/AgentsView.vue') },
    { path: '/providers', name: 'providers', component: () => import('./views/ProvidersView.vue') },
    { path: '/setup', name: 'agent-setup', component: () => import('./views/AgentSetupView.vue') },
    { path: '/integrations', name: 'integrations', component: () => import('./views/IntegrationsView.vue') },
    { path: '/artifacts', name: 'artifacts', component: () => import('./views/ArtifactsView.vue') },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./views/NotFoundView.vue') },
  ],
})

// After a rebuild and server restart, a tab still running the old bundle asks
// for page chunks whose hashed names no longer exist. Load the target page
// fresh so the browser picks up the new index.html. The stored path stops a
// reload loop if the chunk is still missing after the reload.
const RELOAD_KEY = 'ai-workflow-runner-chunk-reload'
const staleChunk =
  /Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed/i

router.onError((error: unknown, to) => {
  if (!(error instanceof Error) || !staleChunk.test(error.message)) return
  try {
    if (sessionStorage.getItem(RELOAD_KEY) === to.fullPath) return
    sessionStorage.setItem(RELOAD_KEY, to.fullPath)
  } catch {
    return // No storage: don't risk a reload loop.
  }
  window.location.assign(to.fullPath)
})

router.afterEach(() => {
  try {
    sessionStorage.removeItem(RELOAD_KEY)
  } catch {
    // Ignore storage errors.
  }
})
