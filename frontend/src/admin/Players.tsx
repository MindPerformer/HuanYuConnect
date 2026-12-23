import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { lazy, Suspense, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronRight, History, UserPlus, X } from 'lucide-react'
import { api, type User } from '@/api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Access, type Player, type GroupList } from './Groups'
import {
  can,
  Denied,
  Field,
  Page,
  Panel,
  Popup,
  Status,
  useAction,
  useAdminQuery,
  useDate,
  useList,
  type AdminProps,
  type ListResult,
} from './shared'

const SkinEditor = lazy(() => import('@/Skin').then((m) => ({ default: m.SkinEditor })))
const banned = (player: User) => player.bannedUntil && Date.parse(player.bannedUntil) > Date.now()
function AccountStatus({ player }: { player: User }) {
  const { t } = useTranslation('admin')
  if (banned(player)) return <Badge variant="destructive">{t('players.banned')}</Badge>
  if (player.mustChange) return <Badge variant="outline">{t('players.changeRequired')}</Badge>
  return <Badge variant="secondary">{t('players.active')}</Badge>
}
function Username({ value }: { value?: string }) {
  const { t } = useTranslation('admin')
  return (
    <Field id="player-name" label={t('players.profileName')}>
      <Input
        id="player-name"
        name="username"
        defaultValue={value}
        required
        pattern="[a-zA-Z0-9_]{3,16}"
        title={t('players.nameRules')}
        autoComplete="off"
      />
    </Field>
  )
}
function Password() {
  const { t } = useTranslation('admin')
  return (
    <Field id="player-password" label={t('players.password')}>
      <Input
        id="player-password"
        name="password"
        type="password"
        required
        minLength={8}
        maxLength={128}
        autoComplete="new-password"
      />
    </Field>
  )
}
function Create({ close }: { close: () => void }) {
  const { t } = useTranslation('admin')
  const create = useAction(
    (fields: FormData) =>
      api<User>('/admin/players', { method: 'POST', body: JSON.stringify(Object.fromEntries(fields)) }),
    close,
  )
  return (
    <Popup title={t('players.createPlayer')} close={close}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          create.mutate(new FormData(e.currentTarget))
        }}
      >
        <Username />
        <Password />
        <DialogFooter>
          <Button type="button" variant="outline" disabled={create.isPending} onClick={close}>
            {t('common:cancel')}
          </Button>
          <Button disabled={create.isPending}>{t('players.createAccount')}</Button>
        </DialogFooter>
      </form>
    </Popup>
  )
}
function actions(t: TFunction<'admin'>) {
  return {
    username: ['players.edit', t('players.rename'), t('players.renameNotice')],
    resetCooldown: ['players.cooldown', t('players.resetCooldowns'), t('players.cooldownNotice')],
    password: ['players.password', t('players.resetPassword'), t('players.resetNotice')],
    revoke: ['players.revoke', t('players.signOut'), t('players.signOutNotice')],
    ban: ['players.ban', t('players.ban'), t('players.banNotice')],
    unban: ['players.ban', t('players.unban'), t('players.unbanNotice')],
  }
}
type Action = keyof ReturnType<typeof actions>
function Account({ user, player }: AdminProps & { player: Player }) {
  const { t } = useTranslation('admin'),
    date = useDate(),
    client = useQueryClient()
  const [action, setAction] = useState<Action>()
  const titles = actions(t)
  const update = useAction(
    (fields: FormData) => {
      const patch =
        action === 'ban'
          ? { bannedUntil: new Date(String(fields.get('until'))).toISOString() }
          : action === 'unban'
            ? { bannedUntil: null }
            : action === 'revoke' || action === 'resetCooldown'
              ? { [action]: true }
              : Object.fromEntries(fields)
      return api(`/admin/players/${player.id}`, { method: 'PATCH', body: JSON.stringify(patch) })
    },
    () => {
      setAction(undefined)
      void client.invalidateQueries({ queryKey: ['skin', player.id] })
    },
  )
  const data = [
    [t('players.accountId'), t('players.identifier', { id: player.id })],
    [t('players.created'), date(player.createdAt)],
    [t('players.twoFactor'), player.mfa ? t('players.enabled') : t('players.disabled')],
    [t('players.lastRename'), date(player.renamedAt)],
    [t('players.lastSkin'), date(player.skinAt)],
  ]
  if (banned(player)) data.push([t('players.bannedUntil'), date(player.bannedUntil)])
  const editable =
    !player.root &&
    player.id !== user.id &&
    (user.root || (player.permissions ?? []).every((p) => can(user, p)))
  const visible = (Object.keys(titles) as Action[]).filter(
    (key) => can(user, titles[key][0]) && key !== (banned(player) ? 'ban' : 'unban'),
  )
  return (
    <div className="space-y-5 py-3">
      <dl className="grid gap-4 text-sm sm:grid-cols-2">
        {data.map(([key, value]) => (
          <div key={key}>
            <dt className="mb-1 text-muted-foreground">{key}</dt>
            <dd className="break-words font-medium">{value}</dd>
          </div>
        ))}
      </dl>
      {editable && !!visible.length && (
        <>
          <Separator />
          <div className="flex flex-wrap gap-2">
            {visible.map((key) => (
              <Button
                key={key}
                size="sm"
                variant={key === 'ban' ? 'destructive' : 'outline'}
                onClick={() => setAction(key)}
              >
                {titles[key][1]}
              </Button>
            ))}
          </div>
        </>
      )}
      <Separator />
      <h3 className="flex items-center gap-2 text-sm font-medium">
        <History className="size-4" />
        {t('players.history')}
      </h3>
      <ul className="space-y-2 text-sm">
        {player.history?.length ? (
          player.history.map(({ name, changedAt }) => (
            <li key={changedAt + name} className="flex flex-wrap justify-between gap-2">
              <span>{name}</span>
              <time className="text-muted-foreground">{date(changedAt)}</time>
            </li>
          ))
        ) : (
          <li className="text-muted-foreground">{t('players.noNames')}</li>
        )}
      </ul>
      {action && (
        <Popup
          title={t('players.actionTitle', { action: titles[action][1], name: player.username })}
          description={titles[action][2]}
          close={() => setAction(undefined)}
        >
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              update.mutate(new FormData(e.currentTarget))
            }}
          >
            {action === 'username' && <Username value={player.username} />}
            {action === 'password' && <Password />}
            {action === 'ban' && (
              <Field id="until" label={t('players.banUntil')}>
                <Input
                  type="datetime-local"
                  id="until"
                  name="until"
                  required
                  min={new Date(Date.now() - new Date().getTimezoneOffset() * 60000 + 60000)
                    .toISOString()
                    .slice(0, 16)}
                />
              </Field>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={update.isPending}
                onClick={() => setAction(undefined)}
              >
                {t('common:cancel')}
              </Button>
              <Button
                variant={['ban', 'revoke', 'password'].includes(action) ? 'destructive' : 'default'}
                disabled={update.isPending}
              >
                {t('players.confirm')}
              </Button>
            </DialogFooter>
          </form>
        </Popup>
      )}
    </div>
  )
}
function Detail({
  user,
  id,
  close,
  access,
}: AdminProps & { id: number; close: () => void; access: boolean }) {
  const { t } = useTranslation('admin')
  const query = useAdminQuery<Player>(`/players/${id}`)
  const player = query.data
  const manageSkin =
    can(user, 'skins.manage') &&
    id !== user.id &&
    !player?.root &&
    player?.permissions.every((p) => can(user, p))
  return (
    <Popup
      wide
      title={
        player ? (
          <span className="flex flex-wrap items-center gap-2">
            {player.username}
            <AccountStatus player={player} />
          </span>
        ) : (
          t('players.identifier', { id })
        )
      }
      description={player?.uuid}
      close={close}
    >
      <Status query={query}>
        {player && (
          <Tabs defaultValue={access ? 'access' : 'account'} className="min-w-0">
            <TabsList className="max-w-full">
              <TabsTrigger value="account">{t('players.account')}</TabsTrigger>
              <TabsTrigger value="access">{t('players.access')}</TabsTrigger>
              {manageSkin && <TabsTrigger value="skin">{t('players.skin')}</TabsTrigger>}
            </TabsList>
            <TabsContent value="account">
              <Account user={user} player={player} />
            </TabsContent>
            <TabsContent value="access">
              <Access key={JSON.stringify([player.direct, player.groups])} user={user} player={player} />
            </TabsContent>
            {manageSkin && (
              <TabsContent value="skin">
                <Suspense fallback={t('players.loading')}>
                  <SkinEditor accountId={id} />
                </Suspense>
              </TabsContent>
            )}
          </Tabs>
        )}
      </Status>
    </Popup>
  )
}
export function Players({ user }: AdminProps) {
  const { t } = useTranslation('admin'),
    list = useList()
  const [params, setParams] = useSearchParams()
  const group = Number(params.get('group')),
    id = Number(params.get('id'))
  const [create, setCreate] = useState(false)
  const allowed = can(user, 'players.read')
  const groups = useAdminQuery<GroupList>('/groups', !!group && can(user, 'groups.read'))
  const groupName = groups.data?.items?.find((item) => item.id === group)?.name
  const query = useAdminQuery<ListResult<User>>(
    `/players?${list.params}${group ? `&group=${group}` : ''}`,
    allowed,
  )
  function select(value?: number) {
    const next = new URLSearchParams(params)
    if (value) next.set('id', String(value))
    else next.delete('id')
    setParams(next, { replace: !value })
  }
  return (
    <Page
      title={t('players.title')}
      subtitle={t('players.subtitle')}
      action={
        can(user, 'players.create') && (
          <Button onClick={() => setCreate(true)}>
            <UserPlus />
            {t('players.newPlayer')}
          </Button>
        )
      }
    >
      {!allowed ? (
        <Denied />
      ) : (
        <Panel>
          {!!group && (
            <div className="flex flex-wrap items-center gap-2">
              <Button asChild variant="secondary" size="sm">
                <Link to="/admin/players">
                  {t('players.group', { name: groupName || t('players.identifier', { id: group }) })}
                  <X />
                </Link>
              </Button>
              <span className="text-sm text-muted-foreground">{t('players.membershipHint')}</span>
            </div>
          )}
          {list.search(t('players.search'))}
          <Status query={query} empty={!query.data?.items?.length}>
            <div className="hidden overflow-hidden rounded-lg border md:block">
              <Table>
                <TableHeader className="bg-muted/40">
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="px-4">{t('players.profileName')}</TableHead>
                    <TableHead className="px-3">ID</TableHead>
                    <TableHead className="px-3">UUID</TableHead>
                    <TableHead className="px-3">{t('players.account')}</TableHead>
                    <TableHead className="w-10 px-2" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {query.data?.items?.map((player) => (
                    <TableRow
                      key={player.id}
                      className="cursor-pointer"
                      onClick={() => select(player.id)}
                    >
                      <TableCell className="px-4 py-2.5">
                        <button
                          type="button"
                          className="flex items-center gap-2.5 rounded-sm text-left font-medium hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                          onClick={(e) => {
                            e.stopPropagation()
                            select(player.id)
                          }}
                        >
                          <span className="flex size-8 shrink-0 items-center justify-center rounded-md border bg-muted font-mono text-xs font-semibold">
                            {player.username[0]?.toUpperCase()}
                          </span>
                          <span className="truncate">{player.username}</span>
                        </button>
                      </TableCell>
                      <TableCell className="px-3 font-mono text-xs tabular-nums text-muted-foreground">
                        #{player.id}
                      </TableCell>
                      <TableCell className="max-w-xs truncate px-3 font-mono text-xs text-muted-foreground">
                        {player.uuid}
                      </TableCell>
                      <TableCell className="px-3">
                        <AccountStatus player={player} />
                      </TableCell>
                      <TableCell className="px-2 text-right">
                        <ChevronRight className="inline-block size-4 text-muted-foreground" />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <ul className="divide-y md:hidden">
              {query.data?.items?.map((player) => (
                <li key={player.id}>
                  <button
                    type="button"
                    className="flex w-full items-center gap-3 rounded-md py-3 text-left transition-colors hover:bg-muted/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    onClick={() => select(player.id)}
                  >
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-md border bg-muted font-mono text-xs font-semibold">
                      {player.username[0]?.toUpperCase()}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-semibold">{player.username}</span>
                      <span className="block truncate font-mono text-xs text-muted-foreground">
                        {t('players.summary', { id: player.id, identity: player.uuid })}
                      </span>
                    </span>
                    <AccountStatus player={player} />
                    <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
                  </button>
                </li>
              ))}
            </ul>
          </Status>
          {list.pages(query.data?.total)}
        </Panel>
      )}
      {create && <Create close={() => setCreate(false)} />}
      {allowed && id > 0 && <Detail key={id} user={user} id={id} access={!!group} close={() => select()} />}
    </Page>
  )
}
