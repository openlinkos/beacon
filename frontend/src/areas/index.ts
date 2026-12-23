// The console's areas, each in its own module with its routes, navigation items and palette
// providers (lib/router.tsx says how). Routes are matched in this order; the navigation's groups have
// a fixed order of their own (shell.tsx).
import { access } from './access'
import { monitoring } from './monitoring'
import { overview } from './overview'
import { platform } from './platform'
import { vault } from './vault'
import type { Area } from '../lib/router'

export const areas: Area[] = [overview, platform, monitoring, access, vault]
