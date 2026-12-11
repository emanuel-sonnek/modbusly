import type { ComponentProps, MouseEvent } from 'react'
import { navigate } from '@/lib/router'

type LinkProps = ComponentProps<'a'> & { href: string }

/**
 * An in-app link: a real <a href> (so it can be opened in a new tab and is
 * announced as a link) that navigates with the History API on a plain
 * left click.
 */
export function Link({ href, onClick, ...props }: LinkProps) {
  function handleClick(event: MouseEvent<HTMLAnchorElement>) {
    onClick?.(event)
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return
    }
    event.preventDefault()
    navigate(href)
  }
  return <a href={href} onClick={handleClick} {...props} />
}
