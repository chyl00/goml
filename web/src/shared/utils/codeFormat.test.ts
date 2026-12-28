import { describe, expect, it } from 'vitest'
import { detectLanguage, formatSource, languageLabel } from './codeFormat'

describe('detectLanguage', () => {
  it('识别常见后缀与特殊文件名', () => {
    expect(detectLanguage('train.py')).toBe('python')
    expect(detectLanguage('web/src/App.vue')).toBe('html')
    expect(detectLanguage('src/index.tsx')).toBe('typescript')
    expect(detectLanguage('config.yaml')).toBe('yaml')
    expect(detectLanguage('Dockerfile')).toBe('shell')
    expect(detectLanguage('package.json')).toBe('json')
    expect(detectLanguage('scripts/run.sh')).toBe('shell')
    expect(detectLanguage('LICENSE')).toBe('text')
  })

  it('languageLabel 返回可读名称', () => {
    expect(languageLabel('python')).toBe('Python')
    expect(languageLabel('shell')).toBe('Shell')
    expect(languageLabel('text')).toBe('Plain Text')
  })
})

describe('formatSource', () => {
  it('JSON 合法时按 2 空格美化并报告 changed', () => {
    const res = formatSource('config.json', '{"a":1,"b":[2,3]}')
    expect(res.error).toBeUndefined()
    expect(res.changed).toBe(true)
    expect(res.content).toBe('{\n  "a": 1,\n  "b": [\n    2,\n    3\n  ]\n}\n')
    const again = formatSource('config.json', res.content)
    expect(again.changed).toBe(false)
  })

  it('JSON 语法错误时保持原文并返回 error', () => {
    const raw = '{"a": }'
    const res = formatSource('config.json', raw)
    expect(res.error).toContain('JSON 语法错误')
    expect(res.content).toBe(raw)
    expect(res.changed).toBe(false)
  })

  it('Python 行首 tab 转 4 空格、去尾随空白并保证末尾换行', () => {
    const res = formatSource('train.py', 'def main():\r\n\tprint("hi")   \r\n\r\n\r\n\r\n')
    expect(res.content).toBe('def main():\n    print("hi")\n')
    expect(res.changed).toBe(true)
  })

  it('其他语言 tab 转 2 空格并压缩多余空行', () => {
    const res = formatSource('app.js', 'function a() {\n\treturn 1;  \n\n\n\n}\n')
    expect(res.content).toBe('function a() {\n  return 1;\n\n}\n')
  })

  it('空白内容统一为空字符串', () => {
    expect(formatSource('a.py', '')).toEqual({ content: '', changed: false })
    expect(formatSource('a.py', '  \n\t ')).toEqual({ content: '', changed: true })
  })

  it('不修改字符串字面量中的 tab', () => {
    const res = formatSource('a.js', 'const s = "a\\tb";\n')
    expect(res.content).toBe('const s = "a\\tb";\n')
  })
})