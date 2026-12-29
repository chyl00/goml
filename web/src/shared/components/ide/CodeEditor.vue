<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState, Prec, type Extension } from '@codemirror/state'
import { keymap } from '@codemirror/view'
import { indentWithTab } from '@codemirror/commands'
import { openSearchPanel } from '@codemirror/search'
import { autocompletion, type Completion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete'
import { indentUnit, StreamLanguage } from '@codemirror/language'
import { lintGutter, linter, type Diagnostic } from '@codemirror/lint'
import { python } from '@codemirror/lang-python'
import { javascript } from '@codemirror/lang-javascript'
import { json } from '@codemirror/lang-json'
import { html } from '@codemirror/lang-html'
import { css } from '@codemirror/lang-css'
import { markdown } from '@codemirror/lang-markdown'
import { yaml } from '@codemirror/lang-yaml'
import { sql } from '@codemirror/lang-sql'
import { apiPost } from '@/shared/api/endpoints'
import { detectLanguage, formatSource, type CodeLanguageId, type FormatResult } from '@/shared/utils/codeFormat'

interface CursorInfo {
  line: number
  column: number
  selected: number
  selectionText?: string
  selectionStartLine?: number
  selectionEndLine?: number
}

const props = withDefaults(defineProps<{
  modelValue: string
  path?: string
  readOnly?: boolean
}>(), {
  path: '',
  readOnly: false,
})

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'save'): void
  (e: 'cursor', info: CursorInfo): void
  (e: 'format'): void
}>()

const host = ref<HTMLDivElement | null>(null)
let view: EditorView | null = null
let applyingExternal = false

const languageCompartment = new Compartment()
const readOnlyCompartment = new Compartment()

