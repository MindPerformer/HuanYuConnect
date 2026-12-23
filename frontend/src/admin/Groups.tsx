import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Pencil, Plus, Trash2, Users } from 'lucide-react'
import { api, type User } from '@/api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogFooter } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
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
  type AdminProps,
} from './shared'

export type Group = { id: number; name: string; permissions: string[]; members: number }
export type GroupList = { items: Group[]; permissions: string[] }
export type Player = User & {
  history: { name: string; changedAt: string }[]
  direct: string[]
  groups: number[]
}

function labels(t: TFunction<'admin'>): Record<string, string> {
  return {
    overview: t('groups.areaOverview'),
    players: t('groups.areaPlayers'),
    groups: t('groups.areaGroups'),
    permissions: t('groups.areaPermissions'),
    audit: t('groups.areaAudit'),
    settings: t('groups.areaSettings'),
    skins: t('groups.areaSkins'),
    migration: t('groups.areaMigration'),
    read: t('groups.read'),
    create: t('groups.create'),
    edit: t('groups.edit'),
    delete: t('groups.delete'),
    'groups.assign': t('groups.assignMembers'),
    'permissions.assign': t('groups.directGrant'),
    'players.password': t('groups.password'),
    'players.ban': t('groups.ban'),
    'players.revoke': t('groups.revoke'),
    'players.cooldown': t('groups.cooldown'),
    'settings.general': t('groups.general'),
    'settings.security': t('groups.security'),
    'settings.storage': t('groups.storage'),
    'skins.manage': t('groups.manageSkins'),
    'skins.cleanup': t('groups.cleanupSkins'),
    'skins.bypass': t('groups.bypassSkins'),
    'migration.preview': t('groups.preview'),
    'migration.execute': t('groups.execute'),
  }
}
function permissionName(t: TFunction<'admin'>, text: Record<string, string>, code: string) {
  const [area, operation] = code.split('.')
  const action = text[code] || text[operation]
  if (!text[area] || !action) return t('groups.unknownPermission', { code })
  return t('groups.permission', { area: text[area], action })
}
function change<T>(values: T[], value: T) {
  return values.includes(value) ? values.filter((v) => v !== value) : [...values, value]
}
function inScope(user: User, permissions: string[]) {
  return (permissions ?? []).every((p) => can(user, p))
}
function Permissions({
  user,
  available,
  selected,
  setSelected,
}: AdminProps & { available: string[]; selected: string[]; setSelected: (next: string[]) => void }) {
  const { t } = useTranslation('admin'),
    text = labels(t)
  const areas = new Map<string, string[]>()
  for (const p of available) {
    const area = p.split('.')[0]
    if (!areas.has(area)) areas.set(area, [])
    areas.get(area)!.push(p)
  }
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {Array.from(areas, ([area, codes]) => (
        <fieldset className="min-w-0 rounded-lg border p-3" key={area}>
          <legend className="px-1 text-sm font-semibold">
            {text[area] || t('groups.unknownPermission', { code: area })}
          </legend>
          <div className="flex flex-wrap gap-x-4 gap-y-3">
            {codes.map((code) => (
              <Label key={code} title={permissionName(t, text, code)} className="py-1 leading-tight">
                <Checkbox
                  disabled={!can(user, code)}
                  checked={selected.includes(code)}
                  onCheckedChange={() => setSelected(change(selected, code))}
                />
                {text[code] || text[code.split('.')[1]] || t('groups.unknownPermission', { code })}
              </Label>
            ))}
          </div>
        </fieldset>
      ))}
    </div>
  )
}
export function Access({ user, player }: AdminProps & { player: Player }) {
  const { t } = useTranslation('admin'),
    text = labels(t)
  const groups = useAdminQuery<GroupList>('/groups', can(user, 'groups.read'))
  const [direct, setDirect] = useState<string[]>(player.direct ?? [])
  const [ids, setIds] = useState<number[]>(player.groups ?? [])
  const save = useAction(() =>
    api(`/admin/players/${player.id}/access`, {
      method: 'PUT',
      body: JSON.stringify({ direct, groups: ids }),
    }),
  )
  if (!can(user, 'groups.read')) {
    const mayGrant =
      can(user, 'permissions.assign') &&
      user.id !== player.id &&
      !player.root &&
      inScope(user, player.permissions)
    return (
      <div className="space-y-4 py-3">
        <h3 className="text-sm font-medium">{t('groups.currentAccess')}</h3>
        <div className="flex flex-wrap gap-2">
          {player.permissions?.length
            ? player.permissions.map((code) => (
                <Badge key={code} variant="secondary">
                  {permissionName(t, text, code)}
                </Badge>
              ))
            : t('shared.unavailable')}
        </div>
        {mayGrant && (
          <>
            <h3 className="text-sm font-medium">{text['permissions.assign']}</h3>
            <Permissions user={user} available={user.permissions} selected={direct} setSelected={setDirect} />
            <Button
              disabled={save.isPending || JSON.stringify(direct) === JSON.stringify(player.direct ?? [])}
              onClick={() => save.mutate()}
            >
              {t('groups.saveAccess')}
            </Button>
          </>
        )}
        <p className="text-sm text-muted-foreground">{t('groups.groupAccessRequired')}</p>
      </div>
    )
  }
  const items = groups.data?.items ?? []
  const selected = items.filter((group) => ids.includes(group.id))
  const effective = new Set([...direct, ...selected.flatMap((group) => group.permissions ?? [])])
  const editable = player.id !== user.id && !player.root && inScope(user, player.permissions)
  const grant = editable && can(user, 'permissions.assign'),
    assign = editable && can(user, 'groups.assign')
  const changed = JSON.stringify([direct, ids]) !== JSON.stringify([player.direct ?? [], player.groups ?? []])
  return (
    <Status query={groups}>
      <div className="space-y-5 py-3">
        <div className="space-y-3">
          <h3 className="text-sm font-medium">{text.groups}</h3>
          <div className="flex flex-wrap gap-x-5 gap-y-3">
            {items.length
              ? items.map((group) => (
                  <Label key={group.id}>
                    <Checkbox
                      checked={ids.includes(group.id)}
                      disabled={!assign || !inScope(user, group.permissions)}
                      onCheckedChange={() => setIds(change(ids, group.id))}
                    />
                    {group.name}
                  </Label>
                ))
              : t('shared.unavailable')}
          </div>
        </div>
        {grant && (
          <div className="space-y-3">
            <h3 className="text-sm font-medium">{text['permissions.assign']}</h3>
            <Permissions
              user={user}
              available={groups.data?.permissions ?? []}
              selected={direct}
              setSelected={setDirect}
            />
          </div>
        )}
        <div className="space-y-2">
          <h3 className="text-sm font-medium">{t('groups.sources', { total: effective.size })}</h3>
          <dl className="divide-y rounded-md border px-3">
            {Array.from(effective)
              .sort()
              .map((code) => (
                <div key={code} className="flex flex-wrap items-center justify-between gap-2 py-2">
                  <dt className="text-sm">{permissionName(t, text, code)}</dt>
                  <dd className="flex flex-wrap gap-1">
                    {direct.includes(code) && <Badge>{text['permissions.assign']}</Badge>}
                    {selected
                      .filter((group) => group.permissions?.includes(code))
                      .map((group) => (
                        <Badge variant="secondary" key={group.id}>
                          {group.name}
                        </Badge>
                      ))}
                  </dd>
                </div>
              ))}
          </dl>
        </div>
        {(grant || assign) && (
          <Button disabled={!changed || save.isPending} onClick={() => save.mutate()}>
            {t('groups.saveAccess')}
          </Button>
        )}
      </div>
    </Status>
  )
}
function Editor({
  user,
  group,
  available,
  close,
}: AdminProps & { group?: Group; available: string[]; close: () => void }) {
  const { t } = useTranslation('admin')
  const [name, setName] = useState(group?.name || '')
  const [permissions, setPermissions] = useState(group?.permissions ?? [])
  const save = useAction(
    () =>
      api(group ? `/admin/groups/${group.id}` : '/admin/groups', {
        method: group ? 'PUT' : 'POST',
        body: JSON.stringify({ name: name.trim(), permissions }),
      }),
    close,
  )
  return (
    <Popup
      wide
      title={group ? t('groups.editGroup') : t('groups.createGroup')}
      description={t('groups.scopeNotice')}
      close={close}
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <Field id="group-name" label={t('groups.name')}>
          <Input
            required
            id="group-name"
            maxLength={64}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Permissions user={user} available={available} selected={permissions} setSelected={setPermissions} />
        <Button disabled={!name.trim() || save.isPending}>{t('groups.saveGroup')}</Button>
      </form>
    </Popup>
  )
}
export function Groups({ user }: AdminProps) {
  const { t } = useTranslation('admin')
  const text = labels(t)
  const allowed = can(user, 'groups.read')
  const query = useAdminQuery<GroupList>('/groups', allowed)
  const [edit, setEdit] = useState<Group | 'new'>()
  const [remove, setRemove] = useState<Group>()
  const deletion = useAction(
    (id: number) => api(`/admin/groups/${id}`, { method: 'DELETE' }),
    () => setRemove(undefined),
  )
  return (
    <Page
      title={t('groups.title')}
      subtitle={t('groups.subtitle')}
      action={
        query.data &&
        can(user, 'groups.create') && (
          <Button onClick={() => setEdit('new')}>
            <Plus />
            {t('groups.newGroup')}
          </Button>
        )
      }
    >
      {allowed ? (
        <Status query={query} empty={!query.data?.items?.length}>
          <div className="grid gap-4 lg:grid-cols-2">
            {query.data?.items?.map((group) => {
              const editable = inScope(user, group.permissions)
              return (
                <Panel
                  key={group.id}
                  className="h-full"
                  title={<span className="truncate">{group.name}</span>}
                  footer={
                    <>
                      {can(user, 'players.read') ? (
                        <Button variant="outline" size="sm" asChild>
                          <Link to={`/admin/players?group=${group.id}`}>
                            <Users />
                            {t('groups.members', { total: group.members })}
                          </Link>
                        </Button>
                      ) : (
                        <Badge variant="outline">{t('groups.members', { total: group.members })}</Badge>
                      )}
                      {can(user, 'groups.edit') && (
                        <Button variant="ghost" size="sm" disabled={!editable} onClick={() => setEdit(group)}>
                          <Pencil />
                          {t('groups.edit')}
                        </Button>
                      )}
                      {can(user, 'groups.delete') && (
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="ml-auto text-destructive hover:bg-destructive/10 hover:text-destructive"
                          aria-label={t('groups.delete')}
                          disabled={!editable}
                          onClick={() => setRemove(group)}
                        >
                          <Trash2 />
                        </Button>
                      )}
                    </>
                  }
                >
                  <div className="flex flex-wrap gap-1.5">
                    {group.permissions?.length ? (
                      group.permissions.map((code) => (
                        <Badge key={code} variant="outline" className="bg-muted/40 font-normal">
                          {permissionName(t, text, code)}
                        </Badge>
                      ))
                    ) : (
                      <span className="text-sm text-muted-foreground">{t('groups.noPermissions')}</span>
                    )}
                  </div>
                </Panel>
              )
            })}
          </div>
        </Status>
      ) : (
        <Denied />
      )}
      {edit && query.data && (
        <Editor
          user={user}
          available={query.data.permissions}
          group={edit === 'new' ? undefined : edit}
          close={() => setEdit(undefined)}
        />
      )}
      {remove && (
        <Popup
          title={t('groups.deleteGroup', { name: remove.name })}
          description={t('groups.deleteNotice')}
          close={() => setRemove(undefined)}
        >
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={deletion.isPending}
              onClick={() => setRemove(undefined)}
            >
              {t('common:cancel')}
            </Button>
            <Button
              variant="destructive"
              disabled={deletion.isPending}
              onClick={() => deletion.mutate(remove.id)}
            >
              {t('groups.confirmDelete')}
            </Button>
          </DialogFooter>
        </Popup>
      )}
    </Page>
  )
}
