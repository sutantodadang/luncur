package repositories

import (
	"context"
	"database/sql"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

func (r *SQLiteRepository) UpsertHour(ctx context.Context, appID int64, u UsageHour) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO app_usage_hourly (app_id, hour, cpu_p95_milli, cpu_max_milli, mem_max_mb, samples)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (app_id, hour) DO UPDATE SET cpu_p95_milli = excluded.cpu_p95_milli, cpu_max_milli = excluded.cpu_max_milli,
		  mem_max_mb = excluded.mem_max_mb, samples = excluded.samples`,
		appID, u.Hour, u.CPUP95Milli, u.CPUMaxMilli, u.MemMaxMB, u.Samples)
	return err
}

func (r *SQLiteRepository) DeleteBefore(ctx context.Context, hour string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM app_usage_hourly WHERE hour < ?`, hour)
	return err
}

func (r *SQLiteRepository) SummarySince(ctx context.Context, appID int64, since string) (UsageSummary, error) {
	var u UsageSummary
	var cpu, cmax, mem sql.NullInt64
	err := r.db.QueryRowContext(ctx, `SELECT count(*), MAX(cpu_p95_milli), MAX(cpu_max_milli), MAX(mem_max_mb) FROM app_usage_hourly WHERE app_id = ? AND hour >= ?`,
		appID, since).Scan(&u.Hours, &cpu, &cmax, &mem)
	u.CPUP95Milli, u.CPUMaxMilli, u.MemMaxMB = cpu.Int64, cmax.Int64, mem.Int64
	return u, err
}
