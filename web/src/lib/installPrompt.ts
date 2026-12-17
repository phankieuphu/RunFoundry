// Generates ready-to-paste AI assistant prompts for installing and verifying
// the local CLIs required by RunFoundry (Claude Code, Codex, Antigravity, gh, Postgres),
// and optionally signal-cli for Signal steps.

import type { ProviderStatus } from '@/api/client'

export interface ProviderInstallInfo {
  id: string
  name: string
  binary: string
  installHint: string
  authHint: string
}

export const PROVIDER_INSTALL_INFO: Record<string, ProviderInstallInfo> = {
  claude: {
    id: 'claude',
    name: 'Claude Code',
    binary: 'claude',
    installHint: 'Install via `npm install -g @anthropic-ai/claude-code` or the official Anthropic installer (https://docs.anthropic.com/en/docs/claude-code)',
    authHint: 'Run `claude` once to complete browser sign-in, then verify with `claude --version`.',
  },
  codex: {
    id: 'codex',
    name: 'OpenAI Codex CLI',
    binary: 'codex',
    installHint: 'Install via `npm install -g @openai/codex` (or `brew install codex` on macOS)',
    authHint: 'Run `codex login` to authenticate with your ChatGPT/OpenAI account, then verify with `codex --version`.',
  },
  antigravity: {
    id: 'antigravity',
    name: 'Google Antigravity',
    binary: 'agy',
    installHint: 'Install Google Antigravity CLI (`agy`) from https://antigravity.google and ensure `agy` is on PATH',
    authHint: 'Sign in via `agy auth login` (or the Antigravity desktop app), then verify with `agy --version`.',
  },
}

/** Builds a copyable AI prompt to install and verify one specific provider CLI. */
export function buildSingleProviderPrompt(providerId: string): string {
  const info = PROVIDER_INSTALL_INFO[providerId]
  if (!info) {
    return `Help me install and authenticate the "${providerId}" CLI on my machine so RunFoundry can use it, then verify it with \`make check-providers\`.`
  }
  return [
    `Set up the **${info.name}** (\`${info.binary}\`) CLI on my machine for RunFoundry:`,
    '',
    '1. Detect my OS, architecture, shell, and installed package managers (`brew`, `npm`, `apt`, etc.).',
    `2. Check if \`${info.binary}\` is already installed (\`command -v ${info.binary} && ${info.binary} --version\`).`,
    `3. If missing, install it: ${info.installHint}.`,
    `4. Check authentication status. If not signed in, guide me through sign-in: ${info.authHint}`,
    `5. Verify RunFoundry can call it by running \`make check-providers\` and \`scripts/probe-provider.sh ${info.id}\`.`,
    '',
    'Do not overwrite existing configs or hardcode API keys; reuse my local CLI session login.',
  ].join('\n')
}

/**
 * Builds a comprehensive AI prompt to install missing (or all) RunFoundry CLIs
 * and optional prerequisites (GitHub CLI `gh`, PostgreSQL, Go, Node.js).
 */
export function buildQuickInstallPrompt(
  providers: ProviderStatus[],
  options: { missingOnly?: boolean; includePrereqs?: boolean } = {},
): string {
  const implemented = providers.filter((p) => p.implemented)
  const targets = options.missingOnly
    ? implemented.filter((p) => !p.available)
    : implemented

  const list = targets.length > 0 ? targets : implemented
  const cliLines = list.map((p) => {
    const info = PROVIDER_INSTALL_INFO[p.id]
    if (!info) return `- **${p.name}** (\`${p.id}\`)`
    const statusNote = !p.available && p.error ? ` *(currently: ${p.error})*` : ''
    return `- **${info.name}** (\`${info.binary}\`)${statusNote}: ${info.installHint}. Auth: ${info.authHint}`
  })

  const prereqBlock = options.includePrereqs
    ? [
        '',
        'Core prerequisites (install only if missing):',
        '- **Go 1.24+** (`go version`)',
        '- **PostgreSQL 15+** (`psql --version`, running locally with a `runfoundry` database via `make db-create`)',
        '- **Node.js 22+** (`node -v`, needed only when building the web UI)',
        '- **GitHub CLI (`gh`)** (`gh --version` & `gh auth status`, optional — needed for GitHub workflow steps)',
      ]
    : []

  return [
    'Help me quick-install and verify the local CLIs needed by **RunFoundry** on my machine.',
    '',
    'Steps:',
    '1. Detect my OS, architecture, shell, and available package managers (`brew`, `npm`, `apt`, `winget`, etc.).',
    '2. Check which of the required tools below are already installed and authenticated — skip anything already working.',
    '3. Install only the missing CLIs using safe, standard commands (ask before any `sudo` or destructive change).',
    '4. For any CLI that requires interactive browser login, pause and give me the exact login command to run.',
    '5. Finally, run `make check-providers` (and `gh auth status` if `gh` is installed) and print a clean status table.',
    '6. Optional — Signal notifications (`signal-cli`, for `provider: signal` steps). First ask me whether I want Signal; if I say no, skip this step entirely. If yes:',
    '   - Install it if missing: `brew install signal-cli` on macOS (it needs Java 21+), otherwise a release from https://github.com/AsamK/signal-cli/releases. Verify with `signal-cli --version`.',
    '   - Ask whether to link it to my existing Signal account as a new device (simplest; messages to my own number land in Note to Self) or to register a separate number (needs SMS and a captcha).',
    "   - To link: run `signal-cli link -n RunFoundry`, turn the `sgnl://` link it prints into a QR code (`qrencode -t ANSIUTF8 '<link>'`), and tell me to scan it in Signal → Settings → Linked devices. It expires in a few minutes: if it times out, make a new one.",
    '   - Start the daemon on a free local port: `signal-cli -a <my number> daemon --http=127.0.0.1:8080` (pick another port if 8080 is taken) and check that `curl http://127.0.0.1:8080/api/v1/check` answers 200.',
    '   - Tell me to restart RunFoundry with `SIGNAL_CLI_URL=http://127.0.0.1:<port> SIGNAL_CLI_ACCOUNT=<my number>`. Do not send a test message without asking me.',
    ...prereqBlock,
    '',
    'AI provider CLIs to check/install:',
    ...cliLines,
    '',
    'Important: RunFoundry reuses local signed-in CLI sessions — do not ask me to paste API keys.',
  ].join('\n')
}
