import { h } from '../dom'
import { bytes, plural } from '../format'
import type { File } from '../types'

export interface FolderNode {
  name: string
  totalSize: number
  fileCount: number
  dirs: Map<string, FolderNode>
  files: File[]
}

const MAX_DEPTH = 12

export function buildFileTree(files: File[]): FolderNode {
  const root: FolderNode = { name: '', totalSize: 0, fileCount: 0, dirs: new Map(), files: [] }
  for (const f of files) {
    root.totalSize += f.size
    root.fileCount++
    const rawParts = f.path.split('/').filter(Boolean)
    if (rawParts.length <= 1) {
      root.files.push({ path: rawParts[0] ?? f.path, size: f.size })
      continue
    }
    let cur = root
    const dirDepth = Math.min(rawParts.length - 1, MAX_DEPTH)
    for (let i = 0; i < dirDepth; i++) {
      const seg = rawParts[i] ?? ''
      let sub = cur.dirs.get(seg)
      if (!sub) {
        sub = { name: seg, totalSize: 0, fileCount: 0, dirs: new Map(), files: [] }
        cur.dirs.set(seg, sub)
      }
      sub.totalSize += f.size
      sub.fileCount++
      cur = sub
    }
    const leaf = dirDepth < rawParts.length - 1 ? rawParts.slice(dirDepth).join('/') : (rawParts[rawParts.length - 1] ?? f.path)
    cur.files.push({ path: leaf, size: f.size })
  }
  return root
}

function renderNode(node: FolderNode, depth: number): HTMLElement {
  const dirs = [...node.dirs.values()].sort((a, b) => b.totalSize - a.totalSize || a.name.localeCompare(b.name))
  const files = [...node.files].sort((a, b) => a.path.localeCompare(b.path))
  const list = h('ul', { class: 'folder-list' },
    ...dirs.map(d => {
      const det = h('details', depth < 2 ? { open: true } : {},
        h('summary', {},
          h('span', { class: 'folder-name' }, `${d.name}/`),
          h('span', { class: 'label' }, `${plural(d.fileCount, 'file')} · ${bytes(d.totalSize)}`),
        ),
        renderNode(d, depth + 1),
      )
      return h('li', { class: 'folder-item' }, det)
    }),
    ...files.map(f => h('li', { class: 'folder-file' },
      h('span', {}, f.path),
      h('span', { class: 'num' }, bytes(f.size)),
    )),
  )
  return list
}

export function renderFileTree(files: File[]): HTMLElement {
  return h('div', { class: 'folder-tree' }, renderNode(buildFileTree(files), 0))
}
