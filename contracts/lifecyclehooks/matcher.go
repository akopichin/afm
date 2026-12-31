package lifecyclehooks

// Matches: событие входит в selector и не входит в skip_events.
func (h Hook) Matches(ev EventType) bool {
	in := h.Events.All || containsEvent(h.Events.Events, ev)
	return in && !containsEvent(h.SkipEvents, ev)
}

// MatchesEvent: StageID "" получает все стадии, ID шаблона, все созданные из него, иначе только свою.
func (rh RegisteredHook) MatchesEvent(ev Event) bool {
	return (rh.StageID == "" || rh.StageID == ev.StageID || rh.StageID == ev.Template) && rh.Hook.Matches(ev.Type)
}

func containsEvent(list []EventType, ev EventType) bool {
	for _, e := range list {
		if e == ev {
			return true
		}
	}
	return false
}
