package repository

import (
	"context"
	"database/sql"
	"errors"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// PreferenceRepository stores preferences in user_model_preferences.
type PreferenceRepository struct {
	db *sql.DB
}

func NewPreferenceRepository(db *sql.DB) ports.PreferenceRepository {
	return &PreferenceRepository{db: db}
}

// ModelPreference implements ports.PreferenceRepository.
func (r *PreferenceRepository) ModelPreference(ctx context.Context, principal string) (entity.ModelPreference, bool, error) {
	preference := entity.ModelPreference{PrincipalID: principal}
	err := r.db.QueryRowContext(ctx, `SELECT model_id, updated_at FROM user_model_preferences WHERE principal_id = $1`, principal).
		Scan(&preference.ModelID, &preference.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return preference, false, nil
	}
	if err != nil {
		return preference, false, err
	}
	preference.UpdatedAt = preference.UpdatedAt.UTC()
	return preference, true, nil
}

// ClearModelPreference implements ports.PreferenceRepository.
func (r *PreferenceRepository) ClearModelPreference(ctx context.Context, principal string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM user_model_preferences WHERE principal_id = $1`, principal)
	return err
}

// SetModelPreference implements ports.PreferenceRepository with one atomic
// upsert.
func (r *PreferenceRepository) SetModelPreference(ctx context.Context, principal, modelID string) (entity.ModelPreference, error) {
	preference := entity.ModelPreference{PrincipalID: principal}
	err := r.db.QueryRowContext(ctx, `
        INSERT INTO user_model_preferences (principal_id, model_id) VALUES ($1, $2)
        ON CONFLICT (principal_id) DO UPDATE SET model_id = excluded.model_id, updated_at = NOW()
        RETURNING model_id, updated_at`, principal, modelID).Scan(&preference.ModelID, &preference.UpdatedAt)
	preference.UpdatedAt = preference.UpdatedAt.UTC()
	return preference, err
}
