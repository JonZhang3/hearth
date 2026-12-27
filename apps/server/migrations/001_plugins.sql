-- The plugins as they are edited. The app sees none of this until it is published.
-- definition holds the JSON of plugincatalog.Draft.
CREATE TABLE hearth.plugin_drafts (
    id         text        PRIMARY KEY,
    definition jsonb       NOT NULL CHECK (definition ->> 'id' = id),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Every published version of every plugin, once for each language it has, which
-- always includes English. The highest revision is current; the others are the
-- history.
CREATE TABLE hearth.plugin_versions (
    id           text        NOT NULL,
    revision     bigint      NOT NULL CHECK (revision > 0),
    language     text        NOT NULL,
    summary      jsonb       NOT NULL, -- The JSON of plugincatalog.Summary, for the list.
    withdrawn    boolean     NOT NULL,
    definition   bytea       NOT NULL, -- The JSON of plugincatalog.Plugin, as the bytes that were signed.
    signature    bytea       NOT NULL,
    published_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, revision, language)
);
