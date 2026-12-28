package health

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"healthmata/internal/health/catalog"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
	"healthmata/pkg/pagination"
)

func slicesContains(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// CheckinSessionDetail aggregates a persisted check-in session and its recorded answers.
type CheckinSessionDetail struct {
	Session CheckinSession
	Answers []CheckinAnswer
}

// CheckinRecordWithAnswers pairs a submitted CHECKIN health_record with its session answers.
type CheckinRecordWithAnswers struct {
	Record  HealthRecord
	Answers []CheckinAnswer
}

// HealthPeriodSourceData holds all non-deleted health records and skipped check-in counts for a period query.
type HealthPeriodSourceData struct {
	Checkins      []CheckinRecordWithAnswers
	Measurements  []HealthRecord
	SkippedRanges []time.Time
}

// AnswerInput represents one raw answer item validated and persisted inside UpsertCheckinAnswersTx.
type AnswerInput struct {
	QuestionID      string
	RawAnswerCode   *string
	RawNumericValue *float64
	Skipped         bool
}

// UpsertAnswersTxParams encapsulates inputs for idempotently recording 1 or more answers inside one transaction.
type UpsertAnswersTxParams struct {
	ProfileID       string
	ActorID         string
	SessionID       string
	ExpectedVersion int
	Answers         []AnswerInput
	CommandType     string
	LoadBankFn      func(ctx context.Context, version string) (*catalog.QuestionBank, error)
	PruneInvalidFn  func(bank *catalog.QuestionBank, answered map[string]catalog.AnsweredState, existingAISelected []string) (nextSelected []string, removedIDs []string)
	IdempotencyKey  string
	PayloadHash     string
	NowUTC          time.Time
}

// AmendMeasurementPatch carries optional measurement edits to merge & validate atomically inside a transaction.
type AmendMeasurementPatch struct {
	ProfileID       string
	RecordID        string
	ActorID         string
	ExpectedVersion int
	ValuePrimary    *float64
	ValueSecondary  *float64
	Unit            *string
	Note            *string
	RecordedForAt   *time.Time
	Reason          string
	IdempotencyKey  string
	PayloadHash     string
	NowUTC          time.Time
	ValidateMerged  func(metricType, unit string, primary, secondary *float64) error
}

// Repository defines PostgreSQL persistence contracts for Flow 04 health check-ins, measurements, and analysis.
type Repository interface {
	LoadQuestionBank(ctx context.Context, version string) (*catalog.QuestionBank, error)
	CreateCheckinSessionTx(ctx context.Context, profileID, actorID, idempotencyKey, payloadHash string, initialOrder []string, nowUTC time.Time) (*CheckinSessionDetail, string, bool, error)
	GetCheckinSessionDetail(ctx context.Context, profileID, sessionID string) (*CheckinSessionDetail, error)
	UpsertCheckinAnswersTx(ctx context.Context, params UpsertAnswersTxParams) (*CheckinSessionDetail, string, bool, error)
	UpdateSessionAISelection(ctx context.Context, profileID, sessionID string, aiSelectedIDs, questionOrder []string, aiCompleted bool, selectorSource, modelVersion, promptVersion string, nowUTC time.Time) error
	SubmitCheckinSessionTx(ctx context.Context, profileID, actorID, sessionID string, expectedVersion int, reportedAt time.Time, idempotencyKey, payloadHash string, nowUTC time.Time) (*SubmitCheckinResponse, error)
	CreateMeasurementTx(ctx context.Context, rec HealthRecord, idempotencyKey, payloadHash string) (*HealthRecordItem, error)
	ListHealthRecords(ctx context.Context, profileID string, recordType, metricType *string, fromUTC, toUTC *time.Time, cursorTime *time.Time, cursorID string, limit int) ([]HealthRecord, *string, bool, error)
	GetHealthRecordDetail(ctx context.Context, profileID, recordID string) (*HealthRecord, []CheckinAnswer, []HealthRecordRevision, error)
	AmendMeasurementTx(ctx context.Context, patch AmendMeasurementPatch) (*HealthRecord, error)
	LoadPeriodSourceData(ctx context.Context, profileID string, startUTC, endUTC time.Time) (*HealthPeriodSourceData, error)
}

type pgHealthRepository struct {
	db        *sql.DB
	bankMu    sync.RWMutex
	bankCache map[string]*catalog.QuestionBank
}

// NewRepository constructs a PostgreSQL-backed health Repository with versioned question-bank caching.
func NewRepository(db *sql.DB) Repository {
	return &pgHealthRepository{
		db:        db,
		bankCache: map[string]*catalog.QuestionBank{},
	}
}

// EncodeCursor encodes (recorded_for_at, id) into an opaque URL-safe cursor.
func EncodeCursor(t time.Time, idVal string) string {
	return pagination.EncodeTimeUUIDCursor(t, idVal)
}

// DecodeCursor decodes an opaque cursor back into (recorded_for_at, id).
func DecodeCursor(cursor string) (*time.Time, string, error) {
	t, idVal, err := pagination.DecodeTimeUUIDCursor(cursor)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrValidationFailed, err)
	}
	return t, idVal, nil
}

