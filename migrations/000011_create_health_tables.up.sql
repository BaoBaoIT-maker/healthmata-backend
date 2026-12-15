CREATE TABLE IF NOT EXISTS question_bank_versions (
    version VARCHAR(32) PRIMARY KEY,
    status VARCHAR(20) NOT NULL CHECK (status IN ('DRAFT', 'PUBLISHED', 'DEPRECATED')),
    max_questions_per_session INT NOT NULL DEFAULT 9,
    max_ai_followups INT NOT NULL DEFAULT 2,
    skipped_label_i18n JSONB NOT NULL DEFAULT '{"vi":"Đã bỏ qua","en":"Skipped"}'::jsonb,
    published_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS question_bank_questions (
    version VARCHAR(32) NOT NULL,
    question_id VARCHAR(64) NOT NULL,
    tier VARCHAR(24) NOT NULL CHECK (tier IN ('CORE', 'MANDATORY_FOLLOWUP', 'ADAPTIVE_FOLLOWUP')),
    display_order INT NOT NULL,
    text_key VARCHAR(128) NOT NULL,
    input_type VARCHAR(32) NOT NULL DEFAULT 'SINGLE_CHOICE',
    unit VARCHAR(32) NOT NULL DEFAULT '',
    prompt_i18n JSONB NOT NULL,
    note_i18n JSONB NULL,
    options JSONB NOT NULL,
    trigger_rule JSONB NULL,
    ai_hint_en TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (version, question_id),
    CONSTRAINT fk_question_bank_questions_version FOREIGN KEY (version) REFERENCES question_bank_versions (version) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS health_checkin_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    actor_account_id UUID NOT NULL,
    questionnaire_version VARCHAR(32) NOT NULL REFERENCES question_bank_versions (version),
    status VARCHAR(20) NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'SUBMITTED', 'SKIPPED')),
    version INT NOT NULL DEFAULT 1,
    question_order JSONB NOT NULL DEFAULT '[]'::jsonb,
    ai_selected_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    ai_completed BOOLEAN NOT NULL DEFAULT FALSE,
    selector_source VARCHAR(24) NOT NULL DEFAULT 'RULE' CHECK (selector_source IN ('RULE', 'GEMINI', 'RULE_FALLBACK')),
    ai_model_version VARCHAR(64) NOT NULL DEFAULT '',
    prompt_version VARCHAR(32) NOT NULL DEFAULT '',
    reported_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_health_checkin_sessions_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_health_checkin_sessions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS health_checkin_answers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id UUID NOT NULL,
    question_id VARCHAR(64) NOT NULL,
    answer_code VARCHAR(64) NULL,
    numeric_value DOUBLE PRECISION NULL,
    unit VARCHAR(32) NOT NULL DEFAULT '',
    skipped BOOLEAN NOT NULL DEFAULT FALSE,
    provenance VARCHAR(32) NOT NULL DEFAULT 'SELF_REPORTED',
    answered_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_health_checkin_answers_session FOREIGN KEY (session_id) REFERENCES health_checkin_sessions (id) ON DELETE CASCADE,
    CONSTRAINT uq_health_checkin_answers_session_question UNIQUE (session_id, question_id)
);

