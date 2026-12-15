package event

import "fmt"

func Validate(e Event) error {
	switch e.Kind {
	case KindToolStart, KindToolEnd:
		if e.ToolUseID == "" {
			return fmt.Errorf("%s: %w", e.Kind, ErrMissingToolUse)
		}
	case KindSubagentStart, KindSubagentEnd:
		if e.AgentID == "" {
			return fmt.Errorf("%s: %w", e.Kind, ErrMissingAgent)
		}
	case KindSessionStart, KindSessionEnd, KindTurnStart, KindTurnEnd:
	default:
		return fmt.Errorf("%q: %w", e.Kind, ErrUnknownKind)
	}
	if e.SessionID == "" {
		return fmt.Errorf("%s: %w", e.Kind, ErrMissingSession)
	}
	return nil
}
