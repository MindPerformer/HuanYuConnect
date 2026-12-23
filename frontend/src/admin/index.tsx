import { useTranslation } from 'react-i18next'
import { useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import {
  ArrowUpRight,
  Ban,
  FileClock,
  FileInput,
  LayoutGrid,
  Settings2,
  ShieldCheck,
  Shirt,
  Users,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Groups } from './Groups'
import { Players } from './Players'
import { Migrations } from './Migrations'
import { Skins } from './Skins'
import { AdminSettings } from './Settings'
import {
  can,
  Denied,
  Page,
  Panel,
  Popup,
  Status,
  useAdminQuery,
  useDate,
  useList,
  type AdminProps,
  type ListResult,
} from './shared'

type Entry = {
  id: number
  actor: string
  action: string
  target: string
  ip: string
  createdAt: string
  detail: string
}
function shortTarget(value: string) {
  if (!value) return value
  return /^[0-9a-f]{20,}$/i.test(value) ? `${value.slice(0, 8)}…${value.slice(-6)}` : value
}
function Entries({ items }: { items: Entry[] }) {
  const { t } = useTranslation('admin'),
    date = useDate()
  const [entry, setEntry] = useState<Entry>()
  const actions: Record<string, string> = {
    'players.create': t('audit.createdPlayer'),
    'players.access': t('audit.changedAccess'),
    'players.username': t('audit.renamedPlayer'),
    'players.email': t('audit.changedEmail'),
    'players.password': t('audit.resetPassword'),
    'players.bannedUntil': t('audit.updatedBan'),
    'players.resetCooldown': t('audit.resetCooldowns'),
    'players.revoke': t('audit.revokedSessions'),
    'groups.create': t('audit.createdGroup'),
    'groups.edit': t('audit.editedGroup'),
    'groups.delete': t('audit.deletedGroup'),
    'migration.create': t('audit.createdBatch'),
    'migration.preview': t('audit.previewedBatch'),
    'migration.execute': t('audit.executedBatch'),
    'settings.edit': t('audit.updatedSettings'),
    'settings.mail.test': t('audit.sentEmail'),
    'settings.sentinel.test': t('audit.testedSentinel'),
    'skin.cleanup': t('audit.cleanedSkins'),
    'skin.block': t('audit.skinStatus'),
    'skin.PUT': t('audit.appliedSkin'),
    'skin.DELETE': t('audit.removedSkin'),
    'skin.PUT.bypass': t('audit.appliedWithBypass'),
    'skin.DELETE.bypass': t('audit.removedWithBypass'),
    'skin.block.true': t('audit.blockedSkin'),
    'skin.block.false': t('audit.unblockedSkin'),
  }
  return (
    <>
      <ul className="divide-y">
        {items.map((item) => (
          <li key={item.id}>
            <button
              type="button"
              className="flex w-full items-center gap-3 rounded-md px-2 py-2.5 text-left transition-colors hover:bg-muted/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              onClick={() => setEntry(item)}
            >
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-sm font-medium">{actions[item.action] || t('audit.unknown')}</span>
                <span
                  className="truncate font-mono text-xs text-muted-foreground"
                  title={`${item.actor} → ${item.target || t('shared.unavailable')}`}
                >
                  {t('audit.actorTarget', {
                    actor: item.actor,
                    target: shortTarget(item.target) || t('shared.unavailable'),
                  })}
                </span>
              </span>
              <span className="hidden shrink-0 text-xs tabular-nums text-muted-foreground sm:inline">
                {date(item.createdAt)}
              </span>
              <ArrowUpRight className="size-4 shrink-0 text-muted-foreground" />
            </button>
          </li>
        ))}
      </ul>
      {entry && (
        <Popup
          title={actions[entry.action] || t('audit.unknown')}
          description={t('audit.entry', { id: entry.id, date: date(entry.createdAt), action: entry.action })}
          close={() => setEntry(undefined)}
        >
          <dl className="space-y-3 text-sm">
            {[
              [t('audit.actor'), entry.actor],
              [t('audit.target'), entry.target],
              [t('audit.ip'), entry.ip],
              [t('audit.details'), entry.detail],
            ].map(([key, value]) => (
              <div key={key}>
                <dt className="mb-1 text-muted-foreground">{key}</dt>
                <dd className="whitespace-pre-wrap break-all">{value || t('shared.unavailable')}</dd>
              </div>
            ))}
          </dl>
        </Popup>
      )}
    </>
  )
}
function Audit({ user }: AdminProps) {
  const { t } = useTranslation('admin'),
    list = useList()
  const allowed = can(user, 'audit.read')
  const query = useAdminQuery<ListResult<Entry>>(`/audit?offset=${list.offset}&limit=20`, allowed)
  return (
    <Page title={t('audit.title')} subtitle={t('audit.subtitle')}>
      {allowed ? (
        <Panel>
          <Status query={query} empty={!query.data?.items?.length}>
            <Entries items={query.data?.items ?? []} />
          </Status>
          {list.pages(query.data?.total)}
        </Panel>
      ) : (
        <Denied />
      )}
    </Page>
  )
}
function Overview({ user }: AdminProps) {
  const { t, i18n } = useTranslation('admin')
  const allowed = can(user, 'overview.read'),
    audit = can(user, 'audit.read')
  const stats = useAdminQuery<{ players: number; banned: number; skins: number; groups: number }>(
    '/stats',
    allowed,
  )
  const recent = useAdminQuery<ListResult<Entry>>('/audit?offset=0&limit=5', audit)
  const metrics = [
    { title: t('overview.playerCount'), value: stats.data?.players, Icon: Users, alert: false },
    {
      title: t('overview.bannedCount'),
      value: stats.data?.banned,
      Icon: Ban,
      alert: (stats.data?.banned ?? 0) > 0,
    },
    { title: t('overview.skinCount'), value: stats.data?.skins, Icon: Shirt, alert: false },
    { title: t('overview.groupCount'), value: stats.data?.groups, Icon: ShieldCheck, alert: false },
  ]
  const links = [
    {
      path: 'players',
      title: t('overview.players'),
      Icon: Users,
      allowed: can(user, 'players.read') || can(user, 'players.create'),
    },
    {
      path: 'groups',
      title: t('overview.groups'),
      Icon: ShieldCheck,
      allowed: can(user, 'groups.read'),
    },
    {
      path: 'migrations',
      title: t('overview.migration'),
      Icon: FileInput,
      allowed: can(user, 'migration.preview'),
    },
    {
      path: 'skins',
      title: t('overview.skins'),
      Icon: Shirt,
      allowed: can(user, 'skins.read') || can(user, 'skins.cleanup'),
    },
    {
      path: 'settings',
      title: t('overview.settings'),
      Icon: Settings2,
      allowed: ['general', 'storage', 'security'].some((p) => can(user, 'settings.' + p)),
    },
    { path: 'audit', title: t('overview.audit'), Icon: FileClock, allowed: audit },
  ].filter((link) => link.allowed)
  return (
    <Page
      title={t('overview.titleOverview')}
      subtitle={t('overview.subtitleOverview')}
      action={
        <Badge variant="secondary">
          <ShieldCheck />
          {user.username}
        </Badge>
      }
    >
      {allowed && (
        <Status query={stats}>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            {metrics.map(({ title, value, Icon, alert }) => (
              <Card key={title} className="gap-0 py-4">
                <CardContent className="space-y-2 px-4 sm:px-5">
                  <div className="flex items-center justify-between gap-2 text-xs font-medium text-muted-foreground">
                    <span className="truncate">{title}</span>
                    <span
                      className={`grid size-7 shrink-0 place-content-center rounded-md border ${
                        alert ? 'border-destructive/30 bg-destructive/10 text-destructive' : 'bg-muted/60 text-muted-foreground'
                      }`}
                    >
                      <Icon className="size-3.5" />
                    </span>
                  </div>
                  <p
                    className={`text-2xl font-semibold tracking-tight tabular-nums sm:text-3xl ${
                      alert ? 'text-destructive' : ''
                    }`}
                  >
                    {value?.toLocaleString(i18n.language)}
                  </p>
                </CardContent>
              </Card>
            ))}
          </div>
        </Status>
      )}
      <div className={`grid items-start gap-5 ${audit ? 'lg:grid-cols-[1.1fr_1.5fr]' : ''}`}>
        {links.length > 0 && (
          <Panel
            title={
              <>
                <LayoutGrid className="size-4 text-muted-foreground" />
                {t('overview.quickAccess')}
              </>
            }
          >
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {links.map(({ title, Icon, path }) => (
                <Link
                  key={path}
                  to={`/admin/${path}`}
                  className="group flex items-center gap-2.5 rounded-lg border bg-card px-3 py-2.5 text-sm font-medium transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <Icon className="size-4 shrink-0 text-muted-foreground group-hover:text-foreground" />
                  <span className="min-w-0 flex-1 truncate">{title}</span>
                  <ArrowUpRight className="size-3.5 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:-translate-y-0.5" />
                </Link>
              ))}
            </div>
          </Panel>
        )}
        {audit && (
          <Panel
            title={
              <>
                <FileClock className="size-4 text-muted-foreground" />
                {t('overview.recent')}
              </>
            }
          >
            <Status query={recent} empty={!recent.data?.items?.length}>
              <Entries items={recent.data?.items ?? []} />
            </Status>
          </Panel>
        )}
        {!allowed && !links.length && <Denied />}
      </div>
    </Page>
  )
}
export default function Admin({ user }: AdminProps) {
  const { pathname } = useLocation()
  switch (pathname.replace(/\/$/, '')) {
    case '/admin/players':
      return <Players user={user} />
    case '/admin/groups':
      return <Groups user={user} />
    case '/admin/migrations':
      return <Migrations user={user} />
    case '/admin/skins':
      return <Skins user={user} />
    case '/admin/settings':
      return <AdminSettings user={user} />
    case '/admin/audit':
      return <Audit user={user} />
    default:
      return <Overview user={user} />
  }
}
