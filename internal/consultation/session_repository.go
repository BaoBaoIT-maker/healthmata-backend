package consultation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

const packetCols = `id, booking_id, shared_by_account_id::text, version, scopes, snapshot_data, status, expires_at, revoked_at, created_at, updated_at`
const sessionCols = `id, booking_id, channel, room_name, status, patient_joined_at, doctor_joined_at, ended_at, ended_by_account_id::text, service_confirmed_at, service_confirmed_by_account_id::text, version, created_at, updated_at`
const docCols = `id, booking_id, author_account_id::text, status, version, title, body, amendment_reason, published_at, created_at, updated_at`

func scanPacket(row interface{ Scan(...any) error }) (ConsultationPacket, error) {
	var (
		p                  ConsultationPacket
		sharedBy           sql.NullString
		scopesRaw, snapRaw []byte
		revokedAt          sql.NullTime
	)
	if err := row.Scan(
		&p.ID, &p.BookingID, &sharedBy, &p.Version, &scopesRaw, &snapRaw,
		&p.Status, &p.ExpiresAt, &revokedAt, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return p, err
	}
	if sharedBy.Valid {
		v := sharedBy.String
		p.SharedByAccountID = &v
	}
	if revokedAt.Valid {
		v := revokedAt.Time
		p.RevokedAt = &v
	}
	_ = json.Unmarshal(scopesRaw, &p.Scopes)
	_ = json.Unmarshal(snapRaw, &p.SnapshotData)
	if p.SnapshotData == nil {
		p.SnapshotData = map[string]any{}
	}
	return p, nil
}

func scanSession(row interface{ Scan(...any) error }) (ConsultationSession, error) {
	var (
		s                                          ConsultationSession
		patJoined, docJoined, endedAt, confirmedAt sql.NullTime
		endedBy, confirmedBy                       sql.NullString
	)
	if err := row.Scan(
		&s.ID, &s.BookingID, &s.Channel, &s.RoomName, &s.Status,
		&patJoined, &docJoined, &endedAt, &endedBy, &confirmedAt, &confirmedBy,
		&s.Version, &s.CreatedAt, &s.UpdatedAt,
	); err != nil {
		return s, err
	}
	if patJoined.Valid {
		v := patJoined.Time
		s.PatientJoinedAt = &v
	}
	if docJoined.Valid {
		v := docJoined.Time
		s.DoctorJoinedAt = &v
	}
	if endedAt.Valid {
		v := endedAt.Time
		s.EndedAt = &v
	}
	if endedBy.Valid {
		v := endedBy.String
		s.EndedByAccountID = &v
	}
	if confirmedAt.Valid {
		v := confirmedAt.Time
		s.ServiceConfirmedAt = &v
	}
	if confirmedBy.Valid {
		v := confirmedBy.String
		s.ServiceConfirmedByAccountID = &v
	}
	return s, nil
}

func scanDocument(row interface{ Scan(...any) error }) (ConsultationDocument, error) {
	var (
		d           ConsultationDocument
		author      sql.NullString
		ver         sql.NullInt32
		publishedAt sql.NullTime
	)
	if err := row.Scan(
		&d.ID, &d.BookingID, &author, &d.Status, &ver,
		&d.Title, &d.Body, &d.AmendmentReason, &publishedAt,
		&d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return d, err
	}
	if author.Valid {
		v := author.String
		d.AuthorAccountID = &v
	}
	if ver.Valid {
		v := int(ver.Int32)
		d.Version = &v
	}
	if publishedAt.Valid {
		v := publishedAt.Time
		d.PublishedAt = &v
	}
	return d, nil
}

