<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage, type AgentSetupDetect, type ProviderStatus } from '@/api/client'
import ProviderIcon from '@/components/ProviderIcon.vue'

type SetupOS = 'macos' | 'windows'

interface SetupStep {
  label: string
  command: string
  note?: string
}

interface PlatformGuide {
  prerequisites: string
  steps: SetupStep[]
  tip?: string
}

interface AgentSetupGuide {
  id: 'claude' | 'codex' | 'antigravity'
  name: string
  binary: string
  summary: string
  guides: Record<SetupOS, PlatformGuide>
}

// Fixed setup content for macOS and Windows.
const AGENT_GUIDES: AgentSetupGuide[] = [
  {
    id: 'claude',
    name: 'Claude Code',
    binary: 'claude',
    summary: 'Anthropic CLI agent for coding, architecture, and review steps.',
    guides: {
      macos: {
        prerequisites: 'macOS 13+ with curl (or Homebrew / Node.js 18+).',
        steps: [
          {
            label: 'Install Claude Code CLI',
            command: 'curl -fsSL https://claude.ai/install.sh | bash',
            note: 'Alternative: brew install --cask claude-code or npm install -g @anthropic-ai/claude-code',
          },
          {
            label: 'Sign in with your Claude account',
            command: 'claude login',
            note: 'Opens your browser to authenticate once; RunFoundry reuses the local session.',
          },
          {
            label: 'Verify installation',
            command: 'claude --version && claude auth status',
          },
        ],
      },
      windows: {
        prerequisites: 'Windows 10/11 with PowerShell 5.1+ (or Node.js 18+ and Git for Windows).',
        steps: [
          {
            label: 'Install Claude Code CLI (PowerShell)',
            command: 'irm https://claude.ai/install.ps1 | iex',
            note: 'Alternative: npm install -g @anthropic-ai/claude-code',
          },
          {
            label: 'Sign in with your Claude account',
            command: 'claude login',
            note: 'Restart your terminal if claude is not immediately found on PATH.',
          },
          {
            label: 'Verify installation',
            command: 'claude --version; claude auth status',
          },
        ],
        tip: 'Run PowerShell or Windows Terminal as a normal user (Administrator is not required).',
      },
    },
  },
  {
    id: 'codex',
    name: 'OpenAI Codex CLI',
    binary: 'codex',
    summary: 'OpenAI CLI agent for implementation, debugging, and code review.',
    guides: {
      macos: {
        prerequisites: 'Node.js 18+ (or Homebrew) on macOS.',
        steps: [
          {
            label: 'Install Codex CLI',
            command: 'npm install -g @openai/codex',
            note: 'Alternative: brew install --cask codex',
          },
          {
            label: 'Sign in with ChatGPT / OpenAI',
            command: 'codex login',
            note: 'Uses your local Codex CLI session — no separate API key needed in RunFoundry.',
          },
          {
            label: 'Verify installation',
            command: 'codex --version && codex login status',
          },
        ],
      },
      windows: {
        prerequisites: 'Node.js 18+ on Windows (PowerShell / Windows Terminal).',
        steps: [
          {
            label: 'Install Codex CLI',
            command: 'npm install -g @openai/codex',
            note: 'Make sure npm global bin folder (%AppData%\\npm) is in your PATH.',
          },
          {
            label: 'Sign in with ChatGPT / OpenAI',
            command: 'codex login',
          },
          {
            label: 'Verify installation',
            command: 'codex --version; codex login status',
          },
        ],
        tip: 'For sandboxed file execution on Windows, WSL2 is also supported if you run RunFoundry inside WSL.',
      },
    },
  },
  {
    id: 'antigravity',
    name: 'Google Antigravity',
    binary: 'agy',
    summary: 'Google Antigravity CLI agent for multi-model workflows and operations.',
    guides: {
      macos: {
        prerequisites: 'macOS 13+ with Antigravity installed and `agy` on PATH.',
        steps: [
          {
            label: 'Install Antigravity CLI',
            command: 'brew install --cask antigravity',
            note: 'Or install the Antigravity desktop app and enable the `agy` command-line tool from its settings.',
          },
          {
            label: 'Sign in to Google Antigravity',
            command: 'agy auth login',
            note: 'If you are already signed in to the Antigravity app, `agy` reuses your session automatically.',
          },
          {
            label: 'Verify installation',
            command: 'agy --version',
          },
        ],
      },
      windows: {
        prerequisites: 'Windows 10/11 with winget or the Antigravity Windows installer.',
        steps: [
          {
            label: 'Install Antigravity',
            command: 'winget install Google.Antigravity',
            note: 'Restart your terminal after installation so `agy` is available on PATH.',
          },
          {
            label: 'Sign in to Google Antigravity',
            command: 'agy auth login',
          },
          {
            label: 'Verify installation',
            command: 'agy --version',
          },
        ],
      },
    },
  },
]