// 轻量 Shell tokenizer（高亮注释/字符串/变量/关键字）
const shellLanguage = StreamLanguage.define({
  token(stream) {
    if (stream.match(/^#.*/)) return 'comment'
    if (stream.match(/^"(?:[^"\\]|\\.)*"?|^'(?:[^'\\]|\\.)*'?/)) return 'string'
    if (stream.match(/^\$[A-Za-z_]\w*/)) return 'variableName'
    if (stream.match(/^(?:if|then|else|elif|fi|for|while|do|done|case|esac|function|export|echo|cd|set|local|return|source)\b/)) return 'keyword'
    if (stream.match(/^\d+(?:\.\d+)?/)) return 'number'
    stream.next()
    return null
  },
})

function languageExtension(path: string): Extension {
  const lang: CodeLanguageId = detectLanguage(path)
  switch (lang) {
    case 'python': return python()
    case 'javascript': return javascript()
    case 'typescript': return javascript({ typescript: true, jsx: path.endsWith('.tsx') })
    case 'json': return json()
    case 'html': return html()
    case 'css': return css()
    case 'markdown': return markdown()
    case 'yaml': return yaml()
    case 'sql': return sql()
    case 'shell': return shellLanguage
    default: return []
  }
}

const SNIPPETS: Record<string, Array<{ label: string; detail: string; apply: string }>> = {
  python: [
    { label: 'import torch', detail: 'PyTorch 导入', apply: 'import torch\nimport torch.nn as nn\n' },
    { label: 'def', detail: '函数定义', apply: 'def function_name(args):\n    pass\n' },
    { label: 'class', detail: '类定义', apply: 'class ClassName:\n    def __init__(self):\n        pass\n' },
    { label: '__main__', detail: '主入口', apply: 'if __name__ == "__main__":\n    main()\n' },
    { label: 'for range', detail: '循环', apply: 'for i in range(n):\n    pass\n' },
    { label: 'try except', detail: '异常处理', apply: 'try:\n    pass\nexcept Exception as exc:\n    print(exc)\n' },
    { label: 'with open', detail: '文件读取', apply: 'with open(path, "r", encoding="utf-8") as f:\n    content = f.read()\n' },
  ],
  javascript: [
    { label: 'function', detail: '函数', apply: 'function name(args) {\n  // 在此实现\n}\n' },
    { label: 'async function', detail: '异步函数', apply: 'async function name(args) {\n  // 在此实现\n}\n' },
    { label: 'const', detail: '常量声明', apply: 'const value = null\n' },
    { label: 'console.log', detail: '打印', apply: 'console.log()\n' },
    { label: 'try catch', detail: '异常处理', apply: 'try {\n  // 在此实现\n} catch (err) {\n  console.error(err)\n}\n' },
  ],
  typescript: [
    { label: 'interface', detail: '接口', apply: 'export interface Name {\n  id: string\n}\n' },
    { label: 'type', detail: '类型别名', apply: 'export type Name = {\n  id: string\n}\n' },
    { label: 'async function', detail: '异步函数', apply: 'async function name(args: unknown): Promise<void> {\n  // 在此实现\n}\n' },
  ],
  json: [
    { label: 'object', detail: 'JSON 对象', apply: '{\n  "key": "value"\n}\n' },
    { label: 'array', detail: 'JSON 数组', apply: '[\n  "item"\n]\n' },
  ],
  markdown: [
    { label: 'heading', detail: '标题', apply: '## 标题\n\n' },
    { label: 'code block', detail: '代码块', apply: '```python\n\n```\n' },
    { label: 'table', detail: '表格', apply: '| 列1 | 列2 |\n|---|---|\n| 值 | 值 |\n' },
  ],
  html: [
    { label: 'html5', detail: 'HTML5 骨架', apply: '<!doctype html>\n<html lang="zh-CN">\n<head>\n  <meta charset="UTF-8" />\n  <title>Document</title>\n</head>\n<body>\n\n</body>\n</html>\n' },
    { label: 'script', detail: '脚本标签', apply: '<script>\n\n<' + '/script>\n' },
  ],
  css: [
    { label: 'flex center', detail: '居中布局', apply: 'display: flex;\nalign-items: center;\njustify-content: center;\n' },
    { label: 'media', detail: '媒体查询', apply: '@media (max-width: 768px) {\n  \n}\n' },
  ],
}

function snippetType(lang: CodeLanguageId): string {
  return lang === 'json' ? 'value' : lang === 'markdown' ? 'text' : 'keyword'
}

function completionSource(context: CompletionContext): CompletionResult | null {
  const lang = detectLanguage(props.path || '')
  const snippets = SNIPPETS[lang] ?? []
  const match = context.matchBefore(/[\w$.-]+/)
  const explicit = context.explicit
  if (!match && !explicit) return null
  const word = match?.text ?? ''
  if (!word && !explicit && context.matchBefore(/[\w$.-]*/) === null) return null

  const options: Completion[] = []
  const prefix = word.toLowerCase()
  for (const s of snippets) {
    if (!prefix || s.label.toLowerCase().includes(prefix)) {
      options.push({ label: s.label, detail: s.detail, type: snippetType(lang), apply: s.apply, boost: 2 })
    }
  }
  // 文档内局部词补全
  const docText = context.state.doc.toString()
  const seen = new Set<string>()
  const wordRe = /[A-Za-z_$][A-Za-z0-9_$]{2,}/g
  let m: RegExpExecArray | null
  while ((m = wordRe.exec(docText)) !== null) {
    const token = m[0]
    if (token === word || seen.has(token)) continue
    if (prefix && !token.toLowerCase().startsWith(prefix)) continue
    seen.add(token)
    options.push({ label: token, type: 'text', boost: -1 })
    if (seen.size >= 120) break
  }
  if (options.length === 0 && !explicit) return null
  return {
    from: match ? match.from : context.pos,
    options: options.slice(0, 80),
    validFor: /^[\w$.-]*$/,
  }
}

function normalizeAICompletion(text: string): string {
  let out = (text || '').replace(/\r\n/g, '\n').trim()
  if (!out) return ''
  const fenced = /^```[\w-]*\n([\s\S]*?)\n```$/.exec(out)
  if (fenced) out = fenced[1]
  out = out.replace(/^\n+/, '')
  return out.slice(0, 4000)
}

async function requestAICompletion(context: CompletionContext): Promise<CompletionResult | null> {
  const doc = context.state.doc.toString()
  const before = doc.slice(0, context.pos)
  if (!before.trim()) return null
  const line = context.state.doc.lineAt(context.pos)
  const lang = detectLanguage(props.path || '')
  const tail = before.slice(-12000)
  try {
    const resp = await apiPost.aiAssist({
      action: 'complete',
      code: tail,
      language: lang === 'text' ? undefined : lang,
      context: `当前文件：${props.path || '未命名'}。光标位于第 ${line.number} 行第 ${context.pos - line.from + 1} 列，请只返回光标处应继续输入的代码片段，不要重复已有代码，也不要使用 Markdown 代码块。`,
      fileName: props.path ? props.path.slice(0, 256) : undefined,
      temperature: 0.1,
      maxTokens: 384,
    })
    const suggestion = normalizeAICompletion(resp.suggestion || '')
    if (!suggestion) return null
    const firstLine = suggestion.split('\n')[0].trim() || suggestion
    return {
      from: context.pos,
      filter: false,
      options: [{
        label: firstLine.slice(0, 48),
        displayLabel: `AI 补全：${firstLine.slice(0, 64)}`,
        detail: suggestion.includes('\n') ? `${suggestion.split('\n').length} 行 · 回车采纳` : '回车采纳',
        type: 'text',
        apply: suggestion,
        boost: 9,
      }],
    }
  } catch {
    return null
  }
}

function aiCompletionSource(context: CompletionContext): CompletionResult | null | Promise<CompletionResult | null> {
  if (!context.explicit || props.readOnly) return null
  return requestAICompletion(context)
}

function jsonLinter(viewRef: EditorView): Diagnostic[] {
  if (detectLanguage(props.path || '') !== 'json') return []
  const text = viewRef.state.doc.toString()
  if (text.trim() === '') return []
  try {
    JSON.parse(text)
    return []
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e)
    const posMatch = /position (\d+)/i.exec(msg)
    let pos = posMatch ? Number(posMatch[1]) : 0
    pos = Math.max(0, Math.min(pos, viewRef.state.doc.length))
    const line = viewRef.state.doc.lineAt(pos)
    const from = Math.min(pos, line.to)
    return [{ from, to: Math.min(from + 1, line.to), severity: 'error', message: `JSON 语法错误：${msg}` }]
  }
}

const editorTheme = EditorView.theme({
  '&': {
    height: '100%',
    fontSize: 'var(--font-size-13-5)',
    backgroundColor: 'var(--mcp-white)',
    color: 'var(--mcp-text-dark)',
  },
  '.cm-scroller': {
    fontFamily: "'JetBrains Mono', 'Fira Code', 'SFMono-Regular', Consolas, 'Liberation Mono', monospace",
    lineHeight: '1.65',
    overflow: 'auto',
  },
  '.cm-content': { padding: 'var(--space-2) 0', caretColor: 'var(--mcp-primary)' },
  '.cm-gutters': {
    backgroundColor: 'var(--mcp-surface-muted)',
    color: 'var(--mcp-border-focus)',
    borderRight: '1px solid var(--mcp-border)',
    minWidth: '48px',
  },
  '.cm-activeLineGutter': { backgroundColor: 'var(--mcp-primary-soft)', color: 'var(--mcp-primary-hover)' },
  '.cm-activeLine': { backgroundColor: 'var(--mcp-primary-alpha-05)' },
  '&.cm-focused .cm-selectionBackground, .cm-selectionBackground': { backgroundColor: 'var(--mcp-primary-alpha-18)' },
  '.cm-matchingBracket': { backgroundColor: 'var(--mcp-success-alpha-22)', outline: '1px solid var(--mcp-success-alpha-50)' },
  '.cm-tooltip': {
    border: '1px solid var(--mcp-border)',
    borderRadius: '8px',
    boxShadow: '0 8px 24px var(--mcp-shadow-lg)',
    overflow: 'hidden',
  },
  '.cm-tooltip-autocomplete ul li[aria-selected]': { backgroundColor: 'var(--mcp-primary-soft)', color: 'var(--mcp-primary-strong)' },
  '.cm-search': { padding: 'var(--space-1-5) var(--space-2)', backgroundColor: 'var(--mcp-surface-muted)', borderBottom: '1px solid var(--mcp-border)' },
  '.cm-panels': { backgroundColor: 'var(--mcp-surface-muted)' },
  '.cm-lintRange-error': { textDecoration: 'underline wavy var(--mcp-danger)' },
})

function currentCursorInfo(state: EditorState): CursorInfo {
  const range = state.selection.main
  const line = state.doc.lineAt(range.head)
  return {
    line: line.number,
    column: range.head - line.from + 1,
    selected: Math.abs(range.to - range.from),
    selectionText: range.empty ? '' : state.sliceDoc(range.from, range.to).slice(0, 16000),
    selectionStartLine: range.empty ? line.number : state.doc.lineAt(range.from).number,
    selectionEndLine: range.empty ? line.number : state.doc.lineAt(range.to).number,
  }
}

function createState(doc: string): EditorState {
  return EditorState.create({
    doc,
    extensions: [
      basicSetup,
      editorTheme,
      lintGutter(),
      linter(jsonLinter, { delay: 400 }),
      languageCompartment.of(languageExtension(props.path)),
      readOnlyCompartment.of(EditorState.readOnly.of(props.readOnly)),
      indentUnit.of(' '.repeat(detectLanguage(props.path) === 'python' ? 4 : 2)),
      autocompletion({
        override: [completionSource, aiCompletionSource],
        activateOnTyping: true,
        maxRenderedOptions: 40,
        icons: false,
      }),
      keymap.of([indentWithTab]),
      Prec.highest(keymap.of([
        {
          key: 'Mod-s',
          preventDefault: true,
          run: () => {
            emit('save')
            return true
          },
        },
        {
          key: 'Shift-Alt-f',
          preventDefault: true,
          run: () => {
            doFormat()
            return true
          },
        },
      ])),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !applyingExternal) {
          emit('update:modelValue', update.state.doc.toString())
        }
        if (update.selectionSet || update.docChanged) {
          emit('cursor', currentCursorInfo(update.state))
        }
      }),
      EditorView.contentAttributes.of({
        'aria-label': props.path ? `代码编辑器 ${props.path}` : '代码编辑器',
        spellcheck: 'false',
        autocapitalize: 'off',
        autocomplete: 'off',
      }),
    ],
  })
}

