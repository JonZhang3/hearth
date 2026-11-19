package contracts

import (
	"regexp"
)

type PluginComponent struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Invocation  string  `json:"invocation"`
	QuickAction *string `json:"quickAction,omitempty"`
}
type PluginSummary struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	DisplayName *string           `json:"displayName,omitempty"`
	Category    *string           `json:"category,omitempty"`
	Icon        *string           `json:"icon,omitempty"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	License     *string           `json:"license,omitempty"`
	Origin      string            `json:"origin"`
	Enabled     bool              `json:"enabled"`
	Components  []PluginComponent `json:"components"`
}
type PluginDetail struct {
	PluginSummary
	Markdown    string  `json:"markdown"`
	LicenseText *string `json:"licenseText,omitempty"`
	Upstream    *string `json:"upstream,omitempty"`
}
type BundledPluginManifest struct {
	Name, Version, Description, Skills, ID, Invocation string
	DisplayName, Category, Icon, License, QuickAction  *string
}

var pluginNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)
var pluginIDPattern = regexp.MustCompile(`^[a-z0-9.-]+$`)
var pluginVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-+][a-zA-Z0-9.-]+)?$`)

func ParseBundledPluginManifest(data []byte) (*BundledPluginManifest, error) {
	o := readSchemaObject(data)
	allowed := map[string]bool{"name": true, "displayName": true, "category": true, "icon": true, "version": true, "description": true, "license": true, "skills": true, "hearth": true}
	for key := range o.fields {
		if !allowed[key] {
			o.fail(key, "unknown manifest property")
		}
	}
	value := &BundledPluginManifest{Name: o.text("name", 0, -1), Version: o.text("version", 0, -1), Description: o.text("description", 0, -1), Skills: o.oneOf("skills", "./skills/"), Category: o.optionalEnum("category", "development", "productivity", "design", "other"), Icon: o.optionalEnum("icon", "./icon.png"), License: o.optionalText("license", 0, -1)}
	if name := o.optionalText("displayName", 0, -1); name != nil {
		trimmed := trimSchemaURL(*name)
		if trimmed == "" {
			o.fail("displayName", "expected nonempty name")
		}
		value.DisplayName = &trimmed
	}
	if !pluginNamePattern.MatchString(value.Name) {
		o.fail("name", "invalid plugin name")
	}
	if !pluginVersionPattern.MatchString(value.Version) {
		o.fail("version", "invalid plugin version")
	}
	child := o.child("hearth")
	value.ID = child.text("id", 0, -1)
	value.Invocation = child.text("invocation", 0, -1)
	value.QuickAction = child.optionalEnum("quickAction", "simplify")
	if !pluginIDPattern.MatchString(value.ID) {
		child.fail("id", "invalid plugin identity")
	}
	if !pluginNamePattern.MatchString(value.Invocation) {
		child.fail("invocation", "invalid plugin invocation")
	}
	o.accept("hearth", child.err)
	return value, o.err
}
