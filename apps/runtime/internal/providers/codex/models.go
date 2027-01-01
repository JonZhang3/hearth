package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/internal/contracts"
)

type modelPage struct {
	Data       []map[string]json.RawMessage `json:"data"`
	Models     []map[string]json.RawMessage `json:"models"`
	NextCursor *string                      `json:"nextCursor"`
}

// Models reads all pages before publishing a catalog. Repeated cursors or page
// limits return an error so callers can keep a known-good catalog, not a subset.
func (c *Client) Models(ctx context.Context) ([]contracts.ProviderModel, error) {
	return readModels(ctx, c.Request)
}
func readModels(ctx context.Context, request func(context.Context, string, any, any) error) ([]contracts.ProviderModel, error) {
	records := []map[string]json.RawMessage{}
	cursor := ""
	seen := map[string]bool{}
	for range 32 {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page modelPage
		if err := request(ctx, "model/list", params, &page); err != nil {
			return nil, err
		}
		if page.Data != nil {
			records = append(records, page.Data...)
		} else {
			records = append(records, page.Models...)
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return normalizeModels(records), nil
		}
		cursor = *page.NextCursor
		if seen[cursor] {
			return nil, errors.New("Codex model catalog repeated a cursor")
		}
		seen[cursor] = true
	}
	return nil, errors.New("Codex model catalog exceeded page limit")
}
func normalizeModels(records []map[string]json.RawMessage) []contracts.ProviderModel {
	result := []contracts.ProviderModel{}
	indices := map[string]int{}
	for _, record := range records {
		id := text(record, "model")
		if id == "" {
			id = text(record, "slug")
		}
		if id == "" {
			id = text(record, "id")
		}
		if id == "" || string(record["hidden"]) == "true" || text(record, "visibility") == "hidden" {
			continue
		}
		efforts := []string{}
		for _, entry := range array(record["supportedReasoningEfforts"]) {
			var value string
			if json.Unmarshal(entry, &value) != nil {
				var option map[string]json.RawMessage
				_ = json.Unmarshal(entry, &option)
				value = text(option, "reasoningEffort")
			}
			if value != "" {
				efforts = append(efforts, value)
			}
		}
		tiers := []string{}
		tierSet := map[string]bool{}
		values := append(array(record["serviceTiers"]), array(record["supportedServiceTiers"])...)
		if len(values) == 0 {
			values = array(record["additionalSpeedTiers"])
		}
		for _, entry := range values {
			var value string
			if json.Unmarshal(entry, &value) == nil {
				if value != "fast" {
					continue
				}
			} else {
				var option map[string]json.RawMessage
				_ = json.Unmarshal(entry, &option)
				value = text(option, "id")
				if value == "" || (value != "fast" && strings.ToLower(text(option, "name")) != "fast") {
					continue
				}
			}
			if !tierSet[value] {
				tierSet[value] = true
				tiers = append(tiers, value)
			}
		}
		name := text(record, "displayName")
		if name == "" {
			name = id
		}
		description := text(record, "description")
		reasoning := len(efforts) > 0
		model := contracts.ProviderModel{ID: id, Name: name, Description: &description, Reasoning: &reasoning, IsDefault: string(record["isDefault"]) == "true", ReasoningEfforts: efforts, DefaultReasoningEffort: text(record, "defaultReasoningEffort"), ServiceTiers: tiers, Availability: "available"}
		var modalities []string
		if json.Unmarshal(record["inputModalities"], &modalities) == nil && modalities != nil {
			images := slices.Contains(modalities, "image")
			model.SupportsImages = &images
		}
		if index, exists := indices[id]; exists {
			result[index] = model
		} else {
			indices[id] = len(result)
			result = append(result, model)
		}
	}
	return result
}
func text(record map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(record[key], &value)
	return value
}
func array(data json.RawMessage) []json.RawMessage {
	var value []json.RawMessage
	_ = json.Unmarshal(data, &value)
	return value
}
