import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import App from '../App'
import { markWelcomeDone } from '../capabilities'
import type { EngineStateName } from '../types'
import { StartupLoader } from './startupLoader'

const meta: Meta<typeof StartupLoader> = { title: 'UI/Startup loader', component: StartupLoader, parameters: { layout: 'fullscreen' }, args: { phase: 'shown' } }
export default meta
type S = StoryObj<typeof StartupLoader>

export const Connecting: S = {}
export const Covering: S = { args: { phase: 'covering' } }
export const Uncovering: S = { args: { phase: 'leaving' } }

/** The whole first start over the real app: the engine answers `starting`, then runs. Remount to replay. */
function StartingApp() {
  useState(() => {
    window.tarmind.engineState = async () => 'starting'
    window.tarmind.onEngineState = (listener: (state: EngineStateName) => void) => {
      const id = setTimeout(() => listener('running'), 1000)
      return () => clearTimeout(id)
    }
  })
  return (
    <div style={{ height: '100vh', flex: 1 }}>
      <App />
    </div>
  )
}
export const FirstStart: S = { parameters: { bleed: true }, beforeEach: () => markWelcomeDone(), render: () => <StartingApp /> }
