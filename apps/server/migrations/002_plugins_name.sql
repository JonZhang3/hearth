-- The published plugins, now called what they are. It still holds every published
-- revision; the highest one of a plugin is current.
ALTER TABLE hearth.plugin_versions RENAME TO plugins;
