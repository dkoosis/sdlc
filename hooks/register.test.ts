import type { On } from 'claude-code'
import { expect, mock, test, type Engine } from 'claude-code/testing'
import { POLL_MS, boardOf, githubUrl, hrefOf, piecesOf } from './register'

// What `sdlc status --sweep` prints for a running sweep (cmd/sdlc TestSweepBoard pins the words).
const BOARD = [
  '▌ sweep · mnemd · 53m · last output 3m ago',
  "✗ mn-tpf1.7 the signal file names each client's overdue RTM tasks: no PR opened, see /Users/dkoosis/.local/state/sdlc/sweep/mn-tpf1.7.log (43s, $0.24)",
  '▲ #1280 feat: page-lines counts RTM tasks per client: left for dk: it waits for dk: the bead asks for a count the RTM list does not hold',
  '▣ mn-tpf1.6 the signal file lists RTM tasks due today or overdue, by client · 32m',
  '☐ #1279 fix: mnemd recall reads the vault once a call: waiting: CI is running: gh pr checks 1279',
  "✓ #1278 fix: mnemd page-lines shows a face page's RTM count again · merged",
].join('\n')

const LINKS = { root: '/Users/dkoosis/Projects/dk/mnemd', repoUrl: 'https://github.com/dkoosis/mnemd' }

test('the board is the lines under the gutter header; no sweep is no board', () => {
  expect(boardOf(`${BOARD}\n`)).toHaveLength(6)
  expect(boardOf('sweep: none running\n')).toEqual([])
  // A sweep quiet past sdlc watch's alarm opens with a warning header, painted as one.
  const quiet = boardOf('▲ sweep · mnemd · 1h04m · last output 42m ago\n')
  expect(quiet).toHaveLength(1)
  expect(piecesOf(quiet[0] ?? '', LINKS)).toEqual([
    { text: '▲', color: '#d7af5f', bold: true },
    { text: ' sweep · mnemd · 1h04m · last output 42m ago', color: '#d7af5f', bold: true },
  ])
  expect(boardOf('')).toEqual([])
})

test('each line is painted by its glyph: alarms bright, what runs plain, the rest dim', () => {
  const [gutter, failed, held, building, waiting, merged] = boardOf(BOARD).map(l => piecesOf(l, LINKS))
  expect(gutter?.[0]).toEqual({ text: '▌', color: '#d75f87', bold: true })
  expect(failed?.at(-1)).toMatchObject({ color: '#d78787', bold: true })
  expect(held?.at(-1)).toMatchObject({ color: '#d7af5f', bold: true })
  expect(building?.[0]).toEqual({ text: '▣', color: '#d7af5f' })
  expect(building?.at(-1)?.dimColor).toBeUndefined()
  expect(waiting?.at(-1)?.dimColor).toBe(true)
  expect(merged?.[0]?.color).toBe('#87af87')
  expect(merged?.at(-1)?.dimColor).toBe(true)
  // No raspberry on an outcome.
  for (const row of [failed, held, building, waiting, merged]) for (const p of row ?? []) expect(p.color).not.toBe('#d75f87')
  // The pieces spell the line whole.
  expect(failed?.map(p => p.text).join('')).toBe(boardOf(BOARD)[1])
})

test('a bead id links to its page in strand, a PR number to GitHub', () => {
  expect(hrefOf('mn-tpf1.6', LINKS)).toBe('http://127.0.0.1:7777/?repo=%2FUsers%2Fdkoosis%2FProjects%2Fdk%2Fmnemd&bead=mn-tpf1.6')
  expect(hrefOf('#1280', LINKS)).toBe('https://github.com/dkoosis/mnemd/pull/1280')
  expect(hrefOf('#1280', { root: '/r' })).toBeUndefined()
  expect(hrefOf('sweep', LINKS)).toBeUndefined()
  const held = piecesOf(boardOf(BOARD)[2] ?? '', LINKS)
  expect(held.find(p => p.href)?.text).toBe('#1280')
})

test('an origin remote names its GitHub page, by ssh or https', () => {
  expect(githubUrl('git@github.com:dkoosis/sdlc.git\n')).toBe('https://github.com/dkoosis/sdlc')
  expect(githubUrl('https://github.com/dkoosis/sdlc')).toBe('https://github.com/dkoosis/sdlc')
  expect(githubUrl('/some/local/path')).toBeUndefined()
  expect(githubUrl('https://evilgithub.com/o/r')).toBeUndefined()
})

