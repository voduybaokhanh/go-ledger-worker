-- Lease cho worker: dòng PROCESSING quá locked_until bị coi là worker đã chết và được claim lại.
ALTER TABLE outbox ADD COLUMN locked_until timestamptz;

-- Index riêng cho nhánh reclaim; dòng PROCESSING luôn ít so với toàn bảng.
CREATE INDEX outbox_processing_locked_until_idx ON outbox (locked_until) WHERE status = 'PROCESSING';