const RUN_COMMANDS: Record<SetupOS, SetupStep[]> = {
  macos: [
    {
      label: 'Verify all agent CLIs from RunFoundry',
      command: 'go run ./cmd/server -check-providers',
    },
    {
      label: 'Start RunFoundry in live mode',
      command: 'make run-live',
      note: 'Or read-only sandboxed mode: make run-live-readonly',
    },
  ],
  windows: [
    {
      label: 'Verify all agent CLIs from RunFoundry (PowerShell)',
      command: 'go run ./cmd/server -check-providers',
    },
    {
      label: 'Start RunFoundry in live mode (PowerShell)',
      command: 'go run ./cmd/server start --foreground -live -full-access',
      note: 'Or read-only sandboxed mode: go run ./cmd/server start --foreground -live --no-full-access',
    },
  ],
}

function guessClientOS(): SetupOS {
  if (typeof navigator !== 'undefined' && /win/i.test(navigator.userAgent)) {
    return 'windows'
  }
  return 'macos'
}

const selectedOS = ref<SetupOS>(guessClientOS())
const userPickedOS = ref(false)
const detectResult = ref<AgentSetupDetect | null>(null)
const detecting = ref(false)
const detectError = ref('')
const copiedKey = ref('')

const detectedHostOS = computed<SetupOS | null>(() => {
  const p = detectResult.value?.platform
  if (p === 'macos' || p === 'windows') return p
  return null
})

const statusByProvider = computed<Record<string, ProviderStatus>>(() => {
  const map: Record<string, ProviderStatus> = {}
  for (const p of detectResult.value?.providers ?? []) {
    map[p.id] = p
  }
  return map
})

const readyCount = computed(() => {
  return AGENT_GUIDES.filter((agent) => statusByProvider.value[agent.id]?.available).length
})

const checkedAtLabel = computed(() => {
  if (!detectResult.value?.checkedAt) return ''
  const d = new Date(detectResult.value.checkedAt)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
})

function selectOS(os: SetupOS) {
  selectedOS.value = os
  userPickedOS.value = true
}

async function runDetect() {
  detecting.value = true
  detectError.value = ''
  try {
    const result = await api.detectAgentSetup()
    detectResult.value = result
    if (!userPickedOS.value && (result.platform === 'macos' || result.platform === 'windows')) {
      selectedOS.value = result.platform
    }
  } catch (e) {
    detectError.value = errorMessage(e)
  } finally {
    detecting.value = false
  }
}

async function copyCommand(key: string, command: string) {
  try {
    await navigator.clipboard.writeText(command)
    copiedKey.value = key
    window.setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 1800)
  } catch {
    // Clipboard access may be restricted; ignore silently.
  }
}

onMounted(runDetect)
</script>