func (r *pgRepository) GetDoctorByAccountID(ctx context.Context, accountID string) (*Doctor, error) {
	d, err := scanDoctor(r.db.QueryRowContext(ctx, `SELECT `+doctorCols+` FROM doctors WHERE account_id = $1::uuid`, accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get doctor by account id: %w", err)
	}
	return &d, nil
}

func (r *pgRepository) ListDoctorBookings(ctx context.Context, doctorID string, limit int, nowUTC time.Time) ([]BookingView, error) {
	if limit <= 0 || limit > config.ConsultationListMaxLimit {
		limit = config.ConsultationListDefaultLimit
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+bookingCols+`,
			COALESCE((
				SELECT t.status FROM booking_transactions t
				WHERE t.booking_id = b.id AND t.kind = $3
				ORDER BY t.created_at DESC LIMIT 1
			), $4) AS pay_status
		FROM consultation_bookings b
		JOIN doctors d ON d.id = b.doctor_id
		LEFT JOIN profiles p ON p.id = b.patient_profile_id
		WHERE b.doctor_id = $1::uuid AND b.status IN ($5, $6)
		ORDER BY b.slot_start_at ASC, b.id ASC
		LIMIT $2
	`, doctorID, limit, TxKindCharge, PaymentUnpaid, StatusConfirmed, StatusCompleted)
	if err != nil {
		return nil, fmt.Errorf("list doctor bookings: %w", err)
	}
	defer rows.Close()
	return scanBookingRows(rows, nowUTC)
}

// capturePacketSnapshotTx queries bounded authoritative server data for the patient's profile.
// Clients never submit raw health data in Flow 16 (prevents forged or unsynced offline data per TC 16-02).
func capturePacketSnapshotTx(ctx context.Context, tx *sql.Tx, profileID string, scopes []string, nowUTC time.Time) (map[string]any, error) {
	snap := map[string]any{
		"captured_at": nowUTC.Format(time.RFC3339),
	}
	missing := make([]string, 0)
	scopeSet := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		scopeSet[s] = true
	}

	if scopeSet[ScopeMedicine] {
		rows, err := tx.QueryContext(ctx, `
			SELECT ms.id, sr.medication_name, COALESCE(sr.instructions, ''), sr.recurrence_type, ms.status
			FROM medication_schedules ms
			JOIN schedule_revisions sr ON sr.schedule_id = ms.id AND sr.version = ms.current_version
			WHERE ms.profile_id = $1::uuid AND ms.status = 'ACTIVE'
			ORDER BY ms.updated_at DESC LIMIT $2
		`, profileID, config.ConsultationPacketMedLimit)
		if err != nil {
			return nil, fmt.Errorf("snapshot medications: %w", err)
		}
		meds := make([]map[string]any, 0)
		for rows.Next() {
			var mid, name, instructions, freq, st string
			if err := rows.Scan(&mid, &name, &instructions, &freq, &st); err == nil {
				meds = append(meds, map[string]any{
					"id": mid, "name": name, "instructions": instructions, "recurrence_type": freq, "status": st,
				})
			}
		}
		_ = rows.Close()
		snap["medications"] = meds
		if len(meds) == 0 {
			missing = append(missing, ScopeMedicine)
		}
	}

	if scopeSet[ScopeHealth] {
		since := nowUTC.AddDate(0, 0, -config.ConsultationPacketHealthDays)
		rows, err := tx.QueryContext(ctx, `
			SELECT id, record_type, metric_type, value_primary, value_secondary, unit, recorded_for_at
			FROM health_records
			WHERE profile_id = $1::uuid AND is_deleted = FALSE AND recorded_for_at >= $2
			ORDER BY recorded_for_at DESC LIMIT $3
		`, profileID, since, config.ConsultationPacketHealthLimit)
		if err != nil {
			return nil, fmt.Errorf("snapshot health records: %w", err)
		}
		records := make([]map[string]any, 0)
		for rows.Next() {
			var rid, rtype, mtype string
			var v1, v2 sql.NullFloat64
			var unit sql.NullString
			var recAt time.Time
			if err := rows.Scan(&rid, &rtype, &mtype, &v1, &v2, &unit, &recAt); err == nil {
				item := map[string]any{
					"id": rid, "record_type": rtype, "metric_type": mtype, "recorded_for_at": recAt.UTC().Format(time.RFC3339),
				}
				if v1.Valid {
					item["value_primary"] = v1.Float64
				}
				if v2.Valid {
					item["value_secondary"] = v2.Float64
				}
				if unit.Valid && unit.String != "" {
					item["unit"] = unit.String
				}
				records = append(records, item)
			}
		}
		_ = rows.Close()
		snap["health_records"] = records
		if len(records) == 0 {
			missing = append(missing, ScopeHealth)
		}
	}

	if scopeSet[ScopeReport] {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, period_days, default_locale, status, created_at
			FROM report_jobs
			WHERE profile_id = $1::uuid AND status = 'READY'
			ORDER BY created_at DESC LIMIT $2
		`, profileID, config.ConsultationPacketReportLimit)
		if err != nil {
			return nil, fmt.Errorf("snapshot reports: %w", err)
		}
		reports := make([]map[string]any, 0)
		for rows.Next() {
			var rid, loc, st string
			var days int
			var cat time.Time
			if err := rows.Scan(&rid, &days, &loc, &st, &cat); err == nil {
				reports = append(reports, map[string]any{
					"report_id": rid, "period_days": days, "locale": loc, "status": st, "created_at": cat.UTC().Format(time.RFC3339),
				})
			}
		}
		_ = rows.Close()
		snap["reports"] = reports
		if len(reports) == 0 {
			missing = append(missing, ScopeReport)
		}
	}

	snap["missing_sources"] = missing
	return snap, nil
}

func (r *pgRepository) SharePacketTx(ctx context.Context, bookingID, actorID string, scopes []string, nowUTC time.Time) (*ConsultationPacket, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.PatientOwnerID == nil || *b.PatientOwnerID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Status != StatusConfirmed {
		return nil, fmt.Errorf("%w: packet can only be shared for CONFIRMED bookings", ErrResourceState)
	}
	if b.PatientProfileID == nil || *b.PatientProfileID == "" {
		return nil, fmt.Errorf("%w: booking has no patient profile", ErrResourceState)
	}

	snap, err := capturePacketSnapshotTx(ctx, tx, *b.PatientProfileID, scopes, nowUTC)
	if err != nil {
		return nil, err
	}
	var maxVer int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM consultation_packets WHERE booking_id = $1::uuid`, bookingID).Scan(&maxVer); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_packets
		SET status = $2, revoked_at = $3, updated_at = $3
		WHERE booking_id = $1::uuid AND status = $4
	`, bookingID, PacketRevoked, nowUTC, PacketActive); err != nil {
		return nil, fmt.Errorf("revoke prior active packet: %w", err)
	}

	scopesJSON, _ := json.Marshal(scopes)
	snapJSON, _ := json.Marshal(snap)
	p := ConsultationPacket{
		ID:                id.NewUUID(),
		BookingID:         bookingID,
		SharedByAccountID: &actorID,
		Version:           maxVer + 1,
		Scopes:            scopes,
		SnapshotData:      snap,
		Status:            PacketActive,
		ExpiresAt:         b.SlotEndAt.Add(config.ConsultationPacketExpiryAfterSlot),
		CreatedAt:         nowUTC,
		UpdatedAt:         nowUTC,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO consultation_packets (id, booking_id, shared_by_account_id, version, scopes, snapshot_data, status, expires_at, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::jsonb, $6::jsonb, $7, $8, $9, $9)
	`, p.ID, p.BookingID, actorID, p.Version, string(scopesJSON), string(snapJSON), p.Status, p.ExpiresAt, nowUTC); err != nil {
		return nil, fmt.Errorf("insert packet: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *pgRepository) GetActivePacket(ctx context.Context, bookingID string, nowUTC time.Time) (*ConsultationPacket, error) {
	p, err := scanPacket(r.db.QueryRowContext(ctx, `
		SELECT `+packetCols+` FROM consultation_packets
		WHERE booking_id = $1::uuid AND status = $2 AND expires_at > $3
		LIMIT 1
	`, bookingID, PacketActive, nowUTC))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get active packet: %w", err)
	}
	return &p, nil
}

