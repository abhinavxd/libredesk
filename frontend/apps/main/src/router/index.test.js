// @vitest-environment jsdom
import { expect, it } from 'vitest'
import router from '@main/router'

const ids = { id: '12', uuid: '0b0e2a4c-5f0d-4c1e-9a56-0f6a3f1d2c3b', teamID: '3', viewID: '4' }
const pages = router
  .getRoutes()
  .map(({ name, path }) => ({ name, keys: Object.keys(ids).filter((key) => path.includes(`:${key}`)) }))
  .filter(({ name, keys }) => name && keys.length > 0)

const opens = ({ name, keys }, changed = {}) => {
  const params = Object.fromEntries(keys.map((key) => [key, changed[key] || ids[key]]))
  return router.resolve(router.resolve({ name, params }).path).matched.some((route) => route.name === name)
}

it('opens every page that has an id in its link', () => {
  expect(pages.length).toBeGreaterThan(20)
  expect(pages.filter((page) => !opens(page))).toEqual([])
})

it('opens no page when an id holds a path', () => {
  const opened = pages.flatMap((page) =>
    page.keys.filter((key) => opens(page, { [key]: '../../uploads/7' })).map((key) => `${page.name} ${key}`)
  )
  expect(opened).toEqual([])
})
