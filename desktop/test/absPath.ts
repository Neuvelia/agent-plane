/**
 * A POSIX-written path as an absolute path of the host. Windows accepts only a
 * drive or UNC path (electron/capabilities.cjs, isAbsolutePath), so it gets a
 * drive there. Forward slashes stay, so the text still contains `posix`.
 */
export const absPath = (posix: string) => (process.platform === 'win32' ? `C:${posix}` : posix)
