// The overview, the console's first page: what needs handling, who is on which machine, and what was done over
// the last days, by people and by agents. It belongs to no one function.
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'
import { OverviewPage } from './page'

export const overview: Area = {
  id: 'overview',
  nav: [{ key: 'overview', label: msg('Overview'), path: '/', icon: 'layout-dashboard' }],
  routes: [{ path: '/', render: () => <OverviewPage /> }],
}
