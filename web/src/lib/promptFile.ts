// Utilities for attaching local text/code/markdown files as prompts or run briefs.

/** Matches Go's entity.MaxPromptBytes (1 MiB). */
export const MAX_PROMPT_FILE_BYTES = 1024 * 1024

/** Common plain-text, Markdown, config, and source file extensions for the file picker. */
export const PROMPT_FILE_ACCEPT =
  '.md,.markdown,.txt,.yaml,.yml,.json,.toml,.xml,.csv,.log,.sql,.sh,.go,.ts,.tsx,.js,.jsx,.vue,.py,.rs,.java,.rb,.html,.css,.diff,.patch,.prompt,text/*'

export interface AttachedPromptFile {
  id: string
  name: string
  size: number
  content: string
}

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function utf8ByteLength(text: string): number {
  return new TextEncoder().encode(text).length
}

function looksBinary(bytes: Uint8Array): boolean {
  const sampleLength = Math.min(bytes.length, 8192)
  for (let i = 0; i < sampleLength; i++) {
    if (bytes[i] === 0) return true
  }
  return false
}

/** Reads a File as UTF-8 text and validates that it is non-empty, non-binary, and within 1 MiB. */
export async function readPromptFile(file: File): Promise<AttachedPromptFile> {
  if (file.size === 0) {
    throw new Error(`"${file.name}" is empty.`)
  }
  if (file.size > MAX_PROMPT_FILE_BYTES) {
    throw new Error(`"${file.name}" exceeds the 1 MiB prompt limit (${formatFileSize(file.size)}).`)
  }
  const buffer = await file.arrayBuffer()
  const bytes = new Uint8Array(buffer)
  if (looksBinary(bytes)) {
    throw new Error(`"${file.name}" looks like a binary file. Attach a text, Markdown, or code file.`)
  }
  const content = new TextDecoder('utf-8', { fatal: false }).decode(bytes)
  if (!content.trim()) {
    throw new Error(`"${file.name}" contains only whitespace.`)
  }
  return {
    id: `${file.name}-${file.size}-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
    name: file.name,
    size: file.size,
    content,
  }
}

/**
 * Combines typed instructions and attached files into a single prompt string.
 * When a single file is attached with no typed text, its content is sent directly
 * as the prompt without extra wrapper headers.
 */
export function composePromptWithFiles(typedText: string, files: AttachedPromptFile[]): string {
  const trimmed = typedText.trim()
  if (files.length === 0) return typedText
  if (trimmed === '' && files.length === 1) {
    return files[0]!.content
  }
  const parts: string[] = []
  if (trimmed !== '') {
    parts.push(typedText.trimEnd())
  }
  for (const file of files) {
    parts.push(`--- File: ${file.name} ---\n${file.content.trimEnd()}`)
  }
  const combined = parts.join('\n\n')
  if (utf8ByteLength(combined) > MAX_PROMPT_FILE_BYTES) {
    throw new Error('Combined prompt and attached files exceed the 1 MiB limit.')
  }
  return combined
}
