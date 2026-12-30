CREATE INDEX IF NOT EXISTS idx_consultation_bookings_patient_profile
    ON consultation_bookings (patient_profile_id)
    WHERE patient_profile_id IS NOT NULL;
