// Package tools projects explicitly bound Web actions into safe model functions.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
)

var ErrDenied = errors.New("工具未授权或参数无效")

type Call struct {
	Name  string
	Hours int `json:",omitempty"`
}

type Execute func(context.Context, int) (string, error)
type Tool struct {
	Name, Description, Kind, Source string
	Hours                           []int
	Run                             Execute
}

type Registry map[string]Tool

func (r Registry) Register(t Tool) error {
	if !policy.Name(t.Name) || t.Run == nil || t.Name == "finish" || t.Name == "pause" || t.Name == "resume" {
		return ErrDenied
	}
	if _, ok := r[t.Name]; ok {
		return ErrDenied
	}
	if t.Source != "" {
		group, name, ok := strings.Cut(t.Source, "/")
		a, found := spec.Lookup(spec.OnController, group, name)
		if !ok || !found || a.From != spec.Web {
			return ErrDenied
		}
		// Expose only projected parameters. Identity, target and paging stay server-side.
		if len(t.Hours) > 0 {
			field, ok := reflect.TypeOf(a.Req).FieldByName("Hours")
			if !ok || field.Type.Kind() != reflect.Int {
				return ErrDenied
			}
		}
		if t.Description == "" {
			t.Description = a.Doc
		}
	}
	r[t.Name] = t
	return nil
}

func (r Registry) Check(c Call) error {
	t, ok := r[c.Name]
	if !ok || len(t.Hours) == 0 && c.Hours != 0 || len(t.Hours) > 0 && !slices.Contains(t.Hours, c.Hours) {
		return ErrDenied
	}
	return nil
}

func (r Registry) Names() []string {
	names := make([]string, 0, len(r))
	for n := range r {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func Function(name, desc string, fields map[string]any, required []string) map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc, "parameters": map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}}}
}

func (r Registry) Schema(mode string) []map[string]any {
	var out []map[string]any
	for _, n := range r.Names() {
		t := r[n]
		fields := map[string]any{}
		required := []string{}
		if len(t.Hours) > 0 {
			fields["hours"] = map[string]any{"type": "integer", "enum": t.Hours}
			required = append(required, "hours")
		}
		out = append(out, Function(n, t.Description, fields, required))
	}
	for _, n := range []string{"finish", mode} {
		if n != "finish" && !policy.Proposal(mode, n) {
			continue
		}
		desc := "给出结论与建议"
		if n != "finish" {
			action := map[string]string{"pause": "PauseRule", "resume": "ResumeRule"}[n]
			a, ok := spec.Lookup(spec.OnController, "rule", action)
			if !ok || a.From != spec.Web {
				continue
			}
			desc = "仅提出 " + action + " 方案，等待人工审批"
		}
		evidence := map[string]any{"type": "array", "items": map[string]string{"type": "integer"}, "minItems": 1, "maxItems": 8}
		brief := map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"text", "evidence"},
			"properties": map[string]any{"text": map[string]any{"type": "string", "maxLength": 120}, "evidence": evidence},
		}
		fields := map[string]any{
			"updates":  map[string]any{"type": "array", "maxItems": 3, "items": brief},
			"analysis": map[string]any{"type": "string", "maxLength": 400},
			"evidence": evidence,
		}
		out = append(out, Function(n, desc, fields, []string{"analysis", "evidence"}))
	}
	return out
}

func Strict(data []byte, v any) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return ErrDenied
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return ErrDenied
	}
	return nil
}
