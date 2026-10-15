import { expect, mock, test } from 'claude-code/testing'
import type { Engine } from 'claude-code/testing'
import type { On } from 'claude-code'

// world answers the engine's side: the clock, and each command the mod runs,
// recorded and never started.
function world(on: On) {
  const clock = mock.clock(on)
  const runs: string[][] = []
  on('process.run', ($, e) => (runs.push([...e.argv]), { value: { exitCode: 0, stdout: '', stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }))
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('session.end', ($, e) => ({ sessionId: e.sessionId }))
  on('turn.start', ($, e) => ({ turnId: e.turnId }))
  on('turn.complete', ($, e) => ({ text: e.answer }))
  return { clock, runs }
}

const turn = async ($: Engine, turnId: string) => {
  await $.turn.start({ text: 'go', turnId })
  await $.turn.complete({ answer: 'done', durationMs: 1, isAborted: false, turnId, reason: 'answer' })
}

const end = ($: Engine) => $.session.end({ reason: 'prompt_input_exit', sessionId: 's', resume: { id: 's' } })

test('tidies once the session is quiet, and again at its end without a fetch', async ($, on) => {
  const { clock, runs } = world(on)
  await $.session.start({ cwd: '/repo', surface: 'terminal', isInteractive: true })
  await turn($, 't1')
  await clock.advance(9 * 60_000)
  await turn($, 't2') // a turn inside the quiet time starts it again
  await clock.advance(9 * 60_000)
  expect(runs).toEqual([])
  await clock.advance(60_000)
  expect(runs.length).toBe(1)
  expect(runs[0]?.slice(1)).toEqual(['wrap', '--tidy-only', '--unattended'])
  expect(runs[0]?.[0]).toMatch(/\/bin\/sdlc$/)

  await end($)
  expect(runs.length).toBe(2)
  expect(runs[1]?.join(' ')).toContain('wrap --tidy-only --unattended --no-fetch')
})

test('quietMinutes sets the quiet time', { options: { quietMinutes: 2 } }, async ($, on) => {
  const { clock, runs } = world(on)
  await $.session.start({ cwd: '/repo', surface: 'terminal', isInteractive: true })
  await turn($, 't1')
  await clock.advance(2 * 60_000)
  expect(runs.length).toBe(1)
})

test('a headless session runs no tidy', async ($, on) => {
  const { clock, runs } = world(on)
  await $.session.start({ cwd: '/repo', surface: null, isInteractive: false })
  await turn($, 't1')
  await clock.advance(60 * 60_000)
  await end($)
  expect(runs).toEqual([])
})
