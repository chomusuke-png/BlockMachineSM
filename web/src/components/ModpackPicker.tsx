import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ApiError, api, type Pack, type PackHit, type PackSource, type PackVersion, type PluginResults } from '../api'
import { useSession } from '../session'
import { DropHint } from './DropHint'
import { formatBytes } from './helpers'
import { LoaderIcon } from './LoaderIcon'
import { PixelIcon } from './PixelIcon'
import { ErrorAlert } from './ui'
import { useFileDrop } from './useFileDrop'

const searchDelayMs = 350

export interface ChosenPack {
  preview: Pack
  // solo si salio de un sitio: de ahi se saca otra version
  hit?: PackHit
  version?: string
}

type Tab = PackSource | 'upload'

const tabs: [Tab, string][] = [
  ['modrinth', 'Modrinth'],
  ['curseforge', 'CurseForge'],
  ['upload', ''],
]

// el nombre de la instancia es tambien el de su carpeta
export function packName(title: string): string {
  return title
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .slice(0, 40)
    .replace(/^-+|-+$/g, '')
}

export function ModpackPicker({ chosen, onChoose }: { chosen: ChosenPack | null; onChoose: (pack: ChosenPack | null) => void }) {
  const { t } = useTranslation()
  const [tab, setTab] = useState<Tab>('modrinth')
  const [opening, setOpening] = useState(false)
  const [error, setError] = useState<unknown>(null)
  // si se elige otro o se sale mientras uno se lee, el que llega tarde no cuenta
  const asked = useRef(0)
  useEffect(() => () => void asked.current++, [])

  async function open(hit: PackHit, version = '') {
    const turn = ++asked.current
    setOpening(true)
    setError(null)
    try {
      const preview = await api.openPack(hit.source, hit.id, version)
      if (turn === asked.current) onChoose({ preview, hit, version })
    } catch (err) {
      if (turn === asked.current) setError(err)
    }
    if (turn === asked.current) setOpening(false)
  }

  if (chosen) {
    const { preview, hit } = chosen
    return (
      <>
        <ErrorAlert error={error} />
        <div className="slot plugin-row">
          {hit?.icon ? <img src={hit.icon} alt="" width={40} height={40} referrerPolicy="no-referrer" /> : <LoaderIcon type={preview.loader} />}
          <div className="plugin-text">
            <span>
              {preview.name} {preview.version}
            </span>
            <span className="muted small">
              {t('modpack.summary', { loader: preview.loader, version: preview.mcVersion, count: preview.mods + preview.optional })}
            </span>
          </div>
          <button type="button" className="btn btn-small" disabled={opening} onClick={() => onChoose(null)}>
            {t('modpack.change')}
          </button>
        </div>
        {hit && <VersionSelect hit={hit} current={chosen.version ?? ''} disabled={opening} onChange={(version) => void open(hit, version)} />}
        {opening && <Reading text={t('modpack.opening')} />}
      </>
    )
  }

  return (
    <>
      <div className="tabs" role="tablist" aria-label={t('modpack.sources')}>
        {tabs.map(([id, name]) => (
          <button
            key={id}
            type="button"
            role="tab"
            className="btn btn-small"
            aria-selected={tab === id}
            disabled={opening}
            onClick={() => {
              setTab(id)
              setError(null)
            }}
          >
            {name || t('modpack.upload')}
          </button>
        ))}
      </div>
      <ErrorAlert error={error} />
      {opening && <Reading text={t('modpack.opening')} />}
      {tab === 'upload' ? <PackUpload onRead={(preview) => onChoose({ preview })} /> : <PackSearch key={tab} source={tab} busy={opening} onChoose={(hit) => void open(hit)} />}
    </>
  )
}

function Reading({ text }: { text: string }) {
  return (
    <div className="alert alert-info" role="status">
      {text}
    </div>
  )
}

function VersionSelect({ hit, current, disabled, onChange }: { hit: PackHit; current: string; disabled: boolean; onChange: (version: string) => void }) {
  const { t } = useTranslation()
  const [versions, setVersions] = useState<PackVersion[]>([])
  useEffect(() => {
    let active = true
    api.packVersions(hit.source, hit.id).then(
      (found) => active && setVersions(found.versions),
      () => undefined,
    )
    return () => {
      active = false
    }
  }, [hit.source, hit.id])
  if (versions.length < 2) return null
  // sin elegir se usa la ultima que no sea de prueba, igual que el panel
  const latest = (versions.find((version) => !version.channel) ?? versions[0]).id
  return (
    <div className="form-row">
      <label htmlFor="pack-version">{t('modpack.version')}</label>
      <select id="pack-version" className="field" value={current || latest} disabled={disabled} onChange={(event) => onChange(event.target.value)}>
        {versions.map((version) => (
          <option key={version.id} value={version.id}>
            {[version.name, version.mcVersions.join(', '), version.channel].filter(Boolean).join(' · ')}
          </option>
        ))}
      </select>
    </div>
  )
}

