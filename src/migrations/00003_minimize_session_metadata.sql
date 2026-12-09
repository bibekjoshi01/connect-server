-- +goose Up
-- Stop collecting a new random device identifier for each session. This field
-- never participated in authorization, routing or push. Keep existing values
-- intact until ordinary session expiry/cleanup; new rows use a fixed placeholder.
-- This change is reversible and does not delete any column or stored value.
ALTER TABLE connect.sessions ALTER COLUMN device_id SET DEFAULT '00000000-0000-0000-0000-000000000000'::uuid;

-- +goose Down
ALTER TABLE connect.sessions ALTER COLUMN device_id DROP DEFAULT;
