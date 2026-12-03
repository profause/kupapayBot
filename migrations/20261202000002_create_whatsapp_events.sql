-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS whatsapp_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id varchar NOT NULL UNIQUE,
    wa_id varchar NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamp NOT NULL DEFAULT current_timestamp
);

CREATE INDEX IF NOT EXISTS whatsapp_events_wa_id_idx ON whatsapp_events (wa_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS whatsapp_events;
-- +goose StatementEnd