CREATE TABLE IF NOT EXISTS health_records (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    actor_account_id UUID NOT NULL,
    record_type VARCHAR(20) NOT NULL CHECK (record_type IN ('CHECKIN', 'MEASUREMENT')),
    checkin_session_id UUID NULL,
    metric_type VARCHAR(32) NOT NULL,
    value_primary DOUBLE PRECISION NULL,
    value_secondary DOUBLE PRECISION NULL,
    unit VARCHAR(32) NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    source VARCHAR(32) NOT NULL DEFAULT 'SELF_REPORTED',
    recorded_for_at TIMESTAMPTZ NOT NULL,
    version INT NOT NULL DEFAULT 1,
    is_deleted BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_health_records_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_health_records_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_health_records_checkin_session FOREIGN KEY (checkin_session_id) REFERENCES health_checkin_sessions (id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS health_record_revisions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    health_record_id UUID NOT NULL,
    version INT NOT NULL,
    actor_account_id UUID NOT NULL,
    previous_payload JSONB NOT NULL,
    new_payload JSONB NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_health_record_revisions_record FOREIGN KEY (health_record_id) REFERENCES health_records (id) ON DELETE CASCADE,
    CONSTRAINT fk_health_record_revisions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT uq_health_record_revisions_record_version UNIQUE (health_record_id, version)
);

CREATE INDEX IF NOT EXISTS idx_question_bank_questions_version_order ON question_bank_questions (version, display_order ASC);
CREATE INDEX IF NOT EXISTS idx_health_checkin_sessions_profile_created ON health_checkin_sessions (profile_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_health_checkin_answers_session ON health_checkin_answers (session_id);
CREATE INDEX IF NOT EXISTS idx_health_records_profile_recorded ON health_records (profile_id, recorded_for_at DESC);
CREATE INDEX IF NOT EXISTS idx_health_records_profile_type_recorded ON health_records (profile_id, record_type, recorded_for_at DESC);
CREATE INDEX IF NOT EXISTS idx_health_record_revisions_record ON health_record_revisions (health_record_id, version DESC);

-- Seed canonical v1 bilingual (VI/EN) question bank: 6 CORE + 1 MANDATORY_FOLLOWUP + 6 ADAPTIVE_FOLLOWUP.
INSERT INTO question_bank_versions (version, status, max_questions_per_session, max_ai_followups, skipped_label_i18n, published_at)
VALUES ('v1', 'PUBLISHED', 9, 2, '{"vi":"Đã bỏ qua","en":"Skipped"}'::jsonb, CURRENT_TIMESTAMP)
ON CONFLICT (version) DO NOTHING;

INSERT INTO question_bank_questions (
    version, question_id, tier, display_order, text_key, input_type, unit,
    prompt_i18n, note_i18n, options, trigger_rule, ai_hint_en
) VALUES
(
    'v1', 'feeling', 'CORE', 1, 'ai_health.question_feeling', 'SINGLE_CHOICE', '',
    '{"vi":"Hôm nay bạn cảm thấy như thế nào?","en":"How are you feeling today?"}'::jsonb,
    NULL,
    '[
      {"code":"5","numeric_value":5,"label_i18n":{"vi":"Tràn đầy năng lượng (5/5)","en":"Energetic (5/5)"}},
      {"code":"4","numeric_value":4,"label_i18n":{"vi":"Tốt (4/5)","en":"Good (4/5)"}},
      {"code":"3","numeric_value":3,"label_i18n":{"vi":"Bình thường (3/5)","en":"Okay (3/5)"}},
      {"code":"2","numeric_value":2,"label_i18n":{"vi":"Mệt mỏi (2/5)","en":"Tired (2/5)"}},
      {"code":"1","numeric_value":1,"label_i18n":{"vi":"Kiệt sức (1/5)","en":"Exhausted (1/5)"}}
    ]'::jsonb,
    NULL,
    'Overall daily physical and mental feeling on a 1-5 scale.'
),
(
    'v1', 'sleepHours', 'CORE', 2, 'ai_health.question_sleep', 'SINGLE_CHOICE', 'hours',
    '{"vi":"Đêm qua bạn ngủ được khoảng bao nhiêu giờ?","en":"Roughly how many hours did you sleep last night?"}'::jsonb,
    NULL,
    '[
      {"code":"4","numeric_value":4,"label_i18n":{"vi":"4 giờ","en":"4 hours"}},
      {"code":"5","numeric_value":5,"label_i18n":{"vi":"5 giờ","en":"5 hours"}},
      {"code":"6","numeric_value":6,"label_i18n":{"vi":"6 giờ","en":"6 hours"}},
      {"code":"7","numeric_value":7,"label_i18n":{"vi":"7 giờ","en":"7 hours"}},
      {"code":"8","numeric_value":8,"label_i18n":{"vi":"8 giờ","en":"8 hours"}},
      {"code":"9","numeric_value":9,"label_i18n":{"vi":"9 giờ trở lên","en":"9+ hours"}}
    ]'::jsonb,
    NULL,
    'Self-reported sleep duration in hours.'
),
(
    'v1', 'sleepQuality', 'CORE', 3, 'ai_health.question_quality', 'SINGLE_CHOICE', '',
    '{"vi":"Bạn đánh giá chất lượng giấc ngủ thế nào?","en":"How would you rate your sleep quality?"}'::jsonb,
    NULL,
    '[
      {"code":"5","numeric_value":5,"label_i18n":{"vi":"Rất ngon giấc (5/5)","en":"Very restful (5/5)"}},
      {"code":"4","numeric_value":4,"label_i18n":{"vi":"Khá tốt (4/5)","en":"Good (4/5)"}},
      {"code":"3","numeric_value":3,"label_i18n":{"vi":"Tạm ổn (3/5)","en":"Fair (3/5)"}},
      {"code":"2","numeric_value":2,"label_i18n":{"vi":"Chập chờn (2/5)","en":"Restless (2/5)"}},
      {"code":"1","numeric_value":1,"label_i18n":{"vi":"Rất kém (1/5)","en":"Very poor (1/5)"}}
    ]'::jsonb,
    NULL,
    'Self-reported sleep quality on a 1-5 scale.'
),
(
    'v1', 'activityMinutes', 'CORE', 4, 'ai_health.question_activity', 'SINGLE_CHOICE', 'minutes',
    '{"vi":"Hôm nay bạn vận động thể chất khoảng bao nhiêu phút?","en":"About how many minutes of physical activity did you have today?"}'::jsonb,
    NULL,
    '[
      {"code":"0","numeric_value":0,"label_i18n":{"vi":"0 phút","en":"0 minutes"}},
      {"code":"15","numeric_value":15,"label_i18n":{"vi":"15 phút","en":"15 minutes"}},
      {"code":"30","numeric_value":30,"label_i18n":{"vi":"30 phút","en":"30 minutes"}},
      {"code":"45","numeric_value":45,"label_i18n":{"vi":"45 phút","en":"45 minutes"}},
      {"code":"60","numeric_value":60,"label_i18n":{"vi":"60 phút trở lên","en":"60+ minutes"}}
    ]'::jsonb,
    NULL,
    'Self-reported physical activity minutes today.'
),
(
    'v1', 'stress', 'CORE', 5, 'ai_health.question_stress', 'SINGLE_CHOICE', '',
    '{"vi":"Mức độ căng thẳng hôm nay của bạn ra sao?","en":"What is your stress level today?"}'::jsonb,
    NULL,
    '[
      {"code":"1","numeric_value":1,"label_i18n":{"vi":"Rất thư giãn (1/5)","en":"Very relaxed (1/5)"}},
      {"code":"2","numeric_value":2,"label_i18n":{"vi":"Thoải mái (2/5)","en":"Calm (2/5)"}},
      {"code":"3","numeric_value":3,"label_i18n":{"vi":"Hơi căng thẳng (3/5)","en":"Moderate (3/5)"}},
      {"code":"4","numeric_value":4,"label_i18n":{"vi":"Căng thẳng (4/5)","en":"Stressed (4/5)"}},
      {"code":"5","numeric_value":5,"label_i18n":{"vi":"Rất căng thẳng (5/5)","en":"Very stressed (5/5)"}}
    ]'::jsonb,
    NULL,
    'Self-reported stress level on a 1-5 scale.'
),
(
    'v1', 'symptom', 'CORE', 6, 'ai_health.question_symptom', 'SINGLE_CHOICE', '',
    '{"vi":"Bạn có ghi nhận biểu hiện khó chịu nào không?","en":"Are you experiencing any symptoms or discomfort?"}'::jsonb,
    NULL,
    '[
      {"code":"none","label_i18n":{"vi":"Không có biểu hiện","en":"No symptoms"}},
      {"code":"headache","label_i18n":{"vi":"Đau đầu","en":"Headache"}},
      {"code":"fatigue","label_i18n":{"vi":"Mệt mỏi","en":"Fatigue"}},
      {"code":"other","label_i18n":{"vi":"Khó chịu khác","en":"Other discomfort"}}
    ]'::jsonb,
    NULL,
    'Primary symptom category reported today.'
),
(
    'v1', 'severity', 'MANDATORY_FOLLOWUP', 7, 'ai_health.question_severity', 'SINGLE_CHOICE', '',
    '{"vi":"Mức độ khó chịu của biểu hiện hiện tại là bao nhiêu?","en":"How severe is the discomfort right now?"}'::jsonb,
    '{"vi":"Câu hỏi bổ sung vì bạn đã ghi nhận có biểu hiện khó chịu.","en":"Follow-up question based on the symptom you reported."}'::jsonb,
    '[
      {"code":"1","numeric_value":1,"label_i18n":{"vi":"Rất nhẹ (1/5)","en":"Very mild (1/5)"}},
      {"code":"2","numeric_value":2,"label_i18n":{"vi":"Nhẹ (2/5)","en":"Mild (2/5)"}},
      {"code":"3","numeric_value":3,"label_i18n":{"vi":"Trung bình (3/5)","en":"Moderate (3/5)"}},
      {"code":"4","numeric_value":4,"label_i18n":{"vi":"Nặng (4/5)","en":"Severe (4/5)"}},
      {"code":"5","numeric_value":5,"label_i18n":{"vi":"Rất nặng (5/5)","en":"Very severe (5/5)"}}
    ]'::jsonb,
    '{"all_of":[{"question_id":"symptom","not_in":["none"]}]}'::jsonb,
    'Mandatory severity rating when any symptom is reported.'
),
(
    'v1', 'symptomOnset', 'ADAPTIVE_FOLLOWUP', 8, 'ai_health.question_symptom_onset', 'SINGLE_CHOICE', '',
    '{"vi":"Biểu hiện khó chịu bắt đầu rõ rệt nhất vào lúc nào?","en":"When did the discomfort become most noticeable today?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm để làm rõ diễn biến theo thời điểm.","en":"AI-selected follow-up to clarify symptom timing."}'::jsonb,
    '[
      {"code":"morning","label_i18n":{"vi":"Buổi sáng","en":"Morning"}},
      {"code":"afternoon","label_i18n":{"vi":"Buổi chiều","en":"Afternoon"}},
      {"code":"evening","label_i18n":{"vi":"Buổi tối","en":"Evening"}},
      {"code":"all_day","label_i18n":{"vi":"Kéo dài cả ngày","en":"Throughout the day"}}
    ]'::jsonb,
    '{"all_of":[{"question_id":"symptom","not_in":["none"]}]}'::jsonb,
    'Clarifies time of day when reported symptom started or peaked.'
),
(
    'v1', 'symptomContext', 'ADAPTIVE_FOLLOWUP', 9, 'ai_health.question_symptom_context', 'SINGLE_CHOICE', '',
    '{"vi":"Biểu hiện này thường xuất hiện cùng bối cảnh nào?","en":"In what context did this discomfort occur?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm để ghi nhận yếu tố đi kèm.","en":"AI-selected follow-up to capture co-occurring context."}'::jsonb,
    '[
      {"code":"after_poor_sleep","label_i18n":{"vi":"Sau khi ngủ ít hoặc ngủ chập chờn","en":"After short or restless sleep"}},
      {"code":"during_stress","label_i18n":{"vi":"Khi căng thẳng / làm việc nhiều","en":"During high stress or heavy work"}},
      {"code":"skipped_meal_or_water","label_i18n":{"vi":"Khi ăn trễ hoặc uống ít nước","en":"After delayed meals or low water intake"}},
      {"code":"unclear","label_i18n":{"vi":"Không rõ bối cảnh cụ thể","en":"No clear context"}}
    ]'::jsonb,
    '{"all_of":[{"question_id":"symptom","not_in":["none"]}]}'::jsonb,
    'Identifies self-reported situational context accompanying the symptom.'
),
(
    'v1', 'sleepDisruption', 'ADAPTIVE_FOLLOWUP', 10, 'ai_health.question_sleep_disruption', 'SINGLE_CHOICE', '',
    '{"vi":"Điều gì ảnh hưởng nhiều nhất đến giấc ngủ đêm qua của bạn?","en":"What affected your sleep most last night?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm vì giấc ngủ của bạn ngắn hoặc chưa sâu.","en":"AI-selected follow-up due to short or low-quality sleep."}'::jsonb,
    '[
      {"code":"hard_to_fall_asleep","label_i18n":{"vi":"Khó đi vào giấc ngủ","en":"Trouble falling asleep"}},
      {"code":"woke_up_mid_night","label_i18n":{"vi":"Thức giấc giữa đêm","en":"Woke up during the night"}},
      {"code":"late_screen_or_caffeine","label_i18n":{"vi":"Ngủ muộn / dùng thiết bị điện tử hoặc caffeine","en":"Late bedtime, screens, or caffeine"}},
      {"code":"physical_discomfort","label_i18n":{"vi":"Khó chịu cơ thể","en":"Physical discomfort"}}
    ]'::jsonb,
    '{"any_of":[{"question_id":"sleepHours","max_numeric":5},{"question_id":"sleepQuality","max_numeric":2}]}'::jsonb,
    'Explores the main self-reported factor behind short (<=5h) or poor-quality (<=2/5) sleep.'
),
(
    'v1', 'stressSource', 'ADAPTIVE_FOLLOWUP', 11, 'ai_health.question_stress_source', 'SINGLE_CHOICE', '',
    '{"vi":"Nguồn gây căng thẳng chính hôm nay đến từ đâu?","en":"What was the primary source of your stress today?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm vì mức căng thẳng hôm nay đang cao.","en":"AI-selected follow-up because stress level is elevated today."}'::jsonb,
    '[
      {"code":"work_study","label_i18n":{"vi":"Công việc / học tập","en":"Work or study"}},
      {"code":"family_care","label_i18n":{"vi":"Gia đình / chăm sóc người thân","en":"Family or caregiving"}},
      {"code":"health_worry","label_i18n":{"vi":"Lo lắng về sức khỏe","en":"Health concerns"}},
      {"code":"other","label_i18n":{"vi":"Lý do khác","en":"Other reasons"}}
    ]'::jsonb,
    '{"all_of":[{"question_id":"stress","min_numeric":4}]}'::jsonb,
    'Clarifies main stressor when stress score is 4 or 5.'
),
(
    'v1', 'hydrationNutrition', 'ADAPTIVE_FOLLOWUP', 12, 'ai_health.question_hydration_nutrition', 'SINGLE_CHOICE', '',
    '{"vi":"Tình trạng ăn uống và uống nước hôm nay của bạn thế nào?","en":"How were your meals and water intake today?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm khi bạn có biểu hiện mệt mỏi, đau đầu hoặc xuống sức.","en":"AI-selected follow-up when fatigue, headache, or low energy is reported."}'::jsonb,
    '[
      {"code":"normal","label_i18n":{"vi":"Ăn uống và uống nước bình thường","en":"Normal meals and hydration"}},
      {"code":"low_water","label_i18n":{"vi":"Uống ít nước hơn thường ngày","en":"Less water than usual"}},
      {"code":"irregular_meals","label_i18n":{"vi":"Bỏ bữa hoặc ăn uống thất thường","en":"Skipped or irregular meals"}}
    ]'::jsonb,
    '{"any_of":[{"question_id":"symptom","in":["headache","fatigue"]},{"question_id":"feeling","max_numeric":2}]}'::jsonb,
    'Checks hydration/meal regularity when headache, fatigue, or low feeling score is reported.'
),
(
    'v1', 'activityBarrier', 'ADAPTIVE_FOLLOWUP', 13, 'ai_health.question_activity_barrier', 'SINGLE_CHOICE', '',
    '{"vi":"Lý do chính khiến hôm nay bạn chưa vận động là gì?","en":"What was the main reason for zero physical activity today?"}'::jsonb,
    '{"vi":"Câu hỏi AI gợi ý thêm khi chưa có vận động kèm cảm nhận mệt.","en":"AI-selected follow-up for zero activity paired with low energy."}'::jsonb,
    '[
      {"code":"tired_or_unwell","label_i18n":{"vi":"Cơ thể mệt hoặc không khỏe","en":"Feeling tired or unwell"}},
      {"code":"busy_schedule","label_i18n":{"vi":"Bận rộn, không sắp xếp được thời gian","en":"Busy schedule"}},
      {"code":"resting_intentionally","label_i18n":{"vi":"Chủ động nghỉ ngơi phục hồi","en":"Intentional rest day"}}
    ]'::jsonb,
    '{"all_of":[{"question_id":"activityMinutes","eq_numeric":0},{"question_id":"feeling","max_numeric":2}]}'::jsonb,
    'Distinguishes intentional rest vs fatigue barrier when activity is 0 minutes and feeling <= 2.'
)
ON CONFLICT (version, question_id) DO NOTHING;