<template>
  <Teleport defer to="#topbar-title">
    <span class="topbar-heading">Agent Setup</span>
  </Teleport>

  <div class="page rf-page" data-testid="agent-setup-page">
    <header class="rf-head">
      <div>
        <h1>Agent Setup</h1>
        <p class="rf-sub">
          Install and sign in to your local AI agent CLIs for macOS or Windows, then detect readiness in one click.
        </p>
      </div>
      <button
        type="button"
        class="btn-primary"
        :disabled="detecting"
        data-testid="detect-agents-btn"
        @click="runDetect"
      >
        {{ detecting ? 'Detecting…' : 'Detect agents' }}
      </button>
    </header>

    <section class="toolbar">
      <div class="os-tabs" role="tablist" aria-label="Target operating system">
        <button
          type="button"
          role="tab"
          :aria-selected="selectedOS === 'macos'"
          :class="['os-tab', { active: selectedOS === 'macos' }]"
          data-testid="os-tab-macos"
          @click="selectOS('macos')"
        >
          <span>macOS</span>
          <span v-if="detectedHostOS === 'macos'" class="detected-tag">Detected</span>
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="selectedOS === 'windows'"
          :class="['os-tab', { active: selectedOS === 'windows' }]"
          data-testid="os-tab-windows"
          @click="selectOS('windows')"
        >
          <span>Windows</span>
          <span v-if="detectedHostOS === 'windows'" class="detected-tag">Detected</span>
        </button>
      </div>

      <div v-if="detectResult" class="detect-summary" data-testid="detect-summary">
        <span :class="['summary-dot', readyCount === AGENT_GUIDES.length ? 'ok' : readyCount > 0 ? 'partial' : 'down']" />
        <strong>{{ readyCount }} / {{ AGENT_GUIDES.length }} agents ready</strong>
        <span class="summary-meta">
          Host: {{ detectResult.os }}/{{ detectResult.arch }}
          <template v-if="checkedAtLabel"> · Checked {{ checkedAtLabel }}</template>
        </span>
      </div>
      <div v-else-if="detecting" class="detect-summary muted" aria-busy="true">
        Probing local agent CLIs…
      </div>
    </section>

    <div v-if="detectError" role="alert" class="rf-alert">{{ detectError }}</div>

    <div v-if="detectResult && !detectResult.live" class="mode-banner" data-testid="demo-mode-banner">
      <strong>Server is currently running in Demo mode.</strong>
      Local CLI detection above reflects your actual machine. Restart RunFoundry with live mode (see bottom section) to execute real agent sessions.
    </div>

    <div class="agent-list">
      <article v-for="agent in AGENT_GUIDES" :key="agent.id" class="agent-card" :data-testid="`setup-card-${agent.id}`">
        <header class="card-head">
          <div class="card-title">
            <ProviderIcon :provider="agent.id" size="md" />
            <div>
              <h2>{{ agent.name }}</h2>
              <p class="card-sub">
                Binary: <code>{{ agent.binary }}</code> · {{ agent.summary }}
              </p>
            </div>
          </div>

          <span v-if="detecting && !statusByProvider[agent.id]" class="status-pill checking">Checking…</span>
          <span v-else-if="statusByProvider[agent.id]?.available" class="status-pill ok">Ready</span>
          <span v-else-if="statusByProvider[agent.id]" class="status-pill down">Not ready</span>
          <span v-else class="status-pill checking">Not checked</span>
        </header>

        <div v-if="statusByProvider[agent.id]" class="detect-box" :class="{ ok: statusByProvider[agent.id]?.available, err: !statusByProvider[agent.id]?.available }">
          <template v-if="statusByProvider[agent.id]?.available">
            <span class="detect-label">Detected:</span>
            <span class="mono">
              {{ statusByProvider[agent.id]?.version ? `${statusByProvider[agent.id]?.version} · ` : '' }}{{ statusByProvider[agent.id]?.status || 'Authenticated' }}
            </span>
          </template>
          <template v-else>
            <span class="detect-label">Detection issue:</span>
            <span class="mono">{{ statusByProvider[agent.id]?.error || 'CLI not found or not signed in' }}</span>
          </template>
        </div>

        <p class="prereq">
          <strong>Prerequisites ({{ selectedOS === 'macos' ? 'macOS' : 'Windows' }}):</strong>
          {{ agent.guides[selectedOS].prerequisites }}
        </p>

        <ol class="step-list">
          <li v-for="(step, idx) in agent.guides[selectedOS].steps" :key="idx" class="step-item">
            <div class="step-label">{{ step.label }}</div>
            <div class="cmd-row">
              <pre class="cmd-code"><code>{{ step.command }}</code></pre>
              <button
                type="button"
                class="copy-btn"
                @click="copyCommand(`${agent.id}-${selectedOS}-${idx}`, step.command)"
              >
                {{ copiedKey === `${agent.id}-${selectedOS}-${idx}` ? 'Copied' : 'Copy' }}
              </button>
            </div>
            <p v-if="step.note" class="step-note">{{ step.note }}</p>
          </li>
        </ol>

        <p v-if="agent.guides[selectedOS].tip" class="tip-box">
          <strong>Tip:</strong> {{ agent.guides[selectedOS].tip }}
        </p>
      </article>
    </div>

    <section class="verify-card">
      <header class="verify-head">
        <h2>Verify &amp; Run in Live Mode ({{ selectedOS === 'macos' ? 'macOS' : 'Windows' }})</h2>
        <p>After installing and signing in to at least one agent above, run these commands in the project root:</p>
      </header>
      <ol class="step-list">
        <li v-for="(step, idx) in RUN_COMMANDS[selectedOS]" :key="idx" class="step-item">
          <div class="step-label">{{ step.label }}</div>
          <div class="cmd-row">
            <pre class="cmd-code"><code>{{ step.command }}</code></pre>
            <button
              type="button"
              class="copy-btn"
              @click="copyCommand(`run-${selectedOS}-${idx}`, step.command)"
            >
              {{ copiedKey === `run-${selectedOS}-${idx}` ? 'Copied' : 'Copy' }}
            </button>
          </div>
          <p v-if="step.note" class="step-note">{{ step.note }}</p>
        </li>
      </ol>
    </section>
  </div>
</template>

