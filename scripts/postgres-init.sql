-- Runs once, when the Compose database volume is first created: the
-- database the handler and repository tests use (TEST_DATABASE_URL
-- defaults to it).
CREATE DATABASE helpdesk_test OWNER helpdesk;
