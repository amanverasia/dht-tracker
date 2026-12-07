// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { buildFileTree, renderFileTree } from './filetree'

describe('torrent folder tree', () => {
  it('groups nested paths with byte subtotals and renders untrusted names safely', () => {
    const files = [
      { path: 'Disc 1/01 Track.flac', size: 1000 },
      { path: 'Disc 1/02 Track.flac', size: 2000 },
      { path: 'Disc 2/<img src=x>/cover.jpg', size: 500 },
      { path: 'README.txt', size: 100 },
    ]
    const tree = buildFileTree(files)
    expect(tree.totalSize).toBe(3600)
    expect(tree.fileCount).toBe(4)
    expect(tree.dirs.get('Disc 1')?.totalSize).toBe(3000)
    expect(tree.dirs.get('Disc 1')?.fileCount).toBe(2)

    const el = renderFileTree(files)
    expect(el.querySelector('img')).toBeNull()
    expect(el.textContent).toContain('Disc 1/')
    expect(el.textContent).toContain('README.txt')
  })
})
