import { inject } from 'vue'

export const DRILLDOWN_KEY = Symbol('report-drilldown')

// Returns the page's function that opens the conversations behind a number. Its second argument names the period when it differs from the page's.
export const useDrilldown = () => inject(DRILLDOWN_KEY, () => {})
