import { describe, expect, it } from 'vitest'
import { cn } from '@/lib/utils'

describe('cn', () => {
  it('keeps the last of conflicting Tailwind utilities', () => {
    expect(cn('px-2 py-1', 'px-4')).toBe('py-1 px-4')
  })

  it('drops falsy values so classes can be applied conditionally', () => {
    expect(cn('rounded-md', false, undefined, null, '')).toBe('rounded-md')
  })
})
