// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { updateSettings } from '../settings'
import { show } from './wire'

afterEach(() => {
  updateSettings({ wire: true })
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  location.hash = ''
})

describe('KRPC wire overlay', () => {
  it('renders anonymized bencode and plain-English KRPC summaries with method filter', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      frames: [{
        seq: 1,
        at: Math.floor(Date.now() / 1000) - 5,
        dir: 'out',
        method: 'get_peers',
        country: 'DE',
        client: 'libtorrent',
        bep42: true,
        slice: 180,
        target: 182,
        prefix: '80a1',
        rttMs: 24,
        bencode: 'd 1:a d 2:id 20:<0x80a1..> e 1:q 9:get_peers e',
        summary: 'Asked slice 180 (DE) for peers toward slice 182',
      }],
    }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    location.hash = '#wire'
    show({ onClose: () => {} })

    const dlg = document.querySelector('dialog.wire-dialog')
    expect(dlg).not.toBeNull()
    await vi.waitFor(() => expect(dlg?.textContent).toContain('Asked slice 180 (DE) for peers toward slice 182'))
    expect(dlg?.textContent).toContain('d 1:a d 2:id 20:<0x80a1..>')

    const findNodeBtn = [...(dlg?.querySelectorAll('button') ?? [])].find(b => b.textContent === 'find_node')
    expect(findNodeBtn).toBeDefined()
    findNodeBtn?.click()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledWith(expect.stringContaining('method=find_node'), expect.anything()))
  })

  it('shows enable prompt when disabled in settings', () => {
    updateSettings({ wire: false })
    location.hash = '#wire'
    show({ onClose: () => {} })
    const dlg = document.querySelector('dialog.wire-dialog')
    expect(dlg?.textContent).toContain('currently paused by your Observatory Settings')
  })
})
