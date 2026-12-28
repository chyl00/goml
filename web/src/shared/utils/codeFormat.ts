import { baseName } from './fileTree'

export type CodeLanguageId =
  | 'python' | 'javascript' | 'typescript' | 'json' | 'yaml' | 'markdown'
  | 'html' | 'css' | 'sql' | 'shell' | 'text'

export interface FormatResult {
  content: string
  changed: boolean
  error?: string
}

export function detectLanguage(path: string): CodeLanguageId {
  const name = baseName(path).toLowerCase()
  const ext = name.includes('.') ? name.slice(name.lastIndexOf('.') + 1) : ''
  if (name === 'dockerfile') return 'shell'
  if (name === 'makefile') return 'shell'
  switch (ext) {
    case 'py': case 'pyi': return 'python'
    case 'js': case 'jsx': case 'mjs': case 'cjs': return 'javascript'
    case 'ts': case 'tsx': return 'typescript'
    case 'json': case 'jsonc': return 'json'
    case 'yml': case 'yaml': return 'yaml'
    case 'md': case 'markdown': return 'markdown'
    case 'html': case 'htm': case 'vue': return 'html'
    case 'css': case 'scss': case 'less': return 'css'
    case 'sql': return 'sql'
    case 'sh': case 'bash': case 'zsh': return 'shell'
    default: return 'text'
  }
}

export function languageLabel(lang: CodeLanguageId): string {
  const map: Record<CodeLanguageId, string> = {
    python: 'Python', javascript: 'JavaScript', typescript: 'TypeScript', json: 'JSON',
    yaml: 'YAML', markdown: 'Markdown', html: 'HTML', css: 'CSS', sql: 'SQL',
    shell: 'Shell', text: 'Plain Text',
  }
  return map[lang] ?? 'Plain Text'
}

function normalizeCommon(content: string, opts: { tabSize: number; maxBlankLines: number }): string {
  const lines = content.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n')
  const out: string[] = []
  let blankCount = 0
  for (const raw of lines) {
    let line = raw.replace(/[ \t]+$/g, '')
    // 仅把行首 tab 转空格，避免破坏字符串字面量中的 \t
    const leading = /^[ \t]*/.exec(line)?.[0] ?? ''
    if (leading.includes('\t')) {
      const expanded = leading.replace(/\t/g, ' '.repeat(opts.tabSize))
      line = expanded + line.slice(leading.length)
    }
    if (line === '') {
      blankCount++
      if (blankCount > opts.maxBlankLines) continue
    } else {
      blankCount = 0
    }
    out.push(line)
  }
  while (out.length > 0 && out[out.length - 1] === '') out.pop()
  return out.length === 0 ? '' : `${out.join('\n')}\n`
}

/**
 * formatSource 对代码做安全格式化：
 * - JSON：解析后按 2 空格美化（语法错误返回 error，不破坏原文件）
 * - Python/YAML/Shell：tab 转空格、去尾随空白、压缩多余空行、保证末尾换行
 * - 其他语言：统一换行符、去尾随空白、压缩多余空行、保证末尾换行
 */
export function formatSource(path: string, content: string): FormatResult {
  const lang = detectLanguage(path)
  const original = content
  if (content.trim() === '') {
    return { content: '', changed: content !== '' }
  }
  if (lang === 'json') {
    try {
      const parsed = JSON.parse(content)
      const formatted = `${JSON.stringify(parsed, null, 2)}\n`
      return { content: formatted, changed: formatted !== original }
    } catch (e) {
      return { content, changed: false, error: `JSON 语法错误：${e instanceof Error ? e.message : String(e)}` }
    }
  }
  const tabSize = lang === 'python' ? 4 : lang === 'yaml' ? 2 : 2
  const maxBlankLines = lang === 'markdown' ? 2 : 1
  const formatted = normalizeCommon(content, { tabSize, maxBlankLines })
  return { content: formatted, changed: formatted !== original }
}