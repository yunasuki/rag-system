-- +goose Up
CREATE TABLE documents (
    id uuid PRIMARY KEY,
    filename text NOT NULL,
    media_type text NOT NULL,
    content_path text NOT NULL,
    status text NOT NULL CHECK (status IN ('queued', 'processing', 'indexed', 'failed')),
    error text NOT NULL DEFAULT '',
    chunk_count integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE documents;
