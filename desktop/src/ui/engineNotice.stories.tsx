import type { Meta, StoryObj } from '@storybook/react-vite'
import { EngineNotice } from './engineNotice'

const meta: Meta<typeof EngineNotice> = { title: 'UI/Engine notice', component: EngineNotice, args: { busy: false, failed: false, graphOpen: false, onRestart: () => undefined } }
export default meta
type S = StoryObj<typeof EngineNotice>

export const Stopped: S = {}
export const StoppedWithGraphOpen: S = { args: { graphOpen: true } }
export const Restarting: S = { args: { busy: true } }
export const RestartFailed: S = { args: { failed: true } }
