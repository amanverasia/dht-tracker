// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { openDetail } from './detail'

const ih = 'ab'.repeat(20)
const torrent = {
  infohash: ih, name: 'Some <b>Title</b>', size: 10, files: 1, category: 'video', seeders: 1, leechers: 0,
  firstSeen: 1, lastSeen: 1, fileList: [{ path: 'a.mkv', size: 10 }],
}
let calls: { url: string, init?: RequestInit }[]

beforeEach(() => {
  calls = []
  HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.open = true }
  HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) { this.open = false; this.dispatchEvent(new Event('close')) }
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push({ url, init })
    if (init?.method === 'POST') return new Response(null, { status: 204 })
    return new Response(JSON.stringify(torrent), { status: 200 })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren() })

const settle = () => new Promise(r => setTimeout(r, 0))

describe('detail dialog', () => {
  it('reports the torrent by infohash with the chosen reason', async () => {
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.querySelector('h2')!.textContent).toBe('Some <b>Title</b>')
    expect(dlg.querySelector('b')).toBeNull()
    const buttons = [...dlg.querySelectorAll('button')]
    const abuse = buttons.find(b => b.textContent === 'child abuse')
    expect(abuse).toBeDefined()
    expect(buttons.some(b => b.textContent === 'adult, not hidden')).toBe(true)
    abuse!.click()
    await settle()
    // the first click only asks; nothing is sent yet
    expect(calls.some(c => c.init?.method === 'POST')).toBe(false)
    expect(dlg.textContent).toContain('Report this torrent as “child abuse”?')
    ;[...dlg.querySelectorAll('button')].find(b => b.textContent === 'confirm report: child abuse')!.click()
    await settle()
    const post = calls.find(c => c.init?.method === 'POST')
    expect(post?.url).toBe(`/api/report?infohash=${ih}&reason=abuse`)
    expect(dlg.textContent).toContain('Reported. Thank you')
  })
  it('cancel sends nothing and brings back the three reasons', async () => {
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    const find = (t: string) => [...dlg.querySelectorAll('button')].find(b => b.textContent === t)
    find('adult, not hidden')!.click()
    find('cancel')!.click()
    await settle()
    expect(calls.some(c => c.init?.method === 'POST')).toBe(false)
    for (const t of ['child abuse', 'adult, not hidden', 'other']) expect(find(t)).toBeDefined()
    expect(find('cancel')).toBeUndefined()
  })
  it('says so when the report fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) =>
      init?.method === 'POST' ? new Response(null, { status: 429 }) : new Response(JSON.stringify(torrent))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    ;[...dlg.querySelectorAll('button')].find(b => b.textContent === 'other')!.click()
    ;[...dlg.querySelectorAll('button')].find(b => b.textContent === 'confirm report: other')!.click()
    await settle()
    expect(dlg.textContent).toContain('could not be sent')
  })
})

describe('torrent links (#24)', () => {
  afterEach(() => history.replaceState(null, '', '/'))
  it('opened by a click, adds a history entry and closing steps back over it', async () => {
    history.replaceState(null, '', '/#stats/torrents')
    const before = history.length
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    await openDetail(ih)
    expect(location.hash).toBe('#t=' + ih)
    expect(history.length).toBe(before + 1)
    document.querySelector('dialog')!.close()
    expect(back).toHaveBeenCalledTimes(1)
    back.mockRestore()
  })
  it('closes without going back when Back already left the torrent', async () => {
    history.replaceState(null, '', '/#stats/torrents')
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    await openDetail(ih)
    history.replaceState(null, '', '/#stats/torrents') // what Back does to the URL
    window.dispatchEvent(new PopStateEvent('popstate'))
    expect(document.querySelector('dialog')).toBeNull()
    expect(back).not.toHaveBeenCalled()
    back.mockRestore()
  })
  it('opened from a link, adds no history entry and puts back the previous URL on close', async () => {
    history.replaceState(null, '', '/#stats/torrents')
    const before = history.length
    await openDetail(ih, { deepLink: true })
    expect(location.hash).toBe('#t=' + ih)
    expect(history.length).toBe(before)
    document.querySelector('dialog')!.close()
    expect(location.hash).toBe('#stats/torrents')
  })
  it('restores the URL it is told to when opened from a link', async () => {
    history.replaceState(null, '', '/#t=' + ih)
    await openDetail(ih, { restoreURL: '/#graph', deepLink: true })
    expect(location.hash).toBe('#t=' + ih)
    document.querySelector('dialog')!.close()
    expect(location.hash).toBe('#graph')
  })
  it('has a copy link button', async () => {
    await openDetail(ih)
    expect([...document.querySelectorAll('dialog button')].some(b => b.textContent === 'copy link')).toBe(true)
  })
})

