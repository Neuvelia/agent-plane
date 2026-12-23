/**
 * A POSIX-written path as an absolute path of the host. Windows accepts only a
 * drive or UNC path (electron/capabilities.cjs, isAbsolutePath), so it gets a
 * drive there, and backslashes, as the native dialog returns.
 */
export const absPath = (posix: string) => (process.platform === 'win32' ? `C:${posix.replaceAll('/', '\\')}` : posix)
