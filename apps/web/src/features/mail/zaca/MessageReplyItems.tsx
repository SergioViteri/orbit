// Reply, Reply all, Forward and Forward as attachment in the menu of one message (Zacatrus): they answer that
// message, not the newest of the thread as the reply row does (see otherMessageDraft.ts for a draft of
// another message).
import { ForwardRight, Paperclip, Reply } from 'reicon-react'
import type { MailMessageView } from '@orbit/api/generated/types.gen'
import { DropdownMenuItem, DropdownMenuSeparator } from '@/components/ui/dropdown-menu'
import type { ReplyMode } from '@/features/mail/compose/ThreadReply'

export function MessageReplyItems({ message, onReply }: { message: MailMessageView; onReply: (mode: ReplyMode) => void }) {
  return (
    <>
      <DropdownMenuItem onClick={() => onReply('reply')}>
        <Reply />
        Reply
      </DropdownMenuItem>
      {message.to.length + message.cc.length > 1 ? (
        <DropdownMenuItem onClick={() => onReply('reply_all')}>
          <Reply />
          Reply all
        </DropdownMenuItem>
      ) : null}
      <DropdownMenuItem onClick={() => onReply('forward')}>
        <ForwardRight />
        Forward
      </DropdownMenuItem>
      <DropdownMenuItem onClick={() => onReply('forward_attached')}>
        <Paperclip />
        Forward as attachment
      </DropdownMenuItem>
      <DropdownMenuSeparator />
    </>
  )
}
