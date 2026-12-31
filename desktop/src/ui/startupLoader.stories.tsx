import type { Meta, StoryObj } from '@storybook/react-vite'
import { StartupLoader } from './startupLoader'

const meta: Meta<typeof StartupLoader> = { title: 'UI/Startup loader', component: StartupLoader, parameters: { layout: 'fullscreen' }, args: { leaving: false } }
export default meta
type S = StoryObj<typeof StartupLoader>

export const Connecting: S = {}
export const FadingOut: S = { args: { leaving: true } }
