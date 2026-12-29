import { describe, expect, it } from 'vitest'
import { splitCommandLine } from './command'

describe('splitCommandLine', () => {
  it('keeps quoted arguments as one token', () => {
    expect(splitCommandLine(`python -c "print('hello world')"`)).toEqual([
      'python', '-c', "print('hello world')",
    ])
  })

  it('supports single quotes and escaped spaces', () => {
    expect(splitCommandLine(`echo "a b" 'c d' e\\ f`)).toEqual(['echo', 'a b', 'c d', 'e f'])
  })

  it('collapses whitespace and rejects unterminated quotes', () => {
    expect(splitCommandLine('   python   train.py  ')).toEqual(['python', 'train.py'])
    expect(splitCommandLine('   ')).toEqual([])
    expect(() => splitCommandLine('python -c "unterminated')).toThrow(/未闭合/)
  })
})
