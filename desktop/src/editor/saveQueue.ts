// Saves asked for while another one is unfinished (#547). A save first waits
// for the changes on their way and then writes. Until it writes, asking again
// is the same save. Once it writes, the text it sends is fixed: a save asked
// for from then on takes its turn after it, so newer text is saved too and two
// writes never start from the same file hash.

export interface SaveQueue {
  /**
   * Resolves true when the file of `grant` holds the text to save. `save` calls `begin` when it stops
   * waiting and reads the text; `again` tells that it follows a save that just succeeded.
   */
  run: (grant: string, save: (begin: () => void, again: boolean) => Promise<boolean>) => Promise<boolean>
}

export function createSaveQueue(): SaveQueue {
  let last: { grant: string; writing: boolean; done: Promise<boolean> } | null = null
  return {
    run: (grant, save) => {
      const earlier = last?.grant === grant ? last : null
      if (earlier && !earlier.writing) return earlier.done
      const mine = { grant, writing: false, done: Promise.resolve(false) }
      last = mine
      const turn = async () => {
        // A refused write is on screen already; the next one would meet the same file.
        if (earlier && !(await earlier.done)) return false
        return save(() => void (mine.writing = true), earlier !== null)
      }
      mine.done = turn().finally(() => {
        if (last === mine) last = null
      })
      return mine.done
    },
  }
}