func (r *pgHealthRepository) LoadQuestionBank(ctx context.Context, version string) (*catalog.QuestionBank, error) {
	if strings.TrimSpace(version) == "" {
		version = catalog.QuestionnaireVersionV1
	}

	r.bankMu.RLock()
	if cached, ok := r.bankCache[version]; ok {
		r.bankMu.RUnlock()
		return cached, nil
	}
	r.bankMu.RUnlock()

	const verQ = `
		SELECT version, status, max_questions_per_session, max_ai_followups, skipped_label_i18n::text
		FROM question_bank_versions
		WHERE version = $1
	`
	var bank catalog.QuestionBank
	var skippedRaw string
	err := r.db.QueryRowContext(ctx, verQ, version).Scan(
		&bank.Version, &bank.Status, &bank.MaxQuestionsPerSession, &bank.MaxAIFollowups, &skippedRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: question bank version %q not found", ErrNotFound, version)
	}
	if err != nil {
		return nil, fmt.Errorf("load question bank version: %w", err)
	}
	if err := json.Unmarshal([]byte(skippedRaw), &bank.SkippedLabel); err != nil {
		bank.SkippedLabel = locale.I18nMap{locale.LocaleVI: "Đã bỏ qua", locale.LocaleEN: "Skipped"}
	}

	const qSQL = `
		SELECT question_id, tier, display_order, text_key, input_type, unit,
			prompt_i18n::text, COALESCE(note_i18n::text, ''), options::text, COALESCE(trigger_rule::text, ''), ai_hint_en
		FROM question_bank_questions
		WHERE version = $1
		ORDER BY display_order ASC
	`
	rows, err := r.db.QueryContext(ctx, qSQL, version)
	if err != nil {
		return nil, fmt.Errorf("load question bank questions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var q catalog.QuestionDef
		var promptRaw, noteRaw, optionsRaw, ruleRaw string
		if err := rows.Scan(
			&q.ID, &q.Tier, &q.DisplayOrder, &q.TextKey, &q.InputType, &q.Unit,
			&promptRaw, &noteRaw, &optionsRaw, &ruleRaw, &q.AIHintEN,
		); err != nil {
			return nil, fmt.Errorf("scan question bank row: %w", err)
		}
		if err := json.Unmarshal([]byte(promptRaw), &q.Prompt); err != nil {
			return nil, fmt.Errorf("decode prompt_i18n for %s: %w", q.ID, err)
		}
		if noteRaw != "" {
			_ = json.Unmarshal([]byte(noteRaw), &q.Note)
		}
		if err := json.Unmarshal([]byte(optionsRaw), &q.Options); err != nil {
			return nil, fmt.Errorf("decode options for %s: %w", q.ID, err)
		}
		if ruleRaw != "" {
			var rule catalog.TriggerRule
			if err := json.Unmarshal([]byte(ruleRaw), &rule); err != nil {
				return nil, fmt.Errorf("decode trigger_rule for %s: %w", q.ID, err)
			}
			q.TriggerRule = &rule
		}
		bank.Questions = append(bank.Questions, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	bank.IndexQuestions()

	if bank.Status == "PUBLISHED" {
		r.bankMu.Lock()
		r.bankCache[version] = &bank
		r.bankMu.Unlock()
	}
	return &bank, nil
}

func checkOperationTx(ctx context.Context, tx *sql.Tx, actorID, idempotencyKey, payloadHash string) ([]byte, bool, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, false, nil
	}
	const q = `SELECT payload_hash, response_payload FROM operations WHERE actor_account_id = $1 AND id = $2`
	var existingHash string
	var rawPayload []byte
	err := tx.QueryRowContext(ctx, q, actorID, idempotencyKey).Scan(&existingHash, &rawPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("lookup operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return rawPayload, true, nil
}

// saveOperationTx persists every write operation (with target profile_id) so GET /api/v1/operations/:operationId
// always resolves and can re-verify access after grant revocation (QA-02A).
func saveOperationTx(ctx context.Context, tx *sql.Tx, actorID, profileID, operationID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(operationID) == "" {
		return nil
	}
	payloadBytes, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal operation response: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	const ins = `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2, $3, $4, $5, $6, 'SUCCEEDED', $7)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`
	if _, err := tx.ExecContext(ctx, ins, operationID, actorID, profileArg, OperationScopeHealth, cmdType, payloadHash, payloadBytes); err != nil {
		return fmt.Errorf("insert operation: %w", err)
	}
	return nil
}

func loadSessionAnswersTx(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, sessionID string) ([]CheckinAnswer, error) {
	const sqlQ = `
		SELECT id, session_id, question_id, answer_code, numeric_value, unit, skipped, provenance, answered_at
		FROM health_checkin_answers
		WHERE session_id = $1
		ORDER BY answered_at ASC, question_id ASC
	`
	rows, err := q.QueryContext(ctx, sqlQ, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query session answers: %w", err)
	}
	defer rows.Close()

	var answers []CheckinAnswer
	for rows.Next() {
		var a CheckinAnswer
		if err := rows.Scan(&a.ID, &a.SessionID, &a.QuestionID, &a.AnswerCode, &a.NumericValue, &a.Unit, &a.Skipped, &a.Provenance, &a.AnsweredAt); err != nil {
			return nil, fmt.Errorf("scan session answer: %w", err)
		}
		answers = append(answers, a)
	}
	return answers, rows.Err()
}

func loadSessionDetailQuerier(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, profileID, sessionID string) (*CheckinSessionDetail, error) {
	const sel = `
		SELECT id, profile_id, COALESCE(actor_account_id::text, ''), questionnaire_version, status, version,
			question_order::text, ai_selected_ids::text, ai_completed, selector_source, ai_model_version, prompt_version,
			reported_at, created_at, updated_at
		FROM health_checkin_sessions
		WHERE id = $1 AND profile_id = $2
	`
	var s CheckinSession
	var orderRaw, aiSelectedRaw string
	err := q.QueryRowContext(ctx, sel, sessionID, profileID).Scan(
		&s.ID, &s.ProfileID, &s.ActorAccountID, &s.QuestionnaireVersion,
		&s.Status, &s.Version, &orderRaw, &aiSelectedRaw, &s.AICompleted,
		&s.SelectorSource, &s.AIModelVersion, &s.PromptVersion,
		&s.ReportedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query checkin session: %w", err)
	}
	_ = json.Unmarshal([]byte(orderRaw), &s.QuestionOrder)
	_ = json.Unmarshal([]byte(aiSelectedRaw), &s.AISelectedIDs)

	answers, err := loadSessionAnswersTx(ctx, q, sessionID)
	if err != nil {
		return nil, err
	}
	return &CheckinSessionDetail{Session: s, Answers: answers}, nil
}

func (r *pgHealthRepository) CreateCheckinSessionTx(ctx context.Context, profileID, actorID, idempotencyKey, payloadHash string, initialOrder []string, nowUTC time.Time) (*CheckinSessionDetail, string, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedProfileID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM profiles WHERE id = $1 FOR UPDATE`, profileID).Scan(&lockedProfileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", false, ErrNotFound
		}
		return nil, "", false, fmt.Errorf("lock profile: %w", err)
	}

	type cachedSessionRef struct {
		OperationID string `json:"operation_id"`
		SessionID   string `json:"session_id"`
		ProfileID   string `json:"profile_id"`
		Status      string `json:"status"`
	}
	if raw, found, err := checkOperationTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, "", false, err
	} else if found {
		var ref cachedSessionRef
		if err := json.Unmarshal(raw, &ref); err == nil && ref.SessionID != "" {
			detail, err := loadSessionDetailQuerier(ctx, tx, profileID, ref.SessionID)
			if err != nil {
				return nil, "", false, err
			}
			if err := tx.Commit(); err != nil {
				return nil, "", false, err
			}
			return detail, ref.OperationID, true, nil
		}
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	sessionID := id.NewUUID()
	orderJSON, _ := json.Marshal(initialOrder)
	const insSession = `
		INSERT INTO health_checkin_sessions (
			id, profile_id, actor_account_id, questionnaire_version, status, version,
			question_order, ai_selected_ids, ai_completed, selector_source, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, 1, $6, '[]'::jsonb, FALSE, $7, $8, $8)
	`
	if _, err := tx.ExecContext(ctx, insSession, sessionID, profileID, actorID, catalog.QuestionnaireVersionV1, SessionStatusDraft, orderJSON, catalog.SelectorSourceRule, nowUTC); err != nil {
		return nil, "", false, fmt.Errorf("insert checkin session: %w", err)
	}

	if err := saveOperationTx(ctx, tx, actorID, profileID, opID, CommandCreateCheckinSession, payloadHash, cachedSessionRef{
		OperationID: opID,
		SessionID:   sessionID,
		ProfileID:   profileID,
		Status:      SessionStatusDraft,
	}); err != nil {
		return nil, "", false, err
	}

	detail, err := loadSessionDetailQuerier(ctx, tx, profileID, sessionID)
	if err != nil {
		return nil, "", false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	return detail, opID, false, nil
}

func (r *pgHealthRepository) GetCheckinSessionDetail(ctx context.Context, profileID, sessionID string) (*CheckinSessionDetail, error) {
	return loadSessionDetailQuerier(ctx, r.db, profileID, sessionID)
}

func (r *pgHealthRepository) UpsertCheckinAnswersTx(ctx context.Context, params UpsertAnswersTxParams) (*CheckinSessionDetail, string, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const lockQ = `
		SELECT id, questionnaire_version, status, version, ai_selected_ids::text, question_order::text
		FROM health_checkin_sessions
		WHERE id = $1 AND profile_id = $2
		FOR UPDATE
	`
	var sessionRowID, bankVersion, status, aiSelRaw, orderRaw string
	var currentVersion int
	err = tx.QueryRowContext(ctx, lockQ, params.SessionID, params.ProfileID).Scan(&sessionRowID, &bankVersion, &status, &currentVersion, &aiSelRaw, &orderRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, ErrNotFound
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("lock checkin session: %w", err)
	}

	type cachedAnswerRef struct {
		OperationID string `json:"operation_id"`
		SessionID   string `json:"session_id"`
		QuestionID  string `json:"question_id,omitempty"`
		Count       int    `json:"count,omitempty"`
		Version     int    `json:"version"`
	}
	if raw, found, err := checkOperationTx(ctx, tx, params.ActorID, params.IdempotencyKey, params.PayloadHash); err != nil {
		return nil, "", false, err
	} else if found {
		var ref cachedAnswerRef
		_ = json.Unmarshal(raw, &ref)
		detail, err := loadSessionDetailQuerier(ctx, tx, params.ProfileID, params.SessionID)
		if err != nil {
			return nil, "", false, err
		}
		if err := tx.Commit(); err != nil {
			return nil, "", false, err
		}
		return detail, ref.OperationID, true, nil
	}

	if status != SessionStatusDraft {
		return nil, "", false, ErrSessionAlreadyFinalized
	}
	if currentVersion != params.ExpectedVersion {
		return nil, "", false, fmt.Errorf("%w: expected version %d, got %d", ErrVersionConflict, currentVersion, params.ExpectedVersion)
	}
	if len(params.Answers) == 0 {
		return nil, "", false, fmt.Errorf("%w: at least one answer is required", ErrValidationFailed)
	}

	bank, err := params.LoadBankFn(ctx, bankVersion)
	if err != nil {
		return nil, "", false, err
	}
	if len(params.Answers) > len(bank.Questions) {
		return nil, "", false, fmt.Errorf("%w: batch size %d exceeds question bank size %d", ErrValidationFailed, len(params.Answers), len(bank.Questions))
	}

	type resolvedInput struct {
		qDef  catalog.QuestionDef
		input AnswerInput
	}
	resolved := make([]resolvedInput, 0, len(params.Answers))
	seenIDs := make(map[string]bool, len(params.Answers))
	for _, ans := range params.Answers {
		trimmedID := strings.TrimSpace(ans.QuestionID)
		if seenIDs[trimmedID] {
			return nil, "", false, fmt.Errorf("%w: duplicate question_id %q in batch", ErrValidationFailed, trimmedID)
		}
		seenIDs[trimmedID] = true
		qDef, ok := bank.FindQuestion(trimmedID)
		if !ok {
			return nil, "", false, fmt.Errorf("%w: unknown question_id %q", ErrValidationFailed, ans.QuestionID)
		}
		resolved = append(resolved, resolvedInput{qDef: qDef, input: ans})
	}
	// Ensure CORE questions are evaluated before MANDATORY_FOLLOWUP / ADAPTIVE_FOLLOWUP inside a batch.
	sort.SliceStable(resolved, func(i, j int) bool {
		return catalog.TierPriority(resolved[i].qDef.Tier) < catalog.TierPriority(resolved[j].qDef.Tier)
	})

	var existingAISelected []string
	_ = json.Unmarshal([]byte(aiSelRaw), &existingAISelected)
	var existingOrder []string
	_ = json.Unmarshal([]byte(orderRaw), &existingOrder)

	prevAnswers, err := loadSessionAnswersTx(ctx, tx, params.SessionID)
	if err != nil {
		return nil, "", false, err
	}
	answeredBefore := make(map[string]catalog.AnsweredState, len(prevAnswers)+len(resolved))
	for _, a := range prevAnswers {
		answeredBefore[a.QuestionID] = catalog.AnsweredState{
			QuestionID: a.QuestionID, AnswerCode: a.AnswerCode, NumericValue: a.NumericValue, Unit: a.Unit, Skipped: a.Skipped,
		}
	}

	const upsertAns = `
		INSERT INTO health_checkin_answers (id, session_id, question_id, answer_code, numeric_value, unit, skipped, provenance, answered_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (session_id, question_id) DO UPDATE SET
			answer_code = EXCLUDED.answer_code,
			numeric_value = EXCLUDED.numeric_value,
			unit = EXCLUDED.unit,
			skipped = EXCLUDED.skipped,
			provenance = EXCLUDED.provenance,
			answered_at = EXCLUDED.answered_at
	`
	isBatch := len(resolved) > 1
	for _, item := range resolved {
		qDef := item.qDef
		ans := item.input
		if qDef.Tier != catalog.TierCore && !catalog.EvaluateTriggerRule(qDef.TriggerRule, answeredBefore) {
			if isBatch && qDef.Tier == catalog.TierMandatoryFollowup {
				if _, err := tx.ExecContext(ctx, `DELETE FROM health_checkin_answers WHERE session_id = $1 AND question_id = $2`, params.SessionID, qDef.ID); err != nil {
					return nil, "", false, fmt.Errorf("prune inactive mandatory followup %s: %w", qDef.ID, err)
				}
				delete(answeredBefore, qDef.ID)
				continue
			}
			return nil, "", false, fmt.Errorf("%w: question %q is not active for current answers", ErrValidationFailed, qDef.ID)
		}
		if qDef.Tier == catalog.TierAdaptiveFollowup && !slices.Contains(existingAISelected, qDef.ID) {
			return nil, "", false, fmt.Errorf("%w: adaptive question %q was not selected for this session", ErrValidationFailed, qDef.ID)
		}

		code, numVal, unit, err := catalog.ValidateAndNormalizeAnswer(qDef, ans.RawAnswerCode, ans.RawNumericValue, ans.Skipped)
		if err != nil {
			return nil, "", false, fmt.Errorf("%w: %v", ErrValidationFailed, err)
		}

		if _, err := tx.ExecContext(ctx, upsertAns,
			id.NewUUID(), params.SessionID, qDef.ID, code,
			numVal, unit, ans.Skipped, SourceSelfReported, params.NowUTC,
		); err != nil {
			return nil, "", false, fmt.Errorf("upsert checkin answer: %w", err)
		}
		answeredBefore[qDef.ID] = catalog.AnsweredState{
			QuestionID:   qDef.ID,
			AnswerCode:   code,
			NumericValue: numVal,
			Unit:         unit,
			Skipped:      ans.Skipped,
		}
	}

	answers, err := loadSessionAnswersTx(ctx, tx, params.SessionID)
	if err != nil {
		return nil, "", false, err
	}
	answeredMap := make(map[string]catalog.AnsweredState, len(answers))
	for _, a := range answers {
		answeredMap[a.QuestionID] = catalog.AnsweredState{
			QuestionID:   a.QuestionID,
			AnswerCode:   a.AnswerCode,
			NumericValue: a.NumericValue,
			Unit:         a.Unit,
			Skipped:      a.Skipped,
		}
	}

	nextSelected := existingAISelected
	resetAICompleted := false
	if params.PruneInvalidFn != nil {
		var removed []string
		nextSelected, removed = params.PruneInvalidFn(bank, answeredMap, existingAISelected)
		if len(removed) > 0 {
			resetAICompleted = true
			for _, remID := range removed {
				if _, err := tx.ExecContext(ctx, `DELETE FROM health_checkin_answers WHERE session_id = $1 AND question_id = $2`, params.SessionID, remID); err != nil {
					return nil, "", false, fmt.Errorf("prune invalid followup %s: %w", remID, err)
				}
			}
			removedSet := map[string]bool{}
			for _, remID := range removed {
				removedSet[remID] = true
			}
			filteredOrder := make([]string, 0, len(existingOrder))
			for _, oid := range existingOrder {
				if !removedSet[oid] {
					filteredOrder = append(filteredOrder, oid)
				}
			}
			existingOrder = filteredOrder
		}
	}

	nextSelJSON, _ := json.Marshal(nextSelected)
	nextOrderJSON, _ := json.Marshal(existingOrder)
	newVersion := currentVersion + 1
	const updSession = `
		UPDATE health_checkin_sessions
		SET version = $1,
			ai_selected_ids = $2,
			question_order = $3,
			ai_completed = CASE WHEN $4 THEN FALSE ELSE ai_completed END,
			updated_at = $5
		WHERE id = $6
	`
	if _, err := tx.ExecContext(ctx, updSession, newVersion, nextSelJSON, nextOrderJSON, resetAICompleted, params.NowUTC, params.SessionID); err != nil {
		return nil, "", false, fmt.Errorf("bump session version: %w", err)
	}

	opID := strings.TrimSpace(params.IdempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	cmdType := params.CommandType
	if cmdType == "" {
		cmdType = CommandSubmitCheckinAnswer
	}
	ref := cachedAnswerRef{
		OperationID: opID,
		SessionID:   params.SessionID,
		Count:       len(resolved),
		Version:     newVersion,
	}
	if len(resolved) == 1 {
		ref.QuestionID = resolved[0].qDef.ID
	}
	if err := saveOperationTx(ctx, tx, params.ActorID, params.ProfileID, opID, cmdType, params.PayloadHash, ref); err != nil {
		return nil, "", false, err
	}

	detail, err := loadSessionDetailQuerier(ctx, tx, params.ProfileID, params.SessionID)
	if err != nil {
		return nil, "", false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	return detail, opID, false, nil
}

func (r *pgHealthRepository) UpdateSessionAISelection(ctx context.Context, profileID, sessionID string, aiSelectedIDs, questionOrder []string, aiCompleted bool, selectorSource, modelVersion, promptVersion string, nowUTC time.Time) error {
	selJSON, _ := json.Marshal(aiSelectedIDs)
	ordJSON, _ := json.Marshal(questionOrder)
	const upd = `
		UPDATE health_checkin_sessions
		SET ai_selected_ids = $1,
			question_order = $2,
			ai_completed = $3,
			selector_source = $4,
			ai_model_version = $5,
			prompt_version = $6,
			updated_at = $7
		WHERE id = $8 AND profile_id = $9 AND status = $10
	`
	if _, err := r.db.ExecContext(ctx, upd, selJSON, ordJSON, aiCompleted, selectorSource, modelVersion, promptVersion, nowUTC, sessionID, profileID, SessionStatusDraft); err != nil {
		return fmt.Errorf("update session AI selection: %w", err)
	}
	return nil
}

func (r *pgHealthRepository) SubmitCheckinSessionTx(ctx context.Context, profileID, actorID, sessionID string, expectedVersion int, reportedAt time.Time, idempotencyKey, payloadHash string, nowUTC time.Time) (*SubmitCheckinResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const lockQ = `
		SELECT id, status, version
		FROM health_checkin_sessions
		WHERE id = $1 AND profile_id = $2
		FOR UPDATE
	`
	var lockedID, status string
	var currentVersion int
	err = tx.QueryRowContext(ctx, lockQ, sessionID, profileID).Scan(&lockedID, &status, &currentVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock checkin session: %w", err)
	}

	if raw, found, err := checkOperationTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if found {
		var cached SubmitCheckinResponse
		if err := json.Unmarshal(raw, &cached); err != nil {
			return nil, fmt.Errorf("decode cached submit response: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &cached, nil
	}

	if status != SessionStatusDraft {
		return nil, ErrSessionAlreadyFinalized
	}
	if currentVersion != expectedVersion {
		return nil, fmt.Errorf("%w: expected version %d, got %d", ErrVersionConflict, currentVersion, expectedVersion)
	}

	answers, err := loadSessionAnswersTx(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	answeredCount := 0
	for _, a := range answers {
		if !a.Skipped {
			answeredCount++
		}
	}

	targetStatus := SessionStatusSubmitted
	if answeredCount == 0 {
		targetStatus = SessionStatusSkipped
	}

	nextSessionVersion := currentVersion + 1
	const updSession = `
		UPDATE health_checkin_sessions
		SET status = $1, version = $2, reported_at = $3, updated_at = $4
		WHERE id = $5
	`
	if _, err := tx.ExecContext(ctx, updSession, targetStatus, nextSessionVersion, reportedAt, nowUTC, sessionID); err != nil {
		return nil, fmt.Errorf("finalize session: %w", err)
	}

	var recordIDPtr *string
	var recordVerPtr *int
	if targetStatus == SessionStatusSubmitted {
		recID := id.NewUUID()
		recVer := 1
		const insRecord = `
			INSERT INTO health_records (
				id, profile_id, actor_account_id, record_type, checkin_session_id,
				metric_type, unit, note, source, recorded_for_at, version, is_deleted, created_at, updated_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, '', '', $7, $8, $9, FALSE, $10, $10)
		`
		if _, err := tx.ExecContext(ctx, insRecord, recID, profileID, actorID, RecordTypeCheckin, sessionID, MetricCheckin, SourceSelfReported, reportedAt, recVer, nowUTC); err != nil {
			return nil, fmt.Errorf("insert checkin health record: %w", err)
		}
		recordIDPtr = &recID
		recordVerPtr = &recVer
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := SubmitCheckinResponse{
		OperationID:    opID,
		SessionID:      sessionID,
		ProfileID:      profileID,
		Status:         targetStatus,
		SessionVersion: nextSessionVersion,
		HealthRecordID: recordIDPtr,
		RecordVersion:  recordVerPtr,
		ReportedAt:     reportedAt,
		AnsweredCount:  answeredCount,
	}

	if err := saveOperationTx(ctx, tx, actorID, profileID, opID, CommandSubmitCheckinSession, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (r *pgHealthRepository) CreateMeasurementTx(ctx context.Context, rec HealthRecord, idempotencyKey, payloadHash string) (*HealthRecordItem, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedProfileID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM profiles WHERE id = $1 FOR UPDATE`, rec.ProfileID).Scan(&lockedProfileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock profile: %w", err)
	}

	if raw, found, err := checkOperationTx(ctx, tx, rec.ActorAccountID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if found {
		var cached HealthRecordItem
		if err := json.Unmarshal(raw, &cached); err != nil {
			return nil, fmt.Errorf("decode cached measurement: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &cached, nil
	}

	const ins = `
		INSERT INTO health_records (
			id, profile_id, actor_account_id, record_type, checkin_session_id,
			metric_type, value_primary, value_secondary, unit, note, source, recorded_for_at,
			version, is_deleted, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, NULL, $5, $6, $7, $8, $9, $10, $11, 1, FALSE, $12, $12)
	`
	if _, err := tx.ExecContext(ctx, ins,
		rec.ID, rec.ProfileID, rec.ActorAccountID, RecordTypeMeasurement,
		rec.MetricType, rec.ValuePrimary, rec.ValueSecondary, rec.Unit,
		rec.Note, rec.Source, rec.RecordedForAt, rec.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert measurement: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	item := HealthRecordItem{
		ID:             rec.ID,
		OperationID:    opID,
		ProfileID:      rec.ProfileID,
		ActorAccountID: rec.ActorAccountID,
		RecordType:     RecordTypeMeasurement,
		MetricType:     rec.MetricType,
		ValuePrimary:   rec.ValuePrimary,
		ValueSecondary: rec.ValueSecondary,
		Unit:           rec.Unit,
		Note:           rec.Note,
		Source:         rec.Source,
		RecordedForAt:  rec.RecordedForAt,
		Version:        1,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.CreatedAt,
	}
	if err := saveOperationTx(ctx, tx, rec.ActorAccountID, rec.ProfileID, opID, CommandCreateHealthMeasurement, payloadHash, item); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *pgHealthRepository) ListHealthRecords(ctx context.Context, profileID string, recordType, metricType *string, fromUTC, toUTC *time.Time, cursorTime *time.Time, cursorID string, limit int) ([]HealthRecord, *string, bool, error) {
	var args []any
	args = append(args, profileID)
	conds := []string{"profile_id = $1", "is_deleted = FALSE"}

	addArg := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}

	if recordType != nil && *recordType != "" {
		conds = append(conds, "record_type = "+addArg(*recordType))
	}
	if metricType != nil && *metricType != "" {
		conds = append(conds, "metric_type = "+addArg(*metricType))
	}
	if fromUTC != nil {
		conds = append(conds, "recorded_for_at >= "+addArg(*fromUTC))
	}
	if toUTC != nil {
		conds = append(conds, "recorded_for_at < "+addArg(*toUTC))
	}
	if cursorTime != nil && cursorID != "" {
		pTime := addArg(*cursorTime)
		pID := addArg(cursorID)
		conds = append(conds, fmt.Sprintf("(recorded_for_at, id) < (%s, %s)", pTime, pID))
	}

	limitPlaceholder := addArg(limit + 1)
	query := fmt.Sprintf(`
		SELECT id, profile_id, COALESCE(actor_account_id::text, ''), record_type, checkin_session_id,
			metric_type, value_primary, value_secondary, unit, note, source,
			recorded_for_at, version, created_at, updated_at
		FROM health_records
		WHERE %s
		ORDER BY recorded_for_at DESC, id DESC
		LIMIT %s
	`, strings.Join(conds, " AND "), limitPlaceholder)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, false, fmt.Errorf("list health records: %w", err)
	}
	defer rows.Close()

	items := make([]HealthRecord, 0, limit)
	for rows.Next() {
		var hr HealthRecord
		if err := rows.Scan(
			&hr.ID, &hr.ProfileID, &hr.ActorAccountID, &hr.RecordType, &hr.CheckinSessionID,
			&hr.MetricType, &hr.ValuePrimary, &hr.ValueSecondary, &hr.Unit, &hr.Note, &hr.Source,
			&hr.RecordedForAt, &hr.Version, &hr.CreatedAt, &hr.UpdatedAt,
		); err != nil {
			return nil, nil, false, fmt.Errorf("scan health record: %w", err)
		}
		items = append(items, hr)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}

	hasMore := false
	var nextCursor *string
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
		last := items[len(items)-1]
		c := EncodeCursor(last.RecordedForAt, last.ID)
		nextCursor = &c
	}
	return items, nextCursor, hasMore, nil
}

func (r *pgHealthRepository) GetHealthRecordDetail(ctx context.Context, profileID, recordID string) (*HealthRecord, []CheckinAnswer, []HealthRecordRevision, error) {
	const sel = `
		SELECT id, profile_id, COALESCE(actor_account_id::text, ''), record_type, checkin_session_id,
			metric_type, value_primary, value_secondary, unit, note, source,
			recorded_for_at, version, created_at, updated_at
		FROM health_records
		WHERE id = $1 AND profile_id = $2 AND is_deleted = FALSE
	`
	var hr HealthRecord
	err := r.db.QueryRowContext(ctx, sel, recordID, profileID).Scan(
		&hr.ID, &hr.ProfileID, &hr.ActorAccountID, &hr.RecordType, &hr.CheckinSessionID,
		&hr.MetricType, &hr.ValuePrimary, &hr.ValueSecondary, &hr.Unit, &hr.Note, &hr.Source,
		&hr.RecordedForAt, &hr.Version, &hr.CreatedAt, &hr.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get health record detail: %w", err)
	}

	var answers []CheckinAnswer
	if hr.CheckinSessionID != nil && *hr.CheckinSessionID != "" {
		answers, err = loadSessionAnswersTx(ctx, r.db, *hr.CheckinSessionID)
		if err != nil {
			return nil, nil, nil, err
		}
	}

	const revQ = `
		SELECT id, health_record_id, version, COALESCE(actor_account_id::text, ''), previous_payload::text, new_payload::text, reason, created_at
		FROM health_record_revisions
		WHERE health_record_id = $1
		ORDER BY version DESC
	`
	revRows, err := r.db.QueryContext(ctx, revQ, recordID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query health record revisions: %w", err)
	}
	defer revRows.Close()

	var revisions []HealthRecordRevision
	for revRows.Next() {
		var rev HealthRecordRevision
		if err := revRows.Scan(&rev.ID, &rev.HealthRecordID, &rev.Version, &rev.ActorAccountID, &rev.PreviousPayload, &rev.NewPayload, &rev.Reason, &rev.CreatedAt); err != nil {
			return nil, nil, nil, fmt.Errorf("scan health record revision: %w", err)
		}
		revisions = append(revisions, rev)
	}
	return &hr, answers, revisions, revRows.Err()
}

// AmendMeasurementTx locks the target measurement, merges patch fields, validates inside the transaction,
// updates the record, and records an immutable revision.
func (r *pgHealthRepository) AmendMeasurementTx(ctx context.Context, patch AmendMeasurementPatch) (*HealthRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const lockQ = `
		SELECT id, profile_id, COALESCE(actor_account_id::text, ''), record_type, metric_type,
			value_primary, value_secondary, unit, note, source, recorded_for_at, version, created_at, updated_at
		FROM health_records
		WHERE id = $1 AND profile_id = $2 AND is_deleted = FALSE
		FOR UPDATE
	`
	var cur HealthRecord
	err = tx.QueryRowContext(ctx, lockQ, patch.RecordID, patch.ProfileID).Scan(
		&cur.ID, &cur.ProfileID, &cur.ActorAccountID, &cur.RecordType, &cur.MetricType,
		&cur.ValuePrimary, &cur.ValueSecondary, &cur.Unit, &cur.Note, &cur.Source,
		&cur.RecordedForAt, &cur.Version, &cur.CreatedAt, &cur.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock measurement: %w", err)
	}
	// Check idempotency inside the row-locked tx before version check so duplicate retries never return 409 VERSION_CONFLICT.
	if raw, hit, opErr := checkOperationTx(ctx, tx, patch.ActorID, patch.IdempotencyKey, patch.PayloadHash); opErr != nil {
		return nil, opErr
	} else if hit {
		var cached HealthRecord
		if err := json.Unmarshal(raw, &cached); err != nil {
			return nil, fmt.Errorf("decode cached amend measurement: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &cached, nil
	}

	if cur.RecordType != RecordTypeMeasurement {
		return nil, fmt.Errorf("%w: only manual measurement records can be amended", ErrValidationFailed)
	}
	if cur.Version != patch.ExpectedVersion {
		return nil, fmt.Errorf("%w: expected version %d, got %d", ErrVersionConflict, cur.Version, patch.ExpectedVersion)
	}

	nextPrimary := cur.ValuePrimary
	if patch.ValuePrimary != nil {
		nextPrimary = patch.ValuePrimary
	}
	nextSecondary := cur.ValueSecondary
	if patch.ValueSecondary != nil {
		nextSecondary = patch.ValueSecondary
	}
	nextUnit := cur.Unit
	if patch.Unit != nil {
		nextUnit = strings.TrimSpace(*patch.Unit)
	}
	if patch.ValidateMerged != nil {
		if err := patch.ValidateMerged(cur.MetricType, nextUnit, nextPrimary, nextSecondary); err != nil {
			return nil, err
		}
	}

	nextNote := cur.Note
	if patch.Note != nil {
		nextNote = *patch.Note
	}
	nextRecordedFor := cur.RecordedForAt
	if patch.RecordedForAt != nil {
		nextRecordedFor = *patch.RecordedForAt
	}

	prevJSON, err := json.Marshal(MeasurementSnapshotPayload{
		MetricType: cur.MetricType, ValuePrimary: cur.ValuePrimary, ValueSecondary: cur.ValueSecondary,
		Unit: cur.Unit, Note: cur.Note, RecordedForAt: cur.RecordedForAt,
	})
	if err != nil {
		return nil, err
	}
	newJSON, err := json.Marshal(MeasurementSnapshotPayload{
		MetricType: cur.MetricType, ValuePrimary: nextPrimary, ValueSecondary: nextSecondary,
		Unit: nextUnit, Note: nextNote, RecordedForAt: nextRecordedFor,
	})
	if err != nil {
		return nil, err
	}

	newVersion := cur.Version + 1
	const upd = `
		UPDATE health_records
		SET value_primary = $1, value_secondary = $2, unit = $3, note = $4, recorded_for_at = $5,
			version = $6, updated_at = $7
		WHERE id = $8
	`
	if _, err := tx.ExecContext(ctx, upd, nextPrimary, nextSecondary, nextUnit, nextNote, nextRecordedFor, newVersion, patch.NowUTC, patch.RecordID); err != nil {
		return nil, fmt.Errorf("update measurement: %w", err)
	}

	const insRev = `
		INSERT INTO health_record_revisions (id, health_record_id, version, actor_account_id, previous_payload, new_payload, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`
	if _, err := tx.ExecContext(ctx, insRev, id.NewUUID(), patch.RecordID, newVersion, patch.ActorID, prevJSON, newJSON, patch.Reason, patch.NowUTC); err != nil {
		return nil, fmt.Errorf("insert measurement revision: %w", err)
	}

	cur.ValuePrimary = nextPrimary
	cur.ValueSecondary = nextSecondary
	cur.Unit = nextUnit
	cur.Note = nextNote
	cur.RecordedForAt = nextRecordedFor
	cur.Version = newVersion
	cur.UpdatedAt = patch.NowUTC

	if err := saveOperationTx(ctx, tx, patch.ActorID, patch.ProfileID, strings.TrimSpace(patch.IdempotencyKey), CommandAmendHealthMeasurement, patch.PayloadHash, cur); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &cur, nil
}

func (r *pgHealthRepository) LoadPeriodSourceData(ctx context.Context, profileID string, startUTC, endUTC time.Time) (*HealthPeriodSourceData, error) {
	const recQ = `
		SELECT id, profile_id, COALESCE(actor_account_id::text, ''), record_type, checkin_session_id,
			metric_type, value_primary, value_secondary, unit, note, source,
			recorded_for_at, version, created_at, updated_at
		FROM health_records
		WHERE profile_id = $1 AND is_deleted = FALSE
			AND recorded_for_at >= $2 AND recorded_for_at < $3
		ORDER BY recorded_for_at ASC, id ASC
	`
	rows, err := r.db.QueryContext(ctx, recQ, profileID, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("query period health records: %w", err)
	}
	defer rows.Close()

	data := &HealthPeriodSourceData{}
	checkinIdx := map[string]int{}
	for rows.Next() {
		var hr HealthRecord
		if err := rows.Scan(
			&hr.ID, &hr.ProfileID, &hr.ActorAccountID, &hr.RecordType, &hr.CheckinSessionID,
			&hr.MetricType, &hr.ValuePrimary, &hr.ValueSecondary, &hr.Unit, &hr.Note, &hr.Source,
			&hr.RecordedForAt, &hr.Version, &hr.CreatedAt, &hr.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan period health record: %w", err)
		}
		if hr.RecordType == RecordTypeCheckin && hr.CheckinSessionID != nil {
			checkinIdx[*hr.CheckinSessionID] = len(data.Checkins)
			data.Checkins = append(data.Checkins, CheckinRecordWithAnswers{Record: hr})
		} else if hr.RecordType == RecordTypeMeasurement {
			data.Measurements = append(data.Measurements, hr)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(checkinIdx) > 0 {
		const ansQ = `
			SELECT a.id, a.session_id, a.question_id, a.answer_code, a.numeric_value, a.unit, a.skipped, a.provenance, a.answered_at
			FROM health_checkin_answers a
			INNER JOIN health_records r ON r.checkin_session_id = a.session_id
			WHERE r.profile_id = $1 AND r.is_deleted = FALSE
				AND r.recorded_for_at >= $2 AND r.recorded_for_at < $3
			ORDER BY a.answered_at ASC
		`
		ansRows, err := r.db.QueryContext(ctx, ansQ, profileID, startUTC, endUTC)
		if err != nil {
			return nil, fmt.Errorf("query period checkin answers: %w", err)
		}
		defer ansRows.Close()

		for ansRows.Next() {
			var a CheckinAnswer
			if err := ansRows.Scan(&a.ID, &a.SessionID, &a.QuestionID, &a.AnswerCode, &a.NumericValue, &a.Unit, &a.Skipped, &a.Provenance, &a.AnsweredAt); err != nil {
				return nil, fmt.Errorf("scan period checkin answer: %w", err)
			}
			if idx, ok := checkinIdx[a.SessionID]; ok {
				data.Checkins[idx].Answers = append(data.Checkins[idx].Answers, a)
			}
		}
		if err := ansRows.Err(); err != nil {
			return nil, err
		}
	}

	const skipQ = `
		SELECT COALESCE(reported_at, updated_at)
		FROM health_checkin_sessions
		WHERE profile_id = $1 AND status = $2
			AND COALESCE(reported_at, updated_at) >= $3 AND COALESCE(reported_at, updated_at) < $4
	`
	skipRows, err := r.db.QueryContext(ctx, skipQ, profileID, SessionStatusSkipped, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("query skipped checkin sessions: %w", err)
	}
	defer skipRows.Close()

	for skipRows.Next() {
		var t time.Time
		if err := skipRows.Scan(&t); err != nil {
			return nil, fmt.Errorf("scan skipped session time: %w", err)
		}
		data.SkippedRanges = append(data.SkippedRanges, t)
	}
	return data, skipRows.Err()
}