function PackSearch({ source, busy, onChoose }: { source: PackSource; busy: boolean; onChoose: (hit: PackHit) => void }) {
  const { t, i18n } = useTranslation()
  const { admin } = useSession()
  const [text, setText] = useState('')
  const [hits, setHits] = useState<PackHit[] | null>(null)
  const [pages, setPages] = useState(1)
  const [more, setMore] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [keyProblem, setKeyProblem] = useState<PluginResults['curseforge']>()
  const [error, setError] = useState<unknown>(null)
  const query = text.trim()
  const showing = useRef(query)

  useEffect(() => {
    let active = true
    showing.current = query
    const timer = setTimeout(
      () => {
        api.searchPacks(source, query, 0).then(
          (results) => {
            if (!active) return
            setHits(results.hits)
            setMore(results.more)
            setPages(1)
            setKeyProblem(results.curseforge)
            setError(null)
          },
          (err) => active && setError(err),
        )
      },
      query ? searchDelayMs : 0,
    )
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [source, query])

  async function loadMore() {
    setLoadingMore(true)
    try {
      const results = await api.searchPacks(source, query, pages)
      if (showing.current === query) {
        setHits((current) => [...(current ?? []), ...results.hits.filter((hit) => !current?.some((known) => known.id === hit.id))])
        setPages(pages + 1)
        setMore(results.more)
      }
    } catch (err) {
      setError(err)
    }
    setLoadingMore(false)
  }

  return (
    <>
      <span className="search-field">
        <PixelIcon name="search" />
        <input
          type="search"
          className="field"
          value={text}
          placeholder={t('modpack.placeholder')}
          aria-label={t('modpack.placeholder')}
          onChange={(event) => setText(event.target.value)}
          // esta dentro del formulario: Enter pasaria al paso siguiente
          onKeyDown={(event) => event.key === 'Enter' && event.preventDefault()}
        />
      </span>
      {source === 'modrinth' && (
        <p className="muted small" style={{ margin: 0 }}>
          {t('modpack.onlyServers')}
        </p>
      )}
      {keyProblem && (
        <div className="alert alert-info">
          {t(`mods.curseforge.${keyProblem}`)} {admin ? <Link to="/settings/connections#curseforge">{t('mods.curseforge.settings')}</Link> : t('mods.curseforge.askAdmin')}
        </div>
      )}
      <ErrorAlert error={error} />
      {!hits && !error && (
        <p className="muted" style={{ margin: 0 }}>
          {t('common.loading')}
        </p>
      )}
      {hits?.length === 0 && !keyProblem && (
        <p className="muted" style={{ margin: 0 }}>
          {t('modpack.empty')}
        </p>
      )}
      {hits && hits.length > 0 && (
        <div className="plugin-list">
          {hits.map((hit) => (
            <div key={hit.id} className="slot plugin-row">
              {hit.icon ? <img src={hit.icon} alt="" width={40} height={40} loading="lazy" referrerPolicy="no-referrer" /> : <span className="plugin-noicon" />}
              <div className="plugin-text">
                <a href={hit.url} target="_blank" rel="noreferrer">
                  {hit.title}
                </a>
                <span className="muted small">
                  {[[...hit.loaders, hit.mcVersion].filter(Boolean).join(' '), hit.author, t('plugins.downloads', { downloads: hit.downloads.toLocaleString(i18n.language) })].filter(Boolean).join(' · ')}
                </span>
                <span className="small">{hit.description}</span>
                {hit.external && <span className="small plugin-warning">{t('modpack.external')}</span>}
              </div>
              {hit.external ? (
                <a className="btn btn-small" href={hit.url} target="_blank" rel="noreferrer">
                  {t('plugins.page')}
                </a>
              ) : (
                <button type="button" className="btn btn-green btn-small" disabled={busy} aria-label={`${t('modpack.choose')} ${hit.title}`} onClick={() => onChoose(hit)}>
                  {t('modpack.choose')}
                </button>
              )}
            </div>
          ))}
          {more && (
            <button type="button" className="btn btn-small" disabled={loadingMore} onClick={() => void loadMore()}>
              {t('plugins.more')}
            </button>
          )}
        </div>
      )}
    </>
  )
}

function PackUpload({ onRead }: { onRead: (pack: Pack) => void }) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [sending, setSending] = useState<{ file: string; percent: number } | null>(null)
  const [error, setError] = useState<unknown>(null)
  const abort = useRef<AbortController | null>(null)
  useEffect(() => () => abort.current?.abort(), [])

  async function send(file: File | undefined) {
    if (!file) return
    const controller = new AbortController()
    abort.current = controller
    setError(null)
    setSending({ file: file.name, percent: 0 })
    try {
      const preview = await api.uploadPack(file, (sent) => setSending({ file: file.name, percent: file.size ? Math.floor((sent / file.size) * 100) : 100 }), controller.signal)
      onRead(preview)
    } catch (err) {
      if (controller.signal.aborted) return
      setError(err)
      setSending(null)
    }
  }

  const drop = useFileDrop(!sending, (files) => void send(files[0]))

  return (
    <>
      <ErrorAlert error={error} />
      <div className="slot pack-drop drop-zone" {...drop.zone}>
        {drop.over && <DropHint text={t('modpack.drop')} />}
        <PixelIcon name="upload-file" />
        {sending ? (
          <span role="status">{sending.percent < 100 ? t('modpack.uploading', sending) : t('modpack.reading')}</span>
        ) : (
          <>
            <span>{t('modpack.drop')}</span>
            <span className="muted small">{t('modpack.dropHint')}</span>
            <button type="button" className="btn btn-small" onClick={() => input.current?.click()}>
              {t('modpack.pickFile')}
            </button>
          </>
        )}
        <input
          ref={input}
          type="file"
          accept=".mrpack,.zip"
          hidden
          onChange={(event) => {
            void send(event.target.files?.[0])
            event.target.value = ''
          }}
        />
      </div>
    </>
  )
}

