-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS transfer_routes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    transfer_ref varchar NOT NULL UNIQUE,
    wa_id varchar NOT NULL,
    offer_id varchar NOT NULL DEFAULT '',
    client_reference varchar NOT NULL DEFAULT '',
    created_at timestamp NOT NULL DEFAULT current_timestamp
);

CREATE INDEX IF NOT EXISTS transfer_routes_wa_id_idx ON transfer_routes (wa_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS transfer_routes;
-- +goose StatementEnd
