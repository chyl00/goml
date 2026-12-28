import { describe, expect, it } from 'vitest'
import { extractCodeBlocks, splitCodeSegments } from './markdownCode'

describe('splitCodeSegments', () => {
  it('拆分文本与代码块并保留语言标识', () => {
    const md = '先看思路：\n```python\ndef main():\n    pass\n```\n再解释一下。'
    const segs = splitCodeSegments(md)
    expect(segs).toHaveLength(3)
    expect(segs[0]).toEqual({ type: 'text', content: '先看思路：' })
    expect(segs[1].type).toBe('code')
    expect(segs[1].lang).toBe('python')
    expect(segs[1].content).toBe('def main():\n    pass')
    expect(segs[2]).toEqual({ type: 'text', content: '再解释一下。' })
  })

  it('纯文本回答返回单个文本段', () => {
    expect(splitCodeSegments('这是一段普通回答\n第二行')).toEqual([
      { type: 'text', content: '这是一段普通回答\n第二行' },
    ])
  })

  it('多个代码块与无语言围栏', () => {
    const md = 'A\n```\nfoo\n```\n中间\n```js\nbar\n```\nB'
    const segs = splitCodeSegments(md)
    expect(segs.filter((s) => s.type === 'code').map((s) => s.content)).toEqual(['foo', 'bar'])
    expect(segs[1].lang).toBeUndefined()
    expect(segs[3].lang).toBe('js')
    expect(extractCodeBlocks(md)).toEqual(['foo', 'bar'])
  })

  it('未闭合围栏按普通文本处理', () => {
    const md = '开头\n```python\nprint(1)'
    const segs = splitCodeSegments(md)
    expect(segs).toEqual([{ type: 'text', content: md }])
    expect(extractCodeBlocks(md)).toEqual([])
  })

  it('空字符串返回空数组', () => {
    expect(splitCodeSegments('')).toEqual([])
    expect(extractCodeBlocks('')).toEqual([])
  })
})