func (r *pgRepository) RevokePacketTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationPacket, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.PatientOwnerID == nil || *b.PatientOwnerID != actorID {
		return nil, ErrAccessDenied
	}
	p, err := scanPacket(tx.QueryRowContext(ctx, `
		UPDATE consultation_packets
		SET status = $2, revoked_at = $3, updated_at = $3
		WHERE booking_id = $1::uuid AND status = $4
		RETURNING `+packetCols+`
	`, bookingID, PacketRevoked, nowUTC, PacketActive))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("revoke packet: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *pgRepository) UpsertSessionOnJoinTx(ctx context.Context, bookingID, channel, roomName, role string, nowUTC time.Time) (*ConsultationSession, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanSession(tx.QueryRowContext(ctx, `
		SELECT `+sessionCols+` FROM consultation_sessions
		WHERE booking_id = $1::uuid FOR UPDATE
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		var patAt, docAt any
		if role == RolePatient {
			patAt = nowUTC
		} else {
			docAt = nowUTC
		}
		s, err := scanSession(tx.QueryRowContext(ctx, `
			INSERT INTO consultation_sessions (id, booking_id, channel, room_name, status, patient_joined_at, doctor_joined_at, version, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, 1, $8, $8)
			RETURNING `+sessionCols+`
		`, id.NewUUID(), bookingID, channel, roomName, SessionConnected, patAt, docAt, nowUTC))
		if err != nil {
			return nil, fmt.Errorf("insert session: %w", err)
		}
		return &s, tx.Commit()
	}
	if err != nil {
		return nil, fmt.Errorf("lock session: %w", err)
	}
	if existing.Status == SessionEnded {
		return nil, ErrSessionEnded
	}
	var patUpdate, docUpdate any
	if role == RolePatient {
		patUpdate = nowUTC
	} else {
		docUpdate = nowUTC
	}
	s, err := scanSession(tx.QueryRowContext(ctx, `
		UPDATE consultation_sessions
		SET status = $2,
			channel = $3,
			patient_joined_at = COALESCE(patient_joined_at, $4),
			doctor_joined_at = COALESCE(doctor_joined_at, $5),
			version = version + 1,
			updated_at = $6
		WHERE id = $1::uuid
		RETURNING `+sessionCols+`
	`, existing.ID, SessionConnected, channel, patUpdate, docUpdate, nowUTC))
	if err != nil {
		return nil, fmt.Errorf("update session on join: %w", err)
	}
	return &s, tx.Commit()
}

