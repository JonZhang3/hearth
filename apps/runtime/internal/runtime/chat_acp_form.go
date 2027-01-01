package runtime

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// acpField is a field of a form, which becomes a question.
type acpField struct {
	id, kind string
	choices  []string
	// other is the field for an answer that is not one of the choices.
	other string
}

// askForm shows a form as questions, such as one of an MCP server. outcome is the
// field of the answer that tells whether the user filled it in. own is the tool call
// of a form that the CLI made itself, whose message only counts the questions.
func (t *acpTurn) askForm(message acpMessage, outcome, own string) error {
	cancelled := map[string]any{outcome: "cancel"}
	var form struct {
		ToolCallID string `json:"toolCallId"`
		Mode       string `json:"mode"`
		Message    string `json:"message"`
		Schema     struct {
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(message.Params, &form); err != nil {
		return err
	}
	names, properties, err := formProperties(form.Schema.Properties)
	if err != nil || len(names) == 0 || form.Mode != "" && form.Mode != "form" {
		return t.acp.respond(message.ID, cancelled)
	}
	var fields []acpField
	var questions []any
	for _, name := range names {
		property := properties[name]
		if base, ok := strings.CutSuffix(name, "_other"); ok && properties[base] != nil {
			continue
		}
		field := acpField{id: name, kind: chatProviderString(property, "type")}
		question := map[string]any{"id": name, "question": cmp.Or(chatProviderString(property, "title", "description"), name), "required": slices.Contains(form.Schema.Required, name)}
		if form.Message != "" && (form.ToolCallID == "" || form.ToolCallID != own) {
			question["header"] = form.Message
		}
		if properties[name+"_other"] != nil {
			field.other = name + "_other"
		}
		choices := property
		if field.kind == "array" {
			choices, question["multiSelect"] = chatProviderObject(property, "items"), true
		}
		var options []any
		for _, key := range []string{"oneOf", "anyOf", "enum"} {
			for i, raw := range historyRows(choices[key]) {
				choice := accountObject(raw)
				if choice == nil {
					value := fmt.Sprint(raw)
					choice = map[string]any{"const": value, "title": value}
					if labels := historyRows(choices["enumNames"]); i < len(labels) {
						choice["title"] = labels[i]
					}
				}
				value := fmt.Sprint(choice["const"])
				field.choices = append(field.choices, value)
				options = append(options, map[string]any{"value": value, "label": cmp.Or(chatProviderString(choice, "title"), value), "description": choice["description"]})
			}
		}
		if field.kind == "boolean" {
			options = []any{map[string]any{"value": "true", "label": "true"}, map[string]any{"value": "false", "label": "false"}}
		}
		if options != nil {
			question["options"], question["allowCustom"] = options, field.other != ""
		}
		fields, questions = append(fields, field), append(questions, question)
	}
	payload := map[string]any{"itemId": form.ToolCallID, "questions": questions, "canCancel": true}
	return t.ask("provider.question", message.ID, payload, cancelled, func(_ string, answers map[string][]string) any {
		return map[string]any{outcome: "accept", "content": acpFormAnswers(fields, answers)}
	})
}

// acpFormAnswers puts answers in the types that the form's fields have.
func acpFormAnswers(fields []acpField, answers map[string][]string) map[string]any {
	content := map[string]any{}
	for _, field := range fields {
		var chosen []string
		for _, answer := range answers[field.id] {
			if field.other != "" && !slices.Contains(field.choices, answer) {
				content[field.other] = answer
			} else {
				chosen = append(chosen, answer)
			}
		}
		if len(chosen) == 0 {
			continue
		}
		switch field.kind {
		case "array":
			content[field.id] = chosen
		case "boolean":
			content[field.id] = chosen[0] == "true"
		case "number", "integer":
			content[field.id] = chosen[0] // Whoever asked says what is wrong with it.
			if number, err := strconv.ParseFloat(strings.TrimSpace(chosen[0]), 64); err == nil {
				content[field.id] = number
			}
		default:
			content[field.id] = chosen[0]
		}
	}
	return content
}

// formProperties reads the fields of a form and their order.
func formProperties(raw json.RawMessage) ([]string, map[string]map[string]any, error) {
	ordered, err := parseOrderedObject(raw)
	if err != nil {
		return nil, nil, err
	}
	var fields map[string]map[string]any
	err = json.Unmarshal(raw, &fields)
	return ordered.keys, fields, err
}
