<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  formatAuthError,
  MIN_PASSWORD_LENGTH,
  type CreatePersonalTokenResponse,
  type PersonalAccessToken,
  type UserSession,
} from '@/api/auth'
import { api } from '@/api/client'
import CreateTokenDialog from '@/components/identity/CreateTokenDialog.vue'
import PersonalTokenList from '@/components/identity/PersonalTokenList.vue'
import RoleBadge from '@/components/identity/RoleBadge.vue'
import RolePermissionMatrix from '@/components/identity/RolePermissionMatrix.vue'
import SessionList from '@/components/identity/SessionList.vue'
import { useAuth } from '@/composables/useAuth'

type AccountTab = 'profile' | 'password' | 'sessions' | 'tokens'

const route = useRoute()
const router = useRouter()
const { state, principal, isMultiUser, initAuth, signOut } = useAuth()

const activeTab = ref<AccountTab>('profile')

// Password change state
const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const showPasswords = ref(false)
const changingPassword = ref(false)
const passwordError = ref('')
const passwordSuccess = ref('')

// Sessions state
const sessions = ref<UserSession[]>([])
const sessionsLoading = ref(false)
const sessionsError = ref('')
const revokingSessionId = ref<string | null>(null)

// Tokens state
const tokens = ref<PersonalAccessToken[]>([])
const tokensLoading = ref(false)
const tokensError = ref('')
const revokingTokenId = ref<string | null>(null)
const createTokenOpen = ref(false)

const minLength = computed(() => state.minPasswordLength || MIN_PASSWORD_LENGTH)

