export const shippedDevDependencies: string[]
export function packageProblems(packages: { name: string; license?: string }[]): string[]
export function textProblems(texts: { name: string; text: string }[]): string[]
export function fontProblems(files: string[]): string[]