function mountEditor() {
  if (!host.value) return
  view = new EditorView({ state: createState(props.modelValue ?? ''), parent: host.value })
  emit('cursor', currentCursorInfo(view.state))
}

function doFormat(): FormatResult {
  if (!view) return { content: props.modelValue, changed: false }
  const result = formatSource(props.path || '', view.state.doc.toString())
  if (!result.error && result.changed) {
    applyingExternal = true
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: result.content } })
    applyingExternal = false
    emit('update:modelValue', result.content)
    emit('format')
  }
  return result
}

function applyText(text: string, mode: 'replace' | 'insert' | 'selection' = 'replace') {
  if (!view) return
  applyingExternal = true
  if (mode === 'replace') {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
  } else if (mode === 'selection' && view.state.selection.main.from !== view.state.selection.main.to) {
    view.dispatch(view.state.replaceSelection(text))
  } else {
    const pos = view.state.selection.main.head
    view.dispatch({ changes: { from: pos, insert: text }, selection: { anchor: pos + text.length } })
  }
  applyingExternal = false
  emit('update:modelValue', view.state.doc.toString())
  emit('cursor', currentCursorInfo(view.state))
  view.focus()
}

function openSearch() {
  if (!view) return
  openSearchPanel(view)
  view.focus()
}

function focus() {
  view?.focus()
}

