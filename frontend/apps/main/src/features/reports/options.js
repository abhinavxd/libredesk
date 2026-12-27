import { inject } from 'vue'
import { useReportFiltersStore } from '@main/stores/reportFilters'

export const OPTIONS_KEY = Symbol('report-options')

// Returns the statistic and the business hours setting that values are written with. A card can have its own.
export const useReportOptions = () => inject(OPTIONS_KEY, () => useReportFiltersStore().state, true /** treatDefaultAsFactory **/)
