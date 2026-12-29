import { useTranslation } from 'react-i18next'

// lo que se asigna limita solo el heap. con mods, lo demas de Java llega a unos 2 GB
const besideHeapGB = 2

export function RamHint({ ram }: { ram: number }) {
  const { t } = useTranslation()
  return <> {ram > 0 ? t('ram.total', { total: ram + besideHeapGB }) : t('ram.extra', { extra: besideHeapGB })}</>
}
