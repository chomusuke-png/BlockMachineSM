import { type ReactNode, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { chooseConsoleFont, chooseFont, type ConsoleFont, currentConsoleFont, currentFont, type Font, fonts } from '../font'
import { themeChanged } from '../rotation'

export function FontPicker() {
  const { t } = useTranslation()
  const [font, setFont] = useState(currentFont)
  const [consoleFont, setConsoleFont] = useState(currentConsoleFont)

  useEffect(() => {
    const refresh = () => {
      setFont(currentFont())
      setConsoleFont(currentConsoleFont())
    }
    window.addEventListener(themeChanged, refresh)
    return () => window.removeEventListener(themeChanged, refresh)
  }, [])

  function pickConsoleFont(next: ConsoleFont) {
    chooseConsoleFont(next)
    setConsoleFont(next)
  }

  return (
    <div className="form readable">
      <FontCards
        id="font"
        label={t('font.label')}
        current={font}
        sample="Block Machine"
        onChoose={(next) => {
          chooseFont(next)
          setFont(next)
        }}
      />
      <FontCards
        id="console-font"
        label={t('font.console')}
        current={consoleFont}
        sample="[12:00] 0O 1l"
        onChoose={pickConsoleFont}
      >
        <label className="check">
          <input type="checkbox" checked={consoleFont === 'same'} onChange={(event) => pickConsoleFont(event.target.checked ? 'same' : font)} />
          {t('font.same')}
        </label>
      </FontCards>
      {(font === 'galactic' || consoleFont === 'galactic') && <span className="muted small">{t('font.galacticHint')}</span>}
    </div>
  )
}

function FontCards({ id, label, current, sample, onChoose, children }: { id: string; label: string; current: ConsoleFont; sample: string; onChoose: (font: Font) => void; children?: ReactNode }) {
  const { t } = useTranslation()
  return (
    <div className="form-row">
      <span id={`${id}-label`} className="muted">
        {label}
      </span>
      {children}
      {current !== 'same' && (
        <div className="loader-cards font-cards" role="radiogroup" aria-labelledby={`${id}-label`}>
          {fonts.map((font) => (
            <button key={font} type="button" role="radio" aria-checked={font === current} className="slot loader-card" onClick={() => onChoose(font)}>
              <span className="font-sample" data-sample={font} aria-hidden="true">
                {sample}
              </span>
              <span className="shadow">{t(`font.${font}`)}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
