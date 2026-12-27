-- The plugins as they are edited. The app sees none of this until it is published.
-- definition and names hold the JSON of plugincatalog.Plugin and the names by language.
CREATE TABLE hearth.plugin_categories (
    id       text    PRIMARY KEY,
    position integer NOT NULL,
    names    jsonb   NOT NULL
);

CREATE TABLE hearth.plugins (
    id         text        PRIMARY KEY,
    definition jsonb       NOT NULL CHECK (definition ->> 'id' = id),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Every published catalog, as the bytes that were signed. The one with the
-- highest revision is current; the others are the history.
CREATE TABLE hearth.plugin_catalogs (
    revision     bigint      PRIMARY KEY CHECK (revision > 0),
    catalog      bytea       NOT NULL,
    signature    bytea       NOT NULL,
    published_at timestamptz NOT NULL DEFAULT now()
);
