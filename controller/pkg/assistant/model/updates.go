package model

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
)

// A brief is a public finding with citations, independent of the eventual decision.
// Parse only complete array members, never partial text or vendor reasoning fields.
type Brief struct {
	Text     string
	Evidence []int64
}

func (r Request) updates(msg message, sent *int) error {
	if r.Brief == nil || len(msg.Calls) != 1 {
		return nil
	}
	f := msg.Calls[0].Function
	if f.Name != "finish" && !policy.Proposal(r.Task.Mode, f.Name) {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(f.Arguments))
	dec.DisallowUnknownFields()
	if tok, _ := dec.Token(); tok != json.Delim('{') {
		return nil
	}
	if key, _ := dec.Token(); key != "updates" {
		return nil
	}
	if tok, _ := dec.Token(); tok != json.Delim('[') {
		return nil
	}
	for i := 0; dec.More(); i++ {
		if i >= 3 {
			return ErrModel
		}
		var b Brief
		if err := dec.Decode(&b); err != nil {
			return nil
		}
		if i < *sent {
			continue
		}
		if utf8.RuneCountInString(b.Text) > 120 || r.Task.Validate(Step{"finish", b.Text, b.Evidence}) != nil {
			return ErrModel
		}
		if err := r.Brief(b); err != nil {
			return err
		}
		*sent = i + 1
	}
	return nil
}
