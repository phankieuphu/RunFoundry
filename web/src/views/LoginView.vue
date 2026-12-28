<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { extractRetryAfterSeconds, formatAuthError } from '@/api/auth'
import { ApiError } from '@/api/client'
import { useAuth } from '@/composables/useAuth'

const route = useRoute()
const router = useRouter()
const { state, isMultiUser, isAuthenticated, isSessionExpired, isUnavailable, initAuth, signIn } = useAuth()

const username = ref('')
const password = ref('')
const showPassword = ref(false)
const submitting = ref(false)
const errorMessage = ref('')
const retrySeconds = ref(0)
let retryTimer: ReturnType<typeof setInterval> | undefined

const usernameInput = ref<HTMLInputElement>()

const safeRedirectTarget = computed(() => {
  const raw = typeof route.query.redirect === 'string' ? route.query.redirect : ''
  // Prevent open redirects: only allow same-origin app paths starting with a single '/'.
  if (raw && raw.startsWith('/') && !raw.startsWith('//') && !raw.startsWith('/login')) {
    return raw
  }
  return '/'
})

const sessionExpiredNotice = computed(() => {
  if (route.query.expired === '1' || isSessionExpired.value) {
    return state.error || 'Your session has expired or was revoked. Please sign in again.'
  }
  return ''
})

function startRetryCountdown(seconds: number) {
  if (retryTimer) clearInterval(retryTimer)
  retrySeconds.value = seconds
  retryTimer = setInterval(() => {
    retrySeconds.value -= 1
    if (retrySeconds.value <= 0 && retryTimer) {
      clearInterval(retryTimer)
      retryTimer = undefined
      retrySeconds.value = 0
    }
  }, 1000)
}

onMounted(async () => {
  await initAuth()
  if (!isMultiUser.value && !isUnavailable.value) {
    await router.replace('/')
    return
  }
  if (isMultiUser.value && isAuthenticated.value && state.principal) {
    await router.replace(safeRedirectTarget.value)
    return
  }
  usernameInput.value?.focus()
})

onBeforeUnmount(() => {
  password.value = ''
  if (retryTimer) clearInterval(retryTimer)
})

