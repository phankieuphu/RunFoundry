<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { formatAuthError, MIN_PASSWORD_LENGTH } from '@/api/auth'
import { api } from '@/api/client'
import { useAuth } from '@/composables/useAuth'

const route = useRoute()
const { state, initAuth } = useAuth()

const isResetMode = computed(
  () => route.name === 'password-reset' || route.query.mode === 'reset',
)

const minLength = computed(() => state.minPasswordLength || MIN_PASSWORD_LENGTH)

const secret = ref(typeof route.query.token === 'string' ? route.query.token : '')
const password = ref('')
const confirmPassword = ref('')
const showPassword = ref(false)
const submitting = ref(false)
const completed = ref(false)
const errorMessage = ref('')
const fieldErrors = ref<Record<string, string>>({})

const passwordLengthOk = computed(() => password.value.length >= minLength.value)
const passwordsMatch = computed(
  () => password.value.length > 0 && password.value === confirmPassword.value,
)

onMounted(() => {
  void initAuth()
})

onBeforeUnmount(() => {
  secret.value = ''
  password.value = ''
  confirmPassword.value = ''
})

function validate(): boolean {
  const errs: Record<string, string> = {}
  if (!secret.value.trim()) {
    errs.secret = isResetMode.value
      ? 'Enter the password reset code provided by your administrator.'
      : 'Enter the one-time setup code provided by your administrator.'
  }
  if (password.value.length < minLength.value) {
    errs.password = `Password must be at least ${minLength.value} characters long.`
  }
  if (confirmPassword.value !== password.value) {
    errs.confirmPassword = 'Passwords do not match.'
  }
  fieldErrors.value = errs
  return Object.keys(errs).length === 0
}

