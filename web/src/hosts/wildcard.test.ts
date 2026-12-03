import { describe, expect, it } from 'vitest'
import { hasWildcard, isWildcard, missingApexes } from './wildcard'

describe('wildcard helpers', () => {
  it('recognises a leading star label only', () => {
    expect(isWildcard('*.example.com')).toBe(true)
    expect(isWildcard('a.example.com')).toBe(false)
    expect(isWildcard('a.*.example.com')).toBe(false)
    expect(hasWildcard(['a.example.com', '*.example.org'])).toBe(true)
    expect(hasWildcard([])).toBe(false)
  })

  it('suggests the apex of each wildcard that the host does not list', () => {
    expect(missingApexes(['*.example.com'])).toEqual(['example.com'])
    expect(missingApexes(['*.example.com', 'example.com'])).toEqual([])
    expect(missingApexes(['*.a.test', '*.b.test', 'b.test'])).toEqual(['a.test'])
    expect(missingApexes(['app.example.com'])).toEqual([])
    expect(missingApexes(['*.'])).toEqual([])
  })
})