function syncTabFromHash(hash: string) {
  const clean = hash.replace(/^#/, '')
  if (clean === 'password' || clean === 'sessions' || clean === 'tokens' || clean === 'profile') {
    activeTab.value = clean
  }
}

watch(
  () => route.hash,
  (hash) => syncTabFromHash(hash),
  { immediate: true },
)

async function loadSessions() {
  sessionsLoading.value = true
  sessionsError.value = ''
  try {
    sessions.value = await api.ownSessions()
  } catch (e) {
    sessionsError.value = formatAuthError(e)
  } finally {
    sessionsLoading.value = false
  }
}

async function loadTokens() {
  tokensLoading.value = true
  tokensError.value = ''
  try {
    tokens.value = await api.personalTokens()
  } catch (e) {
    tokensError.value = formatAuthError(e)
  } finally {
    tokensLoading.value = false
  }
}

onMounted(async () => {
  await initAuth()
  if (principal.value) {
    void Promise.all([loadSessions(), loadTokens()])
  }
})

async function handleChangePassword() {
  if (changingPassword.value) return
  passwordError.value = ''
  passwordSuccess.value = ''

  if (!currentPassword.value) {
    passwordError.value = 'Enter your current password.'
    return
  }
  if (newPassword.value.length < minLength.value) {
    passwordError.value = `New password must be at least ${minLength.value} characters long.`
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    passwordError.value = 'New passwords do not match.'
    return
  }

  changingPassword.value = true
  try {
    await api.changePassword({
      currentPassword: currentPassword.value,
      newPassword: newPassword.value,
    })
    currentPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    showPasswords.value = false
    passwordSuccess.value = 'Your password has been updated.'
  } catch (e) {
    passwordError.value = formatAuthError(e)
  } finally {
    changingPassword.value = false
  }
}

async function handleRevokeSession(session: UserSession) {
  if (revokingSessionId.value) return
  revokingSessionId.value = session.id
  sessionsError.value = ''
  try {
    await api.revokeOwnSession(session.id)
    if (session.current) {
      await signOut()
      await router.push({ name: 'login' })
      return
    }
    sessions.value = sessions.value.filter((s) => s.id !== session.id)
  } catch (e) {
    sessionsError.value = formatAuthError(e)
  } finally {
    revokingSessionId.value = null
  }
}

function handleTokenCreated(res: CreatePersonalTokenResponse) {
  tokens.value = [res.token, ...tokens.value]
}

async function handleRevokeToken(token: PersonalAccessToken) {
  if (revokingTokenId.value) return
  revokingTokenId.value = token.id
  tokensError.value = ''
  try {
    await api.revokePersonalToken(token.id)
    tokens.value = tokens.value.filter((t) => t.id !== token.id)
  } catch (e) {
    tokensError.value = formatAuthError(e)
  } finally {
    revokingTokenId.value = null
  }
}

async function handleSignOut() {
  await signOut()
  await router.push({ name: 'login' })
}

function selectTab(tab: AccountTab) {
  activeTab.value = tab
  void router.replace({ hash: tab === 'profile' ? '' : `#${tab}` })
}
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">My account</span>
  </Teleport>

  <div class="page account-page" data-testid="account-page">
    <header class="page-head">
      <div>
        <h1>My account</h1>
        <p class="subtitle">Manage your profile, password, active sessions, and personal API tokens.</p>
      </div>
      <button v-if="isMultiUser && principal" type="button" class="btn-signout" data-testid="account-signout-btn" @click="handleSignOut">
        Sign out
      </button>
    </header>

    <div v-if="!principal" class="state-card" data-testid="account-unauthenticated">
      <p v-if="isMultiUser">Sign in to manage your personal account settings.</p>
      <p v-else>Individual account management is enabled when RunFoundry runs in multi-user authentication mode.</p>
      <RouterLink v-if="isMultiUser" to="/login" class="btn-primary-link">Sign in</RouterLink>
    </div>

    <template v-else>
      <div class="tab-bar" role="tablist" aria-label="Account sections">
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'profile'"
          :class="['tab-btn', { active: activeTab === 'profile' }]"
          data-testid="account-tab-profile"
          @click="selectTab('profile')"
        >
          Profile
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'password'"
          :class="['tab-btn', { active: activeTab === 'password' }]"
          data-testid="account-tab-password"
          @click="selectTab('password')"
        >
          Change password
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'sessions'"
          :class="['tab-btn', { active: activeTab === 'sessions' }]"
          data-testid="account-tab-sessions"
          @click="selectTab('sessions')"
        >
          Active sessions
          <span v-if="sessions.length > 0" class="tab-count">{{ sessions.length }}</span>
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'tokens'"
          :class="['tab-btn', { active: activeTab === 'tokens' }]"
          data-testid="account-tab-tokens"
          @click="selectTab('tokens')"
        >
          Personal API tokens
          <span v-if="tokens.length > 0" class="tab-count">{{ tokens.length }}</span>
        </button>
      </div>

      <!-- Profile tab -->
      <section v-if="activeTab === 'profile'" class="section-card" aria-label="Profile" data-testid="account-section-profile">
        <h2>Profile</h2>
        <dl class="profile-grid">
          <div class="profile-row">
            <dt>Display name</dt>
            <dd data-testid="account-display-name">{{ principal.displayName }}</dd>
          </div>
          <div v-if="principal.username" class="profile-row">
            <dt>Username</dt>
            <dd><code>{{ principal.username }}</code></dd>
          </div>
          <div class="profile-row">
            <dt>Role</dt>
            <dd><RoleBadge :role="principal.role" /></dd>
          </div>
          <div class="profile-row">
            <dt>Principal ID</dt>
            <dd><code>{{ principal.id }}</code></dd>
          </div>
          <div v-if="principal.sessionExpiresAt" class="profile-row">
            <dt>Session expires</dt>
            <dd>{{ new Date(principal.sessionExpiresAt).toLocaleString() }}</dd>
          </div>
        </dl>

        <RolePermissionMatrix v-if="principal.role" :selected-role="principal.role" />
      </section>

      <!-- Change password tab -->
      <section v-if="activeTab === 'password'" class="section-card" aria-label="Change password" data-testid="account-section-password">
        <h2>Change password</h2>
        <p class="section-desc">
          Choose a strong password of at least {{ minLength }} characters. Passphrases and password managers are encouraged.
        </p>

        <form class="password-form" novalidate data-testid="change-password-form" @submit.prevent="handleChangePassword">
          <div class="form-field">
            <label for="acct-current-pw">Current password</label>
            <input
              id="acct-current-pw"
              v-model="currentPassword"
              :type="showPasswords ? 'text' : 'password'"
              autocomplete="current-password"
              required
              :disabled="changingPassword"
              data-testid="change-password-current"
            />
          </div>

          <div class="form-field">
            <label for="acct-new-pw">New password</label>
            <input
              id="acct-new-pw"
              v-model="newPassword"
              :type="showPasswords ? 'text' : 'password'"
              autocomplete="new-password"
              required
              :disabled="changingPassword"
              data-testid="change-password-new"
            />
          </div>

          <div class="form-field">
            <label for="acct-confirm-pw">Confirm new password</label>
            <input
              id="acct-confirm-pw"
              v-model="confirmPassword"
              :type="showPasswords ? 'text' : 'password'"
              autocomplete="new-password"
              required
              :disabled="changingPassword"
              data-testid="change-password-confirm"
            />
          </div>

          <label class="show-pw-check">
            <input v-model="showPasswords" type="checkbox" :disabled="changingPassword" />
            <span>Show passwords</span>
          </label>

          <p v-if="passwordError" role="alert" class="alert-banner error" data-testid="change-password-error">
            {{ passwordError }}
          </p>
          <p v-if="passwordSuccess" role="status" class="alert-banner success" data-testid="change-password-success">
            {{ passwordSuccess }}
          </p>

          <div>
            <button
              type="submit"
              class="btn-primary"
              :disabled="changingPassword"
              :aria-busy="changingPassword"
              data-testid="change-password-submit"
            >
              {{ changingPassword ? 'Updating…' : 'Update password' }}
            </button>
          </div>
        </form>
      </section>

      <!-- Active sessions tab -->
      <section v-if="activeTab === 'sessions'" class="section-card" aria-label="Active sessions" data-testid="account-section-sessions">
        <div class="section-head-row">
          <div>
            <h2>Active sessions</h2>
            <p class="section-desc">Devices currently signed in to your RunFoundry account.</p>
          </div>
          <button type="button" class="btn-secondary" :disabled="sessionsLoading" @click="loadSessions">
            Refresh
          </button>
        </div>

        <SessionList
          :sessions="sessions"
          :loading="sessionsLoading"
          :error="sessionsError"
          :revoking-id="revokingSessionId"
          @revoke="handleRevokeSession"
          @retry="loadSessions"
        />
      </section>

      <!-- Personal API tokens tab -->
      <section v-if="activeTab === 'tokens'" class="section-card" aria-label="Personal API tokens" data-testid="account-section-tokens">
        <div class="section-head-row">
          <div>
            <h2>Personal API tokens</h2>
            <p class="section-desc">
              Create scoped automation credentials limited to your current role permissions. Tokens are shown once at creation.
            </p>
          </div>
          <button
            type="button"
            class="btn-primary"
            data-testid="create-token-open"
            @click="createTokenOpen = true"
          >
            + Create token
          </button>
        </div>

        <PersonalTokenList
          :tokens="tokens"
          :loading="tokensLoading"
          :error="tokensError"
          :revoking-id="revokingTokenId"
          @revoke="handleRevokeToken"
          @create="createTokenOpen = true"
          @retry="loadTokens"
        />

        <CreateTokenDialog
          :open="createTokenOpen"
          :allowed-permissions="principal.permissions"
          :max-lifetime-days="state.maxTokenLifetimeDays"
          @created="handleTokenCreated"
          @close="createTokenOpen = false"
        />
      </section>
    </template>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.account-page {
  max-width: 54rem;
}
.page-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin-bottom: 1.25rem;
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
.btn-signout {
  width: auto;
  margin: 0;
  padding: 0.42rem 0.85rem;
  border: 1px solid color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.82rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.state-card {
  padding: 1.25rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.75rem;
}
.state-card p {
  margin: 0;
  font-size: 0.88rem;
  color: var(--app-muted);
}
.btn-primary-link {
  display: inline-flex;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.84rem;
  font-weight: 600;
  text-decoration: none;
}
.tab-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  margin-bottom: 1rem;
  padding-bottom: 0.6rem;
  border-bottom: 1px solid var(--app-border);
}
.tab-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.42rem 0.8rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.84rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.tab-btn:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
.tab-btn.active {
  border-color: var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
  font-weight: 600;
}
.tab-count {
  padding: 0.05rem 0.4rem;
  border-radius: 999px;
  background: var(--app-surface);
  font-size: 0.7rem;
  font-weight: 700;
}
.section-card {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  padding: 1.25rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.section-card h2 {
  margin: 0;
  font-size: 1.05rem;
  font-weight: 600;
}
.section-head-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.section-desc {
  margin: 0.25rem 0 0;
  font-size: 0.83rem;
  color: var(--app-muted);
}
.profile-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(13rem, 1fr));
  gap: 0.85rem;
  margin: 0;
  padding: 0.85rem;
  border-radius: 0.6rem;
  background: var(--app-surface);
}
.profile-row dt {
  margin: 0;
  font-size: 0.72rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--app-muted);
}
.profile-row dd {
  margin: 0.2rem 0 0;
  font-size: 0.88rem;
  font-weight: 500;
}
.password-form {
  display: flex;
  flex-direction: column;
  gap: 0.85rem;
  max-width: 26rem;
  margin: 0;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.28rem;
}
.form-field label {
  margin: 0;
  font-size: 0.83rem;
  font-weight: 600;
}
.form-field input {
  margin: 0;
  font-size: 0.88rem;
}
.show-pw-check {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  margin: 0;
  font-size: 0.82rem;
  cursor: pointer;
}
.show-pw-check input {
  margin: 0;
}
.alert-banner {
  margin: 0;
  padding: 0.55rem 0.75rem;
  border-radius: 0.5rem;
  font-size: 0.82rem;
}
.alert-banner.error {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.alert-banner.success {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.btn-primary,
.btn-secondary {
  width: auto;
  margin: 0;
  padding: 0.44rem 0.9rem;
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
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