async function handleSubmit() {
  if (submitting.value) return
  errorMessage.value = ''
  if (!validate()) return

  submitting.value = true
  try {
    const payload = { secret: secret.value.trim(), password: password.value }
    if (isResetMode.value) {
      await api.resetPassword(payload)
    } else {
      await api.completeAccountSetup(payload)
    }
    secret.value = ''
    password.value = ''
    confirmPassword.value = ''
    showPassword.value = false
    completed.value = true
  } catch (e) {
    errorMessage.value = formatAuthError(
      e,
      'Could not verify the setup code. It may have expired or already been used.',
    )
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="setup-page" data-testid="account-setup-page">
    <div class="setup-card">
      <header class="setup-head">
        <img class="setup-logo" src="/favicon.svg" alt="" aria-hidden="true" width="40" height="40" />
        <h1>{{ isResetMode ? 'Reset your password' : 'Set up your account' }}</h1>
        <p class="setup-subtitle">
          {{
            isResetMode
              ? 'Enter the one-time reset code from your administrator to choose a new password.'
              : 'Enter the one-time setup code from your administrator to activate your account.'
          }}
        </p>
      </header>

      <div v-if="completed" class="success-box" role="status" data-testid="setup-success">
        <strong>{{ isResetMode ? 'Password updated.' : 'Account setup complete.' }}</strong>
        <p>You can now sign in with your username and new password.</p>
        <RouterLink to="/login" class="primary-link" data-testid="setup-goto-login">
          Continue to Sign in
        </RouterLink>
      </div>

      <form v-else class="setup-form" novalidate data-testid="setup-form" @submit.prevent="handleSubmit">
        <div class="form-field">
          <label for="setup-secret">{{ isResetMode ? 'Password reset code' : 'One-time setup code' }}</label>
          <input
            id="setup-secret"
            v-model="secret"
            type="text"
            autocomplete="one-time-code"
            autocapitalize="none"
            spellcheck="false"
            required
            placeholder="Paste one-time code"
            :disabled="submitting"
            :aria-invalid="fieldErrors.secret ? 'true' : undefined"
            :aria-describedby="fieldErrors.secret ? 'setup-secret-err' : undefined"
            data-testid="setup-secret-input"
          />
          <p v-if="fieldErrors.secret" id="setup-secret-err" role="alert" class="field-error">
            {{ fieldErrors.secret }}
          </p>
        </div>

        <div class="form-field">
          <label for="setup-password">New password</label>
          <div class="password-wrap">
            <input
              id="setup-password"
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="new-password"
              required
              :disabled="submitting"
              :aria-invalid="fieldErrors.password ? 'true' : undefined"
              aria-describedby="setup-password-hint"
              data-testid="setup-password-input"
            />
            <button
              type="button"
              class="toggle-vis-btn"
              :aria-label="showPassword ? 'Hide password' : 'Show password'"
              :aria-pressed="showPassword"
              :disabled="submitting"
              data-testid="setup-toggle-password"
              @click="showPassword = !showPassword"
            >
              {{ showPassword ? 'Hide' : 'Show' }}
            </button>
          </div>
          <small id="setup-password-hint" :class="['hint-line', { ok: passwordLengthOk }]">
            {{ passwordLengthOk ? '✓' : '•' }} At least {{ minLength }} characters (passphrases and password managers supported)
          </small>
          <p v-if="fieldErrors.password" role="alert" class="field-error">
            {{ fieldErrors.password }}
          </p>
        </div>

        <div class="form-field">
          <label for="setup-confirm">Confirm new password</label>
          <input
            id="setup-confirm"
            v-model="confirmPassword"
            :type="showPassword ? 'text' : 'password'"
            autocomplete="new-password"
            required
            :disabled="submitting"
            :aria-invalid="fieldErrors.confirmPassword ? 'true' : undefined"
            data-testid="setup-confirm-input"
          />
          <small v-if="confirmPassword" :class="['hint-line', { ok: passwordsMatch }]">
            {{ passwordsMatch ? '✓ Passwords match' : '• Passwords do not match yet' }}
          </small>
          <p v-if="fieldErrors.confirmPassword" role="alert" class="field-error">
            {{ fieldErrors.confirmPassword }}
          </p>
        </div>

        <p v-if="errorMessage" role="alert" class="form-error" data-testid="setup-error">
          {{ errorMessage }}
        </p>

        <button
          type="submit"
          class="submit-btn"
          :disabled="submitting"
          :aria-busy="submitting"
          data-testid="setup-submit"
        >
          {{
            submitting
              ? 'Saving…'
              : isResetMode
                ? 'Reset password'
                : 'Complete account setup'
          }}
        </button>
      </form>

      <footer class="setup-foot">
        <RouterLink to="/login" data-testid="setup-back-login">Back to Sign in</RouterLink>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.setup-page {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 2rem 1.25rem;
}
.setup-card {
  width: min(28rem, 100%);
  padding: 2rem 1.75rem 1.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.9rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  display: flex;
  flex-direction: column;
  gap: 1.25rem;
}
.setup-head {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 0.35rem;
}
.setup-logo {
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.65rem;
}
.setup-head h1 {
  margin: 0.2rem 0 0;
  font-size: 1.35rem;
  font-weight: 600;
}
.setup-subtitle {
  margin: 0;
  font-size: 0.85rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.setup-form {
  display: flex;
  flex-direction: column;
  gap: 0.9rem;
  margin: 0;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.form-field label {
  margin: 0;
  font-size: 0.84rem;
  font-weight: 600;
}
.form-field input {
  margin: 0;
  font-size: 0.88rem;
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
.hint-line {
  font-size: 0.76rem;
  color: var(--app-muted);
}
.hint-line.ok {
  color: var(--app-success);
}
.field-error,
.form-error {
  margin: 0;
  padding: 0.5rem 0.68rem;
  border-radius: 0.45rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8rem;
}
.success-box {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 0.6rem;
  padding: 1rem;
  border-radius: 0.65rem;
  background: var(--app-success-bg);
  color: var(--app-success);
  font-size: 0.86rem;
}
.success-box p {
  margin: 0;
  color: var(--app-text);
}
.primary-link,
.submit-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  margin: 0;
  padding: 0.58rem 1rem;
  border: 1px solid transparent;
  border-radius: 0.55rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.88rem;
  font-weight: 600;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
}
.submit-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.setup-foot {
  text-align: center;
  padding-top: 0.75rem;
  border-top: 1px solid var(--app-border);
  font-size: 0.82rem;
}
.setup-foot a {
  color: var(--app-accent);
  text-decoration: none;
  font-weight: 500;
}
</style>
