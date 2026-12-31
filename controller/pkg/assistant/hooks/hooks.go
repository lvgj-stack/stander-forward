package hooks

import "context"

type Event struct {
	Kind, Text string
	Refs       []int64
}

type Hooks struct {
	// Before verifies the live resource and task ownership, including after model I/O.
	Before func(context.Context) error
	// Commit persists the check point together with this event and returns its sequence.
	Commit func(Event) (int64, error)
}

func (h Hooks) Emit(kind, text string, refs ...int64) error {
	_, err := h.Commit(Event{kind, text, refs})
	return err
}
