// The field of a new entry is emptied when the engine takes it, unless it holds something else by then:
// the answer can come after the next entry was begun (#548).

/** A state update that empties a field still holding `submitted`. */
export const clearSubmitted =
  (submitted: string) =>
  (current: string): string =>
    current === submitted ? '' : current