describe('detail plurals (#58)', () => {
  it('says 1 file, not 1 files', async () => {
    await openDetail(ih)
    const text = document.querySelector('dialog')!.textContent!
    expect(text).toContain('1 file ·')
    expect(text).not.toContain('1 files')
  })
})

const buttons = () => [...document.querySelectorAll('dialog button')] as HTMLButtonElement[]
const named = (name: string) => buttons().find(b => (b.getAttribute('aria-label') ?? b.textContent ?? '').toLowerCase() === name)

describe('detail dialog errors and actions (#48)', () => {
  it('says a 404 torrent has left the window, without a retry', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 404 })))
    await openDetail(ih)
    const text = document.querySelector('dialog')!.textContent!
    expect(text).toContain('no longer in the 48-hour window')
    expect(named('retry')).toBeUndefined()
  })
  it('offers a retry on a server error, which loads the torrent', async () => {
    let fail = true
    vi.stubGlobal('fetch', vi.fn(async () => fail ? new Response('', { status: 503 }) : new Response(JSON.stringify(torrent))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.textContent).toContain('Could not load details')
    expect(dlg.textContent).not.toContain('48-hour window')
    fail = false
    named('retry')!.click()
    await vi.waitFor(() => expect(dlg.querySelector('h2')?.textContent).toBe('Some <b>Title</b>'))
  })
  it('treats a network error differently from a 404', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('offline') }))
    await openDetail(ih)
    const text = document.querySelector('dialog')!.textContent!
    expect(text).toContain('Could not load details')
    expect(text).not.toContain('48-hour window')
    expect(named('retry')).toBeDefined()
  })
  it('says how many files were left out of a long list', async () => {
    const fileList = Array.from({ length: 205 }, (_, i) => ({ path: `f${i}.bin`, size: 1 }))
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, files: 205, fileList }))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.querySelectorAll('.files li').length).toBe(200)
    expect(dlg.textContent).toContain('…and 5 more files')
  })
  it('filters file paths across the whole list, not only the first 200', async () => {
    const fileList = Array.from({ length: 286 }, (_, i) => ({ path: i === 250 ? 'Disc 2/<Odd> & Ends.flac' : `f${i}.bin`, size: 1 }))
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, files: 286, fileList }))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    const input = dlg.querySelector('input[aria-label="Filter file paths"]') as HTMLInputElement
    expect(dlg.querySelectorAll('.files li').length).toBe(200)
    expect(dlg.textContent).toContain('…and 86 more files')
    input.value = 'odd> &'
    input.dispatchEvent(new Event('input'))
    expect(dlg.querySelectorAll('.files li').length).toBe(1)
    expect(dlg.querySelector('.files li')!.textContent).toContain('Disc 2/<Odd> & Ends.flac')
    expect(dlg.querySelector('.files b, .files Odd')).toBeNull()
    input.value = 'zzz'
    input.dispatchEvent(new Event('input'))
    expect(dlg.querySelectorAll('.files li').length).toBe(0)
    expect(dlg.textContent).toContain('No file paths match')
    input.value = ''
    input.dispatchEvent(new Event('input'))
    expect(dlg.querySelectorAll('.files li').length).toBe(200)
    expect(dlg.textContent).toContain('…and 86 more files')
  })
  it('says how many files the server did not store', async () => {
    const fileList = Array.from({ length: 3 }, (_, i) => ({ path: `f${i}.bin`, size: 1 }))
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, files: 1500, fileList }))))
    await openDetail(ih)
    expect(document.querySelector('dialog')!.textContent).toContain('…and 1497 more files not stored')
  })
  it('has no file paths and no filter box for a masked torrent', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, masked: true, fileList: [{ path: 'secret.mkv', size: 1 }] }))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.textContent).not.toContain('secret.mkv')
    expect(dlg.querySelector('input')).toBeNull()
  })
  it('shows the infohash as lowercase code, outside the uppercased labels', async () => {
    await openDetail(ih)
    const code = [...document.querySelectorAll('dialog code')].find(c => c.textContent === ih)
    expect(code).toBeDefined()
    expect(code!.closest('.label')).toBeNull()
  })
  it('copies the infohash, says so, and resets the label', async () => {
    const writeText = vi.fn(async () => {})
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    await openDetail(ih)
    const b = named('copy infohash')!
    vi.useFakeTimers()
    try {
      b.click()
      await vi.advanceTimersByTimeAsync(0)
      expect(writeText).toHaveBeenCalledWith(ih)
      expect(b.textContent).toBe('copied')
      await vi.advanceTimersByTimeAsync(2000)
      expect(b.textContent).toBe('copy infohash')
    } finally { vi.useRealTimers() }
  })
  it('says when the clipboard is denied', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(async () => { throw new Error('denied') }) } })
    await openDetail(ih)
    const b = named('copy magnet')!
    b.click()
    await vi.waitFor(() => expect(b.textContent).toBe('copy failed'))
  })
  it('can be closed while loading, and by a click on the backdrop', async () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))
    void openDetail(ih)
    expect(named('close')).toBeDefined()
    const dlg = document.querySelector('dialog')!
    // jsdom has no layout: the dialog's box is 0×0 at the origin, so a click
    // at (-5, -5) is on the backdrop.
    dlg.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: -5, clientY: -5 }))
    expect(document.querySelector('dialog')).toBeNull()
  })
  it('stays open when the click lands on the dialog\'s own padding', async () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))
    void openDetail(ih)
    const dlg = document.querySelector('dialog')!
    dlg.getBoundingClientRect = () => ({ left: 100, top: 100, right: 500, bottom: 400, width: 400, height: 300, x: 100, y: 100, toJSON() {} })
    dlg.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 105, clientY: 105 })) // padding
    expect(document.querySelector('dialog')).not.toBeNull()
    dlg.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 50, clientY: 50 })) // backdrop
    expect(document.querySelector('dialog')).toBeNull()
  })
  it('says the swarm size is unknown when the server has no scrape', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, seeders: 0, leechers: 0, scraped: false }))))
    await openDetail(ih)
    const text = document.querySelector('dialog')!.textContent!
    expect(text).toContain('— seeders / — leechers')
    expect(text).not.toContain('0 seeders')
    expect(document.querySelector('dialog [title="swarm size unknown"]')).not.toBeNull()
  })
  it('shows real zeros when scraped is missing or true', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, seeders: 0, leechers: 0 }))))
    await openDetail(ih)
    expect(document.querySelector('dialog')!.textContent).toContain('0 seeders / 0 leechers')
  })
})

