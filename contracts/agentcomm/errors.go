package agentcomm

import "github.com/akopichin/afm/contracts/assistants"

// ErrorCode is an alias of assistants.ErrorCode: one error vocabulary for HTTP mapping.
type ErrorCode = assistants.ErrorCode

const (
	// CodeRecipientUnreachable: the recipient is allowed but cannot receive now.
	CodeRecipientUnreachable ErrorCode = "recipient_unreachable"
	// CodeThreadClosed: the thread is closed; waits on it resolve with this code, not as an answer.
	CodeThreadClosed ErrorCode = "thread_closed"
	// CodeWaitCycle: the wait would close a cycle where nobody can move; a counter-question is not one.
	CodeWaitCycle ErrorCode = "wait_cycle"
	// CodeMessagingUnsupported: the executor has no verified messaging path; never report delivery instead.
	CodeMessagingUnsupported ErrorCode = "messaging_unsupported"
)
