import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowRight, GripVertical, Link2, Monitor, QrCode, Smartphone } from 'lucide-react'
import { QRCodeSVG } from 'qrcode.react'
import { Landscape } from './Landscape'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { Dialog, DialogContent, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { CopyButton } from './Controls'
import type { Settings, User } from './api'

export function Address({ config }: { config?: Settings }) {
  const { t } = useTranslation()
  const url = new URL(config?.apiUrl || '/api/yggdrasil/', location.origin).href
  const drag = `authlib-injector:yggdrasil-server:${encodeURIComponent(url)}`
  return (
    <Card className="min-w-0 gap-0 py-0">
      <CardContent className="grid min-w-0 grid-cols-1 gap-3 p-4 sm:p-5">
        <div className="flex items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-sm font-semibold">
            <Link2 className="size-4 text-muted-foreground" />
            {t('address')}
          </h2>
          <Button asChild className="hidden h-7 px-2 text-xs text-muted-foreground sm:flex" variant="ghost" size="sm">
            <a
              href={drag}
              draggable
              title={t('dragTip')}
              onDragStart={(e) => {
                e.dataTransfer.setData('text/plain', drag)
                e.dataTransfer.setData('text/uri-list', drag)
              }}
            >
              <GripVertical />
              {t('drag')}
            </a>
          </Button>
        </div>
        <div className="flex min-w-0 flex-col items-stretch gap-2 sm:flex-row">
          <code
            className="flex min-h-9 w-full min-w-0 flex-1 select-all items-center overflow-x-auto whitespace-nowrap rounded-md border bg-muted/50 px-3 py-1.5 font-mono text-[12px] text-foreground sm:text-[13px]"
            dir="ltr"
            title={url}
          >
            {url}
          </code>
          <CopyButton className="h-9 shrink-0" value={url} label={t('copyAddress')} />
        </div>
      </CardContent>
    </Card>
  )
}
export function Setup({
  user,
  config,
  ready = false,
}: {
  user?: User | null
  config?: Settings
  ready?: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className="space-y-6">
      <section className="panorama relative isolate flex min-h-[340px] overflow-hidden rounded-2xl border sm:min-h-[280px] sm:items-center">
        <Landscape />
        <div className="relative z-10 max-w-md p-6 pb-[48%] sm:p-9 lg:p-11">
          <h1 className="text-3xl font-bold tracking-tight text-balance sm:text-4xl">
            {t(ready ? 'ready' : 'hero')}
          </h1>
          <p className="mt-2.5 text-sm leading-relaxed text-balance text-foreground/75 sm:max-w-[340px] sm:text-[15px]">
            {t(ready ? 'readyHint' : 'heroHint')}
          </p>
          <div className="mt-5 flex flex-wrap gap-2">
            <Button asChild size="lg">
              <Link
                to={
                  user
                    ? user.root
                      ? '/admin'
                      : '/player'
                    : config?.registration === false
                      ? '/login'
                      : '/register'
                }
              >
                {t(
                  user
                    ? user.root
                      ? 'admin'
                      : 'account'
                    : config?.registration === false
                      ? 'login'
                      : 'register',
                )}
                <ArrowRight />
              </Link>
            </Button>
            {!user && config?.registration !== false && (
              <Dialog>
                <DialogTrigger asChild>
                  <Button size="lg" variant="outline" className="bg-background/90 backdrop-blur-xs">
                    <QrCode />
                    {t('qr')}
                  </Button>
                </DialogTrigger>
                <DialogContent aria-describedby={undefined} className="sm:max-w-xs">
                  <DialogTitle>{t('qr')}</DialogTitle>
                  <QRCodeSVG
                    size={212}
                    marginSize={4}
                    className="mx-auto rounded-lg"
                    value={new URL('/register', location.origin).href}
                  />
                </DialogContent>
              </Dialog>
            )}
          </div>
        </div>
      </section>
      <Address config={config} />
      <section className="pt-1">
        <Tabs defaultValue={matchMedia('(pointer:coarse)').matches ? 'FCL' : 'PCL'} className="gap-4">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <h2 className="text-lg font-semibold tracking-tight">{t('home')}</h2>
            <TabsList className="w-full sm:w-auto">
              {['PCL', 'HMCL', 'FCL'].map((item) => (
                <TabsTrigger key={item} value={item} className="px-3">
                  {item === 'FCL' ? <Smartphone /> : <Monitor />}
                  {t(`launchers.${item}`)}
                </TabsTrigger>
              ))}
            </TabsList>
          </div>
          {['PCL', 'HMCL', 'FCL'].map((item) => (
            <TabsContent key={item} value={item}>
              <ol className="grid gap-3 sm:grid-cols-3 sm:gap-4">
                {[item, 'how2', 'how3'].map((step, i) => (
                  <li key={step} className="flex gap-3 rounded-xl border bg-card p-4">
                    <span className="grid size-6 shrink-0 place-content-center rounded-md bg-accent font-mono text-xs font-bold text-accent-foreground">
                      {i + 1}
                    </span>
                    <div className="min-w-0">
                      <h3 className="text-sm font-semibold leading-6">{t(`step${i + 1}`)}</h3>
                      <p className="mt-1 text-[13px] leading-5 text-muted-foreground">{t(step)}</p>
                    </div>
                  </li>
                ))}
              </ol>
            </TabsContent>
          ))}
        </Tabs>
      </section>
    </div>
  )
}
