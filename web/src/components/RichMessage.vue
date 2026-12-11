<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'

const props = defineProps<{ content: string }>()

type InlineToken =
  | { kind: 'text'; text: string }
  | { kind: 'code'; text: string }
  | { kind: 'bold'; children: InlineToken[] }
  | { kind: 'italic'; children: InlineToken[] }
  | { kind: 'strike'; children: InlineToken[] }
  | { kind: 'link'; label: string; href: string }
  | { kind: 'image'; alt: string; src: string }

interface ListItem {
  depth: number
  number?: number
  lines: InlineToken[][]
}

type Block =
  | { type: 'code'; lang: string; code: string }
  | { type: 'image'; alt: string; src: string }
  | { type: 'video'; label: string; src: string }
  | { type: 'audio'; label: string; src: string }
  | { type: 'heading'; level: number; tokens: InlineToken[] }
  | { type: 'hr' }
  | { type: 'blockquote'; lines: InlineToken[][] }
  | { type: 'list'; ordered: boolean; start: number; items: ListItem[] }
  | { type: 'table'; headers: InlineToken[][]; rows: InlineToken[][][] }
  | { type: 'paragraph'; lines: InlineToken[][] }

interface CodeSpan {
  kind: 'plain' | 'comment' | 'string' | 'keyword' | 'number' | 'key' | 'var'
  text: string
}

const copiedBlock = ref<number | null>(null)
const brokenMedia = ref<Record<string, boolean>>({})
const lightbox = ref<{ src: string; alt: string } | null>(null)
let copyTimer: ReturnType<typeof setTimeout> | undefined

