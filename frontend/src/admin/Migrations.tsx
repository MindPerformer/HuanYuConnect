import { Trans, useTranslation } from 'react-i18next'
import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronDown, Download, FileArchive, Import, Plus, RefreshCw, ShieldAlert, Upload as UploadIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/api'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogFooter } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Table, TableHeader, TableRow, TableBody, TableCell, TableHead } from '@/components/ui/table'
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
  type AdminProps,
} from './shared'

type Batch = { id: string; expiresAt: string; config: string }
type Report = {
  id: string
  revision: string
  expiresAt: string
  status: 'created' | 'ready' | 'running' | 'done'
  version: string
  algorithm: string
  legacy: string[]
  iterations: number
  total: number
  ready: number
  conflicts: number
  skipped: number
  imported: number
  issues: { name: string; reason: string }[]
}
function download(config: string) {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([config], { type: 'application/json;charset=utf-8' }))
  a.download = 'target.json'
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}
function Upload({
  batch,
  onPreview,
}: {
  batch: Pick<Batch, 'id' | 'expiresAt'> & { config?: string }
  onPreview: (r: Report) => void
}) {
  const { t } = useTranslation('admin'),
    date = useDate()
  const [offline, setOffline] = useState(false)
  const [fileName, setFileName] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)
  const preview = useAction(
    (body: FormData) => api<Report>(`/admin/migrations/${batch.id}/preview`, { method: 'POST', body }),
    onPreview,
    false,
  )
  return (
    <div className="space-y-4">
      <Panel
        title={t('migrations.exportStep')}
        description={t('migrations.configExpiry', { date: date(batch.expiresAt) })}
      >
        {batch.config && (
          <div>
            <Button variant="outline" size="sm" onClick={() => download(batch.config!)}>
              <Download />
              {t('migrations.download')}
            </Button>
          </div>
        )}
        <ol className="list-decimal space-y-2 ps-5 text-sm leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
          <li>{t('migrations.prepareBackup')}</li>
          <li>
            <Trans
              t={t}
              i18nKey="migrations.installExporter"
              components={{
                pipeline: (
                  <a
                    href="https://github.com/MindPerformer/HuanYuConnect/actions/workflows/ci.yml"
                    target="_blank"
                    rel="noreferrer"
                    className="font-medium text-primary underline underline-offset-4"
                  />
                ),
              }}
            />
          </li>
          <li>{t('migrations.configureExporter')}</li>
          <li>
            <Trans
              t={t}
              i18nKey="migrations.exportInstructions"
              components={{
                command: <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs whitespace-nowrap text-foreground" />,
              }}
            />
          </li>
        </ol>
        <details className="group rounded-lg border bg-muted/35 px-3.5 py-2.5 text-sm leading-relaxed text-muted-foreground">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-2 font-medium text-foreground [&::-webkit-details-marker]:hidden">
            <span>{t('migrations.legacyTitle')}</span>
            <ChevronDown className="size-4 shrink-0 text-muted-foreground transition-transform group-open:rotate-180" />
          </summary>
          <p className="mt-2.5 border-t pt-2.5 [overflow-wrap:anywhere]">
            <Trans
              t={t}
              i18nKey="migrations.legacyVerification"
              components={{
                flag: <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs whitespace-nowrap text-foreground" />,
              }}
            />
          </p>
        </details>
        {!batch.config && <p className="text-sm">{t('migrations.missingConfig')}</p>}
      </Panel>
      <Panel
        title={t('migrations.previewStep')}
        description={<span className="[overflow-wrap:anywhere]">{t('migrations.previewInstructions')}</span>}
      >
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            const body = new FormData(e.currentTarget)
            const file = body.get('file') as File
            if (!file?.name || !file.name.toLowerCase().endsWith('.hyc') || !file.size || file.size > 31 * 1024 * 1024) {
              toast.error(t('migrations.invalidPackage'))
              return
            }
            body.set('offline', String(offline))
            preview.mutate(body)
          }}
        >
          <Field id="file" label={t('migrations.packageFile')}>
            <div className="flex flex-wrap items-center gap-3 rounded-lg border border-dashed bg-muted/30 p-3.5">
              <Input
                ref={fileInput}
                id="file"
                name="file"
                type="file"
                accept=".hyc"
                required
                className="sr-only"
                onChange={(e) => setFileName(e.target.files?.[0]?.name || '')}
              />
              <Button type="button" variant="outline" size="sm" onClick={() => fileInput.current?.click()}>
                <UploadIcon />
                {t('migrations.packageFile')}
              </Button>
              <span className={`min-w-0 flex-1 truncate text-sm ${fileName ? 'font-mono text-foreground' : 'text-muted-foreground'}`}>
                {fileName || t('migrations.invalidPackage')}
              </span>
            </div>
          </Field>
          <Label className="items-start leading-5 font-normal">
            <Checkbox checked={offline} onCheckedChange={(v) => setOffline(v === true)} className="mt-0.5" />
            <span className="text-sm text-muted-foreground">{t('migrations.offlineRule')}</span>
          </Label>
          <Button disabled={preview.isPending}>
            <FileArchive />
            {preview.isPending ? t('migrations.checking') : t('migrations.preview')}
          </Button>
        </form>
      </Panel>
    </div>
  )
}
function Review({
  report,
  execute,
  onResult,
}: {
  report: Report
  execute: boolean
  onResult: (report: Report) => void
}) {
  const { t } = useTranslation('admin')
  const [confirm, setConfirm] = useState(false)
  const run = useAction(
    () =>
      api<Report>(`/admin/migrations/${report.id}/execute`, {
        method: 'POST',
        body: JSON.stringify({ revision: report.revision }),
      }),
    (r) => {
      setConfirm(false)
      onResult(r)
    },
  )
  const reasons: Record<string, string> = {
    invalid_name: t('migrations.invalidName'),
    missing_case: t('migrations.missingCase'),
    missing_uuid: t('migrations.missingUuid'),
    name_conflict: t('migrations.nameConflict'),
    uuid_conflict: t('migrations.uuidConflict'),
    source_conflict: t('migrations.sourceConflict'),
    second_factor: t('migrations.secondFactor'),
    unsupported_credential: t('migrations.unsupportedCredential'),
  }
  const metrics: [string, number, string][] = [
    [t('migrations.total'), report.total, ''],
    [t('migrations.ready'), report.ready, ''],
    [t('migrations.conflicts'), report.conflicts, report.conflicts > 0 ? 'text-destructive' : ''],
    [t('migrations.skipped'), report.skipped, 'text-muted-foreground'],
    [t('migrations.imported'), report.imported, ''],
  ]
  const done = report.status === 'done'
  return (
    <Panel
      title={done ? t('migrations.results') : t('migrations.reviewStep')}
      description={t('migrations.algorithms', {
        version: report.version || t('shared.unavailable'),
        algorithm: report.algorithm || t('shared.unavailable'),
        legacy: report.legacy?.join(t('migrations.separator')) || t('shared.unavailable'),
        iterations: report.iterations || t('shared.unavailable'),
      })}
    >
      <dl className="grid grid-cols-2 gap-3 rounded-lg border bg-muted/40 p-4 sm:grid-cols-5">
        {metrics.map(([label, count, tone]) => (
          <div key={label} className="space-y-0.5">
            <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
            <dd className={`text-2xl font-semibold tabular-nums ${tone}`}>{count}</dd>
          </div>
        ))}
      </dl>
      <Alert>
        <ShieldAlert />
        <AlertTitle>{t('migrations.eligibility')}</AlertTitle>
        <AlertDescription>{t('migrations.credentialPolicy')}</AlertDescription>
      </Alert>
      {!!report.issues?.length && (
        <div className="max-h-64 overflow-auto rounded-lg border">
          <Table>
            <TableHeader className="bg-muted/40">
              <TableRow className="hover:bg-transparent">
                <TableHead className="px-4">{t('migrations.profile')}</TableHead>
                <TableHead className="px-4">{t('migrations.issue')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {report.issues.map(({ name, reason }, i) => (
                <TableRow key={i}>
                  <TableCell className="px-4 font-mono text-xs">{name || t('shared.unavailable')}</TableCell>
                  <TableCell className="px-4 text-sm">{reasons[reason] || t('migrations.unknownIssue')}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {done ? (
        <div className="space-y-1.5 text-sm leading-relaxed text-muted-foreground">
          <p>{t('migrations.signIn')}</p>
          <p>{t('migrations.cleanup')}</p>
        </div>
      ) : (
        execute && (
          <div className="flex flex-wrap gap-2 pt-1">
            <Button
              disabled={!report.ready || run.isPending || Date.parse(report.expiresAt) <= Date.now()}
              onClick={() => setConfirm(true)}
            >
              <Import />
              {report.status === 'running' ? t('migrations.resume') : t('migrations.execute')}
            </Button>
          </div>
        )
      )}
      {confirm && (
        <Popup
          title={t('migrations.confirmTitle')}
          description={t('migrations.confirmWarning')}
          close={() => !run.isPending && setConfirm(false)}
        >
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={run.isPending}
              onClick={() => setConfirm(false)}
            >
              {t('common:cancel')}
            </Button>
            <Button disabled={run.isPending} onClick={() => run.mutate()}>
              {run.isPending ? t('migrations.executing') : t('migrations.confirmExecute')}
            </Button>
          </DialogFooter>
        </Popup>
      )}
    </Panel>
  )
}
export function Migrations({ user }: AdminProps) {
  const { t } = useTranslation('admin'),
    date = useDate()
  const allowed = can(user, 'migration.preview')
  const batches = useAdminQuery<{ items: Report[] }>('/migrations', allowed)
  const [batch, setBatch] = useState<Batch>()
  const [selected, setSelected] = useState<string>()
  const [reupload, setReupload] = useState(false)
  const client = useQueryClient()
  const make = useAction(
    () => api<Batch>('/admin/migrations', { method: 'POST', body: '{}' }),
    (b) => {
      setBatch(b)
      setSelected(b.id)
      setReupload(false)
    },
    false,
  )
  const report = batches.data?.items?.find((r) => r.id === selected)
  const current = selected === batch?.id ? batch : undefined
  const statuses = {
    created: t('migrations.created'),
    ready: t('migrations.previewed'),
    running: t('migrations.running'),
    done: t('migrations.completed'),
  }
  function select(id: string) {
    setSelected(id)
    setReupload(false)
    window.scrollTo({ top: 0 })
  }
  function onResult(r: Report) {
    client.setQueryData<{ items: Report[] }>(['admin', '/migrations'], (previous) => ({
      items: [r, ...(previous?.items ?? []).filter((item) => item.id !== r.id)],
    }))
    select(r.id)
  }
  return (
    <Page
      title={t('migrations.title')}
      subtitle={t('migrations.subtitle')}
      action={
        allowed && (
          <Button disabled={make.isPending} onClick={() => make.mutate()}>
            <Plus />
            {t('migrations.newBatch')}
          </Button>
        )
      }
    >
      {!allowed ? (
        <Denied />
      ) : (
        <>
          <Alert>
            <ShieldAlert />
            <AlertTitle>{t('migrations.packageSafety')}</AlertTitle>
            <AlertDescription>{t('migrations.backupNotice')}</AlertDescription>
          </Alert>
          {report?.status === 'ready' && (
            <div className="flex justify-end">
              <Button variant="outline" size="sm" onClick={() => setReupload(!reupload)}>
                {reupload ? t('migrations.returnToReport') : t('migrations.replace')}
              </Button>
            </div>
          )}
          {report && report.status !== 'created' && !(report.status === 'ready' && reupload) ? (
            <Review
              key={`${report.id}:${report.revision}`}
              report={report}
              execute={can(user, 'migration.execute')}
              onResult={onResult}
            />
          ) : (
            (current || report) && <Upload key={selected} batch={(current || report)!} onPreview={onResult} />
          )}
          <Panel
            title={
              <>
                <span className="flex-1">{t('migrations.batches')}</span>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t('migrations.refresh')}
                  onClick={() => batches.refetch()}
                >
                  <RefreshCw />
                </Button>
              </>
            }
          >
            <Status query={batches} empty={!batches.data?.items?.length}>
              <ul className="divide-y">
                {batches.data?.items?.map((r) => (
                  <li key={r.id} className="flex flex-wrap items-center gap-3 py-3">
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-mono text-sm" title={r.id}>
                        {r.id}
                      </p>
                      <span className="text-xs text-muted-foreground">
                        {t('migrations.expires', { date: date(r.expiresAt) })}
                      </span>
                    </div>
                    <Badge variant="secondary">{statuses[r.status]}</Badge>
                    <Button
                      size="sm"
                      variant={r.id === selected ? 'secondary' : 'outline'}
                      onClick={() => select(r.id)}
                    >
                      {t('migrations.view')}
                    </Button>
                  </li>
                ))}
              </ul>
            </Status>
          </Panel>
        </>
      )}
    </Page>
  )
}
