import { useTranslation } from 'react-i18next'

// el maximo limita solo el heap. con mods, lo demas de Java llega a unos 2 GB
const besideHeapGB = 2

interface Props {
  id: string
  min: number
  max: number
  onMin: (min: number) => void
  onMax: (max: number) => void
  // los del programa valen para los servidores que dejan los suyos en 0
  program?: boolean
}

export function RamFields({ id, min, max, onMin, onMax, program }: Props) {
  const { t } = useTranslation()
  return (
    <>
      <div className="form-row">
        <label htmlFor={`${id}-min-ram`}>{t('ram.min')}</label>
        <input
          id={`${id}-min-ram`}
          type="number"
          min={0}
          max={max || undefined}
          className="field"
          value={min}
          onChange={(e) => onMin(Number(e.target.value))}
          aria-describedby={`${id}-min-ram-hint`}
        />
        <span id={`${id}-min-ram-hint`} className="muted small">
          {t('ram.minHint')} {t(program ? 'ram.reserve' : 'ram.program')}
        </span>
      </div>
      <div className="form-row">
        <label htmlFor={`${id}-ram`}>{t('ram.max')}</label>
        <input
          id={`${id}-ram`}
          type="number"
          min={program ? 1 : 0}
          className="field"
          value={max}
          onChange={(e) => onMax(Number(e.target.value))}
          aria-describedby={`${id}-ram-hint`}
        />
        <span id={`${id}-ram-hint`} className="muted small">
          {t(program ? 'global.ramGBHint' : 'ram.program')} {max > 0 ? t('ram.total', { total: max + besideHeapGB }) : t('ram.extra', { extra: besideHeapGB })}
        </span>
      </div>
    </>
  )
}