// GetSessionSummary fetches all 3 independent post-session layers (session, published doc version, active packet)
// in ONE single SQL round-trip for low-latency s56 / s62 rendering.
func (r *pgRepository) GetSessionSummary(ctx context.Context, bookingID string, nowUTC time.Time) (*SessionSummary, error) {
	var (
		sum                                        SessionSummary
		sID, sBookingID, sChannel, sRoom, sStatus  sql.NullString
		patJoined, docJoined, endedAt, confirmedAt sql.NullTime
		endedBy, confirmedBy                       sql.NullString
		sVer                                       sql.NullInt32
		sCreated, sUpdated                         sql.NullTime
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT
			s.id::text, s.booking_id::text, s.channel, s.room_name, s.status,
			s.patient_joined_at, s.doctor_joined_at, s.ended_at, s.ended_by_account_id::text,
			s.service_confirmed_at, s.service_confirmed_by_account_id::text,
			s.version, s.created_at, s.updated_at,
			COALESCE((
				SELECT MAX(d.version) FROM consultation_documents d
				WHERE d.booking_id = $1::uuid AND d.status = $2
			), 0) AS published_doc_version,
			EXISTS(
				SELECT 1 FROM consultation_packets p
				WHERE p.booking_id = $1::uuid AND p.status = $3 AND p.expires_at > $4
			) AS has_active_packet
		FROM (SELECT 1) AS anchor
		LEFT JOIN consultation_sessions s ON s.booking_id = $1::uuid
	`, bookingID, DocPublished, PacketActive, nowUTC).Scan(
		&sID, &sBookingID, &sChannel, &sRoom, &sStatus,
		&patJoined, &docJoined, &endedAt, &endedBy,
		&confirmedAt, &confirmedBy,
		&sVer, &sCreated, &sUpdated,
		&sum.PublishedDocumentVersion, &sum.HasActivePacket,
	)
	if err != nil {
		return nil, fmt.Errorf("get session summary: %w", err)
	}
	if sID.Valid {
		s := ConsultationSession{
			ID:        sID.String,
			BookingID: sBookingID.String,
			Channel:   sChannel.String,
			RoomName:  sRoom.String,
			Status:    sStatus.String,
			Version:   int(sVer.Int32),
			CreatedAt: sCreated.Time,
			UpdatedAt: sUpdated.Time,
		}
		if patJoined.Valid {
			v := patJoined.Time
			s.PatientJoinedAt = &v
		}
		if docJoined.Valid {
			v := docJoined.Time
			s.DoctorJoinedAt = &v
		}
		if endedAt.Valid {
			v := endedAt.Time
			s.EndedAt = &v
		}
		if endedBy.Valid {
			v := endedBy.String
			s.EndedByAccountID = &v
		}
		if confirmedAt.Valid {
			v := confirmedAt.Time
			s.ServiceConfirmedAt = &v
		}
		if confirmedBy.Valid {
			v := confirmedBy.String
			s.ServiceConfirmedByAccountID = &v
		}
		sum.Session = &s
	}
	return &sum, nil
}

func (r *pgRepository) EndSessionTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	s, err := scanSession(tx.QueryRowContext(ctx, `
		SELECT `+sessionCols+` FROM consultation_sessions WHERE booking_id = $1::uuid FOR UPDATE
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if s.Status == SessionEnded {
		return &s, tx.Commit()
	}
	updated, err := scanSession(tx.QueryRowContext(ctx, `
		UPDATE consultation_sessions
		SET status = $2, ended_at = $3, ended_by_account_id = $4::uuid, version = version + 1, updated_at = $3
		WHERE id = $1::uuid
		RETURNING `+sessionCols+`
	`, s.ID, SessionEnded, nowUTC, actorID))
	if err != nil {
		return nil, fmt.Errorf("end session: %w", err)
	}
	return &updated, tx.Commit()
}

func (r *pgRepository) ConfirmServiceTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	s, err := scanSession(tx.QueryRowContext(ctx, `
		SELECT `+sessionCols+` FROM consultation_sessions WHERE booking_id = $1::uuid FOR UPDATE
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: no consultation session recorded for this booking", ErrResourceState)
	}
	if err != nil {
		return nil, err
	}
	if s.ServiceConfirmedAt != nil {
		return &s, tx.Commit()
	}
	updated, err := scanSession(tx.QueryRowContext(ctx, `
		UPDATE consultation_sessions
		SET service_confirmed_at = $2, service_confirmed_by_account_id = $3::uuid, version = version + 1, updated_at = $2
		WHERE id = $1::uuid
		RETURNING `+sessionCols+`
	`, s.ID, nowUTC, actorID))
	if err != nil {
		return nil, fmt.Errorf("confirm service: %w", err)
	}
	return &updated, tx.Commit()
}

func (r *pgRepository) UpsertDocumentDraftTx(ctx context.Context, bookingID, authorID, title, body string, nowUTC time.Time) (*ConsultationDocument, error) {
	d, err := scanDocument(r.db.QueryRowContext(ctx, `
		INSERT INTO consultation_documents (id, booking_id, author_account_id, status, version, title, body, amendment_reason, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, NULL, $5, $6, '', $7, $7)
		ON CONFLICT (booking_id) WHERE status = 'DRAFT'
		DO UPDATE SET author_account_id = EXCLUDED.author_account_id, title = EXCLUDED.title, body = EXCLUDED.body, updated_at = EXCLUDED.updated_at
		RETURNING `+docCols+`
	`, id.NewUUID(), bookingID, authorID, DocDraft, title, body, nowUTC))
	if err != nil {
		return nil, fmt.Errorf("upsert document draft: %w", err)
	}
	return &d, nil
}

func (r *pgRepository) PublishDocumentTx(ctx context.Context, bookingID, authorID, title, body, amendmentReason string, nowUTC time.Time) (*ConsultationDocument, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := lockBookingTx(ctx, tx, bookingID); err != nil {
		return nil, err
	}
	var maxVer int
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(version), 0) FROM consultation_documents
		WHERE booking_id = $1::uuid AND status = $2
	`, bookingID, DocPublished).Scan(&maxVer); err != nil {
		return nil, err
	}
	if maxVer > 0 && amendmentReason == "" {
		return nil, fmt.Errorf("%w: amendment_reason is required when amending a published document", ErrValidationFailed)
	}
	if title == "" || body == "" {
		draft, dErr := scanDocument(tx.QueryRowContext(ctx, `
			SELECT `+docCols+` FROM consultation_documents WHERE booking_id = $1::uuid AND status = $2
		`, bookingID, DocDraft))
		if dErr != nil {
			return nil, fmt.Errorf("%w: title and body are required to publish", ErrValidationFailed)
		}
		if title == "" {
			title = draft.Title
		}
		if body == "" {
			body = draft.Body
		}
	}

	nextVer := maxVer + 1
	pub, err := scanDocument(tx.QueryRowContext(ctx, `
		INSERT INTO consultation_documents (id, booking_id, author_account_id, status, version, title, body, amendment_reason, published_at, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $9, $9)
		RETURNING `+docCols+`
	`, id.NewUUID(), bookingID, authorID, DocPublished, nextVer, title, body, amendmentReason, nowUTC))
	if err != nil {
		return nil, fmt.Errorf("publish document: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM consultation_documents WHERE booking_id = $1::uuid AND status = $2`, bookingID, DocDraft); err != nil {
		return nil, fmt.Errorf("clear published draft: %w", err)
	}
	return &pub, tx.Commit()
}

func (r *pgRepository) ListBookingDocuments(ctx context.Context, bookingID string, includeDraft bool) ([]ConsultationDocument, error) {
	query := `
		SELECT ` + docCols + ` FROM consultation_documents
		WHERE booking_id = $1::uuid AND status = $2
		ORDER BY version DESC
	`
	args := []any{bookingID, DocPublished}
	if includeDraft {
		query = `
			SELECT ` + docCols + ` FROM consultation_documents
			WHERE booking_id = $1::uuid
			ORDER BY (status = 'DRAFT') DESC, version DESC NULLS FIRST
		`
		args = []any{bookingID}
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list booking documents: %w", err)
	}
	defer rows.Close()

	out := make([]ConsultationDocument, 0)
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
