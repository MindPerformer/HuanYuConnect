CREATE TABLE IF NOT EXISTS migration_batches (
 id CHAR(32) PRIMARY KEY,
 source_id CHAR(32) NOT NULL DEFAULT '',
 state VARCHAR(16) NOT NULL,
 report JSON NOT NULL,
 source_key VARBINARY(128) NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 expires_at DATETIME NOT NULL,
 INDEX(created_at), INDEX(expires_at)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS migration_stage (
 batch_id CHAR(32) NOT NULL,
 name VARCHAR(32) NOT NULL,
 uuid CHAR(32) NOT NULL,
 legacy JSON NOT NULL,
 PRIMARY KEY(batch_id,name), UNIQUE(batch_id,uuid),
 FOREIGN KEY(batch_id) REFERENCES migration_batches(id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS migration_identities (
 source_id CHAR(32) NOT NULL,
 name VARCHAR(32) NOT NULL,
 account_id BIGINT NOT NULL UNIQUE,
 batch_id CHAR(32) NOT NULL,
 PRIMARY KEY(source_id,name),
 FOREIGN KEY(account_id) REFERENCES accounts(id),
 FOREIGN KEY(batch_id) REFERENCES migration_batches(id)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
