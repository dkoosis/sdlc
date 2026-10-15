import type { Register } from 'claude-code'

// tidy runs `sdlc wrap --tidy-only --unattended` once the session has been
// quiet for quietMinutes after a turn, and again at the session's end. A
// headless session (claude -p, the SDK) runs none.
export const register: Register = (on, options) => {
  const quietMs = Number(options.quietMinutes ?? 10) * 60_000
  let isInteractive = false
  let timer: { cancel: () => void } | undefined

  on('session.start', ($, e, next) => {
    isInteractive = e.isInteractive
    return next(e)
  })

  on('turn.start', ($, e, next) => {
    timer?.cancel()
    timer = undefined
    return next(e)
  })

  on('turn.complete', ($, e, next) => {
    timer?.cancel()
    timer = isInteractive
      ? $.clock.after(quietMs, async () => {
          timer = undefined
          await $.process.run([`${$.plugin.root}/bin/sdlc`, 'wrap', '--tidy-only', '--unattended'], { timeoutMs: 300_000 })
        })
      : undefined
    return next(e)
  })

  // The end shares one short budget with every mod, so the tidy is let go
  // of: it fetches nothing and runs on after the session is gone.
  on('session.end', async ($, e, next) => {
    timer?.cancel()
    if (isInteractive) {
      await $.process.run(
        ['sh', '-c', 'nohup "$0" wrap --tidy-only --unattended --no-fetch </dev/null >/dev/null 2>&1 &', `${$.plugin.root}/bin/sdlc`],
        { timeoutMs: Math.max(1, next.budget.remainingMs - 200) },
      ).catch(() => undefined)
    }
    return next(e)
  })
}
