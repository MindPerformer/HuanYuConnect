import { useTranslation } from 'react-i18next'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { Ban, BrushCleaning, ImageOff, RotateCcw } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/api'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { DialogFooter } from '@/components/ui/dialog'
import {
  can,
  Denied,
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

type Skin = {
  hash: string
  url: string
  bytes: number
  storage: string
  blocked: boolean
  refs: number
  unusedAt: string | null
  error: boolean
}
function Texture({ skin, large = false }: { skin: Skin; large?: boolean }) {
  const { t } = useTranslation('admin')
  const [unavailable, setUnavailable] = useState(false)
  return (
    <div
      className={`skin-checker flex shrink-0 items-center justify-center overflow-hidden rounded-lg border ${large ? 'h-48 w-full p-2' : 'size-14 p-1'}`}
    >
      {skin.url && !unavailable ? (
        <img
          loading="lazy"
          className="size-full object-contain [image-rendering:pixelated]"
          src={skin.url}
          alt={t('skins.texture')}
          onError={() => setUnavailable(true)}
        />
      ) : (
        <ImageOff aria-label={t('skins.unavailable')} className="size-5 text-muted-foreground" />
      )}
    </div>
  )
}
function Inspect({ user, skin, close }: AdminProps & { skin: Skin; close: () => void }) {
  const { t } = useTranslation('admin'),
    date = useDate(),
    client = useQueryClient()
  const refs = useAdminQuery<{ items: { accountId: number; name: string }[] }>(`/skins/${skin.hash}/refs`)
  const [confirm, setConfirm] = useState(false)
  const toggle = useAction(
    () =>
      api(`/admin/skins/${skin.hash}/block`, {
        method: 'PUT',
        body: JSON.stringify({ blocked: !skin.blocked }),
      }),
    () => {
      void client.invalidateQueries({ queryKey: ['skin'] })
      close()
    },
  )
  const label = skin.blocked ? t('skins.unblock') : t('skins.block')
  return (
    <Popup title={t('skins.details')} close={close}>
      <Texture skin={skin} large />
      <div className="space-y-1 text-sm">
        <p className="break-all font-mono text-xs">{skin.hash}</p>
        <p className="text-muted-foreground">
          {t('skins.info', { storage: skin.storage, bytes: skin.bytes })}
        </p>
        {skin.unusedAt && <p>{t('skins.lastRemoved', { date: date(skin.unusedAt) })}</p>}
      </div>
      <h3 className="text-sm font-medium">{t('skins.referencedBy', { total: skin.refs })}</h3>
      <Status query={refs} empty={!refs.data?.items?.length}>
        <div className="flex max-h-40 flex-wrap gap-2 overflow-y-auto">
          {refs.data?.items?.map((ref) =>
            can(user, 'players.read') ? (
              <Button asChild key={ref.accountId} variant="outline" size="sm">
                <Link to={`/admin/players?id=${ref.accountId}`}>{ref.name}</Link>
              </Button>
            ) : (
              <Badge variant="secondary" key={ref.accountId}>
                {ref.name}
              </Badge>
            ),
          )}
        </div>
      </Status>
      {can(user, 'skins.manage') && (
        <Button variant={skin.blocked ? 'outline' : 'destructive'} onClick={() => setConfirm(true)}>
          {skin.blocked ? <RotateCcw /> : <Ban />}
          {label}
        </Button>
      )}
      {confirm && (
        <Popup
          title={label}
          description={skin.blocked ? t('skins.unblockNotice') : t('skins.blockNotice')}
          close={() => setConfirm(false)}
        >
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={toggle.isPending}
              onClick={() => setConfirm(false)}
            >
              {t('common:cancel')}
            </Button>
            <Button
              variant={skin.blocked ? 'default' : 'destructive'}
              disabled={toggle.isPending}
              onClick={() => toggle.mutate()}
            >
              {t('skins.confirm')}
            </Button>
          </DialogFooter>
        </Popup>
      )}
    </Popup>
  )
}
export function Skins({ user }: AdminProps) {
  const { t } = useTranslation('admin'),
    list = useList(30)
  const allowed = can(user, 'skins.read')
  const skins = useAdminQuery<ListResult<Skin>>(`/skins?${list.params}`, allowed)
  const [view, setView] = useState<Skin>()
  const [confirm, setConfirm] = useState(false)
  const cleanup = useAction(
    () => api<{ deleted: number; failed: number }>('/admin/skins/cleanup', { method: 'POST' }),
    ({ deleted, failed }) => {
      const message = t('skins.cleanupResult', { deleted, failed })
      if (failed) toast.warning(message)
      else toast.success(message)
      setConfirm(false)
    },
    false,
  )
  return (
    <Page
      title={t('skins.title')}
      subtitle={t('skins.subtitle')}
      action={
        can(user, 'skins.cleanup') && (
          <Button variant="outline" onClick={() => setConfirm(true)}>
            <BrushCleaning />
            {t('skins.cleanup')}
          </Button>
        )
      }
    >
      {!allowed ? (
        <Denied />
      ) : (
        <Panel>
          {list.search(t('skins.search'))}
          <Status query={skins} empty={!skins.data?.items?.length}>
            <div className="grid gap-3 lg:grid-cols-2">
              {skins.data?.items?.map((skin) => (
                <button
                  key={skin.hash}
                  type="button"
                  className="flex min-w-0 items-center gap-3 rounded-lg border bg-card p-3 text-left transition-colors hover:border-primary/40 hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={() => setView(skin)}
                >
                  <Texture skin={skin} />
                  <span className="min-w-0 flex-1 space-y-1.5">
                    <span className="block truncate font-mono text-xs font-medium">{skin.hash}</span>
                    <span className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                      {t('skins.summary', {
                        storage: skin.storage,
                        size: (skin.bytes / 1024).toFixed(1),
                        refs: skin.refs,
                      })}
                      {skin.blocked && <Badge variant="destructive">{t('skins.blocked')}</Badge>}
                      {skin.error && <Badge variant="outline">{t('skins.cleanupFailed')}</Badge>}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          </Status>
          {list.pages(skins.data?.total)}
        </Panel>
      )}
      {view && <Inspect user={user} skin={view} close={() => setView(undefined)} />}
      {confirm && (
        <Popup
          title={t('skins.confirmTitle')}
          description={t('skins.cleanupNotice')}
          close={() => setConfirm(false)}
        >
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={cleanup.isPending}
              onClick={() => setConfirm(false)}
            >
              {t('common:cancel')}
            </Button>
            <Button disabled={cleanup.isPending} onClick={() => cleanup.mutate()}>
              {t('skins.confirmCleanup')}
            </Button>
          </DialogFooter>
        </Popup>
      )}
    </Page>
  )
}
