/** The lines `sdlc status --sweep` printed for a running sweep, one per row of the band; empty when none runs. */
export type Board = string[]

declare module 'claude-code' {
  interface PluginState {
    sdlc: { board: Board }
  }
}
