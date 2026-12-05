// Helpers of the report breakdown table (per agent, team, inbox or tag).

const activity = (row) => row.conversations + row.resolved + row.open + row.replies + row.csat_responses

// filterBreakdownRows keeps the rows whose name matches search and, with hideInactive, those
// with any activity in the range.
export function filterBreakdownRows (rows, { search = '', hideInactive = false, nameOf = (r) => r.name } = {}) {
  const q = search.trim().toLocaleLowerCase()
  return rows.filter((row) => {
    if (hideInactive && activity(row) === 0) return false
    return !q || nameOf(row).toLocaleLowerCase().includes(q)
  })
}

// sortBreakdownRows sorts by a column, names alphabetically and numbers by value. Empty times
// (0, no data) always go last, so "fastest first" does not start with the rows without replies.
export function sortBreakdownRows (rows, key, desc = true, nameOf = (r) => r.name) {
  const dir = desc ? -1 : 1
  return [...rows].sort((a, b) => {
    if (key === 'name') return dir * nameOf(a).localeCompare(nameOf(b))
    const av = a[key] || 0
    const bv = b[key] || 0
    if (av === 0 && bv !== 0) return 1
    if (bv === 0 && av !== 0) return -1
    if (av !== bv) return dir * (av - bv)
    return nameOf(a).localeCompare(nameOf(b))
  })
}
