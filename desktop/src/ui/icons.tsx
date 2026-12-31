import type { CSSProperties } from 'react'
import { IconAdd } from '@pixilui/icons/react/add'
import { IconAgent } from '@pixilui/icons/react/agent'
import { IconArrowLeft } from '@pixilui/icons/react/arrow-left'
import { IconArrowRight } from '@pixilui/icons/react/arrow-right'
import { IconBlocked } from '@pixilui/icons/react/blocked'
import { IconBlocks } from '@pixilui/icons/react/blocks'
import { IconBookOpen } from '@pixilui/icons/react/book-open'
import { IconChart } from '@pixilui/icons/react/chart'
import { IconCheck } from '@pixilui/icons/react/check'
import { IconChevronUp } from '@pixilui/icons/react/chevron-up'
import { IconClipboardCheck } from '@pixilui/icons/react/clipboard-check'
import { IconClose } from '@pixilui/icons/react/close'
import { IconComments } from '@pixilui/icons/react/comments'
import { IconConnector } from '@pixilui/icons/react/connector'
import { IconContrast } from '@pixilui/icons/react/contrast'
import { IconCursor } from '@pixilui/icons/react/cursor'
import { IconDelete } from '@pixilui/icons/react/delete'
import { IconDone } from '@pixilui/icons/react/done'
import { IconEdit } from '@pixilui/icons/react/edit'
import { IconExternalLink } from '@pixilui/icons/react/external-link'
import { IconFailed } from '@pixilui/icons/react/failed'
import { IconFile } from '@pixilui/icons/react/file'
import { IconFileCopy } from '@pixilui/icons/react/file-copy'
import { IconFlowchart } from '@pixilui/icons/react/flowchart'
import { IconFolderOpen } from '@pixilui/icons/react/folder-open'
import { IconFullscreen } from '@pixilui/icons/react/fullscreen'
import { IconHelp } from '@pixilui/icons/react/help'
import { IconHome } from '@pixilui/icons/react/home'
import { IconSidebar } from '@pixilui/icons/react/sidebar'
import { IconHistory } from '@pixilui/icons/react/history'
import { IconHourglass } from '@pixilui/icons/react/hourglass'
import { IconInbox } from '@pixilui/icons/react/inbox'
import { IconInfo } from '@pixilui/icons/react/info'
import { IconKeyboard } from '@pixilui/icons/react/keyboard'
import { IconLink } from '@pixilui/icons/react/link'
import { IconLoading } from '@pixilui/icons/react/loading'
import { IconLock } from '@pixilui/icons/react/lock'
import { IconMap } from '@pixilui/icons/react/map'
import { IconMinus } from '@pixilui/icons/react/minus'
import { IconMore } from '@pixilui/icons/react/more'
import { IconMove } from '@pixilui/icons/react/move'
import { IconOrgChart } from '@pixilui/icons/react/org-chart'
import { IconPauseCircle } from '@pixilui/icons/react/pause-circle'
import { IconPlay } from '@pixilui/icons/react/play'
import { IconPlayCircle } from '@pixilui/icons/react/play-circle'
import { IconRetry } from '@pixilui/icons/react/retry'
import { IconRedo } from '@pixilui/icons/react/redo'
import { IconSearch } from '@pixilui/icons/react/search'
import { IconServer } from '@pixilui/icons/react/server'
import { IconSettings } from '@pixilui/icons/react/settings'
import { IconShield } from '@pixilui/icons/react/shield'
import { IconShieldUser } from '@pixilui/icons/react/shield-user'
import { IconSignOut } from '@pixilui/icons/react/sign-out'
import { IconTerminal } from '@pixilui/icons/react/terminal'
import { IconUndo } from '@pixilui/icons/react/undo'
import { IconUser } from '@pixilui/icons/react/user'
import { IconWarning } from '@pixilui/icons/react/warning'

const icons = {
  projects: IconFolderOpen,
  runners: IconServer,
  docs: IconBookOpen,
  play: IconPlay,
  file: IconFile,
  shield: IconShield,
  back: IconArrowLeft,
  lock: IconLock,
  home: IconHome,
  sidebar: IconSidebar,
  inbox: IconInbox,
  search: IconSearch,
  runs: IconHistory,
  approvals: IconClipboardCheck,
  new: IconAdd,
  editor: IconFlowchart,
  settings: IconSettings,
  person: IconUser,
  chevronDown: IconChevronUp,
  chevronUp: IconChevronUp,
  undo: IconUndo,
  redo: IconRedo,
  more: IconMore,
  minus: IconMinus,
  plus: IconAdd,
  fit: IconFullscreen,
  layout: IconOrgChart,
  map: IconMap,
  select: IconCursor,
  pan: IconMove,
  comment: IconComments,
  close: IconClose,
  check: IconCheck,
  folder: IconFolderOpen,
  reveal: IconExternalLink,
  pencil: IconEdit,
  copy: IconFileCopy,
  link: IconLink,
  trash: IconDelete,
  connect: IconConnector,
  runFrom: IconPlayCircle,
  refresh: IconRetry,
  arrowLeft: IconArrowLeft,
  logout: IconSignOut,
  chevronRight: IconChevronUp,
  shortcuts: IconKeyboard,
  appearance: IconContrast,
  help: IconHelp,
  about: IconInfo,
  agent: IconAgent,
  shell: IconTerminal,
  gate: IconShield,
  human: IconUser,
  unknown: IconBlocks,
  arrowRight: IconArrowRight,
  error: IconFailed,
  warning: IconWarning,
  ok: IconDone,
  paused: IconPauseCircle,
  approval: IconShieldUser,
  running: IconLoading,
  idle: IconHourglass,
  blocked: IconBlocked,
  chart: IconChart,
}

export type IconName = keyof typeof icons

export function kindIcon(kind: string): IconName {
  switch (kind) {
    case 'agent':
    case 'shell':
    case 'human':
    case 'gate':
      return kind
    default:
      return 'unknown'
  }
}

interface IconProps {
  name: IconName
  size?: number
  width?: number
  color?: string
  className?: string
}

export function Icon({ name, size = 16, width, color, className }: IconProps) {
  const Drawing = icons[name]
  // Keep the 24-unit artwork legible in small status badges.
  const style = {
    '--pxi-stroke': width ?? (size <= 14 ? 2.2 : 1.75),
    rotate: name === 'chevronDown' ? '180deg' : name === 'chevronRight' ? '90deg' : undefined,
    color,
  } as CSSProperties
  return <Drawing size={size} style={style} className={className} aria-hidden="true" focusable="false" still={name === 'running'} />
}
