export function downloadToolset(version: string): Promise<{ mksquashfs: string }>
export function prepare(destination: string, download: (version: string) => Promise<{ mksquashfs: string }>): Promise<void>
