import { createRouter, createWebHistory } from 'vue-router'
import ChatsView from './views/ChatsView.vue'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    // Chat is the default screen; its Workflow dropdown can also start a run.
    { path: '/', name: 'home', component: ChatsView },
    { path: '/chats', redirect: '/' },
    { path: '/chats/:id', name: 'chat', component: () => import('./views/ChatView.vue'), props: true },
    { path: '/workflows', name: 'catalog', component: () => import('./views/CatalogView.vue') },
    {
      path: '/workflows/:id/run',
      name: 'new-run',
      component: () => import('./views/NewRunView.vue'),
      props: true,
    },
    { path: '/runs/:id', name: 'run', component: () => import('./views/RunView.vue'), props: true },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./views/NotFoundView.vue') },
  ],
})
