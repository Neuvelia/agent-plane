import type { RunExportResult } from '../src/types'

export interface ExportResponse {
  status: number
  arrayBuffer(): Promise<ArrayBuffer>
  json(): Promise<unknown>
}

export interface RunExporterDeps {
  endpoint: () => Promise<{ base: string; token: string } | null>
  fetch: (url: string, init: { headers: Record<string, string> }) => Promise<ExportResponse>
  showSave: (options: { title: string; defaultPath: string; filters: { name: string; extensions: string[] }[] }) => Promise<{ canceled: boolean; filePath?: string }>
  storeDir: string
}

export function createRunExporter(deps: RunExporterDeps): {
  save: (runId: unknown, format: unknown) => Promise<RunExportResult>
}
