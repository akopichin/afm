package flow

import (
	"encoding/json"

	"github.com/akopichin/afm/contracts/budget"
)

// UnmarshalJSON rejects a null or repeated Budget.
func (f *Flow) UnmarshalJSON(data []byte) error {
	if err := rejectBudgetJSON(data); err != nil {
		return err
	}
	type plain Flow // no methods, so decoding does not recurse
	return json.Unmarshal(data, (*plain)(f))
}

// UnmarshalJSON rejects a null or repeated Budget.
func (s *Stage) UnmarshalJSON(data []byte) error {
	if err := rejectBudgetJSON(data); err != nil {
		return err
	}
	type plain Stage // no methods, so decoding does not recurse
	return json.Unmarshal(data, (*plain)(s))
}

// UnmarshalJSON rejects a null or repeated Budget.
func (m *TeamMember) UnmarshalJSON(data []byte) error {
	if err := rejectBudgetJSON(data); err != nil {
		return err
	}
	type plain TeamMember // no methods, so decoding does not recurse
	return json.Unmarshal(data, (*plain)(m))
}

// UnmarshalJSON rejects a null or repeated Budget.
func (a *StageAssistant) UnmarshalJSON(data []byte) error {
	if err := rejectBudgetJSON(data); err != nil {
		return err
	}
	type plain StageAssistant // no methods, so decoding does not recurse
	return json.Unmarshal(data, (*plain)(a))
}

// Flow values from JSON (journal, dynamic stages): a *budget.Spec would read a null Budget as none.
func rejectBudgetJSON(data []byte) error { return budget.RejectNullField(data, "Budget") }
