package runtime

import (
	"encoding/json"
	"fmt"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// projectChatInteraction retains the source presentation contract separately
// from the exact Provider payload used to authorize and answer a live request.
func projectChatInteraction(activity c.ChatActivity, provider string) json.RawMessage {
	params := activity.Payload
	for _, key := range []string{"params", "input", "properties", "request"} {
		if value, ok := params[key].(map[string]any); ok {
			params = value
			break
		}
	}
	output := map[string]any{}
	if activity.Kind == "approval" {
		choices, ok := activity.Payload["options"].([]any)
		if !ok {
			choices, ok = params["availableDecisions"].([]any)
		}
		if !ok {
			choices = []any{"accept", "decline"}
			if provider == "codex" {
				choices = []any{"accept", "acceptForSession", "decline", "cancel"}
			}
		}
		options := []map[string]any{}
		for index, choice := range choices {
			if value, ok := choice.(string); ok {
				options = append(options, map[string]any{"id": value, "label": value})
				continue
			}
			value, _ := choice.(map[string]any)
			id, ok := value["id"].(string)
			if !ok {
				id = fmt.Sprintf("option:%d", index)
			}
			label, ok := value["label"].(string)
			if !ok {
				label = "accept"
				if _, ok = value["acceptWithExecpolicyAmendment"]; ok {
					label = "allowRule"
				} else if value["acceptWithNetworkPolicyAmendment"] != nil {
					label = "allowNetwork"
				}
			}
			option := map[string]any{"id": id, "label": label}
			if scope := chatProviderString(value, "scope"); scope != "" {
				option["scope"] = scope
			}
			for _, key := range []string{"applyNetworkPolicyAmendment", "acceptWithNetworkPolicyAmendment"} {
				if value[key] == nil {
					continue
				}
				rule := accountObject(value[key])
				if nested := accountObject(rule["network_policy_amendment"]); nested != nil {
					rule = nested
				}
				action := chatProviderString(rule, "action")
				switch action {
				case "allow":
					option["label"] = "allowNetwork"
				case "deny":
					option["label"] = "denyNetwork"
				default:
					if key == "applyNetworkPolicyAmendment" || action != "" {
						option = nil
					}
				}
				if option != nil {
					option["host"] = chatProviderString(rule, "host")
				}
				break
			}
			if option == nil {
				continue
			}
			for _, key := range []string{"acceptWithExecpolicyAmendment", "acceptWithNetworkPolicyAmendment", "applyNetworkPolicyAmendment"} {
				if scope := value[key]; scope != nil {
					if raw, err := json.Marshal(scope); err == nil {
						option["scope"] = string(raw)
					}
				}
			}
			options = append(options, option)
		}
		if activity.EventType == "item/permissions/requestApproval" {
			var scope c.ChatPermissionRequest
			scope.Directory = chatProviderString(params, "cwd")
			permissions := accountObject(params["permissions"])
			if v := permissions["network"]; v != nil {
				scope.Network, _ = json.Marshal(v)
			}
			if v := permissions["fileSystem"]; v != nil {
				scope.FileSystem, _ = json.Marshal(v)
			}
			output["permission"] = scope
			for _, opt := range options {
				if opt["id"] == "accept" {
					opt["label"] = "acceptForTurn"
				}
			}
		}
		output["options"] = options
		description := []string{}
		var request, details []string
		for _, key := range []string{"command", "path", "reason", "message"} {
			if value, ok := params[key].(string); ok && value != "" {
				description = append(description, value)
				if key == "reason" || key == "message" {
					request = append(request, value)
				} else {
					details = append(details, value)
				}
			}
		}
		// Show the exact scope of persisted rules and extra grants before consent.
		for _, key := range []string{"grantRoot", "permissions", "additionalPermissions", "networkApprovalContext"} {
			if value := params[key]; value != nil {
				raw, err := json.Marshal(value)
				if err == nil {
					description = append(description, key+": "+string(raw))
					details = append(details, key+": "+string(raw))
				}
			}
		}
		for _, choice := range choices {
			proposal, ok := choice.(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"acceptWithExecpolicyAmendment", "acceptWithNetworkPolicyAmendment", "applyNetworkPolicyAmendment"} {
				if v, ok := proposal[key]; ok {
					raw, err := json.Marshal(v)
					if err == nil {
						description = append(description, key+": "+string(raw))
						details = append(details, key+": "+string(raw))
					}
				}
			}
		}
		output["request"] = strings.Join(request, "\n")
		output["details"] = strings.Join(details, "\n")
		if len(description) > 0 {
			output["description"] = strings.Join(description, "\n")
		}
		if url, ok := params["url"].(string); ok && (strings.HasPrefix(strings.ToLower(url), "https://") || strings.HasPrefix(strings.ToLower(url), "http://")) {
			output["url"] = url
		}
	} else if activity.Kind == "user-input" {
		records, ok := params["questions"].([]any)
		if !ok {
			records = []any{params}
		}
		operation, _ := params["operation"].(string)
		questions := []map[string]any{}
		for index, record := range records {
			question, _ := record.(map[string]any)
			first := func(keys []string, fallback any) any {
				for _, key := range keys {
					if value, ok := question[key]; ok && value != nil {
						return value
					}
				}
				return fallback
			}
			title := fmt.Sprint(first([]string{"question", "title", "message"}, "Response"))
			id := fmt.Sprint(first([]string{"id", "questionId"}, fmt.Sprintf("question-%d", index+1)))
			if provider == "claude" {
				id = fmt.Sprint(first([]string{"id", "questionId", "question"}, fmt.Sprintf("question-%d", index+1)))
			}
			result := map[string]any{"id": id, "title": title, "required": provider != "codex", "multiple": question["multiSelect"] == true || question["multiple"] == true, "allowCustom": question["allowCustom"] != false && question["isOther"] != false && operation != "select" && operation != "confirm", "secret": question["isSecret"] == true, "multiline": operation == "editor"}
			if provider == "opencode" && question["custom"] == false {
				result["allowCustom"] = false
			}
			if required, ok := question["required"].(bool); ok {
				result["required"] = required
			}
			if provider == "pi" {
				if operation == "confirm" {
					result["description"] = question["message"]
				}
				if operation == "input" || operation == "editor" {
					result["exactText"] = true
					result["placeholder"] = question["placeholder"]
				}
			}
			if header, ok := question["header"].(string); ok {
				result["description"] = header
			}
			if prefill, ok := question["prefill"].(string); ok && result["secret"] != true {
				result["prefill"] = prefill
			}
			options := []map[string]any{}
			if values, ok := question["options"].([]any); ok {
				for _, value := range values {
					if text, ok := value.(string); ok {
						options = append(options, map[string]any{"value": text, "label": text})
						continue
					}
					option, _ := value.(map[string]any)
					label, exists := option["label"]
					if !exists || label == nil {
						label = option["value"]
					}
					if text, ok := label.(string); ok {
						value, ok := option["value"].(string)
						if !ok {
							value = text
						}
						item := map[string]any{"value": value, "label": text}
						if description, ok := option["description"].(string); ok {
							item["description"] = description
						}
						options = append(options, item)
					}
				}
			} else if operation == "confirm" {
				options = []map[string]any{{"value": "true", "label": "confirm"}, {"value": "false", "label": "decline"}}
			}
			if len(options) > 0 {
				result["options"] = options
			}
			questions = append(questions, result)
		}
		output["questions"] = questions
	} else {
		return nil
	}
	raw, err := json.Marshal(output)
	if err != nil {
		return nil
	}
	return raw
}

// Strip private defaults before either the raw payload or its presentation is stored.
func removeSecretChatQuestionDefaults(payload map[string]any) {
	if payload["isSecret"] == true {
		for _, key := range []string{"prefill", "placeholder", "default", "value"} {
			delete(payload, key)
		}
	}
	for _, key := range []string{"params", "input", "properties", "request"} {
		if value, ok := payload[key].(map[string]any); ok {
			removeSecretChatQuestionDefaults(value)
		}
	}
	if questions, ok := payload["questions"].([]any); ok {
		for _, item := range questions {
			if question, ok := item.(map[string]any); ok {
				removeSecretChatQuestionDefaults(question)
			}
		}
	}
}

// Marshal the private storage projection without changing the live Provider payload.
func marshalChatActivity(activity c.ChatActivity) ([]byte, error) {
	payload := privateChatPayload(activity.Payload)
	if output, ok := payload["aggregatedOutput"].(string); ok && output == activity.Detail {
		delete(payload, "aggregatedOutput")
	}
	omitDecodedCodexTool(activity.Tool, payload)
	removeSecretChatQuestionDefaults(payload)
	activity.Payload = payload
	return json.Marshal(activity)
}

// A Codex item keeps its command steps and result blocks once: in the tool
// presentation decoded from it, which readers prefer. The live item is
// decoded again in memory, never from this stored copy.
func omitDecodedCodexTool(tool *c.ChatToolPresentation, payload map[string]any) {
	if tool == nil {
		return
	}
	switch payload["type"] {
	case "commandExecution":
		// Steps the presentation does not show are kept with the item.
		if actions, ok := payload["commandActions"]; ok && len(historyRows(actions)) == len(tool.Actions) {
			delete(payload, "commandActions")
		}
	case "mcpToolCall", "dynamicToolCall":
		if len(tool.Results) == 0 {
			return
		}
		if result, ok := payload["result"].(map[string]any); ok {
			delete(result, "content")
			delete(result, "structuredContent")
		}
		delete(payload, "contentItems")
		delete(payload, "functionOutput")
	}
}

// codexToolCopies is omitDecodedCodexTool for stored rows.
const codexToolCopies = `CASE
  WHEN json_extract(snapshot_json, '$.payload.type') = 'commandExecution' AND json_type(snapshot_json, '$.tool') IS NOT NULL
    AND json_array_length(snapshot_json, '$.payload.commandActions') = coalesce(json_array_length(snapshot_json, '$.tool.actions'), 0)
  THEN json_remove(snapshot_json, '$.payload.commandActions')
  WHEN json_extract(snapshot_json, '$.payload.type') IN ('mcpToolCall', 'dynamicToolCall') AND json_array_length(snapshot_json, '$.tool.results') > 0
  THEN json_remove(snapshot_json, '$.payload.result.content', '$.payload.result.structuredContent', '$.payload.contentItems', '$.payload.functionOutput')
  ELSE snapshot_json END`

var chatCredentialKey = strings.NewReplacer("_", "", "-", "")

func privateChatPayload(payload map[string]any) map[string]any {
	if payload == nil {
		return nil
	}
	safe := make(map[string]any, len(payload))
	for key, value := range payload {
		switch strings.ToLower(chatCredentialKey.Replace(key)) {
		case "authorization", "proxyauthorization", "cookie", "setcookie", "apikey", "xaccesstoken", "xapikey", "accesstoken", "refreshtoken", "idtoken", "clientsecret", "password", "privatekey":
			continue
		}
		safe[key] = privateChatValue(value)
	}
	return safe
}

func privateChatValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return privateChatPayload(value)
	case []any:
		safe := make([]any, len(value))
		for i, item := range value {
			safe[i] = privateChatValue(item)
		}
		return safe
	default:
		return value
	}
}
