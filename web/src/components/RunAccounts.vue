<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, isGitHubStep, isJiraStep, type GitHubAccount, type ProviderProfile, type Step } from '@/api/client'

// The accounts a run uses: the gh account for GitHub steps and agents' git,
// and a profile per AI provider. Shown only when there is a choice to make.

const account = defineModel<string>('account', { default: '' })
const profiles = defineModel<Record<string, string>>('profiles', { default: () => ({}) })
const props = defineProps<{ steps: Step[]; disabled?: boolean }>()

const accounts = ref<GitHubAccount[]>([])
const allProfiles = ref<ProviderProfile[]>([])

onMounted(async () => {
  const [accountList, profileList] = await Promise.allSettled([api.githubAccounts(), api.profiles()])
  if (accountList.status === 'fulfilled') accounts.value = accountList.value
  if (profileList.status === 'fulfilled') allProfiles.value = profileList.value
})

const agentSteps = computed(() => props.steps.filter((step) => !step.uses && !isGitHubStep(step) && !isJiraStep(step)))
// gh matters to GitHub steps, and to agents that may push or call gh.
const usesGitHub = computed(() => props.steps.some(isGitHubStep) || agentSteps.value.length > 0)
const showAccounts = computed(() => usesGitHub.value && accounts.value.length > 1)

// Providers the workflow's agent steps use, with their profiles.
const providerChoices = computed(() => {
  const used = [...new Set(agentSteps.value.map((step) => step.provider))]
  return used
    .map((provider) => ({ provider, names: allProfiles.value.filter((p) => p.provider === provider).map((p) => p.name) }))
    .filter((choice) => choice.names.length > 0)
})

function setProfile(provider: string, name: string) {
  const next = { ...profiles.value }
  if (name) next[provider] = name
  else delete next[provider]
  profiles.value = next
}
</script>

<template>
  <fieldset v-if="showAccounts || providerChoices.length" class="run-accounts" data-testid="run-accounts">
    <legend>Accounts</legend>
    <label v-if="showAccounts" class="choice">
      <span>GitHub</span>
      <select v-model="account" :disabled="disabled" data-testid="run-github-account">
        <option value="">{{ accounts.find((a) => a.active)?.login ?? 'active account' }} (gh's active)</option>
        <option v-for="item in accounts.filter((a) => !a.active)" :key="item.login" :value="item.login">{{ item.login }}</option>
      </select>
    </label>
    <label v-for="choice in providerChoices" :key="choice.provider" class="choice">
      <span>{{ choice.provider }}</span>
      <select
        :value="profiles[choice.provider] ?? ''"
        :disabled="disabled"
        :data-testid="`run-profile-${choice.provider}`"
        @change="setProfile(choice.provider, ($event.target as HTMLSelectElement).value)"
      >
        <option value="">default sign-in</option>
        <option v-for="name in choice.names" :key="name" :value="name">{{ name }}</option>
      </select>
    </label>
    <p class="hint">
      Steps with their own <code>profile:</code> or <code>github_account:</code> keep it. Agents get the GitHub account's token,
      so <code>gh</code> and <code>git push</code> over HTTPS use it; SSH remotes keep using your SSH keys.
    </p>
  </fieldset>
</template>

<style scoped>
.run-accounts {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem 1rem;
  margin: 0;
  padding: 0.7rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
}
legend {
  padding: 0 0.3rem;
  font-size: 0.85rem;
  font-weight: 600;
}
.choice {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
  min-width: 11rem;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.choice select {
  margin: 0;
  padding: 0.35rem 0.5rem;
  font-size: 0.85rem;
}
.hint {
  flex-basis: 100%;
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
</style>
