-- Keep case-insensitive lookups without conflating accented names with ASCII.
ALTER TABLE accounts MODIFY username VARCHAR(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_ci NOT NULL;
ALTER TABLE names MODIFY name VARCHAR(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_ci NOT NULL;
ALTER TABLE migration_identities MODIFY name VARCHAR(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_ci NOT NULL;
-- Keep both sides of a collation conflict until preview can report and exclude them.
ALTER TABLE migration_stage
    MODIFY name VARCHAR(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_ci NOT NULL,
    DROP PRIMARY KEY, ADD PRIMARY KEY (batch_id, name, uuid);
