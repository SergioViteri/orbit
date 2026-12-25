import { Lock, People } from 'reicon-react'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

/**
 * Workspace or Private for a teamspace, with the look of `ProjectVisibilityChoice`. Private can be disabled on its
 * own: the default teamspace stays open to the workspace.
 */
export function TeamspaceVisibilityChoice({
  isPrivate,
  disabled,
  privateDisabled,
  onChange,
}: {
  isPrivate: boolean
  disabled?: boolean
  privateDisabled?: boolean
  onChange: (isPrivate: boolean) => void
}) {
  return (
    <ToggleGroup
      variant="outline"
      orientation="vertical"
      className="w-full"
      disabled={disabled}
      value={[isPrivate ? 'private' : 'workspace']}
      onValueChange={(value) => {
        // a press on the chosen one must not leave the teamspace without a choice
        const next = value.at(-1)
        if (next === 'workspace' || next === 'private') onChange(next === 'private')
      }}
    >
      <ToggleGroupItem value="workspace" className="h-auto flex-col items-start gap-0.5 py-2 whitespace-normal">
        <span className="flex items-center gap-1.5">
          <People aria-hidden />
          Workspace
        </span>
        <span className="text-xs font-normal text-muted-foreground">Everyone in the workspace can see it.</span>
      </ToggleGroupItem>
      <ToggleGroupItem value="private" disabled={privateDisabled} className="h-auto flex-col items-start gap-0.5 py-2 whitespace-normal">
        <span className="flex items-center gap-1.5">
          <Lock aria-hidden />
          Private
        </span>
        <span className="text-xs font-normal text-muted-foreground">Only the people below, plus owners and admins.</span>
      </ToggleGroupItem>
    </ToggleGroup>
  )
}
