CREATE TABLE IF NOT EXISTS assistant_run (
  id CHAR(36) PRIMARY KEY, uid BIGINT NOT NULL, role_code VARCHAR(64) NOT NULL,
  request_id CHAR(36) NOT NULL, request_digest CHAR(64) NOT NULL, rule_id BIGINT NOT NULL,
  state VARCHAR(24) NOT NULL, version BIGINT NOT NULL DEFAULT 1,
  checkpoint JSON NOT NULL, proposal JSON, expires_at DATETIME(6),
  operation_id CHAR(36) UNIQUE, lease_owner VARCHAR(128), lease_until DATETIME(6),
  created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL,
  UNIQUE KEY dedup (uid, request_id), KEY queue_scan (state, lease_until),
  KEY history (uid, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS assistant_event (
  run_id CHAR(36) NOT NULL, seq BIGINT NOT NULL, kind VARCHAR(32) NOT NULL,
  actor VARCHAR(96) NOT NULL, payload JSON NOT NULL, created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (run_id, seq), KEY retention (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
