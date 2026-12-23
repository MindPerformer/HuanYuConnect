import { useEffect, useRef, useState } from 'react'
import { useQuery, useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Check, PersonStanding, Footprints, RotateCcw, Upload, Trash2, Pencil } from 'lucide-react'
import { toast } from 'sonner'
import type { SkinViewer } from 'skinview3d'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Skeleton } from '@/components/ui/skeleton'
import { Address } from './Setup'
import { api, APIError, queryClient, submit, updateUser, type Model, type User, type Settings } from './api'
import { ActionForm, CopyButton, CurrentPassword, ErrorBox, Username, useCooldown } from './Controls'
import { checkBase, decode, example, flatPreview, readPNG, type Texture } from './skinImage'

type Skin = {
  hash: string
  url: string
  model: Model
  enabled: boolean
  maxBytes: number
  dailyLimit: number
  nextChangeAt: string | null
}
type Draft = { file: File; image: Texture; model: Model }
function Viewer({ image, model, label }: { image: Texture; model: Model; label: string }) {
  const { t } = useTranslation()
  const stage = useRef<HTMLDivElement>(null)
  const viewer = useRef<SkinViewer | null>(null)
  const [active, setActive] = useState(false)
  const [walk, setWalk] = useState(false)
  function reset() {
    const v = viewer.current
    if (!v) return
    v.resetCameraPose()
    v.camera.position.set(16, 7, 52)
    v.adjustCameraDistance()
    v.controls.update()
  }
  useEffect(() => {
    const el = stage.current!
    let disposed = false,
      visible = false
    const pause = () => {
      if (viewer.current) viewer.current.renderPaused = !visible || document.hidden
    }
    const intersection = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      pause()
    })
    const resize = new ResizeObserver(() => viewer.current?.setSize(el.clientWidth, el.clientHeight))
    document.addEventListener('visibilitychange', pause)
    intersection.observe(el)
    resize.observe(el)
    setActive(false)
    setWalk(false)
    void import('skinview3d')
      .then(({ SkinViewer }) => {
        if (disposed) return
        const canvas = document.createElement('canvas')
        if (!canvas.getContext('webgl2', { alpha: true })) return
        const v = new SkinViewer({
          canvas,
          width: el.clientWidth,
          height: el.clientHeight,
          skin: image,
          model: model === 'slim' ? 'slim' : 'default',
          zoom: 0.79,
          fov: 39,
          pixelRatio: Math.min(2, devicePixelRatio),
          renderPaused: true,
        })
        viewer.current = v
        el.append(canvas)
        reset()
        pause()
        setActive(true)
      })
      .catch(() => {
        if (!disposed) setActive(false)
      })
    return () => {
      disposed = true
      intersection.disconnect()
      resize.disconnect()
      document.removeEventListener('visibilitychange', pause)
      viewer.current?.dispose()
      viewer.current?.canvas.remove()
      viewer.current = null
    }
  }, [image, model])
  return (
    <div className="relative flex min-h-80 flex-col justify-center overflow-hidden rounded-xl bg-[radial-gradient(var(--border)_1px,transparent_1px)] bg-size-[16px_16px] bg-muted/70">
      <div className="absolute inset-x-3 top-3 flex justify-between">
        {label && (
          <Badge variant="secondary" className="bg-card">
            {label}
          </Badge>
        )}
      </div>
      <div className="relative h-72 min-w-0">
        <div ref={stage} className="absolute inset-0 cursor-grab active:cursor-grabbing" />
        {!active && (
          <img
            alt={t('skin')}
            src={flatPreview(image, model)}
            className="mx-auto mt-8 h-56 [image-rendering:pixelated]"
          />
        )}
      </div>
      {active && (
        <div className="z-10 flex justify-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={async () => {
              const { WalkingAnimation } = await import('skinview3d')
              if (viewer.current) {
                viewer.current.animation = walk ? null : new WalkingAnimation()
                setWalk(!walk)
              }
            }}
          >
            {walk ? <PersonStanding /> : <Footprints />}
            {t(walk ? 'stand' : 'walk')}
          </Button>
          <Button type="button" size="sm" variant="outline" onClick={reset}>
            <RotateCcw />
            {t('resetView')}
          </Button>
        </div>
      )}
      <p className="px-2 py-3 text-center text-xs text-muted-foreground">{t(active ? 'rotate' : 'static')}</p>
    </div>
  )
}
const sample = example()
export function SkinEditor({ accountId }: { accountId?: number }) {
  const { t } = useTranslation()
  const queryKey = ['skin', accountId]
  const path = accountId ? `/skin?accountId=${accountId}` : '/skin'
  const skin = useQuery({ queryKey, queryFn: () => api<Skin>(path) })
  const saved = skin.data
  const current = useQuery({
    queryKey: ['texture', saved?.url],
    enabled: !!saved?.url,
    queryFn: async ({ signal }) => {
      const res = await fetch(saved!.url, { cache: 'no-store', credentials: 'omit', signal })
      if (!res.ok) throw new Error()
      return decode(await res.blob())
    },
  })
  const [draft, setDraft] = useState<Draft>()
  const [error, setError] = useState<APIError>()
  const [removing, remove] = useState(false)
  const [dragging, setDragging] = useState(false)
  const sequence = useRef(0)
  const input = useRef<HTMLInputElement>(null)
  const cooldown = useCooldown(saved?.nextChangeAt)
  const disabled = !saved?.enabled ? t('errors.skin_disabled') : cooldown
  const change = useMutation({
    mutationFn: (item: Draft | null) =>
      item
        ? api<Skin>(`${path}${accountId ? '&' : '?'}model=${item.model}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'image/png' },
            body: item.file,
          })
        : api<Skin>(path, { method: 'DELETE' }),
    onSuccess: (result) => {
      queryClient.setQueryData(queryKey, result)
      setDraft(undefined)
      setError(undefined)
      remove(false)
      toast.success(t('done'))
      void queryClient.invalidateQueries({ queryKey: ['texture', result.url] })
      void queryClient.invalidateQueries({ queryKey: accountId ? ['admin'] : ['me'] })
    },
    onError: () => {
      remove(false)
      void skin.refetch()
    },
  })
  const cancel = () => {
    sequence.current++
    setDraft(undefined)
    setError(undefined)
    change.reset()
  }
  async function pick(file?: File) {
    if (!saved || !file || disabled || change.isPending) return
    cancel()
    const id = sequence.current
    try {
      const image = await readPNG(file, saved.maxBytes)
      if (id !== sequence.current) return
      let model: Model = 'classic'
      try {
        checkBase(image, model)
      } catch (e) {
        if (image.height === 32 || !(e instanceof APIError) || e.code !== 'skin_base') throw e
        model = 'slim'
        checkBase(image, model)
      }
      setDraft({ file, image, model })
    } catch (e) {
      if (id === sequence.current) setError(e instanceof APIError ? e : new APIError('skin_png'))
    }
  }
  if (!saved) return skin.error ? <ErrorBox error={skin.error} /> : <Skeleton className="h-80" />
  const busy = change.isPending
  return (
    <div className="@container">
      <div className="grid min-w-0 items-stretch gap-6 @2xl:grid-cols-[1.05fr_1fr]">
        <Viewer
          image={draft?.image ?? current.data ?? sample}
          model={draft?.model ?? saved.model}
          label={draft ? t('preview') : current.data ? '' : t('sample')}
        />
        <div className="flex min-w-0 flex-col gap-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-base font-semibold">{t('skin')}</h2>
            <Badge variant="outline" className="font-mono text-[11px]">
              {t(draft?.model ?? saved.model)}
            </Badge>
          </div>
          {current.error && !draft && (
            <p role="alert" className="text-sm text-destructive">
              {t('readback')}
            </p>
          )}
          <div
            onDragOver={(e) => {
              e.preventDefault()
              if (!disabled && !busy) setDragging(true)
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(e) => {
              e.preventDefault()
              setDragging(false)
              void pick(e.dataTransfer.files[0])
            }}
            className={`flex flex-1 flex-col items-center justify-center gap-2.5 rounded-xl border border-dashed p-6 text-center transition-colors ${
              dragging ? 'border-primary bg-accent/60' : 'border-input bg-muted/35'
            }`}
          >
            <Input
              type="file"
              className="hidden"
              aria-label={t('chooseSkin')}
              accept="image/png,.png"
              ref={input}
              onChange={(e) => {
                void pick(e.target.files?.[0])
                e.target.value = ''
              }}
            />
            <Button
              variant="outline"
              type="button"
              disabled={!!disabled || busy}
              onClick={() => input.current?.click()}
            >
              <Upload />
              {t('chooseSkin')}
            </Button>
            <p className="text-sm break-all text-muted-foreground">{draft?.file.name || t('dragSkin')}</p>
            <p className="text-xs text-muted-foreground">{t('skinHelp', { size: saved.maxBytes / 1024 })}</p>
          </div>
          {disabled ? (
            <p className="text-sm font-medium text-muted-foreground">{disabled}</p>
          ) : (
            saved.dailyLimit > 0 && (
              <p className="text-xs text-muted-foreground">{t('daily', { limit: saved.dailyLimit })}</p>
            )
          )}
          <ErrorBox error={error || change.error} />
          {draft ? (
            <>
              <Tabs
                value={draft.model}
                onValueChange={(value) => {
                  const model = value as Model
                  try {
                    checkBase(draft.image, model)
                    setError(undefined)
                    setDraft({ ...draft, model })
                  } catch (e) {
                    setError(e as APIError)
                  }
                }}
              >
                <TabsList aria-label={t('model')} className="w-full">
                  <TabsTrigger disabled={busy} value="classic">
                    {t('classic')}
                  </TabsTrigger>
                  <TabsTrigger disabled={busy || draft.image.height === 32} value="slim">
                    {t('slim')}
                  </TabsTrigger>
                </TabsList>
              </Tabs>
              <div className="flex flex-wrap gap-2">
                <Button type="button" disabled={busy} variant="outline" onClick={cancel}>
                  {t('cancel')}
                </Button>
                <Button
                  className="flex-1"
                  type="button"
                  disabled={busy || !!disabled}
                  onClick={() => change.mutate(draft)}
                >
                  <Check />
                  {t('apply')}
                </Button>
              </div>
            </>
          ) : (
            saved.hash && (
              <Dialog open={removing} onOpenChange={remove}>
                <DialogTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="self-start text-destructive hover:bg-destructive/10 hover:text-destructive"
                    disabled={!!disabled || busy}
                  >
                    <Trash2 />
                    {t('removeSkin')}
                  </Button>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>{t('removeSkin')}</DialogTitle>
                    <DialogDescription>{t('removeHint')}</DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <Button type="button" variant="outline" disabled={busy} onClick={() => remove(false)}>
                      {t('cancel')}
                    </Button>
                    <Button variant="destructive" disabled={busy} onClick={() => change.mutate(null)}>
                      {t('confirm')}
                    </Button>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            )
          )}
        </div>
      </div>
    </div>
  )
}
export default function Player({ user, config }: { user: User; config: Settings }) {
  const { t, i18n } = useTranslation()
  const [open, set] = useState(false)
  const until = useCooldown(
    user.renamedAt ? new Date(Date.parse(user.renamedAt) + config.renameCooldown * 1000).toISOString() : null,
  )
  const reason = !config.renameEnabled ? t('errors.rename_disabled') : until
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 space-y-1.5">
          <h1 className="text-2xl font-semibold tracking-tight break-all sm:text-3xl">{user.username}</h1>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
            <span className="inline-flex min-w-0 items-center gap-1">
              <code className="break-all font-mono">{t('uuid')} · {user.uuid}</code>
              <CopyButton variant="ghost" size="icon-xs" value={user.uuid} />
            </span>
            <span>
              {t('createdAt')} · {new Date(user.createdAt).toLocaleDateString(i18n.language)}
            </span>
          </div>
        </div>
        <div className="shrink-0">
          <Dialog open={open} onOpenChange={set}>
            <DialogTrigger asChild>
              <Button variant="outline" size="sm" disabled={!!reason}>
                <Pencil />
                {t('rename')}
              </Button>
            </DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>{t('rename')}</DialogTitle>
                <DialogDescription>
                  {config.nameProtection > 0
                    ? t('renameHintWithGrace', {
                        duration:
                          config.nameProtection % 86400 === 0
                            ? t('duration.days', { count: config.nameProtection / 86400 })
                            : config.nameProtection % 3600 === 0
                              ? t('duration.hours', { count: config.nameProtection / 3600 })
                              : config.nameProtection % 60 === 0
                                ? t('duration.minutes', { count: config.nameProtection / 60 })
                                : t('duration.seconds', { count: config.nameProtection }),
                      })
                    : t('renameHintNoGrace')}
                </DialogDescription>
              </DialogHeader>
              <ActionForm
                action={async ({ username, password }) => {
                  updateUser(await submit<User>('/me/name', { username, password }, 'PUT'))
                  set(false)
                  toast.success(t('done'))
                }}
                submitLabel={t('save')}
              >
                <Username />
                <CurrentPassword />
              </ActionForm>
            </DialogContent>
          </Dialog>
          {reason && <p className="mt-1.5 text-xs text-muted-foreground">{reason}</p>}
        </div>
      </div>
      <Card>
        <CardContent>
          <SkinEditor />
        </CardContent>
      </Card>
      <Address config={config} />
    </div>
  )
}
