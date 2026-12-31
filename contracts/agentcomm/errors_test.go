package agentcomm

import (
	"testing"

	"github.com/akopichin/afm/contracts/assistants"
)

// compiles only if the two ErrorCode types are the same
func acceptsAssistantsErrorCode(c assistants.ErrorCode) assistants.ErrorCode { return c }

func TestErrorCode_IsAssistantsErrorCode(t *testing.T) {
	got := acceptsAssistantsErrorCode(CodeThreadClosed)
	if string(got) != "thread_closed" {
		t.Fatalf("CodeThreadClosed = %q, want %q", got, "thread_closed")
	}
}

func TestErrorCode_NewCodesAreDistinctAndStable(t *testing.T) {
	codes := map[ErrorCode]string{
		CodeRecipientUnreachable: "recipient_unreachable",
		CodeThreadClosed:         "thread_closed",
		CodeWaitCycle:            "wait_cycle",
		CodeMessagingUnsupported: "messaging_unsupported",
	}
	seen := make(map[string]bool, len(codes))
	for code, want := range codes {
		if string(code) != want {
			t.Errorf("code %v = %q, want %q", code, string(code), want)
		}
		if seen[string(code)] {
			t.Errorf("duplicate error code string %q", code)
		}
		seen[string(code)] = true
	}
}