const IMAGE_EXT = /\.(png|jpe?g|gif|webp|svg|avif|bmp)(\?[^#\s]*)?(#\S*)?$/i
const VIDEO_EXT = /\.(mp4|webm|mov|m4v|ogv)(\?[^#\s]*)?(#\S*)?$/i
const AUDIO_EXT = /\.(mp3|wav|m4a|aac|ogg|flac)(\?[^#\s]*)?(#\S*)?$/i

function safeUrl(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  if (trimmed.startsWith('/')) return trimmed
  if (/^data:(image|video|audio)\//i.test(trimmed)) return trimmed
  if (/^blob:/i.test(trimmed)) return trimmed
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.href
    }
  } catch {
    return null
  }
  return null
}

function classifyMediaUrl(url: string): 'image' | 'video' | 'audio' | null {
  if (/^data:image\//i.test(url) || IMAGE_EXT.test(url)) return 'image'
  if (/^data:video\//i.test(url) || VIDEO_EXT.test(url)) return 'video'
  if (/^data:audio\//i.test(url) || AUDIO_EXT.test(url)) return 'audio'
  return null
}

function parseInline(text: string, depth = 0): InlineToken[] {
  if (depth > 4) return [{ kind: 'text', text }]
  const tokens: InlineToken[] = []
  const pattern =
    /(`[^`\n]+`)|(!\[([^\]]*)\]\(([^)\s]+)\))|(\[([^\]]+)\]\(([^)\s]+)\))|(\*\*([^*\n]+?)\*\*)|(~~([^~\n]+?)~~)|(\*([^*\n]+?)\*)|(https?:\/\/[^\s<>)"]+)/g
  let last = 0
  let match: RegExpExecArray | null

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > last) {
      tokens.push({ kind: 'text', text: text.slice(last, match.index) })
    }
    if (match[1]) {
      tokens.push({ kind: 'code', text: match[1].slice(1, -1) })
    } else if (match[2]) {
      const src = safeUrl(match[4] ?? '')
      if (src) {
        tokens.push({ kind: 'image', alt: match[3] ?? '', src })
      } else {
        tokens.push({ kind: 'text', text: match[2] })
      }
    } else if (match[5]) {
      const href = safeUrl(match[7] ?? '')
      if (href) {
        tokens.push({ kind: 'link', label: match[6] ?? href, href })
      } else {
        tokens.push({ kind: 'text', text: match[5] })
      }
    } else if (match[8]) {
      tokens.push({ kind: 'bold', children: parseInline(match[9] ?? '', depth + 1) })
    } else if (match[10]) {
      tokens.push({ kind: 'strike', children: parseInline(match[11] ?? '', depth + 1) })
    } else if (match[12]) {
      tokens.push({ kind: 'italic', children: parseInline(match[13] ?? '', depth + 1) })
    } else if (match[14]) {
      const rawUrl = match[14].replace(/[.,;:!?]+$/, '')
      const trailing = match[14].slice(rawUrl.length)
      const href = safeUrl(rawUrl)
      if (href) {
        tokens.push({ kind: 'link', label: rawUrl, href })
      } else {
        tokens.push({ kind: 'text', text: rawUrl })
      }
      if (trailing) tokens.push({ kind: 'text', text: trailing })
    }
    last = pattern.lastIndex
  }

  if (last < text.length) {
    tokens.push({ kind: 'text', text: text.slice(last) })
  }
  return tokens
}

function splitTableRow(line: string): string[] {
  return line
    .trim()
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map((cell) => cell.trim())
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim()
  return /^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$/.test(trimmed)
}

function standaloneMedia(line: string): Block | null {
  const trimmed = line.trim()
  if (!trimmed) return null

  const imgMatch = /^!\[([^\]]*)\]\(([^)\s]+)\)$/.exec(trimmed)
  if (imgMatch) {
    const src = safeUrl(imgMatch[2] ?? '')
    if (src) {
      const kind = classifyMediaUrl(src)
      if (kind === 'video') return { type: 'video', label: imgMatch[1] ?? '', src }
      if (kind === 'audio') return { type: 'audio', label: imgMatch[1] ?? '', src }
      return { type: 'image', alt: imgMatch[1] ?? '', src }
    }
  }

  const linkMatch = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(trimmed)
  if (linkMatch) {
    const src = safeUrl(linkMatch[2] ?? '')
    if (src) {
      const kind = classifyMediaUrl(src)
      if (kind === 'video') return { type: 'video', label: linkMatch[1] ?? '', src }
      if (kind === 'audio') return { type: 'audio', label: linkMatch[1] ?? '', src }
      if (kind === 'image') return { type: 'image', alt: linkMatch[1] ?? '', src }
    }
  }

  if (/^(https?:\/\/\S+|data:(image|video|audio)\/\S+)$/i.test(trimmed)) {
    const src = safeUrl(trimmed)
    if (src) {
      const kind = classifyMediaUrl(src)
      if (kind === 'image') return { type: 'image', alt: '', src }
      if (kind === 'video') return { type: 'video', label: '', src }
      if (kind === 'audio') return { type: 'audio', label: '', src }
    }
  }

  return null
}

function leadingSpaces(line: string): number {
  let count = 0
  for (const ch of line) {
    if (ch === ' ') count++
    else if (ch === '\t') count += 2
    else break
  }
  return count
}

const UL_RE = /^([ \t]*)[-*+]\s+(.+)$/
const OL_RE = /^([ \t]*)(\d+)[.)]\s+(.+)$/

function detectRawStructured(content: string): { lang: 'yaml' | 'json'; code: string } | null {
  const trimmed = content.trim()
  if (!trimmed || trimmed.includes('```') || trimmed.includes('~~~')) return null

  // Raw JSON object or array
  if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
    try {
      JSON.parse(trimmed)
      return { lang: 'json', code: trimmed }
    } catch {
      // Not valid JSON; fall through to markdown.
    }
  }

  // Raw YAML document (e.g., workflow definitions starting with version:/id:/steps: or YAML key-value structure)
  const lines = trimmed.split('\n')
  if (lines.length >= 3) {
    const hasTopKey = /^[a-zA-Z_][a-zA-Z0-9_-]*:\s*/.test(lines[0]!)
    const hasWorkflowShape =
      /^version:\s*\d+/m.test(trimmed) && /^id:\s*\S+/m.test(trimmed) && /^steps:\s*$/m.test(trimmed)
    const yamlKeyLines = lines.filter((l) => /^\s*(?:-\s+)?[a-zA-Z_][a-zA-Z0-9_-]*:\s*/.test(l)).length
    const hasIndentedBlock = lines.some((l) => /^\s{2,}(?:-\s+)?[a-zA-Z_][a-zA-Z0-9_-]*:/.test(l))
    if (hasWorkflowShape || (hasTopKey && hasIndentedBlock && yamlKeyLines >= 4)) {
      return { lang: 'yaml', code: trimmed }
    }
  }

  return null
}

function workflowMeta(lang: string, code: string): { id: string; stepCount: number } | null {
  if (lang.toLowerCase() !== 'yaml' && lang.toLowerCase() !== 'yml') return null
  const idMatch = /^id:\s*["']?([A-Za-z0-9_-]+)["']?\s*$/m.exec(code)
  if (!idMatch || !/^steps:\s*$/m.test(code)) return null
  const stepMatches = code.match(/^\s*-\s+id:\s*\S+/gm)
  if (!stepMatches || stepMatches.length === 0) return null
  return { id: idMatch[1]!, stepCount: stepMatches.length }
}

const blocks = computed<Block[]>(() => {
  const normalized = props.content.replace(/\r\n/g, '\n')
  const rawStructured = detectRawStructured(normalized)
  if (rawStructured) {
    return [{ type: 'code', lang: rawStructured.lang, code: rawStructured.code }]
  }

  const lines = normalized.split('\n')
  const out: Block[] = []
  let i = 0

  while (i < lines.length) {
    const line = lines[i]!
    const trimmed = line.trim()

    if (!trimmed) {
      i++
      continue
    }

    // Fenced code block (``` or ~~~), allowing optional leading indentation
    const fenceMatch = /^(`{3,}|~{3,})\s*([a-zA-Z0-9_+#.-]*)\s*$/.exec(trimmed)
    if (fenceMatch) {
      const marker = fenceMatch[1]!
      const lang = fenceMatch[2] ?? ''
      const baseIndent = leadingSpaces(line)
      const codeLines: string[] = []
      i++
      while (i < lines.length) {
        if (lines[i]!.trim().startsWith(marker[0]!.repeat(marker.length))) {
          i++
          break
        }
        const raw = lines[i]!
        codeLines.push(baseIndent > 0 && raw.startsWith(' '.repeat(baseIndent)) ? raw.slice(baseIndent) : raw)
        i++
      }
      out.push({ type: 'code', lang, code: codeLines.join('\n') })
      continue
    }

    // Standalone image / video / audio line
    const media = standaloneMedia(line)
    if (media) {
      out.push(media)
      i++
      continue
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      out.push({ type: 'hr' })
      i++
      continue
    }

    // Heading
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(trimmed)
    if (headingMatch) {
      out.push({
        type: 'heading',
        level: headingMatch[1]!.length,
        tokens: parseInline(headingMatch[2]!),
      })
      i++
      continue
    }

    // GFM Table
    if (trimmed.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1]!)) {
      const headers = splitTableRow(line).map((cell) => parseInline(cell))
      const rows: InlineToken[][][] = []
      i += 2
      while (i < lines.length && lines[i]!.trim().includes('|')) {
        rows.push(splitTableRow(lines[i]!).map((cell) => parseInline(cell)))
        i++
      }
      out.push({ type: 'table', headers, rows })
      continue
    }

    // Blockquote
    if (trimmed.startsWith('>')) {
      const quoteLines: InlineToken[][] = []
      while (i < lines.length && lines[i]!.trim().startsWith('>')) {
        quoteLines.push(parseInline(lines[i]!.trim().replace(/^>\s?/, '')))
        i++
      }
      out.push({ type: 'blockquote', lines: quoteLines })
      continue
    }

    // Unordered or ordered list (supports nested indentation, blank lines between items, and continuation lines)
    const ulFirst = UL_RE.exec(line)
    const olFirst = OL_RE.exec(line)
    if (ulFirst || olFirst) {
      const ordered = Boolean(olFirst)
      const start = olFirst ? Number(olFirst[2]) || 1 : 1
      const items: ListItem[] = []
      const baseIndent = leadingSpaces(line)

      while (i < lines.length) {
        const cur = lines[i]!
        const curTrim = cur.trim()

        // Allow a single blank line if the next non-blank line continues the same list type
        if (!curTrim) {
          let look = i + 1
          while (look < lines.length && !lines[look]!.trim()) look++
          if (look < lines.length) {
            const nextLine = lines[look]!
            const nextMatches = ordered ? OL_RE.test(nextLine) || (UL_RE.test(nextLine) && leadingSpaces(nextLine) > baseIndent) : UL_RE.test(nextLine)
            if (nextMatches) {
              i = look
              continue
            }
          }
          break
        }

        const mUl = UL_RE.exec(cur)
        const mOl = OL_RE.exec(cur)

        if (ordered && mOl) {
          const indent = leadingSpaces(cur)
          const depth = Math.min(3, Math.max(0, Math.floor((indent - baseIndent) / 2)))
          items.push({ depth, number: Number(mOl[2]) || undefined, lines: [parseInline(mOl[3]!)] })
          i++
          continue
        }
        if (!ordered && mUl) {
          const indent = leadingSpaces(cur)
          const depth = Math.min(3, Math.max(0, Math.floor((indent - baseIndent) / 2)))
          items.push({ depth, lines: [parseInline(mUl[2]!)] })
          i++
          continue
        }
        // Sub-bullet nested inside an ordered list item
        if (ordered && mUl && leadingSpaces(cur) > baseIndent) {
          const indent = leadingSpaces(cur)
          const depth = Math.min(3, Math.max(1, Math.floor((indent - baseIndent) / 2)))
          items.push({ depth, lines: [parseInline(mUl[2]!)] })
          i++
          continue
        }

        // Indented continuation text belonging to the previous list item (stop on code fences)
        if (
          items.length > 0 &&
          leadingSpaces(cur) >= baseIndent + 2 &&
          !/^(`{3,}|~{3,})/.test(curTrim) &&
          standaloneMedia(cur) === null
        ) {
          items[items.length - 1]!.lines.push(parseInline(curTrim))
          i++
          continue
        }

        break
      }

      out.push({ type: 'list', ordered, start, items })
      continue
    }

    // Paragraph (group consecutive plain text lines)
    const paraLines: InlineToken[][] = []
    while (i < lines.length) {
      const cur = lines[i]!
      const curTrim = cur.trim()
      if (
        !curTrim ||
        /^(`{3,}|~{3,})/.test(curTrim) ||
        /^(#{1,4})\s+/.test(curTrim) ||
        /^(-{3,}|\*{3,}|_{3,})$/.test(curTrim) ||
        curTrim.startsWith('>') ||
        UL_RE.test(cur) ||
        OL_RE.test(cur) ||
        standaloneMedia(cur) !== null ||
        (curTrim.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1]!))
      ) {
        break
      }
      paraLines.push(parseInline(cur))
      i++
    }
    if (paraLines.length > 0) {
      out.push({ type: 'paragraph', lines: paraLines })
    }
  }

  return out
})

const KEYWORDS = new Set([
  'async', 'await', 'break', 'case', 'catch', 'class', 'const', 'continue', 'def', 'default',
  'defer', 'do', 'else', 'enum', 'export', 'extends', 'false', 'finally', 'for', 'from',
  'func', 'function', 'go', 'if', 'implements', 'import', 'in', 'interface', 'let', 'map',
  'new', 'nil', 'null', 'package', 'private', 'protected', 'public', 'range', 'readonly',
  'return', 'select', 'static', 'struct', 'switch', 'this', 'throw', 'true', 'try', 'type',
  'typeof', 'undefined', 'var', 'void', 'while', 'yield', 'SELECT', 'FROM', 'WHERE', 'INSERT',
  'UPDATE', 'DELETE', 'JOIN', 'ORDER', 'GROUP', 'BY', 'LIMIT', 'AS', 'AND', 'OR', 'NOT',
])

function highlightYaml(code: string): CodeSpan[] {
  const spans: CodeSpan[] = []
  const lines = code.split('\n')
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!
    if (i > 0) spans.push({ kind: 'plain', text: '\n' })

    // Full-line comment
    if (/^\s*#/.test(line)) {
      spans.push({ kind: 'comment', text: line })
      continue
    }

    // YAML key: value (with optional leading "- ")
    const kv = /^(\s*(?:-\s+)?)([a-zA-Z_][a-zA-Z0-9_-]*)(:)([\s\S]*)$/.exec(line)
    if (kv) {
      if (kv[1]) spans.push({ kind: 'plain', text: kv[1] })
      spans.push({ kind: 'key', text: kv[2]! })
      spans.push({ kind: 'plain', text: kv[3]! })
      const val = kv[4] ?? ''
      if (val) {
        if (/^\s*[|>][-+]?\s*$/.test(val)) {
          spans.push({ kind: 'keyword', text: val })
        } else if (/^\s*\d+(?:\.\d+)?[a-zA-Z]*\s*$/.test(val)) {
          spans.push({ kind: 'number', text: val })
        } else if (/^\s*(true|false|null)\s*$/i.test(val)) {
          spans.push({ kind: 'keyword', text: val })
        } else if (/^\s*["']/.test(val)) {
          spans.push({ kind: 'string', text: val })
        } else {
          spans.push({ kind: 'plain', text: val })
        }
      }
      continue
    }

    // Highlight {{ template.vars }} inside prompt blocks
    const varRe = /(\{\{[^{}]+\}\})/g
    let last = 0
    let m: RegExpExecArray | null
    while ((m = varRe.exec(line)) !== null) {
      if (m.index > last) spans.push({ kind: 'plain', text: line.slice(last, m.index) })
      spans.push({ kind: 'var', text: m[1]! })
      last = varRe.lastIndex
    }
    if (last < line.length) {
      spans.push({ kind: 'plain', text: line.slice(last) })
    }
  }
  return spans
}

function highlightCode(code: string, lang = ''): CodeSpan[] {
  const lower = lang.toLowerCase()
  if (lower === 'yaml' || lower === 'yml') {
    return highlightYaml(code)
  }
  const spans: CodeSpan[] = []
  const tokenRe =
    /(\/\/[^\n]*|#[^\n]*|\/\*[\s\S]*?\*\/)|("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)|(\b\d+(?:\.\d+)?\b)|(\b[A-Za-z_][A-Za-z0-9_]*\b)/g
  let last = 0
  let match: RegExpExecArray | null

  while ((match = tokenRe.exec(code)) !== null) {
    if (match.index > last) {
      spans.push({ kind: 'plain', text: code.slice(last, match.index) })
    }
    if (match[1]) {
      spans.push({ kind: 'comment', text: match[1] })
    } else if (match[2]) {
      spans.push({ kind: 'string', text: match[2] })
    } else if (match[3]) {
      spans.push({ kind: 'number', text: match[3] })
    } else if (match[4]) {
      spans.push({
        kind: KEYWORDS.has(match[4]) ? 'keyword' : 'plain',
        text: match[4],
      })
    }
    last = tokenRe.lastIndex
  }
  if (last < code.length) {
    spans.push({ kind: 'plain', text: code.slice(last) })
  }
  return spans
}

async function copyCode(index: number, code: string) {
  try {
    await navigator.clipboard.writeText(code)
    copiedBlock.value = index
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => (copiedBlock.value = null), 1500)
  } catch {
    // Ignore clipboard errors.
  }
}

function markBroken(key: string) {
  brokenMedia.value[key] = true
}

onBeforeUnmount(() => clearTimeout(copyTimer))
</script>

<template>
  <div class="rich-msg">
    <template v-for="(block, idx) in blocks" :key="idx">
      <!-- Fenced code block -->
      <div v-if="block.type === 'code'" class="code-card" data-testid="rich-code-block">
        <div class="code-header">
          <div class="code-header-left">
            <span class="code-lang">{{ block.lang || 'code' }}</span>
            <span v-if="workflowMeta(block.lang, block.code)" class="workflow-meta-pill">
              {{ workflowMeta(block.lang, block.code)!.id }} · {{ workflowMeta(block.lang, block.code)!.stepCount }} steps
            </span>
          </div>
          <button
            type="button"
            class="code-copy-btn"
            :title="copiedBlock === idx ? 'Copied' : 'Copy code'"
            @click="copyCode(idx, block.code)"
          >
            <svg v-if="copiedBlock === idx" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M5 12.5l4.5 4.5L19 7.5" />
            </svg>
            <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <rect x="8" y="8" width="12" height="12" rx="2.5" />
              <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
            </svg>
            <span>{{ copiedBlock === idx ? 'Copied' : 'Copy' }}</span>
          </button>
        </div>
        <pre class="code-pre"><code><span v-for="(span, sIdx) in highlightCode(block.code, block.lang)" :key="sIdx" :class="`tok-${span.kind}`">{{ span.text }}</span></code></pre>
      </div>

      <!-- Image block -->
      <figure v-else-if="block.type === 'image'" class="media-card" data-testid="rich-image-block">
        <template v-if="!brokenMedia[`img-${idx}`]">
          <button
            type="button"
            class="img-zoom-trigger"
            title="Click to zoom"
            @click="lightbox = { src: block.src, alt: block.alt }"
          >
            <img :src="block.src" :alt="block.alt || 'Image'" loading="lazy" @error="markBroken(`img-${idx}`)" />
          </button>
          <figcaption class="media-caption">
            <span class="truncate">{{ block.alt || 'Image' }}</span>
            <a :href="block.src" target="_blank" rel="noopener noreferrer">Open ↗</a>
          </figcaption>
        </template>
        <div v-else class="media-fallback">
          <span>Could not load image:</span>
          <a :href="block.src" target="_blank" rel="noopener noreferrer">{{ block.alt || block.src }}</a>
        </div>
      </figure>

      <!-- Video block -->
      <figure v-else-if="block.type === 'video'" class="media-card" data-testid="rich-video-block">
        <template v-if="!brokenMedia[`vid-${idx}`]">
          <video
            :src="block.src"
            controls
            playsinline
            preload="metadata"
            class="video-player"
            @error="markBroken(`vid-${idx}`)"
          ></video>
          <figcaption class="media-caption">
            <span class="truncate">{{ block.label || 'Video' }}</span>
            <a :href="block.src" target="_blank" rel="noopener noreferrer">Open ↗</a>
          </figcaption>
        </template>
        <div v-else class="media-fallback">
          <span>Could not load video:</span>
          <a :href="block.src" target="_blank" rel="noopener noreferrer">{{ block.label || block.src }}</a>
        </div>
      </figure>

      <!-- Audio block -->
      <figure v-else-if="block.type === 'audio'" class="media-card audio-card" data-testid="rich-audio-block">
        <audio :src="block.src" controls preload="metadata" class="audio-player"></audio>
        <figcaption class="media-caption">
          <span class="truncate">{{ block.label || 'Audio' }}</span>
          <a :href="block.src" target="_blank" rel="noopener noreferrer">Open ↗</a>
        </figcaption>
      </figure>

      <!-- Heading -->
      <component :is="`h${Math.min(block.level + 1, 6)}`" v-else-if="block.type === 'heading'" :class="['rich-heading', `lvl-${block.level}`]">
        <template v-for="(tok, tIdx) in block.tokens" :key="tIdx">
          <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
          <strong v-else-if="tok.kind === 'bold'">
            <template v-for="(c, cIdx) in tok.children" :key="cIdx">
              <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
              <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
              <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
            </template>
          </strong>
          <em v-else-if="tok.kind === 'italic'">
            <template v-for="(c, cIdx) in tok.children" :key="cIdx">
              <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
              <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
            </template>
          </em>
          <del v-else-if="tok.kind === 'strike'">
            <template v-for="(c, cIdx) in tok.children" :key="cIdx">
              <template v-if="c.kind === 'text'">{{ c.text }}</template>
            </template>
          </del>
          <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
          <template v-else-if="tok.kind === 'text'">{{ tok.text }}</template>
        </template>
      </component>

      <!-- Horizontal rule -->
      <hr v-else-if="block.type === 'hr'" class="rich-hr" />

      <!-- Blockquote -->
      <blockquote v-else-if="block.type === 'blockquote'" class="rich-quote">
        <p v-for="(qLine, qIdx) in block.lines" :key="qIdx">
          <template v-for="(tok, tIdx) in qLine" :key="tIdx">
            <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
            <strong v-else-if="tok.kind === 'bold'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
                <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </strong>
            <em v-else-if="tok.kind === 'italic'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </em>
            <del v-else-if="tok.kind === 'strike'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <template v-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </del>
            <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
            <template v-else-if="tok.kind === 'text'">{{ tok.text }}</template>
          </template>
        </p>
      </blockquote>

      <!-- List (custom clean markers, nested depth, preserved numbering) -->
      <div v-else-if="block.type === 'list'" :class="['rich-list', block.ordered ? 'ordered' : 'unordered']" role="list">
        <div
          v-for="(item, itemIdx) in block.items"
          :key="itemIdx"
          :class="['rich-list-item', `depth-${item.depth}`]"
          role="listitem"
        >
          <span v-if="block.ordered && item.number !== undefined" class="list-marker num">{{ item.number }}.</span>
          <span v-else class="list-marker bullet" aria-hidden="true"></span>
          <div class="list-body">
            <template v-for="(lLine, lIdx) in item.lines" :key="lIdx">
              <br v-if="lIdx > 0" />
              <template v-for="(tok, tIdx) in lLine" :key="tIdx">
                <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
                <strong v-else-if="tok.kind === 'bold'">
                  <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                    <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                    <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
                    <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
                  </template>
                </strong>
                <em v-else-if="tok.kind === 'italic'">
                  <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                    <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                    <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
                    <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
                  </template>
                </em>
                <del v-else-if="tok.kind === 'strike'">
                  <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                    <template v-if="c.kind === 'text'">{{ c.text }}</template>
                  </template>
                </del>
                <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
                <img v-else-if="tok.kind === 'image'" :src="tok.src" :alt="tok.alt" class="inline-img" loading="lazy" @click="lightbox = { src: tok.src, alt: tok.alt }" />
                <template v-else>{{ tok.text }}</template>
              </template>
            </template>
          </div>
        </div>
      </div>

      <!-- Table -->
      <div v-else-if="block.type === 'table'" class="table-wrap">
        <table class="rich-table">
          <thead>
            <tr>
              <th v-for="(cell, cIdx) in block.headers" :key="cIdx">
                <template v-for="(tok, tIdx) in cell" :key="tIdx">
                  <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
                  <strong v-else-if="tok.kind === 'bold'">
                    <template v-for="(c, ci) in tok.children" :key="ci">
                      <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                      <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
                    </template>
                  </strong>
                  <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
                  <template v-else-if="tok.kind === 'text'">{{ tok.text }}</template>
                </template>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, rIdx) in block.rows" :key="rIdx">
              <td v-for="(cell, cIdx) in row" :key="cIdx">
                <template v-for="(tok, tIdx) in cell" :key="tIdx">
                  <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
                  <strong v-else-if="tok.kind === 'bold'">
                    <template v-for="(c, ci) in tok.children" :key="ci">
                      <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                      <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
                    </template>
                  </strong>
                  <em v-else-if="tok.kind === 'italic'">
                    <template v-for="(c, ci) in tok.children" :key="ci">
                      <template v-if="c.kind === 'text'">{{ c.text }}</template>
                    </template>
                  </em>
                  <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
                  <template v-else-if="tok.kind === 'text'">{{ tok.text }}</template>
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Paragraph -->
      <p v-else class="rich-p">
        <template v-for="(pLine, lIdx) in block.lines" :key="lIdx">
          <br v-if="lIdx > 0" />
          <template v-for="(tok, tIdx) in pLine" :key="tIdx">
            <code v-if="tok.kind === 'code'" class="inline-code">{{ tok.text }}</code>
            <strong v-else-if="tok.kind === 'bold'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
                <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </strong>
            <em v-else-if="tok.kind === 'italic'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <code v-if="c.kind === 'code'" class="inline-code">{{ c.text }}</code>
                <a v-else-if="c.kind === 'link'" :href="c.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ c.label }}</a>
                <template v-else-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </em>
            <del v-else-if="tok.kind === 'strike'">
              <template v-for="(c, cIdx) in tok.children" :key="cIdx">
                <template v-if="c.kind === 'text'">{{ c.text }}</template>
              </template>
            </del>
            <a v-else-if="tok.kind === 'link'" :href="tok.href" target="_blank" rel="noopener noreferrer" class="rich-link">{{ tok.label }}</a>
            <img v-else-if="tok.kind === 'image'" :src="tok.src" :alt="tok.alt" class="inline-img" loading="lazy" @click="lightbox = { src: tok.src, alt: tok.alt }" />
            <template v-else>{{ tok.text }}</template>
          </template>
        </template>
      </p>
    </template>

    <!-- Image Lightbox -->
    <Teleport to="body">
      <div v-if="lightbox" class="lightbox" role="dialog" aria-modal="true" :aria-label="lightbox.alt || 'Image preview'" @click.self="lightbox = null">
        <div class="lightbox-inner">
          <button type="button" class="lightbox-close" aria-label="Close preview" @click="lightbox = null">✕</button>
          <img :src="lightbox.src" :alt="lightbox.alt || 'Image'" />
          <div v-if="lightbox.alt" class="lightbox-caption">{{ lightbox.alt }}</div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.rich-msg {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  color: var(--app-text);
  line-height: 1.65;
  overflow-wrap: anywhere;
}

.rich-p {
  margin: 0;
  color: inherit;
}

.rich-heading {
  margin: 0.45rem 0 0;
  font-weight: 600;
  color: var(--app-text);
  letter-spacing: -0.01em;
  line-height: 1.35;
}
.rich-heading:first-child {
  margin-top: 0;
}
.rich-heading.lvl-1 {
  font-size: 1.25rem;
}
.rich-heading.lvl-2 {
  font-size: 1.1rem;
}
.rich-heading.lvl-3 {
  font-size: 1rem;
}
.rich-heading.lvl-4 {
  font-size: 0.94rem;
}

.rich-hr {
  margin: 0.35rem 0;
  border: 0;
  border-top: 1px solid var(--app-border);
}

.rich-quote {
  margin: 0;
  padding: 0.5rem 0.9rem;
  border-left: 3px solid var(--app-accent);
  border-radius: 0 0.45rem 0.45rem 0;
  background: var(--app-sidebar-bg);
  color: var(--app-muted);
}
.rich-quote p {
  margin: 0;
  color: inherit;
}
.rich-quote p + p {
  margin-top: 0.3rem;
}

/* Clean custom lists (avoids PicoCSS square bullets & uneven margins) */
.rich-list {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  margin: 0;
  padding: 0;
}
.rich-list-item {
  display: flex;
  align-items: flex-start;
  gap: 0.6rem;
  margin: 0;
}
.rich-list-item.depth-1 {
  padding-left: 1.35rem;
}
.rich-list-item.depth-2 {
  padding-left: 2.7rem;
}
.rich-list-item.depth-3 {
  padding-left: 4.05rem;
}
.list-marker.num {
  flex: none;
  min-width: 1.4rem;
  color: var(--app-muted);
  font-size: 0.875rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.65;
}
.list-marker.bullet {
  flex: none;
  width: 0.38rem;
  height: 0.38rem;
  margin-top: 0.66rem;
  border-radius: 50%;
  background: var(--app-muted);
}
.rich-list-item.depth-1 .list-marker.bullet,
.rich-list-item.depth-2 .list-marker.bullet {
  background: transparent;
  border: 1.5px solid var(--app-muted);
}
.list-body {
  flex: 1;
  min-width: 0;
}

.inline-code {
  display: inline;
  padding: 0.1rem 0.4rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.84em;
  font-weight: 500;
}

.rich-link {
  color: var(--app-accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.rich-link:hover {
  opacity: 0.85;
}

/* Code Card */
.code-card {
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-code-bg);
  overflow: hidden;
}
.code-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.42rem 0.75rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
  font-size: 0.74rem;
}
.code-header-left {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}
.code-lang {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--app-muted);
  text-transform: lowercase;
}
.workflow-meta-pill {
  padding: 0.08rem 0.48rem;
  border-radius: 999px;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.7rem;
  font-weight: 500;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.code-copy-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  width: auto;
  margin: 0;
  padding: 0.18rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.35rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.code-copy-btn:hover {
  color: var(--app-text);
  background: var(--app-surface);
}
.code-copy-btn svg {
  width: 0.8rem;
  height: 0.8rem;
}
.code-pre {
  margin: 0;
  padding: 0.85rem 1rem;
  background: transparent;
  overflow-x: auto;
  white-space: pre;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.83rem;
  line-height: 1.55;
}
.code-pre code {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--app-text);
}
.tok-comment {
  color: var(--app-muted);
  font-style: italic;
}
.tok-string {
  color: var(--app-success);
}
.tok-keyword {
  color: var(--app-accent);
  font-weight: 500;
}
.tok-key {
  color: var(--app-info);
  font-weight: 500;
}
.tok-var {
  color: var(--app-warning);
  background: var(--app-warning-bg);
  padding: 0 0.25rem;
  border-radius: 0.25rem;
}
.tok-number {
  color: var(--app-warning);
}

/* Media Cards (Images, Video, Audio) */
.media-card {
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  overflow: hidden;
  max-width: 100%;
}
.img-zoom-trigger {
  display: block;
  width: 100%;
  margin: 0;
  padding: 0;
  border: 0;
  background: var(--app-code-bg);
  cursor: zoom-in;
  box-shadow: none;
}
.img-zoom-trigger img {
  display: block;
  max-width: 100%;
  max-height: 26rem;
  margin: 0 auto;
  object-fit: contain;
}
.inline-img {
  display: inline-block;
  max-width: 100%;
  max-height: 16rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  vertical-align: middle;
  cursor: zoom-in;
}
.video-player {
  display: block;
  width: 100%;
  max-height: 26rem;
  background: #000;
}
.audio-card {
  padding: 0.75rem 0.9rem 0;
}
.audio-player {
  width: 100%;
  margin-bottom: 0.5rem;
}
.media-caption {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.45rem 0.75rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  font-size: 0.75rem;
  color: var(--app-muted);
}
.media-caption a {
  flex: none;
  color: var(--app-accent);
  text-decoration: none;
}
.media-caption a:hover {
  text-decoration: underline;
}
.media-fallback {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  padding: 0.65rem 0.85rem;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.media-fallback a {
  color: var(--app-accent);
}
.truncate {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

/* Tables */
.table-wrap {
  overflow-x: auto;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
}
.rich-table {
  margin: 0;
  font-size: 0.84rem;
}
.rich-table th,
.rich-table td {
  padding: 0.5rem 0.75rem;
  border-color: var(--app-border);
}
.rich-table th {
  background: var(--app-sidebar-bg);
  font-weight: 600;
}

/* Lightbox */
.lightbox {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1.5rem;
  background: rgba(0, 0, 0, 0.78);
  backdrop-filter: blur(4px);
}
.lightbox-inner {
  position: relative;
  max-width: min(92vw, 72rem);
  max-height: 90vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 0.6rem;
}
.lightbox-inner img {
  max-width: 100%;
  max-height: 82vh;
  border-radius: 0.625rem;
  box-shadow: 0 12px 48px rgba(0, 0, 0, 0.6);
}
.lightbox-close {
  position: absolute;
  top: -0.75rem;
  right: -0.75rem;
  width: 2rem;
  height: 2rem;
  padding: 0;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 50%;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.85rem;
  cursor: pointer;
  box-shadow: var(--app-shadow);
}
.lightbox-caption {
  font-size: 0.82rem;
  color: #e5e7eb;
}
</style>
