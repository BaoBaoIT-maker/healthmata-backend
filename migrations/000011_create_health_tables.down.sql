DROP INDEX IF EXISTS idx_health_record_revisions_record;
DROP INDEX IF EXISTS idx_health_records_profile_type_recorded;
DROP INDEX IF EXISTS idx_health_records_profile_recorded;
DROP INDEX IF EXISTS idx_health_checkin_answers_session;
DROP INDEX IF EXISTS idx_health_checkin_sessions_profile_created;
DROP INDEX IF EXISTS idx_question_bank_questions_version_order;

DROP TABLE IF EXISTS health_record_revisions;
DROP TABLE IF EXISTS health_records;
DROP TABLE IF EXISTS health_checkin_answers;
DROP TABLE IF EXISTS health_checkin_sessions;
DROP TABLE IF EXISTS question_bank_questions;
DROP TABLE IF EXISTS question_bank_versions;
