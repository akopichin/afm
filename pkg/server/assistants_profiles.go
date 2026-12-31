package server

import (
	"encoding/json"
	"net/http"

	"github.com/akopichin/afm/contracts/assistants"
)

// AssistantProfilesService: nil выключает capability, маршрут отвечает 404.
type AssistantProfilesService interface {
	// Пустой stageID: агент рана. Неизвестная стадия: assistants.CodeNotFound, script-стадия: assistants.CodeInvalidRequest.
	Profiles(stageID string) ([]assistants.ProfileView, error)
	// source: "flow"/"project"/"global"/"default".
	MaxDepth() (depth int, source string)
}

// Command не содержит argv и секретов; CommandSource: профиль, стадия или client.command.
type assistantProfileView struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	Command           string `json:"command"`
	CommandName       string `json:"command_name,omitempty"`
	CommandSource     string `json:"command_source"`
	RuntimeContext    string `json:"runtime_context"`
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailable_reason,omitempty"`
}

type assistantProfilesResponse struct {
	Profiles       []assistantProfileView `json:"profiles"`
	MaxDepth       int                    `json:"max_depth"`
	MaxDepthSource string                 `json:"max_depth_source"`
}

// Только чтение: профили из HTTP-запроса не создаются.
func (s *Server) handleAssistantProfiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	views, err := s.assistantProfiles.Profiles(r.URL.Query().Get("stage_id"))
	if err != nil {
		s.writeError(w, err)
		return
	}
	resp := assistantProfilesResponse{Profiles: make([]assistantProfileView, 0, len(views))}
	for _, v := range views {
		resp.Profiles = append(resp.Profiles, assistantProfileView{
			ID:                string(v.ID),
			Title:             v.Title,
			Command:           v.Command,
			CommandName:       s.commandName(v.Command),
			CommandSource:     string(v.CommandSource),
			RuntimeContext:    string(v.RuntimeContext),
			Available:         v.Available,
			UnavailableReason: v.UnavailableReason,
		})
	}
	resp.MaxDepth, resp.MaxDepthSource = s.assistantProfiles.MaxDepth()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
