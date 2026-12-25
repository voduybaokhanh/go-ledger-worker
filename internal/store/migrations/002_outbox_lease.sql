-- Worker lease: a PROCESSING row past locked_until is treated as a dead worker and can be claimed again.
ALTER TABLE outbox ADD COLUMN locked_until timestamptz;

-- Dedicated index for the reclaim branch; PROCESSING rows are always few compared to the whole table.
CREATE INDEX outbox_processing_locked_until_idx ON outbox (locked_until) WHERE status = 'PROCESSING';
