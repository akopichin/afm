package server

import (
	"maps"
	"strings"

	"github.com/akopichin/afm/contracts/agentcomm"
	"github.com/akopichin/afm/contracts/config"
)

// A shell step's command is the check itself, not an agent.
const verifyKindShell = "shell"

// The agent-facing roster stays without the display name.
type meshParticipantView struct {
	agentcomm.Participant
	CommandName string `json:"command_name,omitempty"`
}

// Responses keep the raw command next to it for tooltips.
func (s *Server) commandName(command string) string {
	return config.ResolveCommandName(s.commandNames, command)
}

func (s *Server) meshParticipantView(p agentcomm.Participant) meshParticipantView {
	return meshParticipantView{Participant: p, CommandName: s.commandName(p.Command)}
}

func verifyCommandName(kind, command string, commandName func(string) string) string {
	if kind == verifyKindShell {
		return ""
	}
	return commandName(command)
}

// Works on a copy: the bus event and notices.jsonl keep only the raw command.
func presentVerifyData(eventType string, data any, commandName func(string) string) any {
	fields, ok := data.(map[string]any)
	if !ok || !strings.HasPrefix(eventType, "verify_") {
		return data
	}
	kind, _ := fields["kind"].(string)
	command, _ := fields["command"].(string)
	name := verifyCommandName(kind, command, commandName)
	if name == "" {
		return data
	}
	presented := maps.Clone(fields)
	presented["command_name"] = name
	return presented
}