describe('detail dialog accessibility (#49)', () => {
  it('is busy while loading, with a close button in its header', () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))
    void openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.getAttribute('aria-busy')).toBe('true')
    const head = dlg.firstElementChild!
    expect(head.classList.contains('detail-head')).toBe(true)
    expect(head.querySelector('button[aria-label="Close"]')).not.toBeNull()
  })
  it('is labelled by the torrent name once loaded, and moves focus to it', async () => {
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    const h2 = dlg.querySelector('h2')!
    expect(h2.textContent).toBe('Some <b>Title</b>')
    expect(dlg.hasAttribute('aria-busy')).toBe(false)
    expect(dlg.hasAttribute('aria-label')).toBe(false)
    expect(h2.id).not.toBe('')
    expect(dlg.getAttribute('aria-labelledby')).toBe(h2.id)
    expect(h2.getAttribute('tabindex')).toBe('-1')
    expect(document.activeElement).toBe(h2)
  })
  it('keeps the close button ahead of the file list', async () => {
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    const close = dlg.querySelector('.detail-head button[aria-label="Close"]') as HTMLButtonElement
    const files = dlg.querySelector('.files')!
    expect(close.compareDocumentPosition(files) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    close.click()
    expect(document.querySelector('dialog')).toBeNull()
  })
})

describe('Back with a torrent open (#51)', () => {
  afterEach(() => history.replaceState(null, '', '/'))
  it('closes the dialog when the URL moves off the torrent', async () => {
    history.replaceState(null, '', '/#stats')
    await openDetail(ih)
    history.replaceState(null, '', '/#stats')
    window.dispatchEvent(new PopStateEvent('popstate'))
    expect(document.querySelector('dialog')).toBeNull()
    expect(location.hash).toBe('#stats')
  })
  it('toggles folder tree view and includes place-on-ring link', async () => {
    const fileList = [{ path: 'Disc 1/track.flac', size: 500 }, { path: 'cover.jpg', size: 50 }]
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...torrent, files: 2, fileList }))))
    await openDetail(ih)
    const dlg = document.querySelector('dialog')!
    expect(dlg.querySelector(`a[href="#ring&key=${ih}"]`)).not.toBeNull()
    const foldersBtn = [...dlg.querySelectorAll('.file-view-bar button')].find(b => b.textContent === 'Folders') as HTMLButtonElement
    foldersBtn.click()
    expect(dlg.querySelector('.folder-tree')?.textContent).toContain('Disc 1/')
  })
})
