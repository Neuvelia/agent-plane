import { useI18n } from '../i18n/context'
import { profileInitials, useProfileName } from '../profileName'
import { Icon } from './icons'

// F2.5h: what the sidebar row and the profile menu show for the local profile.

/** The name to show (the neutral "Local user" when none is set) and the avatar text. */
export function useProfileDisplay(): { name: string; shown: string; initials: string } {
  const { t } = useI18n()
  const { name } = useProfileName()
  return { name, shown: name || t('profile.localUser'), initials: profileInitials(name) }
}

/** Initials of the name, or a generic person icon when none is set. Decorative: the name is beside it. */
export function AvatarFace({ initials }: { initials: string }) {
  return initials ? <>{initials}</> : <Icon name="person" size={14} />
}