export function PackReview({ pack, optional, onOptional, onChange }: { pack: Pack; optional: boolean; onOptional: (optional: boolean) => void; onChange: (pack: Pack) => void }) {
  const { t, i18n } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [error, setError] = useState<unknown>(null)
  const [sending, setSending] = useState(false)

  async function add(files: File[]) {
    if (files.length === 0) return
    setSending(true)
    setError(null)
    // de a uno, para que uno que no es no frene a los demas
    for (const file of files) {
      try {
        onChange(await api.uploadPackFiles(pack.id, [file]))
      } catch (err) {
        setError(err instanceof ApiError ? err : new Error(String(err)))
      }
    }
    setSending(false)
  }

  const drop = useFileDrop(pack.manual.length > 0 && !sending, (files) => void add(files))
  const rows: [string, string][] = [
    [t('modpack.review'), `${pack.name} ${pack.version}`],
    [t('modpack.server'), `${pack.loader} ${pack.mcVersion} · ${pack.loaderVersion}`],
    [t('modpack.mods'), String(pack.mods + (optional ? pack.optional : 0))],
  ]
  if (pack.clientOnly > 0) rows.push([t('modpack.clientOnly'), String(pack.clientOnly)])
  rows.push([t('modpack.size'), formatBytes(optional ? pack.allBytes : pack.bytes, i18n.language)])

  return (
    <>
      <div className="slot" style={{ padding: '6px 12px' }}>
        {rows.map(([label, value]) => (
          <div key={label} className="kv review-row">
            <span className="muted">{label}</span>
            <span style={{ whiteSpace: value.length < 12 ? 'nowrap' : undefined }}>{value}</span>
          </div>
        ))}
      </div>
      {pack.optional > 0 && (
        <label className="check">
          <input type="checkbox" checked={optional} onChange={(event) => onOptional(event.target.checked)} />
          {t('modpack.optional', { count: pack.optional })}
        </label>
      )}
      <ErrorAlert error={error} />
      {pack.manual.length > 0 && (
        <div className="alert alert-warn drop-zone" style={{ display: 'flex', flexDirection: 'column', gap: 10 }} {...drop.zone}>
          {drop.over && <DropHint text={t('modpack.pickFile')} />}
          <span>{t('modpack.manual', { count: pack.manual.length })}</span>
          {pack.manual.map((file) => (
            <div key={file.name} className="kv" style={{ alignItems: 'center', flexWrap: 'wrap' }}>
              <span style={{ flex: '1 1 180px', overflowWrap: 'anywhere' }}>{file.name}</span>
              {file.ready ? (
                <span style={{ color: 'var(--green)' }}>{t('modpack.manualReady')}</span>
              ) : (
                file.url && (
                  <a className="btn btn-small" href={file.url} target="_blank" rel="noreferrer" aria-label={t('modpack.openPageOf', { name: file.title ?? file.name })}>
                    {t('modpack.openPage')}
                  </a>
                )
              )}
            </div>
          ))}
          <span className="small">{t('modpack.manualHint')}</span>
          <button type="button" className="btn btn-small" style={{ alignSelf: 'flex-start' }} disabled={sending} onClick={() => input.current?.click()}>
            {t('modpack.pickFile')}
          </button>
          <input
            ref={input}
            type="file"
            accept=".jar,.zip"
            multiple
            hidden
            onChange={(event) => {
              void add([...(event.target.files ?? [])])
              event.target.value = ''
            }}
          />
        </div>
      )}
    </>
  )
}
