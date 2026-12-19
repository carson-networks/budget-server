CREATE TABLE instance_settings (
    namespace  TEXT PRIMARY KEY,
    value      JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- user_id gains REFERENCES users(id) ON DELETE CASCADE when the users table is added.
CREATE TABLE user_settings (
    user_id    UUID NOT NULL,
    namespace  TEXT NOT NULL,
    value      JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, namespace)
);
