import { Monitor, Moon, Sun } from 'lucide-react'
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useTheme, type ThemePreference } from '@/lib/theme'

const options = [
  { value: 'system', label: 'System', icon: Monitor },
  { value: 'light', label: 'Light', icon: Sun },
  { value: 'dark', label: 'Dark', icon: Moon },
] as const satisfies readonly { value: ThemePreference; label: string; icon: unknown }[]

function isPreference(v: string): v is ThemePreference {
  return options.some((o) => o.value === v)
}

export function ThemeMenu() {
  const [preference, setPreference] = useTheme()
  const current = options.find((o) => o.value === preference) ?? options[0]
  const Icon = current.icon
  const name = `Theme: ${current.label}`
  const noteId = useId()

  // modal={false}: a modal menu locks page scrolling with an injected
  // <style> element, which the Content-Security-Policy blocks.
  return (
    <DropdownMenu modal={false}>
      <Tooltip>
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label={name}>
              <Icon aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent>{name}</TooltipContent>
      </Tooltip>
      {/* The note is not a menu item: arrow keys skip it, and the menu's
          description announces it when the menu opens. */}
      <DropdownMenuContent align="end" className="w-48" aria-describedby={noteId}>
        <DropdownMenuLabel>Theme</DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={preference}
          onValueChange={(v) => {
            if (isPreference(v)) {
              setPreference(v)
            }
          }}
        >
          {options.map((o) => (
            <DropdownMenuRadioItem key={o.value} value={o.value}>
              <o.icon aria-hidden="true" />
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <div id={noteId} className="px-2 py-1.5 text-xs text-muted-foreground">
          Stored in this browser only.
        </div>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