const BAND = {
  plugin: 'sdlc',
  component: 'AbovePrompt',
  surface: 'terminal',
  props: { hasSurvey: false, isCollapsed: false, isWorking: false, maxRows: 20, bodyColumns: 100, scroll: { offset: 0, bodyRows: 20 }, view: {} },
} as const

/** The clock, and a process.run that answers sdlc with whatever `board.out` holds and counts its runs. */
function rig(on: On) {
  const clock = mock.clock(on)
  const board = { out: BOARD, exitCode: 0, runs: 0 }
  on('process.run', (_$, e) => {
    const argv = e.argv.join(' ')
    let stdout = ''
    let exitCode = 0
    if (argv.endsWith('status --sweep')) {
      board.runs++
      stdout = board.out
      exitCode = board.exitCode
    } else if (argv.includes('--git-common-dir')) stdout = '/Users/dkoosis/Projects/dk/mnemd/.git\n'
    else if (argv.includes('get-url')) stdout = 'git@github.com:dkoosis/mnemd.git\n'
    return { value: { exitCode, stdout, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('session.start', (_$, e) => ({ cwd: e.cwd }))
  return { clock, board }
}

async function start($: Engine, isInteractive = true) {
  await $.session.start({ cwd: '/Users/dkoosis/Projects/dk/mnemd', surface: isInteractive ? 'terminal' : null, isInteractive })
}

test('while a sweep runs the band shows its board, linked; when it ends the band empties', async ($, on) => {
  const { clock, board } = rig(on)
  await start($)
  await clock.advance(0)
  const ui = await $.ui.mount(BAND)
  expect((await ui.find({ type: 'Text', text: /sweep · mnemd/ }))?.text).toBe('▌ sweep · mnemd · 53m · last output 3m ago')
  expect((await ui.find({ type: 'Link', text: 'mn-tpf1.6' }))?.props.href).toBe(
    'http://127.0.0.1:7777/?repo=%2FUsers%2Fdkoosis%2FProjects%2Fdk%2Fmnemd&bead=mn-tpf1.6',
  )
  expect((await ui.find({ type: 'Link', text: '#1278' }))?.props.href).toBe('https://github.com/dkoosis/mnemd/pull/1278')
  // A link keeps its row's paint: the held PR's number is gold and bold, as its row is.
  const heldRef = (await ui.findAll({ type: 'Text', text: /#1280$/ })).find(t => t.text.endsWith('/pull/1280#1280'))
  expect(heldRef?.props).toMatchObject({ color: '#d7af5f', bold: true })

  board.out = 'sweep: none running\n'
  await clock.advance(POLL_MS)
  expect(await ui.find({ type: 'Text', text: /sweep · mnemd/ })).toBeUndefined()
  await ui.unmount()
})

test('a failed run draws nothing', async ($, on) => {
  const { clock, board } = rig(on)
  board.exitCode = 2
  await start($)
  await clock.advance(0)
  const ui = await $.ui.mount(BAND)
  expect(await ui.find({ type: 'Text', text: /sweep/ })).toBeUndefined()
  await ui.unmount()
})

test('it reads the board once each poll', async ($, on) => {
  const { clock, board } = rig(on)
  await start($)
  await clock.advance(0)
  expect(board.runs).toBe(1)
  await clock.advance(POLL_MS * 3)
  expect(board.runs).toBe(4)
})

test("a new session clears the last one's board, and a headless one never polls", async ($, on) => {
  const { clock, board } = rig(on)
  await start($)
  await clock.advance(0)
  const ui = await $.ui.mount(BAND)
  expect(await ui.find({ type: 'Text', text: /sweep · mnemd/ })).toBeDefined()

  await start($, false)
  const runs = board.runs
  await clock.advance(POLL_MS * 3)
  expect(await ui.find({ type: 'Text', text: /sweep · mnemd/ })).toBeUndefined()
  expect(board.runs).toBe(runs)
  await ui.unmount()
})

test('a headless session never reads the board', async ($, on) => {
  const { clock, board } = rig(on)
  await start($, false)
  await clock.advance(POLL_MS * 3)
  expect(board.runs).toBe(0)
})
