type Write = (text: string) => Promise<void>

/** copyDisplayed writes exactly the displayed text; it reports failure instead of throwing. */
export async function copyDisplayed(text: string, write: Write = (s) => navigator.clipboard.writeText(s)): Promise<boolean> {
  try {
    await write(text)
    return true
  } catch {
    return false
  }
}
