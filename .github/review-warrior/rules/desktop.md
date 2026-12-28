---
include:
  - "desktop/**"
---

# Desktop shell

- The desktop UI observes and steers runs through the loopback API only. It never schedules, retries or decides state; logic of that kind in the renderer or Electron main process is a P1.
- The renderer makes no network requests beyond the local sidecar API.
- Electron security: no `nodeIntegration` in the renderer, context isolation stays on, IPC channels validate their input.
- User-visible text is English only (ADR-0090) and lives in `desktop/src/i18n/en.ts`; a hard-coded string in a component is a P3, and so is a second language or a language choice.
- Recorded values and diffs are untrusted text: render them as text, never as HTML.