<style scoped>
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
}
.rf-page {
  max-width: 60rem;
}
.rf-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
  margin-bottom: 1.15rem;
}
.rf-head h1 {
  margin: 0;
  font-size: 1.45rem;
  font-weight: 600;
}
.rf-sub {
  margin: 0.25rem 0 0;
  color: var(--app-muted);
  font-size: 0.875rem;
}
.btn-primary {
  flex: none;
  width: auto;
  margin: 0;
  padding: 0.5rem 0.95rem;
  border: 1px solid var(--app-accent);
  border-radius: 0.5rem;
  background: var(--app-accent);
  color: #fff;
  font-size: 0.82rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-primary:disabled {
  opacity: 0.6;
  cursor: wait;
}
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}
.os-tabs {
  display: inline-flex;
  padding: 0.2rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-sidebar-bg);
  gap: 0.2rem;
}
.os-tab {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.4rem 0.85rem;
  border: none;
  border-radius: 0.45rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.82rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.os-tab.active {
  background: var(--app-card-bg);
  color: var(--app-text);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
}
.detected-tag {
  padding: 0.06rem 0.4rem;
  border-radius: 999px;
  background: var(--app-success-bg);
  color: var(--app-success);
  font-size: 0.66rem;
  font-weight: 600;
}
.detect-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.8rem;
}
.summary-dot {
  width: 0.52rem;
  height: 0.52rem;
  border-radius: 50%;
}
.summary-dot.ok {
  background: var(--app-success);
}
.summary-dot.partial {
  background: #d97706;
}
.summary-dot.down {
  background: var(--app-danger);
}
.summary-meta {
  color: var(--app-muted);
  font-size: 0.76rem;
}
.rf-alert {
  margin-bottom: 1rem;
  padding: 0.7rem 0.9rem;
  border-radius: 0.55rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.84rem;
}
.mode-banner {
  margin-bottom: 1rem;
  padding: 0.75rem 0.95rem;
  border: 1px solid var(--app-border);
  border-radius: 0.65rem;
  background: var(--app-sidebar-bg);
  font-size: 0.82rem;
  color: var(--app-muted);
  line-height: 1.5;
}
.mode-banner strong {
  color: var(--app-text);
}
.agent-list {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  margin-bottom: 1.25rem;
}
.agent-card,
.verify-card {
  padding: 1.05rem 1.15rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: none;
}
.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.75rem;
}
.card-title {
  display: flex;
  align-items: center;
  gap: 0.7rem;
}
.card-title h2 {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
}
.card-sub {
  margin: 0.15rem 0 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
.card-sub code {
  font-size: 0.75rem;
}
.status-pill {
  flex: none;
  padding: 0.16rem 0.6rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 600;
}
.status-pill.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.status-pill.down {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.status-pill.checking {
  background: var(--app-surface);
  color: var(--app-muted);
}
.detect-box {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  margin-bottom: 0.75rem;
  padding: 0.5rem 0.75rem;
  border-radius: 0.5rem;
  font-size: 0.77rem;
  line-height: 1.4;
}
.detect-box.ok {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.detect-box.err {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.detect-label {
  font-weight: 600;
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  word-break: break-word;
}
.prereq {
  margin: 0 0 0.75rem;
  font-size: 0.81rem;
  color: var(--app-muted);
}
.prereq strong {
  color: var(--app-text);
}
.step-list {
  margin: 0;
  padding-left: 1.2rem;
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.step-item {
  font-size: 0.83rem;
}
.step-label {
  font-weight: 600;
  margin-bottom: 0.3rem;
}
.cmd-row {
  display: flex;
  align-items: stretch;
  gap: 0.5rem;
}
.cmd-code {
  flex: 1;
  margin: 0;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-sidebar-bg);
  font-size: 0.78rem;
  overflow-x: auto;
  white-space: pre;
}
.copy-btn {
  flex: none;
  width: auto;
  margin: 0;
  padding: 0.35rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.75rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.copy-btn:hover {
  border-color: var(--app-accent);
  color: var(--app-accent);
}
.step-note {
  margin: 0.3rem 0 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.tip-box {
  margin: 0.8rem 0 0;
  padding: 0.55rem 0.75rem;
  border-left: 3px solid var(--app-accent);
  border-radius: 0.35rem;
  background: var(--app-sidebar-bg);
  font-size: 0.78rem;
  color: var(--app-muted);
}
.tip-box strong {
  color: var(--app-text);
}
.verify-head h2 {
  margin: 0;
  font-size: 0.98rem;
  font-weight: 600;
}
.verify-head p {
  margin: 0.25rem 0 0.8rem;
  font-size: 0.81rem;
  color: var(--app-muted);
}
.muted {
  color: var(--app-muted);
}
</style>
