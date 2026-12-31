package agentcomm

import "time"

const (
	// MaxBodyBytes limits one Message.Body.
	MaxBodyBytes = 16 * 1024
	// MaxRecipients limits explicit recipients of a message.
	MaxRecipients = 8
	// MaxThreadMembers limits the agents of a thread; the human does not count.
	MaxThreadMembers = 8
	// MaxArtifactRefs limits artifact references of a message or board entry.
	MaxArtifactRefs = 8
	// MaxInboxUnread limits accepted, undelivered messages of one participant.
	MaxInboxUnread = 200
	// MaxInboxPassive limits passive turn results, counted apart so they never crowd out waking messages.
	MaxInboxPassive = 200
	// MaxHumanInbox: the human's index drops its oldest entries; the messages stay in threads.
	MaxHumanInbox = 1000
	// MaxThreadMessages is the cap when ThreadBudgets.MaxMessages is zero.
	MaxThreadMessages = 200
	// MaxBoardNotify keeps a publish's journal record small enough for a retry to read back.
	MaxBoardNotify = 16
	// MaxCausalHops bounds the cycle check walk.
	MaxCausalHops = 12
	// MaxActiveLoops limits active loops of a run.
	MaxActiveLoops = 16
	// MaxLoopPromptBytes leaves room for the tick header within MaxBodyBytes.
	MaxLoopPromptBytes = MaxBodyBytes - 512
)

// MinLoopInterval is the shortest loop interval.
const MinLoopInterval = time.Second
