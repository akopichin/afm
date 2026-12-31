package agentcomm

import (
	"strings"

	"github.com/akopichin/afm/contracts/assistants"
)

// HelperParticipantPrefix starts "helper:<taskID>"; defined here so state need not import the orchestrator.
const HelperParticipantPrefix = "helper:"

// HelperParticipantID is the mesh identity of a stage helper task.
func HelperParticipantID(taskID assistants.TaskID) ParticipantID {
	return ParticipantID(HelperParticipantPrefix + string(taskID))
}

// HelperTaskID returns a helper's task id; false for other participants.
func HelperTaskID(id ParticipantID) (assistants.TaskID, bool) {
	taskID, ok := strings.CutPrefix(string(id), HelperParticipantPrefix)
	return assistants.TaskID(taskID), ok && taskID != ""
}