defineExpose({
  format: doFormat,
  applyText,
  openSearch,
  focus,
  getCursorInfo: () => (view ? currentCursorInfo(view.state) : { line: 1, column: 1, selected: 0 }),
  getSelection: () => {
    if (!view) return ''
    const range = view.state.selection.main
    return view.state.sliceDoc(range.from, range.to)
  },
})

watch(() => props.modelValue, (next) => {
  if (!view) return
  const current = view.state.doc.toString()
  if (next === current) return
  applyingExternal = true
  view.dispatch({ changes: { from: 0, to: current.length, insert: next ?? '' } })
  applyingExternal = false
})

watch(() => props.readOnly, (ro) => {
  view?.dispatch({ effects: readOnlyCompartment.reconfigure(EditorState.readOnly.of(ro)) })
})

watch(() => props.path, (path) => {
  view?.dispatch({ effects: languageCompartment.reconfigure(languageExtension(path)) })
})

onMounted(mountEditor)
onBeforeUnmount(() => {
  view?.destroy()
  view = null
})
</script>

<template>
  <div ref="host" class="code-editor-host" />
</template>

<style scoped>
.code-editor-host {
  height: 100%;
  width: 100%;
  overflow: hidden;
  background: var(--mcp-white);
}
.code-editor-host :deep(.cm-editor) {
  height: 100%;
}
.code-editor-host :deep(.cm-editor.cm-focused) {
  outline: none;
}
</style>