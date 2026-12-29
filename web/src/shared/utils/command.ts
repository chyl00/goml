// 将命令行字符串拆分为 argv，支持单/双引号与反斜杠转义（不执行 shell 展开）。
// 用于 TasksView 提交任务：避免 python -c "print('hello world')" 被空白简单拆碎。
export function splitCommandLine(input: string): string[] {
  const args: string[] = []
  let current = ''
  let quote: '"' | "'" | null = null
  let escaped = false
  let tokenStarted = false

  for (const ch of input) {
    if (escaped) {
      current += ch
      tokenStarted = true
      escaped = false
      continue
    }
    if (ch === '\\' && quote !== "'") {
      escaped = true
      continue
    }
    if (quote) {
      if (ch === quote) quote = null
      else current += ch
      tokenStarted = true
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      tokenStarted = true
      continue
    }
    if (/\s/.test(ch)) {
      if (tokenStarted) {
        args.push(current)
        current = ''
        tokenStarted = false
      }
      continue
    }
    current += ch
    tokenStarted = true
  }
  if (escaped) current += '\\'
  if (quote) throw new Error('命令存在未闭合的引号，请检查后重试')
  if (tokenStarted) args.push(current)
  return args
}
