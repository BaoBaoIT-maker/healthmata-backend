package privacy

import "time"

// CreateExportRequest represents POST /privacy/exports (s22 + POP14).
type CreateExportRequest struct {
	ProfileID string `json:"profile_id"`
	Scope     string `json:"scope"`
	Format    string `json:"format"`
	Locale    string `json:"locale"`
	FromDate  string `json:"from_date"`
	ToDate    string `json:"to_date"`
}

// CreateDeletionRequest represents POST /privacy/deletion-requests (s21 + POP13).
type CreateDeletionRequest struct {
	Password      string `json:"password"`
	ConfirmPhrase string `json:"confirm_phrase"`
}

// DeletionStatusLookupRequest represents POST /privacy/deletion-requests/status (public post-lockout tracking).
type DeletionStatusLookupRequest struct {
	TrackingCode  string `json:"tracking_code"`
	TrackingToken string `json:"tracking_token"`
}

// ExportItem is the metadata-only view of an export job (never includes artifact_payload).
type ExportItem struct {
	OperationID       string     `json:"operation_id,omitempty"`
	ExportID          string     `json:"export_id"`
	ProfileID         string     `json:"profile_id"`
	Scope             string     `json:"scope"`
	Format            string     `json:"format"`
	Locale            string     `json:"locale"`
	FromDate          string     `json:"from_date"`
	ToDate            string     `json:"to_date"`
	Timezone          string     `json:"timezone"`
	CutoffAt          time.Time  `json:"cutoff_at"`
	Status            string     `json:"status"`
	MedicationCount   int        `json:"medication_count"`
	DoseEventCount    int        `json:"dose_event_count"`
	HealthRecordCount int        `json:"health_record_count"`
	ArtifactSHA256    string     `json:"artifact_sha256,omitempty"`
	ErrorCode         string     `json:"error_code,omitempty"`
	ErrorMessage      string     `json:"error_message,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}

// ExportListResponse wraps GET /privacy/exports.
type ExportListResponse struct {
	Items []ExportItem `json:"items"`
}

// StoreStatusView exposes the 3 atomic privacy deletion store statuses for s21-status / ops04.
type StoreStatusView struct {
	Account string `json:"account"`
	Health  string `json:"health"`
	Files   string `json:"files"`
}

// DeletionReceiptResponse returns the 1-time plaintext tracking_token immediately upon accepting deletion.
type DeletionReceiptResponse struct {
	OperationID   string          `json:"operation_id,omitempty"`
	RequestID     string          `json:"request_id"`
	TrackingCode  string          `json:"tracking_code"`
	TrackingToken string          `json:"tracking_token"`
	Status        string          `json:"status"`
	Stores        StoreStatusView `json:"stores"`
	RequestedAt   time.Time       `json:"requested_at"`
}

// DeletionStatusResponse returns PII-free deletion progress for s21-status after session lockout.
type DeletionStatusResponse struct {
	TrackingCode string          `json:"tracking_code"`
	Status       string          `json:"status"`
	Stores       StoreStatusView `json:"stores"`
	ErrorCode    string          `json:"error_code,omitempty"`
	RequestedAt  time.Time       `json:"requested_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	CompletedAt  *time.Time      `json:"completed_at,omitempty"`
}

func toExportItem(j ExportJob, opID string) ExportItem {
	return ExportItem{
		OperationID:       opID,
		ExportID:          j.ID,
		ProfileID:         j.ProfileID,
		Scope:             j.Scope,
		Format:            j.Format,
		Locale:            j.Locale,
		FromDate:          j.FromDate,
		ToDate:            j.ToDate,
		Timezone:          j.Timezone,
		CutoffAt:          j.CutoffAt.UTC(),
		Status:            j.Status,
		MedicationCount:   j.MedicationCount,
		DoseEventCount:    j.DoseEventCount,
		HealthRecordCount: j.HealthRecordCount,
		ArtifactSHA256:    j.ArtifactSHA256,
		ErrorCode:         j.ErrorCode,
		ErrorMessage:      j.ErrorMessage,
		ExpiresAt:         j.ExpiresAt,
		CreatedAt:         j.CreatedAt.UTC(),
		UpdatedAt:         j.UpdatedAt.UTC(),
		CompletedAt:       j.CompletedAt,
	}
}

func toDeletionStatusResp(d DeletionRequest) DeletionStatusResponse {
	return DeletionStatusResponse{
		TrackingCode: d.TrackingCode,
		Status:       d.Status,
		Stores: StoreStatusView{
			Account: d.StoreAccountStatus,
			Health:  d.StoreHealthStatus,
			Files:   d.StoreFilesStatus,
		},
		ErrorCode:   d.ErrorCode,
		RequestedAt: d.RequestedAt.UTC(),
		UpdatedAt:   d.UpdatedAt.UTC(),
		CompletedAt: d.CompletedAt,
	}
}
