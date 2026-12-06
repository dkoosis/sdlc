// sdlc's mod: while sdlc sweep runs for the session's repo, the band above
// the prompt shows `sdlc status --sweep`, each line painted by its leading
// glyph and each bead id and PR number a link. The engine owns the words:
// this module only paints what that command prints, so a session with no mod
// reads the same lines. It runs the command every POLL_MS, one run at a time,
// in an interactive session alone; a failed run, a missing binary or no
// sweep draws nothing.
import { atom, read, update } from 'claude-code'
import type { EngineInterface as Engine, Register } from 'claude-code'
import type { Board } from '../types'

/** How often the board is read again: often enough to follow a sweep, slow enough to read. */
export const POLL_MS = 5000
/** The first run may build bin/sdlc's engine; later runs take milliseconds. */
const RUN_MS = 60_000

const board = atom({ plugin: 'sdlc', key: 'board' } as const, [] as Board)

export type Paint = { color?: string; bold?: boolean; dimColor?: boolean }
export type Piece = Paint & { text: string; href?: string }

// The house palette (css:cli console.md) as hex: raspberry 168 for the
// gutter alone, warn 179, fail 174, pass 108.
const RASPBERRY = '#d75f87'
const WARN = '#d7af5f'
const FAIL = '#d78787'
const PASS = '#87af87'

// Each leading glyph: how the glyph is painted, and how the rest of its line is.
// Alarms are the only bright lines; what runs is plain, the rest dim.
const PAINT: Record<string, { glyph: Paint; rest: Paint }> = {
  '▌': { glyph: { color: RASPBERRY, bold: true }, rest: { bold: true } },
  '✗': { glyph: { color: FAIL, bold: true }, rest: { color: FAIL, bold: true } },
  '▲': { glyph: { color: WARN, bold: true }, rest: { color: WARN, bold: true } },
  '▣': { glyph: { color: WARN }, rest: {} },
  '☐': { glyph: { color: WARN, dimColor: true }, rest: { dimColor: true } },
  '✓': { glyph: { color: PASS }, rest: { dimColor: true } },
}

/** The board's lines from the command's output: none unless it opens with its header (▌, or ▲ when the sweep has gone quiet), as `sweep: none running` does not. */
export function boardOf(stdout: string): Board {
  const lines = stdout.split('\n').filter(l => l.trim())
  return /^[▌▲] sweep · /.test(lines[0] ?? '') ? lines : []
}

export type Links = { root: string; repoUrl?: string }

/** Where a row's id goes: a bead to strand's page for it, a PR to GitHub; none for anything else. */
export function hrefOf(ref: string, links: Links): string | undefined {
  const pr = /^#(\d+)$/.exec(ref)
  if (pr) return links.repoUrl ? `${links.repoUrl}/pull/${pr[1]}` : undefined
  if (!/^[a-z][a-z0-9-]*-[a-z0-9]+(\.\d+)*$/.test(ref) || !links.root) return undefined
  return `http://127.0.0.1:7777/?repo=${encodeURIComponent(links.root)}&bead=${encodeURIComponent(ref)}`
}

/** One line as its painted pieces: the glyph, the id (a link where it has one), the rest. */
export function piecesOf(line: string, links: Links): Piece[] {
  const paint = PAINT[line.charAt(0)]
  if (!paint) return [{ text: line, dimColor: true }]
  const [, ref = '', rest = ''] = /^. (\S+)(.*)$/.exec(line) ?? []
  const href = line.startsWith('▌') ? undefined : hrefOf(ref, links)
  if (!href) return [{ text: line.charAt(0), ...paint.glyph }, { text: line.slice(1), ...paint.rest }]
  return [{ text: line.charAt(0), ...paint.glyph }, { text: ' ', ...paint.rest }, { text: ref, href, ...paint.rest }, { text: rest, ...paint.rest }]
}

/** An origin remote as its GitHub page, or undefined: git@github.com:o/r.git and https://github.com/o/r(.git) alike. */
export function githubUrl(remote: string): string | undefined {
  const m = /^(?:git@github\.com:|ssh:\/\/git@github\.com\/|https:\/\/github\.com\/)([^/\s]+)\/([^/\s]+?)(\.git)?\/?$/.exec(remote.trim())
  return m ? `https://github.com/${m[1]}/${m[2]}` : undefined
}

let cwd = ''
let links: Links = { root: '' }
let timer: { cancel: () => void } | undefined
let last = ''
// Each session.start's number: a poll or lookup from an earlier one writes nothing and stops.
let session = 0

/** argv's stdout in the session's directory, or null when it fails. */
async function run($: Engine, argv: string[], timeoutMs = 5000): Promise<string | null> {
  return $.process.run(argv, { cwd, env: { NO_COLOR: '1' }, timeoutMs }).then(
    r => (r.exitCode === 0 ? r.stdout : null),
    () => null,
  )
}

/** The repo's main checkout (a worktree counts as it) and its GitHub page, for the links. */
async function locate($: Engine, mine: number): Promise<void> {
  const [common, remote] = await Promise.all([
    run($, ['git', 'rev-parse', '--path-format=absolute', '--git-common-dir']),
    run($, ['git', 'remote', 'get-url', 'origin']),
  ])
  if (mine !== session) return
  links = { root: common?.trim().replace(/\/\.git\/?$/, '') ?? '', repoUrl: remote === null ? undefined : githubUrl(remote) }
}

/** Reads the board once and redraws it when it changed; then waits POLL_MS for the next, one run at a time. */
async function poll($: Engine, mine: number): Promise<void> {
  if (mine !== session) return
  const out = await run($, [`${$.plugin.root}/bin/sdlc`, 'status', '--sweep'], RUN_MS)
  if (mine !== session) return
  const lines = out === null ? [] : boardOf(out)
  const text = lines.join('\n')
  if (text !== last) {
    last = text
    await update($, board, () => lines)
  }
  if (mine === session) timer = $.clock.after(POLL_MS, () => void poll($, mine).catch(() => {}))
}

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    const mine = ++session
    timer?.cancel()
    timer = undefined
    cwd = e.cwd
    last = ''
    // A new session starts blank: the last one's sweep is not this one's.
    await update($, board, () => []).catch(() => {})
    if (e.isInteractive)
      void (async () => {
        await locate($, mine)
        await poll($, mine)
      })().catch(() => {})
    return next(e)
  })

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    const lines = await read($, board)
    if (e.props.hasSurvey || lines.length === 0) return next(e)
    const { Box, Text, Link } = $.ui.resolve(e)
    const piece = (p: Piece) =>
      p.href ? (
        // Link takes only href and label: its row's paint comes from a Text around it.
        <Text color={p.color} bold={p.bold} dimColor={p.dimColor}>
          <Link href={p.href}>{p.text}</Link>
        </Text>
      ) : (
        <Text color={p.color} bold={p.bold} dimColor={p.dimColor}>
          {p.text}
        </Text>
      )
    return (
      <Box flexDirection="column">
        {lines.map(line => (
          // An alarm's reason shows whole; a calm row is cut to its line.
          <Text wrap={/^[✗▲]/.test(line) ? 'wrap' : 'truncate-end'}>{piecesOf(line, links).map(piece)}</Text>
        ))}
      </Box>
    )
  })
}
