import { describe, expect, it } from 'vitest'
import {
  baseName, buildFileTree, collectDirPaths, flattenTree, normalizePath, parentPath, replacePathPrefix,
} from './fileTree'
import type { RepoFile } from '@/shared/types'

let fileSeq = 0
function f(path: string, isDir = false): RepoFile {
  fileSeq += 1
  return { id: fileSeq, repoId: 'repo', path, content: '', isDir }
}

describe('fileTree path helpers', () => {
  it('normalizePath 统一斜杠并去掉首尾斜杠', () => {
    expect(normalizePath('/src\\models//net.py/')).toBe('src/models//net.py')
    expect(normalizePath('a/b')).toBe('a/b')
    expect(normalizePath('')).toBe('')
  })

  it('parentPath / baseName 处理根级与多级路径', () => {
    expect(parentPath('train.py')).toBe('')
    expect(parentPath('src/models/net.py')).toBe('src/models')
    expect(baseName('train.py')).toBe('train.py')
    expect(baseName('src/models/net.py')).toBe('net.py')
  })

  it('replacePathPrefix 精确移动文件与目录前缀', () => {
    expect(replacePathPrefix('src/a.py', 'src', 'lib')).toBe('lib/a.py')
    expect(replacePathPrefix('src', 'src', 'lib')).toBe('lib')
    expect(replacePathPrefix('src2/a.py', 'src', 'lib')).toBe('src2/a.py')
    expect(replacePathPrefix('train.py', 'src', 'lib')).toBe('train.py')
  })
})

describe('buildFileTree', () => {
  it('自动补齐隐含目录并把目录排在文件前', () => {
    const tree = buildFileTree([f('README.md'), f('src/models/net.py'), f('train.py'), f('src/data.py')])
    expect(tree.map((n) => n.name)).toEqual(['src', 'README.md', 'train.py'])
    const src = tree[0]
    expect(src.isDir).toBe(true)
    expect(src.children?.map((n) => n.name)).toEqual(['models', 'data.py'])
    const models = src.children?.[0]
    expect(models?.path).toBe('src/models')
    expect(models?.children?.[0].path).toBe('src/models/net.py')
    expect(models?.children?.[0].isDir).toBe(false)
  })

  it('显式目录节点与隐含目录合并去重', () => {
    const tree = buildFileTree([f('src', true), f('src/a.py'), f('src', true)])
    expect(tree).toHaveLength(1)
    expect(tree[0].isDir).toBe(true)
    expect(tree[0].children).toHaveLength(1)
    expect(tree[0].children?.[0].path).toBe('src/a.py')
  })

  it('忽略空路径并保留显式空目录', () => {
    const tree = buildFileTree([f(''), f('empty/dir', true)])
    expect(tree).toHaveLength(1)
    expect(tree[0].path).toBe('empty')
    expect(tree[0].children?.[0].path).toBe('empty/dir')
    expect(tree[0].children?.[0].children).toEqual([])
  })

  it('flattenTree 根据展开集合决定是否展开子节点', () => {
    const tree = buildFileTree([f('src/models/net.py'), f('train.py')])
    expect(flattenTree(tree, new Set()).map((i) => i.node.path)).toEqual(['src', 'train.py'])
    expect(flattenTree(tree, new Set(['src'])).map((i) => `${i.depth}:${i.node.path}`)).toEqual([
      '0:src', '1:src/models', '0:train.py',
    ])
    expect(flattenTree(tree, new Set(['src', 'src/models'])).map((i) => i.node.path)).toEqual([
      'src', 'src/models', 'src/models/net.py', 'train.py',
    ])
  })

  it('collectDirPaths 收集所有目录且不包含文件', () => {
    const tree = buildFileTree([f('src/models/net.py'), f('docs/readme.md'), f('train.py')])
    const dirs = collectDirPaths(tree).sort()
    expect(dirs).toEqual(['docs', 'src', 'src/models'])
  })
})