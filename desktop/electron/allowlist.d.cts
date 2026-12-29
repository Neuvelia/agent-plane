export function isAllowed(method: unknown, requestPath: unknown): boolean
export function isBodyAllowed(method: unknown, requestPath: unknown, body: unknown): boolean
/** The id pattern (no anchors) of every route parameter the renderer may name. */
export const ID: string
export declare function startsRun(method: string, requestPath: string): boolean