async function handleSubmit() {
  if (submitting.value || retrySeconds.value > 0) return
  errorMessage.value = ''

  if (!username.value.trim() || !password.value) {
    errorMessage.value = 'Enter both your username and password.'
    return
  }

  submitting.value = true
  try {
    await signIn(username.value, password.value)
    // Clear sensitive form state immediately after sign-in completes.
    password.value = ''
    showPassword.value = false
    await router.replace(safeRedirectTarget.value)
  } catch (e) {
    password.value = ''
    errorMessage.value = formatAuthError(e)
    if (e instanceof ApiError && (e.status === 429 || e.code === 'AUTH_RATE_LIMITED')) {
      const wait = extractRetryAfterSeconds(e.details) ?? 15
      startRetryCountdown(wait)
    }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="auth-page" data-testid="login-page">
    <div class="auth-card">
      <header class="auth-head">
        <img class="auth-logo" src="/favicon.svg" alt="" aria-hidden="true" width="40" height="40" />
        <h1>RunFoundry</h1>
        <p class="auth-subtitle">Sign in to continue</p>
      </header>

      <div v-if="isUnavailable" role="alert" class="auth-alert danger" data-testid="login-unavailable">
        {{ state.error || 'Authentication service is temporarily unavailable. Try again shortly.' }}
      </div>

      <div v-else-if="sessionExpiredNotice" role="status" class="auth-alert warning" data-testid="login-session-expired">
        {{ sessionExpiredNotice }}
      </div>

      <form class="auth-form" novalidate data-testid="login-form" @submit.prevent="handleSubmit">
        <div class="form-field">
          <label for="login-username">Username</label>
          <input
            id="login-username"
            ref="usernameInput"
            v-model="username"
            name="username"
            type="text"
            autocomplete="username"
            autocapitalize="none"
            spellcheck="false"
            required
            :disabled="submitting || isUnavailable"
            :aria-invalid="errorMessage ? 'true' : undefined"
            data-testid="login-username"
          />
        </div>

        <div class="form-field">
          <label for="login-password">Password</label>
          <div class="password-wrap">
            <input
              id="login-password"
              v-model="password"
              name="password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="current-password"
              required
              :disabled="submitting || isUnavailable"
              :aria-invalid="errorMessage ? 'true' : undefined"
              data-testid="login-password"
            />
            <button
              type="button"
              class="toggle-vis-btn"
              :aria-label="showPassword ? 'Hide password' : 'Show password'"
              :aria-pressed="showPassword"
              :disabled="submitting || isUnavailable"
              data-testid="login-toggle-password"
              @click="showPassword = !showPassword"
            >
              {{ showPassword ? 'Hide' : 'Show' }}
            </button>
          </div>
        </div>

        <p v-if="errorMessage" role="alert" class="auth-alert danger" data-testid="login-error">
          {{ errorMessage }}
        </p>

        <button
          type="submit"
          class="submit-btn"
          :disabled="submitting || isUnavailable || retrySeconds > 0"
          :aria-busy="submitting"
          data-testid="login-submit"
        >
          <template v-if="submitting">Signing in…</template>
          <template v-else-if="retrySeconds > 0">Wait {{ retrySeconds }}s…</template>
          <template v-else>Sign in</template>
        </button>
      </form>

      <footer class="auth-foot">
        <p>Contact your administrator if you need help accessing your account.</p>
        <div class="auth-links">
          <RouterLink to="/setup" data-testid="login-setup-link">Set up a new account</RouterLink>
          <span aria-hidden="true">·</span>
          <RouterLink to="/reset" data-testid="login-reset-link">Use a password reset code</RouterLink>
        </div>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.auth-page {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 2rem 1.25rem;
  background: radial-gradient(
    ellipse 70% 50% at 50% 15%,
    color-mix(in srgb, var(--app-accent) 12%, transparent),
    transparent 70%
  );
}
.auth-card {
  width: min(26.5rem, 100%);
  padding: 2rem 1.75rem 1.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.9rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  display: flex;
  flex-direction: column;
  gap: 1.25rem;
}
.auth-head {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 0.35rem;
}
.auth-logo {
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.65rem;
  box-shadow: 0 2px 10px rgba(37, 99, 235, 0.35);
}
.auth-head h1 {
  margin: 0.2rem 0 0;
  font-size: 1.4rem;
  font-weight: 600;
  color: var(--app-text);
}
.auth-subtitle {
  margin: 0;
  font-size: 0.88rem;
  color: var(--app-muted);
}
.auth-form {
  display: flex;
  flex-direction: column;
  gap: 0.95rem;
  margin: 0;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.32rem;
}
.form-field label {
  margin: 0;
  font-size: 0.84rem;
  font-weight: 600;
  color: var(--app-text);
}
.form-field input {
  margin: 0;
  font-size: 0.9rem;
}
.password-wrap {
  position: relative;
  display: flex;
  align-items: center;
}
.password-wrap input {
  padding-right: 4rem;
  width: 100%;
}
.toggle-vis-btn {
  position: absolute;
  right: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.25rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.toggle-vis-btn:hover:not(:disabled) {
  color: var(--app-text);
}
.auth-alert {
  margin: 0;
  padding: 0.6rem 0.75rem;
  border-radius: 0.55rem;
  font-size: 0.82rem;
  line-height: 1.45;
}
.auth-alert.danger {
  background: var(--app-danger-bg);
  color: var(--app-danger);
  border: 1px solid color-mix(in srgb, var(--app-danger) 35%, var(--app-border));
}
.auth-alert.warning {
  background: var(--app-warning-bg);
  color: var(--app-warning);
  border: 1px solid color-mix(in srgb, var(--app-warning) 35%, var(--app-border));
}
.submit-btn {
  width: 100%;
  margin: 0.15rem 0 0;
  padding: 0.6rem 1rem;
  border: 1px solid transparent;
  border-radius: 0.55rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.9rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.submit-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.auth-foot {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 0.45rem;
  text-align: center;
  padding-top: 0.75rem;
  border-top: 1px solid var(--app-border);
  font-size: 0.78rem;
  color: var(--app-muted);
}
.auth-foot p {
  margin: 0;
}
.auth-links {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.4rem;
}
.auth-links a {
  color: var(--app-accent);
  font-weight: 500;
  text-decoration: none;
}
.auth-links a:hover {
  text-decoration: underline;
}
</style>
