import type { BillingProvider } from '../src/types'

export const BILLING_PAGES: Readonly<Record<BillingProvider, string>>
export function createBillingLinks(deps: { openExternal: (address: string) => Promise<void> }): {
  open: (provider: unknown) => Promise<boolean>
}
