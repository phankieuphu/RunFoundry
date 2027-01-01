package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"runfoundry/internal/adapters/database/models"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type RunRepository struct {
	db *sql.DB
}

func NewRunRepository(db *sql.DB) ports.RunRepository {
	return &RunRepository{db: db}
}

// Save implements ports.RunRepository.
func (r *RunRepository) Save(run entity.Run) error {
	indexes := make([]int, len(run.Attempts))
	for i := range indexes {
		indexes[i] = i
	}
	return r.save(run, indexes)
}

// SaveAttempt implements ports.RunRepository.
func (r *RunRepository) SaveAttempt(run entity.Run, index int) error {
	if index < 0 || index >= len(run.Attempts) {
		return fmt.Errorf("attempt %d is out of range", index)
	}
	return r.save(run, []int{index})
}

func (r *RunRepository) save(run entity.Run, attempts []int) error {
	data, err := json.Marshal(toRunModel(run))
	if err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO runs (id, created, data) VALUES ($1, $2, $3)
        ON CONFLICT(id) DO UPDATE SET data=excluded.data`, run.ID, run.Created, data); err != nil {
		return err
	}
	for _, i := range attempts {
		data, err := json.Marshal(toAttemptModel(run.Attempts[i]))
		if err != nil {
			return err
		}
		// Sequences start at 1. Unchanged attempts are not rewritten.
		if _, err := tx.Exec(`INSERT INTO attempts (run_id, sequence, data) VALUES ($1, $2, $3)
            ON CONFLICT(run_id, sequence) DO UPDATE SET data=excluded.data
            WHERE attempts.data IS DISTINCT FROM excluded.data`, run.ID, i+1, data); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Get implements ports.RunRepository.
func (r *RunRepository) Get(id string) (entity.Run, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return entity.Run{}, err
	}
	defer tx.Rollback()
	var model models.Run
	err = scanJSON(tx.QueryRow("SELECT data FROM runs WHERE id = $1", id), &model)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Run{}, entity.ErrNotFound
	}
	if err != nil {
		return entity.Run{}, err
	}
	run := toRunDomain(model)
	rows, err := tx.Query("SELECT data FROM attempts WHERE run_id = $1 ORDER BY sequence", id)
	if err != nil {
		return run, err
	}
	defer rows.Close()
	for rows.Next() {
		var attempt models.Attempt
		if err := scanJSON(rows, &attempt); err != nil {
			return run, err
		}
		run.Attempts = append(run.Attempts, toAttemptDomain(attempt))
	}
	return run, rows.Err()
}

// List implements ports.RunRepository.
func (r *RunRepository) List() ([]entity.Run, error) {
	rows, err := r.db.Query("SELECT data FROM runs ORDER BY created DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []entity.Run
	for rows.Next() {
		var model models.Run
		if err := scanJSON(rows, &model); err != nil {
			return nil, err
		}
		runs = append(runs, toRunDomain(model))
	}
	return runs, rows.Err()
}

// StepDurations implements ports.RunRepository. Attempt i belongs to step i
// of the run's own definition, so durations follow the step IDs a run had.
func (r *RunRepository) StepDurations(workflow string, perStep int) (map[string][]time.Duration, error) {
	rows, err := r.db.Query(`
        SELECT step_id, ms FROM (
            SELECT s.step->>'ID' AS step_id,
                EXTRACT(EPOCH FROM ((a.data->>'FinishedAt')::timestamptz - (a.data->>'StartedAt')::timestamptz)) * 1000 AS ms,
                row_number() OVER (PARTITION BY s.step->>'ID' ORDER BY (a.data->>'StartedAt')::timestamptz DESC) AS n
            FROM attempts a
            JOIN runs r ON r.id = a.run_id
            CROSS JOIN LATERAL jsonb_array_elements(r.data->'Definition'->'Steps') WITH ORDINALITY AS s(step, ord)
            WHERE r.data->'Definition'->>'ID' = $1
                AND a.data->>'State' = $2
                AND s.ord - 1 = (a.data->>'Step')::int
                AND a.data->>'StartedAt' > '2000' AND a.data->>'FinishedAt' > '2000'
        ) d
        WHERE n <= $3
        ORDER BY step_id, n`, workflow, string(entity.Succeeded), perStep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	durations := make(map[string][]time.Duration)
	for rows.Next() {
		var step string
		var ms float64
		if err := rows.Scan(&step, &ms); err != nil {
			return nil, err
		}
		if ms >= 0 {
			durations[step] = append(durations[step], time.Duration(ms*float64(time.Millisecond)))
		}
	}
	return durations, rows.Err()
}

func scanJSON(row interface{ Scan(...any) error }, value any) error {
	var data []byte
	if err := row.Scan(&data); err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func toRunModel(run entity.Run) models.Run {
	steps := make([]models.Step, len(run.Definition.Steps))
	for i, step := range run.Definition.Steps {
		steps[i] = models.Step(step)
	}
	return models.Run{
		ID:    run.ID,
		Title: run.Title,
		Definition: models.Definition{Version: run.Definition.Version, ID: run.Definition.ID, Retries: run.Definition.Retries,
			OnWarning: run.Definition.OnWarning, Supervisor: (*models.Supervisor)(run.Definition.Supervisor), Steps: steps},
		Supervise:       run.Supervise,
		Unsupervised:    run.Unsupervised,
		SelectedModelID: run.SelectedModelID,
		EffectiveModels: run.EffectiveModels,
		Brief:           run.Brief,
		Workspace:       run.Workspace,
		GitHubRepo:      run.GitHubRepo,
		PullRequests:    run.PullRequests,
		JiraProject:     run.JiraProject,
		JiraIssues:      run.JiraIssues,
		GitHubAccount:   run.GitHubAccount,
		Profiles:        run.Profiles,
		SignalGroups:    run.SignalGroups,
		State:           string(run.State),
		Created:         run.Created,

		SignalAllowWrites: run.SignalAllowWrites,
	}
}

func toRunDomain(model models.Run) entity.Run {
	steps := make([]entity.Step, len(model.Definition.Steps))
	for i, step := range model.Definition.Steps {
		steps[i] = entity.Step(step)
	}
	return entity.Run{
		ID:    model.ID,
		Title: model.Title,
		Definition: entity.Definition{Version: model.Definition.Version, ID: model.Definition.ID, Retries: model.Definition.Retries,
			OnWarning: model.Definition.OnWarning, Supervisor: (*entity.Supervisor)(model.Definition.Supervisor), Steps: steps},
		Supervise:       model.Supervise,
		Unsupervised:    model.Unsupervised,
		SelectedModelID: model.SelectedModelID,
		EffectiveModels: model.EffectiveModels,
		Brief:           model.Brief,
		Workspace:       model.Workspace,
		GitHubRepo:      model.GitHubRepo,
		PullRequests:    model.PullRequests,
		JiraProject:     model.JiraProject,
		JiraIssues:      model.JiraIssues,
		GitHubAccount:   model.GitHubAccount,
		Profiles:        model.Profiles,
		SignalGroups:    model.SignalGroups,
		State:           entity.State(model.State),
		Created:         model.Created,

		SignalAllowWrites: model.SignalAllowWrites,
	}
}

func toAttemptModel(attempt entity.Attempt) models.Attempt {
	logs := make([]models.LogEntry, len(attempt.Logs))
	for i, entry := range attempt.Logs {
		logs[i] = models.LogEntry{Time: entry.Time, Level: entry.Level, Message: entry.Message}
	}
	return models.Attempt{
		Step:        attempt.Step,
		State:       string(attempt.State),
		Output:      attempt.Output,
		Error:       attempt.Error,
		StartedAt:   attempt.StartedAt,
		FinishedAt:  attempt.FinishedAt,
		Logs:        logs,
		SessionID:   attempt.SessionID,
		Instruction: attempt.Instruction,
		Profile:     attempt.Profile,

		DeliveryUnknown: attempt.DeliveryUnknown,
	}
}

func toAttemptDomain(model models.Attempt) entity.Attempt {
	logs := make([]entity.LogEntry, len(model.Logs))
	for i, entry := range model.Logs {
		logs[i] = entity.LogEntry{Time: entry.Time, Level: entry.Level, Message: entry.Message}
	}
	return entity.Attempt{
		Step:        model.Step,
		State:       entity.State(model.State),
		Output:      model.Output,
		Error:       model.Error,
		StartedAt:   model.StartedAt,
		FinishedAt:  model.FinishedAt,
		Logs:        logs,
		SessionID:   model.SessionID,
		Instruction: model.Instruction,
		Profile:     model.Profile,

		DeliveryUnknown: model.DeliveryUnknown,
	}
}

func toFixModels(fixes []entity.RunFix) []models.RunFix {
	if len(fixes) == 0 {
		return nil
	}
	out := make([]models.RunFix, len(fixes))
	for i, fix := range fixes {
		out[i] = models.RunFix(fix)
	}
	return out
}

func toFixDomain(fixes []models.RunFix) []entity.RunFix {
	if len(fixes) == 0 {
		return nil
	}
	out := make([]entity.RunFix, len(fixes))
	for i, fix := range fixes {
		out[i] = entity.RunFix(fix)
	}
	return out
}
