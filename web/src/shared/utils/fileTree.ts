import type { RepoFile } from '@/shared/types'

export interface FileTreeNode {
  key: string
  name: string
  path: string
  isDir: boolean
  children?: FileTreeNode[]
  file?: RepoFile
}

export interface FlatFileNode {
  node: FileTreeNode
  depth: number
}

function ensureDir(root: FileTreeNode[], map: Map<string, FileTreeNode>, dirPath: string) {
  if (!dirPath) return
  const segments = dirPath.split('/')
  let current = ''
  let siblings = root
  for (const seg of segments) {
    current = current ? `${current}/${seg}` : seg
    let node = map.get(current)
    if (!node) {
      node = { key: `d:${current}`, name: seg, path: current, isDir: true, children: [] }
      map.set(current, node)
      siblings.push(node)
    }
    if (!node.children) node.children = []
    siblings = node.children
  }
}

/**
 * buildFileTree 将后端扁平文件列表转换为有序目录树：
 * - 自动补齐隐含目录（如 src/models/net.py 会生成 src/、src/models/）
 * - 显式目录节点（isDir=true）不会重复
 * - 目录排在文件前，同级按名称排序
 */
export function buildFileTree(files: RepoFile[]): FileTreeNode[] {
  const root: FileTreeNode[] = []
  const map = new Map<string, FileTreeNode>()
  for (const file of files) {
    const clean = normalizePath(file.path)
    if (!clean) continue
    if (file.isDir) {
      ensureDir(root, map, clean)
      const existing = map.get(clean)
      if (existing) existing.file = file
      continue
    }
    const parent = parentPath(clean)
    if (parent) ensureDir(root, map, parent)
    const siblings = parent ? (map.get(parent)?.children ?? root) : root
    if (!map.has(clean)) {
      const node: FileTreeNode = {
        key: `f:${clean}`,
        name: baseName(clean),
        path: clean,
        isDir: false,
        file,
      }
      map.set(clean, node)
      siblings.push(node)
    }
  }
  sortNodes(root)
  return root
}

function sortNodes(nodes: FileTreeNode[]) {
  nodes.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    return a.name.localeCompare(b.name, 'zh-Hans-CN', { sensitivity: 'base' })
  })
  for (const n of nodes) {
    if (n.children) sortNodes(n.children)
  }
}

export function flattenTree(nodes: FileTreeNode[], expanded: Set<string>, depth = 0): FlatFileNode[] {
  const out: FlatFileNode[] = []
  for (const node of nodes) {
    out.push({ node, depth })
    if (node.isDir && expanded.has(node.path) && node.children) {
      out.push(...flattenTree(node.children, expanded, depth + 1))
    }
  }
  return out
}

export function normalizePath(path: string): string {
  return path.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
}

export function parentPath(path: string): string {
  const clean = normalizePath(path)
  const idx = clean.lastIndexOf('/')
  return idx < 0 ? '' : clean.slice(0, idx)
}

export function baseName(path: string): string {
  const clean = normalizePath(path)
  const idx = clean.lastIndexOf('/')
  return idx < 0 ? clean : clean.slice(idx + 1)
}

/** replacePathPrefix 重命名/移动后同步更新已打开标签页与当前文件路径 */
export function replacePathPrefix(path: string, oldPrefix: string, newPrefix: string): string {
  if (path === oldPrefix) return newPrefix
  if (path.startsWith(`${oldPrefix}/`)) return `${newPrefix}${path.slice(oldPrefix.length)}`
  return path
}

/** 收集目录树中所有目录路径（新建仓库默认展开用） */
export function collectDirPaths(nodes: FileTreeNode[]): string[] {
  const out: string[] = []
  for (const n of nodes) {
    if (n.isDir) {
      out.push(n.path)
      if (n.children) out.push(...collectDirPaths(n.children))
    }
  }
  return out
}